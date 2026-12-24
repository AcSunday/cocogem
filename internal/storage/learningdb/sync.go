package learningdb

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domlearn "github.com/AcSunday/cocogem/internal/domain/learning"
	"github.com/AcSunday/cocogem/internal/storage/learningfs"
)

// SyncFromFS incrementally reconciles file_index, entries_fts, and stale
// entry_vectors from the Markdown truth source on disk. Broken files are
// recorded with parse_error and skipped without disturbing valid entries.
func (s *Store) SyncFromFS(ctx context.Context, fsStore *learningfs.Store) ([]domlearn.FileDiagnostic, error) {
	files, diags, err := fsStore.ScanAll()
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return diags, err
	}
	defer tx.Rollback()

	type existingRow struct {
		mtimeNS int64
		size    int64
		sha256  string
		entryID string
		errMsg  string
	}
	existing := map[string]existingRow{}
	rows, err := tx.QueryContext(ctx, `SELECT path, mtime_ns, size, sha256, entry_id, parse_error FROM file_index`)
	if err != nil {
		return diags, err
	}
	for rows.Next() {
		var p string
		var r existingRow
		if err := rows.Scan(&p, &r.mtimeNS, &r.size, &r.sha256, &r.entryID, &r.errMsg); err != nil {
			rows.Close()
			return diags, err
		}
		existing[p] = r
	}
	if err := rows.Close(); err != nil {
		return diags, err
	}

	now := domid.Now()
	seen := make(map[string]bool, len(files))
	for _, f := range files {
		seen[f.RelPath] = true
		prev, hasPrev := existing[f.RelPath]
		if hasPrev && prev.mtimeNS == f.MtimeNS && prev.size == f.Size && prev.sha256 == f.SHA256 && prev.errMsg == f.Err {
			continue
		}
		if hasPrev && prev.entryID != "" {
			if _, err := tx.ExecContext(ctx, `DELETE FROM entries_fts WHERE entry_id=?`, prev.entryID); err != nil {
				return diags, err
			}
			if f.Err != "" || prev.sha256 != f.SHA256 {
				if _, err := tx.ExecContext(ctx, `DELETE FROM entry_vectors WHERE entry_id=?`, prev.entryID); err != nil {
					return diags, err
				}
			}
		}
		if f.Err != "" {
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO file_index(path, mtime_ns, size, sha256, parse_error, indexed_at)
				VALUES(?,?,?,?,?,?)
				ON CONFLICT(path) DO UPDATE SET
					mtime_ns=excluded.mtime_ns, size=excluded.size, sha256=excluded.sha256,
					entry_id='', entry_type='', scope='', workspace_id='', skill_id='',
					title='', body='', hints='', status='', activation='', pinned=0,
					origin='', source_thread_id='', source_message_id='', created_at='',
					updated_at='', last_verified_at='', stats_known=0,
					presented_count=NULL, applied_count=NULL, recurrence_count=0,
					superseded_by='', supersedes='', dormant_key='', dormant_reason='',
					parse_error=excluded.parse_error, indexed_at=excluded.indexed_at`,
				f.RelPath, f.MtimeNS, f.Size, f.SHA256, f.Err, now,
			); err != nil {
				return diags, err
			}
			continue
		}
		e := f.Entry
		hintsJSON, _ := json.Marshal(e.Hints)
		var presented, applied any
		if e.StatsKnown && e.PresentedCount != nil && e.AppliedCount != nil {
			presented = *e.PresentedCount
			applied = *e.AppliedCount
		}
		statsKnown := 0
		if e.StatsKnown {
			statsKnown = 1
		}
		pinned := 0
		if e.Pinned {
			pinned = 1
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO file_index(
				path, mtime_ns, size, sha256, entry_id, entry_type, scope, workspace_id, skill_id,
				title, body, hints, status, activation, pinned, origin,
				source_thread_id, source_message_id, created_at, updated_at, last_verified_at,
				stats_known, presented_count, applied_count, recurrence_count,
				superseded_by, supersedes, dormant_key, dormant_reason, parse_error, indexed_at
			) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
			ON CONFLICT(path) DO UPDATE SET
				mtime_ns=excluded.mtime_ns, size=excluded.size, sha256=excluded.sha256,
				entry_id=excluded.entry_id, entry_type=excluded.entry_type, scope=excluded.scope,
				workspace_id=excluded.workspace_id, skill_id=excluded.skill_id,
				title=excluded.title, body=excluded.body, hints=excluded.hints,
				status=excluded.status, activation=excluded.activation, pinned=excluded.pinned,
				origin=excluded.origin, source_thread_id=excluded.source_thread_id,
				source_message_id=excluded.source_message_id, created_at=excluded.created_at,
				updated_at=excluded.updated_at, last_verified_at=excluded.last_verified_at,
				stats_known=excluded.stats_known, presented_count=excluded.presented_count,
				applied_count=excluded.applied_count, recurrence_count=excluded.recurrence_count,
				superseded_by=excluded.superseded_by, supersedes=excluded.supersedes,
				dormant_key=excluded.dormant_key, dormant_reason=excluded.dormant_reason,
				parse_error='', indexed_at=excluded.indexed_at`,
			f.RelPath, f.MtimeNS, f.Size, f.SHA256, e.ID, string(e.Type), string(e.Scope), e.WorkspaceID, e.SkillID,
			e.Title, e.Body, string(hintsJSON), string(e.Status), string(e.Activation), pinned, string(e.Origin),
			e.SourceThreadID, e.SourceMessageID, e.CreatedAt, e.UpdatedAt, e.LastVerifiedAt,
			statsKnown, presented, applied, e.RecurrenceCount,
			e.SupersededBy, e.Supersedes, e.DormantKey, string(e.DormantReason), "", now,
		); err != nil {
			return diags, err
		}
		if e.Status != domlearn.StatusDormant && e.Status != domlearn.StatusRetired {
			hintsText := strings.Join(e.Hints, " ")
			if _, err := tx.ExecContext(ctx, `INSERT INTO entries_fts(entry_id, title, body, hints) VALUES(?,?,?,?)`, e.ID, e.Title, e.Body, hintsText); err != nil {
				return diags, err
			}
		}
		if prev.sha256 != f.SHA256 {
			if _, err := tx.ExecContext(ctx, `DELETE FROM entry_vectors WHERE entry_id=?`, e.ID); err != nil {
				return diags, err
			}
		}
	}

	// Remove vanished files.
	for path, prev := range existing {
		if seen[path] {
			continue
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM file_index WHERE path=?`, path); err != nil {
			return diags, err
		}
		if prev.entryID != "" {
			if _, err := tx.ExecContext(ctx, `DELETE FROM entries_fts WHERE entry_id=?`, prev.entryID); err != nil {
				return diags, err
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM entry_vectors WHERE entry_id=?`, prev.entryID); err != nil {
				return diags, err
			}
		}
	}
	return diags, tx.Commit()
}

// ListEntries returns indexed entries matching optional filters.
type ListFilter struct {
	WorkspaceID string
	Type        domlearn.EntryType
	Scope       domlearn.Scope
	SkillID     string
	Statuses    []domlearn.Status
	// IncludeGlobalAndSkill allows project queries to also see global/skill entries.
	IncludeGlobalAndSkill bool
	// AllWorkspaces opts into cross-workspace scanning strictly for internal
	// maintenance (60d decay, global dormant-key dedupe).
	AllWorkspaces bool
}

func (s *Store) ListEntries(ctx context.Context, f ListFilter) ([]domlearn.Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	q, args := buildEntryQuery(f)
	q += " ORDER BY pinned DESC, updated_at DESC, entry_id ASC"
	return queryEntries(ctx, s.db, q, args...)
}

// GetEntry reads one valid indexed entry by ID.
func (s *Store) GetEntry(ctx context.Context, entryID string) (domlearn.Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	items, err := queryEntries(ctx, s.db, `SELECT `+entrySelectCols+` FROM file_index WHERE parse_error='' AND entry_id=? LIMIT 1`, entryID)
	if err != nil {
		return domlearn.Entry{}, err
	}
	if len(items) == 0 {
		return domlearn.Entry{}, ErrNotFound
	}
	return items[0], nil
}

// HasDormantKey reports whether a revoked/deleted entry holds dormantKey.
func (s *Store) HasDormantKey(ctx context.Context, dormantKey string) (bool, error) {
	if dormantKey == "" {
		return false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var exists int
	err := s.db.QueryRowContext(ctx, `SELECT 1 FROM file_index WHERE status='dormant' AND dormant_key=? LIMIT 1`, dormantKey).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// ParseErrors returns all isolated malformed-file diagnostics currently indexed.
func (s *Store) ParseErrors(ctx context.Context) ([]domlearn.FileDiagnostic, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.QueryContext(ctx, `SELECT path, parse_error FROM file_index WHERE parse_error<>'' ORDER BY path`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domlearn.FileDiagnostic
	for rows.Next() {
		var d domlearn.FileDiagnostic
		if err := rows.Scan(&d.Path, &d.Error); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// EntriesMissingVectors returns active/pull_only/needs_review entry IDs that
// have no vector or a stale content hash.
func (s *Store) EntriesMissingVectors(ctx context.Context, modelID string, limit int) ([]struct {
	ID     string
	SHA256 string
	Text   string
}, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if limit <= 0 {
		limit = 64
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT f.entry_id, f.sha256, f.title, f.body, f.hints
		FROM file_index f
		LEFT JOIN entry_vectors v ON v.entry_id = f.entry_id
		WHERE f.parse_error='' AND f.status IN ('active','pull_only','needs_review','observing')
		  AND (v.entry_id IS NULL OR v.content_sha256 <> f.sha256 OR v.model_id <> ?)
		ORDER BY f.updated_at DESC
		LIMIT ?`, modelID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []struct {
		ID     string
		SHA256 string
		Text   string
	}
	for rows.Next() {
		var id, sha, title, body, hintsJSON string
		if err := rows.Scan(&id, &sha, &title, &body, &hintsJSON); err != nil {
			return nil, err
		}
		var hints []string
		_ = json.Unmarshal([]byte(hintsJSON), &hints)
		text := title
		if body != "" {
			text += "\n" + body
		}
		if len(hints) > 0 {
			text += "\n" + strings.Join(hints, " ")
		}
		out = append(out, struct {
			ID     string
			SHA256 string
			Text   string
		}{ID: id, SHA256: sha, Text: text})
	}
	return out, rows.Err()
}

// DeleteWorkspace removes all project-scoped index, FTS, vector, job, and usage rows.
func (s *Store) DeleteWorkspace(ctx context.Context, workspaceID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`DELETE FROM entries_fts WHERE entry_id IN (SELECT entry_id FROM file_index WHERE scope='project' AND workspace_id=?)`,
		`DELETE FROM entry_vectors WHERE entry_id IN (SELECT entry_id FROM file_index WHERE scope='project' AND workspace_id=?)`,
		`DELETE FROM usage_events WHERE entry_id IN (SELECT entry_id FROM file_index WHERE scope='project' AND workspace_id=?)`,
		`DELETE FROM file_index WHERE scope='project' AND workspace_id=?`,
		`DELETE FROM learning_jobs WHERE workspace_id=?`,
	} {
		if _, err := tx.ExecContext(ctx, q, workspaceID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

const entrySelectCols = `entry_id, entry_type, scope, workspace_id, skill_id, title, body, hints,
	status, activation, pinned, origin, source_thread_id, source_message_id,
	created_at, updated_at, last_verified_at, stats_known, presented_count, applied_count,
	recurrence_count, superseded_by, supersedes, dormant_key, dormant_reason`

func buildEntryQuery(f ListFilter) (string, []any) {
	var conds = []string{"parse_error=''"}
	var args []any
	if f.Type != "" {
		conds = append(conds, "entry_type=?")
		args = append(args, string(f.Type))
	}
	if f.Scope != "" {
		conds = append(conds, "scope=?")
		args = append(args, string(f.Scope))
	}
	if f.SkillID != "" {
		conds = append(conds, "skill_id=?")
		args = append(args, f.SkillID)
	}
	if !f.AllWorkspaces {
		if f.WorkspaceID != "" {
			if f.IncludeGlobalAndSkill {
				conds = append(conds, "(scope IN ('global','skill') OR (scope='project' AND workspace_id=?))")
				args = append(args, f.WorkspaceID)
			} else {
				conds = append(conds, "scope='project' AND workspace_id=?")
				args = append(args, f.WorkspaceID)
			}
		} else {
			// When no workspace is specified, never leak project-scoped entries.
			conds = append(conds, "scope IN ('global','skill')")
		}
	}
	if len(f.Statuses) > 0 {
		placeholders := make([]string, len(f.Statuses))
		for i, st := range f.Statuses {
			placeholders[i] = "?"
			args = append(args, string(st))
		}
		conds = append(conds, "status IN ("+strings.Join(placeholders, ",")+")")
	}
	return `SELECT ` + entrySelectCols + ` FROM file_index WHERE ` + strings.Join(conds, " AND "), args
}

func queryEntries(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, query string, args ...any) ([]domlearn.Entry, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domlearn.Entry
	for rows.Next() {
		var e domlearn.Entry
		var eType, scope, status, activation, origin, dormantReason, hintsJSON string
		var pinned, statsKnown int
		var presented, applied sql.NullInt64
		if err := rows.Scan(
			&e.ID, &eType, &scope, &e.WorkspaceID, &e.SkillID, &e.Title, &e.Body, &hintsJSON,
			&status, &activation, &pinned, &origin, &e.SourceThreadID, &e.SourceMessageID,
			&e.CreatedAt, &e.UpdatedAt, &e.LastVerifiedAt, &statsKnown, &presented, &applied,
			&e.RecurrenceCount, &e.SupersededBy, &e.Supersedes, &e.DormantKey, &dormantReason,
		); err != nil {
			return nil, err
		}
		e.Type = domlearn.EntryType(eType)
		e.Scope = domlearn.Scope(scope)
		e.Status = domlearn.Status(status)
		e.Activation = domlearn.Activation(activation)
		e.Origin = domlearn.Origin(origin)
		e.DormantReason = domlearn.DormantReason(dormantReason)
		e.Pinned = pinned != 0
		e.StatsKnown = statsKnown != 0
		if e.StatsKnown && presented.Valid && applied.Valid {
			p, a := int(presented.Int64), int(applied.Int64)
			e.PresentedCount = &p
			e.AppliedCount = &a
		}
		if hintsJSON != "" && hintsJSON != "null" {
			_ = json.Unmarshal([]byte(hintsJSON), &e.Hints)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
