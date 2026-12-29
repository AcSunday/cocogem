package engine

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"

	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/worktree"
)

var errDeliveryChanged = fmt.Errorf("%w: 成果或仓库已变化，请查看最新版本", domid.ErrConflict)

// A parent holds its own reservation while publishing one child at a time.
// Sharing a hash bucket across IDs can make it wait on itself. Only in-flight
// IDs have entries. Cross-process safety still comes from the durable record.
func (e *Engine) lockDelivery(ctx context.Context, id string) (func(), error) {
	done := make(chan struct{})
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		held, busy := e.deliveryLocks.LoadOrStore(id, done)
		if !busy {
			return func() {
				e.deliveryLocks.Delete(id)
				close(done)
			}, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-held.(chan struct{}):
		}
	}
}

func samePRTask(latest, expected domtask.Task) bool {
	return latest.ID == expected.ID && latest.CurrentRevision == expected.CurrentRevision &&
		latest.WorkspaceID == expected.WorkspaceID && latest.EvaluationGeneration == expected.EvaluationGeneration &&
		reflect.DeepEqual(latest.ChangeTarget, expected.ChangeTarget) && reflect.DeepEqual(latest.PR, expected.PR)
}

// Binding by last execution in a scope can pick a peer or an old candidate.
// An older open PR without a link can be recovered only by a unique match.
func deliveryExecution(tx *store.Tx, t domtask.Task) (domexec.WorkspaceExecution, error) {
	var chosen domexec.WorkspaceExecution
	pr := t.PR
	if pr != nil && pr.ExecutionID != "" {
		item, err := tx.Execution(pr.ExecutionID)
		if err != nil {
			return chosen, err
		}
		if item.Kind != "git_worktree" || !item.PRMode || item.TaskID != t.ID || item.WorkspaceID != t.WorkspaceID || item.BranchName != pr.BranchName || item.LastCommittedOID != pr.HeadCommitSHA || item.BaseRevision != pr.BaseSHA || pr.TaskRevision != t.CurrentRevision {
			return chosen, errDeliveryChanged
		}
		return item, nil
	}
	scope := t.ContinuityScopeID
	if scope == "" {
		scope = tx.ResolveContinuityScope(t.ThreadID, t.ID)
	}
	all, err := tx.ScopeExecutions(scope)
	if err != nil {
		return chosen, err
	}
	for _, item := range all {
		if item.TaskID != t.ID || item.WorkspaceID != t.WorkspaceID || item.Kind != "git_worktree" || !item.PRMode {
			continue
		}
		if pr == nil && item.Status != "completed" && item.Status != "active" {
			continue
		}
		if pr != nil && (pr.BranchName != item.BranchName || pr.HeadCommitSHA != item.LastCommittedOID) {
			continue
		}
		if chosen.ID != "" {
			return chosen, errDeliveryChanged
		}
		chosen = item
	}
	if chosen.ID == "" && pr != nil {
		return chosen, errDeliveryChanged
	}
	return chosen, nil
}

func deliveryRoot(ws domws.Workspace, t domtask.Task) string {
	if t.ChangeTarget != nil {
		return t.ChangeTarget.Root
	}
	root, err := filepath.EvalSymlinks(ws.Root)
	if err != nil {
		return ""
	}
	return root
}

func (e *Engine) validatePRTarget(ctx context.Context, t domtask.Task, ws domws.Workspace, item domexec.WorkspaceExecution) error {
	if !ws.PRModeConfigured() || item.ID == "" || item.Kind != "git_worktree" || !item.PRMode ||
		item.TaskID != t.ID || item.WorkspaceID != t.WorkspaceID || deliveryRoot(ws, t) != item.CanonicalRoot ||
		item.BaseBranch == "" || ws.BaseBranch != "" && item.BaseBranch != ws.BaseBranch {
		return errDeliveryChanged
	}
	if t.ChangeTarget != nil {
		if err := worktree.ValidateChangeTarget(ctx, ws.Root, t.ChangeTarget); err != nil {
			return errDeliveryChanged
		}
	}
	if err := worktree.CheckPRDestination(ctx, item.CanonicalRoot, ws.RepoURL); err != nil {
		return err
	}
	if item.Status != "delivered" {
		if err := e.Executions.ValidateCandidate(ctx, item); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) loadPRTarget(tx *store.Tx, task domtask.Task) (domws.Workspace, domexec.WorkspaceExecution, error) {
	ws, err := tx.Workspace(task.WorkspaceID)
	if err != nil {
		return ws, domexec.WorkspaceExecution{}, err
	}
	ws = ws.DeliveryFor(task)
	if task.PR != nil && (ws.RepoURL != task.PR.RepoURL || !ws.PRModeConfigured() || task.PR.BaseBranch != "" && ws.BaseBranch != "" && task.PR.BaseBranch != ws.BaseBranch) {
		return ws, domexec.WorkspaceExecution{}, errDeliveryChanged
	}
	if !ws.PRModeConfigured() {
		return ws, domexec.WorkspaceExecution{}, nil
	}
	item, err := deliveryExecution(tx, task)
	if err == nil && task.PR != nil && task.PR.BaseBranch != "" && task.PR.BaseBranch != item.BaseBranch {
		err = errDeliveryChanged
	}
	return ws, item, err
}

func (e *Engine) saveTaskPRState(ctx context.Context, expected domtask.Task, state domtask.TaskPRState) error {
	return e.Store.Write(context.WithoutCancel(ctx), func(tx *store.Tx) error {
		task, err := tx.Task(expected.ID)
		if err != nil {
			return err
		}
		if !samePRTask(task, expected) {
			return errDeliveryChanged
		}
		task.PR = &state
		task.UpdatedAt = domid.Now()
		return tx.SaveTask(task, task.CurrentRevision)
	})
}
