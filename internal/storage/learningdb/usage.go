package learningdb

import (
	"context"
	"database/sql"
	"errors"

	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domlearn "github.com/AcSunday/cocogem/internal/domain/learning"
)

// AddDailyUsage adds pure input+output tokens to today's budget ledger.
func (s *Store) AddDailyUsage(ctx context.Context, day string, inputTokens, outputTokens int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO learning_usage_daily(day, input_tokens, output_tokens, runs_count)
		VALUES(?,?,?,1)
		ON CONFLICT(day) DO UPDATE SET
			input_tokens = input_tokens + excluded.input_tokens,
			output_tokens = output_tokens + excluded.output_tokens,
			runs_count = runs_count + 1`,
		day, max(int64(0), inputTokens), max(int64(0), outputTokens),
	)
	return err
}

// DailyUsage reads one UTC day's pure token consumption.
func (s *Store) DailyUsage(ctx context.Context, day string) (domlearn.UsageDaily, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := domlearn.UsageDaily{Day: day}
	err := s.db.QueryRowContext(ctx, `SELECT input_tokens, output_tokens, runs_count FROM learning_usage_daily WHERE day=?`, day).
		Scan(&u.InputTokens, &u.OutputTokens, &u.RunsCount)
	if errors.Is(err, sql.ErrNoRows) {
		return u, nil
	}
	return u, err
}

// RecordUsageEvent appends a fine-grained presented/applied/ignored event (90d TTL).
func (s *Store) RecordUsageEvent(ctx context.Context, ev domlearn.UsageEvent) error {
	if ev.ID == "" {
		ev.ID = domid.NewID()
	}
	if ev.CreatedAt == "" {
		ev.CreatedAt = domid.Now()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO usage_events(id, entry_id, run_id, step_id, message_id, event_type, reason, created_at)
		VALUES(?,?,?,?,?,?,?,?)`,
		ev.ID, ev.EntryID, ev.RunID, ev.StepID, ev.MessageID, ev.EventType, ev.Reason, ev.CreatedAt,
	)
	return err
}

// LinkStepUsageMessage binds all unlinked usage events from (runID, stepID) to messageID.
func (s *Store) LinkStepUsageMessage(ctx context.Context, runID, stepID, messageID string) error {
	if runID == "" || stepID == "" || messageID == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.ExecContext(ctx, `UPDATE usage_events SET message_id=? WHERE run_id=? AND step_id=? AND message_id=''`, messageID, runID, stepID)
	return err
}

// ThreadUsageEvents returns usage events recorded for runs belonging to the given run IDs.
func (s *Store) RunUsageEvents(ctx context.Context, runIDs []string) ([]domlearn.UsageEvent, error) {
	if len(runIDs) == 0 {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	placeholders := make([]byte, 0, len(runIDs)*2)
	args := make([]any, len(runIDs))
	for i, id := range runIDs {
		if i > 0 {
			placeholders = append(placeholders, ',')
		}
		placeholders = append(placeholders, '?')
		args[i] = id
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, entry_id, run_id, step_id, message_id, event_type, reason, created_at
		FROM usage_events
		WHERE run_id IN (`+string(placeholders)+`)
		ORDER BY created_at ASC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domlearn.UsageEvent
	for rows.Next() {
		var ev domlearn.UsageEvent
		if err := rows.Scan(&ev.ID, &ev.EntryID, &ev.RunID, &ev.StepID, &ev.MessageID, &ev.EventType, &ev.Reason, &ev.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}
