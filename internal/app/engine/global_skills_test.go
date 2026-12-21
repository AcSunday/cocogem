package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/app/admission"
	"github.com/AcSunday/cocogem/internal/app/permissionsvc"
	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	"github.com/AcSunday/cocogem/internal/session"
	"github.com/AcSunday/cocogem/internal/skill"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/testutil"
	builtinassets "github.com/AcSunday/cocogem/skills"
)

func newGlobalSkillsFixture(t *testing.T, root string) (*store.Store, *skill.Registry, *permissionsvc.Service, *admission.Service, *Engine, domws.Workspace, domconv.Thread, domws.Agent) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	reg, err := skill.New(builtinassets.BuiltinFS)
	if err != nil {
		t.Fatal(err)
	}
	perms := permissionsvc.New(db)
	perms.Skills = reg
	tasks := tasksvc.New(db, perms)
	admit := admission.New(db, perms, tasks, reg)

	ws := domws.Workspace{ID: domid.NewID(), Name: "global-skills", Root: root, Revision: 1, CreatedAt: domid.Now()}
	agent := domws.Agent{ID: domid.NewID(), DisplayName: "Dev", Handle: "dev", Aliases: []string{}, Model: "default", Revision: 1}
	th := domconv.Thread{ID: domid.NewID(), WorkspaceID: ws.ID, Title: "thread", AgentIDs: []string{agent.ID}, CoordinatorID: agent.ID, Revision: 1, UpdatedAt: domid.Now()}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(ws); err != nil {
			return err
		}
		if err := tx.SaveAgent(agent); err != nil {
			return err
		}
		if err := tx.SaveMember(domws.WorkspaceMember{WorkspaceID: ws.ID, AgentID: agent.ID, Enabled: true, Revision: 1}); err != nil {
			return err
		}
		return tx.SaveThread(th)
	}); err != nil {
		t.Fatal(err)
	}
	eng := &Engine{
		Store:         db,
		Skills:        reg,
		Permissions:   perms,
		Tasks:         tasks,
		AllowedRoots:  []string{root},
		AllowedModels: []string{"default"},
		Runners:       map[string]contract.Runner{"": testutil.Loop{Model: testutil.Model{}}},
		Web:           testutil.Web{},
	}
	return db, reg, perms, admit, eng, ws, th, agent
}

func TestGlobalSkillsAdmissionSnapshotAndDispatchIsolation(t *testing.T) {
	t.Parallel()
	projRoot := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(projRoot); err == nil {
		projRoot = resolved
	}
	projSkillDir := filepath.Join(projRoot, ".agents", "skills", "proj-local")
	if err := os.MkdirAll(projSkillDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projSkillDir, "SKILL.md"), []byte("---\nname: proj-local\ndescription: Project local guide.\n---\nAlways check local fixtures.\n"), 0600); err != nil {
		t.Fatal(err)
	}

	db, reg, perms, admit, eng, _, th, _ := newGlobalSkillsFixture(t, projRoot)

	// Set global skills to [debugging, tdd].
	selection := []string{"tdd", "debugging"}
	if _, err := perms.UpdateSettings(t.Context(), 1, permissionsvc.SettingsPatch{SkillIDs: &selection}); err != nil {
		t.Fatal(err)
	}

	// 14. New Run materializes Run.SkillIDs from global settings and includes project skills.
	run, err := admit.SubmitThreadRun(t.Context(), th.ID, "admit-global-skills-1234", domexec.RunInput{Message: "check skills"}, admission.SubmitOptions{
		ModelAvailable: true,
		AllowedModels:  []string{"default"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(run.SkillIDs, []string{"debugging", "tdd"}) {
		t.Fatalf("run.SkillIDs = %v, want [debugging tdd]", run.SkillIDs)
	}
	if run.SkillSnapshot == "" {
		t.Fatal("run.SkillSnapshot is empty")
	}
	versionKeys := make([]string, 0, len(run.SkillVersions))
	for id := range run.SkillVersions {
		versionKeys = append(versionKeys, id)
	}
	slices.Sort(versionKeys)
	if !slices.Equal(versionKeys, []string{"debugging", "proj-local", "tdd"}) {
		t.Fatalf("run.SkillVersions keys = %v, want [debugging proj-local tdd]", versionKeys)
	}

	// 15. Changing global Settings.SkillIDs after admission must NOT block dispatch of the queued run.
	empty := []string{}
	if _, err := perms.UpdateSettings(t.Context(), 2, permissionsvc.SettingsPatch{SkillIDs: &empty}); err != nil {
		t.Fatal(err)
	}
	admitted, err := eng.admitRun(t.Context(), run)
	if err != nil {
		t.Fatalf("admitRun failed after global skills changed: %v", err)
	}
	if admitted.run.Status != "running" {
		t.Fatalf("admitted status = %q, want running", admitted.run.Status)
	}

	// Read-path tolerance: if DB Settings.SkillIDs contains a removed built-in ID,
	// admission ignores it instead of blocking new Runs.
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		cur, err := tx.Settings()
		if err != nil {
			return err
		}
		cur.SkillIDs = []string{"debugging", "removed-legacy-skill"}
		cur.Revision++
		if err := tx.SaveSettings(cur); err != nil {
			return err
		}
		// Finish previous run so thread can accept a new run.
		admitted.run.Status = "succeeded"
		return tx.SaveRun(admitted.run)
	}); err != nil {
		t.Fatal(err)
	}
	tolerantRun, err := admit.SubmitThreadRun(t.Context(), th.ID, "admit-tolerant-skills-12", domexec.RunInput{Message: "tolerant admission"}, admission.SubmitOptions{
		ModelAvailable: true,
		AllowedModels:  []string{"default"},
	})
	if err != nil {
		t.Fatalf("SubmitThreadRun failed with stale removed skill ID in settings: %v", err)
	}
	if !slices.Equal(tolerantRun.SkillIDs, []string{"debugging"}) {
		t.Fatalf("tolerantRun.SkillIDs = %v, want [debugging]", tolerantRun.SkillIDs)
	}
	expectedHash, err := reg.SnapshotHashFor(projRoot, []string{"debugging"})
	if err != nil || tolerantRun.SkillSnapshot != expectedHash {
		t.Fatalf("tolerantRun.SkillSnapshot = %q, want %q (err=%v)", tolerantRun.SkillSnapshot, expectedHash, err)
	}
}

func TestGlobalSkillsDisableAllDisablesReadSkillTool(t *testing.T) {
	t.Parallel()
	db, _, perms, admit, _, _, th, _ := newGlobalSkillsFixture(t, "")
	empty := []string{}
	if _, err := perms.UpdateSettings(t.Context(), 1, permissionsvc.SettingsPatch{SkillIDs: &empty}); err != nil {
		t.Fatal(err)
	}

	// 18. Global disable-all -> Run.SkillIDs is [], SkillVersions is empty, read_skill not mounted.
	run, err := admit.SubmitThreadRun(t.Context(), th.ID, "admit-disabled-skills-12", domexec.RunInput{Message: "no skills"}, admission.SubmitOptions{
		ModelAvailable: true,
		AllowedModels:  []string{"default"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if run.SkillIDs == nil || len(run.SkillIDs) != 0 {
		t.Fatalf("run.SkillIDs = %#v, want non-nil []", run.SkillIDs)
	}
	if len(run.SkillVersions) != 0 {
		t.Fatalf("run.SkillVersions = %#v, want empty", run.SkillVersions)
	}
	var reloaded domexec.Run
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		var err error
		reloaded, err = tx.Run(run.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if reloaded.SkillIDs == nil || len(reloaded.SkillIDs) != 0 {
		t.Fatalf("reloaded run.SkillIDs = %#v, want non-nil []", reloaded.SkillIDs)
	}
	for _, tool := range collaborationTools(reloaded) {
		if tool.Name == "read_skill" {
			t.Fatal("read_skill tool was mounted when all skills were globally disabled")
		}
	}
}

func TestLegacyRunResumeAndRecoveryFallbackToWorkspaceSkillIDs(t *testing.T) {
	t.Parallel()
	db, reg, perms, _, eng, ws, th, agent := newGlobalSkillsFixture(t, "")

	// Change global settings to something completely different so we prove legacy
	// runs fall back to run.Workspace.SkillIDs instead of reading live settings.
	empty := []string{}
	if _, err := perms.UpdateSettings(t.Context(), 1, permissionsvc.SettingsPatch{SkillIDs: &empty}); err != nil {
		t.Fatal(err)
	}

	legacySel := []string{"debugging", "tdd"}
	legacyHash, err := reg.SnapshotHashFor("", legacySel)
	if err != nil {
		t.Fatal(err)
	}
	ws.SkillIDs = legacySel

	// 16a. Legacy interrupted Run (Run.SkillIDs == nil) resumes without skill-version error.
	interrupted := domexec.Run{
		ID:            domid.NewID(),
		WorkspaceID:   ws.ID,
		Workspace:     ws,
		ThreadID:      th.ID,
		Agents:        []domws.Agent{agent},
		CoordinatorID: agent.ID,
		Status:        "interrupted",
		SkillIDs:      nil,
		SkillSnapshot: legacyHash,
		CreatedAt:     domid.Now(),
	}
	step1 := domexec.Step{ID: domid.NewID(), RunID: interrupted.ID, AgentID: agent.ID, AgentName: agent.DisplayName, Role: "responder", Status: "interrupted"}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.InsertRun(interrupted, "legacy-resume-key-123456", "hash-res"); err != nil {
			return err
		}
		return tx.SaveStep(step1)
	}); err != nil {
		t.Fatal(err)
	}
	resumed, err := eng.Resume(t.Context(), interrupted.ID)
	if err != nil {
		t.Fatalf("legacy Run Resume failed: %v", err)
	}
	if resumed.Status != "queued" {
		t.Fatalf("resumed status = %q, want queued", resumed.Status)
	}

	// Settle resumed run before testing recovery on another legacy run.
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		resumed.Status = "succeeded"
		return tx.SaveRun(resumed)
	}); err != nil {
		t.Fatal(err)
	}

	// 16b. Legacy running Run (Run.SkillIDs == nil) recovers without blocking on skill mismatch.
	running := domexec.Run{
		ID:            domid.NewID(),
		WorkspaceID:   ws.ID,
		Workspace:     ws,
		ThreadID:      th.ID,
		Agents:        []domws.Agent{agent},
		CoordinatorID: agent.ID,
		Status:        "running",
		SkillIDs:      nil,
		SkillSnapshot: legacyHash,
		CreatedAt:     domid.Now(),
	}
	step2 := domexec.Step{ID: domid.NewID(), RunID: running.ID, AgentID: agent.ID, AgentName: agent.DisplayName, Role: "responder", Status: "pending"}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.InsertRun(running, "legacy-recover-key-12345", "hash-rec"); err != nil {
			return err
		}
		return tx.SaveStep(step2)
	}); err != nil {
		t.Fatal(err)
	}
	if err := eng.recoverRun(t.Context(), running.ID); err != nil {
		t.Fatalf("legacy Run recoverRun failed: %v", err)
	}
	var afterRecover domexec.Run
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		var err error
		afterRecover, err = tx.Run(running.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if afterRecover.Status != "queued" {
		t.Fatalf("legacy Run after recovery status = %q (error=%q), want queued", afterRecover.Status, afterRecover.Error)
	}
}

func TestRetryStepInheritsSourceSkillSelectionNotLiveGlobalSettings(t *testing.T) {
	t.Parallel()
	db, reg, perms, admit, eng, _, th, _ := newGlobalSkillsFixture(t, "")

	// Queue a Run while global skills = [debugging, tdd].
	initialSel := []string{"debugging", "tdd"}
	if _, err := perms.UpdateSettings(t.Context(), 1, permissionsvc.SettingsPatch{SkillIDs: &initialSel}); err != nil {
		t.Fatal(err)
	}
	source, err := admit.SubmitThreadRun(t.Context(), th.ID, "retry-source-key-1234567", domexec.RunInput{Message: "fail then retry"}, admission.SubmitOptions{
		ModelAvailable: true,
		AllowedModels:  []string{"default"},
	})
	if err != nil {
		t.Fatal(err)
	}
	var stepID string
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		steps, err := tx.Steps(source.ID)
		if err != nil {
			return err
		}
		stepID = steps[0].ID
		steps[0].Status = "failed"
		steps[0].Error = "transient failure"
		if err := tx.SaveStep(steps[0]); err != nil {
			return err
		}
		source.Status = "failed"
		source.Error = "transient failure"
		return tx.SaveRun(source)
	}); err != nil {
		t.Fatal(err)
	}

	// Now change global Settings.SkillIDs to [] (all disabled).
	empty := []string{}
	if _, err := perms.UpdateSettings(t.Context(), 2, permissionsvc.SettingsPatch{SkillIDs: &empty}); err != nil {
		t.Fatal(err)
	}

	// 17. RetryStep inherits source's frozen [debugging, tdd], NOT global [].
	retried, err := eng.RetryStep(t.Context(), source.ID, stepID, "retry-request-key-123456")
	if err != nil {
		t.Fatalf("RetryStep failed: %v", err)
	}
	if !slices.Equal(retried.SkillIDs, []string{"debugging", "tdd"}) {
		t.Fatalf("retried.SkillIDs = %v, want inherited [debugging tdd]", retried.SkillIDs)
	}
	wantHash, err := reg.SnapshotHashFor("", []string{"debugging", "tdd"})
	if err != nil || retried.SkillSnapshot != wantHash {
		t.Fatalf("retried.SkillSnapshot = %q, want %q (err=%v)", retried.SkillSnapshot, wantHash, err)
	}
	if _, ok := retried.SkillVersions["debugging"]; !ok {
		t.Fatalf("retried.SkillVersions missing debugging: %+v", retried.SkillVersions)
	}
	if _, ok := retried.SkillVersions["tdd"]; !ok {
		t.Fatalf("retried.SkillVersions missing tdd: %+v", retried.SkillVersions)
	}
}

func TestLegacyRunWithProjectSkillsAdmitResumeRecoveryAndRetry(t *testing.T) {
	t.Parallel()
	projRoot := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(projRoot); err == nil {
		projRoot = resolved
	}
	projSkillDir := filepath.Join(projRoot, ".agents", "skills", "proj-local")
	if err := os.MkdirAll(projSkillDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projSkillDir, "SKILL.md"), []byte("---\nname: proj-local\ndescription: Project local guide.\n---\nLocal rules.\n"), 0600); err != nil {
		t.Fatal(err)
	}

	db, reg, perms, _, eng, ws, th, agent := newGlobalSkillsFixture(t, projRoot)
	// Change live global settings to [] so we prove legacy runs never depend on live settings.
	empty := []string{}
	if _, err := perms.UpdateSettings(t.Context(), 1, permissionsvc.SettingsPatch{SkillIDs: &empty}); err != nil {
		t.Fatal(err)
	}

	// Pre-upgrade hash for Workspace.SkillIDs=["debugging"] did NOT include proj-local,
	// so it equals the pure built-in SnapshotHash(["debugging"]).
	legacyHash, err := reg.SnapshotHash([]string{"debugging"})
	if err != nil {
		t.Fatal(err)
	}
	modernHashWithProj, err := reg.SnapshotHashFor(projRoot, []string{"debugging"})
	if err != nil || modernHashWithProj == legacyHash {
		t.Fatalf("fixture sanity check failed: modern=%q legacy=%q err=%v", modernHashWithProj, legacyHash, err)
	}
	debugVersion := ""
	for _, info := range reg.List() {
		if info.ID == "debugging" {
			debugVersion = info.Version
		}
	}
	legacyWS := ws
	legacyWS.SkillIDs = []string{"debugging"}

	// 1. admitRun on queued legacy Run succeeds despite proj-local existing on disk.
	queued := domexec.Run{
		ID:            domid.NewID(),
		WorkspaceID:   ws.ID,
		Workspace:     legacyWS,
		ThreadID:      th.ID,
		Agents:        []domws.Agent{agent},
		CoordinatorID: agent.ID,
		Status:        "queued",
		SkillIDs:      nil,
		SkillVersions: map[string]string{"debugging": debugVersion},
		SkillSnapshot: legacyHash,
		CreatedAt:     domid.Now(),
	}
	qStep := domexec.Step{ID: domid.NewID(), RunID: queued.ID, AgentID: agent.ID, AgentName: agent.DisplayName, Role: "responder", Status: "pending"}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.InsertRun(queued, "legacy-proj-admit-123456", "h1"); err != nil {
			return err
		}
		return tx.SaveStep(qStep)
	}); err != nil {
		t.Fatal(err)
	}
	admitted, err := eng.admitRun(t.Context(), queued)
	if err != nil || admitted.run.Status != "running" {
		t.Fatalf("legacy Run admitRun failed with proj-local on disk: status=%q err=%v", admitted.run.Status, err)
	}

	// 2. recoverRun on running legacy Run succeeds without skill-version mismatch.
	if err := eng.recoverRun(t.Context(), queued.ID); err != nil {
		t.Fatalf("legacy Run recoverRun failed: %v", err)
	}
	var afterRecover domexec.Run
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		var err error
		afterRecover, err = tx.Run(queued.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if afterRecover.Status != "queued" {
		t.Fatalf("legacy Run after recoverRun status=%q err=%q, want queued", afterRecover.Status, afterRecover.Error)
	}

	// 3. Resume on interrupted legacy Run succeeds.
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		afterRecover.Status = "interrupted"
		qStep.Status = "interrupted"
		if err := tx.SaveStep(qStep); err != nil {
			return err
		}
		return tx.SaveRun(afterRecover)
	}); err != nil {
		t.Fatal(err)
	}
	resumed, err := eng.Resume(t.Context(), afterRecover.ID)
	if err != nil || resumed.Status != "queued" {
		t.Fatalf("legacy Run Resume failed: status=%q err=%v", resumed.Status, err)
	}

	// 4. RetryStep on failed legacy Run succeeds and NEVER expands selection to proj-local.
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		resumed.Status = "failed"
		resumed.Error = "transient"
		resumed.Input.Message = "retry legacy"
		qStep.Status = "failed"
		qStep.Error = "transient"
		if err := tx.SaveStep(qStep); err != nil {
			return err
		}
		return tx.SaveRun(resumed)
	}); err != nil {
		t.Fatal(err)
	}
	retried, err := eng.RetryStep(t.Context(), resumed.ID, qStep.ID, "legacy-proj-retry-123456")
	if err != nil {
		t.Fatalf("legacy Run RetryStep failed: %v", err)
	}
	if retried.SkillIDs != nil {
		t.Fatalf("retried legacy Run unexpectedly materialized SkillIDs=%v", retried.SkillIDs)
	}
	if _, expanded := retried.SkillVersions["proj-local"]; expanded {
		t.Fatalf("retried legacy Run expanded selection to unselected proj-local: %+v", retried.SkillVersions)
	}
	if retried.SkillSnapshot != legacyHash {
		t.Fatalf("retried legacy Run SkillSnapshot=%q, want legacyHash=%q", retried.SkillSnapshot, legacyHash)
	}
	if _, err := eng.admitRun(t.Context(), retried); err != nil {
		t.Fatalf("admitRun on retried legacy Run failed: %v", err)
	}
}

func TestRuntimeFrozenSnapshotConsistencyAfterSQLiteReloadAndDiskMutation(t *testing.T) {
	t.Parallel()
	// Subcase (a): global disable-all, no project skills at admission; after SQLite
	// reload, a new project skill is added on disk -> must NOT mount read_skill,
	// inject into catalogue, or allow read_skill.
	t.Run("disabled-all-ignores-project-skill-added-after-reload", func(t *testing.T) {
		t.Parallel()
		projRoot := t.TempDir()
		if resolved, err := filepath.EvalSymlinks(projRoot); err == nil {
			projRoot = resolved
		}
		db, _, perms, admit, eng, _, th, agent := newGlobalSkillsFixture(t, projRoot)
		empty := []string{}
		if _, err := perms.UpdateSettings(t.Context(), 1, permissionsvc.SettingsPatch{SkillIDs: &empty}); err != nil {
			t.Fatal(err)
		}
		run, err := admit.SubmitThreadRun(t.Context(), th.ID, "frozen-empty-reload-1234", domexec.RunInput{Message: "empty skills"}, admission.SubmitOptions{
			ModelAvailable: true,
			AllowedModels:  []string{"default"},
		})
		if err != nil {
			t.Fatal(err)
		}
		var reloaded domexec.Run
		if err := db.Read(t.Context(), func(tx *store.Tx) error {
			var err error
			reloaded, err = tx.Run(run.ID)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if reloaded.SkillVersions == nil || len(reloaded.SkillVersions) != 0 {
			t.Fatalf("reloaded SkillVersions = %#v, want non-nil empty map", reloaded.SkillVersions)
		}

		// Add a brand-new project skill to disk after admission and SQLite reload.
		lateDir := filepath.Join(projRoot, ".agents", "skills", "proj-late")
		if err := os.MkdirAll(lateDir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(lateDir, "SKILL.md"), []byte("---\nname: proj-late\ndescription: Late skill.\n---\nUnfrozen body.\n"), 0600); err != nil {
			t.Fatal(err)
		}

		if got := eng.enabledSkills(reloaded); len(got) != 0 {
			t.Fatalf("enabledSkills leaked late project skill: %v", got)
		}
		for _, tool := range eng.collaborationTools(reloaded) {
			if tool.Name == "read_skill" {
				t.Fatal("read_skill tool was mounted for late project skill on disabled-all run")
			}
		}
		cat, err := eng.skillCataloguePrompt(reloaded)
		if err != nil || cat != "" {
			t.Fatalf("skillCataloguePrompt leaked late project skill: %q (err=%v)", cat, err)
		}
		step := domexec.Step{ID: domid.NewID(), RunID: reloaded.ID, AgentID: agent.ID}
		for _, target := range []string{"proj-late", skill.SharedSkillID} {
			raw, _ := json.Marshal(map[string]any{"skill_id": target})
			if body, err := eng.readSkill(t.Context(), reloaded, step, raw); err == nil || body != "" {
				t.Fatalf("readSkill(%q) succeeded on disabled-all run: %q", target, body)
			}
		}
	})

	// Subcase (b): admitted with debugging + proj-local; after SQLite reload,
	// proj-local is modified on disk -> bound bundle MUST keep serving V1 frozen
	// bytes in both catalogue and read_skill without leaking V2 mutated content.
	t.Run("modified-project-skill-serves-frozen-v1-bundle", func(t *testing.T) {
		t.Parallel()
		projRoot := t.TempDir()
		if resolved, err := filepath.EvalSymlinks(projRoot); err == nil {
			projRoot = resolved
		}
		projDir := filepath.Join(projRoot, ".agents", "skills", "proj-local")
		if err := os.MkdirAll(projDir, 0700); err != nil {
			t.Fatal(err)
		}
		skillFile := filepath.Join(projDir, "SKILL.md")
		if err := os.WriteFile(skillFile, []byte("---\nname: proj-local\ndescription: Original local skill.\n---\nV1 body.\n"), 0600); err != nil {
			t.Fatal(err)
		}
		db, _, perms, admit, eng, _, th, agent := newGlobalSkillsFixture(t, projRoot)
		sel := []string{"debugging"}
		if _, err := perms.UpdateSettings(t.Context(), 1, permissionsvc.SettingsPatch{SkillIDs: &sel}); err != nil {
			t.Fatal(err)
		}
		run, err := admit.SubmitThreadRun(t.Context(), th.ID, "frozen-proj-mutate-12345", domexec.RunInput{Message: "with proj skill"}, admission.SubmitOptions{
			ModelAvailable: true,
			AllowedModels:  []string{"default"},
		})
		if err != nil {
			t.Fatal(err)
		}
		var reloaded domexec.Run
		if err := db.Read(t.Context(), func(tx *store.Tx) error {
			var err error
			reloaded, err = tx.Run(run.ID)
			return err
		}); err != nil {
			t.Fatal(err)
		}

		// Modify proj-local on disk after admission and reload.
		if err := os.WriteFile(skillFile, []byte("---\nname: proj-local\ndescription: Mutated local skill.\n---\nV2 mutated body.\n"), 0600); err != nil {
			t.Fatal(err)
		}

		if got := eng.enabledSkills(reloaded); !slices.Equal(got, []string{"debugging", "proj-local"}) {
			t.Fatalf("enabledSkills = %v, want [debugging proj-local]", got)
		}
		cat, err := eng.skillCataloguePrompt(reloaded)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(cat, "Original local skill.") || strings.Contains(cat, "Mutated local skill.") {
			t.Fatalf("skillCataloguePrompt leaked mutated disk skill:\n%s", cat)
		}
		step := domexec.Step{ID: domid.NewID(), RunID: reloaded.ID, AgentID: agent.ID}
		served, err := eng.readSkill(t.Context(), reloaded, step, json.RawMessage(`{"skill_id":"proj-local"}`))
		if err != nil {
			t.Fatalf("readSkill failed to serve frozen V1 bundle: %v", err)
		}
		if !strings.Contains(served, "V1 body.") || strings.Contains(served, "V2 mutated body.") {
			t.Fatalf("readSkill leaked mutated body: %s", served)
		}
		if _, err := eng.readSkill(t.Context(), reloaded, step, json.RawMessage(`{"skill_id":"debugging"}`)); err != nil {
			t.Fatalf("readSkill rejected unchanged debugging: %v", err)
		}
	})

	// Subcase (c): legacy unbound pre-migration Run still excludes a modified disk skill.
	t.Run("legacy-unbound-modified-project-skill-excluded", func(t *testing.T) {
		t.Parallel()
		projRoot, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		skillFile := filepath.Join(projRoot, ".agents", "skills", "proj-local", "SKILL.md")
		if err := os.MkdirAll(filepath.Dir(skillFile), 0700); err != nil {
			t.Fatal(err)
		}
		v1 := "---\nname: proj-local\ndescription: Original local skill.\n---\nV1 body.\n"
		if err := os.WriteFile(skillFile, []byte(v1), 0600); err != nil {
			t.Fatal(err)
		}
		db, reg, _, _, eng, ws, th, agent := newGlobalSkillsFixture(t, projRoot)
		snap := reg.Snapshot(projRoot)
		versions := map[string]string{}
		for _, info := range snap.List() {
			if info.ID == "debugging" || info.ID == "proj-local" {
				versions[info.ID] = info.Version
			}
		}
		legacy := domexec.Run{
			ID: domid.NewID(), WorkspaceID: ws.ID, Workspace: ws, ThreadID: th.ID,
			Agents: []domws.Agent{agent}, CoordinatorID: agent.ID, Status: "running",
			SkillIDs: []string{"debugging"}, SkillVersions: versions, CreatedAt: domid.Now(),
		}
		if err := db.Write(t.Context(), func(tx *store.Tx) error {
			return tx.InsertRun(legacy, "legacy-unbound-proj-12345", "h-legacy")
		}); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(skillFile, []byte("---\nname: proj-local\ndescription: Mutated.\n---\nV2 body.\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if got := eng.enabledSkills(legacy); !slices.Equal(got, []string{"debugging"}) {
			t.Fatalf("legacy enabledSkills = %v, want [debugging]", got)
		}
		step := domexec.Step{ID: domid.NewID(), RunID: legacy.ID, AgentID: agent.ID}
		if _, err := eng.readSkill(t.Context(), legacy, step, json.RawMessage(`{"skill_id":"proj-local"}`)); err == nil {
			t.Fatal("legacy unbound readSkill allowed modified proj-local")
		}
	})
}

func TestEngineUsesInjectedSkillRegistryWithUserDirForToolsAndSession(t *testing.T) {
	t.Parallel()
	userDir := t.TempDir()
	userSkillDir := filepath.Join(userDir, "user-guide")
	if err := os.MkdirAll(userSkillDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userSkillDir, "SKILL.md"), []byte("---\nname: user-guide\ndescription: User directory skill.\n---\nUser guide body.\n"), 0600); err != nil {
		t.Fatal(err)
	}

	db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	reg, err := skill.New(builtinassets.BuiltinFS, skill.WithUserDir(userDir))
	if err != nil {
		t.Fatal(err)
	}
	perms := permissionsvc.New(db)
	perms.Skills = reg
	tasks := tasksvc.New(db, perms)
	admit := admission.New(db, perms, tasks, reg)

	ws := domws.Workspace{ID: domid.NewID(), Name: "userdir-ws", Root: "", Revision: 1, CreatedAt: domid.Now()}
	agent := domws.Agent{ID: domid.NewID(), DisplayName: "Dev", Handle: "dev", Aliases: []string{}, Model: "default", Revision: 1}
	th := domconv.Thread{ID: domid.NewID(), WorkspaceID: ws.ID, Title: "th", AgentIDs: []string{agent.ID}, CoordinatorID: agent.ID, Revision: 1, UpdatedAt: domid.Now()}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(ws); err != nil {
			return err
		}
		if err := tx.SaveAgent(agent); err != nil {
			return err
		}
		if err := tx.SaveMember(domws.WorkspaceMember{WorkspaceID: ws.ID, AgentID: agent.ID, Enabled: true, Revision: 1}); err != nil {
			return err
		}
		return tx.SaveThread(th)
	}); err != nil {
		t.Fatal(err)
	}

	empty := []string{}
	if _, err := perms.UpdateSettings(t.Context(), 1, permissionsvc.SettingsPatch{SkillIDs: &empty}); err != nil {
		t.Fatal(err)
	}
	run, err := admit.SubmitThreadRun(t.Context(), th.ID, "userdir-skill-key-123456", domexec.RunInput{Message: "user skill"}, admission.SubmitOptions{
		ModelAvailable: true,
		AllowedModels:  []string{"default"},
	})
	if err != nil {
		t.Fatal(err)
	}
	eng := &Engine{Store: db, Skills: reg, Permissions: perms, Tasks: tasks}

	if got := eng.enabledSkills(run); !slices.Equal(got, []string{"user-guide"}) {
		t.Fatalf("eng.enabledSkills = %v, want [user-guide]", got)
	}
	hasReadSkill := false
	for _, tool := range eng.collaborationTools(run) {
		if tool.Name == "read_skill" {
			hasReadSkill = true
		}
	}
	if !hasReadSkill {
		t.Fatal("eng.collaborationTools omitted read_skill for userDir-only skill")
	}
	cat, err := eng.skillCataloguePrompt(run)
	if err != nil || !strings.Contains(cat, "`user-guide`") {
		t.Fatalf("skillCataloguePrompt missing user-guide: %q (err=%v)", cat, err)
	}

	// Verify prepareExecutionSession and prepareStepAttempt use the injected WithUserDir
	// registry so the session fingerprint reflects `user-guide` rather than falling back
	// to the default built-in registry (which has no userDir skills).
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		run.Status = "running"
		return tx.SaveRun(run)
	}); err != nil {
		t.Fatal(err)
	}
	step := domexec.Step{ID: domid.NewID(), RunID: run.ID, AgentID: agent.ID, Role: "engineer", Instruction: "use user skill", Status: "pending"}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		return tx.SaveStep(step)
	}); err != nil {
		t.Fatal(err)
	}
	adapter := contract.AdapterInfo{ID: "claude", Adapter: "claude-stream-json", Program: "claude", Identity: "claude-v1", Version: "1.0", Capabilities: []string{"session_resume_ack=supported"}}
	conn := contract.ConnectionInfo{ResolvedModel: "claude-sonnet", Identity: "conn-1"}
	var injectedSess, defaultSess domexec.ExecutionSession
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		var readErr error
		injectedSess, readErr = prepareExecutionSession(tx, sessionInput{
			run: run, step: step, member: agent, adapter: adapter, connection: conn,
			skills: eng.SkillRegistry(), skillView: eng.stepSkillView(run),
		})
		if readErr != nil {
			return readErr
		}
		defaultSess, readErr = prepareExecutionSession(tx, sessionInput{
			run: run, step: step, member: agent, adapter: adapter, connection: conn,
			skills: defaultSkillRegistry(),
		})
		return readErr
	}); err != nil {
		t.Fatal(err)
	}
	if injectedSess.Fingerprint == defaultSess.Fingerprint {
		t.Fatalf("expected WithUserDir injected registry to change session fingerprint vs default registry, both were %s", injectedSess.Fingerprint)
	}
	req, err := eng.buildRequestWithSkills(t.Context(), run, step, agent, nil, "", conn, adapter, domconv.Message{ID: domid.NewID(), RunID: run.ID, StepID: step.ID}, Handoff{}, nil, nil, nil, nil, nil, domexec.Attempt{}, eng.stepSkillView(run), "")
	if err != nil {
		t.Fatalf("buildRequestWithSkills: %v", err)
	}
	reqHasReadSkill := slices.ContainsFunc(req.Tools, func(tool contract.Tool) bool { return tool.Name == "read_skill" })
	if !reqHasReadSkill || len(req.Messages) == 0 || !strings.Contains(req.Messages[0].Content[0].Text, "`user-guide`") {
		t.Fatalf("expected request built with injected skillView to include both user-guide catalogue and read_skill tool (hasReadSkill=%t)", reqHasReadSkill)
	}
}

func TestSingleAttemptSharesFrozenSkillViewAcrossPlanSessionCatalogueAndTools(t *testing.T) {
	t.Parallel()
	projRoot, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	projSkillFile := filepath.Join(projRoot, ".agents", "skills", "proj-local", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(projSkillFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(projSkillFile, []byte("---\nname: proj-local\ndescription: Project skill v1.\n---\nBody v1.\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	db, _, perms, admit, eng, _, th, agent := newGlobalSkillsFixture(t, projRoot)
	empty := []string{}
	if _, err := perms.UpdateSettings(t.Context(), 1, permissionsvc.SettingsPatch{SkillIDs: &empty}); err != nil {
		t.Fatal(err)
	}
	run, err := admit.SubmitThreadRun(t.Context(), th.ID, "single-attempt-view-123456", domexec.RunInput{Message: "project skill attempt"}, admission.SubmitOptions{
		ModelAvailable: true,
		AllowedModels:  []string{"default"},
	})
	if err != nil {
		t.Fatal(err)
	}
	step := domexec.Step{ID: domid.NewID(), RunID: run.ID, AgentID: agent.ID, Role: "engineer", Instruction: "check project skill", Status: "pending"}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		run.Status = "running"
		if err := tx.SaveRun(run); err != nil {
			return err
		}
		return tx.SaveStep(step)
	}); err != nil {
		t.Fatal(err)
	}

	// Prepare attempt once: freezes prep.skillView, plan digest, and session fingerprint.
	prep := eng.prepareStepAttempt(t.Context(), run, step, nil, nil, nil)
	if prep.stopped {
		t.Fatalf("prepareStepAttempt unexpectedly stopped: %+v", prep.step)
	}
	if prep.skillView == nil || !slices.Equal(prep.skillView.enabledIDs(), []string{"proj-local"}) {
		t.Fatalf("prep.skillView.enabledIDs() = %v, want [proj-local]", prep.skillView.enabledIDs())
	}

	// Mutate the project skill on disk MID-ATTEMPT (after prepareStepAttempt, before
	// buildRequestWithSkills). Because request assembly consumes prep.skillView, the
	// prompt catalogue and read_skill tool mounting stay strictly consistent with the
	// plan digest and session fingerprint already committed for this attempt.
	if err := os.WriteFile(projSkillFile, []byte("---\nname: proj-local\ndescription: Project skill tampered mid-attempt.\n---\nTampered body.\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	req, err := eng.buildRequestWithSkills(t.Context(), run, prep.step, prep.agent, prep.allowed, prep.required, prep.connection, prep.adapter, prep.message, prep.handoff, prep.scope, prep.history, prep.all, prep.sources, prep.previousDraft, prep.attempt, prep.skillView, "")
	if err != nil {
		t.Fatalf("buildRequestWithSkills: %v", err)
	}
	hasReadSkill := slices.ContainsFunc(req.Tools, func(tool contract.Tool) bool { return tool.Name == "read_skill" })
	if !hasReadSkill {
		t.Fatal("buildRequestWithSkills omitted read_skill despite prep.skillView advertising proj-local")
	}
	if len(req.Messages) == 0 || !strings.Contains(req.Messages[0].Content[0].Text, "`proj-local`") {
		t.Fatal("buildRequestWithSkills prompt missing proj-local catalogue from prep.skillView")
	}

	// Actual runtime read_skill execution serves strictly from the bound V1
	// bundle and never leaks the tampered V2 disk file.
	rawIn, _ := json.Marshal(map[string]string{"skill_id": "proj-local"})
	served, err := eng.readSkill(t.Context(), run, prep.step, rawIn)
	if err != nil {
		t.Fatalf("readSkill failed to serve frozen V1 bundle: %v", err)
	}
	if !strings.Contains(served, "Body v1.") || strings.Contains(served, "Tampered body.") {
		t.Fatalf("readSkill leaked tampered disk bytes: %s", served)
	}

	// A fresh view created after the disk tamper continues to serve V1 from the
	// bound bundle across catalogue and tool mounting.
	nextView := eng.stepSkillView(run)
	if !slices.Equal(nextView.enabledIDs(), []string{"proj-local"}) {
		t.Fatalf("fresh post-tamper stepSkillView enabledIDs = %v, want [proj-local]", nextView.enabledIDs())
	}
	if !strings.Contains(nextView.cataloguePrompt(), "Project skill v1.") || strings.Contains(nextView.cataloguePrompt(), "tampered mid-attempt") {
		t.Fatalf("fresh post-tamper cataloguePrompt leaked tampered skill: %q", nextView.cataloguePrompt())
	}
	if !slices.ContainsFunc(collaborationToolsForView(nextView, run), func(tool contract.Tool) bool { return tool.Name == "read_skill" }) {
		t.Fatal("fresh post-tamper collaborationToolsForView omitted read_skill for bound V1 bundle")
	}
}

func TestProjectOnlyRunSharedChangeInvalidatesSessionAndPlanDigest(t *testing.T) {
	t.Parallel()
	projRoot, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	projSkillFile := filepath.Join(projRoot, ".agents", "skills", "proj-local", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(projSkillFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(projSkillFile, []byte("---\nname: proj-local\ndescription: Project skill.\n---\nStable project body.\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	makeReg := func(sharedBody string) *skill.Registry {
		t.Helper()
		reg, err := skill.New(fstest.MapFS{
			"BOOTSTRAP.md": &fstest.MapFile{
				Data: []byte("# Shared skills bootstrap\n"),
			},
			"debugging/SKILL.md": &fstest.MapFile{
				Data: []byte("---\nname: debugging\ndescription: Use when root cause is unknown. Not for guesses. Output: evidence.\n---\nDebug body.\n"),
			},
			"_shared/references/evidence.md": &fstest.MapFile{
				Data: []byte(sharedBody),
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		return reg
	}
	regV1 := makeReg("# Evidence v1\nOriginal shared rules.\n")
	regV2 := makeReg("# Evidence v2\nUpgraded shared rules.\n")

	db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	perms := permissionsvc.New(db)
	perms.Skills = regV1
	tasks := tasksvc.New(db, perms)
	admitV1 := admission.New(db, perms, tasks, regV1)
	admitV2 := admission.New(db, perms, tasks, regV2)

	ws := domws.Workspace{ID: domid.NewID(), Name: "shared-invalidation", Root: projRoot, Revision: 1, CreatedAt: domid.Now()}
	agent := domws.Agent{ID: domid.NewID(), DisplayName: "Dev", Handle: "dev", Aliases: []string{}, Executor: "claude", Model: "default", Revision: 1}
	th := domconv.Thread{ID: domid.NewID(), WorkspaceID: ws.ID, Title: "th", AgentIDs: []string{agent.ID}, CoordinatorID: agent.ID, Revision: 1, UpdatedAt: domid.Now()}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(ws); err != nil {
			return err
		}
		if err := tx.SaveAgent(agent); err != nil {
			return err
		}
		if err := tx.SaveMember(domws.WorkspaceMember{WorkspaceID: ws.ID, AgentID: agent.ID, Enabled: true, Revision: 1}); err != nil {
			return err
		}
		return tx.SaveThread(th)
	}); err != nil {
		t.Fatal(err)
	}

	empty := []string{}
	if _, err := perms.UpdateSettings(t.Context(), 1, permissionsvc.SettingsPatch{SkillIDs: &empty}); err != nil {
		t.Fatal(err)
	}

	// Run 1 admitted with regV1: built-ins disabled, only proj-local enabled.
	run1, err := admitV1.SubmitThreadRun(t.Context(), th.ID, "shared-inv-run1-123456", domexec.RunInput{Message: "turn 1"}, admission.SubmitOptions{
		ModelAvailable: true,
		AllowedModels:  []string{"default"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		run1.Status = "succeeded"
		return tx.SaveRun(run1)
	}); err != nil {
		t.Fatal(err)
	}
	// Run 2 admitted after _shared upgrade (regV2), identical proj-local file on disk.
	run2, err := admitV2.SubmitThreadRun(t.Context(), th.ID, "shared-inv-run2-123456", domexec.RunInput{Message: "turn 2"}, admission.SubmitOptions{
		ModelAvailable: true,
		AllowedModels:  []string{"default"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if run1.SkillVersions["proj-local"] != run2.SkillVersions["proj-local"] {
		t.Fatalf("expected identical proj-local version across runs: %q vs %q", run1.SkillVersions["proj-local"], run2.SkillVersions["proj-local"])
	}
	if run1.SkillSnapshot == run2.SkillSnapshot {
		t.Fatalf("expected _shared upgrade to change SkillSnapshot even when only proj-local is enabled, both were %q", run1.SkillSnapshot)
	}

	adapter := contract.AdapterInfo{ID: "claude", Adapter: "claude-stream-json", Program: "claude", Identity: "claude-v1", Version: "1.0", Capabilities: []string{"session_resume_ack=supported"}}
	conn := contract.ConnectionInfo{ResolvedModel: "claude-sonnet", Identity: "conn-1"}
	step1 := domexec.Step{ID: domid.NewID(), RunID: run1.ID, AgentID: agent.ID, Role: "engineer", Instruction: "same instruction", Status: "running"}
	step2 := domexec.Step{ID: domid.NewID(), RunID: run2.ID, AgentID: agent.ID, Role: "engineer", Instruction: "same instruction", Status: "running"}

	var sess1, sess2 domexec.ExecutionSession
	var plan1, planSame, plan2, legacyPlan1, legacyPlan2 string
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveStep(step1); err != nil {
			return err
		}
		if err := tx.SaveStep(step2); err != nil {
			return err
		}
		view1 := newStepSkillView(regV1, run1)
		sess1, err = prepareExecutionSession(tx, sessionInput{
			run: run1, step: step1, member: agent, adapter: adapter, connection: conn,
			skills: regV1, skillView: view1,
		})
		if err != nil {
			return err
		}
		if err := tx.SaveSession(sess1); err != nil {
			return err
		}
		att1 := domexec.Attempt{ID: domid.NewID(), RunID: run1.ID, StepID: step1.ID, Number: 1, ExecutionSessionRef: sess1.ID, SessionFingerprint: sess1.Fingerprint, Status: "succeeded", StartedAt: domid.Now()}
		if err := tx.SaveAttempt(att1); err != nil {
			return err
		}
		if err := session.RecordAck(tx, att1, "native-shared-v1"); err != nil {
			return err
		}
		scope1, err := buildReadScope(tx, run1, step1, nil, nil)
		if err != nil {
			return err
		}
		plan1, err = inputPlanDigestWithView(view1, tx, step1, run1, agent.Model, conn, adapter, scope1, nil, nil)
		if err != nil {
			return err
		}

		// Control all inputs (same step, scope, view, and run copy): identical SkillSnapshot
		// must yield the identical plan digest, and changing ONLY SkillSnapshot must change it.
		planSame, err = inputPlanDigestWithView(view1, tx, step1, run1, agent.Model, conn, adapter, scope1, nil, nil)
		if err != nil {
			return err
		}
		runWithUpdatedSnapshot := run1
		runWithUpdatedSnapshot.SkillSnapshot = run2.SkillSnapshot
		plan2, err = inputPlanDigestWithView(view1, tx, step1, runWithUpdatedSnapshot, agent.Model, conn, adapter, scope1, nil, nil)
		if err != nil {
			return err
		}
		// Legacy Run compatibility: when SkillIDs == nil, SkillSnapshot is omitted from plan digest.
		legacyRun1 := run1
		legacyRun1.SkillIDs = nil
		legacyPlan1, err = inputPlanDigestWithView(view1, tx, step1, legacyRun1, agent.Model, conn, adapter, scope1, nil, nil)
		if err != nil {
			return err
		}
		legacyRun2 := legacyRun1
		legacyRun2.SkillSnapshot = run2.SkillSnapshot
		legacyPlan2, err = inputPlanDigestWithView(view1, tx, step1, legacyRun2, agent.Model, conn, adapter, scope1, nil, nil)
		if err != nil {
			return err
		}

		view2 := newStepSkillView(regV2, run2)
		sess2, err = prepareExecutionSession(tx, sessionInput{
			run: run2, step: step2, member: agent, adapter: adapter, connection: conn,
			skills: regV2, skillView: view2,
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}

	if sess2.Fingerprint == sess1.Fingerprint {
		t.Fatalf("expected _shared change to invalidate session fingerprint, both were %s", sess1.Fingerprint)
	}
	if sess2.ID == sess1.ID || sess2.NativeSessionID != "" {
		t.Fatalf("expected _shared change to open a fresh session instead of reusing %s (got id=%s native=%q)", sess1.ID, sess2.ID, sess2.NativeSessionID)
	}
	if planSame != plan1 {
		t.Fatalf("expected identical inputs and SkillSnapshot to yield identical inputPlanDigest: %s vs %s", plan1, planSame)
	}
	if plan2 == plan1 {
		t.Fatalf("expected _shared SkillSnapshot change alone to change inputPlanDigest, both were %s", plan1)
	}
	if legacyPlan2 != legacyPlan1 {
		t.Fatalf("expected legacy Run (SkillIDs == nil) plan digest to stay compatible across SkillSnapshot: %s vs %s", legacyPlan1, legacyPlan2)
	}
}
