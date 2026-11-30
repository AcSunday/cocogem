package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/AcSunday/cocogem/internal/skills"
	"github.com/AcSunday/cocogem/internal/store"
	"github.com/AcSunday/cocogem/internal/tools"
	w "github.com/AcSunday/cocogem/internal/workspace"
)

// MaxActiveRuns is the baseline queue capacity ceiling; Engine.MaxActiveRunsLimit
// scales it upward when cross-conversation concurrency is increased.
const MaxActiveRuns = 200

// ErrQueueFull lets the HTTP boundary keep queue exhaustion distinct from
// other retry validation failures.
var ErrQueueFull = errors.New("执行队列已满")

// Retry queues a new run from the same accepted input as a failed or canceled
// run. It never revives the old attempt history: the source run stays terminal,
// and the retry is linked through Input.RetryOfRunID.
func (e *Engine) Retry(ctx context.Context, id string) (w.Run, error) {
	return e.retry(ctx, id, "", "")
}

// RetryStep retries one failed member step, preserving successful upstream work
// and replacing that member's unfinished reply in the conversation. A stable
// request key also deduplicates responses lost after execution settled.
func (e *Engine) RetryStep(ctx context.Context, id, stepID, requestKey string) (w.Run, error) {
	if stepID == "" || len(requestKey) < 16 || len(requestKey) > 100 {
		return w.Run{}, errors.New("a failed step and a stable retry request key are required")
	}
	return e.retry(ctx, id, stepID, requestKey)
}

func (e *Engine) retry(ctx context.Context, id, stepID, requestKey string) (w.Run, error) {
	var source w.Run
	if err := e.Store.Read(ctx, func(tx *store.Tx) error {
		var err error
		source, err = tx.Run(id)
		if err != nil {
			return err
		}
		_, err = tx.Thread(source.ThreadID)
		return err
	}); err != nil {
		return source, err
	}
	if source.Status != "failed" && source.Status != "canceled" {
		return source, w.ErrConflict
	}
	if e.Model == nil && len(e.Runners) == 0 && e.Fallback == nil {
		return source, errors.New("model is unavailable; cannot retry")
	}
	requestHash := contentDigest(id + ":" + stepID)

	var retried w.Run
	err := e.Store.Write(ctx, func(tx *store.Tx) error {
		current, err := tx.Run(id)
		if err != nil {
			return err
		}
		if _, err := tx.Thread(current.ThreadID); err != nil {
			return err
		}
		if requestKey != "" {
			previous, hash, err := tx.Idempotent(current.ThreadID, "member-retry-"+requestKey)
			if err == nil {
				if hash != requestHash {
					return w.ErrConflict
				}
				retried = previous
				return nil
			}
			if !errors.Is(err, store.ErrNotFound) {
				return err
			}
		}
		if current.Status != "failed" && current.Status != "canceled" {
			return w.ErrConflict
		}
		thread, err := tx.Thread(current.ThreadID)
		if err != nil {
			return err
		}
		if stepID != "" {
			history, err := tx.Runs(current.ThreadID)
			if err != nil {
				return err
			}
			for _, previous := range history {
				if previous.Input.RetryOfRunID == current.ID && previous.RetryOfStepID == stepID {
					retried = previous
					return nil
				}
			}
		}
		workspace, err := tx.Workspace(current.WorkspaceID)
		if err != nil {
			return err
		}
		active, err := tx.Active()
		if err != nil {
			return err
		}
		for _, other := range active {
			if other.ThreadID != current.ThreadID {
				continue
			}
			// Repeated clicks while the retry is queued return the accepted run
			// instead of creating duplicates.
			if other.Input.RetryOfRunID == current.ID && other.RetryOfStepID == stepID {
				retried = other
				return nil
			}
			return w.ErrConflict
		}
		if len(active) >= e.MaxActiveRunsLimit() {
			return ErrQueueFull
		}
		agents, err := tx.Agents(workspace.ID)
		if err != nil {
			return err
		}
		input := effectiveInput(current)
		input.RetryOfRunID = current.ID
		if strings.TrimSpace(input.Message) == "" || len([]rune(input.Message)) > 16000 {
			return errors.New("问题必须为 1–16000 个字符")
		}
		if len(input.SourceURLs) > 10 || len(input.ArtifactRefs) > 5 {
			return errors.New("资料引用过多")
		}
		for _, u := range input.SourceURLs {
			if _, err := tools.ValidateURL(u); err != nil {
				return err
			}
		}
		for _, ref := range input.ArtifactRefs {
			artifact, err := tx.Artifact(ref.ID, ref.Version)
			if err != nil || artifact.ThreadID != thread.ID {
				return errors.New("产物引用不属于当前会话")
			}
		}
		runID := w.NewID()
		var steps []w.Step
		planningRetry := false
		if stepID == "" {
			steps, err = Plan(runID, input, agents)
		} else {
			planningRetry, err = retriesPlanningStep(tx, current, stepID)
			if err != nil {
				return err
			}
			attempts, readErr := tx.Attempts(current.ID)
			if readErr != nil {
				return readErr
			}
			if err := e.verifyResumeProcesses(attempts); err != nil {
				return err
			}
			steps, err = retryStepPlan(tx, runID, current, stepID)
			if err == nil {
				// The retried member's unfinished reply is replaced by the new
				// attempt's message; completed peers keep their exact records.
				err = tx.DeleteUnfinishedStepMessages(current.ID, stepID)
			}
		}
		if err != nil {
			return err
		}
		policy := e.EffectiveLimits()
		var collabPolicy *w.BudgetPolicy
		if current.CollaborationPolicy != nil {
			copied := w.NormalizeBudgetPolicy(*current.CollaborationPolicy)
			collabPolicy = &copied
		} else if current.TaskID == "" {
			if settings, settingsErr := tx.Settings(); settingsErr == nil {
				copied := w.NormalizeBudgetPolicy(settings.CollaborationBudget)
				collabPolicy = &copied
			}
		}
		coordinatorID := thread.CoordinatorID
		if coordinatorID == "" {
			coordinatorID = current.CoordinatorID
		}
		issueID := current.BudgetIssueID
		if issueID == "" {
			issueID = current.ID
		}
		run := w.Run{
			ID:               runID,
			WorkspaceID:      workspace.ID,
			Workspace:        workspace,
			ThreadID:         thread.ID,
			Input:            input,
			Routing:          current.Routing,
			RetryOfStepID:    stepID,
			Status:           "queued",
			CreatedAt:        w.Now(),
			CoordinatorID:    coordinatorID,
			SkillVersions:    map[string]string{},
			TaskID:           current.TaskID,
			TaskIntake:       current.TaskIntake && current.TaskID == "",
			TaskRevision:     current.TaskRevision,
			PolicyVersion:    current.PolicyVersion,
			BudgetAccountID:  current.BudgetAccountID,
			GrantSnapshot:    current.GrantSnapshot,
			InputDigest:      current.InputDigest,
			ContinuedFromRun: current.ID,
			BudgetIssueID:    issueID,
			// The user asked for this retry. It keeps the task revision and the
			// root budget account, but it is not an automatic continuation: the
			// continuation, repair-round and no-progress limits bound only what
			// the host starts by itself.
			AutomaticContinuation: false,
			WriteBranch:           current.WriteBranch,
			Delivery:              &w.Delivery{MessageIDs: []string{}, ArtifactRefs: []w.ArtifactRef{}},
			ExecutionPolicy: &w.ExecutionPolicy{
				RunTimeout:    policy.RunTimeout,
				StepTimeout:   policy.StepTimeout,
				FirstResponse: policy.FirstResponse,
				Stall:         policy.Stall,
				StallAction:   policy.StallAction,
			},
			CollaborationPolicy: collabPolicy,
		}
		if stepID != "" {
			run.Routing.Explanation = "重试指定失败成员，保留已完成的工作"
			// Only the coordinator's own planning step keeps the routing that
			// lets it choose a method; every other retried member is assigned.
			run.Routing.Decision = "assign"
			if planningRetry {
				run.Routing.Decision = "discuss"
			}
		}
		if err := tx.ReserveTaskRun(&run); err != nil {
			return err
		}
		for _, skill := range skills.ListFor(workspace.Root) {
			if workspace.SkillIDs == nil || slices.Contains(workspace.SkillIDs, skill.ID) {
				run.SkillVersions[skill.ID] = skill.Version
			}
		}
		run.SkillSnapshot, err = skills.SnapshotHashFor(workspace.Root, workspace.SkillIDs)
		if err != nil {
			return err
		}
		for _, step := range steps {
			index := slices.IndexFunc(agents, func(agent w.Agent) bool { return agent.ID == step.AgentID })
			if index < 0 {
				return errors.New("selected member is unavailable")
			}
			member := agents[index]
			if !slices.ContainsFunc(run.Agents, func(agent w.Agent) bool { return agent.ID == member.ID }) {
				run.Agents = append(run.Agents, member)
			}
			if !slices.Contains(thread.AgentIDs, member.ID) {
				thread.AgentIDs = append(thread.AgentIDs, member.ID)
			}
		}
		// A run reaches teammates through handoffs, so its retry needs the whole
		// conversation roster a new submission would get.
		for _, member := range agents {
			if !member.Disabled && slices.Contains(thread.AgentIDs, member.ID) && !slices.ContainsFunc(run.Agents, func(agent w.Agent) bool { return agent.ID == member.ID }) {
				run.Agents = append(run.Agents, member)
			}
		}
		if len(thread.AgentIDs) > w.MaxThreadMembers {
			return fmt.Errorf("会话不能超过 %d 个成员", w.MaxThreadMembers)
		}
		thread.UpdatedAt = w.Now()
		thread.Revision++
		if err := tx.SaveThread(thread); err != nil {
			return err
		}
		if err := prepareRetryContext(tx, &run); err != nil {
			return err
		}
		body, err := json.Marshal(input)
		if err != nil {
			return err
		}
		key := "retry-" + current.ID + "-" + w.NewID()
		hash := contentDigest(string(body))
		if requestKey != "" {
			key, hash = "member-retry-"+requestKey, requestHash
		}
		if err := tx.InsertRun(run, key, hash); err != nil {
			return err
		}
		for _, step := range steps {
			if err := tx.SaveStep(step); err != nil {
				return err
			}
		}
		retried = run
		return tx.AppendEvent(run.ID, "", "", "run_queued", run)
	})
	if err != nil {
		return source, err
	}
	return retried, nil
}
