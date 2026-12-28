package engine

import (
	"context"
	"errors"
	"fmt"
	"github.com/AcSunday/cocogem/internal/app/admission"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	"github.com/AcSunday/cocogem/internal/skill"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	toolweb "github.com/AcSunday/cocogem/internal/tool/web"
	"slices"
	"strings"

	// MaxActiveRuns is the baseline queue capacity ceiling; Engine.MaxActiveRunsLimit
	// scales it upward when cross-conversation concurrency is increased.
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"

	// ErrQueueFull lets the HTTP boundary keep queue exhaustion distinct from
	// other retry validation failures.
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
)

const MaxActiveRuns = admission.MaxActiveRuns

var ErrQueueFull = admission.ErrQueueFull

// RetryStep retries one failed, canceled, or unstarted ready member step,
// preserving successful upstream work and replacing that member's unfinished
// reply in the conversation. A stable request key deduplicates responses lost
// after execution settled.
func (e *Engine) RetryStep(ctx context.Context, id, stepID, requestKey string) (domexec.Run, error) {
	return e.RetryStepAs(ctx, id, stepID, requestKey, "")
}

// RetryStepAs authorizes one named replacement for a pending resource wait.
func (e *Engine) RetryStepAs(ctx context.Context, id, stepID, requestKey, replacementID string) (domexec.Run, error) {
	if stepID == "" || len(requestKey) < 16 || len(requestKey) > 100 {
		return domexec.Run{}, errors.New("a failed step and a stable retry request key are required")
	}
	var source domexec.Run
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
		return source, domid.ErrConflict
	}
	if len(e.Runners) == 0 && e.Fallback == nil {
		return source, errors.New("model is unavailable; cannot retry")
	}
	// Pre-compute skill snapshot outside SQLite write transaction, inheriting
	// the source run's frozen skill selection rather than live global settings.
	// Legacy Runs (source.SkillIDs == nil) preserve legacy allowlist semantics so
	// retrying never expands their selection to unselected project skills.
	var preStamp admission.SkillStamp
	var preStampErr error
	if source.SkillBundleDigest == "" {
		if source.SkillIDs == nil {
			preStamp = admission.SnapshotLegacySkills(e.SkillRegistry(), source.Workspace.Root, source.Workspace.SkillIDs)
		} else {
			preStamp, preStampErr = admission.SnapshotSkills(e.SkillRegistry(), source.Workspace.Root, source.SkillIDs)
		}
	}
	requestHash := contentDigest(id + ":" + stepID)
	if replacementID != "" {
		requestHash = contentDigest(requestHash + ":" + replacementID)
	}

	var retried domexec.Run
	err := e.Store.Write(ctx, func(tx *store.Tx) error {
		current, err := tx.Run(id)
		if err != nil {
			return err
		}
		if _, err := tx.Thread(current.ThreadID); err != nil {
			return err
		}
		previous, hash, err := tx.Idempotent(current.ThreadID, "member-retry-"+requestKey)
		if err == nil {
			if hash != requestHash {
				return domid.ErrConflict
			}
			retried = previous
			return nil
		}
		if !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if current.Status != "failed" && current.Status != "canceled" {
			return domid.ErrConflict
		}
		thread, err := tx.Thread(current.ThreadID)
		if err != nil {
			return err
		}
		history, err := tx.Runs(current.ThreadID)
		if err != nil {
			return err
		}
		for _, previous := range history {
			if previous.Input.RetryOfRunID == current.ID && previous.RetryOfStepID == stepID {
				if err := matchRetryRecipient(tx, previous, replacementID); err != nil {
					return err
				}
				retried = previous
				return nil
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
			return domid.ErrConflict
		}
		if len(active) >= e.MaxActiveRunsLimit() {
			return ErrQueueFull
		}
		agents, err := tx.Agents(workspace.ID)
		if err != nil {
			return err
		}
		input := current.Input
		input.RetryOfRunID = current.ID
		if strings.TrimSpace(input.Message) == "" || len([]rune(input.Message)) > 16000 {
			return errors.New("问题必须为 1–16000 个字符")
		}
		if len(input.SourceURLs) > 10 || len(input.ArtifactRefs) > 5 {
			return errors.New("资料引用过多")
		}
		for _, u := range input.SourceURLs {
			if _, err := toolweb.ValidateURL(u); err != nil {
				return err
			}
		}
		for _, ref := range input.ArtifactRefs {
			artifact, err := tx.Artifact(ref.ID, ref.Version)
			if err != nil || artifact.ThreadID != thread.ID {
				return errors.New("产物引用不属于当前会话")
			}
		}
		runID := domid.NewID()
		if original, err := tx.Steps(current.ID); err != nil {
			return err
		} else {
			for _, st := range original {
				if st.ID == stepID {
					if err := e.Memory.CheckThread(tx, current.WorkspaceID, current.ThreadID, st.AgentID); err != nil {
						return err
					}
				}
			}
		}
		planningRetry, err := retriesPlanningStep(tx, current, stepID)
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
		steps, err := retryStepPlan(tx, runID, current, stepID)
		if err != nil {
			return err
		}
		wait, err := e.authorizeResourceRetry(tx, current, steps, stepID, replacementID)
		if err == nil {
			// The retried member's unfinished reply is replaced by the new
			// attempt's message; completed peers keep their exact records.
			err = tx.DeleteUnfinishedStepMessages(current.ID, stepID)
		}
		if err != nil {
			return err
		}
		policy := e.EffectiveLimits()
		var collabPolicy *domtask.BudgetPolicy
		if current.CollaborationPolicy != nil {
			copied := domtask.NormalizeBudgetPolicy(*current.CollaborationPolicy)
			collabPolicy = &copied
		} else if current.TaskID == "" {
			if settings, settingsErr := tx.Settings(); settingsErr == nil {
				copied := domtask.NormalizeBudgetPolicy(settings.CollaborationBudget)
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
		run := domexec.Run{
			ID:               runID,
			WorkspaceID:      workspace.ID,
			Workspace:        workspace,
			ThreadID:         thread.ID,
			Input:            input,
			Routing:          current.Routing,
			RetryOfStepID:    stepID,
			Status:           "queued",
			CreatedAt:        domid.Now(),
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
			ChangeTarget:          current.ChangeTarget,
			Delivery:              &domconv.Delivery{MessageIDs: []string{}, ArtifactRefs: []domconv.ArtifactRef{}},
			ExecutionPolicy: &domexec.ExecutionPolicy{
				RunTimeout:    policy.RunTimeout,
				StepTimeout:   policy.StepTimeout,
				FirstResponse: policy.FirstResponse,
				Stall:         policy.Stall,
				StallAction:   policy.StallAction,
			},
			CollaborationPolicy: collabPolicy,
		}
		if current.ChangeTarget != nil || !current.WriteBranch {
			run.Workspace = workspace.ForChange(current.ChangeTarget)
		}
		run.Routing.Explanation = "重试指定失败成员，保留已完成的工作"
		// Only the coordinator's own planning step keeps the routing that
		// lets it choose a method; every other retried member is assigned.
		run.Routing.Decision = "assign"
		if planningRetry {
			run.Routing.Decision = "discuss"
		}
		if err := tx.ReserveTaskRun(&run); err != nil {
			return err
		}
		parentBinding, bindErr := tx.RunSkillBinding(current.ID)
		hasParentBinding := bindErr == nil
		if bindErr != nil && !errors.Is(bindErr, store.ErrNotFound) {
			return bindErr
		}
		if errors.Is(bindErr, store.ErrNotFound) && current.SkillBundleDigest != "" {
			return fmt.Errorf("%w: missing run_skill_bindings row for %s", skill.ErrBundleCorrupted, current.ID)
		}
		if hasParentBinding {
			if current.SkillBundleDigest != "" && current.SkillBundleDigest != parentBinding.BundleDigest {
				return fmt.Errorf("%w: source run bundle digest mismatch for %s", skill.ErrBundleCorrupted, current.ID)
			}
			resolved, loadErr := tx.LoadSkillBundle(parentBinding.BundleDigest)
			if loadErr != nil {
				return loadErr
			}
			if _, verifyErr := skill.NewBoundView(resolved); verifyErr != nil {
				return verifyErr
			}
			run.SkillIDs = slices.Clone(current.SkillIDs)
			if current.SkillVersions != nil {
				run.SkillVersions = make(map[string]string, len(current.SkillVersions))
				for k, v := range current.SkillVersions {
					run.SkillVersions[k] = v
				}
			}
			run.SkillSnapshot = current.SkillSnapshot
			run.ChainRootRunID = parentBinding.ChainRootRunID
			run.SkillBundleDigest = parentBinding.BundleDigest
		} else if current.SkillIDs == nil {
			// Legacy Run: preserve the source Run's legacy Workspace.SkillIDs
			// snapshot and allowlist hash without expanding to unselected extras.
			run.Workspace.SkillIDs = slices.Clone(current.Workspace.SkillIDs)
			stamp := preStamp
			if !stamp.Matches(workspace.Root, current.Workspace.SkillIDs) {
				stamp = admission.SnapshotLegacySkills(e.SkillRegistry(), workspace.Root, current.Workspace.SkillIDs)
			}
			run.SkillIDs = nil
			run.SkillVersions = stamp.Versions
			run.SkillSnapshot = stamp.Hash
		} else {
			inheritedSelection := current.SkillIDs
			if reg := e.SkillRegistry(); reg != nil {
				inheritedSelection = reg.ResolveTolerant(inheritedSelection)
			}
			stamp := preStamp
			if preStampErr != nil || !stamp.Matches(workspace.Root, inheritedSelection) {
				stamp, err = admission.SnapshotSkills(e.SkillRegistry(), workspace.Root, inheritedSelection)
				if err != nil {
					return err
				}
			}
			run.SkillIDs = stamp.Selection
			run.SkillVersions = stamp.Versions
			run.SkillSnapshot = stamp.Hash
		}
		for _, step := range steps {
			index := slices.IndexFunc(agents, func(agent domws.Agent) bool { return agent.ID == step.AgentID })
			if index < 0 {
				return errors.New("selected member is unavailable")
			}
			member := agents[index]
			if !slices.ContainsFunc(run.Agents, func(agent domws.Agent) bool { return agent.ID == member.ID }) {
				run.Agents = append(run.Agents, member)
			}
			if !slices.Contains(thread.AgentIDs, member.ID) {
				thread.AgentIDs = append(thread.AgentIDs, member.ID)
			}
		}
		// A run reaches teammates through handoffs, so its retry needs the whole
		// conversation roster a new submission would get.
		for _, member := range agents {
			if wait != nil && !eligibleMember(current, member) {
				continue
			}
			if !member.Disabled && slices.Contains(thread.AgentIDs, member.ID) && !slices.ContainsFunc(run.Agents, func(agent domws.Agent) bool { return agent.ID == member.ID }) {
				run.Agents = append(run.Agents, member)
			}
		}
		if len(thread.AgentIDs) > domws.MaxThreadMembers {
			return fmt.Errorf("会话不能超过 %d 个成员", domws.MaxThreadMembers)
		}
		thread.UpdatedAt = domid.Now()
		thread.Revision++
		if err := tx.SaveThread(thread); err != nil {
			return err
		}
		if err := e.prepareRetryContext(tx, &run); err != nil {
			return err
		}
		if wait != nil && (run.BudgetAccountID != current.BudgetAccountID ||
			run.PermissionEpoch != current.PermissionEpoch || run.EffectiveExecutionMode != current.EffectiveExecutionMode ||
			!slices.Equal(run.GrantActions, current.GrantActions) ||
			current.SkillSnapshot != "" && run.SkillSnapshot != current.SkillSnapshot) {
			return domid.ErrConflict
		}
		key := "member-retry-" + requestKey
		if err := tx.InsertRun(run, key, requestHash); err != nil {
			return err
		}
		if hasParentBinding {
			if _, _, err := tx.InheritRunSkillBundle(parentBinding.RunID, run.ID); err != nil {
				return err
			}
		}
		for _, step := range steps {
			if err := tx.SaveStep(step); err != nil {
				return err
			}
			if step.Reassignment != nil {
				if err := tx.AppendEvent(run.ID, step.ID, step.AgentID, "step_reassigned", step.Reassignment); err != nil {
					return err
				}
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
