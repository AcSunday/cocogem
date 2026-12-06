package engine

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	tooldoc "github.com/AcSunday/cocogem/internal/tool/doc"

	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func TestAnalyzeCSVProjectToolUsesHostBoundAttempt(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	run := seedCustomRun(t, db, []customStepSpec{{Agent: 0, Role: "responder", Instruction: "analyze the captured CSV"}})
	created := attachSessionTask(t, db, &run)
	var step domexec.Step
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		steps, err := tx.Steps(run.ID)
		if err == nil && len(steps) == 1 {
			step = steps[0]
		}
		return err
	}); err != nil || step.ID == "" {
		t.Fatalf("load analysis step: %+v, %v", step, err)
	}
	run.GrantActions = append(slices.Clone(run.GrantActions), "publish_artifact")
	tools := projectTools(run)
	found := false
	for _, tool := range tools {
		found = found || tool.Name == "analyze_csv"
		switch tool.Name {
		case "save_claim", "save_memory", "send_task_message", "yield_run", "save_dataset":
			t.Fatalf("retired M3 tool %q was still exposed by projectTools", tool.Name)
		}
	}
	if !found {
		t.Fatal("publish_artifact run was not offered analyze_csv")
	}

	raw := []byte("name,amount\nalpha,2\nbeta,6\n")
	digest := sha256.Sum256(raw)
	hash := hex.EncodeToString(digest[:])
	source := domconv.Source{
		ID: "workflow-csv-source", WorkspaceID: run.WorkspaceID, ThreadID: run.ThreadID, RunID: run.ID,
		Kind: "csv", OriginalContent: base64.StdEncoding.EncodeToString(raw), OriginalDigest: hash, SHA256: hash,
		ParseStatus: "parsed", ParserVersion: "csv-v1", SourceLocator: "row:N; column:M",
		CaptureStepID: step.ID, Visibility: "project", CapturedAt: domid.Now(),
	}
	session := domexec.ExecutionSession{
		ID: "workflow-csv-session", TaskID: created.Task.ID, MemberID: step.AgentID, Status: "fresh_only",
		VisibilityEpoch: 1, ExposedRefs: []string{}, CreatedAt: domid.Now(), UpdatedAt: domid.Now(),
	}
	emptyExposureDigest := sha256.Sum256([]byte(""))
	session.ExposureDigest = hex.EncodeToString(emptyExposureDigest[:])
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveRun(run); err != nil {
			return err
		}
		if err := tx.SaveSource(source); err != nil {
			return err
		}
		return tx.SaveSession(session)
	}); err != nil {
		t.Fatal(err)
	}
	attempt := domexec.Attempt{
		ID: "workflow-csv-attempt", RunID: run.ID, StepID: step.ID, Number: 1, Status: "running",
		ExecutionSessionRef: session.ID, StartedAt: domid.Now(),
	}
	if err := db.Write(t.Context(), func(tx *store.Tx) error { return tx.SaveAttempt(attempt) }); err != nil {
		t.Fatal(err)
	}
	runtime := &stepRuntime{engine: &Engine{Store: db, Fallback: nativeRunnerFunc(nil)}, run: run, step: step, attempt: attempt}
	encoded, err := runtime.executeTool(t.Context(), "analyze_csv", json.RawMessage(`{"source_id":"workflow-csv-source","column":"amount","request_id":"workflow-csv-request"}`))
	if err != nil {
		t.Fatalf("analyze_csv tool failed: %v", err)
	}
	if !runtime.mutated.Load() {
		t.Fatal("successful analysis did not mark durable mutation")
	}
	var result tooldoc.CSVAnalysisView
	if err := json.Unmarshal([]byte(encoded), &result); err != nil {
		t.Fatal(err)
	}
	if result.Execution.TaskID != created.Task.ID || result.Execution.LeaseOwner != attempt.ID || result.Chart.RunID != run.ID || result.Chart.StepID != step.ID {
		t.Fatalf("tool did not bind host execution identity: %+v", result)
	}
}
