package sqlite

import (
	"errors"
	"strings"

	"github.com/AcSunday/cocogem/internal/domain/execution"
)

// UnsealBlindBatch marks every sealed blind message, step, source and artifact
// in (threadID, batchID) as unsealed at unsealedAt using targeted json_set
// updates. It preserves message positions, message_chunks and artifact
// revisions without rewriting bodies.
func (t *Tx) UnsealBlindBatch(threadID, batchID, unsealedAt string) ([]string, bool, error) {
	if strings.TrimSpace(threadID) == "" || strings.TrimSpace(batchID) == "" || strings.TrimSpace(unsealedAt) == "" {
		return nil, false, errors.New("unseal blind batch requires thread_id, blind_batch_id and unsealed_at")
	}
	if t.queries != nil {
		t.queries.Add(1)
	}
	rows, err := t.tx.QueryContext(t.ctx, `
		SELECT id FROM messages
		WHERE thread_id = ?
		  AND json_extract(body, '$.audience') = 'blind'
		  AND json_extract(body, '$.blind_batch_id') = ?
		  AND COALESCE(json_extract(body, '$.unsealed_at'), '') = ''
		ORDER BY position`, threadID, batchID)
	if err != nil {
		return nil, false, err
	}
	messageIDs := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, false, err
		}
		messageIDs = append(messageIDs, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, false, err
	}
	rows.Close()

	var totalChanged int64
	update := func(query string, args ...any) error {
		if t.queries != nil {
			t.queries.Add(1)
		}
		res, err := t.tx.ExecContext(t.ctx, query, args...)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			totalChanged += n
		}
		return nil
	}

	if err := update(`
		UPDATE messages
		SET body = json_set(body, '$.unsealed_at', ?)
		WHERE thread_id = ?
		  AND json_extract(body, '$.audience') = 'blind'
		  AND json_extract(body, '$.blind_batch_id') = ?
		  AND COALESCE(json_extract(body, '$.unsealed_at'), '') = ''`,
		unsealedAt, threadID, batchID); err != nil {
		return nil, false, err
	}
	if err := update(`
		UPDATE steps
		SET body = json_set(body, '$.unsealed_at', ?)
		WHERE run_id IN (SELECT id FROM runs WHERE thread_id = ?)
		  AND json_extract(body, '$.audience') = 'blind'
		  AND json_extract(body, '$.blind_batch_id') = ?
		  AND COALESCE(json_extract(body, '$.unsealed_at'), '') = ''`,
		unsealedAt, threadID, batchID); err != nil {
		return nil, false, err
	}
	if err := update(`
		UPDATE sources
		SET body = json_set(body, '$.unsealed_at', ?)
		WHERE thread_id = ?
		  AND json_extract(body, '$.audience') = 'blind'
		  AND json_extract(body, '$.blind_batch_id') = ?
		  AND COALESCE(json_extract(body, '$.unsealed_at'), '') = ''`,
		unsealedAt, threadID, batchID); err != nil {
		return nil, false, err
	}
	if err := update(`
		UPDATE artifacts
		SET body = json_set(body, '$.unsealed_at', ?)
		WHERE thread_id = ?
		  AND json_extract(body, '$.audience') = 'blind'
		  AND json_extract(body, '$.blind_batch_id') = ?
		  AND COALESCE(json_extract(body, '$.unsealed_at'), '') = ''`,
		unsealedAt, threadID, batchID); err != nil {
		return nil, false, err
	}
	return messageIDs, totalChanged > 0, nil
}

// BlindBatchSteps returns every step belonging to batchID across all runs of threadID.
func (t *Tx) BlindBatchSteps(threadID, batchID string) ([]execution.Step, error) {
	return list[execution.Step](t, `
		SELECT s.body FROM steps s
		JOIN runs r ON r.id = s.run_id
		WHERE r.thread_id = ?
		  AND json_extract(s.body, '$.blind_batch_id') = ?
		ORDER BY r.created_at, s.position`, threadID, batchID)
}
