package engine

import (
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"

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
}

func (d deliveryDecision) allowed() bool { return d.category != "" && d.digest != "" && d.reason == "" }
func (d deliveryDecision) acceptance() bool {
	return d.category == domtask.ScopeReport || d.grant.AutoAccept
}
func (d deliveryDecision) matches(t domtask.Task) bool {
	return d.allowed() && t.Automation != nil && t.Automation.Category == d.category && t.Automation.GrantDigest == d.digest
}

// User instructions may restrict an existing grant. Text can never create
// permission. Custom or conditional criteria require their own human decision.
var reservedAction = regexp.MustCompile(`(?is)` +
	`(不要|不用|不能|不许|禁止|不得|不准|别|暂不|先不|无需|仅|只|跳过|等我|未经|手动|人工|让我|保留|避免|先给|先看).{0,28}` +
	`(推送|提交|上传|\bpr\b|合并|验收|操作|发布|上线|改动|修改|执行|审阅|确认|审核|检查|预览|方案|草稿|本地)` +
	`|人工|手动|需我|等我|待我|我来|我验收|我确认|由我|我自己|不要自动|先给我看|先别动` +
	`|\b(don't|do not|never|no|without|ask me|only|wait|manual|hold|skip|avoid|draft)\b.{0,45}` +
	`(ship|push|commit|submit|publish|approve|accept|merge|draft|change|review|pr\b|release|my permission|confirmation|action|local)` +
	`|local only|draft only|manual approval|review first|wait for me|i('ll| will) (approve|merge|review)`)
var reservedResearch = regexp.MustCompile(`(?i)投稿|对外|公开发布|更改假设|修改假设|剔除样本|排除样本|删除样本|改变口径|变更口径|署名|外发|\b(publish|submit to|exclude samples|change (?:the )?hypothesis|authorship)\b`)

func defaultObjective(rev domtask.TaskRevision) bool {
	if len(rev.Acceptance) != 1 || len(rev.ConstraintRefs) != 0 || strings.TrimSpace(rev.Goal) == "" {
		return false
	}
	c := rev.Acceptance[0]
	return c.Required && c.Kind == "outcome" && c.CriterionID == "outcome" && c.Statement == strings.TrimSpace(rev.Goal) && c.ApplicableWhen == "" &&
		c.EvaluationPolicy == "all_required" && slices.Equal(c.EvidenceRequirements, []string{"exact_candidate", "current_inputs"})
}

// Read-only decision used at settlement, before each external operation and
// again inside the acceptance transaction. Stale or incomplete inputs never
// fall back to a workspace-wide push switch.
func (e *Engine) decideDelivery(tx *store.Tx, t domtask.Task, run domexec.Run) (deliveryDecision, error) {
	var d deliveryDecision
	manual := func(reason string) (deliveryDecision, error) { d.reason = reason; return d, nil }
	if t.ParentID != "" || t.CurrentRunID != "" || t.EvaluationStatus == "needs_revalidation" || t.ResourceWait != nil ||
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
		if t.ChangeTarget == nil || !t.ChangeTarget.Git || pr.Assessment == nil || pr.Assessment.Category == "" || pr.Assessment.Reason != "" {
			return manual("scope")
		}
		d.category = pr.Assessment.Category
		grant, ok := policy.Grant(pr.RepoURL, pr.BaseBranch, pr.Assessment)
		if !ok {
			return manual("permission")
		}
		d.grant = grant
		d.digest = tasksvc.Digest([]any{grant, settings.PermissionEpoch, settings.EffectivePRDeliveryPolicy().MergeStrategy})
	} else if t.ChangeTarget == nil && reportTask(run) && policy.ReportsEnabled() {
		d.category = domtask.ScopeReport
		d.digest = tasksvc.Digest([]any{domtask.ScopeReport, settings.PermissionEpoch, true})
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
	if len(tree) != 1 {
		return manual("scope")
	}
	open, err := tx.OpenQuestionsForTask(t.ID)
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
	if len(open) != 0 || len(effects) != 0 {
		return manual("scope")
	}
	rev, err := tx.TaskRevision(t.ID, t.CurrentRevision)
	if err != nil {
		return d, err
	}
	if !defaultObjective(rev) {
		return manual("criteria")
	}
	runs, err := tx.TaskRuns(t.ID)
	if err != nil {
		return d, err
	}
	if len(runs) == 0 || runs[len(runs)-1].ID != run.ID {
		return manual("changed")
	}
	for _, r := range runs {
		if !matchesPREvaluation(r, t) {
			continue
		}
		if r.Input.PlanOnly || r.Input.UserAudienceMeta().IsRestricted() || r.Input.Audience == "blind" || reservedAction.MatchString(r.Input.Message) {
			return manual("reserved")
		}
		if d.category == domtask.ScopeReport && reservedResearch.MatchString(r.Input.Message) {
			return manual("reserved")
		}
	}
	if reservedAction.MatchString(rev.Goal) || reservedAction.MatchString(strings.Join(rev.NonGoals, " ")) {
		return manual("reserved")
	}
	if d.category == domtask.ScopeReport {
		if reservedResearch.MatchString(rev.Goal) || !slices.Contains(rev.AllowedActions, "publish_artifact") {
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
		}
		return d, nil
	}
	pr := t.PR
	if !slices.Contains(rev.AllowedActions, "write") || !slices.Contains(rev.AllowedActions, "run_test") ||
		(d.grant.AutoPush || d.grant.AutoMerge) && !slices.Contains(rev.AllowedActions, "external") {
		return manual("permission")
	}
	if !e.canSnapshotPR(run) || !reflect.DeepEqual(t.ChangeTarget, run.ChangeTarget) || t.ChangeTarget.RepoURL != pr.RepoURL || t.ChangeTarget.BaseBranch != pr.BaseBranch ||
		pr.RunID != run.ID || pr.TaskRevision != t.CurrentRevision || pr.ExecutionID != run.ExecutionRef || pr.BaseSHA == "" || pr.HeadCommitSHA == "" || pr.CommitCount != 1 ||
		pr.Status == domtask.PRStatusMerged || pr.Status == domtask.PRStatusClosed || pr.WorktreeCleaned {
		return manual("changed")
	}
	if run.StructuredDelivery == nil || run.StructuredDelivery.SubmittedBy == "" || domexec.ValidateStructuredDelivery(*run.StructuredDelivery) != nil ||
		len(run.StructuredDelivery.Risks) > 0 || pr.Draft == nil || len(pr.Draft.Risks) > 0 || len(pr.Draft.HygieneHints) > 0 || pr.Draft.FallbackUsed || pr.Draft.UserEdited {
		return manual("scope")
	}
	d.refs = tasksvc.DeliveredRefs(run)
	if len(d.refs) == 0 || len(run.Delivery.ArtifactRefs) != 0 {
		return manual("scope")
	}
	if pr.Verification == nil || pr.Verification.VerifiedHeadSHA != pr.HeadCommitSHA || pr.Verification.TreeOID == "" ||
		!pr.Verification.IndependentTestsPassed || len(pr.Verification.ReviewerIDs) == 0 {
		return manual("evidence")
	}
	facts, err := collectRunPRFacts(tx, run, pr.Verification.TreeOID)
	if err != nil {
		return d, err
	}
	if ok, err := changeTestProof(tx, run, pr, facts); err != nil {
		return d, err
	} else if !ok {
		return manual("evidence")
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
	if t.Status != "ready" || t.ParentID != "" || t.CurrentRunID != "" || !matchesPREvaluation(run, t) {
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
		a.Phase = domtask.AutomationInspect
		if d.review.ID != "" {
			a.Phase = domtask.AutomationReview
		}
	}
	t.Automation = a
	t.UpdatedAt = domid.Now()
	return a.Pending(), tx.SaveTask(t, t.CurrentRevision)
}
