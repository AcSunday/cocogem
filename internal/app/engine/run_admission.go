package engine

import (
	"context"
	"errors"
	"time"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	toolfs "github.com/AcSunday/cocogem/internal/tool/fs"

	// runAdmission is the committed state a worker needs to start a run.
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
)

type runAdmission struct {
	run     domexec.Run
	history []domconv.Message
	steps   []domexec.Step
}

// admitRun freezes the policy, validates the workspace and members, and moves
// the queued run to running in one transaction. It returns the latest run even
// on failure so the caller can settle or suspend the correct snapshot.
func (e *Engine) admitRun(ctx context.Context, run domexec.Run) (runAdmission, error) {
	var history []domconv.Message
	var steps []domexec.Step
	var adopted bool
	var admissionErr error
	// Validate bound skill bundle (or legacy disk snapshot) outside the SQLite
	// write lock so disk/blob reads never run under the writer transaction.
	preSkillErr := e.validateRunSkills(ctx, run)
	// The policy, start and absolute deadline are adopted and persisted in the
	// same preflight transaction, before any deadline-bound context exists.
	err := e.Store.Write(ctx, func(tx *store.Tx) error {
		current, err := tx.Run(run.ID)
		if err != nil {
			return err
		}
		if _, err := tx.Thread(current.ThreadID); err != nil {
			return err
		}
		if current.Status != "queued" {
			return domid.ErrConflict
		}
		if current.AutomaticContinuation && !current.BudgetStarted && current.TaskID != "" {
			skipped, err := e.cancelWithdrawnReview(tx, current)
			if err != nil {
				return err
			}
			if skipped {
				admissionErr = domid.ErrConflict
				return nil
			}
		}
		currentAttempts, err := tx.Attempts(run.ID)
		if err != nil {
			return err
		}
		initialSteps, err := tx.Steps(run.ID)
		if err != nil {
			return err
		}
		now := time.Now()
		adoptedAt, adoptedNow := adoptPolicy(&current, e.EffectiveLimits(), currentAttempts, now)
		adopted = adoptedNow
		if adoptStepClocks(initialSteps, currentAttempts, *current.ExecutionPolicy, adoptedAt) {
			for _, initial := range initialSteps {
				if err := tx.SaveStep(initial); err != nil {
					return err
				}
			}
		}
		run = current
		if run.Delivery == nil {
			// A queued run accepted under the delivery contract starts with an
			// explicit empty delivery. A failure before it succeeds must not
			// look like legacy history that exposes draft artifacts. Legacy
			// runs already succeeded stay nil and are settled by recovery.
			run.Delivery = &domconv.Delivery{MessageIDs: []string{}, ArtifactRefs: []domconv.ArtifactRef{}}
		}
		if preSkillErr != nil {
			return preSkillErr
		}
		if len(e.Runners) == 0 && e.Fallback == nil {
			return errors.New("model is unavailable at dispatch")
		}
		if run.Input.ResearchScope == "web_discovery" && (e.Web == nil || !e.Web.SearchEnabled()) {
			return errors.New("online search is unavailable at dispatch")
		}
		if err := toolfs.ValidateSourceRoot(run.Workspace.Root, e.AllowedRoots); err != nil {
			return errors.New("source directory authorization was revoked")
		}
		ws, err := tx.Workspace(run.WorkspaceID)
		if err != nil {
			return err
		}
		if ws.Root != run.Workspace.Root {
			return errors.New("source binding changed before dispatch")
		}
		for _, initial := range initialSteps {
			if initial.Status == "pending" {
				if err := e.validateMember(tx, run, initial.AgentID); err != nil {
					return err
				}
			}
		}
		history, err = tx.MessagePreviews(run.ThreadID, e.historyPreviewBytes(run))
		if err != nil {
			return err
		}
		steps, err = tx.Steps(run.ID)
		if err != nil {
			return err
		}
		if run.AutomaticContinuation && !run.BudgetReserved && !run.BudgetStarted {
			if err := tx.ReserveTaskRun(&run); errors.Is(err, domid.ErrBudgetExhausted) {
				task, taskErr := tx.Task(run.TaskID)
				if taskErr != nil {
					return taskErr
				}
				if task.Status != "paused" && task.Status != "canceled" {
					if err := e.tasks().WaitForTaskLimitInTx(tx, task, "budget"); err != nil {
						return err
					}
				}
				admissionErr = domid.ErrBudgetExhausted
				return nil
			} else if errors.Is(err, domid.ErrRepairLimit) {
				admissionErr = domid.ErrRepairLimit
				return nil
			} else if err != nil {
				return err
			}
		}
		if run.RecoveryCount > 0 && run.BudgetStarted && run.TaskID != "" {
			task, err := tx.Task(run.TaskID)
			if err != nil {
				return err
			}
			if task.CurrentRunID != run.ID || task.Status != "active" || task.CurrentRevision != run.TaskRevision || task.BudgetAccountID != run.BudgetAccountID {
				return errors.New("recovered run no longer owns this task revision")
			}
		} else {
			limited, err := e.tasks().PrepareRepairStart(tx, &run)
			if err != nil {
				return err
			}
			if limited {
				admissionErr = domid.ErrRepairLimit
				return nil
			}
			if err := tx.TaskRunStarted(&run); err != nil {
				return err
			}
		}
		run.Status = "running"
		if err := tx.SaveRun(run); err != nil {
			return err
		}
		kind := "run_started"
		if run.RecoveryCount > 0 {
			kind = "run_resumed"
		}
		if err := tx.AppendEvent(run.ID, "", "", kind, run); err != nil {
			return err
		}
		if adopted {
			return tx.AppendEvent(run.ID, "", "", "legacy_policy_adopted", map[string]any{"adopted_at": run.PolicyAdoptedAt, "policy": run.ExecutionPolicy})
		}
		return nil
	})
	return runAdmission{run: run, history: history, steps: steps}, errors.Join(err, admissionErr)
}
