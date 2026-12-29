package sqlite

import (
	"github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/domain/task"
)

func (t *Tx) Completion(recordID string) (task.CompletionRecord, error) {
	return get[task.CompletionRecord](t, "SELECT body FROM completion_records WHERE id=?", recordID)
}

// SaveCompletionDelivery can only advance delivery metadata. The original
// decision and exact evidence in a completion record are immutable.
func (t *Tx) SaveCompletionDelivery(v task.CompletionRecord) error {
	d := v.AutoDelivery
	if d == nil || d.Sequence < 1 || d.Version == "" {
		return id.ErrConflict
	}
	result, err := t.tx.ExecContext(t.ctx, `UPDATE completion_records SET body=json_set(body,'$.auto_delivery',json(?))
 WHERE id=? AND task_id=? AND task_revision=? AND evaluation_generation=?
 AND json_extract(body,'$.auto_delivery.version')=?
 AND COALESCE(json_extract(body,'$.auto_delivery.sequence'),0)=?`,
		body(d), v.ID, v.TaskID, v.TaskRevision, v.EvaluationGeneration, d.Version, d.Sequence-1)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n != 1 {
		return id.ErrConflict
	}
	return err
}

func (t *Tx) PendingDeliveries() ([]task.CompletionRecord, error) {
	return list[task.CompletionRecord](t, `SELECT c.body FROM completion_records c JOIN tasks t ON t.id=c.task_id
 WHERE t.status='completed' AND json_extract(c.body,'$.auto_delivery.pending')=1 ORDER BY c.rowid`)
}

// SaveDeliveryFollowUp changes only the optional post-delivery check. It does
// not update original acceptance evidence or any delivery reservation.
func (t *Tx) SaveDeliveryFollowUp(c task.CompletionRecord) error {
	f := c.FollowUp
	if f == nil || f.Version < 1 {
		return id.ErrConflict
	}
	result, err := t.tx.ExecContext(t.ctx, `UPDATE completion_records SET body=json_set(body,'$.follow_up',json(?))
 WHERE id=? AND task_id=? AND coalesce(json_extract(body,'$.follow_up.version'),0)=?`, body(f), c.ID, c.TaskID, f.Version-1)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n != 1 {
		return id.ErrConflict
	}
	return err
}
