package engine

import (
	"context"
	"errors"
	"log/slog"

	"github.com/AcSunday/cocogem/internal/codehost"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/worktree"
)

// prAction describes a single reserved acceptance operation. Reconciliation
// may read the remote and finish local cleanup. It never repeats a merge.
type prAction struct {
	action, strategy                        string
	automatic, reconcile                    bool
	expectedHead, expectedBase, executionID string
}

func requestForPR(t domtask.Task, item domexec.WorkspaceExecution, opts prAction) codehost.MergeRequest {
	state := t.PR
	dir := item.Path
	if item.Status == "delivered" {
		dir = item.CanonicalRoot
	}
	return codehost.MergeRequest{
		ExpectedHeadSHA: state.HeadCommitSHA, ExpectedBaseSHA: opts.expectedBase, Automatic: opts.automatic,
		WorkDir: dir, RepoURL: state.RepoURL, BaseBranch: state.BaseBranch, HeadBranch: state.BranchName,
		Number: state.PRNumber, URL: state.PRURL, Strategy: opts.strategy, TaskID: t.ID,
	}
}

func (e *Engine) FinalizeAcceptedPR(ctx context.Context, taskID, action, mergeStrategy string) (*domtask.CompletionDelivery, error) {
	release, err := e.lockDelivery(ctx, taskID)
	if err != nil {
		return nil, err
	}
	defer release()
	return e.finalizeAcceptedPR(ctx, taskID, prAction{action: action, strategy: mergeStrategy})
}

func (e *Engine) finalizeAcceptedPR(ctx context.Context, taskID string, opts prAction) (*domtask.CompletionDelivery, error) {
	if e.Executions == nil || !domws.ValidPROnAcceptAction(opts.action) {
		return nil, errDeliveryChanged
	}
	var task domtask.Task
	var ws domws.Workspace
	var item domexec.WorkspaceExecution
	if err := e.Store.Read(ctx, func(tx *store.Tx) error {
		var err error
		if task, err = tx.Task(taskID); err != nil {
			return err
		}
		ws, item, err = e.loadPRTarget(tx, task)
		return err
	}); err != nil {
		return nil, err
	}
	if !ws.PRModeConfigured() {
		return nil, nil
	}
	delivery := &domtask.CompletionDelivery{Action: opts.action}
	if opts.executionID != "" && (item.ID != opts.executionID || task.PR == nil && opts.expectedHead != "" || task.PR != nil && task.PR.HeadCommitSHA != opts.expectedHead) {
		return nil, errDeliveryChanged
	}
	if item.ID == "" && task.PR == nil {
		return delivery, nil
	}
	if err := e.validatePRTarget(ctx, task, ws, item); err != nil {
		return delivery, err
	}
	proof := worktree.DeliveredCandidate{ExecutionID: item.ID, TaskID: task.ID, Root: item.CanonicalRoot, Head: item.BaseRevision}
	if task.PR == nil {
		if item.BranchName != "" {
			return delivery, errDeliveryChanged
		}
		cleaned, _, err := e.Executions.CleanupDeliveredPR(ctx, proof)
		delivery.WorktreeClean = cleaned
		return delivery, err
	}
	state := *task.PR
	delivery.PRNumber, delivery.PRURL, delivery.BranchName = state.PRNumber, state.PRURL, state.BranchName
	delivery.WorktreeClean, delivery.BranchDeleted = state.WorktreeCleaned, state.BranchDeleted
	fail := func(cause error) (*domtask.CompletionDelivery, error) {
		delivery.PRMergeError = cause.Error()
		state.LastError = delivery.PRMergeError
		state.UpdatedAt = domid.Now()
		return delivery, e.saveTaskPRState(ctx, task, state)
	}
	proof.Head, proof.Branch = state.HeadCommitSHA, state.BranchName
	synced := state.HeadCommitSHA != "" && state.HeadCommitSHA == state.PushedCommitSHA
	if opts.action == domws.PROnAcceptMergePR {
		if state.PRNumber == 0 || state.PRURL == "" {
			return fail(errors.New("尚未创建远端 PR，已保留本地分支"))
		}
		if !synced {
			return fail(errors.New("最新提交尚未推送，已保留本地分支"))
		}
		if item.Status != "delivered" && !opts.reconcile {
			if err := e.Executions.VerifyPRVersion(ctx, item, state.HeadCommitSHA); err != nil {
				return fail(err)
			}
		}
		provider := e.resolvePRProvider(ws)
		req := requestForPR(task, item, opts)
		var merged codehost.ChangeRequest
		if opts.reconcile || state.Status == domtask.PRStatusMerged {
			observed, err := codehost.Inspect(ctx, provider, req)
			if err != nil {
				return fail(err)
			}
			if observed.State != domtask.PRStatusMerged {
				return fail(errors.New("尚未确认远端合并，已保留本地分支"))
			}
			merged = observed.ChangeRequest
		} else {
			var err error
			var authorized func() error
			if opts.automatic {
				authorized = func() error { return e.recheckAutomaticMerge(ctx, task) }
			}
			merged, err = codehost.MergeExactIf(ctx, provider, req, authorized)
			if err != nil {
				return fail(err)
			}
		}
		state.Status, state.LastError = domtask.PRStatusMerged, ""
		state.PRNumber, state.PRURL = merged.Number, merged.URL
		delivery.PRNumber, delivery.PRURL = merged.Number, merged.URL
		delivery.PRMerged = true
		proof.Merged = true
	} else {
		if !synced || state.Status == domtask.PRStatusPushFailed || state.Status == domtask.PRStatusDraftReady {
			return delivery, nil
		}
		if !worktree.RemoteContainsDelivery(ctx, worktree.PushRequest{Root: item.CanonicalRoot, RepoURL: ws.RepoURL, Branch: proof.Branch, Head: proof.Head}) {
			return delivery, nil
		}
	}
	clean, deleted, err := e.Executions.CleanupDeliveredPR(ctx, proof)
	if err != nil {
		slog.Warn("kept local work after acceptance", "task_id", task.ID, "error", err)
	}
	state.WorktreeCleaned = state.WorktreeCleaned || clean
	state.BranchDeleted = state.BranchDeleted || deleted
	delivery.WorktreeClean, delivery.BranchDeleted = state.WorktreeCleaned, state.BranchDeleted
	state.UpdatedAt = domid.Now()
	return delivery, e.saveTaskPRState(ctx, task, state)
}
