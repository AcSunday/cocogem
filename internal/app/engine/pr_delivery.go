package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"strings"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/codehost"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"

	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/tool/registry"
	"github.com/AcSunday/cocogem/internal/worktree"
)

type deliveryToolInput struct {
	Risk           *domexec.DeliveryRisk `json:"risk,omitempty"`
	CommitSubject  string                `json:"commit_subject"`
	SummaryBullets []string              `json:"summary_bullets"`
	Risks          []string              `json:"risks,omitempty"`
}

// deliveryTools mounts the strictly validated submit_delivery tool ONLY when
// the run targets a PR-mode repository and the current step is a writable code
// task step (never in taskless chats, local-only projects, PlanOnly, or QA/review).
func deliveryTools(run domexec.Run, step domexec.Step) []contract.Tool {
	if !run.Workspace.PRModeConfigured() || run.TaskID == "" || !run.WriteBranch || step.ReadOnly || isIndependentReview(step) || (run.AutomaticContinuation && run.ContinuedFromRun != "" && run.StructuredDelivery != nil) {
		return nil
	}
	return []contract.Tool{{
		Name:        "submit_delivery",
		Description: "Record the strictly validated structured Commit subject and PR summary for this PR-mode task before handing off to QA/review or finishing. Write only net changes vs base and why (never debug logs or prior rework chatter). Hard limits are enforced by the host: commit_subject is single-line <= 72 chars (Conventional Commits), summary_bullets has 1-5 single-line items <= 120 chars each, optional risks has 0-3 single-line items <= 120 chars each.",
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"risk": riskSchema(),
				"commit_subject": map[string]any{
					"type":        "string",
					"minLength":   1,
					"maxLength":   domexec.MaxCommitSubjectChars,
					"description": "Single-line Conventional Commits subject without newlines (<= 72 chars, e.g. 'feat(workflow): add lazy task branch').",
				},
				"summary_bullets": map[string]any{
					"type":     "array",
					"minItems": domexec.MinSummaryBullets,
					"maxItems": domexec.MaxSummaryBullets,
					"items": map[string]any{
						"type":      "string",
						"minLength": 1,
						"maxLength": domexec.MaxSummaryBulletChars,
					},
					"description": "1 to 5 single-line bullets (<= 120 chars each) summarizing net changes relative to base and why.",
				},
				"risks": map[string]any{
					"type":     "array",
					"minItems": 0,
					"maxItems": domexec.MaxRiskBullets,
					"items": map[string]any{
						"type":      "string",
						"minLength": 1,
						"maxLength": domexec.MaxRiskBulletChars,
					},
					"description": "Optional 0 to 3 single-line bullets (<= 120 chars each) noting edge-case risks or review focus areas.",
				},
			},
			"required":             []string{"commit_subject", "summary_bullets"},
			"additionalProperties": false,
		},
	}}
}

// submitDelivery validates and persists the structured commit & PR summary on
// the active Run. Invalid inputs return an explicit self-correctable error
// with exact lengths/counts and are never silently truncated.
func (e *Engine) submitDelivery(ctx context.Context, run domexec.Run, sender domexec.Step, raw json.RawMessage) (string, error) {
	if !run.Workspace.PRModeConfigured() || run.TaskID == "" || !run.WriteBranch || sender.ReadOnly || isIndependentReview(sender) || (run.AutomaticContinuation && run.ContinuedFromRun != "" && run.StructuredDelivery != nil) {
		return "", errors.New("submit_delivery is only available in writable PR-mode task steps")
	}
	var in deliveryToolInput
	if err := registry.Decode(raw, &in); err != nil {
		return "", err
	}
	candidate := domexec.StructuredDelivery{
		Risk:           in.Risk,
		CommitSubject:  in.CommitSubject,
		SummaryBullets: in.SummaryBullets,
		Risks:          in.Risks,
		SubmittedBy:    sender.AgentID,
		StepID:         sender.ID,
		SubmittedAt:    domid.Now(),
	}
	if err := domexec.ValidateStructuredDelivery(candidate); err != nil {
		return "", err
	}
	if candidate.Risk != nil {
		candidate.AssessedTree = e.prCandidateVersion(ctx, run).treeOID
	}
	// Trim outer whitespace only after hard validation passed.
	candidate.CommitSubject = strings.TrimSpace(candidate.CommitSubject)
	cleanedBullets := make([]string, len(candidate.SummaryBullets))
	for i, b := range candidate.SummaryBullets {
		cleanedBullets[i] = strings.TrimSpace(b)
	}
	candidate.SummaryBullets = cleanedBullets
	if len(candidate.Risks) > 0 {
		cleanedRisks := make([]string, len(candidate.Risks))
		for i, r := range candidate.Risks {
			cleanedRisks[i] = strings.TrimSpace(r)
		}
		candidate.Risks = cleanedRisks
	}

	if err := e.Store.Write(ctx, func(tx *store.Tx) error {
		current, err := tx.Run(run.ID)
		if err != nil {
			return err
		}
		if current.AutomaticContinuation && current.ContinuedFromRun != "" && current.StructuredDelivery != nil {
			return errors.New("verification continuation cannot replace submitted delivery")
		}
		if current.Status != "running" {
			return errors.New("run is no longer active")
		}
		if prev := current.StructuredDelivery; prev != nil && prev.Risk != nil && prev.Risk.Limit != "policy" {
			if candidate.Risk == nil || candidate.Risk.Limit != prev.Risk.Limit && candidate.Risk.Limit != "manual" {
				return errors.New("keep the previously recorded delivery limit or narrow it to manual")
			}
		}
		current.StructuredDelivery = &candidate
		if err := tx.SaveRun(current); err != nil {
			return err
		}
		return tx.AppendEvent(run.ID, sender.ID, sender.AgentID, "delivery_submitted", candidate)
	}); err != nil {
		return "", err
	}
	e.ensureCodeExpansionBaseline(ctx, run, sender)
	encoded, err := json.Marshal(map[string]any{
		"accepted":        true,
		"commit_subject":  candidate.CommitSubject,
		"summary_bullets": candidate.SummaryBullets,
		"risks":           candidate.Risks,
	})
	return string(encoded), err
}

func (e *Engine) resolvePRProvider(ws domws.Workspace) codehost.ChangeRequestProvider {
	if e.PRProviderFactory != nil {
		if custom := e.PRProviderFactory(ws); custom != nil {
			return custom
		}
	}
	return codehost.Resolve(ws.RepoURL, ws.PRProvider, ws.PRCustomCommand)
}

func fallbackCommitSubject(task domtask.Task, revision domtask.TaskRevision) string {
	subject := strings.TrimSpace(task.Title)
	if subject == "" {
		subject = strings.TrimSpace(revision.Goal)
	}
	if nl := strings.IndexAny(subject, "\r\n"); nl >= 0 {
		subject = strings.TrimSpace(subject[:nl])
	}
	if runes := []rune(subject); len(runes) > domexec.MaxCommitSubjectChars {
		subject = strings.TrimSpace(string(runes[:domexec.MaxCommitSubjectChars]))
	}
	if subject == "" {
		shortID := task.ID
		if len(shortID) > 8 {
			shortID = shortID[:8]
		}
		subject = "chore: apply task " + shortID + " changes"
	}
	return subject
}

// AssembleCommitMessage builds the formal Git commit message from either the
// validated StructuredDelivery or the pure-objective fallback template (never
// from free-form chat prose).
func AssembleCommitMessage(task domtask.Task, revision domtask.TaskRevision, structured *domexec.StructuredDelivery, diffStat string) string {
	if structured != nil && strings.TrimSpace(structured.CommitSubject) != "" {
		var b strings.Builder
		b.WriteString(strings.TrimSpace(structured.CommitSubject))
		b.WriteString("\n")
		if len(structured.SummaryBullets) > 0 {
			b.WriteString("\n")
			for _, bullet := range structured.SummaryBullets {
				b.WriteString("- " + strings.TrimSpace(bullet) + "\n")
			}
		}
		if len(structured.Risks) > 0 {
			b.WriteString("\nRisks:\n")
			for _, risk := range structured.Risks {
				b.WriteString("- " + strings.TrimSpace(risk) + "\n")
			}
		}
		b.WriteString("\nCocogem-Task: " + task.ID)
		return b.String()
	}
	subject := fallbackCommitSubject(task, revision)
	var b strings.Builder
	b.WriteString(subject)
	b.WriteString("\n")
	if strings.TrimSpace(diffStat) != "" {
		b.WriteString("\n")
		b.WriteString(strings.TrimSpace(diffStat))
		b.WriteString("\n")
	}
	b.WriteString("\nCocogem-Task: " + task.ID)
	return b.String()
}

// AssemblePRDraft builds the zero-noise PR title and Markdown body by combining
// StructuredDelivery (or objective fallback) with host-extracted test commands,
// the final approved QA verdict summary, and folded diff stat metadata.
func AssemblePRDraft(
	task domtask.Task,
	revision domtask.TaskRevision,
	structured *domexec.StructuredDelivery,
	passingTests []string,
	qaApprovedSummary string,
	diffStat string,
	changedPaths []string,
	hygieneHints []string,
	draftFlag bool,
	existing *domtask.TaskPRDraft,
) domtask.TaskPRDraft {
	now := domid.Now()
	fallbackUsed := structured == nil || strings.TrimSpace(structured.CommitSubject) == ""
	subject := fallbackCommitSubject(task, revision)
	var bullets, risks []string
	if !fallbackUsed {
		subject = strings.TrimSpace(structured.CommitSubject)
		bullets = slices.Clone(structured.SummaryBullets)
		risks = slices.Clone(structured.Risks)
	} else {
		if len(changedPaths) > 0 {
			maxShow := min(5, len(changedPaths))
			summary := fmt.Sprintf("Updated %d file(s): %s", len(changedPaths), strings.Join(changedPaths[:maxShow], ", "))
			if len(changedPaths) > maxShow {
				summary += fmt.Sprintf(" (+%d more)", len(changedPaths)-maxShow)
			}
			bullets = []string{summary}
		} else {
			bullets = []string{"Apply task changes."}
		}
	}

	var body strings.Builder
	body.WriteString("## Summary\n")
	for _, bullet := range bullets {
		body.WriteString("- " + strings.TrimSpace(bullet) + "\n")
	}
	if len(risks) > 0 {
		body.WriteString("\n## Risks & Focus\n")
		for _, risk := range risks {
			body.WriteString("- " + strings.TrimSpace(risk) + "\n")
		}
	}
	if len(passingTests) > 0 || strings.TrimSpace(qaApprovedSummary) != "" || len(hygieneHints) > 0 {
		body.WriteString("\n## Verification\n")
		if len(passingTests) > 0 {
			body.WriteString("- Passing tests:\n")
			for _, cmd := range passingTests {
				body.WriteString("  - `" + cmd + "`\n")
			}
		}
		if summary := strings.TrimSpace(qaApprovedSummary); summary != "" {
			body.WriteString("- Independent review (approved): " + summary + "\n")
		}
		for _, hint := range hygieneHints {
			if strings.TrimSpace(hint) != "" {
				body.WriteString("- Note: " + strings.TrimSpace(hint) + "\n")
			}
		}
	}
	body.WriteString("\n<details>\n<summary>Diff Stat & Metadata</summary>\n\n")
	if strings.TrimSpace(diffStat) != "" {
		body.WriteString("```text\n")
		body.WriteString(strings.TrimSpace(diffStat))
		body.WriteString("\n```\n\n")
	}
	body.WriteString("Cocogem-Task: " + task.ID + "\n")
	body.WriteString("</details>\n")

	draft := domtask.TaskPRDraft{
		CommitSubject:  subject,
		Title:          subject,
		Body:           body.String(),
		Draft:          draftFlag,
		SummaryBullets: bullets,
		Risks:          risks,
		Tests:          slices.Clone(passingTests),
		QAVerdict:      strings.TrimSpace(qaApprovedSummary),
		DiffStat:       strings.TrimSpace(diffStat),
		HygieneHints:   slices.Clone(hygieneHints),
		FallbackUsed:   fallbackUsed,
		GeneratedAt:    now,
		UpdatedAt:      now,
	}
	if existing != nil && existing.UserEdited {
		// Preserve human-edited PR title/body/draft across follow-up rework commits.
		draft.Title = existing.Title
		draft.Body = existing.Body
		draft.Draft = existing.Draft
		draft.UserEdited = true
		draft.GeneratedAt = existing.GeneratedAt
	}
	return draft
}

// finalizePRDelivery runs right before a successful PR-mode task run settles:
//   - Skips if QA ended with changes_requested (not approved)
//   - Skips branch creation when net diff is 0 (lazy branch invariant)
//   - Commits 1 clean commit (first time) or appends a follow-up commit (after push)
//   - Assembles & persists TaskPRDraft on Task.PR
//   - Legacy candidates keep their prior push policy. New targets require an
//     exact repository grant after the actual run and delivery settle.
func (e *Engine) finalizePRDelivery(ctx context.Context, run domexec.Run) {
	if !e.canSnapshotPR(run) {
		return
	}
	var (
		currentRun domexec.Run
		task       domtask.Task
		revision   domtask.TaskRevision
		ws         domws.Workspace
		policy     domws.PRDeliveryPolicy
		facts      prReviewFacts
		execRecord domexec.WorkspaceExecution
	)
	tree, err := e.Executions.CandidateTreeOID(ctx, run.ExecutionRef)
	if err != nil {
		slog.Warn("skip PR delivery without a candidate tree", "run_id", run.ID, "error", err)
		return
	}
	if err := e.Store.Read(ctx, func(tx *store.Tx) error {
		var err error
		if currentRun, err = tx.Run(run.ID); err != nil {
			return err
		}
		if task, err = tx.Task(run.TaskID); err != nil {
			return err
		}
		if revision, err = tx.TaskRevision(task.ID, task.CurrentRevision); err != nil {
			return err
		}
		if ws, err = tx.Workspace(task.WorkspaceID); err != nil {
			return err
		}
		if !e.canSnapshotPR(currentRun) || currentRun.ExecutionRef != run.ExecutionRef || !matchesPREvaluation(currentRun, task) ||
			!reflect.DeepEqual(currentRun.ChangeTarget, task.ChangeTarget) {
			return errDeliveryChanged
		}
		if task.ChangeTarget != nil {
			ws = ws.ForChange(task.ChangeTarget)
		}
		if ws.RepoURL != currentRun.Workspace.RepoURL || ws.BaseBranch != currentRun.Workspace.BaseBranch || ws.Root != currentRun.Workspace.Root {
			return errDeliveryChanged
		}
		if execRecord, err = tx.Execution(run.ExecutionRef); err != nil {
			return err
		}
		settings, err := tx.Settings()
		if err != nil {
			return err
		}
		policy, err = domws.ResolvePRDeliveryPolicy(settings.EffectivePRDeliveryPolicy(), ws.PRDeliveryOverride)
		if err != nil {
			policy = domws.DefaultPRDeliveryPolicy()
		}
		facts, err = collectRunPRFacts(tx, currentRun, tree)
		return err
	}); err != nil {
		slog.Warn("skip PR delivery finalization: failed to load context", "run_id", run.ID, "task_id", run.TaskID, "error", err)
		return
	}
	if currentRun.ExecutionRoot != execRecord.Path || e.validatePRTarget(ctx, task, ws, execRecord) != nil {
		return
	}
	if facts.Rejected {
		e.refreshPRVerification(ctx, task, currentRun, nil)
		return
	}
	priorActivePR := task.PR != nil && task.PR.Status != domtask.PRStatusMerged && task.PR.Status != domtask.PRStatusClosed
	if priorActivePR && (task.PR.RepoURL != ws.RepoURL || task.PR.BaseBranch != execRecord.BaseBranch ||
		task.PR.BranchName != execRecord.BranchName || task.PR.HeadCommitSHA != execRecord.LastCommittedOID) {
		return
	}
	// A verification-only continuation must not rewrite the author's
	// commit or its message. If its inputs changed, rework needs a new
	// decision, never the earlier unattended grant.
	if priorActivePR && currentRun.AutomaticContinuation && task.Automation != nil && task.Automation.Phase == domtask.AutomationReview &&
		task.Automation.RunID == currentRun.ID && task.PR.RunID == currentRun.ContinuedFromRun {
		committedTree, err := e.Executions.CommitTreeOID(ctx, currentRun.ExecutionRef, task.PR.HeadCommitSHA)
		var previous domexec.Run
		prevErr := e.Store.Read(ctx, func(tx *store.Tx) error {
			var rErr error
			previous, rErr = tx.Run(currentRun.ContinuedFromRun)
			return rErr
		})
		if err != nil || prevErr != nil || committedTree != tree || !reflect.DeepEqual(currentRun.StructuredDelivery, previous.StructuredDelivery) {
			e.refreshPRVerification(ctx, task, currentRun, nil)
			return
		}
		e.refreshPRVerification(ctx, task, currentRun, facts.verification(tree, task.PR.HeadCommitSHA))
		return
	}
	alreadyPushed := priorActivePR && task.PR.PushedCommitSHA != ""
	prelimStat := ""
	if currentRun.StructuredDelivery == nil {
		prelimStat, _ = e.Executions.CandidateDiffStat(ctx, run.ExecutionRef)
	}
	commitMsg := AssembleCommitMessage(task, revision, currentRun.StructuredDelivery, prelimStat)
	branchScope := task.ID
	if task.PR != nil && !priorActivePR && task.CurrentRevision > 1 {
		// Reopening a task whose prior PR was already merged or closed starts a
		// fresh branch suffix so it never collides with the old remote branch.
		branchScope = fmt.Sprintf("%s-r%d", task.ID, task.CurrentRevision)
	}
	commitRes, err := e.Executions.CommitPRCandidate(ctx, run.ExecutionRef, branchScope, commitMsg, alreadyPushed)
	if err != nil {
		slog.Warn("PR candidate commit failed", "run_id", run.ID, "task_id", task.ID, "error", err)
		return
	}
	if !commitRes.HasChanges && (!alreadyPushed || commitRes.CommitOID == "" || commitRes.CommitOID != task.PR.HeadCommitSHA) {
		e.refreshPRVerification(ctx, task, currentRun, nil)
		return
	}
	committedTree, err := e.Executions.CommitTreeOID(ctx, run.ExecutionRef, commitRes.CommitOID)
	if err != nil || committedTree != tree || commitRes.BaseOID != execRecord.BaseRevision {
		e.refreshPRVerification(ctx, task, currentRun, nil)
		return
	}
	verification := facts.verification(tree, commitRes.CommitOID)
	if !commitRes.HasChanges {
		e.refreshPRVerification(ctx, task, currentRun, verification)
		return
	}
	var existingDraft *domtask.TaskPRDraft
	if priorActivePR {
		existingDraft = task.PR.Draft
	}
	draft := AssemblePRDraft(
		task, revision, currentRun.StructuredDelivery,
		facts.PassingTests, facts.Summary, commitRes.DiffStat, commitRes.ChangedPaths,
		commitRes.HygieneHints, policy.PRDraft, existingDraft,
	)
	provider := e.resolvePRProvider(ws)
	assessment := e.Executions.AssessChange(ctx, execRecord.CanonicalRoot, commitRes.BaseOID, commitRes.CommitOID)
	now := domid.Now()
	prState := domtask.TaskPRState{
		Assessment:  &assessment,
		ExecutionID: execRecord.ID, RunID: run.ID, TaskRevision: task.CurrentRevision, BaseSHA: execRecord.BaseRevision,
		Status:        domtask.PRStatusDraftReady,
		Provider:      string(provider.Kind()),
		RepoURL:       ws.RepoURL,
		BaseBranch:    commitRes.BaseBranch,
		BranchName:    commitRes.BranchName,
		HeadCommitSHA: commitRes.CommitOID,
		CommitCount:   commitRes.CommitCount,
		Draft:         &draft,
		Verification:  verification,
		UpdatedAt:     now,
	}
	if priorActivePR {
		prState.PushedCommitSHA = task.PR.PushedCommitSHA
		prState.PRNumber = task.PR.PRNumber
		prState.PRURL = task.PR.PRURL
		prState.CreateURL = task.PR.CreateURL
		if task.PR.Status == domtask.PRStatusOpen || task.PR.Status == domtask.PRStatusDraft || task.PR.Status == domtask.PRStatusPushed {
			prState.Status = task.PR.Status
		}
	}
	if err := e.Store.Write(ctx, func(tx *store.Tx) error {
		latest, err := tx.Task(task.ID)
		if err != nil {
			return err
		}
		if !samePRTask(latest, task) {
			return errDeliveryChanged
		}
		current, err := tx.Run(run.ID)
		if err != nil {
			return err
		}
		if !e.canSnapshotPR(current) || !matchesPREvaluation(current, latest) || current.ExecutionRef != execRecord.ID || current.Status == "canceled" || current.Status == "failed" {
			return errDeliveryChanged
		}
		latest.PR = &prState
		latest.UpdatedAt = now
		if err := tx.SaveTask(latest, latest.CurrentRevision); err != nil {
			return err
		}
		return tx.AppendEvent(run.ID, "", "", "pr_draft_ready", prState)
	}); err != nil {
		slog.Warn("failed to persist PR draft state", "task_id", task.ID, "error", err)
		return
	}

}

// PushTaskPROptions carries optional inline draft edits submitted together with
// a push/create PR request.
type PushTaskPROptions struct {
	ExpectedHead string
	Title        string
	Body         string
	Draft        *bool
}

// PushTaskPR pushes a task's branch and creates or updates its PR/MR via the
// resolved ChangeRequestProvider. On rework after an existing PR was already
// created, it reuses the exact same PR (never duplicating) and appends a short
// update comment. On failure it persists Status="push_failed" & LastError while
// preserving the local branch and worktree intact.
func (e *Engine) PushTaskPR(ctx context.Context, taskID string, opts *PushTaskPROptions) (domtask.TaskPRState, error) {
	release, err := e.lockDelivery(ctx, taskID)
	if err != nil {
		return domtask.TaskPRState{}, err
	}
	defer release()
	return e.pushTaskPRLocked(ctx, taskID, opts, "")
}

func (e *Engine) pushTaskPRLocked(ctx context.Context, taskID string, opts *PushTaskPROptions, automaticRunID string) (domtask.TaskPRState, error) {
	if e.Executions == nil {
		return domtask.TaskPRState{}, errors.New("execution manager is unavailable")
	}
	check, err := e.pushPreflight(ctx, taskID, automaticRunID)
	if err != nil {
		return domtask.TaskPRState{}, err
	}
	task, ws, execRecord := check.task, check.workspace, check.execution
	policy, publishOpen := check.policy, check.publishOpen
	authorize := func() error {
		latest, err := e.pushPreflight(ctx, taskID, automaticRunID)
		if err != nil {
			return err
		}
		if !samePRTask(latest.task, check.task) || latest.task.Status != check.task.Status ||
			latest.execution.ID != check.execution.ID || latest.execution.Status != check.execution.Status ||
			latest.workspace.Root != ws.Root || latest.workspace.RepoURL != ws.RepoURL || latest.publishOpen != publishOpen {
			return errDeliveryChanged
		}
		return nil
	}
	if err := e.validatePRTarget(ctx, task, ws, execRecord); err != nil {
		return domtask.TaskPRState{}, err
	}
	if task.PR == nil || task.PR.HeadCommitSHA == "" || task.PR.BranchName == "" {
		return domtask.TaskPRState{}, fmt.Errorf("%w: 尚无已验证的交付提交，先完成本次改动", domid.ErrConflict)
	}
	expected := task
	state := *task.PR
	if state.Status == domtask.PRStatusMerged {
		return state, fmt.Errorf("%w: PR is already merged", domid.ErrConflict)
	}
	if opts != nil && (opts.ExpectedHead != "" || task.ChangeTarget != nil) && state.HeadCommitSHA != opts.ExpectedHead {
		return state, errDeliveryChanged
	}
	if state.Status == domtask.PRStatusClosed {
		return state, errDeliveryChanged
	}
	state.ExecutionID, state.TaskRevision, state.BaseSHA = execRecord.ID, task.CurrentRevision, execRecord.BaseRevision
	execRecord.LastCommittedOID, execRecord.BranchName = state.HeadCommitSHA, state.BranchName
	if err := e.Executions.VerifyPRVersion(ctx, execRecord, state.HeadCommitSHA); err != nil {
		return state, err
	}
	if state.Draft != nil {
		draft := *state.Draft
		state.Draft = &draft
	}
	if state.Draft == nil {
		d := AssemblePRDraft(task, domtask.TaskRevision{}, nil, nil, "", "", nil, nil, policy.PRDraft, nil)
		state.Draft = &d
	}
	if publishOpen && !state.Draft.UserEdited && state.PRNumber == 0 && state.PRURL == "" {
		state.Draft.Draft = false
	}
	if opts != nil {
		if strings.TrimSpace(opts.Title) != "" {
			if strings.ContainsAny(opts.Title, "\r\n") {
				return state, errors.New("PR title must be single-line without newlines")
			}
			state.Draft.Title = strings.TrimSpace(opts.Title)
			state.Draft.UserEdited = true
		}
		if opts.Body != "" {
			state.Draft.Body = opts.Body
			state.Draft.UserEdited = true
		}
		if opts.Draft != nil {
			state.Draft.Draft = *opts.Draft
			state.Draft.UserEdited = true
		}
		state.Draft.UpdatedAt = domid.Now()
	}

	if automaticRunID == "" {
		state.UserPushed = true
	}
	provider := e.resolvePRProvider(ws)
	state.Provider = string(provider.Kind())
	state.RepoURL = ws.RepoURL
	state.BaseBranch = execRecord.BaseBranch
	repoRoot, workDir := execRecord.CanonicalRoot, execRecord.Path
	hadExistingPR := state.PRNumber > 0 || state.PRURL != ""
	hadPriorPush := state.PushedCommitSHA != ""
	isNewCommitSincePush := hadPriorPush && state.HeadCommitSHA != "" && state.HeadCommitSHA != state.PushedCommitSHA

	var pushOptions []string
	if provider.Kind() == codehost.KindGitLab {
		if !hadExistingPR {
			pushOptions = codehost.GitLabPushOptionsForCreate(codehost.CreateRequest{
				WorkDir: workDir, RepoURL: ws.RepoURL, BaseBranch: state.BaseBranch, HeadBranch: state.BranchName,
				Title: state.Draft.Title, Body: state.Draft.Body, Draft: state.Draft.Draft, TaskID: task.ID,
			})
		} else {
			pushOptions = codehost.GitLabPushOptionsForUpdate(codehost.UpdateRequest{
				WorkDir: workDir, RepoURL: ws.RepoURL, BaseBranch: state.BaseBranch, HeadBranch: state.BranchName,
				Number: state.PRNumber, URL: state.PRURL, Title: state.Draft.Title, Body: state.Draft.Body, Draft: state.Draft.Draft, TaskID: task.ID,
			})
		}
	}

	saveFailed := func(cause error) (domtask.TaskPRState, error) {
		state.Status = domtask.PRStatusPushFailed
		state.LastError = cause.Error()
		state.UpdatedAt = domid.Now()
		_ = e.saveTaskPRState(ctx, expected, state)
		return state, cause
	}

	pushRes, err := e.Executions.PushBranch(ctx, worktree.PushRequest{Root: repoRoot, RepoURL: ws.RepoURL, Branch: state.BranchName, Head: state.HeadCommitSHA, Previous: state.PushedCommitSHA, Options: pushOptions, Authorize: authorize})
	if err != nil {
		return saveFailed(err)
	}
	if pushRes.HeadOID != "" {
		state.HeadCommitSHA = pushRes.HeadOID
	}

	state.PushedCommitSHA = state.HeadCommitSHA
	if err := authorize(); err != nil {
		return saveFailed(err)
	}

	var cr codehost.ChangeRequest
	if hadExistingPR {
		cr, err = provider.Update(ctx, codehost.UpdateRequest{
			WorkDir: workDir, RepoURL: ws.RepoURL, BaseBranch: state.BaseBranch, HeadBranch: state.BranchName,
			Number: state.PRNumber, URL: state.PRURL, Title: state.Draft.Title, Body: state.Draft.Body,
			Draft: state.Draft.Draft, TaskID: task.ID, PushOutput: pushRes.Output,
		})
		if err != nil {
			return saveFailed(err)
		}
		if isNewCommitSincePush && automaticRunID == "" && authorize() == nil {
			shortSHA := state.HeadCommitSHA
			if len(shortSHA) > 7 {
				shortSHA = shortSHA[:7]
			}
			subject := state.Draft.CommitSubject
			if subject == "" {
				subject = state.Draft.Title
			}
			commentBody := fmt.Sprintf("Updated PR with new commit `%s`: %s", shortSHA, subject)
			if commentErr := provider.Comment(ctx, codehost.CommentRequest{
				WorkDir: workDir, RepoURL: ws.RepoURL, HeadBranch: state.BranchName,
				Number: state.PRNumber, URL: state.PRURL, Body: commentBody, TaskID: task.ID,
			}); commentErr != nil {
				slog.Warn("PR update comment failed (non-fatal)", "task_id", task.ID, "error", commentErr)
			}
		}
	} else {
		cr, err = provider.Create(ctx, codehost.CreateRequest{
			WorkDir: workDir, RepoURL: ws.RepoURL, BaseBranch: state.BaseBranch, HeadBranch: state.BranchName,
			Title: state.Draft.Title, Body: state.Draft.Body, Draft: state.Draft.Draft,
			TaskID: task.ID, PushOutput: pushRes.Output,
		})
		if err != nil {
			return saveFailed(err)
		}
	}

	if cr.Number > 0 {
		state.PRNumber = cr.Number
	}
	if cr.URL != "" {
		state.PRURL = cr.URL
	}
	if cr.CreateURL != "" {
		state.CreateURL = cr.CreateURL
	}
	if cr.State != "" {
		state.Status = cr.State
	} else if state.PRURL != "" || state.PRNumber > 0 {
		if state.Draft.Draft {
			state.Status = domtask.PRStatusDraft
		} else {
			state.Status = domtask.PRStatusOpen
		}
	} else {
		state.Status = domtask.PRStatusPushed
	}
	state.LastError = ""
	state.UpdatedAt = domid.Now()
	if err := e.saveTaskPRState(ctx, expected, state); err != nil {
		return state, err
	}
	return state, nil
}

func (e *Engine) buildQASnapshotContext(ctx context.Context, qaSnapshot *worktree.PRSnapshot) string {
	if e.Executions == nil || qaSnapshot == nil || len(qaSnapshot.SnapshotOIDs) == 0 {
		return ""
	}
	round := len(qaSnapshot.SnapshotOIDs)
	currOID := qaSnapshot.SnapshotOIDs[round-1]
	if round < 2 {
		return fmt.Sprintf("\nQA hidden snapshot round 1 (detached commit %s; base=%s). Verify and test changes directly in the shared candidate worktree.\n", shortOID(currOID), shortOID(qaSnapshot.BaseSnapshotOID))
	}
	prevOID := qaSnapshot.SnapshotOIDs[round-2]
	incDiff, err := e.Executions.SnapshotIncrementalDiff(ctx, qaSnapshot.Path, prevOID, currOID)
	var b strings.Builder
	fmt.Fprintf(&b, "\nQA hidden snapshot round %d (detached commit %s; previous QA snapshot %s).\n", round, shortOID(currOID), shortOID(prevOID))
	if err == nil && strings.TrimSpace(incDiff) != "" {
		b.WriteString("Incremental diff since previous QA round (" + shortOID(prevOID) + ".." + shortOID(currOID) + "):\n```diff\n")
		b.WriteString(incDiff)
		if !strings.HasSuffix(incDiff, "\n") {
			b.WriteString("\n")
		}
		b.WriteString("```\n")
	}
	return b.String()
}

func shortOID(oid string) string {
	if len(oid) > 8 {
		return oid[:8]
	}
	return oid
}

type pushCheck struct {
	task        domtask.Task
	workspace   domws.Workspace
	execution   domexec.WorkspaceExecution
	policy      domws.PRDeliveryPolicy
	publishOpen bool
}

// Re-read the active producer, repository, grant and evidence for every
// remote mutation. A prior read cannot authorize the next network operation.
func (e *Engine) pushPreflight(ctx context.Context, taskID, automaticRunID string) (pushCheck, error) {
	var (
		task domtask.Task

		ws          domws.Workspace
		policy      domws.PRDeliveryPolicy
		execRecord  domexec.WorkspaceExecution
		running     bool
		publishOpen bool
	)
	err := e.Store.Read(ctx, func(tx *store.Tx) error {
		var err error
		if task, err = tx.Task(taskID); err != nil {
			return err
		}
		if task.Status == "completed" || task.Status == "canceled" {
			return fmt.Errorf("%w: task is already %s", domid.ErrConflict, task.Status)
		}

		ws, execRecord, err = e.loadPRTarget(tx, task)
		if err != nil {
			return err
		}
		settings, err := tx.Settings()
		if err != nil {
			return err
		}
		policy, err = domws.ResolvePRDeliveryPolicy(settings.EffectivePRDeliveryPolicy(), ws.PRDeliveryOverride)
		if err != nil {
			policy = domws.DefaultPRDeliveryPolicy()
		}
		activeRuns, err := tx.Active()
		if err != nil {
			return err
		}
		for _, r := range activeRuns {
			if r.TaskID == task.ID && r.ID != automaticRunID {
				running = true
			}
		}
		if automaticRunID != "" {
			if (settings.DeliveryAutomation != nil && settings.DeliveryAutomation.Paused) || task.ChangeTarget == nil || task.PR == nil || task.PR.RunID != automaticRunID || task.PR.Verification == nil || task.PR.Verification.VerifiedHeadSHA != task.PR.HeadCommitSHA {
				return errDeliveryChanged
			}
			producer, err := tx.Run(automaticRunID)
			if err != nil {
				return err
			}
			if !e.canSnapshotPR(producer) || !matchesPREvaluation(producer, task) || producer.ExecutionRef != execRecord.ID {
				return errDeliveryChanged
			}
			root := task
			if task.ParentID != "" {
				root, err = tx.Task(task.RootTaskID)
				if err != nil {
					return err
				}
				if root.Automation == nil || !slices.Contains(root.Automation.Order, task.ID) {
					return errDeliveryChanged
				}
				producer, err = tx.Run(root.Automation.RunID)
				if err != nil {
					return err
				}
			}
			d, err := e.decideDelivery(tx, root, producer)
			if err != nil {
				return err
			}
			if task.Status != "ready" || root.Status != "ready" || !d.matches(root) || d.needsReview() || !d.grant.AutoPush || root.Automation.Phase != domtask.AutomationPublishing || root.Automation.RunID != producer.ID {
				return errDeliveryChanged
			}
			publishOpen = d.grant.AutoMerge

		}
		return nil
	})
	if err != nil {
		return pushCheck{}, err
	}
	if running {
		return pushCheck{}, fmt.Errorf("%w: task has an active run; wait for it to finish before pushing PR", domid.ErrConflict)
	}
	return pushCheck{task: task, workspace: ws, execution: execRecord, policy: policy, publishOpen: publishOpen}, nil
}
