package sqlite

import (
	"errors"
	"slices"

	"github.com/AcSunday/cocogem/internal/domain/execution"
	"github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/domain/task"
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
	tk.ResourceWait = nil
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
		if wait, err := t.pendingResourceWait(run); err != nil {
			return err
		} else if wait != nil {
			tk.Status = "waiting"
			tk.ResourceWait = wait
			tk.WaitingReason = wait.Reason
		}
	}
	tk.UpdatedAt = id.Now()
	return t.SaveTask(tk, tk.CurrentRevision)
}

// RetryPeers follows only this task's explicit retries. Replacing the source
// step in place keeps the original order without replaying completed siblings.
func (t *Tx) RetryPeers(run execution.Run) ([]execution.Step, error) {
	if run.TaskID == "" || run.RetryOfStepID == "" || run.Input.RetryOfRunID == "" {
		return nil, nil
	}
	all, err := t.TaskRuns(run.TaskID)
	if err != nil {
		return nil, err
	}
	return resolveRetryPeers(run, all, t.Steps, func() ([]execution.Step, error) {
		return list[execution.Step](t, `SELECT s.body FROM steps s
		JOIN runs r ON s.run_id=r.id WHERE r.task_id=? AND r.thread_id=?
		AND json_extract(s.body,'$.retry_of_step_id') IS NOT NULL
		ORDER BY r.created_at, r.id`, run.TaskID, run.ThreadID)
	})
}

// Share the same predecessor and sibling checks for live retries and bulk delivery reads.
func resolveRetryPeers(run execution.Run, all []execution.Run, steps func(string) ([]execution.Step, error), retried func() ([]execution.Step, error)) ([]execution.Step, error) {
	parent := map[string]string{}
	matching := map[string]bool{}
	for _, r := range all {
		parent[r.ID] = r.Input.RetryOfRunID
		matching[r.ID] = r.WorkspaceID == run.WorkspaceID && r.ThreadID == run.ThreadID && r.TaskRevision == run.TaskRevision &&
			r.BudgetAccountID == run.BudgetAccountID
	}
	root := run.ID
	for depth := 0; ; depth++ {
		prev, ok := parent[root]
		if !ok || depth >= len(parent) {
			return nil, id.ErrConflict
		}
		if prev == "" {
			break
		}
		root = prev
	}
	peers, err := steps(root)
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(peers, func(s execution.Step) bool { return s.ResourceWait != nil }) {
		return nil, nil
	}
	if !matching[root] {
		return nil, id.ErrConflict
	}
	// A later failure may itself be retried. Follow the exact predecessor
	// links, independent of completion order or timestamp ties.
	retries, err := retried()
	if err != nil {
		return nil, err
	}
	next := make(map[string]execution.Step, len(retries))
	for _, s := range retries {
		if parent[s.RunID] == "" {
			continue
		}
		if prev, exists := next[s.RetryOfStepID]; exists && prev.ID != s.ID {
			return nil, id.ErrConflict
		}
		next[s.RetryOfStepID] = s
	}
	for i, s := range peers {
		for depth := 0; ; depth++ {
			child, ok := next[s.ID]
			if !ok {
				break
			}
			if !matching[child.RunID] || parent[child.RunID] != s.RunID || depth >= len(retries) {
				return nil, id.ErrConflict
			}
			s = child
		}
		peers[i] = s
	}
	return peers, nil
}

func (t *Tx) pendingResourceWait(run execution.Run) (*task.ResourceWait, error) {
	if run.Status == "failed" {
		steps, err := t.Steps(run.ID)
		if err != nil {
			return nil, err
		}
		for _, step := range steps {
			if step.Status == "failed" && step.ResourceWait != nil {
				return step.ResourceWait, nil
			}
		}
	}
	peers, err := t.RetryPeers(run)
	if err != nil {
		return nil, err
	}
	for _, s := range peers {
		if s.Status == "failed" && s.ResourceWait != nil {
			return s.ResourceWait, nil
		}
	}
	return nil, nil
}
