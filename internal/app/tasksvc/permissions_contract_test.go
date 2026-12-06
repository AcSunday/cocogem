package tasksvc

import (
	"context"
	"encoding/json"
	"github.com/AcSunday/cocogem/internal/app/permissionsvc"
	"os"
	"path/filepath"
	"testing"
	"time"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	"github.com/AcSunday/cocogem/internal/security/pathscope"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"

	// These are behavioral review regressions, intended to be copied next to
	// permissions.go after the integration APIs settle. They reuse setup from
	// service_test.go, and operate only on t.TempDir SQLite/filesystem fixtures.
	// No native CLI or real provider is invoked.
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
)

type reviewPermissionFixture struct {
	db      *store.Store
	service *Service
	run     domexec.Run
	step    domexec.Step
	attempt domexec.Attempt
	root    string
	outside string
}

func newReviewPermissionFixture(t *testing.T, mode string) reviewPermissionFixture {
	t.Helper()
	db, service, thread := setup(t)
	root, outside := t.TempDir(), filepath.Join(t.TempDir(), "external.txt")
	member := domws.Agent{
		ID: "owner", WorkspaceID: thread.WorkspaceID, DisplayName: "Owner",
		Handle: "owner", Revision: 1,
	}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		workspace, err := tx.Workspace(thread.WorkspaceID)
		if err != nil {
			return err
		}
		workspace.Root = root
		if err := tx.SaveWorkspace(workspace); err != nil {
			return err
		}
		if err := tx.SaveAgent(member); err != nil {
			return err
		}
		settings, err := tx.Settings()
		if err != nil {
			return err
		}
		settings.ExecutionMode = mode
		settings.Revision++
		return tx.SaveSettings(settings)
	}); err != nil {
		t.Fatal(err)
	}
	created, err := service.CreateTask(t.Context(), CreateTaskInput{
		WorkspaceID: thread.WorkspaceID, ThreadID: thread.ID,
		OwnerMemberID: member.ID, Goal: "Execute the explicitly authorized review fixture",
		AllowedActions:  []string{"read", "write", "run_test", "execute", "network", "collaborate", "publish_artifact", "native_read", "native_write", "native_execute"},
		SourceMessageID: "review-user-message", AcceptedBy: "user",
	})
	if err != nil {
		t.Fatal(err)
	}
	run := domexec.Run{
		ID: "review-run", WorkspaceID: thread.WorkspaceID, ThreadID: thread.ID,
		TaskID: created.Task.ID, TaskRevision: created.Task.CurrentRevision,
		BudgetAccountID: created.Budget.ID,
		Input:           domexec.RunInput{Message: "Execute the fixture inside its explicit permission boundary"},
		Agents:          []domws.Agent{member}, CoordinatorID: member.ID,
		Status: "running", CreatedAt: domid.Now(),
	}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		workspace, err := tx.Workspace(thread.WorkspaceID)
		if err != nil {
			return err
		}
		run.Workspace = workspace
		if err := service.Perms().EnsureRunAuthorization(tx, &run, "review-user-message"); err != nil {
			return err
		}
		if err := tx.ReserveTaskRun(&run); err != nil {
			return err
		}
		if err := tx.TaskRunStarted(&run); err != nil {
			return err
		}
		return tx.InsertRun(run, "review-run-key", "review-run-digest")
	}); err != nil {
		t.Fatal(err)
	}
	f := reviewPermissionFixture{db: db, service: service, run: run, root: root, outside: outside}
	f.step, f.attempt = reviewSaveStepAttempt(t, db, run, "review-step", "review-attempt", 1)
	return f
}

func reviewSaveStepAttempt(t *testing.T, db *store.Store, run domexec.Run, stepID, attemptID string, number int) (domexec.Step, domexec.Attempt) {
	t.Helper()
	step := domexec.Step{ID: stepID, RunID: run.ID, AgentID: "owner", AgentName: "Owner", Role: "engineer", Status: "running"}
	attempt := domexec.Attempt{ID: attemptID, RunID: run.ID, StepID: step.ID, Number: number, Status: "running", StartedAt: domid.Now()}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveStep(step); err != nil {
			return err
		}
		return tx.SaveAttempt(attempt)
	}); err != nil {
		t.Fatal(err)
	}
	return step, attempt
}

func (f reviewPermissionFixture) requestInput(t *testing.T) permissionsvc.CreatePermissionRequestInput {
	t.Helper()
	arguments, err := json.Marshal(map[string]any{"argv": []string{"fixture-command", f.outside}})
	if err != nil {
		t.Fatal(err)
	}
	return permissionsvc.CreatePermissionRequestInput{
		ThreadID: f.run.ThreadID, WorkspaceID: f.run.WorkspaceID, RunID: f.run.ID,
		StepID: f.step.ID, AttemptID: f.attempt.ID, MemberID: "owner", MemberName: "Owner",
		ToolCallID: "native-1", Origin: domperm.OriginNative, Adapter: "review-fixture",
		Action: "execute", ToolName: "run_command", NormalizedResourceScope: f.outside,
		Arguments: arguments, Reason: "Explicit fixture request", RequestID: "review-origin-request-1",
	}
}

func reviewRequest(t *testing.T, f reviewPermissionFixture, input permissionsvc.CreatePermissionRequestInput) domperm.ToolPermissionRequest {
	t.Helper()
	request, err := f.service.Perms().RequestToolPermission(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	return request
}

func reviewApprove(t *testing.T, f reviewPermissionFixture, request domperm.ToolPermissionRequest, decision string) domperm.ToolPermissionRequest {
	t.Helper()
	approved, err := f.service.Perms().DecidePermissionRequest(t.Context(), request.ID, request.Revision, permissionsvc.DecisionInput{
		Decision: decision, RequestID: "review-decision-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	return approved
}

// (a) CLI-owned ids restart at native-1 per invocation, including concurrent
// member steps in the same Run. Only the identical operation may deduplicate.
func TestReviewPermissionRequestIdentityIncludesStepAttemptAndArguments(t *testing.T) {
	t.Run("exact duplicate returns the original request", func(t *testing.T) {
		f := newReviewPermissionFixture(t, domperm.ExecutionWorkspaceAutonomous)
		input := f.requestInput(t)
		first := reviewRequest(t, f, input)
		replayed := reviewRequest(t, f, input)
		if replayed.ID != first.ID {
			t.Fatalf("identical operation created another request: %s != %s", replayed.ID, first.ID)
		}
	})
	for _, kind := range []string{"other step", "other attempt"} {
		t.Run(kind, func(t *testing.T) {
			f := newReviewPermissionFixture(t, domperm.ExecutionWorkspaceAutonomous)
			input := f.requestInput(t)
			first := reviewRequest(t, f, input)
			if kind == "other step" {
				step, attempt := reviewSaveStepAttempt(t, f.db, f.run, "review-step-2", "review-attempt-2", 1)
				input.StepID, input.AttemptID = step.ID, attempt.ID
			} else {
				if err := f.db.Write(t.Context(), func(tx *store.Tx) error {
					ended := f.attempt
					ended.Status, ended.FinishedAt = "canceled", domid.Now()
					return tx.SaveAttempt(ended)
				}); err != nil {
					t.Fatal(err)
				}
				_, attempt := reviewSaveStepAttempt(t, f.db, f.run, f.step.ID, "review-attempt-2", 2)
				input.AttemptID = attempt.ID
			}
			input.RequestID = "review-origin-request-2"
			second := reviewRequest(t, f, input)
			if second.ID == first.ID || second.StepID != input.StepID || second.AttemptID != input.AttemptID {
				t.Fatalf("native-1 from a different invocation reused %+v instead of %+v", second, input)
			}
		})
	}
	t.Run("changed arguments under the same call identity conflict", func(t *testing.T) {
		f := newReviewPermissionFixture(t, domperm.ExecutionWorkspaceAutonomous)
		input := f.requestInput(t)
		reviewRequest(t, f, input)
		input.Arguments = json.RawMessage(`{"argv":["fixture-command","different-target"]}`)
		if _, err := f.service.Perms().RequestToolPermission(t.Context(), input); err == nil {
			t.Fatal("a reused call identity with changed effect arguments was accepted")
		}
	})
}

// (b) At-most-once is a property of the one authorized request, not of any
// caller-chosen suffix appended to that request.
func TestReviewPermissionAllowanceCannotBeConsumedByAnotherInvocation(t *testing.T) {
	for _, kind := range []string{"other call", "other step and attempt", "other run"} {
		t.Run(kind, func(t *testing.T) {
			f := newReviewPermissionFixture(t, domperm.ExecutionWorkspaceAutonomous)
			request := reviewApprove(t, f, reviewRequest(t, f, f.requestInput(t)), domperm.DecisionAllowOnce)
			first, created, err := f.service.Perms().ConsumeAllowance(t.Context(), request.ID, f.run, f.step.ID, f.attempt.ID, request.ToolCallID)
			if err != nil || !created {
				t.Fatalf("first exact operation was not admitted: created=%v err=%v", created, err)
			}
			repeat, created, err := f.service.Perms().ConsumeAllowance(t.Context(), request.ID, f.run, f.step.ID, f.attempt.ID, request.ToolCallID)
			if err != nil || created || repeat.ID != first.ID {
				t.Fatalf("exact duplicate must return its consumed admission: %+v created=%v err=%v", repeat, created, err)
			}
			run, stepID, attemptID, callID := f.run, f.step.ID, f.attempt.ID, request.ToolCallID
			switch kind {
			case "other call":
				callID = "native-2"
			case "other step and attempt":
				step, attempt := reviewSaveStepAttempt(t, f.db, f.run, "review-step-2", "review-attempt-2", 1)
				stepID, attemptID = step.ID, attempt.ID
			case "other run":
				run.ID, run.ThreadID, run.TaskID = "review-other-run", "review-other-thread", ""
				if err := f.db.Write(t.Context(), func(tx *store.Tx) error {
					if err := tx.SaveThread(domconv.Thread{ID: run.ThreadID, WorkspaceID: run.WorkspaceID, Revision: 1, AgentIDs: []string{"owner"}, UpdatedAt: domid.Now()}); err != nil {
						return err
					}
					return tx.InsertRun(run, "review-other-key", "review-other-digest")
				}); err != nil {
					t.Fatal(err)
				}
				step, attempt := reviewSaveStepAttempt(t, f.db, run, "review-other-step", "review-other-attempt", 1)
				stepID, attemptID = step.ID, attempt.ID
			}
			admission, created, err := f.service.Perms().ConsumeAllowance(t.Context(), request.ID, run, stepID, attemptID, callID)
			if err == nil {
				t.Fatalf("mismatched invocation reused the approval: admission=%+v created=%v", admission, created)
			}
		})
	}
}

// (c) A thread grant is shared across eligible members and, per the directory
// subtree decision, covers every tool whose action level fits inside the
// approved scope; a read grant still never admits a write.
func TestReviewPermissionConversationGrantMatchesTheApprovedTool(t *testing.T) {
	f := newReviewPermissionFixture(t, domperm.ExecutionWorkspaceAutonomous)
	input := f.requestInput(t)
	input.ToolName, input.Action = "write_file", "write"
	input.Arguments = json.RawMessage(`{"path":"external.txt","content":"fixture"}`)
	reviewApprove(t, f, reviewRequest(t, f, input), domperm.DecisionAllowConversation)
	for _, item := range []struct {
		name    string
		allowed bool
	}{
		{name: "write_file", allowed: true},
		// The same approved write scope admits an edit tool at the same action
		// level; that is the cross-tool reuse the directory grant promises.
		{name: "patch_file", allowed: true},
		// A read is always covered by a write grant.
		{name: "read_file", allowed: true},
	} {
		t.Run(item.name, func(t *testing.T) {
			decision, err := f.service.Perms().CheckToolAccess(t.Context(), permissionsvc.AccessRequest{Run: f.run, StepID: f.step.ID, Attempt: f.attempt.ID, CallID: "another-call", Name: item.name, Arguments: input.Arguments, Scope: f.outside})
			if err != nil {
				t.Fatal(err)
			}
			if decision.Allowed != item.allowed {
				t.Fatalf("grant for write_file applied incorrectly to %s: %+v", item.name, decision)
			}
		})
	}
}

// (d) Being a read/write capability is not proof that its concrete target is
// inside the workspace. Outside operations must be requestable, not auto-run.
func TestReviewPermissionProjectOutsideReadsAndWritesRequireApproval(t *testing.T) {
	// Only the autonomous tier can request; full access trusts the explicit
	// local boundary and is covered by its own capability test.
	for _, mode := range []string{domperm.ExecutionWorkspaceAutonomous} {
		for _, name := range []string{"read_file", "write_file", "run_test"} {
			t.Run(mode+"/"+name, func(t *testing.T) {
				f := newReviewPermissionFixture(t, mode)
				arguments, err := json.Marshal(map[string]any{"path": f.outside})
				if err != nil {
					t.Fatal(err)
				}
				decision, err := f.service.Perms().CheckToolAccess(t.Context(), permissionsvc.AccessRequest{Run: f.run, StepID: f.step.ID, Attempt: f.attempt.ID, CallID: "outside-call", Name: name, Arguments: arguments, Scope: f.outside})
				if err != nil {
					t.Fatal(err)
				}
				if decision.Allowed || !decision.Requestable {
					t.Fatalf("outside %s should wait for approval in %s: %+v", name, mode, decision)
				}
			})
		}
	}
}

// (e) A frozen full_access Run cannot keep admitting effects after the live
// global policy has been tightened. No real effect is needed to test admission.
func TestReviewPermissionLiveEpochBlocksOldFullAccessRun(t *testing.T) {
	f := newReviewPermissionFixture(t, domperm.ExecutionFullAccess)
	var settings domws.Settings
	if err := f.db.Read(t.Context(), func(tx *store.Tx) error {
		var err error
		settings, err = tx.Settings()
		return err
	}); err != nil {
		t.Fatal(err)
	}
	mode := domperm.ExecutionWorkspaceAutonomous
	change, err := f.service.Perms().UpdateSettings(t.Context(), settings.Revision, permissionsvc.SettingsPatch{ExecutionMode: &mode})
	if err != nil {
		t.Fatal(err)
	}
	if change.Settings.PermissionEpoch <= f.run.PermissionEpoch {
		t.Fatal("fixture failed to advance the live permission epoch")
	}
	decision, err := f.service.Perms().CheckToolAccess(t.Context(), permissionsvc.AccessRequest{Run: f.run, StepID: f.step.ID, Attempt: f.attempt.ID, CallID: "old-epoch-call", Name: "run_command", Arguments: json.RawMessage(`{"argv":["fixture-command"]}`), Scope: f.outside})
	if err == nil && decision.Allowed {
		t.Fatalf("old full_access snapshot bypassed the tightened live mode: %+v", decision)
	}
}

// (f) A lost cancellation notification is not authority to approve a finished
// invocation later. Decision admission must check persisted execution truth.
func TestReviewPermissionFinishedExecutionCannotReceiveLateApproval(t *testing.T) {
	for _, kind := range []string{"attempt ended", "run canceled"} {
		t.Run(kind, func(t *testing.T) {
			f := newReviewPermissionFixture(t, domperm.ExecutionWorkspaceAutonomous)
			request := reviewRequest(t, f, f.requestInput(t))
			if err := f.db.Write(t.Context(), func(tx *store.Tx) error {
				if kind == "run canceled" {
					ended := f.run
					ended.Status, ended.FinishedAt = "canceled", domid.Now()
					return tx.SaveRun(ended)
				}
				ended := f.attempt
				ended.Status, ended.FinishedAt = "canceled", domid.Now()
				return tx.SaveAttempt(ended)
			}); err != nil {
				t.Fatal(err)
			}
			_, err := f.service.Perms().DecidePermissionRequest(t.Context(), request.ID, request.Revision, permissionsvc.DecisionInput{
				Decision: domperm.DecisionAllowConversation, RequestID: "review-late-decision-1",
			})
			if err == nil {
				t.Fatal("a late approval was accepted after its execution ended")
			}
			grants, err := f.service.Perms().ThreadConversationGrants(t.Context(), f.run.ThreadID)
			if err != nil {
				t.Fatal(err)
			}
			for _, grant := range grants {
				if grant.SourceRequestID == request.ID && grant.Status == "active" {
					t.Fatalf("late decision created a usable conversation grant: %+v", grant)
				}
			}
		})
	}
}

// TestReviewPermissionSharedGrantReleasesConcurrentMember is the A/B acceptance:
// two members of the same thread both wait on the identical tool and scope. One
// allow_conversation decision must release both without a second prompt, while a
// different scope in another thread stays pending.
func TestReviewPermissionSharedGrantReleasesConcurrentMember(t *testing.T) {
	f := newReviewPermissionFixture(t, domperm.ExecutionWorkspaceAutonomous)
	// Member A's request.
	first := f.requestInput(t)
	first.ToolName, first.Action = "write_file", "write"
	first.ToolCallID = "native-1"
	first.Arguments = json.RawMessage(`{"path":"shared.txt","content":"x"}`)
	requestA := reviewRequest(t, f, first)

	// Member B: a real second enabled workspace member with its own running step
	// and attempt in the same run, asking for the identical tool and scope.
	secondMember := domws.Agent{ID: "second", DisplayName: "Second", Handle: "second", Model: "default", Revision: 1}
	if err := f.db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveAgent(secondMember); err != nil {
			return err
		}
		return tx.SaveMember(domws.WorkspaceMember{WorkspaceID: f.run.WorkspaceID, AgentID: secondMember.ID, Enabled: true, Revision: 1})
	}); err != nil {
		t.Fatal(err)
	}
	second := first
	second.MemberID, second.MemberName = secondMember.ID, secondMember.DisplayName
	second.RequestID = "review-origin-request-b"
	stepB := domexec.Step{ID: "review-step-b", RunID: f.run.ID, AgentID: secondMember.ID, AgentName: secondMember.DisplayName, Role: "engineer", Status: "running"}
	attemptB := domexec.Attempt{ID: "review-attempt-b", RunID: f.run.ID, StepID: stepB.ID, Number: 1, Status: "running", StartedAt: domid.Now()}
	if err := f.db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveStep(stepB); err != nil {
			return err
		}
		return tx.SaveAttempt(attemptB)
	}); err != nil {
		t.Fatal(err)
	}
	second.StepID, second.AttemptID = stepB.ID, attemptB.ID
	requestB := reviewRequest(t, f, second)
	if requestA.ID == requestB.ID {
		t.Fatal("two members shared one request row")
	}

	// A is allowed for the conversation.
	if _, err := f.service.Perms().DecidePermissionRequest(t.Context(), requestA.ID, requestA.Revision, permissionsvc.DecisionInput{
		Decision: domperm.DecisionAllowConversation, RequestID: "review-shared-decision",
	}); err != nil {
		t.Fatal(err)
	}
	// B resumes under the shared grant without a second human decision.
	released, err := f.service.Perms().WaitForDecision(t.Context(), requestB.ID, 20*time.Millisecond)
	if err != nil {
		t.Fatalf("B did not resume under the shared grant: %v", err)
	}
	if released.ID != requestB.ID {
		t.Fatalf("wait returned another request: %+v", released)
	}
	if released.Status != domperm.PermissionAllowedConversation {
		t.Fatalf("B status = %s", released.Status)
	}
	// A different scope in the same thread is still untouched and needs its own
	// decision.
	other := second
	other.ToolCallID = "native-2"
	other.NormalizedResourceScope = f.outside + "-different"
	other.StepID, other.AttemptID = stepB.ID, attemptB.ID
	other.RequestID = "review-origin-request-c"
	requestC := reviewRequest(t, f, other)
	var pending []domperm.ToolPermissionRequest
	if err := f.db.Read(t.Context(), func(tx *store.Tx) error {
		var err error
		pending, err = tx.PendingPreApprovalsOrRequests(f.run.ThreadID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range pending {
		if item.ID == requestC.ID && item.Status == domperm.PermissionPending {
			found = true
		}
	}
	if !found {
		t.Fatalf("an unrelated scope was released by the shared grant: %+v", pending)
	}
}

// TestReviewPermissionSharedGrantRejectsEndedOrRevokedExecution proves adoption of
// another member's grant is not a shortcut past live execution truth: an ended
// attempt settles the request as canceled, and a revoked grant never releases a
// waiting request.
func TestReviewPermissionSharedGrantRejectsEndedOrRevokedExecution(t *testing.T) {
	t.Run("attempt ended before release", func(t *testing.T) {
		f := newReviewPermissionFixture(t, domperm.ExecutionWorkspaceAutonomous)
		first := f.requestInput(t)
		first.ToolName, first.Action = "write_file", "write"
		first.ToolCallID = "native-1"
		first.Arguments = json.RawMessage(`{"path":"shared.txt","content":"x"}`)
		requestA := reviewRequest(t, f, first)
		second := first
		second.MemberID, second.MemberName = "owner", "Owner"
		second.RequestID = "review-origin-request-b2"
		stepB, attemptB := reviewSaveStepAttempt(t, f.db, f.run, "review-step-b2", "review-attempt-b2", 1)
		second.StepID, second.AttemptID = stepB.ID, attemptB.ID
		requestB := reviewRequest(t, f, second)
		// The waiting attempt ends before the shared decision is granted.
		if err := f.db.Write(t.Context(), func(tx *store.Tx) error {
			ended := attemptB
			ended.Status, ended.FinishedAt = "canceled", domid.Now()
			return tx.SaveAttempt(ended)
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := f.service.Perms().DecidePermissionRequest(t.Context(), requestA.ID, requestA.Revision, permissionsvc.DecisionInput{
			Decision: domperm.DecisionAllowConversation, RequestID: "review-shared-decision-b2",
		}); err != nil {
			t.Fatal(err)
		}
		settled, err := f.service.Perms().WaitForDecision(t.Context(), requestB.ID, 20*time.Millisecond)
		if err != nil {
			t.Fatal(err)
		}
		if settled.Status == domperm.PermissionAllowedConversation {
			t.Fatalf("an ended attempt adopted the grant: %+v", settled)
		}
		if settled.Status != domperm.PermissionCanceled {
			t.Fatalf("ended attempt settlement = %s", settled.Status)
		}
	})
	t.Run("revoked grant never releases a later waiting member", func(t *testing.T) {
		f := newReviewPermissionFixture(t, domperm.ExecutionWorkspaceAutonomous)
		first := f.requestInput(t)
		first.ToolName, first.Action = "write_file", "write"
		first.ToolCallID = "native-1"
		first.Arguments = json.RawMessage(`{"path":"shared.txt","content":"x"}`)
		requestA := reviewRequest(t, f, first)
		if _, err := f.service.Perms().DecidePermissionRequest(t.Context(), requestA.ID, requestA.Revision, permissionsvc.DecisionInput{
			Decision: domperm.DecisionAllowConversation, RequestID: "review-shared-decision-b3",
		}); err != nil {
			t.Fatal(err)
		}
		grants, err := f.service.Perms().ThreadConversationGrants(t.Context(), f.run.ThreadID)
		if err != nil || len(grants) != 1 {
			t.Fatalf("grants = %+v %v", grants, err)
		}
		if _, err := f.service.Perms().RevokeConversationGrant(t.Context(), grants[0].ID); err != nil {
			t.Fatal(err)
		}
		// A member that asks only after the revocation sees no reusable grant.
		second := first
		second.RequestID = "review-origin-request-b3"
		stepB, attemptB := reviewSaveStepAttempt(t, f.db, f.run, "review-step-b3", "review-attempt-b3", 1)
		second.StepID, second.AttemptID = stepB.ID, attemptB.ID
		second.ToolCallID = "native-9"
		requestB := reviewRequest(t, f, second)
		ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
		defer cancel()
		settled, err := f.service.Perms().WaitForDecision(ctx, requestB.ID, 20*time.Millisecond)
		if err == nil && settled.Status == domperm.PermissionAllowedConversation {
			t.Fatalf("a revoked grant released the request: %+v", settled)
		}
	})
}

// TestConversationGrantCoversEveryFileInAnApprovedDirectory is the A12
// regression: after the user approves "the containing directory", a second new
// file in that subtree is admitted without asking again, while a sibling
// directory outside it still requests its own decision.
func TestConversationGrantCoversEveryFileInAnApprovedDirectory(t *testing.T) {
	f := newReviewPermissionFixture(t, domperm.ExecutionWorkspaceAutonomous)
	extDir := filepath.Join(filepath.Dir(f.outside), "ext-dir")
	if err := os.MkdirAll(extDir, 0700); err != nil {
		t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks(extDir)
	if err != nil {
		t.Fatal(err)
	}
	input := f.requestInput(t)
	input.ToolName, input.Action = "write_file", "write"
	input.NormalizedResourceScope = resolved
	input.Arguments = json.RawMessage(`{"path":"` + resolved + `/one.txt","content":"fixture"}`)
	reviewApprove(t, f, reviewRequest(t, f, input), domperm.DecisionAllowConversation)

	// A new file in the same approved directory is admitted.
	second := filepath.Join(resolved, "two.txt")
	decision, err := f.service.Perms().CheckToolAccess(t.Context(), permissionsvc.AccessRequest{
		Run: f.run, StepID: f.step.ID, Attempt: f.attempt.ID, CallID: "second-file",
		Name: "write_file", Arguments: json.RawMessage(`{"path":"` + second + `","content":"second"}`), Scope: second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !decision.Allowed || decision.GrantID == "" {
		t.Fatalf("a new file inside the approved directory requested again: %+v", decision)
	}
	// A sibling directory outside the approved subtree still asks.
	sibling := filepath.Join(filepath.Dir(resolved), "other", "three.txt")
	decision, err = f.service.Perms().CheckToolAccess(t.Context(), permissionsvc.AccessRequest{
		Run: f.run, StepID: f.step.ID, Attempt: f.attempt.ID, CallID: "sibling-file",
		Name: "write_file", Arguments: json.RawMessage(`{"path":"` + sibling + `","content":"third"}`), Scope: sibling,
	})
	if err != nil {
		t.Fatal(err)
	}
	if decision.Allowed || !decision.Requestable {
		t.Fatalf("a sibling subtree reused the directory grant: %+v", decision)
	}
	// A read grant never authorizes a write in the same directory.
	f2 := newReviewPermissionFixture(t, domperm.ExecutionWorkspaceAutonomous)
	readInput := f2.requestInput(t)
	readInput.ToolName, readInput.Action = "read_file", "read"
	readInput.NormalizedResourceScope = resolved
	readInput.Arguments = json.RawMessage(`{"path":"` + filepath.Join(resolved, "one.txt") + `"}`)
	reviewApprove(t, f2, reviewRequest(t, f2, readInput), domperm.DecisionAllowConversation)
	write, err := f2.service.Perms().CheckToolAccess(t.Context(), permissionsvc.AccessRequest{
		Run: f2.run, StepID: f2.step.ID, Attempt: f2.attempt.ID, CallID: "read-grant-write",
		Name: "write_file", Arguments: json.RawMessage(`{"path":"` + second + `","content":"x"}`), Scope: second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if write.Allowed {
		t.Fatalf("a read grant authorized a write: %+v", write)
	}
	// A broad root cannot be stored as a directory grant at all.
	if !pathscope.BroadDirectoryScope("/") || !pathscope.BroadDirectoryScope("/Users") {
		t.Fatal("broad scopes were not rejected")
	}
}

// TestSensitivePathNeverGainsAConversationGrant is the A11 dual-insurance
// regression: a credential target that the host graded as sensitive can be
// allowed once, but a conversation grant is rejected outright.
func TestSensitivePathNeverGainsAConversationGrant(t *testing.T) {
	f := newReviewPermissionFixture(t, domperm.ExecutionWorkspaceAutonomous)
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home directory")
	}
	sensitive := filepath.Join(home, ".ssh", "id_ed25519")
	input := f.requestInput(t)
	input.ToolName, input.Action = "read_file", "read"
	input.NormalizedResourceScope = sensitive
	input.Arguments = json.RawMessage(`{"path":"` + sensitive + `"}`)
	input.Risk = "sensitive_path"
	request := reviewRequest(t, f, input)
	if _, err := f.service.Perms().DecidePermissionRequest(t.Context(), request.ID, request.Revision, permissionsvc.DecisionInput{
		Decision: domperm.DecisionAllowConversation, RequestID: "sensitive-conversation",
	}); !IsCode(err, "invalid_request") {
		t.Fatalf("sensitive-path conversation grant error = %v", err)
	}
	// The one-time decision still works for exactly that call.
	if _, err := f.service.Perms().DecidePermissionRequest(t.Context(), request.ID, request.Revision, permissionsvc.DecisionInput{
		Decision: domperm.DecisionAllowOnce, RequestID: "sensitive-once",
	}); err != nil {
		t.Fatalf("sensitive-path one-time decision failed: %v", err)
	}
}

func TestThreeTierActionLevelsAndDirectoryGrantScope(t *testing.T) {
	f := newReviewPermissionFixture(t, domperm.ExecutionWorkspaceAutonomous)
	outside := filepath.Join(t.TempDir(), "docs")
	if err := os.MkdirAll(outside, 0700); err != nil {
		t.Fatal(err)
	}
	fileA := filepath.Join(outside, "a.md")
	fileB := filepath.Join(outside, "b.md")
	if err := os.WriteFile(fileA, []byte("a"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fileB, []byte("b"), 0600); err != nil {
		t.Fatal(err)
	}
	// Grant write on parent directory explicitly via GrantScope="directory".
	in := f.requestInput(t)
	in.ToolName, in.Action = "write_file", "write"
	in.NormalizedResourceScope = fileA
	in.Arguments = json.RawMessage(`{"path":"` + fileA + `","content":"x"}`)
	req := reviewRequest(t, f, in)
	if _, err := f.service.Perms().DecidePermissionRequest(t.Context(), req.ID, req.Revision, permissionsvc.DecisionInput{
		Decision: domperm.DecisionAllowConversation, RequestID: "dir-grant-decision", GrantScope: "directory",
	}); err != nil {
		t.Fatal(err)
	}
	// Sibling fileB read and write MUST both be covered by the write directory grant.
	readDec, err := f.service.Perms().CheckToolAccess(t.Context(), permissionsvc.AccessRequest{
		Run: f.run, StepID: f.step.ID, Attempt: f.attempt.ID, CallID: "read-sibling",
		Name: "read_file", Action: "read", Scope: fileB,
	})
	if err != nil || !readDec.Allowed {
		t.Fatalf("directory write grant did not cover sibling read: %+v, %v", readDec, err)
	}
	// Execute MUST NOT be covered by a write grant (3-tier: read < write < execute).
	execDec, err := f.service.Perms().CheckToolAccess(t.Context(), permissionsvc.AccessRequest{
		Run: f.run, StepID: f.step.ID, Attempt: f.attempt.ID, CallID: "exec-sibling",
		Name: "run_command", Action: "execute", Scope: fileB,
	})
	if err != nil || execDec.Allowed {
		t.Fatalf("write grant erroneously covered execute: %+v, %v", execDec, err)
	}
}
