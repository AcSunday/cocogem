package httpapi

import (
	"net/http"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	"github.com/AcSunday/cocogem/internal/httpapi/dto"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func (s *Server) setThreadUnread(rw http.ResponseWriter, r *http.Request) {
	var in dto.ThreadUnreadInput
	if !decode(rw, r, &in) {
		return
	}
	th, err := s.tasks.SetThreadUnread(r.Context(), r.PathValue("id"), in.Unread)
	respond(rw, r, th, err)
}

func (s *Server) listNotifications(rw http.ResponseWriter, r *http.Request) {
	limit, err := queryLimit(r, 80, store.MaxNotifications)
	if err != nil {
		respond(rw, r, nil, err)
		return
	}
	items, unreadCount, err := s.tasks.ListNotifications(r.Context(), limit)
	if err != nil {
		respond(rw, r, nil, err)
		return
	}
	respond(rw, r, dto.NotificationList{Items: items, UnreadCount: unreadCount}, nil)
}

func (s *Server) createNotification(rw http.ResponseWriter, r *http.Request) {
	var in dto.NotificationInput
	if !decode(rw, r, &in) {
		return
	}
	created, err := s.tasks.CreateNotification(r.Context(), domconv.Notification{
		Kind:        in.Kind,
		Title:       in.Title,
		Detail:      in.Detail,
		Source:      in.Source,
		WorkspaceID: in.WorkspaceID,
		ThreadID:    in.ThreadID,
		TaskID:      in.TaskID,
		ActionLabel: in.ActionLabel,
	})
	respond(rw, r, created, err)
}

func (s *Server) markNotificationRead(rw http.ResponseWriter, r *http.Request) {
	updated, err := s.tasks.MarkNotificationRead(r.Context(), r.PathValue("id"))
	respond(rw, r, updated, err)
}

func (s *Server) markAllNotificationsRead(rw http.ResponseWriter, r *http.Request) {
	unreadCount, err := s.tasks.MarkAllNotificationsRead(r.Context())
	respond(rw, r, dto.UnreadCountReply{UnreadCount: unreadCount}, err)
}

func (s *Server) clearNotifications(rw http.ResponseWriter, r *http.Request) {
	if err := s.tasks.ClearNotifications(r.Context()); err != nil {
		respond(rw, r, nil, err)
		return
	}
	respond(rw, r, dto.UnreadCountReply{UnreadCount: 0}, nil)
}
