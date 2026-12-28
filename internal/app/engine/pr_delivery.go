package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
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
	CommitSubject  string   `json:"commit_subject"`
	SummaryBullets []string `json:"summary_bullets"`
	Risks          []string `json:"risks,omitempty"`
}

// deliveryTools mounts the strictly validated submit_delivery tool ONLY when
// the run targets a PR-mode repository and the current step is a writable code
// task step (never in taskless chats, local-only projects, PlanOnly, or QA/review).
func deliveryTools(run domexec.Run, step domexec.Step) []contract.Tool {
	if !run.Workspace.PRModeConfigured() || run.TaskID == "" || !run.WriteBranch || step.ReadOnly || isIndependentReview(step) {
		return nil
	}
	return []contract.Tool{{
		Name:        "submit_delivery",
		Description: "Record the strictly validated structured Commit subject and PR summary for this PR-mode task before handing off to QA/review or finishing. Write only net changes vs base and why (never debug logs or prior rework chatter). Hard limits are enforced by the host: commit_subject is single-line <= 72 chars (Conventional Commits), summary_bullets has 1-5 single-line items <= 120 chars each, optional risks has 0-3 single-line items <= 120 chars each.",
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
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
	if !run.Workspace.PRModeConfigured() || run.TaskID == "" || !run.WriteBranch || sender.ReadOnly || isIndependentReview(sender) {
		return "", errors.New("submit_delivery is only available in writable PR-mode task steps")
	}
	var in deliveryToolInput
	if err := registry.Decode(raw, &in); err != nil {
		return "", err
	}
	candidate := domexec.StructuredDelivery{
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
		if current.Status != "running" {
			return errors.New("run is no longer active")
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

// collectRunPRFacts gathers objective host facts from this run: passing host
// run_test commands and ONLY the final approved independent-review summary
// (discarding any earlier changes_requested rework chatter).
func collectRunPRFacts(tx *store.Tx, run domexec.Run) (passingTests []string, qaApprovedSummary string, qaRejected bool, err error) {
	steps, err := tx.Steps(run.ID)
	if err != nil {
		return nil, "", false, err
	}
	var lastReviewStep *domexec.Step
	for i := range steps {
		s := steps[i]
		if isIndependentReview(s) && s.Status == "succeeded" {
			copied := s
			lastReviewStep = &copied
		}
	}
	if lastReviewStep != nil {
		if lastReviewStep.ReviewVerdict == "changes_requested" {
			qaRejected = true
		}
	}
	// Extract ONLY passing host run_test commands captured in this run.
	sources, err := tx.Sources(run.ThreadID)
	if err != nil {
		return nil, "", qaRejected, err
	}
	seenTest := map[string]bool{}
	for _, src := range sources {
		if src.RunID != run.ID || src.Kind != "test" || src.ExitCode != 0 || src.TimedOut {
			continue
		}
		cmd := strings.TrimSpace(src.Title)
		if cmd == "" || seenTest[cmd] {
			continue
		}
		seenTest[cmd] = true
		passingTests = append(passingTests, cmd)
	}
	// Extract ONLY the final approved submit_review_verdict summary from events.
	if lastReviewStep != nil && lastReviewStep.ReviewVerdict == "approved" {
		events, evErr := tx.EventsByType(run.ID, "review_verdict_submitted")
		if evErr == nil {
			for _, ev := range events {
				if ev.StepID != lastReviewStep.ID {
					continue
				}
				var payload struct {
					Verdict string `json:"verdict"`
					Summary string `json:"summary"`
				}
				if json.Unmarshal(ev.Data, &payload) == nil && payload.Verdict == "approved" {
					qaApprovedSummary = strings.TrimSpace(payload.Summary)
				}
			}
		}
	}
	return passingTests, qaApprovedSummary, qaRejected, nil
}

// finalizePRDelivery runs right before a successful PR-mode task run settles:
//   - Skips if QA ended with changes_requested (not approved)
//   - Skips branch creation when net diff is 0 (lazy branch invariant)
//   - Commits 1 clean commit (first time) or appends a follow-up commit (after push)
//   - Assembles & persists TaskPRDraft on Task.PR
//   - If effective policy auto_push_on_qa_pass is true, pushes and creates/updates
//     the PR (gracefully degrading to push_failed on network/auth failure without
//     blocking task review)
func (e *Engine) finalizePRDelivery(ctx context.Context, run domexec.Run) {
	if e.Executions == nil || run.TaskID == "" || run.ExecutionRef == "" || !run.Workspace.PRModeConfigured() {
		return
	}
	var (
		currentRun        domexec.Run
		task              domtask.Task
		revision          domtask.TaskRevision
		ws                domws.Workspace
		policy            domws.PRDeliveryPolicy
		passingTests      []string
		qaApprovedSummary string
		qaRejected        bool
		execRecord        domexec.WorkspaceExecution
	)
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
		passingTests, qaApprovedSummary, qaRejected, err = collectRunPRFacts(tx, currentRun)
		return err
	}); err != nil {
		slog.Warn("skip PR delivery finalization: failed to load context", "run_id", run.ID, "task_id", run.TaskID, "error", err)
		return
	}
	if !ws.PRModeConfigured() || execRecord.Kind != "git_worktree" || !execRecord.PRMode {
		return
	}
	if qaRejected {
		// QA did not approve (e.g. hit rework round cap); keep worktree detached
		// without creating a branch or pushing prematurely.
		return
	}
	priorActivePR := task.PR != nil && task.PR.Status != domtask.PRStatusMerged && task.PR.Status != domtask.PRStatusClosed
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
	if !commitRes.HasChanges {
		// Zero net changes relative to baseline/last commit: zero branches created.
		return
	}
	var existingDraft *domtask.TaskPRDraft
	if priorActivePR {
		existingDraft = task.PR.Draft
	}
	draft := AssemblePRDraft(
		task, revision, currentRun.StructuredDelivery,
		passingTests, qaApprovedSummary, commitRes.DiffStat, commitRes.ChangedPaths,
		commitRes.HygieneHints, policy.PRDraft, existingDraft,
	)
	provider := e.resolvePRProvider(ws)
	now := domid.Now()
	prState := domtask.TaskPRState{
		Status:        domtask.PRStatusDraftReady,
		Provider:      string(provider.Kind()),
		RepoURL:       ws.RepoURL,
		BaseBranch:    commitRes.BaseBranch,
		BranchName:    commitRes.BranchName,
		HeadCommitSHA: commitRes.CommitOID,
		CommitCount:   commitRes.CommitCount,
		Draft:         &draft,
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
	if policy.AutoPushOnQAPass {
		if _, pushErr := e.PushTaskPR(ctx, task.ID, nil); pushErr != nil {
			// Graceful degradation: PushTaskPR already persisted push_failed and
			// preserved the local branch & worktree; never fail the task run.
			slog.Warn("auto-push PR failed; degraded gracefully to manual retry", "task_id", task.ID, "error", pushErr)
		}
	}
}

// PushTaskPROptions carries optional inline draft edits submitted together with
// a push/create PR request.
type PushTaskPROptions struct {
	Title string
	Body  string
	Draft *bool
}

// PushTaskPR pushes a task's branch and creates or updates its PR/MR via the
// resolved ChangeRequestProvider. On rework after an existing PR was already
// created, it reuses the exact same PR (never duplicating) and appends a short
// update comment. On failure it persists Status="push_failed" & LastError while
// preserving the local branch and worktree intact.
func (e *Engine) PushTaskPR(ctx context.Context, taskID string, opts *PushTaskPROptions) (domtask.TaskPRState, error) {
	if e.Executions == nil {
		return domtask.TaskPRState{}, errors.New("execution manager is unavailable")
	}
	var (
		task       domtask.Task
		revision   domtask.TaskRevision
		ws         domws.Workspace
		policy     domws.PRDeliveryPolicy
		execRecord domexec.WorkspaceExecution
		running    bool
	)
	if err := e.Store.Read(ctx, func(tx *store.Tx) error {
		var err error
		if task, err = tx.Task(taskID); err != nil {
			return err
		}
		if revision, err = tx.TaskRevision(task.ID, task.CurrentRevision); err != nil {
			return err
		}
		if ws, err = tx.Workspace(task.WorkspaceID); err != nil {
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
			if r.TaskID == task.ID && r.Status != "succeeded" {
				// Allow finalizePRDelivery (internal call while current run finishes)
				// by checking if opts != nil (external HTTP call checks running below).
				if opts != nil {
					running = true
				}
			}
		}
		scopeID := task.ContinuityScopeID
		if scopeID == "" {
			scopeID = tx.ResolveContinuityScope(task.ThreadID, task.ID)
		}
		execs, err := tx.ScopeExecutions(scopeID)
		if err != nil {
			return err
		}
		for i := len(execs) - 1; i >= 0; i-- {
			if execs[i].Kind == "git_worktree" {
				execRecord = execs[i]
				break
			}
		}
		return nil
	}); err != nil {
		return domtask.TaskPRState{}, err
	}
	if running {
		return domtask.TaskPRState{}, fmt.Errorf("%w: task has an active run; wait for it to finish before pushing PR", domid.ErrConflict)
	}
	if !ws.PRModeConfigured() {
		return domtask.TaskPRState{}, fmt.Errorf("%w: workspace is not configured with a remote repository URL", domid.ErrConflict)
	}
	if task.PR == nil || task.PR.BranchName == "" {
		// If a live worktree exists with uncommitted changes (e.g. user chose to
		// push manually), lazily commit first.
		if execRecord.ID == "" {
			return domtask.TaskPRState{}, fmt.Errorf("%w: task has no branch or code changes to push", domid.ErrConflict)
		}
		commitRes, err := e.Executions.CommitPRCandidate(ctx, execRecord.ID, task.ID, AssembleCommitMessage(task, revision, nil, ""), false)
		if err != nil {
			return domtask.TaskPRState{}, err
		}
		if !commitRes.HasChanges {
			return domtask.TaskPRState{}, fmt.Errorf("%w: task has no code changes relative to base branch", domid.ErrConflict)
		}
		draft := AssemblePRDraft(task, revision, nil, nil, "", commitRes.DiffStat, commitRes.ChangedPaths, commitRes.HygieneHints, policy.PRDraft, nil)
		task.PR = &domtask.TaskPRState{
			Status:        domtask.PRStatusDraftReady,
			RepoURL:       ws.RepoURL,
			BaseBranch:    commitRes.BaseBranch,
			BranchName:    commitRes.BranchName,
			HeadCommitSHA: commitRes.CommitOID,
			CommitCount:   commitRes.CommitCount,
			Draft:         &draft,
			UpdatedAt:     domid.Now(),
		}
	}
	state := *task.PR
	if state.Status == domtask.PRStatusMerged {
		return state, fmt.Errorf("%w: PR is already merged", domid.ErrConflict)
	}
	if state.Draft == nil {
		d := AssemblePRDraft(task, revision, nil, nil, "", "", nil, nil, policy.PRDraft, nil)
		state.Draft = &d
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

	provider := e.resolvePRProvider(ws)
	state.Provider = string(provider.Kind())
	state.RepoURL = ws.RepoURL
	if state.BaseBranch == "" {
		state.BaseBranch = execRecord.BaseBranch
		if state.BaseBranch == "" {
			state.BaseBranch = ws.BaseBranch
		}
		if state.BaseBranch == "" {
			state.BaseBranch = "main"
		}
	}
	repoRoot := execRecord.CanonicalRoot
	if repoRoot == "" {
		repoRoot = ws.Root
	}
	workDir := execRecord.Path
	if workDir == "" {
		workDir = repoRoot
	}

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
		_ = e.saveTaskPRState(ctx, task.ID, state)
		return state, cause
	}

	pushRes, err := e.Executions.PushBranch(ctx, repoRoot, workDir, state.BranchName, pushOptions)
	if err != nil {
		return saveFailed(err)
	}
	if pushRes.HeadOID != "" {
		state.HeadCommitSHA = pushRes.HeadOID
	}

	var cr codehost.ChangeRequest
	if hadExistingPR {
		cr, err = provider.Update(ctx, codehost.UpdateRequest{
			WorkDir: workDir, RepoURL: ws.RepoURL, BaseBranch: state.BaseBranch, HeadBranch: state.BranchName,
			Number: state.PRNumber, URL: state.PRURL, Title: state.Draft.Title, Body: state.Draft.Body,
			Draft: state.Draft.Draft, TaskID: task.ID, PushOutput: pushRes.Output,
		})
		if err != nil {
			// Branch push succeeded; still record pushed SHA so rework state is accurate,
			// while surfacing the metadata update error cleanly.
			state.PushedCommitSHA = state.HeadCommitSHA
			return saveFailed(err)
		}
		if isNewCommitSincePush {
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
			state.PushedCommitSHA = state.HeadCommitSHA
			return saveFailed(err)
		}
	}

	state.PushedCommitSHA = state.HeadCommitSHA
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
	if err := e.saveTaskPRState(ctx, task.ID, state); err != nil {
		return state, err
	}
	return state, nil
}

// FinalizeAcceptedPR executes the human-acceptance post-action for PR-mode tasks:
//   - "mark_complete_only": cleans local worktree ONLY if clean & pushed, always
//     preserving remote PR and local branch ref (never deleting unpushed work).
//   - "merge_pr": calls provider.Merge; if merged (or already merged), cleans
//     local worktree and deletes local temporary branch; if merge fails, records
//     PRMergeError without losing the acceptance record or local worktree/branch.
func (e *Engine) FinalizeAcceptedPR(ctx context.Context, taskID, action, mergeStrategy string) (*domtask.CompletionDelivery, error) {
	if e.Executions == nil {
		return nil, nil
	}
	var (
		task       domtask.Task
		ws         domws.Workspace
		execRecord domexec.WorkspaceExecution
	)
	if err := e.Store.Read(ctx, func(tx *store.Tx) error {
		var err error
		if task, err = tx.Task(taskID); err != nil {
			return err
		}
		if ws, err = tx.Workspace(task.WorkspaceID); err != nil {
			return err
		}
		scopeID := task.ContinuityScopeID
		if scopeID == "" {
			scopeID = tx.ResolveContinuityScope(task.ThreadID, task.ID)
		}
		execs, err := tx.ScopeExecutions(scopeID)
		if err != nil {
			return err
		}
		for i := len(execs) - 1; i >= 0; i-- {
			if execs[i].Kind == "git_worktree" {
				execRecord = execs[i]
				break
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if !ws.PRModeConfigured() {
		return nil, nil
	}
	repoRoot := execRecord.CanonicalRoot
	if repoRoot == "" {
		repoRoot = ws.Root
	}
	workDir := execRecord.Path
	if workDir == "" {
		workDir = repoRoot
	}

	// No PR / zero code changes: safely reclaim any unchanged detached worktree.
	if task.PR == nil {
		if execRecord.ID != "" && execRecord.BranchName == "" {
			cleaned, _, _ := e.Executions.CleanupDeliveredPR(ctx, worktree.DeliveredCandidate{ExecutionID: execRecord.ID, TaskID: taskID, Root: repoRoot, Head: execRecord.BaseRevision})
			if cleaned {
				return &domtask.CompletionDelivery{Action: action, WorktreeClean: true}, nil
			}
		}
		return &domtask.CompletionDelivery{Action: action}, nil
	}

	state := *task.PR
	delivery := &domtask.CompletionDelivery{
		Action:     action,
		PRNumber:   state.PRNumber,
		PRURL:      state.PRURL,
		BranchName: state.BranchName,
	}

	if action == domws.PROnAcceptMergePR {
		if state.Status == domtask.PRStatusMerged {
			cleaned, deleted, _ := e.Executions.CleanupDeliveredPR(ctx, worktree.DeliveredCandidate{ExecutionID: execRecord.ID, TaskID: taskID, Root: repoRoot, Branch: state.BranchName, Head: state.HeadCommitSHA, Merged: true})
			state.WorktreeCleaned = state.WorktreeCleaned || cleaned
			state.BranchDeleted = state.BranchDeleted || deleted
			state.LastError = ""
			state.UpdatedAt = domid.Now()
			_ = e.saveTaskPRState(ctx, task.ID, state)
			delivery.PRMerged = true
			delivery.WorktreeClean = state.WorktreeCleaned
			delivery.BranchDeleted = state.BranchDeleted
			return delivery, nil
		}
		if state.PRNumber == 0 && state.PRURL == "" {
			msg := "尚无已创建的远端 PR，已保留验收完成记录和本地分支；请先推送创建 PR 后再合并"
			state.LastError = msg
			state.UpdatedAt = domid.Now()
			_ = e.saveTaskPRState(ctx, task.ID, state)
			delivery.PRMergeError = msg
			return delivery, nil
		}
		if state.HeadCommitSHA != "" && state.PushedCommitSHA != state.HeadCommitSHA {
			msg := "本地存在尚未推送的最新提交，已保留验收完成记录和本地分支；请先推送更新到 PR 后再合并"
			state.LastError = msg
			state.UpdatedAt = domid.Now()
			_ = e.saveTaskPRState(ctx, task.ID, state)
			delivery.PRMergeError = msg
			return delivery, nil
		}
		provider := e.resolvePRProvider(ws)
		mergedCR, mergeErr := provider.Merge(ctx, codehost.MergeRequest{
			WorkDir:    workDir,
			RepoURL:    ws.RepoURL,
			BaseBranch: state.BaseBranch,
			HeadBranch: state.BranchName,
			Number:     state.PRNumber,
			URL:        state.PRURL,
			Strategy:   mergeStrategy,
			TaskID:     task.ID,
		})
		if mergeErr != nil {
			state.LastError = mergeErr.Error()
			state.UpdatedAt = domid.Now()
			_ = e.saveTaskPRState(ctx, task.ID, state)
			delivery.PRMergeError = mergeErr.Error()
			return delivery, nil
		}
		state.Status = domtask.PRStatusMerged
		if mergedCR.URL != "" {
			state.PRURL = mergedCR.URL
			delivery.PRURL = mergedCR.URL
		}
		if mergedCR.Number > 0 {
			state.PRNumber = mergedCR.Number
			delivery.PRNumber = mergedCR.Number
		}
		state.LastError = ""
		cleaned, deleted, cleanupErr := e.Executions.CleanupDeliveredPR(ctx, worktree.DeliveredCandidate{ExecutionID: execRecord.ID, TaskID: taskID, Root: repoRoot, Branch: state.BranchName, Head: state.HeadCommitSHA, Merged: true})
		if cleanupErr != nil {
			slog.Warn("PR merged but local worktree/branch cleanup failed", "task_id", task.ID, "error", cleanupErr)
		}
		state.WorktreeCleaned = state.WorktreeCleaned || cleaned
		state.BranchDeleted = state.BranchDeleted || deleted
		state.UpdatedAt = domid.Now()
		_ = e.saveTaskPRState(ctx, task.ID, state)
		delivery.PRMerged = true
		delivery.WorktreeClean = state.WorktreeCleaned
		delivery.BranchDeleted = state.BranchDeleted
		return delivery, nil
	}

	// Default: mark_complete_only — reclaim worktree ONLY if branch is pushed and
	// current HEAD is pushed and worktree has zero uncommitted changes; NEVER
	// delete local branch ref or unpushed worktrees!
	isPushedAndSynced := state.PushedCommitSHA != "" &&
		state.PushedCommitSHA == state.HeadCommitSHA &&
		state.Status != domtask.PRStatusPushFailed &&
		state.Status != domtask.PRStatusDraftReady
	if isPushedAndSynced && execRecord.ID != "" {
		cleaned, _, cleanupErr := e.Executions.CleanupDeliveredPR(ctx, worktree.DeliveredCandidate{ExecutionID: execRecord.ID, TaskID: taskID, Root: repoRoot, Branch: state.BranchName, Head: state.HeadCommitSHA, Merged: false})
		if cleanupErr != nil {
			slog.Warn("safe PR worktree cleanup failed", "task_id", task.ID, "error", cleanupErr)
		}
		if cleaned {
			state.WorktreeCleaned = true
			state.UpdatedAt = domid.Now()
			_ = e.saveTaskPRState(ctx, task.ID, state)
			delivery.WorktreeClean = true
		}
	}
	return delivery, nil
}

func (e *Engine) saveTaskPRState(ctx context.Context, taskID string, state domtask.TaskPRState) error {
	return e.Store.Write(ctx, func(tx *store.Tx) error {
		task, err := tx.Task(taskID)
		if err != nil {
			return err
		}
		copied := state
		task.PR = &copied
		task.UpdatedAt = domid.Now()
		return tx.SaveTask(task, task.CurrentRevision)
	})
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
