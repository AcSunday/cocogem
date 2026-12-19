package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	"github.com/AcSunday/cocogem/internal/proc"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	toolfs "github.com/AcSunday/cocogem/internal/tool/fs"

	// ErrRecoveryUncertain blocks resuming while an owned process cannot be verified.
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
)

var ErrRecoveryUncertain = errors.New("recovery_uncertain_process: an owned native process could not be verified; confirm it has stopped before resuming")

type attemptVerdict struct {
	status    string
	reason    string
	recovery  string
	uncertain bool
}

// claim takes the durable dispatch lease for exactly one live server.
func (e *Engine) claim(ctx context.Context, runID string) (bool, error) {
	own := domexec.RunClaim{RunID: runID, OwnerID: e.InstanceID, OwnerPID: e.Owner.PID, OwnerStart: e.Owner.Start, ClaimedAt: domid.Now()}
	var existing domexec.RunClaim
	found := false
	err := e.Store.Read(ctx, func(tx *store.Tx) error {
		claim, err := tx.RunClaim(runID)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		existing, found = claim, true
		return nil
	})
	if err != nil {
		return false, err
	}
	if !found {
		var claimed bool
		err := e.Store.Write(ctx, func(tx *store.Tx) error {
			var err error
			claimed, err = tx.InsertRunClaim(own)
			return err
		})
		return claimed, err
	}
	if existing.OwnerID == own.OwnerID {
		var claimed bool
		err := e.Store.Write(ctx, func(tx *store.Tx) error {
			var err error
			claimed, err = tx.TakeRunClaim(existing, own)
			return err
		})
		return claimed, err
	}
	current, inspectErr := proc.Inspect(existing.OwnerPID)
	if inspectErr == nil && current.Start == existing.OwnerStart {
		return false, nil
	}
	if inspectErr != nil && !errors.Is(inspectErr, proc.ErrNotRunning) {
		return false, fmt.Errorf("verify run claim owner: %w", inspectErr)
	}
	var claimed bool
	err = e.Store.Write(ctx, func(tx *store.Tx) error {
		var err error
		claimed, err = tx.TakeRunClaim(existing, own)
		return err
	})
	return claimed, err
}

func (e *Engine) release(ctx context.Context, runID string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = e.Store.Write(ctx, func(tx *store.Tx) error { return tx.ReleaseRunClaim(runID, e.InstanceID) })
}

// recoverActive reconciles every run that a dead server left non-terminal.
func (e *Engine) recoverActive(ctx context.Context) error {
	var runs []domexec.Run
	if err := e.Store.Read(ctx, func(tx *store.Tx) error {
		var err error
		runs, err = tx.Active()
		return err
	}); err != nil {
		return err
	}
	for _, run := range runs {
		if run.Status == "queued" {
			continue
		}
		claimed, err := e.claim(ctx, run.ID)
		if err != nil {
			return err
		}
		if !claimed {
			continue
		}
		if err := e.recoverRun(ctx, run.ID); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				e.release(ctx, run.ID)
				continue
			}
			return err
		}
	}
	return e.cancelOrphanedPermissionRequests(ctx)
}

// cancelOrphanedPermissionRequests settles any pending permission requests
// whose owning run is missing or already terminal (for example left behind by a
// prior crash or version before run settlement canceled permissions).
func (e *Engine) cancelOrphanedPermissionRequests(ctx context.Context) error {
	return e.Store.Write(ctx, func(tx *store.Tx) error {
		pending, err := tx.AllPendingPermissionRequests()
		if err != nil {
			return err
		}
		now := domid.Now()
		for _, request := range pending {
			run, err := tx.Run(request.RunID)
			if err == nil && !domexec.Terminal(run.Status) {
				continue
			}
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return err
			}
			request.Status, request.ResolvedAt, request.Revision = domperm.PermissionCanceled, now, request.Revision+1
			if err := tx.SavePermissionRequest(request); err != nil {
				return err
			}
		}
		return nil
	})
}

func (e *Engine) recoverRun(ctx context.Context, id string) error {
	var run domexec.Run
	var attempts []domexec.Attempt
	var steps []domexec.Step
	var messages []domconv.Message
	if err := e.Store.Read(ctx, func(tx *store.Tx) error {
		var err error
		if run, err = tx.Run(id); err != nil {
			return err
		}
		if _, err = tx.Thread(run.ThreadID); err != nil {
			return err
		}
		if attempts, err = tx.Attempts(id); err != nil {
			return err
		}
		if steps, err = tx.Steps(id); err != nil {
			return err
		}
		messages, err = tx.MessagesMetadata(run.ThreadID)
		return err
	}); err != nil {
		return err
	}
	if domexec.Terminal(run.Status) {
		e.release(ctx, id)
		return nil
	}
	stepStatusByID := make(map[string]string, len(steps))
	for _, step := range steps {
		stepStatusByID[step.ID] = step.Status
	}
	verdicts := map[string]attemptVerdict{}
	uncertain := ""
	for _, attempt := range attempts {
		attemptUncertain := isAttemptProcessUncertain(attempt)
		if attempt.Status != "running" && !attemptUncertain {
			continue
		}
		if attempt.Status == "running" {
			verdict := e.reconcileAttempt(attempt)
			verdicts[attempt.ID] = verdict
			if verdict.uncertain {
				uncertain = verdict.reason
			}
			continue
		}
		// An already-settled uncertain attempt (e.g. crash between step
		// settlement and run settlement) must still be reconciled so any live
		// owned process or escaped descendant is stopped, and non-failed steps
		// are never auto-requeued without manual confirmation.
		verdict := e.reconcileAttempt(attempt)
		if verdict.uncertain {
			uncertain = verdict.reason
		} else if stepStatusByID[attempt.StepID] != "failed" && uncertain == "" {
			uncertain = "attempt previously ended with unverified process state; manual confirmation is required"
		}
	}
	blockedReason := ""
	changes := []string{}
	if uncertain != "" {
		blockedReason = "recovery_uncertain_process: " + uncertain
	} else if len(attempts) == 0 && slices.ContainsFunc(steps, func(step domexec.Step) bool { return step.Status == "running" }) {
		blockedReason = "recovery_uncertain_process: no execution attempt ownership was recorded; manual confirmation is required"
	} else if run.Status != "canceling" {
		blockedReason, changes = e.checkAdapters(ctx, run, steps, attempts)
		if blockedReason == "" && run.SkillSnapshot != "" {
			hash, err := e.runSkillSnapshotHash(run)
			if err != nil || hash != run.SkillSnapshot {
				blockedReason = "checkpoint_blocked: shared skill version changed before recovery; start a new run"
			}
		}
	}
	var settledRun domexec.Run
	err := e.Store.Write(ctx, func(tx *store.Tx) error {
		current, err := tx.Run(id)
		if err != nil {
			return err
		}
		if domexec.Terminal(current.Status) {
			return nil
		}
		r := &recoveryTransaction{
			e: e, tx: tx, id: id, run: &current,
			messages: messages, changes: changes, verdicts: verdicts,
		}
		if err := r.applyVerdicts(); err != nil {
			return err
		}
		if current.Status == "canceling" {
			if err := r.finishCanceled(); err != nil {
				return err
			}
			settledRun = *r.run
			return nil
		}
		if blockedReason == "" {
			workspace, err := tx.Workspace(current.WorkspaceID)
			if err != nil || workspace.Root != current.Workspace.Root || toolfs.ValidateSourceRoot(current.Workspace.Root, e.AllowedRoots) != nil {
				blockedReason = "checkpoint_blocked: source directory authorization changed before recovery"
			}
		}
		if blockedReason == "" {
			for _, step := range r.steps {
				if step.Status == "succeeded" || step.Status == "failed" || step.Status == "skipped" {
					continue
				}
				if err := e.validateMember(tx, current, step.AgentID); err != nil {
					blockedReason = "checkpoint_blocked: " + err.Error()
					break
				}
			}
		}
		// Settle already-terminal failed/canceled runs before applying a
		// checkpoint block, and never turn a run containing a confirmed failed
		// step into "interrupted" (which would lock out both Resume and RetryStep).
		unfinished, settled, err := r.settle(blockedReason != "")
		if err != nil {
			return err
		}
		if settled {
			settledRun = *r.run
			return nil
		}
		if blockedReason != "" {
			return r.block(blockedReason)
		}
		if !unfinished {
			if err := r.succeed(); err != nil {
				return err
			}
			settledRun = *r.run
			return nil
		}
		return r.requeue()
	})
	if err != nil {
		e.release(ctx, id)
		return err
	}
	e.perms().Notify()
	e.release(ctx, id)
	if settledRun.TaskID != "" && (settledRun.Status == "succeeded" || settledRun.Status == "failed" || settledRun.Status == "canceled") {
		svc := e.tasks()
		if _, wakeErr := svc.WakeTask(ctx, "delegation", settledRun.TaskID, "run:"+settledRun.ID+":"+settledRun.Status); wakeErr != nil {
			e.report(wakeErr)
		}
		if _, wakeErr := svc.OnChildTaskSettled(ctx, settledRun.TaskID, "run:"+settledRun.ID+":"+settledRun.Status); wakeErr != nil {
			e.report(wakeErr)
		}
	}
	return nil
}
