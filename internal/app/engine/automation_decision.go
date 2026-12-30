package engine

import (
	"errors"
	"fmt"
	"reflect"
	"slices"

	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

type deliveryDecision struct {
	category, digest, reason string
	grant                    domws.RepositoryGrant
	refs                     []string
	review                   domconv.ArtifactRef
	checkPR                  bool
	batch                    []deliveryPart
	order                    []string
	jointReview              bool
}

func (d deliveryDecision) allowed() bool     { return d.category != "" && d.digest != "" && d.reason == "" }
func (d deliveryDecision) needsReview() bool { return d.jointReview || d.checkPR || d.review.ID != "" }
func (d deliveryDecision) acceptance() bool {
	return d.category == domtask.ScopeReport || d.grant.AutoAccept
}
func (d deliveryDecision) matches(t domtask.Task) bool {
	return d.allowed() && t.Automation != nil && t.Automation.Category == d.category && t.Automation.GrantDigest == d.digest && slices.Equal(t.Automation.Order, d.order)
}

// Read-only decision used at settlement, before each external operation and
// again inside the acceptance transaction. Stale or incomplete inputs never
// fall back to a workspace-wide push switch.
func (e *Engine) decideDelivery(tx *store.Tx, t domtask.Task, run domexec.Run) (deliveryDecision, error) {
	if t.ParentID == "" && t.PR == nil {
		tree, err := tx.TaskTree(t.ID)
		if err != nil {
			return deliveryDecision{}, err
		}
		if len(tree) > 1 {
			return e.combinationDecision(tx, t, run, tree)
		}
	}
	return e.assessPart(tx, t, run, false)
}

func (e *Engine) assessPart(tx *store.Tx, t domtask.Task, run domexec.Run, confirmed bool) (deliveryDecision, error) {
	var d deliveryDecision
	manual := func(reason string) (deliveryDecision, error) { d.reason = reason; return d, nil }
	if t.CurrentRunID != "" || t.EvaluationStatus == "needs_revalidation" || t.ResourceWait != nil ||
		!matchesPREvaluation(run, t) || run.ThreadID != t.ThreadID || run.WorkspaceID != t.WorkspaceID || run.Input.PlanOnly ||
		run.Status != "succeeded" || run.Delivery == nil || run.Input.UserAudienceMeta().IsRestricted() || run.Input.Audience == "blind" {
		return manual("scope")
	}
	settings, err := tx.Settings()
	if err != nil {
		return d, err
	}
	policy := settings.DeliveryAutomation
	if t.PR != nil {
		pr := t.PR
		if t.ChangeTarget == nil || !t.ChangeTarget.Git || pr.Assessment == nil || t.EvaluationGeneration <= 0 {
			return manual("scope")
		}
		d.category = pr.Assessment.Category
		if d.category != domtask.ScopeVerified || pr.Assessment.Reason != "" {
			d.category = "independent_review"
			return manual("scope")
		}
		grant, ok := policy.Grant(pr.RepoURL, pr.BaseBranch, pr.Assessment)
		if ok {
			d.grant = grant
			d.digest = grantDigest(grant, settings)
		} else if run.InitialDelivery() && pr.Verification != nil && len(pr.Verification.ReviewerIDs) == 0 {
			d.digest = internalQADigest(pr, settings)
			if d.digest == "" {
				return manual("permission")
			}
		} else {
			return manual("permission")
		}
	} else if t.ChangeTarget == nil && reportTask(run) && policy.ReportsEnabled() {
		d.category = domtask.ScopeReport
		d.digest = reportGrantDigest(settings)
	} else {
		return d, nil
	}
	if run.PermissionEpoch != settings.PermissionEpoch || settings.ExecutionMode != domperm.ExecutionWorkspaceAutonomous ||
		run.EffectiveExecutionMode != domperm.ExecutionWorkspaceAutonomous {
		return manual("permission")
	}
	tree, err := tx.TaskTree(t.ID)
	if err != nil {
		return d, err
	}
	// Authorization can narrow while QA runs. An internal-only handoff
	// cannot inherit a grant added or expanded after it was queued.
	if a := t.Automation; run.AutomaticContinuation && a != nil && a.Phase == domtask.AutomationReview && a.RunID == run.ID &&
		(a.GrantDigest != d.digest || a.Category != d.category) {
		return manual("permission")
	}
	if len(tree) != 1 && t.ParentID == "" {
		return manual("scope")
	}
	questions, err := tx.Questions(t.ID)
	if err != nil {
		return d, err
	}
	effects, err := tx.Effects(t.ID)
	if err != nil {
		return d, err
	}
	// Finish records the candidate itself, before any external integration.
	// This one receipt is expected and must describe this exact worktree.
	if t.PR != nil && run.ExecutionRef != "" {
		item, err := tx.Execution(run.ExecutionRef)
		if err != nil {
			return d, err
		}
		if len(effects) == 1 && effects[0].IdempotencyKey == "execution:"+item.ID && effects[0].Status == "applied" && effects[0].AfterDigest == item.TreeDigest && item.TaskID == t.ID && item.PRMode {
			effects = nil
		} else if item.Status != "active" {
			return manual("scope")
		}
	}
	if len(effects) != 0 {
		return manual("scope")
	}
	rev, err := tx.TaskRevision(t.ID, t.CurrentRevision)
	if err != nil {
		return d, err
	}
	if len(rev.Acceptance) == 0 {
		return manual("criteria")
	}
	runs, err := tx.TaskRuns(t.ID)
	if err != nil {
		return d, err
	}
	if len(runs) == 0 || runs[len(runs)-1].ID != run.ID {
		return manual("changed")
	}

	for _, q := range questions {
		if q.Status == "open" {
			return manual("scope")
		}
	}
	steps, err := tx.TaskEvaluationSteps(run)
	if err != nil {
		return d, err
	}
	if !d.honorLimits(t, runs, steps) {
		return manual("reserved")
	}
	focus := reviewFocusDigest(run, deliveryInstructions(run, runs, questions)...)
	reviews := domexec.RequiredReviews(steps)
	if d.category == domtask.ScopeReport {
		if !slices.Contains(rev.AllowedActions, "publish_artifact") {
			return manual("reserved")
		}
		ref, verified, err := reportEvidence(tx, run, true)
		if err != nil {
			return d, err
		}
		if ref.ID == "" {
			return manual("evidence")
		}
		d.refs = []string{fmt.Sprintf("artifact:%s@v%d", ref.ID, ref.Version)}
		if !verified {
			d.review = ref
		} else {
			if len(reviews) == 0 {
				return manual("evidence")
			}
			for _, step := range reviews {
				if !step.ReportedApproval() || step.ReviewEvidence.FocusDigest != focus {
					return manual("evidence")
				}
				if reason := d.assessRisk(step.ReviewEvidence.Risk, rev, "internal_report"); reason != "" {
					return manual(reason)
				}
			}
		}
		return d, nil
	}
	pr := t.PR
	if !slices.Contains(rev.AllowedActions, "write") || !slices.Contains(rev.AllowedActions, "run_test") ||
		(d.grant.AutoPush || d.grant.AutoMerge) && !slices.Contains(rev.AllowedActions, "external") {
		return manual("permission")
	}
	if !e.canSnapshotPR(run) || !reflect.DeepEqual(t.ChangeTarget, run.ChangeTarget) || t.ChangeTarget.RepoURL != pr.RepoURL || t.ChangeTarget.BaseBranch != pr.BaseBranch ||
		pr.RunID != run.ID || pr.TaskRevision != t.CurrentRevision || pr.ExecutionID != run.ExecutionRef || pr.BaseSHA == "" || pr.HeadCommitSHA == "" || pr.CommitCount < 1 ||
		pr.Status == domtask.PRStatusClosed || !confirmed && (pr.Status == domtask.PRStatusMerged || pr.WorktreeCleaned) {
		return manual("changed")
	}
	if run.StructuredDelivery == nil || run.StructuredDelivery.SubmittedBy == "" || domexec.ValidateStructuredDelivery(*run.StructuredDelivery) != nil ||
		pr.Draft == nil || len(pr.Draft.HygieneHints) > 0 || pr.Draft.FallbackUsed || pr.Draft.UserEdited {
		return manual("scope")
	}
	d.refs = tasksvc.DeliveredRefs(run)
	if len(d.refs) == 0 || len(run.Delivery.ArtifactRefs) != 0 {
		return manual("scope")
	}
	if pr.Verification == nil || pr.Verification.TreeOID == "" {
		return manual("evidence")
	}
	author := run.StructuredDelivery
	if reason := d.assessRisk(author.Risk, rev, "change", "defect"); reason != "" {
		return manual(reason)
	}
	if !slices.Equal(author.Risks, pr.Draft.Risks) {
		return manual("risk")
	}
	if author.AssessedTree != pr.Verification.TreeOID {
		return manual("changed")
	}
	facts, err := collectRunPRFacts(tx, run, pr.Verification.TreeOID)
	if err != nil {
		return d, err
	}
	defect := author.Risk.Verification == "defect"
	for _, prevRun := range runs {
		if matchesPREvaluation(prevRun, t) && prevRun.StructuredDelivery != nil && prevRun.StructuredDelivery.Risk != nil && prevRun.StructuredDelivery.Risk.Verification == "defect" {
			defect = true
		}
	}
	missing := !facts.Approved || pr.Verification.VerifiedHeadSHA != pr.HeadCommitSHA || !pr.Verification.IndependentTestsPassed || len(pr.Verification.ReviewerIDs) == 0
	for _, step := range reviews {
		if !step.ReportedApproval() {
			missing = true
			continue
		}
		if step.ReviewEvidence.FocusDigest != focus {
			return manual("changed")
		}
		risk := step.ReviewEvidence.Risk
		switch reason := d.assessRisk(risk, rev, "change", "defect"); reason {
		case "evidence", "criteria":
			missing = true
		case "":
			defect = defect || risk.Verification == "defect"
		default:
			return manual(reason)
		}
	}
	if !missing {
		ids, err := verifiedCheckSources(tx, run, pr, facts, defect)
		if err != nil {
			return d, err
		}
		missing = len(ids) == 0
	}
	if missing {
		if run.InitialDelivery() && !facts.Rejected && slices.Contains(rev.AllowedActions, "collaborate") && pr.PushedCommitSHA == "" && pr.Status == domtask.PRStatusDraftReady {
			budget, err := tx.BudgetAccount(t.BudgetAccountID)
			if err != nil {
				return d, err
			}
			if !budget.HasContinuationCapacity() {
				return manual("review_unavailable")
			}
			d.checkPR = true
			return d, nil
		}
		return manual("evidence")
	}
	if !d.grant.AutoPush && !d.grant.AutoAccept {
		return manual("permission")
	}
	return d, nil
}

func (e *Engine) scheduleDelivery(tx *store.Tx, run domexec.Run) (bool, error) {
	if run.TaskID == "" {
		return false, nil
	}
	t, err := tx.Task(run.TaskID)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if t.Status != "ready" || t.CurrentRunID != "" || !matchesPREvaluation(run, t) {
		return false, nil
	}
	if run.Status != "succeeded" || run.Delivery == nil {
		if t.Automation != nil && t.Automation.Pending() {
			t.Automation = nil
			if err := tx.SaveTask(t, t.CurrentRevision); err != nil {
				return false, err
			}
		}
		return false, nil
	}
	if t.Automation != nil && t.Automation.RunID == run.ID && t.Automation.Phase != domtask.AutomationReview {
		return t.Automation.Pending(), nil
	}
	d, err := e.decideDelivery(tx, t, run)
	if err != nil {
		// A withdrawn source cannot make an otherwise valid reply disappear
		// or leave its producer active. Stop only unattended delivery.
		if !errors.Is(err, store.ErrNotFound) {
			return false, err
		}
		d.reason = "evidence"
	}
	// A child may obtain missing evidence, but cannot publish on its own.
	if t.ParentID != "" && !d.checkPR {
		d = deliveryDecision{}
	}
	if d.category == "" {
		if t.Automation == nil {
			return false, nil
		}
		t.Automation = nil
		return false, tx.SaveTask(t, t.CurrentRevision)
	}
	a := &domtask.DeliveryAutomation{RunID: run.ID, Category: d.category, Phase: domtask.AutomationManual, Reason: d.reason}
	if d.allowed() {
		a.GrantDigest = d.digest
		a.Order = d.order
		a.Phase = domtask.AutomationInspect
		if d.needsReview() {
			a.Phase = domtask.AutomationReview
		} else if d.acceptance() && t.ID == t.RootTaskID {
			t.AutoAcceptanceScheduled = true
		}
	}
	t.Automation = a
	t.UpdatedAt = domid.Now()
	return a.Pending(), tx.SaveTask(t, t.CurrentRevision)
}
