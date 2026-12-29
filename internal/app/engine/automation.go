package engine

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	"github.com/AcSunday/cocogem/internal/codehost"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// A single independent worker handles the delivery queue. No suspended agent,
// per-task timer, or model call is needed to wait for CI. External writes have
// a durable one-shot reservation; retrying an inspection is always read-only.
func (e *Engine) deliveryWorker(ctx context.Context) {
	defer close(e.deliveryDone)
	if err := e.RecoverDeliveries(ctx); err != nil && ctx.Err() == nil {
		e.report(err)
	}
	timer := time.NewTicker(10 * time.Second)
	defer timer.Stop()
	for ctx.Err() == nil {
		if err := e.processDeliveries(ctx); err != nil && ctx.Err() == nil {
			e.report(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case <-e.deliveryWake:
		}
	}
}

func (e *Engine) processDeliveries(ctx context.Context) error {
	var items []domtask.Task
	if err := e.Store.Read(ctx, func(tx *store.Tx) error {
		var err error
		items, err = tx.DueDeliveries(domid.Now())
		return err
	}); err != nil {
		return err
	}
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for _, item := range items {
		if ctx.Err() != nil {
			break
		}
		sem <- struct{}{}
		wg.Go(func() {
			defer func() { <-sem }()
			job, cancel := context.WithTimeout(ctx, 2*time.Minute)
			defer cancel()
			release, err := e.lockDelivery(job, item.ID)
			if err != nil {
				return
			}
			defer release()
			if err := e.advanceDelivery(job, item); err != nil && ctx.Err() == nil && !errors.Is(err, domid.ErrConflict) && !errors.Is(err, store.ErrNotFound) {
				e.report(err)
			}
		})
	}
	wg.Wait()
	return ctx.Err()
}

func currentAutomation(tx *store.Tx, expected domtask.Task) (domtask.Task, error) {
	t, err := tx.Task(expected.ID)
	if err != nil {
		return t, err
	}
	if !samePRTask(t, expected) || t.CurrentRunID != "" || t.Status != "ready" || !t.Automation.Pending() ||
		!reflect.DeepEqual(t.Automation, expected.Automation) {
		return t, errDeliveryChanged
	}
	th, err := tx.Thread(t.ThreadID)
	if err != nil || th.WorkspaceID != t.WorkspaceID {
		return t, errDeliveryChanged
	}
	return t, nil
}

func (e *Engine) updateAutomation(ctx context.Context, expected domtask.Task, phase, reason string, delay time.Duration) (domtask.Task, error) {
	var updated domtask.Task
	err := e.Store.Write(ctx, func(tx *store.Tx) error {
		t, err := currentAutomation(tx, expected)
		if err != nil {
			return err
		}
		a := t.Automation
		a.Phase, a.Reason, a.NextCheckAt = phase, reason, ""
		if delay > 0 {
			a.NextCheckAt = time.Now().UTC().Add(delay).Format(time.RFC3339Nano)
			if phase != domtask.AutomationPublishing {
				a.Checks++
			}
		}
		t.UpdatedAt = domid.Now()
		if err := tx.SaveTask(t, t.CurrentRevision); err != nil {
			return err
		}
		updated = t
		if phase == domtask.AutomationManual {
			run, err := tx.Run(a.RunID)
			if err != nil {
				return err
			}
			return e.tasks().RecordRunNotificationInTx(tx, run)
		}
		return nil
	})
	return updated, err
}

func (e *Engine) holdDelivery(ctx context.Context, t domtask.Task, reason string) error {
	if reason == "" {
		reason = "changed"
	}
	_, err := e.updateAutomation(ctx, t, domtask.AutomationManual, reason, 0)
	if err == nil && t.ParentID != "" {
		_, err = e.tasks().OnChildTaskSettled(ctx, t.ID, "review_stopped")
	}
	return err
}

// The short publishing phase is persisted before the first remote command.
// A restarted process may see an expired reservation. It cannot issue the
// command again, even when the local record still says "draft".
func (e *Engine) advanceDelivery(ctx context.Context, expected domtask.Task) error {
	var t domtask.Task
	var run domexec.Run
	var d deliveryDecision
	var workspace domws.Workspace
	var candidate domexec.WorkspaceExecution
	err := e.Store.Read(ctx, func(tx *store.Tx) error {
		var err error
		t, err = currentAutomation(tx, expected)
		if err != nil {
			return err
		}
		run, err = tx.Run(t.Automation.RunID)
		if err != nil {
			return err
		}
		d, err = e.decideDelivery(tx, t, run)
		if err != nil {
			return err
		}
		if d.matches(t) && t.PR != nil {
			workspace, candidate, err = e.loadPRTarget(tx, t)
		}
		return err
	})
	if err != nil {
		if errors.Is(err, store.ErrNotFound) || errors.Is(err, domid.ErrConflict) {
			return e.holdDelivery(ctx, expected, "changed")
		}
		return err
	}
	if !d.matches(t) {
		return e.holdDelivery(ctx, t, d.reason)
	}
	if t.Automation.Phase == domtask.AutomationPublishing {
		return e.holdDelivery(ctx, t, "publish_uncertain")
	}
	action := domws.PROnAcceptMarkCompleteOnly
	if t.PR != nil {
		if candidate.Status == "active" && t.Automation.Checks < 10 {
			_, err := e.updateAutomation(ctx, t, t.Automation.Phase, "", time.Second)
			return err
		}
		if candidate.Status != "completed" || e.validatePRTarget(ctx, t, workspace, candidate) != nil || e.Executions.VerifyPRVersion(ctx, candidate, t.PR.HeadCommitSHA) != nil {
			return e.holdDelivery(ctx, t, "changed")
		}
		a := e.Executions.AssessChange(ctx, candidate.CanonicalRoot, candidate.BaseRevision, t.PR.HeadCommitSHA)
		if !reflect.DeepEqual(&a, t.PR.Assessment) {
			return e.holdDelivery(ctx, t, "changed")
		}
	}
	if d.needsReview() {
		if t.Automation.Phase != domtask.AutomationReview {
			return e.holdDelivery(ctx, t, "evidence")
		}
		err = e.Store.Write(ctx, func(tx *store.Tx) error {
			current, err := currentAutomation(tx, t)
			if err != nil {
				return err
			}
			latest, err := tx.Run(run.ID)
			if err != nil {
				return err
			}
			decision, err := e.decideDelivery(tx, current, latest)
			if err != nil {
				return err
			}
			if !decision.matches(current) || decision.jointReview != d.jointReview || decision.review != d.review || decision.checkPR != d.checkPR {
				return errDeliveryChanged
			}
			if d.jointReview {
				_, err = e.tasks().QueueCombinationReview(tx, current, latest)
			} else if d.checkPR {
				_, err = e.tasks().QueuePRReview(tx, current, latest)
			} else {
				_, err = e.tasks().QueueReportReview(tx, current, latest, d.review)
			}
			return err
		})
		if err != nil {
			return e.holdDelivery(ctx, t, "review_unavailable")
		}
		return nil
	}
	type checkedTarget struct {
		task      domtask.Task
		workspace domws.Workspace
		candidate domexec.WorkspaceExecution
	}
	var targets []checkedTarget
	if t.PR != nil {
		targets = append(targets, checkedTarget{t, workspace, candidate})
	}
	for _, id := range d.order {
		i := slices.IndexFunc(d.batch, func(p deliveryPart) bool { return p.task.ID == id })
		if i < 0 {
			return e.holdDelivery(ctx, t, "changed")
		}
		child := d.batch[i].task
		var checked = checkedTarget{task: child}
		err := e.Store.Read(ctx, func(tx *store.Tx) error {
			var err error
			checked.workspace, checked.candidate, err = e.loadPRTarget(tx, child)
			return err
		})
		item := checked.candidate
		if err != nil || item.Status != "completed" || e.validatePRTarget(ctx, child, checked.workspace, item) != nil || e.Executions.VerifyPRVersion(ctx, item, child.PR.HeadCommitSHA) != nil {
			return e.holdDelivery(ctx, t, "changed")
		}
		a := e.Executions.AssessChange(ctx, item.CanonicalRoot, item.BaseRevision, child.PR.HeadCommitSHA)
		if !reflect.DeepEqual(&a, child.PR.Assessment) {
			return e.holdDelivery(ctx, t, "changed")
		}
		targets = append(targets, checked)
	}
	// Check the complete set before the first push. Persist a one-shot
	// reservation for each remote write; a crash cannot replay an unknown push.
	for i := range targets {
		item := &targets[i].task
		if !d.grant.AutoPush || item.PR.PushedCommitSHA == item.PR.HeadCommitSHA {
			continue
		}
		if t.Automation.Phase != domtask.AutomationInspect || item.PR.Status != domtask.PRStatusDraftReady {
			return e.holdDelivery(ctx, t, "publish_uncertain")
		}
		release := func() {}
		if item.ID != t.ID {
			release, err = e.lockDelivery(ctx, item.ID)
			if err != nil {
				return err
			}
		}
		t, err = e.updateAutomation(ctx, t, domtask.AutomationPublishing, "", 3*time.Minute)
		if err != nil {
			release()
			return err
		}
		state, pushErr := e.pushTaskPRLocked(ctx, item.ID, nil, item.PR.RunID)
		release()
		if state.HeadCommitSHA != "" {
			item.PR = &state
			if item.ID == t.ID {
				t.PR = &state
			}
		}
		if pushErr != nil {
			return e.holdDelivery(ctx, t, "push_failed")
		}
		t, err = e.updateAutomation(ctx, t, domtask.AutomationInspect, "", 0)
		if err != nil {
			return err
		}
	}
	if !d.acceptance() {
		return e.holdDelivery(ctx, t, "review")
	}
	for _, item := range targets {
		if item.task.PR.PushedCommitSHA != "" || d.grant.AutoMerge {
			if item.task.PR.HeadCommitSHA != item.task.PR.PushedCommitSHA || item.task.PR.PRNumber <= 0 || item.task.PR.PRURL == "" {
				return e.holdDelivery(ctx, t, "publish_required")
			}
			req := requestForPR(item.task, item.candidate, prAction{automatic: d.grant.AutoMerge, expectedBase: item.task.PR.BaseSHA})
			req.CheckAcceptance = true
			observed, err := codehost.Inspect(ctx, e.resolvePRProvider(item.workspace), req)
			if err != nil {
				return e.holdDelivery(ctx, t, "remote")
			}
			if observed.State != domtask.PRStatusOpen && !(observed.State == domtask.PRStatusDraft && !d.grant.AutoMerge) {
				return e.holdDelivery(ctx, t, "changed")
			}
			switch observed.Reason {
			case codehost.MergeCIPending, codehost.MergeReviewRequired:
				if t.Automation.Checks >= 40 {
					return e.holdDelivery(ctx, t, "check_timeout")
				}
				delay := min(180, 10<<min(t.Automation.Checks, 5))
				_, err = e.updateAutomation(ctx, t, domtask.AutomationWaiting, string(observed.Reason), time.Duration(delay)*time.Second)
				return err
			case "":
				if d.grant.AutoMerge && !observed.AutoMergeReady {
					return e.holdDelivery(ctx, t, "policy_unavailable")
				}
			default:
				return e.holdDelivery(ctx, t, string(observed.Reason))
			}
			if d.grant.AutoMerge {
				action = domws.PROnAcceptMergePR
			}
		}
	}
	if !d.acceptance() || len(d.refs) == 0 {
		return e.holdDelivery(ctx, t, "evidence")
	}
	var rev domtask.TaskRevision
	if err := e.Store.Read(ctx, func(tx *store.Tx) error {
		var err error
		rev, err = tx.TaskRevision(t.ID, t.CurrentRevision)
		return err
	}); err != nil {
		return err
	}
	in := tasksvc.RecordCompletionInput{
		EvaluationGeneration: t.EvaluationGeneration, InputSnapshotDigest: rev.Digest, AcceptAction: action,
		SubjectDigest: tasksvc.Digest([]any{run.ID, t.PR, d.refs, d.digest}), CandidateRefs: d.refs, Results: tasksvc.PassedCriteria(rev, d.refs),
		EvidenceProducer: "host_observed", JudgeMemberID: "host:verified-delivery",
	}
	guard := func(tx *store.Tx, view tasksvc.TaskView) error {
		current, err := currentAutomation(tx, t)
		if err != nil {
			return err
		}
		r, err := tx.Run(run.ID)
		if err != nil {
			return err
		}
		fresh, err := e.decideDelivery(tx, current, r)
		if err != nil {
			return err
		}
		if !fresh.matches(current) || fresh.needsReview() || !slices.Equal(fresh.refs, d.refs) || !fresh.acceptance() ||
			(action == domws.PROnAcceptMergePR) != fresh.grant.AutoMerge {
			return errDeliveryChanged
		}
		return nil
	}
	rec, err := e.acceptVersion(ctx, t.ID, in, guard)
	if err != nil && rec.ID == "" {
		return e.holdDelivery(ctx, t, "changed")
	}
	return err
}

// Called after the remote preflight, just before asking the provider to
// mutate a protected branch. A policy change while CI was checked wins.
func (e *Engine) recheckAutomaticMerge(ctx context.Context, expected domtask.Task) error {
	return e.Store.Read(ctx, func(tx *store.Tx) error {
		t, err := tx.Task(expected.ID)
		if err != nil {
			return err
		}
		if !samePRTask(t, expected) || t.Status != "completed" || t.PR == nil || t.PR.PushedCommitSHA != t.PR.HeadCommitSHA {
			return errDeliveryChanged
		}
		if t.ParentID != "" {
			t, err = tx.Task(t.RootTaskID)
			if err != nil {
				return err
			}
			if t.Automation == nil || !slices.Contains(t.Automation.Order, expected.ID) {
				return errDeliveryChanged
			}
		}
		if t.Status != "completed" || t.Automation == nil || t.Automation.Phase != domtask.AutomationDone {
			return errDeliveryChanged
		}
		r, err := tx.Run(t.Automation.RunID)
		if err != nil {
			return err
		}
		d, err := e.decideDelivery(tx, t, r)
		if err != nil {
			return err
		}
		if !d.matches(t) || d.needsReview() || !d.grant.AutoMerge || !d.grant.AutoAccept {
			return errDeliveryChanged
		}
		return nil
	})
}
