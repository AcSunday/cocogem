package sqlite

import (
	"errors"

	"github.com/AcSunday/cocogem/internal/domain/execution"
	"github.com/AcSunday/cocogem/internal/domain/id"
)

// ReserveTaskRun binds a queued Run to its current task and reserves one shared
// automatic continuation. User-initiated Runs do not consume that allowance.
func (t *Tx) ReserveTaskRun(run *execution.Run) error {
	if run.TaskID == "" {
		return nil
	}
	tk, err := t.Task(run.TaskID)
	if err != nil {
		return err
	}
	if tk.Status == "paused" || tk.Status == "canceled" || tk.Status == "completed" {
		return id.ErrConflict
	}
	if run.AutomaticContinuation && tk.Status == "waiting" && (tk.WaitingReason == "fix_limit" || tk.WaitingReason == "no_progress") {
		return id.ErrRepairLimit
	}
	if run.TaskRevision != 0 && run.TaskRevision != tk.CurrentRevision {
		return id.ErrConflict
	}
	account, err := t.BudgetAccount(tk.BudgetAccountID)
	if err != nil {
		return err
	}
	run.TaskRevision = tk.CurrentRevision
	run.BudgetAccountID = account.ID
	if !run.AutomaticContinuation {
		return nil
	}
	if !account.HasContinuationCapacity() {
		return id.ErrBudgetExhausted
	}
	account.ReservedRuns++
	account.Revision++
	account.UpdatedAt = id.Now()
	if err := t.SaveBudgetAccount(account, account.Revision-1); err != nil {
		return err
	}
	run.BudgetReserved = true
	return nil
}

// TaskRunStarted binds the only active Run to its exact task revision and turns
// its durable reservation into usage.
func (t *Tx) TaskRunStarted(run *execution.Run) error {
	if run.TaskID == "" {
		return nil
	}
	tk, err := t.Task(run.TaskID)
	if err != nil {
		return err
	}
	if tk.CurrentRevision != run.TaskRevision || tk.Status == "paused" || tk.Status == "canceled" {
		return id.ErrConflict
	}
	if tk.CurrentRunID != "" && tk.CurrentRunID != run.ID {
		return id.ErrConflict
	}
	if run.BudgetStarted || run.AutomaticContinuation && !run.BudgetReserved {
		return id.ErrConflict
	}
	account, err := t.BudgetAccount(tk.BudgetAccountID)
	if err != nil {
		return err
	}
	if run.BudgetAccountID != account.ID {
		return id.ErrConflict
	}
	if account.ActiveBranches >= account.Policy.ParallelBranches || run.WriteBranch && account.ActiveWriters >= account.Policy.WriterBranches {
		return id.ErrExecutionBusy
	}
	if run.AutomaticContinuation {
		if account.ReservedRuns < 1 {
			return id.ErrConflict
		}
		account.ReservedRuns--
		account.UsedContinuations++
	}
	account.ActiveBranches++
	if run.WriteBranch {
		account.ActiveWriters++
	}
	account.Revision++
	account.UpdatedAt = id.Now()
	if err := t.SaveBudgetAccount(account, account.Revision-1); err != nil {
		return err
	}
	run.BudgetStarted = true
	run.EvaluationGeneration = tk.EvaluationGeneration
	tk.Status = "active"
	tk.CurrentRunID = run.ID
	tk.WaitingReason = ""
	tk.UpdatedAt = id.Now()
	return t.SaveTask(tk, tk.CurrentRevision)
}

// TaskRunFinished releases the matching execution projection and budget slots.
// Callers invoke this explicitly alongside terminal SaveRun transitions; SaveRun
// never mutates Task or BudgetAccount implicitly.
func (t *Tx) TaskRunFinished(run execution.Run) error {
	if run.TaskID == "" {
		return nil
	}
	tk, err := t.Task(run.TaskID)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if run.BudgetReserved || run.BudgetStarted {
		account, err := t.BudgetAccount(tk.BudgetAccountID)
		if err != nil {
			return err
		}
		if run.BudgetStarted {
			account.ActiveBranches = max(0, account.ActiveBranches-1)
			if run.WriteBranch {
				account.ActiveWriters = max(0, account.ActiveWriters-1)
			}
		} else if run.AutomaticContinuation && run.BudgetReserved {
			account.ReservedRuns = max(0, account.ReservedRuns-1)
		}
		account.Revision++
		account.UpdatedAt = id.Now()
		if err := t.SaveBudgetAccount(account, account.Revision-1); err != nil {
			return err
		}
	}
	if tk.CurrentRunID != run.ID {
		return nil
	}
	tk.CurrentRunID = ""
	if tk.Status == "active" {
		tk.Status = "ready"
	}
	tk.UpdatedAt = id.Now()
	return t.SaveTask(tk, tk.CurrentRevision)
}
