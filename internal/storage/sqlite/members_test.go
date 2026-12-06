package sqlite

import (
	"context"
	"encoding/json"
	"errors"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	"path/filepath"
	"reflect"
	"testing"

	// TestGlobalMemberSharingAndWorkspaceRevocation verifies that membership and
	// enablement are enforced while the legacy per-workspace tool array no longer
	// intersects the profile's tools (that array is audit data after the redesign).
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
)

func TestGlobalMemberSharingAndWorkspaceRevocation(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	agent := domws.Agent{ID: "member", DisplayName: "成员", Handle: "member", Model: "default", Revision: 1}
	if err := s.Write(t.Context(), func(tx *Tx) error {
		for _, id := range []string{"one", "two"} {
			if err := tx.SaveWorkspace(domws.Workspace{ID: id, Name: id, Revision: 1}); err != nil {
				return err
			}
		}
		if err := tx.SaveAgent(agent); err != nil {
			return err
		}
		if err := tx.SaveMember(domws.WorkspaceMember{WorkspaceID: "one", AgentID: agent.ID, Enabled: true, Revision: 1}); err != nil {
			return err
		}
		return tx.SaveMember(domws.WorkspaceMember{WorkspaceID: "two", AgentID: agent.ID, Enabled: true, Revision: 1})
	}); err != nil {
		t.Fatal(err)
	}
	assertMember := func(workspace string, disabled bool) {
		t.Helper()
		if err := s.Read(t.Context(), func(tx *Tx) error {
			got, err := tx.WorkspaceAgent(workspace, agent.ID)
			if err != nil || got.ID != agent.ID || got.DisplayName != agent.DisplayName || got.Disabled != disabled {
				t.Fatalf("unexpected effective member: %+v, %v", got, err)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	assertMember("one", false)
	assertMember("two", false)
	agent.DisplayName, agent.Revision = "新名称", 2
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.SaveAgent(agent) }); err != nil {
		t.Fatal(err)
	}
	assertMember("one", false)
	assertMember("two", false)
	if err := s.Write(t.Context(), func(tx *Tx) error {
		member, err := tx.Member("one", agent.ID)
		if err != nil {
			return err
		}
		member.Enabled, member.Revision = false, 2
		return tx.SaveMember(member)
	}); err != nil {
		t.Fatal(err)
	}
	assertMember("one", true)
	assertMember("two", false)
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.DeleteWorkspace("one") }); err != nil {
		t.Fatal(err)
	}
	assertMember("two", false)
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.DeleteMember("two", agent.ID) }); err != nil {
		t.Fatal(err)
	}
	if err := s.Read(context.Background(), func(tx *Tx) error {
		if _, err := tx.WorkspaceAgent("two", agent.ID); !errors.Is(err, ErrNotFound) {
			t.Fatal("revoked membership remains available", err)
		}
		_, err := tx.Agent(agent.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestAgentProfileDeletionCleansLinksThreadsAndDefaults(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	gone := domws.Agent{ID: "gone", DisplayName: "待删除", Handle: "gone", Model: "default", Revision: 1}
	kept := domws.Agent{ID: "kept", DisplayName: "保留", Handle: "kept", Model: "default", Revision: 1}
	thread := domconv.Thread{ID: "thread", WorkspaceID: "ws", Title: "会话", AgentIDs: []string{gone.ID, kept.ID}, CoordinatorID: gone.ID, Revision: 1, UpdatedAt: domid.Now()}
	if err := s.Write(t.Context(), func(tx *Tx) error {
		if err := tx.SaveWorkspace(domws.Workspace{ID: "ws", Name: "空间", Revision: 1}); err != nil {
			return err
		}
		for _, agent := range []domws.Agent{gone, kept} {
			if err := tx.SaveAgent(agent); err != nil {
				return err
			}
			if err := tx.SaveMember(domws.WorkspaceMember{WorkspaceID: "ws", AgentID: agent.ID, Enabled: true, Revision: 1}); err != nil {
				return err
			}
		}
		if err := tx.SaveThread(thread); err != nil {
			return err
		}
		settings, err := tx.Settings()
		if err != nil {
			return err
		}
		settings.DefaultCoordinatorID = gone.ID
		_ = kept
		return tx.SaveSettings(settings)
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.DeleteAgentProfile(gone.ID) }); err != nil {
		t.Fatal(err)
	}
	if err := s.Read(t.Context(), func(tx *Tx) error {
		if _, err := tx.Agent(gone.ID); !errors.Is(err, ErrNotFound) {
			t.Fatalf("deleted profile still exists: %v", err)
		}
		if _, err := tx.Member("ws", gone.ID); !errors.Is(err, ErrNotFound) {
			t.Fatalf("deleted workspace link still exists: %v", err)
		}
		updated, err := tx.Thread(thread.ID)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(updated.AgentIDs, []string{kept.ID}) || updated.CoordinatorID != kept.ID || updated.Revision != 2 {
			t.Fatalf("thread roster was not cleaned: %+v", updated)
		}
		settings, err := tx.Settings()
		if err != nil {
			return err
		}
		if settings.DefaultCoordinatorID != "" {
			t.Fatalf("defaults still reference the deleted profile: %+v", settings)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestMemberNameConflictsAreScopedAndRollbackProfileEdit(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	first := domws.Agent{ID: "first", WorkspaceID: "one", Handle: "same", DisplayName: "一", Model: "default", Revision: 1}
	second := first
	second.ID, second.WorkspaceID = "second", "two"
	third := second
	third.ID, third.Handle, third.Aliases = "third", "third", []string{"distinct"}
	if err := s.Write(t.Context(), func(tx *Tx) error {
		for _, id := range []string{"one", "two"} {
			if err := tx.SaveWorkspace(domws.Workspace{ID: id, Revision: 1}); err != nil {
				return err
			}
		}
		for _, agent := range []domws.Agent{first, second, third} {
			if err := tx.SaveAgent(agent); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Write(t.Context(), func(tx *Tx) error {
		return tx.SaveMember(domws.WorkspaceMember{WorkspaceID: "one", AgentID: second.ID, Enabled: true, Revision: 1})
	}); err == nil {
		t.Fatal("same handle admitted to one workspace")
	}
	third.Aliases, third.Revision = []string{"SAME"}, 2
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.SaveAgent(third) }); err == nil {
		t.Fatal("alias conflicts with existing workspace handle")
	}
	if err := s.Read(t.Context(), func(tx *Tx) error {
		got, err := tx.Agent(third.ID)
		if got.Revision != 1 || !reflect.DeepEqual(got.Aliases, []string{"distinct"}) {
			b, _ := json.Marshal(got)
			t.Fatalf("failed edit escaped rollback: %s", b)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}
