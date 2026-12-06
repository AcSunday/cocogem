package tasksvc

import (
	"context"
	"github.com/AcSunday/cocogem/internal/app/permissionsvc"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"testing"
)

func authorizationFixture(t *testing.T) (*store.Store, *Service, TaskView, domexec.Run) {
	t.Helper()
	db, service, th := setup(t)
	member := domws.Agent{ID: "owner", WorkspaceID: th.WorkspaceID, DisplayName: "Owner", Handle: "owner", Revision: 1}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveAgent(member); err != nil {
			return err
		}
		return tx.SaveMember(domws.WorkspaceMember{WorkspaceID: th.WorkspaceID, AgentID: member.ID, Enabled: true, Revision: 1})
	}); err != nil {
		t.Fatal(err)
	}
	created := create(t, service, th)
	run := domexec.Run{ID: "authorized-run", WorkspaceID: th.WorkspaceID, ThreadID: th.ID, TaskID: created.Task.ID,
		TaskRevision: 1, Agents: []domws.Agent{member}, Status: "queued", CreatedAt: domid.Now()}
	return db, service, created, run
}

// TestLiveAdmissionIsGovernedByEnablementAndEpoch proves the checks that still
// carry real authority: global ExecutionMode and PermissionEpoch freeze a
// non-empty GrantSnapshot without any legacy grants table, and a disabled
// member cannot execute.
func TestLiveAdmissionIsGovernedByEnablementAndEpoch(t *testing.T) {
	db, service, _, run := authorizationFixture(t)
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		return service.Perms().EnsureRunAuthorization(tx, &run, "message-1")
	}); err != nil {
		t.Fatal(err)
	}
	if run.GrantSnapshot == "" || run.EffectiveExecutionMode != domperm.ExecutionWorkspaceAutonomous || run.PermissionEpoch != 1 {
		t.Fatalf("unexpected authorization snapshot: %+v", run)
	}
	if allowed, err := readAuthorizedTools(db, service, run, []string{"read_file"}); err != nil || len(allowed) != 1 {
		t.Fatalf("baseline step was rejected: %v %v", allowed, err)
	}
	if _, err := setGlobalMode(t, service, domperm.ExecutionFullAccess); err != nil {
		t.Fatal(err)
	}
	fresh := run
	fresh.ID = "authorized-run-epoch-2"
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		return service.Perms().EnsureRunAuthorization(tx, &fresh, "message-2")
	}); err != nil {
		t.Fatal(err)
	}
	if fresh.GrantSnapshot == "" || fresh.GrantSnapshot == run.GrantSnapshot || fresh.EffectiveExecutionMode != domperm.ExecutionFullAccess || fresh.PermissionEpoch != 2 {
		t.Fatalf("global policy change did not update authorization snapshot: %+v", fresh)
	}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		member, err := tx.Member(run.WorkspaceID, "owner")
		if err != nil {
			return err
		}
		member.Enabled, member.Revision = false, member.Revision+1
		return tx.SaveMember(member)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := readAuthorizedTools(db, service, run, []string{"read_file"}); !IsCode(err, "authority_revoked") {
		t.Fatalf("disabled member still admitted: %v", err)
	}
}

func readAuthorizedTools(db *store.Store, service *Service, run domexec.Run, names []string) ([]string, error) {
	var allowed []string
	err := db.Read(context.Background(), func(tx *store.Tx) error {
		var err error
		allowed, err = service.Perms().FilterAuthorizedTools(tx, run, "owner", names)
		return err
	})
	return allowed, err
}

// setGlobalMode changes the single global permission policy through the same
// service entry HTTP uses.
func setGlobalMode(t *testing.T, service *Service, mode string) (domws.Settings, error) {
	t.Helper()
	var current domws.Settings
	if err := service.store.Read(t.Context(), func(tx *store.Tx) error {
		var err error
		current, err = tx.Settings()
		return err
	}); err != nil {
		return current, err
	}
	change, err := service.Perms().UpdateSettings(t.Context(), current.Revision, permissionsvc.SettingsPatch{ExecutionMode: &mode})
	return change.Settings, err
}
