package sqlite

import (
	"fmt"
	"path/filepath"
	"testing"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
)

func TestThreadUnreadDoesNotBumpRevisionOrUpdatedAt(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	const ts = "2026-12-25T06:00:00Z"
	err = db.Write(t.Context(), func(tx *Tx) error {
		if err := tx.SaveWorkspace(domws.Workspace{ID: "ws1", Name: "ws1", Revision: 1}); err != nil {
			return err
		}
		return tx.SaveThread(domconv.Thread{
			ID: "th1", WorkspaceID: "ws1", Title: "hello", Revision: 3, UpdatedAt: ts,
		})
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := db.Write(t.Context(), func(tx *Tx) error {
		return tx.SetThreadUnread("th1", true, "2026-12-25T06:05:00Z")
	}); err != nil {
		t.Fatal(err)
	}

	if err := db.Read(t.Context(), func(tx *Tx) error {
		th, err := tx.Thread("th1")
		if err != nil {
			return err
		}
		if !th.Unread || th.Revision != 3 || th.UpdatedAt != ts {
			t.Fatalf("unexpected thread after SetThreadUnread(true): %+v", th)
		}
		list, err := tx.Threads("ws1")
		if err != nil || len(list) != 1 || !list[0].Unread {
			t.Fatalf("unexpected Threads projection: %+v err=%v", list, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	if err := db.Write(t.Context(), func(tx *Tx) error {
		if err := tx.SaveThread(domconv.Thread{
			ID: "th1", WorkspaceID: "ws1", Title: "renamed", Revision: 4, UpdatedAt: ts, Unread: true,
		}); err != nil {
			return err
		}
		return tx.SetThreadUnread("th1", false, "2026-12-25T06:06:00Z")
	}); err != nil {
		t.Fatal(err)
	}

	if err := db.Read(t.Context(), func(tx *Tx) error {
		th, err := tx.Thread("th1")
		if err != nil {
			return err
		}
		if th.Unread || th.Title != "renamed" {
			t.Fatalf("SaveThread persisted stale unread flag: %+v", th)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestNotificationsCRUDAndBound(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	if err := db.Write(t.Context(), func(tx *Tx) error {
		for i := 0; i < MaxNotifications+5; i++ {
			if err := tx.SaveNotification(domconv.Notification{
				ID:        fmt.Sprintf("n-%03d", i),
				Kind:      "info",
				Title:     fmt.Sprintf("title %d", i),
				Detail:    "detail",
				Source:    "系统",
				Read:      false,
				CreatedAt: fmt.Sprintf("2026-12-25T06:%02d:%02dZ", i/60, i%60),
			}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	if err := db.Read(t.Context(), func(tx *Tx) error {
		items, unread, err := tx.ListNotifications(MaxNotifications)
		if err != nil {
			return err
		}
		if len(items) != MaxNotifications || unread != MaxNotifications {
			t.Fatalf("expected %d capped notifications, got len=%d unread=%d", MaxNotifications, len(items), unread)
		}
		if items[0].ID != fmt.Sprintf("n-%03d", MaxNotifications+4) {
			t.Fatalf("unexpected newest notification: %s", items[0].ID)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	if err := db.Write(t.Context(), func(tx *Tx) error {
		n, err := tx.MarkNotificationRead(fmt.Sprintf("n-%03d", MaxNotifications+4))
		if err != nil || !n.Read {
			t.Fatalf("MarkNotificationRead failed: %+v %v", n, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	if err := db.Read(t.Context(), func(tx *Tx) error {
		_, unread, err := tx.ListNotifications(10)
		if err != nil || unread != MaxNotifications-1 {
			t.Fatalf("expected %d unread after marking one read, got %d (err=%v)", MaxNotifications-1, unread, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	if err := db.Write(t.Context(), func(tx *Tx) error {
		_, err := tx.MarkAllNotificationsRead()
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Write(t.Context(), func(tx *Tx) error {
		return tx.ClearNotifications()
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Read(t.Context(), func(tx *Tx) error {
		items, unread, err := tx.ListNotifications(10)
		if err != nil || len(items) != 0 || unread != 0 {
			t.Fatalf("expected empty after clear: len=%d unread=%d err=%v", len(items), unread, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
