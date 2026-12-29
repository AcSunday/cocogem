package sqlite

import (
	"time"

	"github.com/AcSunday/cocogem/internal/domain/execution"
	"github.com/AcSunday/cocogem/internal/domain/id"
)

// HasCompetingExecution excludes live runs and other checkout owners. Check
// existence in SQLite without materializing prompts or histories from the
// queue on every maintenance and delivery check.
func (t *Tx) HasCompetingExecution(item execution.WorkspaceExecution) (bool, error) {
	var present bool
	err := t.tx.QueryRowContext(t.ctx, `SELECT EXISTS (
 SELECT 1 FROM runs WHERE status IN ('queued','running','canceling')
 AND ((?<>'' AND task_id=?) OR (?<>'' AND thread_id=?) OR json_extract(body,'$.execution_ref')=? OR json_extract(body,'$.execution_root')=?)
 ) OR EXISTS (
 SELECT 1 FROM workspace_executions WHERE id<>? AND status IN ('active','completed','quarantined','uncertain')
 AND (json_extract(body,'$.path')=? OR (canonical_root=? AND ?<>'' AND json_extract(body,'$.branch_name')=?))
 )`, item.TaskID, item.TaskID, item.ThreadID, item.ThreadID, item.ID, item.Path, item.ID, item.Path, item.CanonicalRoot, item.BranchName, item.BranchName).Scan(&present)
	return present, err
}

// StaleWorktrees paginates by ID so a retained item cannot starve later ones.
// Age only schedules an inspection. It never authorizes removal.
func (t *Tx) StaleWorktrees(after string, cutoff time.Time, limit int) ([]execution.WorkspaceExecution, error) {
	return list[execution.WorkspaceExecution](t, `SELECT x.body FROM workspace_executions x JOIN tasks t ON x.task_id=t.id
 WHERE x.id>? AND x.kind='git_worktree' AND x.workspace_id=t.workspace_id
 AND ((x.status IN ('completed','quarantined') AND t.status IN ('completed','canceled'))
   OR (x.status='active' AND t.status='canceled')
   OR (x.status='delivered' AND t.status='completed' AND json_extract(t.body,'$.pr.execution_id')=x.id
       AND json_extract(t.body,'$.pr.status')='merged' AND COALESCE(json_extract(t.body,'$.pr.worktree_cleaned'),0)=0))
 AND julianday(json_extract(x.body,'$.updated_at'))<julianday(?) AND julianday(t.updated_at)<julianday(?)
 ORDER BY x.id LIMIT ?`, after, cutoff.UTC().Format(time.RFC3339Nano), cutoff.UTC().Format(time.RFC3339Nano), limit)
}

// ClaimCleanup fences a crashed reclaiming owner as well as a normal
// completed execution. The manager checks the lease and terminal proof.
func (t *Tx) ClaimCleanup(v, old execution.WorkspaceExecution) error {
	result, err := t.tx.ExecContext(t.ctx, `UPDATE workspace_executions SET lease_owner=?, lease_epoch=?, lease_expires_at=?, status=?, body=?
 WHERE id=? AND lease_epoch=? AND lease_owner=? AND status=?`, v.LeaseOwner, v.LeaseEpoch, v.LeaseExpiresAt, v.Status, body(v), v.ID, old.LeaseEpoch, old.LeaseOwner, old.Status)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count != 1 {
		return id.ErrConflict
	}
	return err
}
