package learningdb

import (
	"context"
	"database/sql"
	"errors"

	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domlearn "github.com/AcSunday/cocogem/internal/domain/learning"
)

// EnqueueJob inserts a learning job idempotently by dedupe_key.
func (s *Store) EnqueueJob(ctx context.Context, job domlearn.Job) (domlearn.Job, bool, error) {
	if job.ID == "" {
		job.ID = domid.NewID()
	}
	now := domid.Now()
	if job.CreatedAt == "" {
		job.CreatedAt = now
	}
	job.UpdatedAt = now
	if job.Status == "" {
		job.Status = "queued"
	}
	if job.PayloadJSON == "" {
		job.PayloadJSON = "{}"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.ExecContext(ctx, `
		INSERT OR IGNORE INTO learning_jobs(
			id, dedupe_key, trigger_type, workspace_id, thread_id, message_id,
			run_id, task_id, payload_json, status, attempts, tokens_used,
			last_error, created_at, updated_at, finished_at
		) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		job.ID, job.DedupeKey, string(job.TriggerType), job.WorkspaceID, job.ThreadID, job.MessageID,
		job.RunID, job.TaskID, job.PayloadJSON, job.Status, job.Attempts, job.TokensUsed,
		job.LastError, job.CreatedAt, job.UpdatedAt, job.FinishedAt,
	)
	if err != nil {
		return domlearn.Job{}, false, err
	}
	n, _ := res.RowsAffected()
	return job, n == 1, nil
}

// ClaimNextJob claims the highest-priority queued job (explicit_chat first).
// When explicitOnly is true, background inferred jobs remain queued until idle.
func (s *Store) ClaimNextJob(ctx context.Context, explicitOnly bool) (domlearn.Job, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domlearn.Job{}, false, err
	}
	defer tx.Rollback()
	where := `status='queued'`
	if explicitOnly {
		where += ` AND trigger_type='explicit_chat'`
	}
	var j domlearn.Job
	var trig string
	err = tx.QueryRowContext(ctx, `
		SELECT id, dedupe_key, trigger_type, workspace_id, thread_id, message_id,
		       run_id, task_id, payload_json, status, attempts, tokens_used,
		       last_error, created_at, updated_at, finished_at
		FROM learning_jobs
		WHERE `+where+`
		ORDER BY (trigger_type='explicit_chat') DESC, created_at ASC
		LIMIT 1`).Scan(
		&j.ID, &j.DedupeKey, &trig, &j.WorkspaceID, &j.ThreadID, &j.MessageID,
		&j.RunID, &j.TaskID, &j.PayloadJSON, &j.Status, &j.Attempts, &j.TokensUsed,
		&j.LastError, &j.CreatedAt, &j.UpdatedAt, &j.FinishedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return domlearn.Job{}, false, nil
	}
	if err != nil {
		return domlearn.Job{}, false, err
	}
	j.TriggerType = domlearn.SignalKind(trig)
	j.Status = "running"
	j.Attempts++
	j.UpdatedAt = domid.Now()
	if _, err := tx.ExecContext(ctx, `UPDATE learning_jobs SET status='running', attempts=?, updated_at=? WHERE id=?`, j.Attempts, j.UpdatedAt, j.ID); err != nil {
		return domlearn.Job{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return domlearn.Job{}, false, err
	}
	return j, true, nil
}

// FinishJob transitions a claimed job to its terminal state.
func (s *Store) FinishJob(ctx context.Context, id, status string, tokensUsed int, lastError string) error {
	now := domid.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.ExecContext(ctx, `
		UPDATE learning_jobs
		SET status=?, tokens_used=?, last_error=?, updated_at=?, finished_at=?
		WHERE id=?`, status, tokensUsed, lastError, now, now, id)
	return err
}

// CountPendingJobs returns the number of queued/running learning jobs.
func (s *Store) CountPendingJobs(ctx context.Context) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM learning_jobs WHERE status IN ('queued','running')`).Scan(&n)
	return n, err
}

// RequeueInterruptedJobs recovers any jobs stuck in running after a crash.
func (s *Store) RequeueInterruptedJobs(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.ExecContext(ctx, `UPDATE learning_jobs SET status='queued', updated_at=? WHERE status='running'`, domid.Now())
	return err
}
