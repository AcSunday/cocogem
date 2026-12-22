package sqlite

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/domain/memory"
)

// ErrReflectionLeaseExpired indicates a worker lost lease ownership or the job changed state.
var ErrReflectionLeaseExpired = errors.New("reflection job lease expired or state changed")

// EnqueueReflectionJob inserts a queued reflection job idempotently per (workspace_id, dedupe_key).
func (t *Tx) EnqueueReflectionJob(workspaceID string, trigger memory.ReflectionTrigger, dedupeKey string, payload memory.ReflectionPayload) (memory.ReflectionJob, bool, error) {
	now := id.Now()
	payload.WorkspaceID = workspaceID
	job := memory.ReflectionJob{
		ID:          id.NewID(),
		WorkspaceID: workspaceID,
		TriggerType: trigger,
		DedupeKey:   dedupeKey,
		Status:      "queued",
		CreatedAt:   now,
		UpdatedAt:   now,
		Payload:     payload,
	}
	res, err := t.tx.ExecContext(t.ctx, `INSERT OR IGNORE INTO learning_jobs(
		id,workspace_id,trigger_type,dedupe_key,status,attempts,lease_owner,lease_epoch,lease_expires_at,
		memory_id,last_error,created_at,updated_at,finished_at,payload
	) VALUES(?,?,?,?,?,0,'',0,'','','',?,?,?,?)`,
		job.ID, job.WorkspaceID, string(job.TriggerType), job.DedupeKey, job.Status,
		now, now, "", body(payload))
	if err != nil {
		return memory.ReflectionJob{}, false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return memory.ReflectionJob{}, false, err
	}
	if n == 0 {
		existing, err := t.reflectionJobByDedupe(workspaceID, dedupeKey)
		return existing, false, err
	}
	return job, true, nil
}

// HasReflectionJob reports whether a reflection job already exists for (workspaceID, dedupeKey).
func (t *Tx) HasReflectionJob(workspaceID, dedupeKey string) (bool, error) {
	var exists int
	err := t.tx.QueryRowContext(t.ctx, `SELECT 1 FROM learning_jobs WHERE workspace_id=? AND dedupe_key=? LIMIT 1`,
		workspaceID, dedupeKey).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return exists == 1, err
}

func (t *Tx) reflectionJobByDedupe(workspaceID, dedupeKey string) (memory.ReflectionJob, error) {
	row := t.tx.QueryRowContext(t.ctx, `SELECT id,workspace_id,trigger_type,dedupe_key,status,attempts,
		lease_owner,lease_epoch,lease_expires_at,memory_id,last_error,created_at,updated_at,finished_at,payload
		FROM learning_jobs WHERE workspace_id=? AND dedupe_key=?`, workspaceID, dedupeKey)
	return scanReflectionJob(row)
}

func scanReflectionJob(scanner interface{ Scan(...any) error }) (memory.ReflectionJob, error) {
	var job memory.ReflectionJob
	var trigger, payloadRaw string
	err := scanner.Scan(
		&job.ID, &job.WorkspaceID, &trigger, &job.DedupeKey, &job.Status, &job.Attempts,
		&job.LeaseOwner, &job.LeaseEpoch, &job.LeaseExpiresAt,
		&job.MemoryID, &job.LastError, &job.CreatedAt, &job.UpdatedAt, &job.FinishedAt, &payloadRaw,
	)
	if err != nil {
		return job, err
	}
	job.TriggerType = memory.ReflectionTrigger(trigger)
	if err := json.Unmarshal([]byte(payloadRaw), &job.Payload); err != nil {
		return job, err
	}
	return job, nil
}

// ClaimNextReflectionJob leases the oldest queued job or expired running job below maxAttempts.
func (t *Tx) ClaimNextReflectionJob(owner string, leaseDuration time.Duration, maxAttempts int) (memory.ReflectionJob, bool, error) {
	nowTime := time.Now().UTC()
	now := nowTime.Format(time.RFC3339Nano)
	expires := nowTime.Add(leaseDuration).Format(time.RFC3339Nano)
	var jobID string
	err := t.tx.QueryRowContext(t.ctx, `SELECT id FROM learning_jobs
		WHERE attempts < ? AND (status='queued' OR (status='running' AND lease_expires_at != '' AND lease_expires_at <= ?))
		ORDER BY created_at ASC, id ASC LIMIT 1`, maxAttempts, now).Scan(&jobID)
	if errors.Is(err, sql.ErrNoRows) {
		return memory.ReflectionJob{}, false, nil
	}
	if err != nil {
		return memory.ReflectionJob{}, false, err
	}
	res, err := t.tx.ExecContext(t.ctx, `UPDATE learning_jobs
		SET status='running', attempts=attempts+1, lease_owner=?, lease_epoch=lease_epoch+1, lease_expires_at=?, updated_at=?
		WHERE id=? AND attempts < ? AND (status='queued' OR (status='running' AND lease_expires_at != '' AND lease_expires_at <= ?))`,
		owner, expires, now, jobID, maxAttempts, now)
	if err != nil {
		return memory.ReflectionJob{}, false, err
	}
	n, err := res.RowsAffected()
	if err != nil || n != 1 {
		return memory.ReflectionJob{}, false, err
	}
	row := t.tx.QueryRowContext(t.ctx, `SELECT id,workspace_id,trigger_type,dedupe_key,status,attempts,
		lease_owner,lease_epoch,lease_expires_at,memory_id,last_error,created_at,updated_at,finished_at,payload
		FROM learning_jobs WHERE id=?`, jobID)
	job, err := scanReflectionJob(row)
	return job, err == nil, err
}

// FinishReflectionJob transitions a leased running job atomically. Returns ErrReflectionLeaseExpired on mismatch.
func (t *Tx) FinishReflectionJob(jobID, owner string, epoch int, status, memoryID, errMsg, finishedAt string) error {
	res, err := t.tx.ExecContext(t.ctx, `UPDATE learning_jobs
		SET status=?, memory_id=?, last_error=?, lease_expires_at='', updated_at=?, finished_at=?
		WHERE id=? AND lease_owner=? AND lease_epoch=? AND status='running'`,
		status, memoryID, errMsg, finishedAt, finishedAt, jobID, owner, epoch)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrReflectionLeaseExpired
	}
	return nil
}

// CountWorkspaceReflectionsSince counts succeeded reflection jobs finished at or after sinceRFC3339.
func (t *Tx) CountWorkspaceReflectionsSince(workspaceID, sinceRFC3339 string) (int, error) {
	var count int
	err := t.tx.QueryRowContext(t.ctx, `SELECT count(*) FROM learning_jobs
		WHERE workspace_id=? AND status='succeeded' AND finished_at >= ?`, workspaceID, sinceRFC3339).Scan(&count)
	return count, err
}

// ListReflectionJobs returns newest jobs for one workspace.
func (t *Tx) ListReflectionJobs(workspaceID string, limit int) ([]memory.ReflectionJob, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	rows, err := t.tx.QueryContext(t.ctx, `SELECT id,workspace_id,trigger_type,dedupe_key,status,attempts,
		lease_owner,lease_epoch,lease_expires_at,memory_id,last_error,created_at,updated_at,finished_at,payload
		FROM learning_jobs WHERE workspace_id=? ORDER BY created_at DESC, id DESC LIMIT ?`, workspaceID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []memory.ReflectionJob{}
	for rows.Next() {
		job, err := scanReflectionJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, job)
	}
	return out, rows.Err()
}

// TaskHasPriorChangesRequested checks whether an earlier review outcome for this task revision requested changes.
func (t *Tx) TaskHasPriorChangesRequested(taskID string, taskRevision int) (bool, error) {
	if taskID == "" {
		return false, nil
	}
	var exists int
	err := t.tx.QueryRowContext(t.ctx, `SELECT 1 FROM outcome_facts o
		JOIN runs r ON r.id=o.run_id
		WHERE r.task_id=? AND json_extract(r.body,'$.task_revision')=?
		AND o.kind='review' AND json_extract(o.body,'$.value')='changes_requested'
		LIMIT 1`, taskID, taskRevision).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return exists == 1, err
}

// RepeatedRootFailureTasks returns distinct root task IDs in the workspace that failed with failureKind since sinceRFC3339.
func (t *Tx) RepeatedRootFailureTasks(workspaceID, failureKind, sinceRFC3339 string) ([]string, error) {
	if workspaceID == "" || failureKind == "" {
		return nil, nil
	}
	rows, err := t.tx.QueryContext(t.ctx, `SELECT DISTINCT tk.root_task_id
		FROM steps s
		JOIN runs r ON r.id=s.run_id
		JOIN tasks tk ON tk.id=r.task_id
		WHERE r.workspace_id=? AND s.status='failed'
		AND json_extract(s.body,'$.failure_kind')=?
		AND r.created_at >= ?
		ORDER BY tk.root_task_id ASC
		LIMIT 5`, workspaceID, failureKind, sinceRFC3339)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var roots []string
	for rows.Next() {
		var rootID string
		if err := rows.Scan(&rootID); err != nil {
			return nil, err
		}
		roots = append(roots, rootID)
	}
	return roots, rows.Err()
}

// ReflectionSourceActive confirms the workspace exists and referenced thread/task/message are not deleted or forgotten.
func (t *Tx) ReflectionSourceActive(payload memory.ReflectionPayload) (bool, error) {
	if payload.WorkspaceID == "" {
		return false, nil
	}
	if _, err := t.Workspace(payload.WorkspaceID); err != nil {
		if errors.Is(err, ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	if payload.ThreadID != "" {
		var deleted int
		err := t.tx.QueryRowContext(t.ctx, `SELECT CASE WHEN json_extract(body,'$.deleted_at') IS NOT NULL AND json_extract(body,'$.deleted_at') != '' THEN 1 ELSE 0 END
			FROM threads WHERE id=? AND workspace_id=?`, payload.ThreadID, payload.WorkspaceID).Scan(&deleted)
		if errors.Is(err, ErrNotFound) || errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if deleted == 1 {
			return false, nil
		}
	}
	if payload.TaskID != "" {
		var exists int
		err := t.tx.QueryRowContext(t.ctx, `SELECT 1 FROM tasks WHERE id=? AND workspace_id=?`, payload.TaskID, payload.WorkspaceID).Scan(&exists)
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
	}
	if payload.MessageID != "" {
		var threadID string
		var deleted int
		err := t.tx.QueryRowContext(t.ctx, `SELECT m.thread_id,
			CASE WHEN json_extract(th.body,'$.deleted_at') IS NOT NULL AND json_extract(th.body,'$.deleted_at') != '' THEN 1 ELSE 0 END
			FROM messages m
			JOIN threads th ON th.id=m.thread_id
			WHERE m.id=? AND th.workspace_id=?`, payload.MessageID, payload.WorkspaceID).Scan(&threadID, &deleted)
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if deleted == 1 || (payload.ThreadID != "" && threadID != payload.ThreadID) {
			return false, nil
		}
		forgotten, err := t.ForgottenMemorySource(threadID, payload.MessageID)
		if err != nil {
			return false, err
		}
		if forgotten {
			return false, nil
		}
	}
	return true, nil
}
