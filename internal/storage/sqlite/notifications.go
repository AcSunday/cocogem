package sqlite

import (
	"database/sql"
	"encoding/json"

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

// SaveNotification inserts a manual notification without publishing a business event.
func (t *Tx) SaveNotification(n conversation.Notification) error {
	return t.insertNotification(n, "")
}

// PublishResult commits a business event once. An in-progress action may revise
// an existing card quietly, but must not resurrect a cleared card or mark it unread.
func (t *Tx) PublishResult(e conversation.ResultEvent, n conversation.Notification, quiet bool) (bool, error) {
	result, err := t.tx.ExecContext(t.ctx, `INSERT INTO result_events(event_id,workspace_id,thread_id,task_id,type,body)
		VALUES(?,?,?,?,?,?) ON CONFLICT(event_id) DO NOTHING`,
		e.ID, e.WorkspaceID, nullable(e.ThreadID), nullable(e.TaskID), e.Type, body(e))
	if err != nil {
		return false, err
	}
	if count, err := result.RowsAffected(); err != nil || count == 0 {
		return false, err
	}
	if quiet {
		return true, t.exec(`UPDATE notifications SET event_id=?, kind=?, title=?, detail=?, action_label=? WHERE id=?`,
			e.ID, n.Kind, n.Title, n.Detail, n.ActionLabel, n.ID)
	}
	n.WorkspaceID, n.ThreadID, n.TaskID, n.CreatedAt = e.WorkspaceID, e.ThreadID, e.TaskID, e.CreatedAt
	return true, t.insertNotification(n, e.ID)
}

// ResultEventsAfter uses a workspace-scoped, exclusive cursor independent of the inbox.
func (t *Tx) ResultEventsAfter(workspaceID string, cursor int64, limit int) ([]conversation.ResultEvent, error) {
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	return list[conversation.ResultEvent](t, `SELECT json_set(e.body,'$.cursor',e.cursor)
		FROM result_events e LEFT JOIN threads th ON th.id=e.thread_id
		WHERE e.workspace_id=? AND e.cursor>? AND COALESCE(th.deleted_at,'')=''
		ORDER BY e.cursor LIMIT ?`, workspaceID, cursor, limit)
}

func (t *Tx) insertNotification(n conversation.Notification, eventID string) error {
	if err := t.exec(`INSERT INTO notifications(
		id, kind, title, detail, source, workspace_id, thread_id, task_id, action_label, read, created_at, event_id
	) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)
	ON CONFLICT(id) DO UPDATE SET kind=excluded.kind,title=excluded.title,detail=excluded.detail,
		source=excluded.source,workspace_id=excluded.workspace_id,thread_id=excluded.thread_id,task_id=excluded.task_id,
		action_label=excluded.action_label,read=excluded.read,created_at=excluded.created_at,event_id=excluded.event_id`,
		n.ID, n.Kind, n.Title, n.Detail, n.Source, n.WorkspaceID, n.ThreadID, n.TaskID, n.ActionLabel, boolInt(n.Read), n.CreatedAt, nullable(eventID),
	); err != nil {
		return err
	}
	return t.exec(`DELETE FROM notifications WHERE id NOT IN (
		SELECT id FROM notifications ORDER BY created_at DESC, id DESC LIMIT ?
	)`, MaxNotifications)
}

// ListNotifications returns the latest notifications and the total unread count.
func (t *Tx) ListNotifications(limit int) ([]conversation.Notification, int, error) {
	return t.notifications(limit, "")
}

// Resolve open actions against live state, including cancellations and stale
// questions. The bounded inbox and unread count share the same snapshot.
func (t *Tx) notifications(limit int, id string) ([]conversation.Notification, int, error) {
	if limit <= 0 || limit > MaxNotifications {
		limit = MaxNotifications
	}
	rows, err := t.tx.QueryContext(t.ctx, `SELECT n.id,n.kind,n.title,n.detail,n.source,n.workspace_id,n.thread_id,n.task_id,
		n.action_label,n.read,n.created_at,SUM(1-n.read) OVER(),COALESCE(e.body,''),
		COALESCE(t.current_revision,0),COALESCE(t.evaluation_generation,0),
		EXISTS(SELECT 1 FROM result_events newer WHERE newer.task_id=e.task_id AND newer.type='task_delivered' AND newer.cursor>e.cursor),
		(SELECT min(position) FROM messages WHERE thread_id=m.thread_id AND position>m.position)
		FROM notifications n
		LEFT JOIN result_events e ON e.event_id=n.event_id
		LEFT JOIN tasks t ON t.id=e.task_id
		LEFT JOIN threads th ON th.id=COALESCE(NULLIF(e.thread_id,''), NULLIF(n.thread_id,''))
		LEFT JOIN messages m ON e.type='conversation_replied' AND m.id=json_extract(e.body,'$.target.message_id') AND m.thread_id=e.thread_id
		WHERE (?='' OR n.id=?) AND COALESCE(th.deleted_at,'')=''
		AND CASE e.type
			WHEN 'question_opened' THEN t.status NOT IN ('canceled','completed') AND EXISTS(
				SELECT 1 FROM questions q WHERE q.id=json_extract(e.body,'$.target.question_id')
				AND q.status='open' AND q.task_revision=t.current_revision)
			WHEN 'permission_requested' THEN EXISTS(
				SELECT 1 FROM tool_permission_requests p WHERE p.id=json_extract(e.body,'$.target.permission_id') AND p.status='pending')
			WHEN 'task_limit' THEN t.status='waiting' AND t.waiting_reason IN ('budget','fix_limit','no_progress')
				AND t.current_revision=json_extract(e.body,'$.task_revision')
			WHEN 'task_blocked' THEN t.status IN ('waiting','ready') AND t.current_revision=json_extract(e.body,'$.task_revision')
				AND json_extract(e.body,'$.target.run_id')=(SELECT id FROM runs WHERE task_id=t.id AND NOT (status='canceled' AND COALESCE(json_extract(body,'$.reservation_release_reason'),'')='review_withdrawn') ORDER BY rtrim(created_at,'Z') DESC,id DESC LIMIT 1)
			WHEN 'conversation_blocked' THEN EXISTS(
				SELECT 1 FROM runs r WHERE r.id=json_extract(e.body,'$.target.run_id') AND r.status IN ('failed','interrupted')
				AND NOT EXISTS(SELECT 1 FROM runs next WHERE next.thread_id=r.thread_id AND (rtrim(next.created_at,'Z')>rtrim(r.created_at,'Z') OR (rtrim(next.created_at,'Z')=rtrim(r.created_at,'Z') AND next.id>r.id))))
			ELSE 1 END
		ORDER BY n.created_at DESC,n.id DESC LIMIT ?`, id, id, limit)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := []conversation.Notification{}
	var unreadCount int
	for rows.Next() {
		var n conversation.Notification
		var event string
		var revision, generation int
		var newer bool
		var nextPosition sql.NullInt64
		if err := rows.Scan(&n.ID, &n.Kind, &n.Title, &n.Detail, &n.Source, &n.WorkspaceID, &n.ThreadID, &n.TaskID,
			&n.ActionLabel, &n.Read, &n.CreatedAt, &unreadCount, &event, &revision, &generation, &newer, &nextPosition); err != nil {
			return nil, 0, err
		}
		if event != "" {
			var e conversation.ResultEvent
			if err := json.Unmarshal([]byte(event), &e); err != nil {
				return nil, 0, err
			}
			n.Target, n.EventType = &e.Target, e.Type
			n.Previous = e.Target.Type == "task" && (newer || e.TaskRevision != revision || e.EvaluationGeneration != generation)
			if nextPosition.Valid {
				n.MessageCursor, err = encodePageCursor(messagePageCursor{ThreadID: n.ThreadID, Position: nextPosition.Int64})
				if err != nil {
					return nil, 0, err
				}
			}
		}
		items = append(items, n)
	}
	return items, unreadCount, rows.Err()
}

// MarkNotificationRead marks one notification as read and returns the updated entry.
func (t *Tx) MarkNotificationRead(id string) (conversation.Notification, error) {
	items, _, err := t.notifications(1, id)
	if err != nil {
		return conversation.Notification{}, err
	}
	if len(items) == 0 || id == "" {
		return conversation.Notification{}, ErrNotFound
	}
	n := items[0]
	if !n.Read {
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
