package permissionsvc

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func seedPendingPermissionFixture(t *testing.T) (*store.Store, *Service, domperm.ToolPermissionRequest) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	svc := New(db)
	root := t.TempDir()
	ws := domws.Workspace{ID: "ws-1", Name: "Demo", Root: root, Revision: 1, CreatedAt: domid.Now()}
	ag := domws.Agent{ID: "ag-1", DisplayName: "Dev", Handle: "dev", Executor: "claude", Model: "default", Revision: 1}
	th := domconv.Thread{ID: "th-1", WorkspaceID: ws.ID, ContinuityScopeID: "scope-1", CoordinatorID: ag.ID, AgentIDs: []string{ag.ID}, Revision: 1, UpdatedAt: domid.Now()}
	run := domexec.Run{ID: "run-1", WorkspaceID: ws.ID, ThreadID: th.ID, CoordinatorID: ag.ID, Status: "running", CreatedAt: domid.Now()}
	step := domexec.Step{ID: "step-1", RunID: run.ID, AgentID: ag.ID, Role: "responder", Status: "running"}
	att := domexec.Attempt{ID: "att-1", RunID: run.ID, StepID: step.ID, Number: 1, Status: "running", StartedAt: domid.Now()}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(ws); err != nil {
			return err
		}
		if err := tx.SaveAgent(ag); err != nil {
			return err
		}
		if err := tx.SaveMember(domws.WorkspaceMember{WorkspaceID: ws.ID, AgentID: ag.ID, Enabled: true, Revision: 1}); err != nil {
			return err
		}
		if err := tx.SaveThread(th); err != nil {
			return err
		}
		if err := tx.InsertRun(run, "k-1", "h-1"); err != nil {
			return err
		}
		if err := tx.SaveStep(step); err != nil {
			return err
		}
		return tx.SaveAttempt(att)
	}); err != nil {
		t.Fatal(err)
	}
	req, err := svc.RequestToolPermission(t.Context(), CreatePermissionRequestInput{
		ThreadID: th.ID, WorkspaceID: ws.ID, RunID: run.ID, StepID: step.ID, AttemptID: att.ID,
		MemberID: ag.ID, MemberName: ag.DisplayName, ToolCallID: "call-1",
		Origin: domperm.OriginHost, Adapter: "claude", Action: "write", ToolName: "write_file",
		NormalizedResourceScope: filepath.Join(root, "out.txt"),
		Arguments:               json.RawMessage(`{"path":"out.txt","content":"hi"}`),
		Reason:                  "write file",
	})
	if err != nil {
		t.Fatal(err)
	}
	return db, svc, req
}

func TestWaitForDecisionWakesImmediatelyOnDecide(t *testing.T) {
	_, svc, req := seedPendingPermissionFixture(t)

	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()

	type result struct {
		req     domperm.ToolPermissionRequest
		err     error
		elapsed time.Duration
	}
	done := make(chan result, 1)
	go func() {
		start := time.Now()
		// 10s fallback proves wakeup comes from the in-memory channel, not SQLite polling.
		got, err := svc.WaitForDecision(ctx, req.ID, 10*time.Second)
		done <- result{req: got, err: err, elapsed: time.Since(start)}
	}()

	time.Sleep(15 * time.Millisecond)
	decideStart := time.Now()
	if _, err := svc.DecidePermissionRequest(t.Context(), req.ID, req.Revision, DecisionInput{
		Decision:  domperm.DecisionAllowOnce,
		RequestID: "decide-req-12345678",
	}); err != nil {
		t.Fatal(err)
	}

	res := <-done
	if res.err != nil {
		t.Fatalf("WaitForDecision returned error: %v", res.err)
	}
	if res.req.Status != domperm.PermissionAllowedOnce {
		t.Fatalf("status=%q want %q", res.req.Status, domperm.PermissionAllowedOnce)
	}
	if latency := time.Since(decideStart); latency > 200*time.Millisecond {
		t.Fatalf("channel wakeup took %v, expected immediate wakeup (<200ms)", latency)
	}
}

func TestWaitForDecisionWakesImmediatelyOnEpochChange(t *testing.T) {
	_, svc, req := seedPendingPermissionFixture(t)

	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		_, err := svc.WaitForDecision(ctx, req.ID, 10*time.Second)
		done <- err
	}()

	time.Sleep(15 * time.Millisecond)
	settings, err := svc.Settings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	mode := domperm.ExecutionFullAccess
	if settings.ExecutionMode == domperm.ExecutionFullAccess {
		mode = domperm.ExecutionWorkspaceAutonomous
	}
	changeStart := time.Now()
	if _, err := svc.UpdateSettings(t.Context(), settings.Revision, SettingsPatch{ExecutionMode: &mode}); err != nil {
		t.Fatal(err)
	}

	err = <-done
	if err != nil && !errors.Is(err, ErrPermissionExpired) {
		t.Fatalf("unexpected error after epoch transition: %v", err)
	}
	if latency := time.Since(changeStart); latency > 200*time.Millisecond {
		t.Fatalf("epoch-change wakeup took %v, expected immediate wakeup (<200ms)", latency)
	}
}

func TestCancelPermissionRequestCancelsPendingAndWakesWaiter(t *testing.T) {
	db, svc, req := seedPendingPermissionFixture(t)

	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()

	type result struct {
		req domperm.ToolPermissionRequest
		err error
	}
	done := make(chan result, 1)
	go func() {
		got, err := svc.WaitForDecision(ctx, req.ID, 10*time.Second)
		done <- result{req: got, err: err}
	}()

	time.Sleep(15 * time.Millisecond)
	cancelStart := time.Now()
	if err := svc.CancelPermissionRequest(t.Context(), req.ID); err != nil {
		t.Fatal(err)
	}

	res := <-done
	if res.err != nil {
		t.Fatalf("WaitForDecision returned error: %v", res.err)
	}
	if res.req.Status != domperm.PermissionCanceled {
		t.Fatalf("status = %q, want %q", res.req.Status, domperm.PermissionCanceled)
	}
	if latency := time.Since(cancelStart); latency > 200*time.Millisecond {
		t.Fatalf("cancel wakeup took %v, expected immediate wakeup (<200ms)", latency)
	}

	// Re-canceling an already-canceled request must be an idempotent no-op.
	if err := svc.CancelPermissionRequest(t.Context(), req.ID); err != nil {
		t.Fatalf("idempotent cancel failed: %v", err)
	}
	var persisted domperm.ToolPermissionRequest
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		var err error
		persisted, err = tx.PermissionRequest(req.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if persisted.Status != domperm.PermissionCanceled || persisted.Revision != req.Revision+1 {
		t.Fatalf("persisted request = %+v, want canceled rev=%d", persisted, req.Revision+1)
	}
}
