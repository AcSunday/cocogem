package sqlite

import (
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	"path/filepath"
	"reflect"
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
