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

func TestResultEventsSurviveInboxChangesAndRestart(t *testing.T) {
	path := priorDatabase(t, learningV1+"\n"+downgradeGuard+"\n"+learningV2+"\n"+memorySaltInsert+";\n"+learningV3+"\n"+learningV4+"\n"+learningV5+`
		INSERT INTO schema_meta VALUES ('learning_version','5');
		INSERT INTO notifications(id,kind,title,detail,source,read,created_at) VALUES('old','info','prior','detail','source',1,'2025');`)
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	event := func(i int) domconv.ResultEvent {
		return domconv.ResultEvent{
			ID: fmt.Sprintf("event-%03d", i), WorkspaceID: "w", ThreadID: "th", Type: "conversation_replied",
			Target:  domconv.NotificationTarget{Type: "conversation", RunID: "r", MessageID: "m"},
			Summary: "Reply available", CreatedAt: fmt.Sprintf("2026-01-01T00:%02d:%02dZ", i/60, i%60),
		}
	}
	card := func(i int) domconv.Notification {
		return domconv.Notification{ID: fmt.Sprintf("inbox-%03d", i), Kind: "ok", Title: "Result"}
	}
	const total = MaxNotifications + 3
	if err := db.Write(t.Context(), func(tx *Tx) error {
		items, unread, err := tx.ListNotifications(10)
		if err != nil || len(items) != 1 || unread != 0 || items[0].Target != nil || items[0].ID != "old" {
			t.Fatalf("prior inbox changed during upgrade: %+v %d %v", items, unread, err)
		}
		for i := 0; i < total; i++ {
			if inserted, err := tx.PublishResult(event(i), card(i), false); err != nil || !inserted {
				t.Fatalf("result %d: %v %v", i, inserted, err)
			}
		}
		items, unread, err = tx.ListNotifications(5)
		if err != nil || len(items) != 5 || unread != MaxNotifications {
			t.Fatalf("bounded inbox: %d unread=%d %v", len(items), unread, err)
		}
		seen, err := tx.MarkNotificationRead(items[0].ID)
		if err != nil || !seen.Read || seen.Target == nil || seen.Target.MessageID != "m" {
			t.Fatalf("read projection: %+v %v", seen, err)
		}
		if inserted, err := tx.PublishResult(event(total-1), card(total-1), false); err != nil || inserted {
			t.Fatalf("replay inserted a duplicate: %v %v", inserted, err)
		}
		items, unread, err = tx.ListNotifications(1)
		if err != nil || len(items) != 1 || !items[0].Read || unread != MaxNotifications-1 {
			t.Fatalf("replay marked read item unread: %+v %d %v", items, unread, err)
		}
		return tx.ClearNotifications()
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Write(t.Context(), func(tx *Tx) error {
		if inserted, err := tx.PublishResult(event(0), card(0), false); err != nil || inserted {
			t.Fatalf("replayed trimmed result: %v %v", inserted, err)
		}
		items, unread, err := tx.ListNotifications(1)
		if err != nil || len(items) != 0 || unread != 0 {
			t.Fatalf("replay recreated card: %+v %d %v", items, unread, err)
		}
		var cursor int64
		var count int
		for {
			batch, err := tx.ResultEventsAfter("w", cursor, 47)
			if err != nil {
				return err
			}
			if len(batch) == 0 {
				break
			}
			for _, e := range batch {
				if e.Cursor <= cursor || e.ID != event(count).ID || e.Target.MessageID != "m" {
					t.Fatalf("out-of-order result %d at %d: %+v", count, cursor, e)
				}
				cursor = e.Cursor
				count++
			}
		}
		if count != total {
			t.Fatalf("kept %d events, want %d", count, total)
		}
		if foreign, err := tx.ResultEventsAfter("elsewhere", 0, 10); err != nil || len(foreign) > 0 {
			t.Fatalf("cross-workspace results: %+v %v", foreign, err)
		}
		if _, err := tx.PublishResult(event(total), card(total), false); err != nil {
			return err
		}
		if err := tx.DeleteThread("th"); err != nil {
			return err
		}
		remaining, err := tx.ResultEventsAfter("w", 0, 10)
		if err != nil || len(remaining) != 0 {
			t.Fatalf("purge left result events: %+v %v", remaining, err)
		}
		items, unread, err = tx.ListNotifications(1)
		if err != nil || len(items) != 0 || unread != 0 {
			t.Fatalf("purge left inbox: %+v %d %v", items, unread, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestResultAndInboxRollbackTogether(t *testing.T) {
	db, err := Open(priorDatabase(t, ""))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	event := domconv.ResultEvent{ID: "first", WorkspaceID: "w", ThreadID: "th", Type: "conversation_replied", Target: domconv.NotificationTarget{Type: "conversation", MessageID: "m"}}
	if err := db.Write(t.Context(), func(tx *Tx) error {
		_, err := tx.PublishResult(event, domconv.Notification{ID: "n", Kind: "bad_kind"}, false)
		return err
	}); err == nil {
		t.Fatal("accepted invalid card")
	}
	if err := db.Write(t.Context(), func(tx *Tx) error {
		events, err := tx.ResultEventsAfter("w", 0, 10)
		if err != nil || len(events) != 0 {
			t.Fatalf("partial event escaped rollback: %+v %v", events, err)
		}
		if _, err := tx.PublishResult(event, domconv.Notification{ID: "n", Kind: "ok"}, false); err != nil {
			return err
		}
		if err := tx.SaveMessage(domconv.Message{ID: "next", RunID: "r", ThreadID: "th"}); err != nil {
			return err
		}
		items, _, err := tx.ListNotifications(1)
		if err != nil || len(items) != 1 || items[0].MessageCursor == "" {
			t.Fatalf("missing cursor: %+v %v", items, err)
		}
		page, err := tx.PagedMessages("th", items[0].MessageCursor, 1)
		if err != nil || len(page.Items) != 1 || page.Items[0].ID != "m" {
			t.Fatalf("wrong reply: %+v %v", page, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
