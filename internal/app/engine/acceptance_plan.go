package engine

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

type acceptancePlan struct {
	decision domtask.CompletionDelivery
	settings domws.Settings
	targets  map[string]domexec.WorkspaceExecution
	tree     []domtask.Task
}

// Keep dependencies before their consumers, using creation order when
// independent. If a dependency is stale or cyclic, do not start any writes.
func deliveryOrder(tasks []domtask.Task, deps []domtask.TaskDependency) ([]domtask.Task, error) {
	rows := slices.Clone(tasks)
	slices.SortFunc(rows, func(a, b domtask.Task) int {
		return cmp.Or(cmp.Compare(a.CreatedAt, b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	pending := map[string]bool{}
	for _, t := range rows {
		pending[t.ID] = true
	}
	depends := map[string][]string{}
	for _, d := range deps {
		if !pending[d.ConsumerTaskID] {
			continue
		}
		if !d.Valid {
			return nil, errDeliveryChanged
		}
		if pending[d.ProducerTaskID] {
			depends[d.ConsumerTaskID] = append(depends[d.ConsumerTaskID], d.ProducerTaskID)
		}
	}
	var ordered []domtask.Task
	for len(pending) > 0 {
		before := len(pending)
		for _, t := range rows {
			if !pending[t.ID] || slices.ContainsFunc(depends[t.ID], func(id string) bool { return pending[id] }) {
				continue
			}
			ordered = append(ordered, t)
			delete(pending, t.ID)
		}
		if before == len(pending) {
			return nil, errDeliveryChanged
		}
	}
	return ordered, nil
}

// Independent services may be dispatched in any order. The order checked
// against mixed versions is binding for both the initial attempt and retries.
func acceptanceOrder(items []domtask.Task, deps []domtask.TaskDependency, automatic bool) ([]domtask.Task, error) {
	order, err := deliveryOrder(items, deps)
	if err != nil || !automatic || len(items) < 2 {
		return order, err
	}
	a := items[0].Automation
	if a == nil || a.Category != domtask.ScopeCombination || len(a.Order) != len(items)-1 || !respectsDependencies(a.Order, deps) {
		return nil, errDeliveryChanged
	}
	byID := make(map[string]domtask.Task, len(a.Order))
	for _, t := range items[1:] {
		byID[t.ID] = t
	}
	order[0] = items[0]
	for i, id := range a.Order {
		t, ok := byID[id]
		if !ok {
			return nil, errDeliveryChanged
		}
		order[i+1] = t
		delete(byID, id)
	}
	return order, nil
}

func (e *Engine) planAcceptance(tx *store.Tx, id, action string, automatic bool) (acceptancePlan, error) {
	var plan acceptancePlan
	items, err := tx.TaskTree(id)
	if err != nil {
		return plan, err
	}
	if len(items) == 0 {
		return plan, store.ErrNotFound
	}
	if automatic && items[0].ParentID != "" {
		return plan, errDeliveryChanged
	}
	ws, err := tx.Workspace(items[0].WorkspaceID)
	if err != nil {
		return plan, err
	}
	settings, err := tx.Settings()
	if err != nil {
		return plan, err
	}
	plan.tree, plan.settings, plan.targets = items, settings, map[string]domexec.WorkspaceExecution{}
	plan.decision = domtask.CompletionDelivery{Version: tasksvc.DeliveryVersion(items), Automatic: automatic}
	deps, err := tx.Dependencies(ws.ID)
	if err != nil {
		return plan, err
	}
	order, err := acceptanceOrder(items, deps, automatic)
	if err != nil {
		return plan, err
	}
	// A completed or canceled child already has its own terminal state.
	for _, t := range order {
		if t.ID != id && (t.Status == "completed" || t.Status == "canceled") {
			continue
		}
		if t.CurrentRunID != "" || t.Status == "canceled" || t.Status == "paused" || t.Status == "waiting" || t.Status == "active" || t.Status == "completed" || t.EvaluationStatus == "needs_revalidation" {
			return plan, errDeliveryChanged
		}
		dest := ws.DeliveryFor(t)
		base := domtask.DeliveryTarget{TaskID: t.ID, TaskRevision: t.CurrentRevision, EvaluationGeneration: t.EvaluationGeneration, Status: domtask.DeliveryPending}
		if t.PR != nil && !dest.PRModeConfigured() {
			return plan, errDeliveryChanged
		}
		if dest.PRModeConfigured() {
			_, item, err := e.loadPRTarget(tx, t)
			if err != nil {
				return plan, err
			}
			if item.ID == "" {
				if t.PR != nil {
					return plan, errDeliveryChanged
				}
				continue
			}
			if item.Status != "completed" && item.Status != "delivered" {
				return plan, errDeliveryChanged
			}
			policy, err := domws.ResolvePRDeliveryPolicy(settings.EffectivePRDeliveryPolicy(), dest.PRDeliveryOverride)
			if err != nil {
				return plan, err
			}
			base.ExecutionID, base.Version, base.BaseSHA = item.ID, item.TreeDigest, item.BaseRevision
			base.Action, base.MergeStrategy = policy.OnAcceptAction, policy.MergeStrategy
			if action != "" {
				base.Action = action
			}
			if pr := t.PR; pr != nil {
				base.HeadSHA, base.PRNumber, base.PRURL, base.BranchName = pr.HeadCommitSHA, pr.PRNumber, pr.PRURL, pr.BranchName
				if base.Action == domws.PROnAcceptMergePR && len(items) > 1 && (pr.PRNumber == 0 || pr.HeadCommitSHA == "" || pr.HeadCommitSHA != pr.PushedCommitSHA) {
					return plan, fmt.Errorf("%w: 仍有子任务尚未推送最新版本", domid.ErrConflict)
				}
			} else {
				if item.BranchName != "" || item.LastCommittedOID != "" {
					return plan, errDeliveryChanged
				}
				base.Action = domws.PROnAcceptMarkCompleteOnly
			}
			plan.decision.Targets = append(plan.decision.Targets, base)
			plan.targets[item.ID] = item
			continue
		}
		if t.ThreadID == "" || !settings.EffectiveAutoApplyOnAccept() {
			continue
		}
		candidates, err := tx.ThreadExecutions(t.ThreadID)
		if err != nil {
			return plan, err
		}
		for _, item := range candidates {
			if item.Kind == "verify_dir" || item.TaskID != t.ID || item.WorkspaceID != t.WorkspaceID || item.Status == "applied" || item.Status == "delivered" || item.Status == "discarded" || item.Status == "failed" {
				continue
			}
			if automatic || item.PRMode || item.Status != "completed" || item.CanonicalRoot == "" || item.TreeDigest == "" || t.ChangeTarget != nil && t.ChangeTarget.Root != item.CanonicalRoot {
				return plan, errDeliveryChanged
			}
			base.Action, base.ExecutionID, base.Version = domtask.DeliveryApply, item.ID, item.TreeDigest
			base.Commit = settings.EffectiveAutoCommitOnAccept() && item.Kind == "git_worktree"
			plan.decision.Targets = append(plan.decision.Targets, base)
			plan.targets[item.ID] = item
		}
	}
	plan.decision.Pending = len(plan.decision.Targets) > 0
	return plan, nil
}

func (e *Engine) checkDeliveryFiles(ctx context.Context, p acceptancePlan) error {
	byID := map[string]domtask.Task{}
	for _, t := range p.tree {
		byID[t.ID] = t
	}
	for _, target := range p.decision.Targets {
		if e.Executions == nil {
			return errDeliveryChanged
		}
		if target.Action == domtask.DeliveryApply {
			if _, err := e.Executions.CheckLocalDelivery(ctx, target.ExecutionID, target.TaskID, target.Version); err != nil {
				return err
			}
			continue
		}
		item, t := p.targets[target.ExecutionID], byID[target.TaskID]
		var ws domws.Workspace
		if err := e.Store.Read(ctx, func(tx *store.Tx) error { var err error; ws, err = tx.Workspace(t.WorkspaceID); return err }); err != nil {
			return err
		}
		if err := e.validatePRTarget(ctx, t, ws.DeliveryFor(t), item); err != nil {
			return err
		}
		if item.Status == "delivered" {
			continue
		}
		if target.HeadSHA != "" {
			if err := e.Executions.VerifyPRVersion(ctx, item, target.HeadSHA); err != nil {
				return err
			}
		} else {
			tree, err := e.Executions.CandidateTreeOID(ctx, item.ID)
			if err != nil {
				return err
			}
			base, err := e.Executions.CommitTreeOID(ctx, item.ID, item.BaseRevision)
			if err != nil || tree != base {
				return fmt.Errorf("%w: 存在尚未纳入交付的改动", domid.ErrConflict)
			}
		}
	}
	return nil
}
