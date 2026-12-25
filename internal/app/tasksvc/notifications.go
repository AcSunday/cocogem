package tasksvc

import (
	"context"
	"strings"
	"unicode/utf8"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func clampRunes(text string, limit int) string {
	text = strings.TrimSpace(text)
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	runes := []rune(text)
	return string(runes[:limit])
}

// SetThreadUnread persists the thread's unread flag without bumping revision or updated_at.
func (s *Service) SetThreadUnread(ctx context.Context, threadID string, unread bool) (domconv.Thread, error) {
	var th domconv.Thread
	err := s.store.Write(ctx, func(tx *store.Tx) error {
		if err := tx.SetThreadUnread(threadID, unread, s.now()); err != nil {
			return err
		}
		var err error
		th, err = tx.Thread(threadID)
		return err
	})
	return th, err
}

// ListNotifications returns bounded recent notifications and the global unread count.
func (s *Service) ListNotifications(ctx context.Context, limit int) ([]domconv.Notification, int, error) {
	var items []domconv.Notification
	var unreadCount int
	err := s.store.Read(ctx, func(tx *store.Tx) error {
		var err error
		items, unreadCount, err = tx.ListNotifications(limit)
		return err
	})
	return items, unreadCount, err
}

// CreateNotification validates, clamps, and persists a notification entry.
func (s *Service) CreateNotification(ctx context.Context, in domconv.Notification) (domconv.Notification, error) {
	kind := strings.TrimSpace(in.Kind)
	if kind == "" {
		kind = "info"
	}
	if !domconv.ValidNotificationKind(kind) {
		return domconv.Notification{}, errorf("invalid_request", "unsupported notification kind")
	}
	title := clampRunes(in.Title, 160)
	if title == "" {
		return domconv.Notification{}, errorf("invalid_request", "notification title is required")
	}
	n := domconv.Notification{
		ID:          domid.NewID(),
		Kind:        kind,
		Title:       title,
		Detail:      clampRunes(in.Detail, 600),
		Source:      clampRunes(in.Source, 60),
		WorkspaceID: strings.TrimSpace(in.WorkspaceID),
		ThreadID:    strings.TrimSpace(in.ThreadID),
		TaskID:      strings.TrimSpace(in.TaskID),
		ActionLabel: clampRunes(in.ActionLabel, 40),
		Read:        false,
		CreatedAt:   s.now(),
	}
	if n.Source == "" {
		n.Source = "系统"
	}
	err := s.store.Write(ctx, func(tx *store.Tx) error {
		return tx.SaveNotification(n)
	})
	return n, err
}

// MarkNotificationRead marks one notification read.
func (s *Service) MarkNotificationRead(ctx context.Context, id string) (domconv.Notification, error) {
	var n domconv.Notification
	err := s.store.Write(ctx, func(tx *store.Tx) error {
		var err error
		n, err = tx.MarkNotificationRead(id)
		return err
	})
	return n, err
}

// MarkAllNotificationsRead marks all unread notifications read and returns 0.
func (s *Service) MarkAllNotificationsRead(ctx context.Context) (int, error) {
	var unreadCount int
	err := s.store.Write(ctx, func(tx *store.Tx) error {
		var err error
		unreadCount, err = tx.MarkAllNotificationsRead()
		return err
	})
	return unreadCount, err
}

// ClearNotifications deletes all persisted notifications.
func (s *Service) ClearNotifications(ctx context.Context) error {
	return s.store.Write(ctx, func(tx *store.Tx) error {
		return tx.ClearNotifications()
	})
}
