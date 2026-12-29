package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// errOwnedProcess keeps a recorded child's ownership evidence until it is settled.
var errOwnedProcess = &RequestError{409, "owned_process_alive", "本平台记录的 CLI 进程可能仍在运行，请先继续或核实该任务再删除"}

func (s *Server) ownedProcessAlive(r *http.Request, threadID string) (bool, error) {
	if s.engine == nil {
		return false, nil
	}
	return s.engine.OwnedProcessAlive(r.Context(), threadID)
}

func (s *Server) deleteThread(rw http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if live, liveErr := s.ownedProcessAlive(r, id); liveErr != nil {
		respond(rw, r, nil, liveErr)
		return
	} else if live {
		respond(rw, r, nil, errOwnedProcess)
		return
	}
	purgeAt, err := s.tasks.SoftDeleteThread(r.Context(), id)
	respond(rw, r, DeleteReply{ID: id, PurgeAt: purgeAt}, err)
}

func (s *Server) trash(rw http.ResponseWriter, r *http.Request) {
	var items []TrashItem
	err := s.store.Read(r.Context(), func(tx *store.Tx) error {
		threads, err := tx.DeletedThreads()
		if err != nil {
			return err
		}
		workspaces, err := tx.Workspaces()
		if err != nil {
			return err
		}
		names := make(map[string]string, len(workspaces))
		for _, workspace := range workspaces {
			names[workspace.ID] = workspace.Name
		}
		items = make([]TrashItem, 0, len(threads))
		for _, thread := range threads {
			items = append(items, TrashItem{Thread: thread, WorkspaceName: names[thread.WorkspaceID]})
		}
		return nil
	})
	respond(rw, r, TrashList{Items: items}, err)
}

func (s *Server) restoreThread(rw http.ResponseWriter, r *http.Request) {
	restored, err := s.tasks.RestoreThread(r.Context(), r.PathValue("id"), r.Header.Get("If-Match"))
	respond(rw, r, restored, err)
}

func (s *Server) permanentDeleteThread(rw http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	cleanup, err := s.tasks.PermanentDeleteThread(r.Context(), id, r.Header.Get("If-Match"))
	if err == nil && s.engine != nil {
		if releaseErr := s.engine.ReleaseDeletedTaskExecutions(context.WithoutCancel(r.Context()), cleanup.Candidates, cleanup.IOScopes); releaseErr != nil {
			slog.Error("release thread executions failed", "thread", id, "error", releaseErr)
		}
	}
	respond(rw, r, DeleteReply{ID: id}, err)
}

// PurgeExpiredThreads performs the retention cleanup in one bounded write. It
// runs at startup and from the maintenance ticker, not as a side effect of a
// list request.
func (s *Server) PurgeExpiredThreads(ctx context.Context) (int, error) {
	var checkAlive func(context.Context, string) (bool, error)
	if s.engine != nil {
		checkAlive = s.engine.OwnedProcessAlive
	}
	purged, err := s.tasks.PurgeExpiredThreads(ctx, checkAlive)
	if err != nil {
		return 0, err
	}
	if len(purged) > 0 && s.engine != nil {
		for _, item := range purged {
			if err := s.engine.ReleaseDeletedTaskExecutions(ctx, item.Candidates, item.IOScopes); err != nil {
				slog.Error("release purged thread executions failed", "thread", item.ThreadID, "error", err)
			}
		}
	}
	return len(purged), nil
}

func (s *Server) eventsArchiveDays() int {
	if s.config.EventsArchiveDays == nil {
		return store.DefaultEventsArchiveDays
	}
	return *s.config.EventsArchiveDays
}

func (s *Server) archiveColdEvents(ctx context.Context) {
	days := s.eventsArchiveDays()
	if days <= 0 || s.store == nil {
		return
	}
	totalRuns, totalEvents, totalReclaimed := 0, 0, 0
	for range 20 {
		if ctx.Err() != nil {
			break
		}
		stats, err := s.store.ArchiveColdEvents(ctx, store.ArchiveOptions{
			RetentionDays: days,
			BatchRuns:     store.DefaultArchiveBatchRuns,
			RequireIdle:   true,
		})
		if err != nil {
			if ctx.Err() == nil {
				slog.Warn("cold event archive pass failed", "error", err)
			}
			break
		}
		totalRuns += stats.ArchivedRuns
		totalEvents += stats.ArchivedEvents
		totalReclaimed += stats.ReclaimedPages
		if stats.ArchivedRuns == 0 {
			break
		}
	}
	if totalEvents > 0 {
		slog.Info("archived cold run events", "retention_days", days, "runs", totalRuns, "events", totalEvents, "reclaimed_pages", totalReclaimed)
	}
}

// StartMaintenance runs startup cleanup and a low-frequency bounded ticker.
// The returned wait function blocks until the maintenance goroutine has
// exited, so the shared database is not closed underneath a cleanup write.
func (s *Server) StartMaintenance(ctx context.Context) (wait func()) {
	purge := s.PurgeExpiredThreads
	if s.purgeExpired != nil {
		purge = s.purgeExpired
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if _, err := purge(ctx); err != nil && ctx.Err() == nil {
			slog.Error("trash cleanup failed", "error", err)
		}
		s.archiveColdEvents(ctx)
		cursor := s.engine.SweepWorktrees(ctx, "")
		ticker := time.NewTicker(10 * time.Minute)
		archiveTicker := time.NewTicker(6 * time.Hour)
		defer ticker.Stop()
		defer archiveTicker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if _, err := purge(ctx); err != nil && ctx.Err() == nil {
					slog.Error("trash cleanup failed", "error", err)
				}
				cursor = s.engine.SweepWorktrees(ctx, cursor)
			case <-archiveTicker.C:
				s.archiveColdEvents(ctx)
			}
		}
	}()
	return func() { <-done }
}
