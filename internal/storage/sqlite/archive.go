package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"time"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
)

const (
	// DefaultEventsArchiveDays is the default hot retention window for terminal
	// run events before moving them into monthly read-only cold archives.
	DefaultEventsArchiveDays = 30
	// DefaultArchiveBatchRuns bounds how many runs one archive pass copies and
	// deletes so background maintenance never holds locks for long stretches.
	DefaultArchiveBatchRuns = 50
)

var archiveMonthRe = regexp.MustCompile(`^\d{4}-\d{2}$`)

// ArchiveOptions configures one cold-archive pass over terminal run events.
type ArchiveOptions struct {
	RetentionDays int
	BatchRuns     int
	RequireIdle   bool
	Now           func() time.Time
}

// ArchiveStats reports the concrete work performed by one ArchiveColdEvents pass.
type ArchiveStats struct {
	ArchivedRuns   int
	ArchivedEvents int
	Months         []string
	VacuumMode     int
	ReclaimedPages int
}

type rawEventRow struct {
	runID string
	seq   int64
	kind  string
	body  string
}

type candidateArchiveRun struct {
	id         string
	createdAt  string
	finishedAt string
	month      string
}

const archiveSchemaSQL = `
CREATE TABLE IF NOT EXISTS events(
	run_id TEXT NOT NULL,
	seq INTEGER NOT NULL CHECK(seq > 0),
	type TEXT NOT NULL,
	body TEXT NOT NULL CHECK(json_valid(body)),
	PRIMARY KEY(run_id, seq)
);
CREATE INDEX IF NOT EXISTS idx_archive_events_run_type ON events(run_id, type, seq);
`

func parseArchiveTimestamp(raw string) (time.Time, bool) {
	if raw == "" {
		return time.Time{}, false
	}
	if ts, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return ts.UTC(), true
	}
	if ts, err := time.Parse(time.RFC3339, raw); err == nil {
		return ts.UTC(), true
	}
	return time.Time{}, false
}

func archiveMonthKey(finishedAt, createdAt string) (string, bool) {
	raw := finishedAt
	if raw == "" {
		raw = createdAt
	}
	ts, ok := parseArchiveTimestamp(raw)
	if !ok {
		return "", false
	}
	month := ts.Format("2006-01")
	if !archiveMonthRe.MatchString(month) {
		return "", false
	}
	return month, true
}

func archiveFilePath(archiveDir, month string) (string, bool) {
	if archiveDir == "" || !archiveMonthRe.MatchString(month) {
		return "", false
	}
	return filepath.Join(archiveDir, "runs-"+month+".sqlite"), true
}

func isArchivableStatus(status string) bool {
	return status == "succeeded" || status == "failed" || status == "canceled"
}

// ArchiveDir returns the directory storing monthly read-only cold event archives.
func (s *Store) ArchiveDir() string {
	return s.archiveDir
}

// ArchiveColdEvents moves events of strictly terminal (succeeded/failed/canceled)
// runs older than opts.RetentionDays from hot state.sqlite into monthly
// archives/runs-YYYY-MM.sqlite files in 3 crash-safe phases:
//  1. Read snapshot on readerDB (zero write lock held).
//  2. Idempotent INSERT OR IGNORE into monthly archive DBs with count check.
//  3. Short atomic delete of hot events under Write + incremental vacuum.
//
// Messages, message_chunks, artifacts, sources, attempts, steps, and runs are
// never deleted or modified (TTL=0 preservation invariant).
func (s *Store) ArchiveColdEvents(ctx context.Context, opts ArchiveOptions) (ArchiveStats, error) {
	var stats ArchiveStats
	if opts.RetentionDays < 0 {
		return stats, errors.New("events archive retention days must be non-negative")
	}
	if opts.RetentionDays == 0 {
		return stats, nil
	}
	batchRuns := opts.BatchRuns
	if batchRuns <= 0 {
		batchRuns = DefaultArchiveBatchRuns
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	cutoffTime := nowFn().UTC().AddDate(0, 0, -opts.RetentionDays)
	// Query with a generous +1 day SQL slack so RFC3339 vs RFC3339Nano string
	// comparison cannot skip eligible runs; Go enforces exact instant comparison.
	sqlSlackCutoff := cutoffTime.Add(24 * time.Hour).Format(time.RFC3339)

	// Phase 1: Snapshot candidates and event rows from readerDB.
	var candidates []candidateArchiveRun
	rowsByMonth := map[string][]rawEventRow{}
	expectedCounts := map[string]int{}
	monthByRun := map[string]string{}

	if err := s.Read(ctx, func(tx *Tx) error {
		if opts.RequireIdle {
			active, err := tx.HasActiveRuns()
			if err != nil {
				return err
			}
			if active {
				return nil
			}
		}
		rows, err := tx.tx.QueryContext(ctx, `
			SELECT r.id, r.created_at, COALESCE(json_extract(r.body, '$.finished_at'), '')
			FROM runs r
			WHERE r.status IN ('succeeded', 'failed', 'canceled')
			  AND COALESCE(NULLIF(json_extract(r.body, '$.finished_at'), ''), r.created_at) < ?
			  AND EXISTS(SELECT 1 FROM events e WHERE e.run_id = r.id)
			ORDER BY r.created_at ASC, r.id ASC
			LIMIT ?`, sqlSlackCutoff, batchRuns*2)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r candidateArchiveRun
			if err := rows.Scan(&r.id, &r.createdAt, &r.finishedAt); err != nil {
				return err
			}
			refRaw := r.finishedAt
			if refRaw == "" {
				refRaw = r.createdAt
			}
			ts, ok := parseArchiveTimestamp(refRaw)
			if !ok || !ts.Before(cutoffTime) {
				continue
			}
			month, ok := archiveMonthKey(r.finishedAt, r.createdAt)
			if !ok {
				continue
			}
			r.month = month
			candidates = append(candidates, r)
			if len(candidates) >= batchRuns {
				break
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
		for _, r := range candidates {
			evRows, err := tx.tx.QueryContext(ctx, `SELECT run_id, seq, type, body FROM events WHERE run_id=? ORDER BY seq ASC`, r.id)
			if err != nil {
				return err
			}
			count := 0
			for evRows.Next() {
				var ev rawEventRow
				if err := evRows.Scan(&ev.runID, &ev.seq, &ev.kind, &ev.body); err != nil {
					evRows.Close()
					return err
				}
				rowsByMonth[r.month] = append(rowsByMonth[r.month], ev)
				count++
			}
			if err := evRows.Err(); err != nil {
				evRows.Close()
				return err
			}
			if err := evRows.Close(); err != nil {
				return err
			}
			if count > 0 {
				expectedCounts[r.id] = count
				monthByRun[r.id] = r.month
			}
		}
		return nil
	}); err != nil {
		return stats, err
	}
	if len(expectedCounts) == 0 {
		return stats, nil
	}

	months := make([]string, 0, len(rowsByMonth))
	for m := range rowsByMonth {
		months = append(months, m)
	}
	slices.Sort(months)

	// Phase 2: Idempotently write and verify monthly cold archives without holding writeMu.
	s.archiveMu.Lock()
	if err := os.MkdirAll(s.archiveDir, 0700); err != nil {
		s.archiveMu.Unlock()
		return stats, fmt.Errorf("create archives directory: %w", err)
	}
	for _, month := range months {
		evs := rowsByMonth[month]
		if len(evs) == 0 {
			continue
		}
		runCounts := map[string]int{}
		for _, ev := range evs {
			runCounts[ev.runID]++
		}
		if err := writeMonthlyArchive(ctx, s.archiveDir, month, evs, runCounts); err != nil {
			s.archiveMu.Unlock()
			return stats, err
		}
	}
	s.archiveMu.Unlock()

	// Phase 3: Atomically delete verified hot event rows (re-checking terminal status).
	deletedRuns := 0
	deletedEvents := 0
	if err := s.Write(ctx, func(tx *Tx) error {
		for runID, expected := range expectedCounts {
			var status string
			if err := tx.tx.QueryRowContext(ctx, `SELECT status FROM runs WHERE id=?`, runID).Scan(&status); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					continue
				}
				return err
			}
			if !isArchivableStatus(status) {
				continue
			}
			res, err := tx.tx.ExecContext(ctx, `DELETE FROM events WHERE run_id=?`, runID)
			if err != nil {
				return err
			}
			if n, err := res.RowsAffected(); err == nil {
				deletedEvents += int(n)
			} else {
				deletedEvents += expected
			}
			deletedRuns++
		}
		return nil
	}); err != nil {
		return stats, err
	}

	stats.ArchivedRuns = deletedRuns
	stats.ArchivedEvents = deletedEvents
	stats.Months = months

	// Reclaim freed pages from hot state.sqlite under writeMu.
	if deletedEvents > 0 {
		vacMode, reclaimed := s.reclaimHotSpace(ctx, opts.RequireIdle)
		stats.VacuumMode = vacMode
		stats.ReclaimedPages = reclaimed
	}
	return stats, nil
}

func writeMonthlyArchive(ctx context.Context, archiveDir, month string, events []rawEventRow, expectedByRun map[string]int) error {
	path, ok := archiveFilePath(archiveDir, month)
	if !ok {
		return fmt.Errorf("invalid archive month %q", month)
	}
	info, err := os.Lstat(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if info != nil && !info.Mode().IsRegular() {
		return fmt.Errorf("archive path %s must be a regular file", path)
	}
	flags := os.O_RDWR
	if info == nil {
		flags |= os.O_CREATE | os.O_EXCL
	}
	f, err := os.OpenFile(path, flags, 0600)
	if err != nil {
		return err
	}
	if err := f.Chmod(0600); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	u := url.URL{Scheme: "file", Path: path}
	autoVacuumPragma := ""
	if info == nil || info.Size() == 0 {
		autoVacuumPragma = "_pragma=auto_vacuum(INCREMENTAL)&"
	}
	dsn := u.String() + "?mode=rw&" + autoVacuumPragma + "_pragma=journal_mode(DELETE)&_pragma=synchronous(FULL)&_pragma=busy_timeout(5000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return err
	}
	db.SetMaxOpenConns(1)
	defer db.Close()

	if _, err := db.ExecContext(ctx, archiveSchemaSQL); err != nil {
		return fmt.Errorf("initialize archive %s schema: %w", month, err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO events(run_id, seq, type, body) VALUES(?,?,?,?)`)
	if err != nil {
		return err
	}
	for _, ev := range events {
		if _, err := stmt.ExecContext(ctx, ev.runID, ev.seq, ev.kind, ev.body); err != nil {
			stmt.Close()
			return fmt.Errorf("write archive %s event (%s,%d): %w", month, ev.runID, ev.seq, err)
		}
	}
	if err := stmt.Close(); err != nil {
		return err
	}
	// Verify every run's archived row count before committing or deleting hot rows.
	for runID, expected := range expectedByRun {
		var actual int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM events WHERE run_id=?`, runID).Scan(&actual); err != nil {
			return fmt.Errorf("verify archive %s run %s: %w", month, runID, err)
		}
		if actual < expected {
			return fmt.Errorf("archive %s verification failed for run %s: got %d, want >= %d", month, runID, actual, expected)
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return db.Close()
}

func (s *Store) reclaimHotSpace(ctx context.Context, requireIdle bool) (int, int) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	var mode int
	if err := s.writerDB.QueryRowContext(ctx, `PRAGMA auto_vacuum`).Scan(&mode); err != nil {
		return 0, 0
	}
	if mode == 0 {
		if requireIdle {
			var active int
			if err := s.writerDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM runs WHERE status IN ('queued','running','canceling')`).Scan(&active); err != nil || active > 0 {
				return mode, 0
			}
		}
		var beforeFree int
		_ = s.writerDB.QueryRowContext(ctx, `PRAGMA freelist_count`).Scan(&beforeFree)
		if _, err := s.writerDB.ExecContext(ctx, `PRAGMA auto_vacuum = INCREMENTAL`); err != nil {
			slog.Debug("could not enable incremental auto_vacuum on legacy db", "error", err)
			return mode, 0
		}
		if _, err := s.writerDB.ExecContext(ctx, `VACUUM`); err != nil {
			slog.Warn("deferred legacy state.sqlite vacuum", "error", err)
			return mode, 0
		}
		var newMode int
		_ = s.writerDB.QueryRowContext(ctx, `PRAGMA auto_vacuum`).Scan(&newMode)
		return newMode, beforeFree
	}
	if mode == 2 {
		var beforeFree, afterFree int
		_ = s.writerDB.QueryRowContext(ctx, `PRAGMA freelist_count`).Scan(&beforeFree)
		if _, err := s.writerDB.ExecContext(ctx, `PRAGMA incremental_vacuum(200)`); err != nil {
			slog.Warn("incremental_vacuum failed", "error", err)
			return mode, 0
		}
		_ = s.writerDB.QueryRowContext(ctx, `PRAGMA freelist_count`).Scan(&afterFree)
		if beforeFree > afterFree {
			return mode, beforeFree - afterFree
		}
	}
	return mode, 0
}

func (s *Store) purgeArchivedRuns(monthToRunIDs map[string][]string) {
	if s == nil || s.archiveDir == "" || len(monthToRunIDs) == 0 {
		return
	}
	s.archiveMu.Lock()
	defer s.archiveMu.Unlock()
	for month, runIDs := range monthToRunIDs {
		if len(runIDs) == 0 {
			continue
		}
		path, ok := archiveFilePath(s.archiveDir, month)
		if !ok {
			continue
		}
		if _, err := os.Stat(path); err != nil {
			continue
		}
		u := url.URL{Scheme: "file", Path: path}
		dsn := u.String() + "?mode=rw&_pragma=journal_mode(DELETE)&_pragma=synchronous(FULL)&_pragma=busy_timeout(5000)"
		db, err := sql.Open("sqlite", dsn)
		if err != nil {
			slog.Warn("open cold archive for purge failed", "month", month, "error", err)
			continue
		}
		db.SetMaxOpenConns(1)
		ctx := context.Background()
		for _, id := range runIDs {
			_, _ = db.ExecContext(ctx, `DELETE FROM events WHERE run_id=?`, id)
		}
		var remaining int
		countErr := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM events`).Scan(&remaining)
		if countErr == nil && remaining > 0 {
			_, _ = db.ExecContext(ctx, `PRAGMA incremental_vacuum(200)`)
		}
		_ = db.Close()
		if countErr == nil && remaining == 0 {
			_ = os.Remove(path)
		}
	}
}

func (t *Tx) archivedMonthForRun(runID string) (string, bool) {
	if t == nil || t.archiveDir == "" || runID == "" {
		return "", false
	}
	var status, createdAt, finishedAt string
	err := t.tx.QueryRowContext(t.ctx, `SELECT status, created_at, COALESCE(json_extract(body,'$.finished_at'),'') FROM runs WHERE id=?`, runID).Scan(&status, &createdAt, &finishedAt)
	if err != nil || !isArchivableStatus(status) {
		return "", false
	}
	return archiveMonthKey(finishedAt, createdAt)
}

func (t *Tx) openArchiveForRun(runID string) (*sql.DB, string, bool) {
	month, ok := t.archivedMonthForRun(runID)
	if !ok {
		return nil, "", false
	}
	path, ok := archiveFilePath(t.archiveDir, month)
	if !ok {
		return nil, "", false
	}
	if _, err := os.Stat(path); err != nil {
		return nil, "", false
	}
	u := url.URL{Scheme: "file", Path: path}
	dsn := u.String() + "?mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(5000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		slog.Warn("open cold archive failed", "month", month, "error", err)
		return nil, "", false
	}
	db.SetMaxOpenConns(1)
	return db, month, true
}

func (t *Tx) archivedEvents(runID string, after int64, limit int) ([]domconv.Event, bool) {
	db, month, ok := t.openArchiveForRun(runID)
	if !ok {
		return nil, false
	}
	defer db.Close()
	rows, err := db.QueryContext(t.ctx, `SELECT body FROM events WHERE run_id=? AND seq>? ORDER BY seq LIMIT ?`, runID, after, limit)
	if err != nil {
		slog.Warn("read cold archive events failed", "month", month, "run_id", runID, "error", err)
		return nil, false
	}
	defer rows.Close()
	var out []domconv.Event
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			slog.Warn("scan cold archive event failed", "month", month, "run_id", runID, "error", err)
			return nil, false
		}
		var ev domconv.Event
		if err := json.Unmarshal([]byte(raw), &ev); err != nil {
			slog.Warn("decode cold archive event failed", "month", month, "run_id", runID, "error", err)
			return nil, false
		}
		out = append(out, ev)
	}
	if err := rows.Err(); err != nil {
		slog.Warn("iterate cold archive events failed", "month", month, "run_id", runID, "error", err)
		return nil, false
	}
	return out, len(out) > 0
}

func (t *Tx) archivedEventsByType(runID, kind string) ([]domconv.Event, bool) {
	db, month, ok := t.openArchiveForRun(runID)
	if !ok {
		return nil, false
	}
	defer db.Close()
	rows, err := db.QueryContext(t.ctx, `SELECT body FROM events WHERE run_id=? AND type=? ORDER BY seq`, runID, kind)
	if err != nil {
		slog.Warn("read cold archive events by type failed", "month", month, "run_id", runID, "error", err)
		return nil, false
	}
	defer rows.Close()
	var out []domconv.Event
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, false
		}
		var ev domconv.Event
		if err := json.Unmarshal([]byte(raw), &ev); err != nil {
			return nil, false
		}
		out = append(out, ev)
	}
	if err := rows.Err(); err != nil {
		return nil, false
	}
	return out, len(out) > 0
}

func (t *Tx) archivedCursor(runID string) (int64, bool) {
	db, month, ok := t.openArchiveForRun(runID)
	if !ok {
		return 0, false
	}
	defer db.Close()
	var v int64
	if err := db.QueryRowContext(t.ctx, `SELECT COALESCE(MAX(seq),0) FROM events WHERE run_id=?`, runID).Scan(&v); err != nil {
		slog.Warn("read cold archive cursor failed", "month", month, "run_id", runID, "error", err)
		return 0, false
	}
	return v, v > 0
}

func (t *Tx) archivedEventPage(runID string, after int64, limit int) (EventPage, bool) {
	events, ok := t.archivedEvents(runID, after, limit+1)
	if !ok {
		return EventPage{}, false
	}
	page := EventPage{Items: events}
	if len(events) > limit {
		page.Items = events[:limit]
		page.NextCursor = strconv.FormatInt(page.Items[len(page.Items)-1].Seq, 10)
	}
	return page, true
}

func (t *Tx) archivedSkillReadEvents(runID string) ([]domexec.SkillReadReceipt, bool) {
	events, ok := t.archivedEventsByType(runID, "skill_read")
	if !ok {
		return nil, false
	}
	var out []domexec.SkillReadReceipt
	for _, ev := range events {
		var receipt domexec.SkillReadReceipt
		if err := json.Unmarshal(ev.Data, &receipt); err != nil {
			return nil, false
		}
		if receipt.StepID == "" {
			receipt.StepID = ev.StepID
		}
		if receipt.ObservedAt == "" {
			receipt.ObservedAt = ev.OccurredAt
		}
		out = append(out, receipt)
	}
	return out, len(out) > 0
}
