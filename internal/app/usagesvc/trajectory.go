package usagesvc

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/AcSunday/cocogem/internal/domain/execution"
	"github.com/AcSunday/cocogem/internal/domain/task"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// Trajectory reads historical scope, delivery and costs in one snapshot.
func (s *Service) Trajectory(ctx context.Context, runID string) (execution.Trajectory, error) {
	var result execution.Trajectory
	err := s.store.Read(ctx, func(tx *store.Tx) error {
		run, err := tx.Run(runID)
		if err != nil {
			return err
		}
		thread, err := tx.Thread(run.ThreadID)
		if err != nil {
			return err
		}
		if thread.WorkspaceID != run.WorkspaceID || thread.Internal {
			return store.ErrNotFound
		}
		result = execution.Trajectory{RunID: run.ID, WorkspaceID: run.WorkspaceID, ThreadID: run.ThreadID, Status: run.Status,
			TaskID: run.TaskID, TaskRevision: run.TaskRevision, EvaluationGeneration: run.EvaluationGeneration,
			ContinuedFromRun: run.ContinuedFromRun, RetryOfStepID: run.RetryOfStepID,
			SkillSnapshot: run.SkillSnapshot, SkillVersions: run.SkillVersions,
			ChainRootRunID: run.ChainRootRunID, BundleDigest: run.SkillBundleDigest,
			Steps: []execution.TraceStep{}}
		if binding, bindErr := tx.RunSkillBinding(run.ID); bindErr == nil {
			result.ChainRootRunID = binding.ChainRootRunID
			result.BundleDigest = binding.BundleDigest
		} else if !errors.Is(bindErr, store.ErrNotFound) {
			return bindErr
		}
		reads, err := tx.SkillReadEvents(runID)
		if err != nil {
			return err
		}
		result.SkillReads = reads
		result.InstructionID, err = instructionID(tx, run)
		if err != nil {
			return err
		}
		var judgments []execution.Outcome
		if run.TaskID != "" {
			tk, err := tx.Task(run.TaskID)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return err
			}
			if err == nil && tk.WorkspaceID == run.WorkspaceID && tk.ThreadID == thread.ID {
				rev, err := tx.TaskRevision(run.TaskID, run.TaskRevision)
				if err != nil && !errors.Is(err, store.ErrNotFound) {
					return err
				}
				result.Goal = rev.Goal
				records, err := tx.Completions(run.TaskID)
				if err != nil {
					return err
				}
				judgments = completionOutcomes(run, rev, records)
			}
		}
		steps, err := tx.Steps(runID)
		if err != nil {
			return err
		}
		attempts, err := tx.Attempts(runID)
		if err != nil {
			return err
		}
		inputs, err := tx.AttemptInputs(runID)
		if err != nil {
			return err
		}
		facts, err := tx.Outcomes(runID)
		if err != nil {
			return err
		}
		byID := make(map[string]*execution.AttemptInput, len(inputs))
		for i := range inputs {
			byID[inputs[i].AttemptID] = &inputs[i]
		}
		byStep := make(map[string][]execution.TraceAttempt, len(steps))
		for _, a := range attempts {
			input := byID[a.ID]
			usage := attemptUsage(a, input)
			byStep[a.StepID] = append(byStep[a.StepID], execution.TraceAttempt{
				AttemptID: a.ID, Number: a.Number, Status: a.Status, Reason: a.Reason, FailureKind: a.FailureKind,
				Model: a.Model, ResolvedModel: a.ResolvedModel, Adapter: a.Adapter, Executor: a.Executor, CLIVersion: a.CLIVersion,
				StartedAt: a.StartedAt, FinishedAt: a.FinishedAt,
				UsageKnown: usage.UsageCompleteness == "known", UsageCompleteness: usage.UsageCompleteness,
				CostKnown: usage.CostCompleteness == "known", CostCompleteness: usage.CostCompleteness, ReportedCostUSD: usage.ReportedCostUSD,
				InputTokens: usage.InputTokens, OutputTokens: usage.OutputTokens,
				CacheReadTokens: usage.CacheReadTokens, CacheCreationTokens: usage.CacheCreationTokens,
				Input: input,
			})
		}
		for _, step := range steps {
			items := byStep[step.ID]
			if items == nil {
				items = []execution.TraceAttempt{}
			}
			result.Steps = append(result.Steps, execution.TraceStep{
				StepID: step.ID, MemberID: step.AgentID, MemberName: step.AgentName, Role: step.Role, Status: step.Status,
				FromStepID: step.FromStepID, FromAttemptID: step.FromAttemptID, DependsOn: step.DependsOn, RetryOfStepID: step.RetryOfStepID, Attempts: items,
			})
		}
		result.Usage = traceUsage(run, result.Steps)
		result.Outcomes = traceOutcomes(run, steps, attempts, append(facts, judgments...))
		return nil
	})
	if err != nil {
		return execution.Trajectory{}, err
	}
	return result, nil
}

func instructionID(tx *store.Tx, run execution.Run) (string, error) {
	seen := map[string]bool{}
	for !seen[run.ID] {
		seen[run.ID] = true
		id, err := tx.InstructionID(run.ID)
		if err != nil || id != "" || run.Input.RetryOfRunID == "" {
			return id, err
		}
		prev, err := tx.Run(run.Input.RetryOfRunID)
		if errors.Is(err, store.ErrNotFound) {
			return "", nil
		}
		if err != nil {
			return "", err
		}
		if prev.ThreadID != run.ThreadID || prev.WorkspaceID != run.WorkspaceID {
			return "", nil
		}
		run = prev
	}
	return "", nil
}

func completionOutcomes(run execution.Run, rev task.TaskRevision, records []task.CompletionRecord) []execution.Outcome {
	if run.Status != "succeeded" || run.Delivery == nil {
		return nil
	}
	delivered := map[string]bool{}
	for _, id := range run.Delivery.MessageIDs {
		delivered["message:"+id] = true
	}
	for _, a := range run.Delivery.ArtifactRefs {
		delivered["artifact:"+a.ID+"@v"+strconv.Itoa(a.Version)] = true
	}
	var out []execution.Outcome
	for _, record := range records {
		if record.ViaParent || record.EvidenceProducer != "human_confirmed" || record.TaskID != run.TaskID {
			continue
		}
		matched := 0
		for _, ref := range record.CandidateRefs {
			if delivered[ref] {
				matched++
			}
		}
		if matched == 0 {
			continue
		}
		fact := execution.Outcome{Kind: "acceptance", State: "unknown", Link: "unlinked", Reason: "revision_mismatch", JudgeID: record.JudgeMemberID,
			Requirement: "required", SubjectDigest: record.SubjectDigest,
			Evidence: &execution.EvidenceRef{Kind: "completion", ID: record.ID, CreatedAt: record.CreatedAt, WorkspaceID: run.WorkspaceID, Revision: record.TaskRevision, VisibilityRef: run.ThreadID}}
		switch {
		case matched != len(record.CandidateRefs):
			fact.Link, fact.Reason = "task_only", "multiple_deliveries"
		case run.TaskRevision > 0 && run.EvaluationGeneration > 0 && run.TaskRevision == record.TaskRevision && run.EvaluationGeneration == record.EvaluationGeneration &&
			rev.Digest != "" && record.InputSnapshotDigest == rev.Digest && record.SubjectDigest != "":
			fact.Link, fact.Reason = "exact", ""
			fact.SubjectRefs = record.CandidateRefs
			target := task.Task{ID: run.TaskID, CurrentRevision: run.TaskRevision, EvaluationGeneration: run.EvaluationGeneration}
			if record.Accepted(target, rev) {
				fact.State = "passed"
			} else {
				for _, criterion := range record.Results {
					if criterion.Result == "failed" {
						fact.State = "failed"
					}
				}
			}
		}
		out = append(out, fact)
		if d := record.AutoDelivery; d != nil && fact.Link == "exact" {
			app := execution.Outcome{Kind: "application", State: "unknown", Requirement: "unknown",
				Link: "task_only", Evidence: fact.Evidence}
			switch {
			case d.PRMergeError != "":
				app.State, app.Reason = "failed", "merge_failed"
			case d.PRMerged:
				app.State, app.Reason = "passed", "merged"
			case d.AppliedFiles > 0:
				app.State, app.Reason = "passed", "applied"
			case d.Action == "mark_complete_only":
				app.State = "not_applicable"
			}
			out = append(out, app)
		}
	}
	return out
}

func elapsed(start, end string) (time.Duration, bool) {
	from, ok := parseTimestamp(start)
	to, done := parseTimestamp(end)
	if !ok || !done || to.Before(from) {
		return 0, false
	}
	return to.Sub(from), true
}

func attemptUsage(a execution.Attempt, input *execution.AttemptInput) execution.DispatchReceipt {
	var total execution.DispatchReceipt
	if input != nil && len(input.Dispatches) > 0 {
		hasReports := false
		for _, d := range input.Dispatches {
			hasReports = hasReports || d.UsageCompleteness != "" || d.CostCompleteness != ""
			total.AddUsage(d)
		}
		if hasReports {
			return total
		}
	}
	// Old attempts lack separate reports. Keep the amount without inferring
	// complete coverage when one attempt dispatched more than once.
	total.InputTokens, total.OutputTokens = a.InputTokens, a.OutputTokens
	total.CacheReadTokens, total.CacheCreationTokens = a.CacheReadTokens, a.CacheCreationTokens
	total.UsageCompleteness, total.CostCompleteness = a.UsageCompleteness, "unknown"
	if a.UsageKnown {
		total.UsageCompleteness = "known"
	}
	if a.CostKnown {
		total.CostCompleteness, total.ReportedCostUSD = "known", a.ReportedCostUSD
	}
	if input != nil && len(input.Dispatches) > 1 {
		if a.UsageKnown {
			total.UsageCompleteness = "partial"
		}
		if a.CostKnown {
			total.CostCompleteness = "partial"
		}
	}
	return total
}

func traceUsage(run execution.Run, steps []execution.TraceStep) execution.TraceUsage {
	var out execution.TraceUsage
	if d, ok := elapsed(run.CreatedAt, run.FinishedAt); ok {
		out.WallMS = new(d.Milliseconds())
	}
	var total time.Duration
	known := true
	for _, step := range steps {
		for _, a := range step.Attempts {
			out.Attempts++
			if a.UsageKnown {
				out.UsageKnown++
			}
			if a.CostKnown {
				out.CostKnown++
			}
			if a.CostKnown || a.CostCompleteness == "partial" {
				out.CostReported++
				out.ReportedCostUSD += a.ReportedCostUSD
			}
			if a.Input != nil {
				for _, d := range a.Input.Dispatches {
					out.Dispatches++
					if d.UsageCompleteness == "known" {
						out.DispatchUsageKnown++
					}
					if d.CostCompleteness == "known" {
						out.DispatchCostKnown++
					}
				}
			}
			d, ok := elapsed(a.StartedAt, a.FinishedAt)
			known = known && ok
			total += d
		}
	}
	if known && out.Attempts > 0 {
		out.AttemptMS = new(total.Milliseconds())
	}
	return out
}

func traceOutcomes(run execution.Run, steps []execution.Step, attempts []execution.Attempt, facts []execution.Outcome) []execution.Outcome {
	// Keep internal proof of tool activity out of the visible review results.
	facts = slices.DeleteFunc(facts, func(f execution.Outcome) bool { return f.Kind == execution.ToolScopeOutcome })
	statuses := make(map[string]string, len(attempts))
	byStep := make(map[string][]execution.Attempt)
	for _, a := range attempts {
		statuses[a.ID] = a.Status
		byStep[a.StepID] = append(byStep[a.StepID], a)
	}
	judged := map[string]bool{}
	present := map[string]bool{}
	for i := range facts {
		f := &facts[i]
		if f.Kind == "review" || f.Kind == "qa" {
			judged[f.AttemptID] = true
		}
		if (f.Kind == "qa" || f.Kind == "review") && f.State == "approved" && statuses[f.AttemptID] != "succeeded" {
			f.State = "unknown"
			f.Reason = "incomplete_attempt"
		}
		present[f.Kind] = true
	}
	for _, step := range steps {
		kind := "review"
		switch step.Role {
		case "qa":
			kind = "qa"
		case "reviewer", "critic":
		default:
			continue
		}
		present[kind] = true
		items := byStep[step.ID]
		if len(items) == 0 {
			items = []execution.Attempt{{Status: step.Status}}
		}
		for _, a := range items {
			if a.ID != "" && judged[a.ID] {
				continue
			}
			gap := execution.Outcome{Kind: kind, StepID: step.ID, AttemptID: a.ID, JudgeID: step.AgentID,
				Requirement: "requested", Link: "unlinked", State: "unknown", Reason: "no_evidence"}
			if a.Status == "running" || a.Status == "pending" || a.Status == "queued" {
				gap.State = "pending"
			}
			facts = append(facts, gap)
		}
	}
	for _, kind := range []string{"test", "review", "qa", "acceptance", "application", "correction"} {
		if present[kind] {
			continue
		}
		gap := execution.Outcome{Kind: kind, State: "unknown", Link: "unlinked", Reason: "no_evidence", Requirement: "unknown"}
		switch {
		case kind == "acceptance" && run.TaskID == "":
			gap.State, gap.Reason, gap.Requirement = "not_applicable", "no_task", "none"
		case kind == "acceptance" && run.Status == "succeeded" && run.EvaluationGeneration > 0:
			gap.State, gap.Reason, gap.Requirement = "pending", "no_matching_decision", "required"
		}
		facts = append(facts, gap)
	}
	return facts
}
