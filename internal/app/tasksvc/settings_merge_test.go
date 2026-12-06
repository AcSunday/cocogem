package tasksvc

import (
	"github.com/AcSunday/cocogem/internal/app/permissionsvc"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"testing"

	// TestSettingsFieldMergeKeepsUnrelatedFields is the A03 regression: PATCHing only
	// the permission must not clear assignments, retention or budget, and saving
	// collaboration must not reset the permission. The epoch advances only for a real
	// permission change.
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
)

func TestSettingsFieldMergeKeepsUnrelatedFields(t *testing.T) {
	db, service, _ := setup(t)
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		return tx.SaveAgent(domws.Agent{ID: "owner", DisplayName: "Owner", Handle: "owner", Model: "default", Revision: 1})
	}); err != nil {
		t.Fatal(err)
	}
	// Seed collaboration, defaults and retention.
	mode := domperm.ExecutionWorkspaceAutonomous
	days := 14
	budget := domtask.BudgetPolicy{AutoContinuations: 9, ParallelBranches: 3, WriterBranches: 1, FixRounds: 2, NoProgressFailures: 2}
	seeded, err := service.Perms().UpdateSettings(t.Context(), 1, permissionsvc.SettingsPatch{
		DefaultCoordinatorID: ptrString("owner"),
		RetentionDays:        &days, CollaborationBudget: &budget, ExecutionMode: &mode,
	})
	if err != nil {
		t.Fatal(err)
	}
	current := seeded.Settings
	if current.ExecutionMode != domperm.ExecutionWorkspaceAutonomous {
		t.Fatalf("seed = %+v", current)
	}
	epoch := current.PermissionEpoch
	// 1. Only the permission changes: unrelated fields survive. The two-tier
	// policy means the real transition is autonomous -> full access.
	autonomous := domperm.ExecutionWorkspaceAutonomous
	full := domperm.ExecutionFullAccess
	onlyPermission, err := service.Perms().UpdateSettings(t.Context(), current.Revision, permissionsvc.SettingsPatch{ExecutionMode: &full})
	if err != nil {
		t.Fatal(err)
	}
	got := onlyPermission.Settings
	if got.DefaultCoordinatorID != "owner" || got.RetentionDays != 14 || got.CollaborationBudget.AutoContinuations != 9 {
		t.Fatalf("permission-only patch cleared unrelated fields: %+v", got)
	}
	if got.PermissionEpoch != epoch+1 {
		t.Fatalf("epoch did not advance exactly once: %+v", got)
	}
	if !onlyPermission.PermissionMoved {
		t.Fatal("permission change was not reported")
	}
	// 2. Only collaboration changes: permission and epoch survive.
	newBudget := domtask.BudgetPolicy{AutoContinuations: 21, ParallelBranches: 5, WriterBranches: 2, FixRounds: 4, NoProgressFailures: 3}
	onlyBudget, err := service.Perms().UpdateSettings(t.Context(), got.Revision, permissionsvc.SettingsPatch{CollaborationBudget: &newBudget})
	if err != nil {
		t.Fatal(err)
	}
	if onlyBudget.Settings.ExecutionMode != domperm.ExecutionFullAccess || onlyBudget.Settings.PermissionEpoch != got.PermissionEpoch {
		t.Fatalf("collaboration save reset the permission: %+v", onlyBudget.Settings)
	}
	if onlyBudget.PermissionMoved {
		t.Fatal("collaboration save reported a permission move")
	}
	// 3. Re-saving the same mode does not advance the epoch and is not a move.
	same, err := service.Perms().UpdateSettings(t.Context(), onlyBudget.Settings.Revision, permissionsvc.SettingsPatch{ExecutionMode: &full})
	if err != nil {
		t.Fatal(err)
	}
	if same.PermissionMoved || same.Settings.PermissionEpoch != onlyBudget.Settings.PermissionEpoch {
		t.Fatalf("unchanged mode advanced the epoch: %+v", same)
	}
	// 4. A stale revision conflicts.
	if _, err := service.Perms().UpdateSettings(t.Context(), 1, permissionsvc.SettingsPatch{ExecutionMode: &autonomous}); !IsCode(err, "revision_conflict") {
		t.Fatalf("stale revision error = %v", err)
	}
	// 5. The client cannot set the server-owned epoch.
	if _, err := service.Perms().UpdateSettings(t.Context(), same.Settings.Revision, permissionsvc.SettingsPatch{RejectEpoch: true}); !IsCode(err, "invalid_request") {
		t.Fatalf("client epoch error = %v", err)
	}
	// 6. An invalid mode is rejected.
	bad := "unsafe"
	if _, err := service.Perms().UpdateSettings(t.Context(), same.Settings.Revision, permissionsvc.SettingsPatch{ExecutionMode: &bad}); !IsCode(err, "invalid_request") {
		t.Fatalf("invalid mode error = %v", err)
	}
}

// TestPermissionEpochBumpExpiresPendingRequestsAndGrants proves a real permission
// change invalidates earlier authority in the same transaction.
func TestPermissionEpochBumpExpiresPendingRequestsAndGrants(t *testing.T) {
	db, service, th := setup(t)
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		return tx.InsertRun(domexec.Run{ID: "run", ThreadID: th.ID, WorkspaceID: th.WorkspaceID, Status: "running", CreatedAt: domid.Now()}, "key", "hash")
	}); err != nil {
		t.Fatal(err)
	}
	request := domperm.ToolPermissionRequest{
		ID: "pending", ThreadID: th.ID, WorkspaceID: th.WorkspaceID, RunID: "run",
		StepID: "step", AttemptID: "attempt", MemberID: "owner", ToolCallID: "call",
		Origin: domperm.OriginHost, Action: "write", ToolName: "write_file",
		NormalizedResourceScope: "/tmp/outside", ArgumentsDigest: "digest",
		PermissionEpoch: 1, Status: domperm.PermissionPending, Revision: 1, CreatedAt: domid.Now(),
	}
	grant := domperm.ConversationGrant{ID: "grant", ThreadID: th.ID, Action: "write", ToolMatcher: "write_file",
		NormalizedResourceScope: "/tmp/outside", PermissionEpoch: 1, SourceRequestID: "x", Status: "active", CreatedAt: domid.Now()}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SavePermissionRequest(request); err != nil {
			return err
		}
		return tx.SaveConversationGrant(grant)
	}); err != nil {
		t.Fatal(err)
	}
	var current domws.Settings
	if err := service.store.Read(t.Context(), func(tx *store.Tx) error {
		var err error
		current, err = tx.Settings()
		return err
	}); err != nil {
		t.Fatal(err)
	}
	mode := domperm.ExecutionFullAccess
	change, err := service.Perms().UpdateSettings(t.Context(), current.Revision, permissionsvc.SettingsPatch{ExecutionMode: &mode})
	if err != nil {
		t.Fatal(err)
	}
	if change.Settings.PermissionEpoch != current.PermissionEpoch+1 {
		t.Fatalf("epoch = %d", change.Settings.PermissionEpoch)
	}
	requests, err := service.Perms().ThreadPermissionRequests(t.Context(), th.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(requests) != 1 || requests[0].Status != domperm.PermissionExpired {
		t.Fatalf("pending request survived the epoch change: %+v", requests)
	}
	grants, err := service.Perms().ThreadConversationGrants(t.Context(), th.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(grants) != 1 || grants[0].Status != "revoked" {
		t.Fatalf("conversation grant survived the epoch change: %+v", grants)
	}
}

func ptrString(value string) *string { return &value }
