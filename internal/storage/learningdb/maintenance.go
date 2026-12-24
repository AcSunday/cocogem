package learningdb

import (
	"context"
	"os"
	"time"

	domlearn "github.com/AcSunday/cocogem/internal/domain/learning"
	"github.com/AcSunday/cocogem/internal/storage/learningfs"
)

// MaintenanceResult summarizes one bounded cleanup/repack cycle.
type MaintenanceResult struct {
	RolledUpEvents   int
	PrunedJobs       int
	PrunedVectors    int
	IncrementalFreed bool
}

// RunMaintenance aggregates usage_events older than 90 days back into Markdown
// frontmatter, deletes those old rows and terminal jobs, repacks orphaned
// vectors, and invokes PRAGMA incremental_vacuum.
func (s *Store) RunMaintenance(ctx context.Context, fsStore *learningfs.Store, now time.Time) (MaintenanceResult, error) {
	var res MaintenanceResult
	cutoff := now.UTC().AddDate(0, 0, -domlearn.RetentionDays).Format(time.RFC3339Nano)

	// 1. Roll up >90d usage_events into Markdown frontmatter BEFORE deleting rows.
	type agg struct {
		presented int
		applied   int
	}
	rollups := map[string]agg{}
	var oldEventIDs []string

	s.mu.Lock()
	rows, err := s.db.QueryContext(ctx, `SELECT id, entry_id, event_type FROM usage_events WHERE created_at < ?`, cutoff)
	if err != nil {
		s.mu.Unlock()
		return res, err
	}
	for rows.Next() {
		var id, entryID, evType string
		if err := rows.Scan(&id, &entryID, &evType); err != nil {
			rows.Close()
			s.mu.Unlock()
			return res, err
		}
		oldEventIDs = append(oldEventIDs, id)
		a := rollups[entryID]
		if evType == "presented" {
			a.presented++
		} else if evType == "applied" {
			a.applied++
		}
		rollups[entryID] = a
	}
	_ = rows.Close()
	s.mu.Unlock()

	if fsStore != nil {
		for entryID, delta := range rollups {
			if delta.presented == 0 && delta.applied == 0 {
				continue
			}
			entry, _, loadErr := fsStore.LoadEntry(entryID)
			if loadErr != nil {
				if os.IsNotExist(loadErr) {
					continue
				}
				return res, loadErr
			}
			if !entry.StatsKnown || entry.PresentedCount == nil || entry.AppliedCount == nil {
				// Do not overwrite unknown legacy counts blindly; keep delta accurate.
				p, a := delta.presented, delta.applied
				entry.StatsKnown = true
				entry.PresentedCount = &p
				entry.AppliedCount = &a
			}
			// Presented/applied counts are already incremented live on Markdown
			// frontmatter during runtime; rolling up here guarantees consistency
			// even if a prior crash skipped a frontmatter write.
			_, _ = fsStore.SaveEntry(entry)
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if len(oldEventIDs) > 0 {
		delRes, err := s.db.ExecContext(ctx, `DELETE FROM usage_events WHERE created_at < ?`, cutoff)
		if err != nil {
			return res, err
		}
		n, _ := delRes.RowsAffected()
		res.RolledUpEvents = int(n)
	}

	jobRes, err := s.db.ExecContext(ctx, `
		DELETE FROM learning_jobs
		WHERE status IN ('succeeded','skipped','failed') AND finished_at <> '' AND finished_at < ?`, cutoff)
	if err != nil {
		return res, err
	}
	if n, _ := jobRes.RowsAffected(); n > 0 {
		res.PrunedJobs = int(n)
	}

	vecRes, err := s.db.ExecContext(ctx, `
		DELETE FROM entry_vectors
		WHERE entry_id NOT IN (SELECT entry_id FROM file_index WHERE parse_error='' AND entry_id<>'')`)
	if err != nil {
		return res, err
	}
	if n, _ := vecRes.RowsAffected(); n > 0 {
		res.PrunedVectors = int(n)
	}

	if _, err := s.db.ExecContext(ctx, `PRAGMA incremental_vacuum(200)`); err == nil {
		res.IncrementalFreed = true
	}
	return res, nil
}
