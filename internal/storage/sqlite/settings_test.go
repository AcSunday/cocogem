package sqlite

import (
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

func TestSettingsPersistAcrossReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.sqlite")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Read(t.Context(), func(tx *Tx) error {
		value, err := tx.Settings()
		if err != nil || value.Revision != 1 || value.DefaultCoordinatorID != "" || value.RetentionDays != domws.DefaultRetentionDays {
			t.Fatalf("unset settings: %+v, %v", value, err)
		}
		if value.ExecutionMode != domperm.ExecutionWorkspaceAutonomous || value.PermissionEpoch != 1 {
			t.Fatalf("unset execution policy: %+v", value)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	want := domws.Settings{
		Revision:             2,
		DefaultCoordinatorID: "agent-a",
		RetentionDays:        domws.DefaultRetentionDays,
		CollaborationBudget:  domtask.DefaultBudgetPolicy(),
		ExecutionMode:        domperm.ExecutionWorkspaceAutonomous,
		PermissionEpoch:      3,
	}
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.SaveSettings(want) }); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	for reopen := range 2 {
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Read(t.Context(), func(tx *Tx) error {
			got, err := tx.Settings()
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("reopen %d lost settings: %+v, %v", reopen, got, err)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSkillIDsEmptyVsNilPersistAcrossReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.sqlite")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}

	// Unset store starts with nil (all built-ins enabled).
	if err := s.Read(t.Context(), func(tx *Tx) error {
		got, err := tx.Settings()
		if err != nil {
			return err
		}
		if got.SkillIDs != nil {
			t.Fatalf("initial SkillIDs = %#v, want nil", got.SkillIDs)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Persist explicit empty slice [] (all disabled) on Settings and Run.
	ws := domws.Workspace{ID: domid.NewID(), Name: "ws", Revision: 1, CreatedAt: domid.Now()}
	th := domconv.Thread{ID: domid.NewID(), WorkspaceID: ws.ID, Title: "th", Revision: 1, UpdatedAt: domid.Now()}
	emptyRun := domexec.Run{
		ID:            domid.NewID(),
		WorkspaceID:   ws.ID,
		Workspace:     ws,
		ThreadID:      th.ID,
		Status:        "queued",
		SkillIDs:      []string{},
		SkillVersions: map[string]string{},
		CreatedAt:     domid.Now(),
	}
	legacyRun := domexec.Run{
		ID:            domid.NewID(),
		WorkspaceID:   ws.ID,
		Workspace:     domws.Workspace{ID: ws.ID, Name: "ws", SkillIDs: []string{"debugging"}},
		ThreadID:      th.ID,
		Status:        "interrupted",
		SkillIDs:      nil,
		SkillVersions: nil,
		CreatedAt:     domid.Now(),
	}
	if err := s.Write(t.Context(), func(tx *Tx) error {
		if err := tx.SaveSettings(domws.Settings{
			Revision:            2,
			RetentionDays:       domws.DefaultRetentionDays,
			CollaborationBudget: domtask.DefaultBudgetPolicy(),
			ExecutionMode:       domperm.ExecutionWorkspaceAutonomous,
			PermissionEpoch:     1,
			SkillIDs:            []string{},
		}); err != nil {
			return err
		}
		if err := tx.SaveWorkspace(ws); err != nil {
			return err
		}
		if err := tx.SaveThread(th); err != nil {
			return err
		}
		if err := tx.InsertRun(emptyRun, "key-empty-run-12345678", "hash1"); err != nil {
			return err
		}
		return tx.InsertRun(legacyRun, "key-legacy-run-1234567", "hash2")
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopen and verify [] stayed non-nil [] (not nil), while legacy nil stayed nil.
	s2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if err := s2.Read(t.Context(), func(tx *Tx) error {
		gotSettings, err := tx.Settings()
		if err != nil {
			return err
		}
		if gotSettings.SkillIDs == nil || len(gotSettings.SkillIDs) != 0 {
			t.Fatalf("reopened Settings.SkillIDs = %#v, want non-nil empty []string{}", gotSettings.SkillIDs)
		}
		gotEmptyRun, err := tx.Run(emptyRun.ID)
		if err != nil {
			return err
		}
		if gotEmptyRun.SkillIDs == nil || len(gotEmptyRun.SkillIDs) != 0 {
			t.Fatalf("reopened empty Run.SkillIDs = %#v, want non-nil empty []string{}", gotEmptyRun.SkillIDs)
		}
		if gotEmptyRun.SkillVersions == nil || len(gotEmptyRun.SkillVersions) != 0 {
			t.Fatalf("reopened empty Run.SkillVersions = %#v, want non-nil empty map", gotEmptyRun.SkillVersions)
		}
		if eff := gotEmptyRun.EffectiveSkillIDs(); eff == nil || len(eff) != 0 {
			t.Fatalf("empty Run EffectiveSkillIDs = %#v, want non-nil []", eff)
		}
		gotLegacyRun, err := tx.Run(legacyRun.ID)
		if err != nil {
			return err
		}
		if gotLegacyRun.SkillIDs != nil {
			t.Fatalf("reopened legacy Run.SkillIDs = %#v, want nil", gotLegacyRun.SkillIDs)
		}
		if gotLegacyRun.SkillVersions != nil {
			t.Fatalf("reopened legacy Run.SkillVersions = %#v, want nil", gotLegacyRun.SkillVersions)
		}
		if eff := gotLegacyRun.EffectiveSkillIDs(); !slices.Equal(eff, []string{"debugging"}) {
			t.Fatalf("legacy Run EffectiveSkillIDs = %v, want [debugging]", eff)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
