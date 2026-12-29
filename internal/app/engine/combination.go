package engine

import (
	"slices"

	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// The authority is the intersection of the individual grants. Bind it to
// immutable inputs only: opening a PR must not invalidate a completed check.
type deliveryPart struct {
	task    domtask.Task
	authors []string
}

func (e *Engine) combinationParts(tx *store.Tx, root domtask.Task, run domexec.Run, tree []domtask.Task) (deliveryDecision, error) {
	d := deliveryDecision{category: domtask.ScopeCombination}
	stop := func(reason string) (deliveryDecision, error) { d.reason = reason; return d, nil }
	settings, err := tx.Settings()
	if err != nil {
		return d, err
	}
	if root.ParentID != "" || root.ChangeTarget != nil || run.ExecutionRef != "" || run.Input.PlanOnly || !matchesPREvaluation(run, root) || run.ThreadID != root.ThreadID || run.WorkspaceID != root.WorkspaceID || root.EvaluationStatus == "needs_revalidation" || root.ResourceWait != nil || run.Input.UserAudienceMeta().IsRestricted() || run.Input.Audience == "blind" || run.PermissionEpoch != settings.PermissionEpoch || run.EffectiveExecutionMode != domperm.ExecutionWorkspaceAutonomous || settings.ExecutionMode != domperm.ExecutionWorkspaceAutonomous {
		return stop("permission")
	}
	rev, err := tx.TaskRevision(root.ID, root.CurrentRevision)
	if err != nil {
		return d, err
	}
	for _, a := range []string{"collaborate", "run_test", "write"} {
		if !slices.Contains(rev.AllowedActions, a) {
			return stop("permission")
		}
	}
	effects, err := tx.Effects(root.ID)
	if err != nil {
		return d, err
	}
	if len(effects) != 0 {
		return stop("scope")
	}
	questions, err := tx.Questions(root.ID)
	if err != nil {
		return d, err
	}
	for _, q := range questions {
		if q.Status == "open" {
			return stop("reserved")
		}
	}
	deps, err := tx.Dependencies(root.WorkspaceID)
	if err != nil {
		return d, err
	}
	if _, err := deliveryOrder(tree, deps); err != nil {
		return stop("changed")
	}
	runs, err := tx.TaskRuns(root.ID)
	if err != nil {
		return d, err
	}
	inputs := []any{"joint-content-controls-v2", root.ID, root.EvaluationGeneration, rev.Digest, root.RootControlEpoch, questions, deliveryInstructions(run, runs, questions)}
	seen := map[string]bool{}
	d.grant.AutoAccept, d.grant.AutoPush, d.grant.AutoMerge = true, true, true
	for _, t := range tree[1:] {
		pr := t.PR
		if pr == nil || seen[pr.RepoURL] || t.WorkspaceID != root.WorkspaceID || t.RootTaskID != root.ID || t.CurrentRunID != "" || t.Status != "ready" && !(root.Status == "completed" && t.Status == "completed") {
			return stop("scope")
		}
		seen[pr.RepoURL] = true
		child, err := tx.Run(pr.RunID)
		if err != nil {
			return d, err
		}
		part, err := e.assessPart(tx, t, child, root.Status == "completed" && pr.Status == domtask.PRStatusMerged)
		if err != nil {
			return d, err
		}
		if part.reason != "" {
			return stop(part.reason)
		}
		if !part.allowed() || part.needsReview() {
			return stop("evidence")
		}
		d.grant.AutoPush = d.grant.AutoPush && part.grant.AutoPush
		d.grant.AutoMerge = d.grant.AutoMerge && part.grant.AutoMerge
		d.grant.AutoAccept = d.grant.AutoAccept && part.grant.AutoAccept
		authors, err := tx.NonIndependentPRMembers(child)
		if err != nil {
			return d, err
		}
		authors = append(authors, child.StructuredDelivery.SubmittedBy)
		steps, err := tx.TaskEvaluationSteps(child)
		if err != nil {
			return d, err
		}
		for _, s := range steps {
			if !s.ReadOnly && !isIndependentReview(s) && s.Role != "coordinator" && s.Role != "task_intake" {
				authors = append(authors, s.AgentID)
			}
		}
		d.batch = append(d.batch, deliveryPart{task: t, authors: authors})
		inputs = append(inputs, []any{t.ID, t.ParentID, t.CurrentRevision, t.EvaluationGeneration, t.ChangeTarget, pr.RunID, pr.ExecutionID, pr.BaseSHA, pr.HeadCommitSHA, pr.Assessment, pr.Verification, part.refs, part.digest, child.StructuredDelivery, domexec.RequiredReviews(steps)})
	}
	for _, dep := range deps {
		if slices.ContainsFunc(tree, func(t domtask.Task) bool { return t.ID == dep.ConsumerTaskID }) {
			inputs = append(inputs, dep)
		}
	}
	if len(d.batch) == 0 || !d.grant.AutoPush && !d.grant.AutoAccept || d.grant.AutoPush && !slices.Contains(rev.AllowedActions, "external") {
		return stop("permission")
	}
	if !d.honorLimits(root, runs, nil) {
		return stop("reserved")
	}
	d.digest = tasksvc.Digest(inputs)
	return d, nil
}

func (d deliveryDecision) permitsOrder(order []string, deps []domtask.TaskDependency) bool {
	if len(order) != len(d.batch) {
		return false
	}
	for _, p := range d.batch {
		if !slices.Contains(order, p.task.ID) {
			return false
		}
	}
	return respectsDependencies(order, deps)
}

func respectsDependencies(order []string, deps []domtask.TaskDependency) bool {
	for _, dep := range deps {
		c, p := slices.Index(order, dep.ConsumerTaskID), slices.Index(order, dep.ProducerTaskID)
		if c >= 0 && (!dep.Valid || p >= c) {
			return false
		}
	}
	return true
}

func (d deliveryDecision) isAuthor(id string) bool {
	return slices.ContainsFunc(d.batch, func(p deliveryPart) bool { return slices.Contains(p.authors, id) })
}

func (e *Engine) combinationDecision(tx *store.Tx, t domtask.Task, run domexec.Run, tree []domtask.Task) (deliveryDecision, error) {
	d, err := e.combinationParts(tx, t, run, tree)
	if err != nil || !d.allowed() {
		return d, err
	}
	stop := func(reason string) (deliveryDecision, error) { d.reason = reason; return d, nil }
	latest, err := tx.LatestTaskRun(t.ID)
	if err != nil {
		return d, err
	}
	if latest.ID != run.ID {
		return stop("changed")
	}
	if t.CurrentRunID != "" || run.Status != "succeeded" || run.Delivery == nil || len(run.Delivery.ArtifactRefs) != 0 {
		return stop("scope")
	}
	d.refs = tasksvc.DeliveredRefs(run)
	if len(d.refs) == 0 {
		return stop("evidence")
	}
	if a := t.Automation; a != nil && a.Phase == domtask.AutomationReview && a.RunID == run.ID && a.GrantDigest != d.digest {
		return stop("permission")
	}
	steps, err := tx.TaskEvaluationSteps(run)
	if err != nil {
		return d, err
	}
	rev, err := tx.TaskRevision(t.ID, t.CurrentRevision)
	if err != nil {
		return d, err
	}
	deps, err := tx.Dependencies(t.WorkspaceID)
	if err != nil {
		return d, err
	}
	if !d.honorLimits(t, nil, steps) {
		return stop("reserved")
	}
	for _, s := range domexec.RequiredReviews(steps) {
		if !s.ReportedApproval() || s.AudienceMeta().IsRestricted() || d.isAuthor(s.AgentID) {
			return stop("evidence")
		}
		if reason := d.assessRisk(s.ReviewEvidence.Risk, rev, "combination"); reason != "" {
			return stop(reason)
		}
		check := s.ReviewEvidence.Combination
		if check == nil || check.AttemptID != s.ReviewEvidence.AttemptID || check.Snapshot != d.digest || len(check.Checks) != len(d.batch) || !d.permitsOrder(check.Order, deps) || d.order != nil && !slices.Equal(d.order, check.Order) {
			return stop("joint_check")
		}
		d.order = check.Order
	}
	if d.order == nil {
		if a := t.Automation; a != nil && a.RunID == run.ID && a.ReviewAttempted {
			return stop("joint_check")
		}
		b, err := tx.BudgetAccount(t.BudgetAccountID)
		if err != nil {
			return d, err
		}
		if !b.HasContinuationCapacity() {
			return stop("review_unavailable")
		}
		d.jointReview = true
	}
	return d, nil
}
