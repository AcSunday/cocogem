package tasksvc

import (
	"github.com/AcSunday/cocogem/internal/app/permissionsvc"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"slices"
	"testing"

	// TestExecutionModesExposeOnlyTheirRealCapabilities pins the honest two-tier
	// capability projection: the autonomous tier records its remaining unknowns and
	// neither mode rewrites the budget.
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
)

func TestExecutionModesExposeOnlyTheirRealCapabilities(t *testing.T) {
	for _, test := range []struct {
		name         string
		mode         string
		effective    string
		native       bool
		hasUnknowns  bool
		enforcedList []string
	}{
		{name: "workspace autonomous keeps its mode and records unknowns", mode: domperm.ExecutionWorkspaceAutonomous, effective: domperm.ExecutionWorkspaceAutonomous, native: true, hasUnknowns: true, enforcedList: []string{"host_grant_intersection", "project_root_normalized", "native_allowlist"}},
		{name: "full access records native capability and unenforced constraints", mode: domperm.ExecutionFullAccess, effective: domperm.ExecutionFullAccess, native: true, hasUnknowns: true, enforcedList: []string{"process_group_observation"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			db, service, created, run := authorizationFixture(t)
			{
				// The task ceiling now names the same actions in both tiers, so
				// the native projection is decided by the live mode, not by a
				// hidden downgrade of an autonomous task.
				thread := domconv.Thread{ID: "native-task-thread", WorkspaceID: run.WorkspaceID, AgentIDs: []string{run.Agents[0].ID}, CoordinatorID: run.Agents[0].ID, Internal: true, Revision: 1, UpdatedAt: domid.Now()}
				if err := db.Write(t.Context(), func(tx *store.Tx) error { return tx.SaveThread(thread) }); err != nil {
					t.Fatal(err)
				}
				run.ThreadID = thread.ID
				actions := TaskActions(test.mode, domexec.RunInput{})
				var err error
				created, err = service.CreateTask(t.Context(), CreateTaskInput{
					WorkspaceID: run.WorkspaceID, ThreadID: run.ThreadID, OwnerMemberID: run.Agents[0].ID,
					Goal: "explicitly authorized native development", AllowedActions: actions,
					SourceMessageID: "native-task-choice", AcceptedBy: "user",
				})
				if err != nil {
					t.Fatal(err)
				}
				run.TaskID = created.Task.ID
			}
			if _, err := setGlobalMode(t, service, test.mode); err != nil {
				t.Fatal(err)
			}
			if err := db.Write(t.Context(), func(tx *store.Tx) error {
				return service.Perms().EnsureRunAuthorization(tx, &run, "message-1")
			}); err != nil {
				t.Fatal(err)
			}
			if run.RequestedExecutionMode != test.mode || run.EffectiveExecutionMode != test.effective {
				t.Fatalf("execution mode projection = %s/%s, want %s/%s", run.RequestedExecutionMode, run.EffectiveExecutionMode, test.mode, test.effective)
			}
			if run.PermissionEpoch < 1 {
				t.Fatalf("run did not freeze a permission epoch: %+v", run)
			}
			for _, capability := range test.enforcedList {
				if !slices.Contains(run.EnforcedCapabilities, capability) {
					t.Fatalf("enforced capability %q missing from %v", capability, run.EnforcedCapabilities)
				}
			}
			if test.hasUnknowns != (len(run.UnenforcedConstraints) > 0) {
				t.Fatalf("unenforced constraints = %+v", run.UnenforcedConstraints)
			}
			for _, action := range []string{"native_read", "native_write", "native_execute"} {
				if slices.Contains(run.GrantActions, action) != test.native {
					t.Fatalf("native action %s projection = %+v", action, run.GrantActions)
				}
			}
			view, err := service.Task(t.Context(), created.Task.ID)
			if err != nil {
				t.Fatal(err)
			}
			if view.Budget.Revision != created.Budget.Revision || view.Budget.UsedContinuations != created.Budget.UsedContinuations {
				t.Fatalf("mode change reset the budget: before=%+v after=%+v", created.Budget, view.Budget)
			}
		})
	}
}

// TestExecutionModeRejectsUnknownValue keeps the two stable wire values.
func TestExecutionModeRejectsUnknownValue(t *testing.T) {
	_, service, _ := setup(t)
	bad := "unsafe"
	if _, err := service.Perms().UpdateSettings(t.Context(), 1, permissionsvc.SettingsPatch{ExecutionMode: &bad}); !IsCode(err, "invalid_request") {
		t.Fatalf("unknown mode error = %v", err)
	}
}
