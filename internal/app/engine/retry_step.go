package engine

import (
	"errors"
	"fmt"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"slices"

	// retryOrigin follows a step back through earlier member retries to the step
	// its retry chain started from, together with that step's run and plan. Retry
	// runs queued before a retried step kept its place recorded it as an assigned,
	// stand-alone repair, so what a step may do is read from its origin.
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
)

func retryOrigin(tx *store.Tx, run domexec.Run, steps []domexec.Step, step domexec.Step) (domexec.Run, []domexec.Step, domexec.Step, error) {
	visited := map[string]bool{run.ID + ":" + step.ID: true}
	for {
		if step.RetryOfStepID == "" || run.Input.RetryOfRunID == "" {
			break
		}
		previous, err := tx.Run(run.Input.RetryOfRunID)
		if err != nil {
			return run, steps, step, err
		}
		if previous.ThreadID != run.ThreadID {
			break
		}
		previousSteps, err := tx.Steps(previous.ID)
		if err != nil {
			return run, steps, step, err
		}
		index := slices.IndexFunc(previousSteps, func(s domexec.Step) bool { return s.ID == step.RetryOfStepID })
		if index < 0 {
			break
		}
		key := previous.ID + ":" + previousSteps[index].ID
		if visited[key] {
			break
		}
		visited[key] = true
		run, steps, step = previous, previousSteps, previousSteps[index]
	}
	return run, steps, step, nil
}

// retriesPlanningStep reports whether the failed step is, at its origin, the
// coordinator's root step of an unaddressed run. Its retry may still organise
// follow-up work, exactly as the step it replaces could.
func retriesPlanningStep(tx *store.Tx, source domexec.Run, stepID string) (bool, error) {
	steps, err := tx.Steps(source.ID)
	if err != nil {
		return false, err
	}
	index := slices.IndexFunc(steps, func(step domexec.Step) bool { return step.ID == stepID })
	if index < 0 {
		return false, nil
	}
	run, _, step, err := retryOrigin(tx, source, steps, steps[index])
	if err != nil {
		return false, err
	}
	return planningRoot(run, step), nil
}

// onDeliveryChain reports whether step is a member of one of its plan's
// free-run delivery chains.
func onDeliveryChain(steps []domexec.Step, step domexec.Step) bool {
	for _, root := range steps {
		if !freeRoot(root) {
			continue
		}
		if slices.ContainsFunc(deliveryChain(steps, root), func(member domexec.Step) bool { return member.ID == step.ID }) {
			return true
		}
	}
	return false
}

func retryStepPlan(tx *store.Tx, runID string, source domexec.Run, stepID string) ([]domexec.Step, error) {
	previous, err := tx.Steps(source.ID)
	if err != nil {
		return nil, err
	}
	byID := map[string]domexec.Step{}
	for _, step := range previous {
		byID[step.ID] = step
	}
	target, ok := byID[stepID]
	if !ok {
		return nil, errors.New("只能重试本轮中失败、已停止或未启动的成员步骤")
	}
	results := map[string]domexec.Step{}
	for _, step := range previous {
		if step.Status == "succeeded" {
			results[step.ID] = step
		}
	}
	history, err := tx.Runs(source.ThreadID)
	if err != nil {
		return nil, err
	}
	for _, repair := range history {
		if repair.Input.RetryOfRunID != source.ID || repair.RetryOfStepID == "" || repair.Status != "succeeded" {
			continue
		}
		completed, err := tx.Steps(repair.ID)
		if err != nil {
			return nil, err
		}
		for _, step := range completed {
			if original, exists := byID[step.RetryOfStepID]; exists && step.Status == "succeeded" {
				original.Status = "succeeded"
				byID[original.ID], results[original.ID] = original, step
			}
		}
	}
	target = byID[stepID]
	switch target.Status {
	case "failed", "canceled":
	case "skipped":
		if source.Status != "failed" && source.Status != "canceled" {
			return nil, errors.New("只能重试本轮中失败、已停止或未启动的成员步骤")
		}
		for _, dep := range target.DependsOn {
			if byID[dep].Status != "succeeded" {
				return nil, errors.New("该成员的上游步骤尚未成功，请先重试上游失败成员")
			}
		}
	default:
		return nil, errors.New("只能重试本轮中失败、已停止或未启动的成员步骤")
	}
	selected := map[string]string{stepID: domid.NewID()}
	for changed := true; changed; {
		changed = false
		for _, step := range previous {
			if selected[step.ID] != "" || byID[step.ID].Status != "skipped" && byID[step.ID].Status != "pending" {
				continue
			}
			related, ready := false, true
			for _, id := range step.DependsOn {
				related = related || selected[id] != ""
				ready = ready && (selected[id] != "" || byID[id].Status == "succeeded")
			}
			if related && ready {
				selected[step.ID], changed = domid.NewID(), true
			}
		}
	}
	messages, err := tx.MessagesMetadata(source.ThreadID)
	if err != nil {
		return nil, err
	}
	artifacts, err := tx.ArtifactsMetadata(source.ThreadID)
	if err != nil {
		return nil, err
	}
	out := []domexec.Step{}
	for _, old := range previous {
		if selected[old.ID] == "" {
			continue
		}
		step := old
		step.ID, step.RunID, step.Status = selected[old.ID], runID, "pending"
		step.RetryOfStepID = old.ID
		step.ReviewVerdict, step.ReviewEvidence = "", nil
		step.ResourceWait, step.Reassignment = nil, nil
		step.Error, step.FailureKind, step.StartedAt, step.DeadlineAt, step.AttemptCount = "", "", "", "", 0
		step.ContextRefs, step.DependsOn = slices.Clone(old.ContextRefs), nil
		step.VisibleTo = slices.Clone(old.VisibleTo)
		step.FromStepID, step.ContinuationID = selected[old.FromStepID], selected[old.ContinuationID]
		for _, dep := range old.DependsOn {
			if mapped := selected[dep]; mapped != "" {
				step.DependsOn = append(step.DependsOn, mapped)
				continue
			}
			if byID[dep].Status != "succeeded" {
				return nil, errors.New("该成员的上游步骤尚未成功，请先重试上游失败成员")
			}
			if dep == source.TaskPromotionStepID {
				continue
			}
			result := results[dep]
			for _, message := range messages {
				if message.RunID == result.RunID && message.StepID == result.ID && message.Status == "completed" && message.VisibleToMember(step.AgentID) && !slices.Contains(step.ContextRefs, message.ID) {
					step.ContextRefs = append(step.ContextRefs, message.ID)
				}
			}
			for _, artifact := range artifacts {
				ref := fmt.Sprintf("%s@%d", artifact.ID, artifact.Version)
				if artifact.RunID == result.RunID && artifact.StepID == result.ID && artifact.VisibleToMember(step.AgentID) && !slices.Contains(step.ContextRefs, ref) {
					step.ContextRefs = append(step.ContextRefs, ref)
				}
			}
		}
		out = append(out, step)
	}
	if true {
		// A free run has no fixed plan to fall back on: whatever the failed step
		// still had to organise or deliver happens through the retry itself. A
		// replanned step whose predecessor is kept as-is therefore keeps the
		// place its origin had: a root stays a root, and any other member of a
		// delivery chain heads the retry's chain.
		chainMember := func(step domexec.Step) (domexec.Step, bool, error) {
			_, originSteps, origin, err := retryOrigin(tx, source, previous, step)
			if err != nil {
				return domexec.Step{}, false, err
			}
			return origin, onDeliveryChain(originSteps, origin), nil
		}
		for i := range out {
			if out[i].FromStepID != "" {
				continue
			}
			origin, member, err := chainMember(byID[out[i].RetryOfStepID])
			if err != nil {
				return nil, err
			}
			if !member {
				continue
			}
			out[i].Kind = kindRetryRoot
			if origin.Kind == "" {
				out[i].Kind = ""
			}
		}
		follow, ok, err := repairedResultContinuation(runID, target, selected[stepID], byID, results, chainMember, messages, artifacts)
		if err != nil {
			return nil, err
		}
		if ok && selected[follow.RetryOfStepID] == "" {
			for i := range out {
				if out[i].ID == selected[stepID] {
					out[i].ContinuationID = follow.ID
				}
			}
			out = append(out, follow)
		}
	}
	// A partial repair can finish its member's reply while another independent
	// member is still failed; it must not claim the entire workflow completed.
	if len(finalSteps(source.Input, out)) == 0 {
		for i := range out {
			if !slices.ContainsFunc(out, func(s domexec.Step) bool { return slices.Contains(s.DependsOn, out[i].ID) }) {
				out[i].Kind = kindRetryResult
			}
		}
	}
	for i, step := range out {
		if !isIndependentReview(step) || step.FromStepID != "" || len(step.ContextRefs) == 0 {
			continue
		}
		old := byID[step.RetryOfStepID]
		out[i].FromStepID = old.FromStepID
		if upstream, ok := results[old.FromStepID]; ok && upstream.ID != old.FromStepID {
			out[i].FromStepID, out[i].FromAgentID, out[i].FromAttemptID = upstream.ID, upstream.AgentID, ""
		}
	}
	return out, nil
}

// repairedResultPrompt is the instruction of the continuation that receives a
// repaired delegated result.
const repairedResultPrompt = "此前失败的成员任务已补跑并返回结果。结合你此前已交付的内容继续完成用户原始目标：如实更新受该结果影响的结论与交付物；只有确实需要时才从当前名册选择后续成员，否则直接交付。不要重复已完成的委派，也不要为确认收到而创建新任务。"

// repairedResultContinuation returns the delegator's follow-up for a repaired
// delegated task. A delegated member reports to the member that delegated it;
// when that member's continuation already settled on the failure, nothing else
// would read the repaired result, so it goes back in a fresh continuation. A
// continuation that never ran is replanned by the caller instead.
func repairedResultContinuation(runID string, target domexec.Step, repairedID string, byID, results map[string]domexec.Step, chainMember func(domexec.Step) (domexec.Step, bool, error), messages []domconv.Message, artifacts []domconv.Artifact) (domexec.Step, bool, error) {
	if target.Kind != "handoff" || target.ContinuationID == "" {
		return domexec.Step{}, false, nil
	}
	settled, ok := byID[target.ContinuationID]
	if !ok || settled.Status != "succeeded" {
		return domexec.Step{}, false, nil
	}
	follow := domexec.Step{
		ID: domid.NewID(), RunID: runID, AgentID: settled.AgentID, AgentName: settled.AgentName,
		Role: settled.Role, Instruction: repairedResultPrompt, DependsOn: []string{repairedID},
		Status: "pending", Kind: kindRetryResult, RetryOfStepID: settled.ID, Depth: settled.Depth,
	}
	follow.ApplyAudience(settled.AudienceMeta())
	if _, member, err := chainMember(settled); err != nil {
		return domexec.Step{}, false, err
	} else if member {
		follow.Kind = kindRetryRoot
	}
	// The delegator reads its own newest reply, so a second repaired member
	// builds on the first repair instead of the reply that repair replaced.
	latest := results[settled.ID]
	for _, message := range messages {
		if message.RunID == latest.RunID && message.StepID == latest.ID && message.Status == "completed" {
			follow.ContextRefs = append(follow.ContextRefs, message.ID)
		}
	}
	for _, artifact := range artifacts {
		if artifact.RunID == latest.RunID && artifact.StepID == latest.ID {
			follow.ContextRefs = append(follow.ContextRefs, fmt.Sprintf("%s@%d", artifact.ID, artifact.Version))
		}
	}
	return follow, true, nil
}
