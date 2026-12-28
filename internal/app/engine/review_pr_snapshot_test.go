package engine

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	cliadapter "github.com/AcSunday/cocogem/internal/adapter"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/testutil"
	"github.com/AcSunday/cocogem/internal/worktree"
)

func seedPRRemoteRepo(t *testing.T) (string, string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	bareDir := filepath.Join(base, "origin.git")
	if err := os.MkdirAll(bareDir, 0o700); err != nil {
		t.Fatal(err)
	}
	runGitWorkflowTest(t, bareDir, "init", "--bare", "--initial-branch=main")
	repoRoot := filepath.Join(base, "repo")
	runGitWorkflowTest(t, base, "clone", bareDir, repoRoot)
	runGitWorkflowTest(t, repoRoot, "config", "user.name", "Cocogem Test")
	runGitWorkflowTest(t, repoRoot, "config", "user.email", "test@cocogem.local")
	if err := os.WriteFile(filepath.Join(repoRoot, "go.mod"), []byte("module example.test/prsvc\n\ngo 1.20\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoRoot, "service.go"), []byte("package svc\n\nfunc Name() string { return \"v1\" }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGitWorkflowTest(t, repoRoot, "add", "go.mod", "service.go")
	runGitWorkflowTest(t, repoRoot, "commit", "-m", "chore: init")
	runGitWorkflowTest(t, repoRoot, "push", "-u", "origin", "main")
	runGitWorkflowTest(t, bareDir, "symbolic-ref", "HEAD", "refs/heads/main")
	runGitWorkflowTest(t, repoRoot, "remote", "set-head", "origin", "main")
	return bareDir, repoRoot
}

func TestPRModeEndToEndReviewSnapshotIncrementalDiffAndRetryIdempotency(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary unavailable")
	}
	bareDir, repoRoot := seedPRRemoteRepo(t)
	db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	run := seedRun(t, db)
	enableExecutor(t, db, &run, "claude")
	svc := tasksvc.New(db, nil)
	created, err := svc.CreateTask(t.Context(), tasksvc.CreateTaskInput{
		WorkspaceID: run.WorkspaceID, ThreadID: run.ThreadID,
		Goal: "bump service version with QA verification", SourceMessageID: "pr-e2e-msg", AcceptedBy: "user",
	})
	if err != nil {
		t.Fatal(err)
	}
	author := run.Agents[0]
	qaMember := run.Agents[1]
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		ws, err := tx.Workspace(run.WorkspaceID)
		if err != nil {
			return err
		}
		ws.Root = repoRoot
		ws.RepoURL = bareDir
		ws.BaseBranch = "main"
		ws.PRProvider = domws.PRProviderGitOnly
		if err := tx.SaveWorkspace(ws); err != nil {
			return err
		}
		current, err := tx.Run(run.ID)
		if err != nil {
			return err
		}
		current.Workspace = ws
		current.TaskID = created.Task.ID
		current.TaskRevision = created.Task.CurrentRevision
		current.BudgetAccountID = created.Budget.ID
		current.WriteBranch = true
		if err := svc.Perms().EnsureRunAuthorization(tx, &current, "pr-e2e-auth"); err != nil {
			return err
		}
		if err := tx.SaveRun(current); err != nil {
			return err
		}
		steps, err := tx.Steps(run.ID)
		if err != nil {
			return err
		}
		steps[0].Role = "engineer"
		steps[0].ReadOnly = false
		return tx.SaveStep(steps[0])
	}); err != nil {
		t.Fatal(err)
	}

	execBase := filepath.Join(t.TempDir(), "executions")
	execMgr := worktree.New(db, execBase, "engine-pr-owner")

	var qaRound1Req, qaRound2Req contract.Request
	engineerCalls := 0
	qaCalls := 0
	qaRound2Attempts := 0
	runner := &testRunner{run: func(ctx context.Context, request contract.Request, attempt int, execute contract.Execute, observe contract.Observe) error {
		if strings.Contains(request.System, "Current role=engineer") {
			engineerCalls++
			readOut, err := execute(ctx, "read_file", reviewTestJSON(t, map[string]any{"path": "service.go"}))
			if err != nil {
				return err
			}
			var meta struct {
				SHA256 string `json:"sha256"`
			}
			if err := json.Unmarshal([]byte(readOut), &meta); err != nil {
				return err
			}
			if engineerCalls == 1 {
				if _, err := execute(ctx, "write_file", reviewTestJSON(t, map[string]any{
					"path":            "service.go",
					"expected_sha256": meta.SHA256,
					"content":         "package svc\n\nfunc Name() string { return \"v2-buggy\" }\n",
				})); err != nil {
					return err
				}
				if _, err := execute(ctx, "submit_delivery", reviewTestJSON(t, map[string]any{
					"commit_subject":  "feat(svc): update service name",
					"summary_bullets": []string{"Update Name() return value for v2"},
				})); err != nil {
					return err
				}
				if _, err := execute(ctx, "handoff_task", reviewTestJSON(t, handoffInput{
					RequestID:     "eng-to-qa-r1",
					TargetAgentID: qaMember.ID,
					Task:          "请验证 service.go 的 v2 行为并编写测试。",
					Role:          "qa",
					Mode:          "relay",
				})); err != nil {
					return err
				}
				return observe("text", map[string]any{"text": "第一轮改动完成，交由 QA 验证。"})
			}
			if _, err := execute(ctx, "write_file", reviewTestJSON(t, map[string]any{
				"path":            "service.go",
				"expected_sha256": meta.SHA256,
				"content":         "package svc\n\nfunc Name() string { return \"v2-fixed\" }\n",
			})); err != nil {
				return err
			}
			if _, err := execute(ctx, "submit_delivery", reviewTestJSON(t, map[string]any{
				"commit_subject":  "feat(svc): fix service name to v2-fixed",
				"summary_bullets": []string{"Return v2-fixed from Name() and include QA test"},
			})); err != nil {
				return err
			}
			if _, err := execute(ctx, "handoff_task", reviewTestJSON(t, handoffInput{
				RequestID:     "eng-to-qa-r2",
				TargetAgentID: qaMember.ID,
				Task:          "已修复 Name() 返回值，请复验。",
				Role:          "qa",
				Mode:          "relay",
			})); err != nil {
				return err
			}
			return observe("text", map[string]any{"text": "已按 QA 反馈修复并交回复验。"})
		}

		qaCalls++
		if qaCalls == 1 {
			qaRound1Req = request
			if _, err := execute(ctx, "write_file", reviewTestJSON(t, map[string]any{
				"path":    "service_test.go",
				"content": "package svc\n\nimport \"testing\"\n\nfunc TestName(t *testing.T) {\n\tif got := Name(); got != \"v2-fixed\" {\n\t\tt.Fatalf(\"got %q, want v2-fixed\", got)\n\t}\n}\n",
			})); err != nil {
				return err
			}
			if _, err := execute(ctx, "submit_review_verdict", reviewTestJSON(t, map[string]any{
				"verdict": "changes_requested",
				"summary": "Name() returns v2-buggy instead of v2-fixed.",
				"blocking_issues": []map[string]any{{
					"category": "bug",
					"location": "service.go:Name",
					"evidence": "TestName fails because Name() returns v2-buggy instead of v2-fixed.",
				}},
			})); err != nil {
				return err
			}
			if _, err := execute(ctx, "handoff_task", reviewTestJSON(t, handoffInput{
				RequestID:     "qa-rework-r1",
				TargetAgentID: author.ID,
				Task:          "Name() 仍返回 v2-buggy，请改为 v2-fixed 并保持 service_test.go 通过。",
				Role:          "engineer",
				Mode:          "relay",
			})); err != nil {
				return err
			}
			return observe("text", map[string]any{"text": "已补充回归测试并打回修复。"})
		}

		qaRound2Attempts++
		if qaRound2Attempts == 1 {
			return &cliadapter.Failure{Kind: cliadapter.FailureProviderTransient, Reason: "transient upstream blip"}
		}
		qaRound2Req = request
		if runtime.GOOS == "darwin" {
			if _, err := execute(ctx, "run_test", reviewTestJSON(t, map[string]any{"toolchain": "go", "filter": "TestName"})); err != nil {
				return err
			}
		}
		if _, err := execute(ctx, "submit_review_verdict", reviewTestJSON(t, map[string]any{
			"verdict": "approved",
			"summary": "Name() returns v2-fixed and service_test.go is in place.",
		})); err != nil {
			return err
		}
		return observe("text", map[string]any{"text": "二轮复验通过。"})
	}}

	engine := Engine{
		Store:        db,
		Executions:   execMgr,
		Adapters:     managedClaudeChecker(),
		Runners:      map[string]contract.Runner{"claude": runner},
		Web:          testutil.Web{},
		RetryBackoff: time.Millisecond,
	}
	ctx, cancel := context.WithCancel(t.Context())
	if err := engine.Start(ctx); err != nil {
		cancel()
		t.Fatal(err)
	}
	result := awaitRun(t, db, run.ID)
	cancel()
	engine.Wait()

	if result.Status != "succeeded" {
		t.Fatalf("PR e2e run status=%s err=%q", result.Status, result.Error)
	}
	if qaRound2Attempts != 2 {
		t.Fatalf("expected QA round 2 transient retry (2 attempts), got %d", qaRound2Attempts)
	}

	reqText := func(req contract.Request) string {
		if len(req.Messages) == 0 || len(req.Messages[len(req.Messages)-1].Content) == 0 {
			return ""
		}
		return req.Messages[len(req.Messages)-1].Content[0].Text
	}
	r1Text := reqText(qaRound1Req)
	if !strings.Contains(r1Text, "QA hidden snapshot round 1") {
		t.Fatalf("QA round 1 request missing round 1 snapshot context:\n%s", r1Text)
	}
	r2Text := reqText(qaRound2Req)
	if !strings.Contains(r2Text, "QA hidden snapshot round 2") ||
		!strings.Contains(r2Text, "Incremental diff") ||
		!strings.Contains(r2Text, "v2-buggy") ||
		!strings.Contains(r2Text, "v2-fixed") ||
		!strings.Contains(r2Text, "service_test.go") {
		t.Fatalf("QA round 2 request missing incremental diff after transient retry:\n%s", r2Text)
	}

	var execRec domexec.WorkspaceExecution
	var taskRec domtask.Task
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		var readErr error
		if execRec, readErr = tx.Execution(result.ExecutionRef); readErr != nil {
			return readErr
		}
		taskRec, readErr = tx.Task(created.Task.ID)
		return readErr
	}); err != nil {
		t.Fatal(err)
	}
	if len(execRec.SnapshotOIDs) != 2 {
		t.Fatalf("transient retry inflated SnapshotOIDs: got %d (%v), want 2", len(execRec.SnapshotOIDs), execRec.SnapshotOIDs)
	}

	repeatSnap, err := execMgr.RecordPRSnapshot(t.Context(), result.ExecutionRef)
	if err != nil {
		t.Fatalf("repeat RecordPRSnapshot failed: %v", err)
	}
	if repeatSnap == nil || !slices.Equal(repeatSnap.SnapshotOIDs, execRec.SnapshotOIDs) {
		t.Fatalf("repeat RecordPRSnapshot on unchanged tree = %+v, want %v", repeatSnap, execRec.SnapshotOIDs)
	}

	if taskRec.PR == nil || taskRec.PR.HeadCommitSHA == "" {
		t.Fatalf("expected finalized PR draft with committed SHA, got %+v", taskRec.PR)
	}
	finalTree := runGitWorkflowTest(t, result.ExecutionRoot, "rev-parse", taskRec.PR.HeadCommitSHA+"^{tree}")
	proof := taskRec.PR.Verification
	if proof == nil || proof.TreeOID != finalTree || proof.VerifiedHeadSHA != "" ||
		proof.TestsPassed != (runtime.GOOS == "darwin") || proof.IndependentTestsPassed {
		t.Fatalf("test author counted as an independent verifier or test evidence lost: %+v", proof)
	}
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		steps, err := tx.Steps(result.ID)
		if err != nil {
			return err
		}
		reviews := domexec.RequiredReviews(steps)
		if len(reviews) != 1 || !reviews[0].ApprovedFor(result.ExecutionRef, finalTree, execRec.BaseRevision) {
			t.Fatalf("review of final commit lost after retry: %+v", reviews)
		}
		events, err := tx.EventsByType(result.ID, "review_verdict_submitted")
		if err != nil {
			return err
		}
		var verdict reviewVerdictRecord
		if len(events) != 2 || json.Unmarshal(events[1].Data, &verdict) != nil || verdict.TreeOID != finalTree ||
			verdict.AttemptID != reviews[0].ReviewEvidence.AttemptID || verdict.BaseOID != execRec.BaseRevision {
			t.Fatalf("review history does not match the verified candidate: %+v", verdict)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	committedFiles := runGitWorkflowTest(t, result.ExecutionRoot, "show", "--name-only", "--format=", taskRec.PR.HeadCommitSHA)
	if !strings.Contains(committedFiles, "service.go") || !strings.Contains(committedFiles, "service_test.go") {
		t.Fatalf("finalized PR commit missing QA test or code fix:\n%s", committedFiles)
	}

	commitRes, err := execMgr.CommitPRCandidate(t.Context(), result.ExecutionRef, created.Task.ID, "feat(svc): verify QA test inclusion", false)
	if err != nil {
		t.Fatalf("CommitPRCandidate failed: %v", err)
	}
	if !commitRes.HasChanges || !slices.Contains(commitRes.ChangedPaths, "service.go") || !slices.Contains(commitRes.ChangedPaths, "service_test.go") {
		t.Fatalf("CommitPRCandidate ChangedPaths = %v, want service.go and service_test.go", commitRes.ChangedPaths)
	}

	tinyQA := qaMember
	tinyQA.ContextSize = 100
	_, budgetErr := engine.buildRequestWithSkills(
		t.Context(), result,
		domexec.Step{ID: domid.NewID(), RunID: result.ID, AgentID: tinyQA.ID, Role: "qa", Instruction: "review"},
		tinyQA, nil, "",
		managedClaudeChecker().connection, managedClaudeChecker().adapter,
		domconv.Message{ID: domid.NewID(), RunID: result.ID}, Handoff{}, nil, nil, nil, nil, nil,
		domexec.Attempt{}, engine.stepSkillView(result),
		strings.Repeat("diff-line-overflow ", 400),
	)
	if cliadapter.FailureKindOf(budgetErr) != cliadapter.FailureHostInputLimit {
		t.Fatalf("buildRequestWithSkills budget err = %v, want %s", budgetErr, cliadapter.FailureHostInputLimit)
	}
}
