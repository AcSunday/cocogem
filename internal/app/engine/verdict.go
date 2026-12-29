package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	dommem "github.com/AcSunday/cocogem/internal/domain/memory"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"

	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/tool/registry"
)

const (
	maxNonBlockingNotes      = 5
	maxBlockingIssues        = 3
	maxVerdictNoteChars      = 300
	maxBlockingLocationChars = 200
	maxBlockingEvidenceChars = 500
)

var allowedBlockingCategories = []string{"bug", "regression", "missing_requirement", "broken_test", "in_scope_security"}

type blockingIssue = domexec.BlockingIssue

type verdictInput struct {
	Risk             *domexec.DeliveryRisk `json:"risk,omitempty"`
	Verdict          string                `json:"verdict"`
	Summary          string                `json:"summary"`
	NonBlockingNotes []string              `json:"non_blocking_notes,omitempty"`
	BlockingIssues   []blockingIssue       `json:"blocking_issues,omitempty"`
}

type reviewVerdictRecord struct {
	ExecutionRef      string          `json:"execution_ref,omitempty"`
	TreeOID           string          `json:"tree_oid,omitempty"`
	BaseOID           string          `json:"base_oid,omitempty"`
	AttemptID         string          `json:"attempt_id,omitempty"`
	Verdict           string          `json:"verdict"`
	Summary           string          `json:"summary"`
	NonBlockingNotes  []string        `json:"non_blocking_notes,omitempty"`
	BlockingIssues    []blockingIssue `json:"blocking_issues,omitempty"`
	ReworkLimit       bool            `json:"rework_limit"`
	ReworkRoundsLimit int             `json:"rework_rounds_limit"`
	RoundsBefore      int             `json:"rounds_before"`
}

func validateVerdictInput(in verdictInput) (verdictInput, error) {
	if err := in.Risk.Validate(); err != nil {
		return in, err
	}
	in.Verdict = strings.TrimSpace(in.Verdict)
	in.Summary = strings.TrimSpace(in.Summary)
	if in.Verdict != "approved" && in.Verdict != "changes_requested" {
		return in, errors.New("verdict must be approved or changes_requested")
	}
	if in.Summary == "" || utf8.RuneCountInString(in.Summary) > 2000 {
		return in, errors.New("summary must be 1 to 2000 characters")
	}
	if len(in.NonBlockingNotes) > maxNonBlockingNotes {
		return in, fmt.Errorf("non_blocking_notes must have at most %d items (got %d)", maxNonBlockingNotes, len(in.NonBlockingNotes))
	}
	if len(in.NonBlockingNotes) > 0 {
		notes := make([]string, len(in.NonBlockingNotes))
		for i, raw := range in.NonBlockingNotes {
			note := strings.TrimSpace(raw)
			if note == "" {
				return in, fmt.Errorf("non_blocking_notes[%d] must not be empty", i)
			}
			if n := utf8.RuneCountInString(note); n > maxVerdictNoteChars {
				return in, fmt.Errorf("non_blocking_notes[%d] must be <= %d characters (got %d)", i, maxVerdictNoteChars, n)
			}
			notes[i] = note
		}
		in.NonBlockingNotes = notes
	}
	if in.Verdict == "approved" {
		if len(in.BlockingIssues) > 0 {
			return in, errors.New("approved verdict must not carry blocking_issues; put optional observations in non_blocking_notes instead")
		}
		return in, nil
	}
	if len(in.BlockingIssues) == 0 || len(in.BlockingIssues) > maxBlockingIssues {
		return in, fmt.Errorf("changes_requested verdict requires 1 to %d blocking_issues (got %d)", maxBlockingIssues, len(in.BlockingIssues))
	}
	issues := make([]blockingIssue, len(in.BlockingIssues))
	for i, raw := range in.BlockingIssues {
		issue := blockingIssue{
			Category: strings.TrimSpace(raw.Category),
			Location: strings.TrimSpace(raw.Location),
			Evidence: strings.TrimSpace(raw.Evidence),
		}
		if !slices.Contains(allowedBlockingCategories, issue.Category) {
			return in, fmt.Errorf("blocking_issues[%d].category %q is invalid; allowed values: %s", i, issue.Category, strings.Join(allowedBlockingCategories, ", "))
		}
		if issue.Location == "" || utf8.RuneCountInString(issue.Location) > maxBlockingLocationChars {
			return in, fmt.Errorf("blocking_issues[%d].location must be 1 to %d characters", i, maxBlockingLocationChars)
		}
		if issue.Evidence == "" || utf8.RuneCountInString(issue.Evidence) > maxBlockingEvidenceChars {
			return in, fmt.Errorf("blocking_issues[%d].evidence must be 1 to %d characters", i, maxBlockingEvidenceChars)
		}
		issues[i] = issue
	}
	in.BlockingIssues = issues
	return in, nil
}

// verdictTools offers the structured review verdict to independent review
// steps only. A responder or coordinator never reviews itself.
func (e *Engine) verdictTools(ctx context.Context, run domexec.Run, step domexec.Step) ([]contract.Tool, domtask.BudgetPolicy) {
	policy := domtask.DefaultBudgetPolicy()
	if run.CollaborationPolicy != nil {
		policy = domtask.NormalizeBudgetPolicy(*run.CollaborationPolicy)
	}
	if !isIndependentReview(step) {
		return nil, policy
	}
	if len(step.DependsOn) == 0 && step.FromStepID == "" {
		return nil, policy
	}
	var steps []domexec.Step
	if err := e.Store.Read(ctx, func(tx *store.Tx) error {
		current, err := tx.Run(run.ID)
		if err == nil {
			policy = e.effectiveCollaborationPolicy(tx, current)
		} else {
			policy = e.effectiveCollaborationPolicy(tx, run)
		}
		var readErr error
		steps, readErr = tx.Steps(run.ID)
		return readErr
	}); err != nil {
		return nil, policy
	}
	if !canSubmitReviewVerdict(step, steps) {
		return nil, policy
	}
	limitDesc := "No hard rework round limit is configured for this run; stop requesting rework once defects are resolved or further rounds would not converge, and deliver remaining disagreements honestly."
	if policy.ReworkRounds > 0 {
		limitDesc = fmt.Sprintf("After %d changes_requested rounds on the same issue the host stops further rework; deliver the remaining issues and disagreements honestly instead.", policy.ReworkRounds)
	}
	return []contract.Tool{{
		Name:        "submit_review_verdict",
		Description: "Record the structured independent review verdict. Choose 'approved' when the reviewed work is verified and needs no further rework (record style/future ideas in non_blocking_notes), or 'changes_requested' when concrete defects or missing evidence require one more bounded repair round with structured blocking_issues. " + limitDesc,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"risk": riskSchema(),
				"verdict": map[string]any{
					"type":        "string",
					"enum":        []string{"approved", "changes_requested"},
					"description": "'approved' when verified with no blocking objection; 'changes_requested' when concrete rework or verification is still needed.",
				},
				"summary": map[string]any{
					"type":        "string",
					"minLength":   1,
					"maxLength":   2000,
					"description": "Concise factual basis for this verdict.",
				},
				"non_blocking_notes": map[string]any{
					"type":     "array",
					"maxItems": maxNonBlockingNotes,
					"items": map[string]any{
						"type":      "string",
						"minLength": 1,
						"maxLength": maxVerdictNoteChars,
					},
					"description": "Optional non-blocking suggestions, style preferences, or future concerns (max 5). Use with verdict='approved' instead of forcing rework.",
				},
				"blocking_issues": map[string]any{
					"type":     "array",
					"maxItems": maxBlockingIssues,
					"items": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"category": map[string]any{
								"type":        "string",
								"enum":        allowedBlockingCategories,
								"description": "Allowed blocker category; excludes style refactors and speculative threat-model expansion.",
							},
							"location": map[string]any{
								"type":        "string",
								"minLength":   1,
								"maxLength":   maxBlockingLocationChars,
								"description": "File or symbol in the current change or its direct call chain.",
							},
							"evidence": map[string]any{
								"type":        "string",
								"minLength":   1,
								"maxLength":   maxBlockingEvidenceChars,
								"description": "Reproduced failure, concrete error path, or specific trigger condition; no purely hypothetical rejections.",
							},
						},
						"required":             []string{"category", "location", "evidence"},
						"additionalProperties": false,
					},
					"description": "Required (1-3 items) when verdict='changes_requested'; must be omitted when verdict='approved'.",
				},
			},
			"required":             []string{"verdict", "summary"},
			"additionalProperties": false,
		},
	}}, policy
}

func canSubmitReviewVerdict(step domexec.Step, steps []domexec.Step) bool {
	if !isIndependentReview(step) || step.AgentID == "" || step.AgentID == step.FromAgentID {
		return false
	}
	return slices.ContainsFunc(steps, func(s domexec.Step) bool { return s.ID == step.ID })
}

// A retry of the same PR work keeps the original reviewers and rework limit.
func reviewHistory(tx *store.Tx, run domexec.Run) ([]domexec.Step, error) {
	if run.TaskID != "" && run.TaskRevision > 0 && run.Workspace.PRModeConfigured() {
		return tx.TaskEvaluationSteps(run)
	}
	return tx.Steps(run.ID)
}

func reviewRoundCount(steps []domexec.Step, reviewerID, authorID string) int {
	rounds := 0
	for _, s := range steps {
		if s.AgentID == reviewerID && s.FromAgentID == authorID && s.ReviewVerdict == "changes_requested" {
			rounds++
		}
	}
	return rounds
}

// reviewConvergenceContext returns how many changes_requested verdicts this
// reviewer already issued against this author, plus the latest blocking_issues
// and summary so round 2+ reviews lock scope to verifying those items only.
func reviewConvergenceContext(tx *store.Tx, run domexec.Run, step domexec.Step) (priorRounds int, priorIssues []blockingIssue, priorSummary string) {
	steps, err := reviewHistory(tx, run)
	if err != nil {
		return 0, nil, ""
	}
	priorRounds = reviewRoundCount(steps, step.AgentID, step.FromAgentID)
	if priorRounds == 0 {
		return 0, nil, ""
	}
	var prior domexec.Step
	for _, s := range steps {
		if s.ID != step.ID && s.ReviewScope() == step.ReviewScope() && s.ReviewVerdict == "changes_requested" &&
			(prior.ID == "" || s.SupersedesRejection(prior)) {
			prior = s
		}
	}
	if prior.ID == "" || !prior.AudienceMeta().CanFlowTo(step.AudienceMeta()) {
		return priorRounds, nil, ""
	}
	if prior.ReviewEvidence != nil {
		return priorRounds, prior.ReviewEvidence.BlockingIssues, prior.ReviewEvidence.Summary
	}
	events, err := tx.EventsByType(prior.RunID, "review_verdict_submitted")
	if err != nil {
		return priorRounds, nil, ""
	}
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].StepID != prior.ID {
			continue
		}
		var rec reviewVerdictRecord
		if json.Unmarshal(events[i].Data, &rec) == nil {
			return priorRounds, rec.BlockingIssues, rec.Summary
		}
		break
	}
	return priorRounds, nil, ""
}

func (e *Engine) submitReviewVerdict(ctx context.Context, run domexec.Run, sender domexec.Step, raw json.RawMessage) (string, error) {
	return (&stepRuntime{engine: e, run: run, step: sender}).submitReviewVerdict(ctx, "", raw)
}

func (x *stepRuntime) submitReviewVerdict(ctx context.Context, callID string, raw json.RawMessage) (string, error) {
	e, run, sender := x.engine, x.run, x.step
	attempt := x.attemptSnapshot()
	var in verdictInput
	if err := registry.Decode(raw, &in); err != nil {
		return "", err
	}
	var err error
	in, err = validateVerdictInput(in)
	if err != nil {
		return "", err
	}
	version := e.prCandidateVersion(ctx, run)
	uncertainReview := !sender.ReadOnly && e.canSnapshotPR(run) && (x.review.version.executionRef == "" || version != x.review.version)
	if in.Verdict == "approved" && (version != x.review.version || !x.review.authorBound) {
		version = prCandidateVersion{}
	}

	var reportReads map[string]string
	if in.Verdict == "approved" && attempt.ID != "" {
		reportReads = x.completedReportReads(attempt.ID)
	}
	reachedLimit := false
	redBrakeActive := false
	reworkLimit := 0
	var enqueuedReflection bool
	var reworkSignal *struct {
		wsID, threadID, taskID, runID, summary, note string
	}
	err = e.Store.Write(ctx, func(tx *store.Tx) error {
		current, err := tx.Run(run.ID)
		if err != nil {
			return err
		}
		if current.Status != "running" {
			return errors.New("run is no longer active")
		}
		policy := e.effectiveCollaborationPolicy(tx, current)
		reworkLimit = policy.ReworkRounds
		steps, err := reviewHistory(tx, current)
		if err != nil {
			return err
		}
		idx := slices.IndexFunc(steps, func(s domexec.Step) bool { return s.RunID == run.ID && s.ID == sender.ID })
		if idx < 0 || steps[idx].Status != "running" {
			return errors.New("reviewing step is no longer running")
		}
		step := steps[idx]
		if step.AgentID != sender.AgentID || !canSubmitReviewVerdict(step, steps) {
			return errors.New("only an independent reviewer may submit a verdict")
		}
		if attempt.ID != "" && (attempt.Number != step.AttemptCount || attempt.StepID != step.ID) {
			return errors.New("the review attempt has been superseded")
		}
		if step.ReviewVerdict != "" && (step.ReviewEvidence == nil || step.ReviewEvidence.AttemptID == attempt.ID) {
			if step.ReviewVerdict == in.Verdict {
				return nil
			}
			return errors.New("a different review verdict was already recorded for this step")
		}
		roundsBefore := reviewRoundCount(steps, step.AgentID, step.FromAgentID)
		if in.Verdict == "changes_requested" && reworkLimit > 0 && roundsBefore >= reworkLimit {
			// Record the disagreement honestly instead of rewriting it to approved;
			// the anti-ping-pong valve in collaboration.go blocks further rework relays.
			reachedLimit = true
			in.Summary += fmt.Sprintf("（已达 %d 轮返工上限，保留分歧按现状交付）", reworkLimit)
		}
		if in.Verdict == "changes_requested" {
			if expState := latestCodeExpansion(tx, run.ID); expState != nil {
				if reachedLimit && expState.Level == ExpansionYellow {
					redState := *expState
					redState.StepID = step.ID
					redState.Round++
					redState.Level = ExpansionRed
					redState.Reason = "rework_limit_reached_after_yellow"
					if err := tx.AppendEvent(run.ID, step.ID, step.AgentID, "code_expansion", redState); err != nil {
						return err
					}
					if err := appendCodeExpansionBrake(tx, run.ID, step.ID, step.AgentID, current.TaskID, redState); err != nil {
						return err
					}
					redBrakeActive = true
				} else if expState.Level == ExpansionRed {
					redBrakeActive = true
				}
			}
		}
		inputs, err := loadDeliveryInstructions(tx, run)
		if err != nil {
			return err
		}
		step.ReviewVerdict = in.Verdict
		step.ReviewEvidence = &domexec.ReviewEvidence{
			Risk: in.Risk, Combination: x.combinationFor(attempt.ID), FocusDigest: reviewFocusDigest(run, inputs...),
			RecordedAt: domid.Now(),
			AttemptID:  attempt.ID, AttemptNumber: attempt.Number, Summary: in.Summary, BlockingIssues: in.BlockingIssues,
			ExecutionRef: version.executionRef, TreeOID: version.treeOID, BaseOID: version.baseOID,
		}
		steps[idx] = step
		if err := tx.SaveStep(step); err != nil {
			return err
		}
		if attempt.ID != "" {
			fact := x.review.observation(run, step, attempt.ID, callID, in)
			if len(reportReads) > 0 {
				if err := bindReportReview(tx, current, step, reportReads, &fact); err != nil {
					e.report(err)
				}
			}
			if uncertainReview {
				// Commands and native edits may leave no per-file diff source.
				// Keep the verdict, but never infer independence from a later
				// review of this same shared candidate by the same person.
				fact.State, fact.Link, fact.Independence = "unknown", "unlinked", "unknown"
				fact.Reason = domexec.ReviewCandidateUnverified
			}
			if err := tx.InsertOutcome(run.ID, fact); err != nil {
				if uncertainReview {
					return err
				}
				e.report(err)
			}
		}
		if in.Verdict == "approved" && current.TaskID != "" {
			if e.Learning != nil {
				if reworked, err := tx.TaskHasPriorChangesRequested(current.TaskID, current.TaskRevision); err == nil && reworked {
					summary := "返工后复核通过"
					if trimmed := strings.TrimSpace(in.Summary); trimmed != "" {
						summary += "：" + trimmed
					}
					reworkSignal = &struct {
						wsID, threadID, taskID, runID, summary, note string
					}{
						wsID: run.WorkspaceID, threadID: run.ThreadID,
						taskID: current.TaskID, runID: run.ID,
						summary: summary, note: strings.Join(in.NonBlockingNotes, "; "),
					}
				}
			} else if enabled, err := tx.WorkspaceReflectionEnabled(run.WorkspaceID); err == nil && enabled {
				if reworked, err := tx.TaskHasPriorChangesRequested(current.TaskID, current.TaskRevision); err == nil && reworked {
					dedupe := domid.ContentDigestJSON([]any{"rework_to_pass", current.TaskID, current.TaskRevision})
					summary := "返工后复核通过"
					if trimmed := strings.TrimSpace(in.Summary); trimmed != "" {
						summary += "：" + trimmed
					}
					_, inserted, err := tx.EnqueueReflectionJob(run.WorkspaceID, dommem.TriggerReworkToPass, dedupe, dommem.ReflectionPayload{
						WorkspaceID:    run.WorkspaceID,
						ThreadID:       run.ThreadID,
						TaskID:         current.TaskID,
						TaskRevision:   current.TaskRevision,
						RunID:          run.ID,
						Summary:        summary,
						CorrectionNote: strings.Join(in.NonBlockingNotes, "; "),
						EvidenceRefs:   []string{"run:" + run.ID, "task:" + current.TaskID},
						ExpectedKind:   "procedure",
					})
					if err == nil && inserted {
						enqueuedReflection = true
					}
				}
			}
		}
		return tx.AppendEvent(run.ID, step.ID, step.AgentID, "review_verdict_submitted", reviewVerdictRecord{
			ExecutionRef:      version.executionRef,
			TreeOID:           version.treeOID,
			BaseOID:           version.baseOID,
			AttemptID:         attempt.ID,
			Verdict:           in.Verdict,
			Summary:           in.Summary,
			NonBlockingNotes:  in.NonBlockingNotes,
			BlockingIssues:    in.BlockingIssues,
			ReworkLimit:       reachedLimit,
			ReworkRoundsLimit: reworkLimit,
			RoundsBefore:      roundsBefore,
		})
	})
	if err != nil {
		return "", err
	}
	if reworkSignal != nil && e.Learning != nil {
		_ = e.Learning.CaptureReworkToPass(context.WithoutCancel(ctx), reworkSignal.wsID, reworkSignal.threadID, reworkSignal.taskID, reworkSignal.runID, reworkSignal.summary, reworkSignal.note)
	}
	if enqueuedReflection && e.Memory != nil {
		e.Memory.NotifyReflection()
	}
	instruction := "Verdict recorded. Complete your clear user-facing review summary for this step now."
	if redBrakeActive {
		instruction = "Code expansion brake (RED) is active. Do not request another rework round; conclude delivery with a concise two-option summary (Option A: keep current implementation vs Option B: revert and simplify) without pausing for user arbitration."
	} else if reachedLimit {
		instruction = fmt.Sprintf("The %d-round rework limit is reached. Do not request another rework round. If tests pass and no high-risk security, data, or permission blocker remains, silently converge and deliver the minimal verified change with unadopted suggestions noted concisely instead of pausing for user arbitration.", reworkLimit)
	} else if in.Verdict == "approved" {
		instruction = "Verdict recorded as approved. Present your verified review summary clearly now to conclude this stage."
	}
	encoded, err := json.Marshal(map[string]any{
		"accepted":            true,
		"verdict":             in.Verdict,
		"rework_limit":        reachedLimit,
		"rework_rounds_limit": reworkLimit,
		"instruction":         instruction,
	})
	return string(encoded), err
}
