package engine

import (
	"errors"
	"slices"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/app/admission"
	appctx "github.com/AcSunday/cocogem/internal/context"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func (e *Engine) resourceWait(run domexec.Run, step domexec.Step, attempt domexec.Attempt, replaySafe bool) *domtask.ResourceWait {
	if run.TaskID == "" {
		return nil
	}
	wait := &domtask.ResourceWait{
		RunID: run.ID, PendingStepRef: step.ID, AgentID: step.AgentID, PriorAttemptRef: attempt.ID,
		ObservedAt: attempt.FinishedAt, Reason: attempt.FailureKind, BudgetRef: run.BudgetAccountID,
		InputDigest: run.InputDigest, EvidenceRefs: slices.Clone(step.ContextRefs),
		Source: "adapter", Provider: attempt.Executor,
		RetryAllowed: replaySafe && attempt.Recovery != recoveryProcessUncertain && attempt.Status != "uncertain",
	}
	switch contract.FailureKind(attempt.FailureKind) {
	case contract.FailureQuotaExhausted:
		wait.Remaining = new(int)
		wait.ResumeCondition = "原订阅额度恢复后重试"
	case contract.FailureQuota:
		wait.ResumeCondition = "解除限流或确认订阅额度恢复后重试"
	case contract.FailureNetwork, contract.FailureProviderTransient:
		wait.ResumeCondition = "网络和服务恢复后重试"
	case "connection_blocked", "capability_blocked", contract.FailureAuthentication, contract.FailureModelUnavailable:
		wait.ResumeCondition = "确认原连接和模型可用后重试"
	default:
		return nil
	}
	if !wait.RetryAllowed {
		wait.ResumeCondition = "上次调用可能已产生效果，需先核对，不能重复执行"
	}
	return wait
}

func matchRetryRecipient(tx *store.Tx, retry domexec.Run, replacementID string) error {
	steps, err := tx.Steps(retry.ID)
	if err != nil {
		return err
	}
	for _, step := range steps {
		if step.RetryOfStepID != retry.RetryOfStepID {
			continue
		}
		if step.Reassignment == nil && replacementID == "" || step.Reassignment != nil && step.Reassignment.ToAgentID == replacementID {
			return nil
		}
	}
	return domid.ErrConflict
}

func (e *Engine) authorizeResourceRetry(tx *store.Tx, source domexec.Run, plan []domexec.Step, stepID, replacementID string) (*domtask.ResourceWait, error) {
	steps, err := tx.Steps(source.ID)
	if err != nil {
		return nil, err
	}
	target := slices.IndexFunc(steps, func(step domexec.Step) bool { return step.ID == stepID })
	if target < 0 {
		return nil, domid.ErrConflict
	}
	old := steps[target]
	wait := old.ResourceWait
	if wait == nil {
		if replacementID != "" {
			return nil, domid.ErrConflict
		}
		return nil, nil
	}
	if !wait.RetryAllowed {
		return nil, ErrRecoveryUncertain
	}
	task, err := tx.Task(source.TaskID)
	if err != nil {
		return nil, err
	}
	if task.CurrentRevision != source.TaskRevision || task.BudgetAccountID != wait.BudgetRef ||
		task.Status != "waiting" || task.ResourceWait == nil || task.ResourceWait.RunID != source.ID {
		return nil, domid.ErrConflict
	}
	attempts, err := tx.StepAttempts(stepID)
	if err != nil {
		return nil, err
	}
	if len(attempts) == 0 || attempts[len(attempts)-1].ID != wait.PriorAttemptRef {
		return nil, domid.ErrConflict
	}
	idx := slices.IndexFunc(plan, func(step domexec.Step) bool { return step.RetryOfStepID == stepID })
	if idx < 0 {
		return nil, domid.ErrConflict
	}
	retry := &plan[idx]
	if retry.RetryConnectionID == "" && attempts[len(attempts)-1].Status != "blocked" {
		retry.RetryConnectionID = attempts[len(attempts)-1].ConnectionID
	}
	if source.ExecutionRef != "" {
		candidate, err := tx.UnappliedExecutionForTask(source.TaskID)
		if err != nil || candidate.ID != source.ExecutionRef || candidate.Path != source.ExecutionRoot || candidate.Status != "completed" {
			return nil, domid.ErrConflict
		}
	}
	if replacementID != "" {
		if !slices.Contains(wait.ReplacementAgentIDs, replacementID) {
			return nil, domid.ErrConflict
		}
		approved, err := e.replacements(tx, source, old, attempts[len(attempts)-1])
		if err != nil {
			return nil, err
		}
		if !slices.Contains(approved, replacementID) {
			return nil, domid.ErrConflict
		}
		retry.AgentID = replacementID
		retry.Reassignment = &domtask.Reassignment{FromAgentID: old.AgentID, ToAgentID: replacementID, Authorization: "user_step_retry"}
	}
	thread, err := tx.Thread(source.ThreadID)
	if err != nil {
		return nil, err
	}
	for i := range plan {
		member, err := tx.WorkspaceAgent(source.WorkspaceID, plan[i].AgentID)
		if err != nil || !slices.Contains(thread.AgentIDs, member.ID) || !eligibleMember(source, member) {
			return nil, domid.ErrConflict
		}
		if err := e.validateMember(tx, source, member.ID); err != nil {
			return nil, err
		}
		plan[i].AgentName = member.DisplayName
	}
	if err := validateWaitEvidence(tx, source, *retry, attempts[len(attempts)-1]); err != nil {
		return nil, err
	}
	return wait, nil
}

func eligibleMember(run domexec.Run, member domws.Agent) bool {
	return !member.Disabled && slices.ContainsFunc(run.Agents, func(prev domws.Agent) bool {
		return prev.ID == member.ID && !prev.Disabled && prev.Executor == member.Executor && prev.Model == member.Model && prev.ThinkingLevel == member.ThinkingLevel &&
			prev.Revision == member.Revision
	})
}

func validateWaitEvidence(tx *store.Tx, run domexec.Run, step domexec.Step, attempt domexec.Attempt) error {
	if !run.Input.UserAudienceMeta().VisibleToMember(step.AgentID) || !step.AudienceMeta().VisibleToMember(step.AgentID) {
		return domid.ErrConflict
	}
	for _, ref := range run.Input.ArtifactRefs {
		artifact, err := tx.Artifact(ref.ID, ref.Version)
		if err != nil || artifact.ThreadID != run.ThreadID || !artifact.VisibleToMember(step.AgentID) {
			return domid.ErrConflict
		}
	}
	for _, id := range append(slices.Clone(attempt.SourceIDs), run.Input.SourceIDs...) {
		source, err := tx.Source(id)
		if err != nil {
			return err
		}
		ok, err := appctx.SourceVisibleToStep(tx, run, step, source)
		if err != nil || !ok {
			return domid.ErrConflict
		}
	}
	if len(step.ContextRefs) > 0 {
		in := handoffInput{TargetAgentID: step.AgentID, Role: step.Role, ContextRefs: step.ContextRefs}
		return validateContextRefs(tx, run, step, in, step.AudienceMeta())
	}
	return nil
}

// replacements is called both when projecting choices and when accepting one.
// A member change never grants a change of connection, model or disclosure.
func (e *Engine) replacements(tx *store.Tx, run domexec.Run, step domexec.Step, attempt domexec.Attempt) ([]string, error) {
	if step.ResourceWait == nil || !step.ResourceWait.RetryAllowed || step.BlindBatchID != "" {
		return nil, nil
	}
	thread, err := tx.Thread(run.ThreadID)
	if err != nil {
		return nil, err
	}
	input := run.Input
	if run.Routing.Decision == "discuss" {
		// Admission materializes the default coordinator into Targets.
		input.Targets = nil
	}
	routing, err := admission.ResolveRouting(input, thread, run.Agents)
	if err != nil || routing.Decision == "clarify" || routing.Decision == "assign" && slices.Contains(routing.Targets, step.AgentID) ||
		run.Routing.Decision == "assign" && slices.Contains(run.Routing.Targets, step.AgentID) {
		return nil, nil
	}
	original := slices.IndexFunc(run.Agents, func(a domws.Agent) bool { return a.ID == step.AgentID })
	if original < 0 {
		return nil, nil
	}
	pinned := run.Agents[original]
	excluded := map[string]bool{step.AgentID: true, step.FromAgentID: true}
	if isIndependentReview(step) {
		runs, err := tx.TaskRuns(run.TaskID)
		if err != nil {
			return nil, err
		}
		for _, r := range runs {
			prior, err := tx.Steps(r.ID)
			if err != nil {
				return nil, err
			}
			for _, s := range prior {
				if s.AttemptCount > 0 || s.Status == "succeeded" || s.Status == "running" || isIndependentReview(s) {
					excluded[s.AgentID] = true
				}
			}
		}
	}
	var ids []string
	for _, id := range thread.AgentIDs {
		if excluded[id] {
			continue
		}
		member, err := tx.WorkspaceAgent(run.WorkspaceID, id)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !eligibleMember(run, member) || member.Executor != pinned.Executor || member.Model != pinned.Model ||
			member.ThinkingLevel != pinned.ThinkingLevel ||
			slices.ContainsFunc(pinned.Capabilities, func(c string) bool { return !slices.Contains(member.Capabilities, c) }) {
			continue
		}
		candidate := step
		candidate.AgentID = id
		if e.validateMember(tx, run, id) == nil && validateWaitEvidence(tx, run, candidate, attempt) == nil {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func (e *Engine) saveResourceWait(tx *store.Tx, run domexec.Run, step domexec.Step, attempt domexec.Attempt) error {
	if step.ResourceWait == nil {
		return nil
	}
	ids, err := e.replacements(tx, run, step, attempt)
	if err != nil {
		return err
	}
	step.ResourceWait.ReplacementAgentIDs = ids
	return tx.AppendEvent(run.ID, step.ID, step.AgentID, "resource_wait", step.ResourceWait)
}
