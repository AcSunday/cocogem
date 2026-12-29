package engine

import (
	"context"

	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// RetryDelivery is an explicit new human request, not a restart policy.
// It can resume only remaining PR merges in the original dependency order.
// A local apply, push or commit with unknown effects is never repeated.
func (e *Engine) RetryDelivery(ctx context.Context, id, completionID, version string, sequence int) (domtask.CompletionRecord, error) {
	release, err := e.lockDelivery(ctx, id)
	if err != nil {
		return domtask.CompletionRecord{}, err
	}
	defer release()
	var rec domtask.CompletionRecord
	err = e.Store.Write(ctx, func(tx *store.Tx) error {
		tree, err := tx.TaskTree(id)
		if err != nil {
			return err
		}
		if len(tree) == 0 || version == "" || version != tasksvc.DeliveryVersion(tree) || sequence < 1 {
			return errDeliveryChanged
		}
		root := tree[0]
		if root.Status != "completed" || root.EvaluationStatus != "current" {
			return errDeliveryChanged
		}
		records, err := tx.Completions(id)
		if err != nil {
			return err
		}
		if len(records) == 0 || records[len(records)-1].ID != completionID {
			return errDeliveryChanged
		}
		rec = records[len(records)-1]
		rev, err := tx.TaskRevision(id, root.CurrentRevision)
		if err != nil {
			return err
		}
		d := rec.AutoDelivery
		if !rec.Accepted(root, rev) || d == nil || d.Pending || !d.Incomplete() || d.Sequence != sequence || len(d.Targets) == 0 {
			return errDeliveryChanged
		}
		deps, err := tx.Dependencies(root.WorkspaceID)
		if err != nil {
			return err
		}
		order, err := acceptanceOrder(tree, deps, d.Automatic)
		if err != nil {
			return err
		}
		tasks := map[string]domtask.Task{}
		index := map[string]int{}
		for i, t := range order {
			tasks[t.ID], index[t.ID] = t, i
		}
		remaining, last := 0, -1
		for i := range d.Targets {
			target := &d.Targets[i]
			t, ok := tasks[target.TaskID]
			if !ok || index[t.ID] <= last || t.Status != "completed" || t.EvaluationStatus != "current" || t.CurrentRunID != "" ||
				t.CurrentRevision != target.TaskRevision || t.EvaluationGeneration != target.EvaluationGeneration {
				return errDeliveryChanged
			}
			last = index[t.ID]
			if target.Status == domtask.DeliveryConfirmed {
				continue
			}
			if target.Action != domws.PROnAcceptMergePR || target.PRNumber == 0 || target.PRURL == "" || target.HeadSHA == "" || target.BaseSHA == "" ||
				t.PR == nil || target.PRNumber != t.PR.PRNumber || target.PRURL != t.PR.PRURL || target.HeadSHA != t.PR.HeadCommitSHA ||
				target.HeadSHA != t.PR.PushedCommitSHA || target.BranchName != t.PR.BranchName {
				return errDeliveryChanged
			}
			_, item, err := e.loadPRTarget(tx, t)
			if err != nil {
				return err
			}
			if item.ID != target.ExecutionID || item.TreeDigest != target.Version || item.BaseRevision != target.BaseSHA {
				return errDeliveryChanged
			}
			target.Status, target.Error = domtask.DeliveryPending, ""
			remaining++
		}
		if remaining == 0 {
			return errDeliveryChanged
		}
		d.Sequence++
		d.UserRetried = true
		d.Pending = true
		summarizeDelivery(d)
		return tx.SaveCompletionDelivery(rec)
	})
	if err != nil {
		return domtask.CompletionRecord{}, err
	}
	return e.finishDelivery(ctx, rec, userResumedDelivery)
}
