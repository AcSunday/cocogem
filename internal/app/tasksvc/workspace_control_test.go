package tasksvc

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func TestInitializeMembersInTxFreshDatabaseSeedsMeiqiu(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	executors := []ExecutorOption{
		{ID: "claude", Installed: true, Supported: true},
		{ID: "codex", Installed: true, Supported: true},
		{ID: "agy", Installed: true, Supported: true},
		{ID: "opencode", Installed: true, Supported: true},
	}
	ws := domws.Workspace{ID: "ws-fresh", Name: "新项目", Revision: 1, CreatedAt: domid.Now()}

	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(ws); err != nil {
			return err
		}
		return InitializeMembersInTx(tx, ws.ID, executors, nil)
	}); err != nil {
		t.Fatal(err)
	}

	var globals, members []domws.Agent
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		var err error
		globals, err = tx.GlobalAgents()
		if err != nil {
			return err
		}
		members, err = tx.Agents(ws.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	if len(globals) != len(defaultMembers) {
		t.Fatalf("global agents = %d, want %d", len(globals), len(defaultMembers))
	}
	if len(members) != len(defaultMembers) {
		t.Fatalf("workspace agents = %d, want %d", len(members), len(defaultMembers))
	}

	first := globals[0]
	if first.DisplayName != "煤球" {
		t.Fatalf("default member[0] display_name = %q, want %q", first.DisplayName, "煤球")
	}
	if first.Handle != "ragdoll" {
		t.Fatalf("default member[0] handle = %q, want %q", first.Handle, "ragdoll")
	}
	if first.Avatar != "cat:ragdoll" {
		t.Fatalf("default member[0] avatar = %q, want %q", first.Avatar, "cat:ragdoll")
	}
	if !slices.Equal(first.Aliases, []string{"布偶猫"}) {
		t.Fatalf("default member[0] aliases = %#v, want %#v", first.Aliases, []string{"布偶猫"})
	}

	for i := 1; i < len(globals); i++ {
		if globals[i].Aliases == nil || len(globals[i].Aliases) != 0 {
			t.Fatalf("default member[%d] (%s) aliases = %#v, want empty non-nil slice", i, globals[i].Handle, globals[i].Aliases)
		}
	}

	var linkedRagdoll *domws.Agent
	for i := range members {
		if members[i].Handle == "ragdoll" {
			linkedRagdoll = &members[i]
			break
		}
	}
	if linkedRagdoll == nil {
		t.Fatalf("workspace agents missing ragdoll: %+v", members)
	}
	if linkedRagdoll.DisplayName != "煤球" || !slices.Equal(linkedRagdoll.Aliases, []string{"布偶猫"}) {
		t.Fatalf("linked ragdoll = %+v, want DisplayName=煤球 and Aliases=[布偶猫]", *linkedRagdoll)
	}
	byHandle := map[string]domws.Agent{}
	for _, member := range globals {
		byHandle[member.Handle] = member
	}
	if strings.TrimSpace(byHandle["maine"].RoleDescription) == "" || strings.TrimSpace(byHandle["calico"].RoleDescription) == "" {
		t.Fatalf("expected non-empty role descriptions for maine (%q) and calico (%q)", byHandle["maine"].RoleDescription, byHandle["calico"].RoleDescription)
	}
	if strings.Contains(byHandle["calico"].RoleDescription, "不直接修改正式代码") {
		t.Fatalf("calico role description must not prohibit modifying code: %q", byHandle["calico"].RoleDescription)
	}
}

func TestInitializeMembersInTxPreservesExistingAgents(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	executors := []ExecutorOption{
		{ID: "claude", Installed: true, Supported: true},
	}
	existing := domws.Agent{
		ID:              "existing-ragdoll",
		DisplayName:     "布偶猫",
		Handle:          "ragdoll",
		Avatar:          "cat:ragdoll",
		Aliases:         []string{},
		RoleDescription: "已有旧成员",
		Executor:        "claude",
		Model:           "default",
		Revision:        3,
	}
	ws := domws.Workspace{ID: "ws-existing", Name: "已有数据库项目", Revision: 1, CreatedAt: domid.Now()}

	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveAgent(existing); err != nil {
			return err
		}
		if err := tx.SaveWorkspace(ws); err != nil {
			return err
		}
		return InitializeMembersInTx(tx, ws.ID, executors, nil)
	}); err != nil {
		t.Fatal(err)
	}

	var globals, members []domws.Agent
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		var err error
		globals, err = tx.GlobalAgents()
		if err != nil {
			return err
		}
		members, err = tx.Agents(ws.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	if len(globals) != 1 {
		t.Fatalf("global agents = %d, want 1 (existing DB must not be re-seeded)", len(globals))
	}
	got := globals[0]
	if got.ID != existing.ID || got.DisplayName != "布偶猫" || got.Handle != "ragdoll" || got.Avatar != "cat:ragdoll" || got.Revision != 3 {
		t.Fatalf("existing global agent was altered: got %+v, want %+v", got, existing)
	}
	if len(got.Aliases) != 0 {
		t.Fatalf("existing global agent aliases were altered: got %#v, want empty", got.Aliases)
	}
	if len(members) != 1 || members[0].ID != existing.ID || members[0].DisplayName != "布偶猫" {
		t.Fatalf("linked workspace agents = %+v, want single existing 布偶猫", members)
	}
}
