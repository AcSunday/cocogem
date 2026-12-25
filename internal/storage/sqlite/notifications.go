package sqlite

import (
	"database/sql"
	"errors"

	"github.com/AcSunday/cocogem/internal/domain/conversation"
)

// MaxNotifications bounds the persisted global notification inbox.
const MaxNotifications = 200

// SetThreadUnread updates a thread's read projection without touching
// threads.revision or threads.updated_at.
func (t *Tx) SetThreadUnread(threadID string, unread bool, updatedAt string) error {
	if _, err := t.Thread(threadID); err != nil {
		return err
	}
	return t.exec(`INSERT INTO thread_read_state(thread_id, unread, updated_at)
		VALUES(?,?,?)
		ON CONFLICT(thread_id) DO UPDATE SET unread=excluded.unread, updated_at=excluded.updated_at`,
		threadID, boolInt(unread), updatedAt)
}

// SaveNotification inserts a notification and trims entries beyond MaxNotifications.
func (t *Tx) SaveNotification(n conversation.Notification) error {
	if err := t.exec(`INSERT INTO notifications(
		id, kind, title, detail, source, workspace_id, thread_id, task_id, action_label, read, created_at
	) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		n.ID, n.Kind, n.Title, n.Detail, n.Source, n.WorkspaceID, n.ThreadID, n.TaskID, n.ActionLabel, boolInt(n.Read), n.CreatedAt,
	); err != nil {
		return err
	}
	return t.exec(`DELETE FROM notifications WHERE id NOT IN (
		SELECT id FROM notifications ORDER BY created_at DESC, id DESC LIMIT ?
	)`, MaxNotifications)
}

// ListNotifications returns the latest notifications and the total unread count.
func (t *Tx) ListNotifications(limit int) ([]conversation.Notification, int, error) {
	if limit <= 0 || limit > MaxNotifications {
		limit = MaxNotifications
	}
	var unreadCount int
	if err := t.tx.QueryRowContext(t.ctx, "SELECT COUNT(*) FROM notifications WHERE read=0").Scan(&unreadCount); err != nil {
		return nil, 0, err
	}
	rows, err := t.tx.QueryContext(t.ctx, `SELECT id, kind, title, detail, source, workspace_id, thread_id, task_id, action_label, read, created_at
		FROM notifications ORDER BY created_at DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := []conversation.Notification{}
	for rows.Next() {
		var n conversation.Notification
		var read int
		if err := rows.Scan(&n.ID, &n.Kind, &n.Title, &n.Detail, &n.Source, &n.WorkspaceID, &n.ThreadID, &n.TaskID, &n.ActionLabel, &read, &n.CreatedAt); err != nil {
			return nil, 0, err
		}
		n.Read = read != 0
		items = append(items, n)
	}
	return items, unreadCount, rows.Err()
}

// MarkNotificationRead marks one notification as read and returns the updated entry.
func (t *Tx) MarkNotificationRead(id string) (conversation.Notification, error) {
	var n conversation.Notification
	var read int
	err := t.tx.QueryRowContext(t.ctx, `SELECT id, kind, title, detail, source, workspace_id, thread_id, task_id, action_label, read, created_at
		FROM notifications WHERE id=?`, id).Scan(&n.ID, &n.Kind, &n.Title, &n.Detail, &n.Source, &n.WorkspaceID, &n.ThreadID, &n.TaskID, &n.ActionLabel, &read, &n.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return n, ErrNotFound
	}
	if err != nil {
		return n, err
	}
	if read == 0 {
		if err := t.exec("UPDATE notifications SET read=1 WHERE id=?", id); err != nil {
			return n, err
		}
	}
	n.Read = true
	return n, nil
}

// MarkAllNotificationsRead marks every unread notification as read.
func (t *Tx) MarkAllNotificationsRead() (int, error) {
	if err := t.exec("UPDATE notifications SET read=1 WHERE read=0"); err != nil {
		return 0, err
	}
	return 0, nil
}

// ClearNotifications deletes all persisted notifications.
func (t *Tx) ClearNotifications() error {
	return t.exec("DELETE FROM notifications")
}
