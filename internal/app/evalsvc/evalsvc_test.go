package evalsvc

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/app/engine"
	"github.com/AcSunday/cocogem/internal/domain/eval"
	"github.com/AcSunday/cocogem/internal/domain/id"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

type runnerFunc func(context.Context, contract.Request, contract.Execute, contract.Observe) error

func (f runnerFunc) Run(ctx context.Context, req contract.Request, ex contract.Execute, ob contract.Observe) error {
	return f(ctx, req, ex, ob)
}

func openEvalTestEnv(t *testing.T) (*store.Store, *Service, string, string, string) {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	now := id.Now()
	wsID := "ws-eval"
	agentID := "agent-eval"
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(domws.Workspace{ID: wsID, Name: "Eval WS", Revision: 1, CreatedAt: now}); err != nil {
			return err
		}
		return tx.SaveAgent(domws.Agent{ID: agentID, WorkspaceID: wsID, DisplayName: "Cat", Handle: "cat", Executor: "claude", Model: "default", Revision: 1})
	}); err != nil {
		t.Fatal(err)
	}
	host := &engine.Engine{
		Store:         db,
		AllowedModels: []string{"default"},
		Runners: map[string]contract.Runner{
			"claude": runnerFunc(func(_ context.Context, _ contract.Request, _ contract.Execute, ob contract.Observe) error {
				return ob("text", map[string]any{"text": "EXPORT_OK UTF-8 BOM"})
			}),
		},
	}
	return db, New(db, host, dir), dir, wsID, agentID
}

func TestParseGoTestOutputRejectsZeroTestsMatched(t *testing.T) {
	raw := `{"Time":"2026-12-21T00:00:00Z","Action":"output","Package":"example.com/p","Output":"testing: warning: no tests to run\n"}`
	grade := ParseGoTestOutput(raw, true, false)
	if grade.State != "failed" || grade.Reason != "zero_tests_matched" {
		t.Fatalf("expected zero_tests_matched failure, got %+v", grade)
	}
	passing := `{"Action":"pass","Package":"example.com/p","Test":"TestAdd"}`
	grade = ParseGoTestOutput(passing, true, false)
	if grade.State != "passed" || len(grade.Checks) != 1 || grade.Checks[0].ID != "TestAdd" {
		t.Fatalf("expected pass, got %+v", grade)
	}
}

func TestGradeGoTestFixtureRealSandbox(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the verified sandbox is macOS-only")
	}
	dir := t.TempDir()
	files := map[string]string{
		"go.mod": "module example.com/evalfix\n\ngo 1.24\n",
		"sum.go": "package evalfix\n\nfunc Add(a, b int) int { return a + b }\n",
		"sum_test.go": `package evalfix

import "testing"

func TestAdd(t *testing.T) {
	if Add(2, 3) != 5 {
		t.Fatal("bad sum")
	}
}
`,
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	pass := GradeCase(t.Context(), dir, "", eval.GraderSpec{Kind: "go_test", TestPattern: "^TestAdd$"})
	if pass.State != "passed" || len(pass.Checks) != 1 || pass.Checks[0].ID != "TestAdd" {
		t.Fatalf("expected real go_test pass, got %+v", pass)
	}
	zero := GradeCase(t.Context(), dir, "", eval.GraderSpec{Kind: "go_test", TestPattern: "^TestDoesNotExist$"})
	if zero.State != "failed" || zero.Reason != "zero_tests_matched" {
		t.Fatalf("expected zero_tests_matched failure, got %+v", zero)
	}
}

func TestSuiteRejectsPathTraversal(t *testing.T) {
	_, svc, _, wsID, _ := openEvalTestEnv(t)
	ctx := t.Context()
	suite, err := svc.CreateSuite(ctx, wsID, CreateSuiteInput{Name: "Security"})
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"../secret.txt", "/etc/passwd", "a/../../b"} {
		_, err := svc.AddCase(ctx, suite.ID, AddCaseInput{
			Title:  "Bad",
			Goal:   "fail",
			Files:  map[string]string{bad: "x"},
			Grader: eval.GraderSpec{Kind: "artifact_match", RequiredSubstrings: []string{"x"}},
		})
		if err == nil {
			t.Fatalf("expected path traversal rejection for %q", bad)
		}
	}
}

func TestIsolatedExecutionDoesNotPolluteProdAndCompareWorks(t *testing.T) {
	db, svc, dir, wsID, agentID := openEvalTestEnv(t)
	ctx := t.Context()
	suite, err := svc.CreateSuite(ctx, wsID, CreateSuiteInput{Name: "Export Regression"})
	if err != nil {
		t.Fatal(err)
	}
	suite, err = svc.AddCase(ctx, suite.ID, AddCaseInput{
		Title: "CSV BOM check",
		Goal:  "导出带 UTF-8 BOM 的 CSV",
		Files: map[string]string{"README.md": "hello"},
		Grader: eval.GraderSpec{
			Kind:                "artifact_match",
			RequiredSubstrings:  []string{"EXPORT_OK"},
			ForbiddenSubstrings: []string{"ERROR_LEAK"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(suiteSnapshotDir(dir, suite.ID, suite.Digest)); err != nil {
		t.Fatalf("expected immutable suite snapshot: %v", err)
	}

	b1, err := svc.StartBatch(ctx, wsID, StartBatchInput{RequestID: "req-b1", SuiteID: suite.ID, ProfileID: agentID, Label: "baseline"})
	if err != nil {
		t.Fatal(err)
	}
	// Idempotency returns same batch.
	b1Dup, err := svc.StartBatch(ctx, wsID, StartBatchInput{RequestID: "req-b1", SuiteID: suite.ID, ProfileID: agentID, Label: "baseline"})
	if err != nil || b1Dup.ID != b1.ID {
		t.Fatalf("idempotency mismatch: %s vs %s err=%v", b1Dup.ID, b1.ID, err)
	}
	if _, err := svc.ProcessOne(ctx); err != nil {
		t.Fatal(err)
	}
	got1, err := svc.GetBatch(ctx, b1.ID)
	if err != nil || got1.State != "succeeded" || got1.Passed != 1 || got1.Total != 1 {
		t.Fatalf("expected succeeded batch1, got %+v err=%v", got1, err)
	}
	if !strings.Contains(got1.Assignments[0].OutputPreview, "EXPORT_OK") {
		t.Fatalf("unexpected output preview: %q", got1.Assignments[0].OutputPreview)
	}
	// Verify production tables have zero tasks/runs/threads from isolated eval!
	if err := db.Read(ctx, func(tx *store.Tx) error {
		threads, err := tx.Threads(wsID)
		if err != nil {
			return err
		}
		if len(threads) != 0 {
			t.Fatalf("isolated eval polluted production threads: %d", len(threads))
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// Second batch with failing executor -> CompareBatches detects regression.
	svc.SetExecutor(func(_ context.Context, _ ExecutionInput) (ExecutionOutput, error) {
		return ExecutionOutput{OutputText: "ERROR_LEAK", TotalTokens: 120, WallMS: 50}, nil
	})
	b2, err := svc.StartBatch(ctx, wsID, StartBatchInput{RequestID: "req-b2", SuiteID: suite.ID, ProfileID: agentID, Label: "candidate", CompareTo: b1.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ProcessOne(ctx); err != nil {
		t.Fatal(err)
	}
	cmp, err := svc.Compare(ctx, b1.ID, b2.ID)
	if err != nil || cmp.Regressions != 1 || cmp.DeltaPassed != -1 || len(cmp.PerCase) != 1 || cmp.PerCase[0].Verdict != "regressed" {
		t.Fatalf("unexpected comparison: %+v err=%v", cmp, err)
	}
}
