package engine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domlearn "github.com/AcSunday/cocogem/internal/domain/learning"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func (e *Engine) finish(parent context.Context, run domexec.Run, status string, cause error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 5*time.Second)
	defer cancel()
	err := e.Store.Write(ctx, func(tx *store.Tx) error {
		current, err := tx.Run(run.ID)
		if err != nil {
			return err
		}
		if domexec.Terminal(current.Status) {
			return nil
		}
		if current.Status == "canceling" {
			// User cancellation is committed before any later failure can settle.
			status, cause = "canceled", nil
		}
		steps, err := tx.Steps(run.ID)
		if err != nil {
			return err
		}
		hasFailed := false
		for _, step := range steps {
			if step.Status == "failed" {
				hasFailed = true
			}
		}
		if status == "interrupted" && hasFailed {
			status = "failed"
			cause = nil
		}
		if status == "succeeded" {
			cause = nil
		}
		if cause == nil && (status == "failed" || status == "interrupted") {
			_, aggregated, _ := aggregateSteps(steps, false)
			cause = errorFrom(aggregated)
		}
		if status != "interrupted" {
			if err := settlePending(tx, run.ID, "run ended before step started"); err != nil {
				return err
			}
		}
		for _, step := range steps {
			if step.Status != "running" {
				continue
			}
			switch status {
			case "interrupted":
				step.Status = "interrupted"
			case "canceled":
				step.Status = "canceled"
			default:
				step.Status = "failed"
			}
			step.Error = "step ended without a committed completion"
			if status == "succeeded" {
				step.Status = "failed"
				step.Error = "step ended without a committed completion"
			}
			if err := tx.SaveStep(step); err != nil {
				return err
			}
			if err := tx.AppendEvent(run.ID, step.ID, step.AgentID, "step_finished", step); err != nil {
				return err
			}
		}
		attempts, err := tx.Attempts(run.ID)
		if err != nil {
			return err
		}
		for _, attempt := range attempts {
			if attempt.Status != "running" {
				continue
			}
			switch status {
			case "interrupted":
				attempt.Status = "interrupted"
			case "canceled":
				attempt.Status = "canceled"
			default:
				attempt.Status = "failed"
			}
			attempt.Error = "attempt ended without a committed completion"
			attempt.FinishedAt = domid.Now()
			if err := tx.SaveAttempt(attempt); err != nil {
				return err
			}
			if err := tx.AppendEvent(run.ID, attempt.StepID, "", "attempt_finished", attempt); err != nil {
				return err
			}
		}
		from := map[string]bool{"processing": true}
		if status == "interrupted" {
			from["canceled"] = true
		}
		if err := transitionMessages(tx, run.ID, run.ThreadID, from, status, "message_finished"); err != nil {
			return err
		}
		kind := current.FailureKind
		if run.FailureKind != "" {
			kind = run.FailureKind
		}
		switch status {
		case "canceled", "succeeded":
			kind = ""
		case "failed":
			if cause != nil && strings.HasPrefix(cause.Error(), failureRunTimeout+":") {
				kind = failureRunTimeout
			} else if cause != nil && strings.HasPrefix(cause.Error(), failureStepTimeout+":") {
				kind = failureStepTimeout
			}
			if kind == "" || kind == failureCheckpointInterrupt {
				_, _, aggregatedKind := aggregateSteps(steps, false)
				kind = aggregatedKind
			}
			if kind == "" {
				kind = failureUnknown
			}
		case "interrupted":
			if kind == "" {
				_, _, aggregatedKind := aggregateSteps(steps, false)
				kind = aggregatedKind
			}
		}
		current.Status = status
		current.FailureKind = kind
		current.FinishedAt = domid.Now()
		if cause != nil && (status == "failed" || status == "interrupted") {
			current.Error = cause.Error()
		} else {
			current.Error = ""
		}
		if status == "succeeded" {
			// Delivery and the terminal run state commit together; a run can
			// never be observed succeeded without its authoritative references.
			// Incomplete final results fail the run in this same transaction
			// instead of returning an error that leaves it running forever.
			delivery, deliveryErr := buildDelivery(tx, current)
			if deliveryErr != nil {
				status = "failed"
				current.Status = "failed"
				current.FailureKind = failureArtifactContract
				current.Error = "final delivery is incomplete: " + deliveryErr.Error()
				if current.Delivery == nil {
					current.Delivery = &domconv.Delivery{MessageIDs: []string{}, ArtifactRefs: []domconv.ArtifactRef{}}
				}
			} else {
				current.Delivery = delivery
				current.Method = settledMethod(steps)
			}
		}
		if err := e.perms().CancelRunPermissionRequestsInTx(tx, run.ID); err != nil {
			return err
		}
		if err := e.tasks().RecordRunProgress(tx, &current, status); err != nil {
			return err
		}
		if err := tx.SaveRun(current); err != nil {
			return err
		}
		if err := tx.TaskRunFinished(current); err != nil {
			return err
		}
		if status == "succeeded" || status == "failed" {
			if th, thErr := tx.Thread(run.ThreadID); thErr == nil && !th.Internal {
				now := domid.Now()
				if err := tx.SetThreadUnread(run.ThreadID, true, now); err != nil {
					return err
				}
				kind, title, detail := "ok", "会话运行已完成", th.Title
				if status == "failed" {
					kind, title = "warn", "会话运行失败"
					if current.Error != "" {
						detail = th.Title + " · " + current.Error
					}
				}
				if err := tx.SaveNotification(domconv.Notification{
					ID:          domid.NewID(),
					Kind:        kind,
					Title:       title,
					Detail:      detail,
					Source:      "会话",
					WorkspaceID: run.WorkspaceID,
					ThreadID:    run.ThreadID,
					TaskID:      run.TaskID,
					ActionLabel: "查看会话",
					Read:        false,
					CreatedAt:   now,
				}); err != nil {
					return err
				}
			}
		}
		if status == "succeeded" {
			if err := maybeUnsealBlindBatchesTx(tx, current); err != nil {
				return err
			}
			if err := tx.AppendEvent(run.ID, "", "", "method_recorded", map[string]any{"method": current.Method}); err != nil {
				return err
			}
		}
		return tx.AppendEvent(run.ID, "", "", "run_finished", current)
	})
	if err != nil {
		e.report(err)
	}
	if err == nil {
		e.perms().Notify()
		slog.Info("run settled", "run_id", run.ID, "status", status)
		if status == "succeeded" && e.Learning != nil && run.Input.Audience != "private" && run.Input.Audience != "blind" {
			var userMsgID string
			_ = e.Store.Read(context.WithoutCancel(ctx), func(tx *store.Tx) error {
				if id, idErr := tx.InstructionID(run.ID); idErr == nil {
					userMsgID = id
				}
				return nil
			})
			if queued, intent, cErr := e.Learning.CaptureChatMessage(context.WithoutCancel(ctx), run.WorkspaceID, run.ThreadID, userMsgID, run.ID, run.Input.Message); cErr == nil && queued && intent == domlearn.IntentExplicitHabit {
				_ = e.Store.Write(context.WithoutCancel(ctx), func(tx *store.Tx) error {
					return tx.AppendEvent(run.ID, "", "", "learning_updated", map[string]any{"thread_id": run.ThreadID, "state": "queued"})
				})
			}
		}
		if run.TaskID != "" {
			svc := e.tasks()
			if _, wakeErr := svc.WakeTask(ctx, "delegation", run.TaskID, "run:"+run.ID+":"+status); wakeErr != nil {
				e.report(wakeErr)
			}
			if _, wakeErr := svc.OnChildTaskSettled(ctx, run.TaskID, "run:"+run.ID+":"+status); wakeErr != nil {
				e.report(wakeErr)
			}
		}
	}
}

// transitionMessages changes only lifecycle fields, so a failure cleanup can
// never replace a chunked preview with an empty full-body save.
func transitionMessages(tx *store.Tx, runID, threadID string, from map[string]bool, to, kind string) error {
	messages, err := tx.MessagesMetadata(threadID)
	if err != nil {
		return err
	}
	for _, message := range messages {
		if message.RunID != runID || !from[message.Status] {
			continue
		}
		if err := tx.SetMessageStatus(message.ID, to); err != nil {
			return err
		}
		preview, err := tx.MessagePreview(message.ID, 6000)
		if err != nil {
			return err
		}
		if err := tx.AppendEvent(runID, message.StepID, message.AgentID, kind, preview); err != nil {
			return err
		}
	}
	return nil
}

func repairedPeers(run domexec.Run, peers []domexec.Step) []domexec.Step {
	var extra []domexec.Step
	for _, peer := range finalSteps(run.Input, peers) {
		if peer.Status == "succeeded" && peer.RunID != run.ID && peer.ReadOnly && len(run.Input.Targets) > 1 {
			extra = append(extra, peer)
		}
	}
	return extra
}

// buildDelivery reconstructs the terminal delivery from the persisted plan and
// message lifecycle, never from timestamps or model self-descriptions. It is
// called only inside the transaction that commits a successful run. Every
// designated final target must be complete and contribute at least one actual
// committed reference; an incomplete delivery is an error, never a nil success.
func buildDelivery(tx *store.Tx, run domexec.Run) (*domconv.Delivery, error) {
	peers, err := tx.RetryPeers(run)
	if err != nil {
		return nil, err
	}
	return buildDeliveryWithPeers(tx, run, peers)
}

func buildDeliveryWithPeers(tx *store.Tx, run domexec.Run, peers []domexec.Step) (*domconv.Delivery, error) {
	steps, err := tx.Steps(run.ID)
	if err != nil {
		return nil, err
	}
	finals := finalSteps(run.Input, steps)
	if len(finals) == 0 {
		return nil, errors.New("no final delivery target")
	}
	finals = append(finals, repairedPeers(run, peers)...)
	messages, err := tx.MessagesMetadata(run.ThreadID)
	if err != nil {
		return nil, err
	}
	artifacts, err := tx.ArtifactsMetadata(run.ThreadID)
	if err != nil {
		return nil, err
	}
	delivery := &domconv.Delivery{MessageIDs: []string{}, ArtifactRefs: []domconv.ArtifactRef{}}
	for _, step := range finals {
		if step.Status != "succeeded" {
			return nil, fmt.Errorf("final target %s (%s) is %s", step.AgentName, step.Role, step.Status)
		}
		committed := 0
		for _, message := range messages {
			// A retry leaves earlier failed attempts in history; only a completed
			// message from the designated final step is a delivery reference.
			if message.RunID != step.RunID || message.StepID != step.ID || message.Status != "completed" {
				continue
			}
			visible, err := messageHasVisibleText(tx, message)
			if err != nil {
				return nil, err
			}
			// A runner that finishes without emitting text leaves an empty
			// completed message; it is not a final result. A final artifact can
			// still carry the delivery on its own.
			if !visible {
				continue
			}
			delivery.MessageIDs = append(delivery.MessageIDs, message.ID)
			committed++
		}
		for _, artifact := range artifacts {
			if artifact.RunID == step.RunID && artifact.StepID == step.ID {
				delivery.ArtifactRefs = append(delivery.ArtifactRefs, domconv.ArtifactRef{ID: artifact.ID, Version: artifact.Version})
				committed++
			}
		}
		if committed == 0 {
			return nil, fmt.Errorf("final target %s (%s) has no committed message or artifact", step.AgentName, step.Role)
		}
	}
	return delivery, nil
}

// messageHasVisibleText reports whether a completed message carries at least
// one non-whitespace byte. The metadata projection never includes the body, so
// a bounded preview decides the common case and paging handles a body whose
// visible text starts after the preview.
func messageHasVisibleText(tx *store.Tx, message domconv.Message) (bool, error) {
	preview, err := tx.MessagePreview(message.ID, 6000)
	if err != nil {
		return false, err
	}
	if strings.TrimSpace(preview.Content) != "" {
		return true, nil
	}
	if preview.ContentBytes <= len(preview.Content) {
		return false, nil
	}
	// shortcut: only the first 2 MiB of a body is inspected, so an all-blank
	// prefix longer than that is treated as empty; raise the budget if model
	// output of that shape becomes real.
	const scanBudget = 2 << 20
	scanned, cursor := len(preview.Content), ""
	for scanned < scanBudget {
		page, err := tx.MessageContent(message.ID, cursor, store.MaxContentChunks)
		if err != nil {
			return false, err
		}
		if strings.TrimSpace(page.Content) != "" {
			return true, nil
		}
		if !page.HasMore || page.Content == "" {
			return false, nil
		}
		scanned += len(page.Content)
		cursor = page.NextCursor
	}
	return false, nil
}

func (e *Engine) saveStep(ctx context.Context, s domexec.Step, kind string) error {
	return e.Store.Write(ctx, func(tx *store.Tx) error {
		if err := tx.SaveStep(s); err != nil {
			return err
		}
		return tx.AppendEvent(s.RunID, s.ID, s.AgentID, kind, s)
	})
}

func settlePending(tx *store.Tx, runID, reason string) error {
	steps, err := tx.Steps(runID)
	if err != nil {
		return err
	}
	for _, step := range steps {
		if step.Status == "pending" {
			step.Status = "skipped"
			step.Error = reason
			if err := tx.SaveStep(step); err != nil {
				return err
			}
			if err := tx.AppendEvent(runID, step.ID, step.AgentID, "step_finished", step); err != nil {
				return err
			}
		}
	}
	return nil
}
