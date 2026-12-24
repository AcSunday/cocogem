package skill

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func testSkillFS(body string) fstest.MapFS {
	return fstest.MapFS{
		"BOOTSTRAP.md": &fstest.MapFile{Data: []byte("# Bootstrap\n")},
		"_shared/references/rule.md": &fstest.MapFile{
			Data: []byte("shared rule\n"),
		},
		"alpha/SKILL.md": &fstest.MapFile{
			Data: []byte("---\nname: alpha\ndescription: Use when testing. Not for prod. Output: ok.\n---\n\n" + body + "\n"),
		},
	}
}

func TestDataDirUnpackLiveEditCustomAndPrecedence(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "skills")
	projDir := t.TempDir()
	reg, err := New(testSkillFS("v1 official body"), WithDataDir(dataDir))
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewGlobalSyncManager(reg)
	ov, err := mgr.Sync()
	if err != nil {
		t.Fatal(err)
	}
	if len(ov.Skills) != 1 || ov.Skills[0].SyncState != "current" {
		t.Fatalf("expected initial unpack current, got %+v", ov.Skills)
	}

	// User customizes built-in skill directly on disk.
	customBuiltIn := "---\nname: alpha\ndescription: Use when testing. Not for prod. Output: ok.\n---\n\ndisk customized body\n"
	if err := WriteLocalSkillFile(dataDir, "alpha", customBuiltIn); err != nil {
		t.Fatal(err)
	}
	// Custom global skill and conflicting project skill.
	customGlobal := "---\nname: my-global\ndescription: Global custom skill.\n---\n\nGlobal guidance.\n"
	if err := WriteLocalSkillFile(dataDir, "my-global", customGlobal); err != nil {
		t.Fatal(err)
	}
	projSkillDir := filepath.Join(projDir, ".agents", "skills", "my-global")
	if err := os.MkdirAll(projSkillDir, 0700); err != nil {
		t.Fatal(err)
	}
	projContent := "---\nname: my-global\ndescription: Project override.\n---\n\nProject guidance.\n"
	if err := os.WriteFile(filepath.Join(projSkillDir, "SKILL.md"), []byte(projContent), 0600); err != nil {
		t.Fatal(err)
	}

	snap := reg.Snapshot(projDir)
	gotAlpha, err := snap.Read("alpha", "SKILL.md")
	if err != nil || !strings.Contains(gotAlpha, "disk customized body") {
		t.Fatalf("expected live dataDir edit for alpha, got %q err=%v", gotAlpha, err)
	}
	gotGlobal, err := snap.Read("my-global", "SKILL.md")
	if err != nil || !strings.Contains(gotGlobal, "Project guidance.") {
		t.Fatalf("expected project skill to override global custom skill, got %q err=%v", gotGlobal, err)
	}
	snapEmpty := reg.Snapshot(t.TempDir())
	gotGlobal2, err := snapEmpty.Read("my-global", "SKILL.md")
	if err != nil || !strings.Contains(gotGlobal2, "Global guidance.") {
		t.Fatalf("expected global custom skill on empty project, got %q err=%v", gotGlobal2, err)
	}

	// Broken built-in file is isolated without crashing.
	if err := os.WriteFile(filepath.Join(dataDir, "alpha", "SKILL.md"), []byte("broken no frontmatter"), 0600); err != nil {
		t.Fatal(err)
	}
	broken := InspectLocalSkill(dataDir, "alpha")
	if broken.Valid || broken.Err == "" {
		t.Fatalf("expected invalid status, got %+v", broken)
	}
	snapBroken := reg.Snapshot(t.TempDir())
	if _, err := snapBroken.Read("alpha", "SKILL.md"); err == nil {
		t.Fatal("broken built-in should not silently fall back to binary bytes")
	}

	// Symlink directory is rejected.
	symTarget := t.TempDir()
	_ = os.WriteFile(filepath.Join(symTarget, "SKILL.md"), []byte(customGlobal), 0600)
	_ = os.Symlink(symTarget, filepath.Join(dataDir, "sym-skill"))
	if st := InspectLocalSkill(dataDir, "sym-skill"); st.Valid || st.Err == "" {
		t.Fatalf("expected symlink rejection, got %+v", st)
	}
}

func TestGlobalSyncThreeWayProtectionAndBackup(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "skills")
	// 1. Start on v1 binary -> unpacked & current.
	regV1, err := New(testSkillFS("v1 official body"), WithDataDir(dataDir))
	if err != nil {
		t.Fatal(err)
	}
	mgrV1 := NewGlobalSyncManager(regV1)
	if ov, err := mgrV1.Sync(); err != nil || ov.Skills[0].SyncState != "current" {
		t.Fatalf("v1 unpack failed: %+v err=%v", ov, err)
	}

	// 2. Unmodified locally + v2 official -> silent auto-update.
	regV2, err := New(testSkillFS("v2 official body"), WithDataDir(dataDir))
	if err != nil {
		t.Fatal(err)
	}
	mgrV2 := NewGlobalSyncManager(regV2)
	ov, err := mgrV2.Sync()
	if err != nil || ov.Skills[0].SyncState != "current" || !strings.Contains(ov.Skills[0].LocalContent, "v2 official body") {
		t.Fatalf("expected silent upgrade to v2, got %+v err=%v", ov, err)
	}

	// 3. Customize locally while official is v2 -> customized.
	custom := "---\nname: alpha\ndescription: Use when testing. Not for prod. Output: ok.\n---\n\nuser custom edit\n"
	ov, err = mgrV2.SaveGlobalSkill("alpha", custom)
	if err != nil || ov.Skills[0].SyncState != "customized" || !ov.Skills[0].HasBackup {
		t.Fatalf("expected customized with backup, got %+v err=%v", ov, err)
	}

	// 4. Official upgrades to v3 while locally customized -> update_available, NEVER overwrite!
	regV3, err := New(testSkillFS("v3 official body"), WithDataDir(dataDir))
	if err != nil {
		t.Fatal(err)
	}
	mgrV3 := NewGlobalSyncManager(regV3)
	ov, err = mgrV3.Sync()
	if err != nil || ov.Skills[0].SyncState != "update_available" || ov.PendingUpdateCount != 1 {
		t.Fatalf("expected update_available, got %+v err=%v", ov, err)
	}
	if !strings.Contains(ov.Skills[0].LocalContent, "user custom edit") {
		t.Fatal("user customization was overwritten by official upgrade!")
	}
	if ov.Skills[0].OfficialDiff == "" {
		t.Fatal("expected non-empty official diff")
	}

	// 5. Ignore update -> ignored; pending count drops to 0.
	ov, err = mgrV3.IgnoreUpdate("alpha")
	if err != nil || ov.Skills[0].SyncState != "ignored" || ov.PendingUpdateCount != 0 {
		t.Fatalf("expected ignored state, got %+v err=%v", ov, err)
	}

	// 6. Apply official -> current v3, user edit backed up; RestoreBackup swaps back!
	ov, err = mgrV3.ApplyOfficial("alpha")
	if err != nil || ov.Skills[0].SyncState != "current" || !strings.Contains(ov.Skills[0].LocalContent, "v3 official body") {
		t.Fatalf("expected applied v3, got %+v err=%v", ov, err)
	}
	// Applying official again when already identical must NOT overwrite the user backup.
	ov, err = mgrV3.ApplyOfficial("alpha")
	if err != nil {
		t.Fatal(err)
	}
	ov, err = mgrV3.RestoreBackup("alpha")
	if err != nil || !strings.Contains(ov.Skills[0].LocalContent, "user custom edit") {
		t.Fatalf("expected backup restore to recover user custom edit, got %+v err=%v", ov, err)
	}

	// 7. Refuse deleting built-in or _shared.
	if _, err := mgrV3.DeleteCustomSkill("alpha"); err == nil {
		t.Fatal("must refuse deleting built-in skill")
	}
	if _, err := mgrV3.DeleteCustomSkill(SharedSkillID); err == nil {
		t.Fatal("must refuse deleting _shared")
	}
	// Allow creating and deleting custom global skill.
	customSkill := "---\nname: my-helper\ndescription: Custom helper.\n---\n\nHelper instructions.\n"
	ov, err = mgrV3.SaveGlobalSkill("my-helper", customSkill)
	if err != nil || len(ov.CustomSkills) != 1 {
		t.Fatalf("expected 1 custom skill, got %+v err=%v", ov.CustomSkills, err)
	}
	ov, err = mgrV3.DeleteCustomSkill("my-helper")
	if err != nil || len(ov.CustomSkills) != 0 {
		t.Fatalf("expected custom skill deleted, got %+v err=%v", ov.CustomSkills, err)
	}
}
