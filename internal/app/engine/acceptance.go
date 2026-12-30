package engine

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// CompleteTask keeps all mutations out of the HTTP layer. Validate against
// one frozen result, persist the decision, then perform just its reserved work.
func (e *Engine) CompleteTask(ctx context.Context, id string, in tasksvc.RecordCompletionInput) (domtask.CompletionRecord, error) {
	service := e.tasks()
	accept, _, err := service.ValidateCompletion(ctx, id, in)
	if err != nil {
		return domtask.CompletionRecord{}, err
	}
	if !accept || in.EvidenceProducer != "human_confirmed" {
		return service.RecordCompletion(ctx, id, in)
	}
	release, err := e.lockDelivery(ctx, id)
	if err != nil {
		return domtask.CompletionRecord{}, err
	}
	defer release()
	return e.acceptVersion(ctx, id, in, nil)
}

// A non-nil automaticGuard is provided only by the host, never decoded
// from a request. Recheck the authority and evidence inside the write.
func (e *Engine) acceptVersion(ctx context.Context, id string, in tasksvc.RecordCompletionInput, automaticGuard tasksvc.CompletionGuard) (domtask.CompletionRecord, error) {
	automatic := automaticGuard != nil
	var p acceptancePlan
	err := e.Store.Read(ctx, func(tx *store.Tx) error {
		var err error
		p, err = e.planAcceptance(tx, id, in.AcceptAction, automatic)
		return err
	})
	if err != nil {
		return domtask.CompletionRecord{}, err
	}
	if in.DeliveryVersion == "" && !automatic && (len(p.tree) > 1 || p.tree[0].ChangeTarget != nil) {
		return domtask.CompletionRecord{}, errDeliveryChanged
	}
	if in.DeliveryVersion != "" && in.DeliveryVersion != p.decision.Version {
		return domtask.CompletionRecord{}, errDeliveryChanged
	}
	if err := e.checkDeliveryFiles(ctx, p); err != nil {
		return domtask.CompletionRecord{}, err
	}
	in.DeliveryVersion = p.decision.Version
	service := e.tasks()
	guard := func(tx *store.Tx, v tasksvc.TaskView) error {
		latest, err := e.planAcceptance(tx, id, in.AcceptAction, automatic)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(p.decision, latest.decision) || p.settings.PermissionEpoch != latest.settings.PermissionEpoch {
			return errDeliveryChanged
		}
		if automatic {
			if err := automaticGuard(tx, v); err != nil {
				return err
			}
			if len(latest.tree) > 1 {
				return service.PrepareVerifiedChildren(tx, latest.tree, in.JudgeMemberID, in.SubjectDigest)
			}
			return nil
		}
		return service.PrepareAcceptanceInTx(tx, latest.tree, in.JudgeMemberID)
	}
	rec, err := service.ReserveDelivery(ctx, id, in, &p.decision, guard)
	if err != nil || rec.AutoDelivery == nil || !rec.AutoDelivery.Pending {
		return rec, err
	}
	// A dropped browser connection cannot turn a confirmed acceptance into
	// another request for the same external operation.
	return e.finishDelivery(ctx, rec, initialDelivery)
}

// Keep the original acceptance provenance even when a later, explicit
// user action resumes only the still-outstanding remote merges.
type deliveryAttempt uint8

const (
	initialDelivery deliveryAttempt = iota
	reconcileDelivery
	userResumedDelivery
)

func (e *Engine) finishDelivery(ctx context.Context, rec domtask.CompletionRecord, attempt deliveryAttempt) (domtask.CompletionRecord, error) {
	d := rec.AutoDelivery
	if d == nil || !d.Pending {
		return rec, nil
	}
	// Detach from HTTP request cancellation so a dropped browser connection
	// cannot turn a confirmed merge into a failed record.
	baseCtx := context.WithoutCancel(ctx)
	blocked := false
	uncertain := false
	for i := range d.Targets {
		target := &d.Targets[i]
		if target.Status == domtask.DeliveryConfirmed {
			continue
		}
		if blocked {
			target.Status = domtask.DeliveryHeld
			continue
		}
		if target.Status == domtask.DeliveryFailed {
			blocked = true
			continue
		}
		actionCtx, cancel := context.WithTimeout(baseCtx, 90*time.Second)
		err := e.performTarget(actionCtx, rec, *target, target, attempt)
		cancel()
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				target.Error = err.Error()
				target.Status = domtask.DeliveryPending
				uncertain = true
				blocked = true
				continue
			}
			target.Error = err.Error()
			target.Status = domtask.DeliveryFailed
			blocked = true
		} else {
			target.Status = domtask.DeliveryConfirmed
		}
		if i < len(d.Targets)-1 && !blocked {
			if err := e.persistDelivery(baseCtx, &rec); err != nil {
				return rec, err
			}
		}
	}
	d.Pending = uncertain
	summarizeDelivery(d)
	return rec, e.persistDelivery(baseCtx, &rec)
}

func (e *Engine) performTarget(ctx context.Context, rec domtask.CompletionRecord, frozen domtask.DeliveryTarget, out *domtask.DeliveryTarget, attempt deliveryAttempt) error {
	if frozen.TaskID != "" && frozen.TaskID != rec.TaskID {
		releaseChild, err := e.lockDelivery(ctx, frozen.TaskID)
		if err != nil {
			return err
		}
		defer releaseChild()
	}
	reconcile := attempt == reconcileDelivery
	if e.Executions == nil {
		return errDeliveryChanged
	}
	var view tasksvc.TaskView
	service := e.tasks()
	if err := e.Store.Read(ctx, func(tx *store.Tx) error {
		original, err := tx.Completion(rec.ID)
		if err != nil {
			return err
		}
		if original.AutoDelivery == nil || !original.AutoDelivery.Pending || original.AutoDelivery.Sequence != rec.AutoDelivery.Sequence || original.AutoDelivery.Version != rec.AutoDelivery.Version {
			return errDeliveryChanged
		}
		owner, err := tx.Task(rec.TaskID)
		if err != nil {
			return err
		}
		if owner.Status != "completed" || owner.CurrentRevision != rec.TaskRevision || owner.EvaluationGeneration != rec.EvaluationGeneration {
			return errDeliveryChanged
		}
		view, err = service.TaskInTx(tx, frozen.TaskID)
		if err != nil {
			return err
		}
		t := view.Task
		if t.Status != "completed" || t.CurrentRunID != "" || t.CurrentRevision != frozen.TaskRevision || t.EvaluationGeneration != frozen.EvaluationGeneration || t.EvaluationStatus != "current" {
			return errDeliveryChanged
		}
		item, err := tx.Execution(frozen.ExecutionID)
		if err != nil {
			return err
		}
		if item.TaskID != t.ID || item.TreeDigest != frozen.Version || item.WorkspaceID != t.WorkspaceID {
			return errDeliveryChanged
		}
		if frozen.Action == domtask.DeliveryApply {
			settings, err := tx.Settings()
			if err != nil {
				return err
			}
			if item.PRMode || !settings.EffectiveAutoApplyOnAccept() || frozen.Commit && !settings.EffectiveAutoCommitOnAccept() {
				return errDeliveryChanged
			}
		} else if pr := t.PR; pr != nil {
			if pr.HeadCommitSHA != frozen.HeadSHA || pr.PRURL != frozen.PRURL || pr.PRNumber != frozen.PRNumber || pr.BranchName != frozen.BranchName || item.BaseRevision != frozen.BaseSHA {
				return errDeliveryChanged
			}
		} else if frozen.HeadSHA != "" {
			return errDeliveryChanged
		}
		return nil
	}); err != nil {
		return err
	}
	if frozen.Action == domtask.DeliveryApply {
		if reconcile {
			return errors.New("上次应用中断，需核对本地结果，未重复写入")
		}
		res, err := e.Executions.ApplyLocalDelivery(ctx, frozen.ExecutionID, frozen.TaskID, frozen.Version)
		if err != nil {
			return err
		}
		out.AppliedFiles, out.WorktreeClean = len(res.AppliedPaths), res.Execution.Status == "applied"
		if frozen.Commit && out.AppliedFiles != 0 {
			out.CommitSHA, err = e.Executions.CommitAppliedPaths(ctx, res.Execution.CanonicalRoot, res.AppliedPaths, acceptanceCommitMessage(view))
			return err
		}
		return nil
	}
	d, err := e.finalizeAcceptedPR(ctx, frozen.TaskID, prAction{
		action: frozen.Action, strategy: frozen.MergeStrategy, automatic: rec.AutoDelivery.Automatic && attempt == initialDelivery, reconcile: reconcile,
		expectedHead: frozen.HeadSHA, expectedBase: frozen.BaseSHA, executionID: frozen.ExecutionID,
	})
	if err != nil {
		return err
	}
	if d == nil {
		return errDeliveryChanged
	}
	out.PRMerged, out.WorktreeClean, out.BranchDeleted = d.PRMerged, d.WorktreeClean, d.BranchDeleted
	if d.PRMergeError != "" {
		return errors.New(d.PRMergeError)
	}
	if frozen.Action == domws.PROnAcceptMergePR && !out.PRMerged {
		return errDeliveryChanged
	}
	return nil
}

func summarizeDelivery(d *domtask.CompletionDelivery) {
	d.AppliedFiles = 0
	d.CommitError, d.PRMergeError, d.CommitSHA = "", "", ""
	d.WorktreeClean, d.BranchDeleted = len(d.Targets) > 0, len(d.Targets) > 0
	merge, total := 0, 0
	for i, t := range d.Targets {
		if i == 0 {
			d.Action = t.Action
			d.PRNumber = t.PRNumber
			d.PRURL = t.PRURL
			d.BranchName = t.BranchName
		}
		d.WorktreeClean = d.WorktreeClean && t.WorktreeClean
		d.BranchDeleted = d.BranchDeleted && t.BranchDeleted
		if t.Action == domtask.DeliveryApply {
			d.AppliedFiles += t.AppliedFiles
			if t.CommitSHA != "" {
				if d.CommitSHA != "" {
					d.CommitSHA += ", "
				}
				d.CommitSHA += t.CommitSHA
			}
			if t.Error != "" {
				d.CommitError = t.Error
			}
		} else if t.Error != "" {
			d.PRMergeError = t.Error
		}
		if t.Action == domws.PROnAcceptMergePR {
			total++
			if t.PRMerged {
				merge++
			}
		}
	}
	d.PRMerged = total > 0 && merge == total
	if total > 1 && merge > 0 && merge < total {
		d.PRMergeError = fmt.Sprintf("%d/%d 个 PR 已合并，其余变更已保留。%s", merge, total, d.PRMergeError)
	}
}

func (e *Engine) persistDelivery(ctx context.Context, rec *domtask.CompletionRecord) error {
	if !rec.AutoDelivery.Incomplete() && rec.AutoDelivery.FinishedAt == "" {
		rec.AutoDelivery.FinishedAt = domid.Now()
	}
	rec.AutoDelivery.Sequence++
	return e.Store.Write(context.WithoutCancel(ctx), func(tx *store.Tx) error {
		if err := tx.SaveCompletionDelivery(*rec); err != nil {
			return err
		}
		if rec.AutoDelivery.Pending {
			return nil
		}
		t, err := tx.Task(rec.TaskID)
		if err != nil {
			return err
		}
		return tasksvc.RecordCompletionNotificationInTx(tx, t, *rec)
	})
}

// RecoverDeliveries only inspects interrupted external actions. A lost
// response does not authorize replaying a push, merge, apply or commit.
func (e *Engine) RecoverDeliveries(ctx context.Context) error {
	var rows []domtask.CompletionRecord
	if err := e.Store.Read(ctx, func(tx *store.Tx) error { var err error; rows, err = tx.PendingDeliveries(); return err }); err != nil {
		return err
	}
	for _, row := range rows {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		release, err := e.lockDelivery(ctx, row.TaskID)
		if err != nil {
			return err
		}
		_, err = e.finishDelivery(ctx, row, reconcileDelivery)
		release()
		if err != nil && !errors.Is(err, domid.ErrConflict) {
			return err
		}
	}
	return nil
}

func acceptanceCommitMessage(view tasksvc.TaskView) string {
	subject := strings.TrimSpace(view.Task.Title)
	if subject == "" {
		subject = strings.TrimSpace(view.Revision.Goal)
	}
	if nl := strings.IndexAny(subject, "\r\n"); nl >= 0 {
		subject = strings.TrimSpace(subject[:nl])
	}
	if runes := []rune(subject); len(runes) > 72 {
		subject = strings.TrimSpace(string(runes[:72]))
	}
	if subject == "" {
		shortID := view.Task.ID
		if len(shortID) > 8 {
			shortID = shortID[:8]
		}
		subject = "Apply accepted task " + shortID
	}
	return subject + "\n\nCocogem-Task: " + view.Task.ID
}
