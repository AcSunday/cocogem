package permissionsvc

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/AcSunday/cocogem/internal/skill"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	builtinassets "github.com/AcSunday/cocogem/skills"
)

func TestUpdateSettingsSkillIDsStrictValidationAndNormalization(t *testing.T) {
	t.Parallel()
	db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// Without Skills registry injected, patching skill_ids must explicitly fail.
	svc := New(db)
	subset := []string{"debugging"}
	if _, err := svc.UpdateSettings(t.Context(), 1, SettingsPatch{SkillIDs: &subset}); !IsCode(err, "invalid_request") {
		t.Fatalf("nil Skills registry accepted skill_ids patch: err=%v", err)
	}

	reg, err := skill.New(builtinassets.BuiltinFS)
	if err != nil {
		t.Fatal(err)
	}
	svc.Skills = reg

	// Unknown ID and _shared are strictly rejected without modifying stored settings.
	for _, bad := range [][]string{{"nope"}, {skill.SharedSkillID}, {"debugging", "proj-only"}} {
		b := bad
		if _, err := svc.UpdateSettings(t.Context(), 1, SettingsPatch{SkillIDs: &b}); !IsCode(err, "invalid_request") {
			t.Fatalf("bad skill_ids %v error = %v, want invalid_request", bad, err)
		}
	}

	// Empty slice disables all built-ins without moving PermissionEpoch.
	empty := []string{}
	change, err := svc.UpdateSettings(t.Context(), 1, SettingsPatch{SkillIDs: &empty})
	if err != nil {
		t.Fatal(err)
	}
	if !change.SkillsMoved || change.PermissionMoved || change.Settings.PermissionEpoch != 1 {
		t.Fatalf("unexpected change flags: %+v", change)
	}
	if change.Settings.SkillIDs == nil || len(change.Settings.SkillIDs) != 0 {
		t.Fatalf("SkillIDs = %#v, want non-nil []", change.Settings.SkillIDs)
	}

	// Deduplication and canonical ordering.
	unordered := []string{"tdd", "debugging", "tdd"}
	change, err = svc.UpdateSettings(t.Context(), change.Settings.Revision, SettingsPatch{SkillIDs: &unordered})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(change.Settings.SkillIDs, []string{"debugging", "tdd"}) {
		t.Fatalf("SkillIDs = %v, want [debugging tdd]", change.Settings.SkillIDs)
	}

	// Stale revision returns revision_conflict.
	if _, err := svc.UpdateSettings(t.Context(), 1, SettingsPatch{SkillIDs: &empty}); !IsCode(err, "revision_conflict") {
		t.Fatalf("stale revision err = %v, want revision_conflict", err)
	}

	// Submitting every built-in ID normalizes to nil (product default).
	allIDs := make([]string, 0, len(reg.List()))
	for _, info := range reg.List() {
		allIDs = append(allIDs, info.ID)
	}
	change, err = svc.UpdateSettings(t.Context(), change.Settings.Revision, SettingsPatch{SkillIDs: &allIDs})
	if err != nil {
		t.Fatal(err)
	}
	if change.Settings.SkillIDs != nil {
		t.Fatalf("all built-in IDs did not normalize to nil: %#v", change.Settings.SkillIDs)
	}
}
