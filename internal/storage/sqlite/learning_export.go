package sqlite

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/AcSunday/cocogem/internal/domain/conversation"
	"github.com/AcSunday/cocogem/internal/domain/memory"
)

// LegacyMemoryExport captures one non-forgotten legacy memory row from
// state.sqlite for one-time idempotent migration into Markdown truth storage.
// state.sqlite is never mutated or deleted during export.
type LegacyMemoryExport struct {
	ID              string
	WorkspaceID     string
	Status          string // active | proposed | deferred | suspended
	Kind            string
	Topic           string
	Body            string
	AppliesWhen     string
	SourceThreadID  string
	SourceMessageID string
	Hints           []string
	CreatedAt       string
	UpdatedAt       string
}

// ExportLegacyMemoriesForMigration reads all non-forgotten, non-rejected
// memories and their latest revision payload read-only.
func (t *Tx) ExportLegacyMemoriesForMigration() ([]LegacyMemoryExport, error) {
	rows, err := t.tx.QueryContext(t.ctx, `
		SELECT m.id, coalesce(m.workspace_id, ''), m.status, r.payload, r.search_hints
		FROM memories m
		JOIN memory_revisions r ON r.memory_id = m.id AND r.rev = m.latest_rev
		WHERE m.status IN ('active', 'proposed', 'deferred', 'suspended')
		  AND NOT EXISTS (SELECT 1 FROM forgotten_memories f WHERE f.memory_id = m.id)
		ORDER BY m.updated_ns ASC, m.id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LegacyMemoryExport
	for rows.Next() {
		var id, wsID, status, payload, hints string
		if err := rows.Scan(&id, &wsID, &status, &payload, &hints); err != nil {
			return nil, err
		}
		var entry memory.Entry
		if err := json.Unmarshal([]byte(payload), &entry); err != nil {
			continue
		}
		if entry.Topic == "" && entry.Body == "" {
			continue
		}
		out = append(out, LegacyMemoryExport{
			ID:              id,
			WorkspaceID:     wsID,
			Status:          status,
			Kind:            entry.Kind,
			Topic:           entry.Topic,
			Body:            entry.Body,
			AppliesWhen:     entry.AppliesWhen,
			SourceThreadID:  entry.SourceThreadID,
			SourceMessageID: entry.SourceMessageID,
			Hints:           entry.Hints,
			CreatedAt:       entry.CreatedAt,
			UpdatedAt:       entry.CreatedAt,
		})
	}
	return out, rows.Err()
}

// HasActiveRuns reports whether any run is currently queued, running, or canceling.
func (t *Tx) HasActiveRuns() (bool, error) {
	var exists int
	err := t.tx.QueryRowContext(t.ctx, `SELECT EXISTS(SELECT 1 FROM runs WHERE status IN ('queued','running','canceling'))`).Scan(&exists)
	return exists != 0, err
}

// LastRunFinishedAt returns the latest finished_at timestamp across terminal runs.
func (t *Tx) LastRunFinishedAt() (time.Time, error) {
	var raw sql.NullString
	err := t.tx.QueryRowContext(t.ctx, `
		SELECT json_extract(body, '$.finished_at')
		FROM runs
		WHERE status IN ('succeeded','failed','canceled','interrupted')
		  AND coalesce(json_extract(body, '$.finished_at'), '') <> ''
		ORDER BY json_extract(body, '$.finished_at') DESC
		LIMIT 1`).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) || !raw.Valid || raw.String == "" {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	if parsed, pErr := time.Parse(time.RFC3339Nano, raw.String); pErr == nil {
		return parsed, nil
	}
	return time.Parse(time.RFC3339, raw.String)
}

// ThreadRunIDs returns all run IDs belonging to threadID.
func (t *Tx) ThreadRunIDs(threadID string) ([]string, error) {
	rows, err := t.tx.QueryContext(t.ctx, `SELECT id FROM runs WHERE thread_id=? ORDER BY created_at ASC`, threadID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// ThreadRecentPublicMessages returns up to limit recent public, non-blind messages
// in chronological order for building the pre-trimmed <=30k learning evidence pack.
func (t *Tx) ThreadRecentPublicMessages(threadID string, limit int) ([]conversation.Message, error) {
	if limit <= 0 {
		limit = 12
	}
	msgs, err := list[conversation.Message](t, `SELECT body FROM messages WHERE thread_id=? ORDER BY position DESC LIMIT ?`, threadID, limit*2)
	if err != nil {
		return nil, err
	}
	var filtered []conversation.Message
	for _, m := range msgs {
		if m.Audience == "private" || m.Audience == "blind" || m.BlindBatchID != "" || len(m.VisibleTo) > 0 {
			continue
		}
		filtered = append(filtered, m)
		if len(filtered) >= limit {
			break
		}
	}
	// Reverse back into chronological order.
	for i, j := 0, len(filtered)-1; i < j; i, j = i+1, j-1 {
		filtered[i], filtered[j] = filtered[j], filtered[i]
	}
	return filtered, nil
}
