package sqlite

import "github.com/AcSunday/cocogem/internal/domain/task"

// Pending automation is part of the task row. Only ready tasks with a settled
// producer are eligible. Approval polling never competes for a model slot.
func (t *Tx) DueDeliveries(now string) ([]task.Task, error) {
	return list[task.Task](t, `SELECT t.body FROM tasks t
		JOIN runs r ON r.id=json_extract(t.body,'$.automation.run_id') AND r.task_id=t.id
		JOIN threads th ON t.thread_id=th.id AND th.deleted_at=''
		WHERE t.status='ready' AND json_extract(t.body,'$.automation.phase') IN ('checking','waiting_checks','publishing','verifying')
		AND COALESCE(json_extract(t.body,'$.current_run_id'),'')=''
		AND r.status='succeeded'
		AND COALESCE(julianday(json_extract(t.body,'$.automation.next_check_at')),0)<=julianday(?)
		AND NOT EXISTS (SELECT 1 FROM runs a WHERE a.task_id=t.id AND a.status IN ('queued','running','canceling'))
		ORDER BY t.updated_at,t.id LIMIT 16`, now)
}
