package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/AcSunday/cocogem/internal/app/permissionsvc"
	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"

	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	toolexec "github.com/AcSunday/cocogem/internal/tool/exec"
	"github.com/AcSunday/cocogem/internal/tool/registry"

	// These review regressions exercise the real stepRuntime dispatcher and durable
	// admission records. Only synthetic bytes and commands in t.TempDir are used.
	// They do not call a model, native CLI, network, or the user's running server.
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
)

type reviewEffectFixture struct {
	runtime *stepRuntime
	db      *store.Store
	service *tasksvc.Service
	root    string
	outside string
}

func newReviewEffectFixture(t *testing.T, mode string) reviewEffectFixture {
	t.Helper()
	db := openDeliveryStore(t)
	area := t.TempDir()
	root, outside := filepath.Join(area, "workspace"), filepath.Join(area, "external.txt")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outside, []byte("PUBLIC_EXACT_EXTERNAL_READ_PROOF"), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	outside, err = filepath.EvalSymlinks(outside)
	if err != nil {
		t.Fatal(err)
	}
	source, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	workspace := domws.Workspace{ID: "review-effect-workspace", Name: "Review fixture", Root: source, Revision: 1}
	member := domws.Agent{
		ID: "review-effect-member", WorkspaceID: workspace.ID, DisplayName: "Fixture member", Handle: "review-effect-member",
		Revision: 1,
	}
	thread := domconv.Thread{ID: "review-effect-thread", WorkspaceID: workspace.ID, CoordinatorID: member.ID, AgentIDs: []string{member.ID}, Revision: 1, UpdatedAt: domid.Now()}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(workspace); err != nil {
			return err
		}
		if err := tx.SaveAgent(member); err != nil {
			return err
		}
		if err := tx.SaveThread(thread); err != nil {
			return err
		}
		settings, err := tx.Settings()
		if err != nil {
			return err
		}
		settings.ExecutionMode, settings.Revision = mode, settings.Revision+1
		return tx.SaveSettings(settings)
	}); err != nil {
		t.Fatal(err)
	}
	service := tasksvc.New(db, nil)
	created, err := service.CreateTask(t.Context(), tasksvc.CreateTaskInput{
		WorkspaceID: workspace.ID, ThreadID: thread.ID, OwnerMemberID: member.ID,
		Goal:            "Read the exact authorized fixture or execute the exact temporary command",
		AllowedActions:  []string{"read", "write", "run_test", "execute", "network", "collaborate", "publish_artifact", "native_read", "native_write", "native_execute"},
		SourceMessageID: "review-effect-user-message", AcceptedBy: "user",
	})
	if err != nil {
		t.Fatal(err)
	}
	run := domexec.Run{
		ID: "review-effect-run", WorkspaceID: workspace.ID, Workspace: workspace, ThreadID: thread.ID,
		TaskID: created.Task.ID, TaskRevision: 1, BudgetAccountID: created.Budget.ID,
		ExecutionRoot: root, TaskDirectory: root, Status: "running", CreatedAt: domid.Now(),
		Agents: []domws.Agent{member}, CoordinatorID: member.ID,
		Input: domexec.RunInput{Message: "Perform the authorized fixture operation", ResearchScope: "auto"},
	}
	step := domexec.Step{ID: "review-effect-step", RunID: run.ID, AgentID: member.ID, AgentName: member.DisplayName, Role: "engineer", Status: "running"}
	attempt := domexec.Attempt{ID: "review-effect-attempt", RunID: run.ID, StepID: step.ID, Number: 1, Status: "running", StartedAt: domid.Now()}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := service.Perms().EnsureRunAuthorization(tx, &run, "review-effect-user-message"); err != nil {
			return err
		}
		if err := tx.ReserveTaskRun(&run); err != nil {
			return err
		}
		if err := tx.TaskRunStarted(&run); err != nil {
			return err
		}
		if err := tx.InsertRun(run, "review-effect-run-key", "review-effect-run-digest"); err != nil {
			return err
		}
		if err := tx.SaveStep(step); err != nil {
			return err
		}
		return tx.SaveAttempt(attempt)
	}); err != nil {
		t.Fatal(err)
	}
	engine := &Engine{Store: db, Permissions: service.Perms(), Tasks: service, AllowedModels: []string{""}, Limits: DefaultLimits()}
	// A zero messageWriter is enough because these operations emit no text;
	// SnapshotError still checks a real mutex and its persistence error state.
	runtime := &stepRuntime{
		ctx: t.Context(), stepCtx: t.Context(), engine: engine,
		run: run, step: step, attempt: attempt, agent: member,
		allowed: append([]string{}, registry.AllNames...), writer: &messageWriter{},
		nativeCaptured: map[string]bool{},
	}
	return reviewEffectFixture{runtime: runtime, db: db, service: service, root: root, outside: outside}
}

type reviewEffectOutcome struct {
	output string
	err    error
}

// A realistic browser answer loop. It observes persisted pending requests and
// decides them through the project service. If a receipt leads to a second
// prompt, the test sees the second durable request rather than auto-answering it.
func reviewEffectWaitRequest(t *testing.T, f reviewEffectFixture, ctx context.Context, excluded map[string]bool, done <-chan reviewEffectOutcome) domperm.ToolPermissionRequest {
	t.Helper()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		requests, err := f.service.Perms().ThreadPermissionRequests(ctx, f.runtime.run.ThreadID, 200)
		if err != nil {
			t.Fatal(err)
		}
		for _, request := range requests {
			if request.Status == domperm.PermissionPending && !excluded[request.ID] {
				return request
			}
		}
		select {
		case outcome := <-done:
			t.Fatalf("tool returned before an authorization prompt: output=%q err=%v", outcome.output, outcome.err)
		case <-ctx.Done():
			t.Fatal("timed out waiting for an execution-bound authorization prompt")
		case <-ticker.C:
		}
	}
}

func reviewEffectApprove(t *testing.T, f reviewEffectFixture, request domperm.ToolPermissionRequest) {
	t.Helper()
	if _, err := f.service.Perms().DecidePermissionRequest(t.Context(), request.ID, request.Revision, permissionsvc.DecisionInput{
		Decision: domperm.DecisionAllowOnce, RequestID: "review-effect-decision-" + request.ID,
	}); err != nil {
		t.Fatal(err)
	}
}

func reviewEffectAdmission(t *testing.T, f reviewEffectFixture, request domperm.ToolPermissionRequest, callID string) domperm.ToolInvocationAdmission {
	t.Helper()
	var admission domperm.ToolInvocationAdmission
	if err := f.db.Read(t.Context(), func(tx *store.Tx) error {
		var err error
		admission, err = tx.AdmissionByRequestCall(request.ID, callID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return admission
}

// A01: approving an outside read has to make those exact bytes readable. Merely
// returning an error from the old root-only dispatcher is not a valid approval.
func TestReviewWorkflowExternalReadExecutesAfterOneApproval(t *testing.T) {
	f := newReviewEffectFixture(t, domperm.ExecutionWorkspaceAutonomous)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	raw, _ := json.Marshal(map[string]any{"path": f.outside})
	done := make(chan reviewEffectOutcome, 1)
	go func() {
		output, err := f.runtime.executeTool(contract.WithToolCall(ctx, "review-external-read"), "read_file", raw)
		done <- reviewEffectOutcome{output, err}
	}()
	request := reviewEffectWaitRequest(t, f, ctx, nil, done)
	reviewEffectApprove(t, f, request)
	var outcome reviewEffectOutcome
	select {
	case outcome = <-done:
	case <-ctx.Done():
		t.Fatal("approved exact read did not return")
	}
	if outcome.err != nil || !strings.Contains(outcome.output, "PUBLIC_EXACT_EXTERNAL_READ_PROOF") {
		t.Errorf("approved exact external read did not produce the bytes: output=%q err=%v", outcome.output, outcome.err)
	}
	admission := reviewEffectAdmission(t, f, request, "review-external-read")
	if outcome.err == nil && admission.Status != domperm.AdmissionCompleted {
		t.Errorf("successful read admission was not completed: %+v", admission)
	}
	if outcome.err != nil && admission.Status == domperm.AdmissionCompleted {
		t.Errorf("failed approved read was falsely audited as completed: %+v", admission)
	}
}

// A02: approval authorizes an exact outside command without changing the global
// mode, but the command still requires a verified sandbox to execute.
func TestReviewWorkflowOutsideCommandRequiresApprovalAndSandbox(t *testing.T) {
	f := newReviewEffectFixture(t, domperm.ExecutionWorkspaceAutonomous)
	// The workspace itself is autonomous, so the outside target is the case that
	// still requires a decision.
	marker := filepath.Join(filepath.Dir(f.root), "approved-command-marker")
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	raw, _ := json.Marshal(map[string]any{"argv": []string{"/usr/bin/touch", marker}, "cwd": ".", "timeout_seconds": 1})
	done := make(chan reviewEffectOutcome, 1)
	go func() {
		output, err := f.runtime.executeTool(contract.WithToolCall(ctx, "review-controlled-command"), "run_command", raw)
		done <- reviewEffectOutcome{output, err}
	}()
	request := reviewEffectWaitRequest(t, f, ctx, nil, done)
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("command effect happened before its approval")
	}
	reviewEffectApprove(t, f, request)
	var outcome reviewEffectOutcome
	select {
	case outcome = <-done:
	case <-ctx.Done():
		t.Fatal("approved controlled command did not finish")
	}
	admission := reviewEffectAdmission(t, f, request, "review-controlled-command")
	if runtime.GOOS == "darwin" {
		if outcome.err != nil {
			t.Fatalf("approved controlled command failed: %v", outcome.err)
		}
		if _, err := os.Stat(marker); err != nil {
			t.Errorf("approved command did not produce its actual temporary marker: %v", err)
		}
		if admission.Status != domperm.AdmissionCompleted {
			t.Errorf("successful command was not audited as completed: %+v", admission)
		}
	} else {
		if !errors.Is(outcome.err, toolexec.ErrSandboxUnavailable) {
			t.Fatalf("approved command without a verified sandbox = %v", outcome.err)
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Errorf("command produced an effect without a verified sandbox: %v", err)
		}
		if admission.Status != domperm.AdmissionFailed {
			t.Errorf("blocked command was not audited as failed: %+v", admission)
		}
	}
	var settings domws.Settings
	if err := f.db.Read(t.Context(), func(tx *store.Tx) error {
		var err error
		settings, err = tx.Settings()
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if settings.ExecutionMode != domperm.ExecutionWorkspaceAutonomous || f.runtime.run.EffectiveExecutionMode != domperm.ExecutionWorkspaceAutonomous {
		t.Fatal("single operation approval changed the entire mode")
	}
}

// A03: a tool error after an approval is a failed/unknown admission, never a
// completed one. The nonexistent temporary file cannot accidentally be read.
func TestReviewWorkflowFailedApprovedReadIsNotAuditedAsCompleted(t *testing.T) {
	f := newReviewEffectFixture(t, domperm.ExecutionWorkspaceAutonomous)
	missing := filepath.Join(filepath.Dir(f.outside), "missing.txt")
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	raw, _ := json.Marshal(map[string]any{"path": missing})
	done := make(chan reviewEffectOutcome, 1)
	go func() {
		output, err := f.runtime.executeTool(contract.WithToolCall(ctx, "review-failed-read"), "read_file", raw)
		done <- reviewEffectOutcome{output, err}
	}()
	request := reviewEffectWaitRequest(t, f, ctx, nil, done)
	reviewEffectApprove(t, f, request)
	select {
	case outcome := <-done:
		if outcome.err == nil {
			t.Fatal("missing file unexpectedly read successfully")
		}
	case <-ctx.Done():
		t.Fatal("approved failing read did not finish")
	}
	admission := reviewEffectAdmission(t, f, request, "review-failed-read")
	if admission.Status != domperm.AdmissionFailed && admission.Status != domperm.AdmissionUnknown {
		t.Fatalf("tool error was recorded as a successful effect: %+v", admission)
	}
}

// A04: request_tool_access approval must bind to the next exact real operation.
// A second durable prompt is a failure, even if the UI could answer it again.
func TestReviewWorkflowPreApprovalIsConsumedByTheRealCallWithoutAnotherPrompt(t *testing.T) {
	f := newReviewEffectFixture(t, domperm.ExecutionWorkspaceAutonomous)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	arguments, _ := json.Marshal(map[string]any{"path": f.outside})
	raw, _ := json.Marshal(map[string]any{
		"action": "read", "tool_name": "read_file", "scope": f.outside,
		"arguments": json.RawMessage(arguments), "reason": "Read the explicitly requested temporary external document",
	})
	preDone := make(chan reviewEffectOutcome, 1)
	go func() {
		output, err := f.runtime.executeTool(contract.WithToolCall(ctx, "review-preapproval"), "request_tool_access", raw)
		preDone <- reviewEffectOutcome{output, err}
	}()
	request := reviewEffectWaitRequest(t, f, ctx, nil, preDone)
	reviewEffectApprove(t, f, request)
	select {
	case outcome := <-preDone:
		if outcome.err != nil {
			t.Fatalf("pre-approval call failed: %v", outcome.err)
		}
	case <-ctx.Done():
		t.Fatal("pre-approval did not return its receipt")
	}
	done := make(chan reviewEffectOutcome, 1)
	go func() {
		output, err := f.runtime.executeTool(contract.WithToolCall(ctx, "review-real-read"), "read_file", arguments)
		done <- reviewEffectOutcome{output, err}
	}()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case outcome := <-done:
			if outcome.err != nil || !strings.Contains(outcome.output, "PUBLIC_EXACT_EXTERNAL_READ_PROOF") {
				t.Fatalf("approved real operation did not produce its exact bytes: output=%q err=%v", outcome.output, outcome.err)
			}
			return
		case <-ctx.Done():
			t.Fatal("approved real operation did not finish")
		case <-ticker.C:
			requests, err := f.service.Perms().ThreadPermissionRequests(ctx, f.runtime.run.ThreadID, 200)
			if err != nil {
				t.Fatal(err)
			}
			for _, pending := range requests {
				if pending.Status == domperm.PermissionPending {
					t.Fatalf("one user decision produced another approval prompt: original=%s new=%+v", request.ID, pending)
				}
			}
		}
	}
}

// A05: simultaneous calls on one member runtime keep their own admission
// identities and terminal outcomes. Both use read-only temporary fixtures.
func TestReviewWorkflowConcurrentApprovedReadsKeepIndependentOutcomes(t *testing.T) {
	f := newReviewEffectFixture(t, domperm.ExecutionWorkspaceAutonomous)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	missing := filepath.Join(filepath.Dir(f.outside), "missing-concurrent.txt")
	paths := []string{f.outside, missing}
	expectedDigests := map[string]string{}
	results := make(chan struct {
		id string
		reviewEffectOutcome
	}, 2)
	for index, path := range paths {
		id := fmt.Sprintf("review-concurrent-%d", index)
		raw, _ := json.Marshal(map[string]any{"path": path})
		expectedDigests[id] = permissionsvc.DigestArguments(raw)
		go func() {
			output, err := f.runtime.executeTool(contract.WithToolCall(ctx, id), "read_file", raw)
			results <- struct {
				id string
				reviewEffectOutcome
			}{id, reviewEffectOutcome{output, err}}
		}()
	}
	requests := map[string]domperm.ToolPermissionRequest{}
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for len(requests) < 2 {
		items, err := f.service.Perms().ThreadPermissionRequests(ctx, f.runtime.run.ThreadID, 200)
		if err != nil {
			t.Fatal(err)
		}
		for _, request := range items {
			if request.Status == domperm.PermissionPending {
				requests[request.ToolCallID] = request
			}
		}
		select {
		case result := <-results:
			t.Fatalf("call returned without independent approval: id=%s output=%q err=%v", result.id, result.output, result.err)
		case <-ctx.Done():
			t.Fatal("concurrent operations did not receive two independent prompts")
		case <-ticker.C:
		}
	}
	for _, id := range []string{"review-concurrent-0", "review-concurrent-1"} {
		request, exists := requests[id]
		if !exists {
			t.Fatalf("the requests were bound to shared call state: %+v", requests)
		}
		reviewEffectApprove(t, f, request)
	}
	for range 2 {
		select {
		case result := <-results:
			admission := reviewEffectAdmission(t, f, requests[result.id], result.id)
			if admission.ToolCallID != result.id || admission.ArgumentsDigest != expectedDigests[result.id] {
				t.Errorf("concurrent call used another operation's admission: result=%+v admission=%+v", result, admission)
			}
			if result.id == "review-concurrent-0" {
				if result.err != nil || !strings.Contains(result.output, "PUBLIC_EXACT_EXTERNAL_READ_PROOF") || admission.Status != domperm.AdmissionCompleted {
					t.Errorf("successful approved operation was lost or mis-audited: result=%+v admission=%+v", result, admission)
				}
			} else if result.err == nil || admission.Status == domperm.AdmissionCompleted {
				t.Errorf("failed concurrent operation was mis-audited: result=%+v admission=%+v", result, admission)
			}
		case <-ctx.Done():
			t.Fatal("approved concurrent reads did not finish")
		}
	}
}
