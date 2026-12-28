package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	"github.com/AcSunday/cocogem/internal/security/pathscope"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/tool/registry"
	"github.com/AcSunday/cocogem/internal/worktree"
)

// A member discovers the relevant module by reading. Neither a task nor a
// writable role makes a parent directory an execution candidate.
func discoveringProject(run domexec.Run) bool {
	return run.Workspace.Root != "" && run.ExecutionRoot == "" && (run.TaskID != "" || run.TaskIntake)
}

// Historical runs may have an execution but no new task-level target.
// A continued write in that candidate retains the same isolation boundary.
func managedProject(run domexec.Run) bool {
	return run.ChangeTarget != nil || run.ExecutionRef != "" && run.ExecutionRoot != ""
}

// Shared /tmp is ordinarily available for scratch files. If the source
// project lives there, that allowance would also include sibling services.
// The command, test, preview and native adapters must use private temp space.
func privateProjectTemp(run domexec.Run) bool {
	if !managedProject(run) && !discoveringProject(run) {
		return false
	}
	root := run.Workspace.Root
	if run.ChangeTarget != nil {
		root = run.ChangeTarget.Root
	}
	if root == "" {
		return true
	}
	physical := pathscope.ResolvePhysical(root)
	return physical == "" || pathscope.ScopeContains("/tmp", physical) || pathscope.ScopeContains("/private/tmp", physical)
}

func maySelectProject(run domexec.Run, step domexec.Step) bool {
	return run.Workspace.Root != "" && !run.Input.PlanOnly && !step.ReadOnly && len(run.Input.Targets) <= 1 &&
		!isIndependentReview(step) && !step.AudienceMeta().IsRestricted() && !run.Input.UserAudienceMeta().IsRestricted()
}

func canPrepareChange(run domexec.Run, step domexec.Step) bool {
	return run.TaskID != "" && !run.WriteBranch && run.ExecutionRef == "" && maySelectProject(run, step) && slices.Contains(run.GrantActions, "write")
}

func changePathSchema() map[string]any {
	return map[string]any{"type": "string", "minLength": 1, "maxLength": 4096, "description": "Concrete file or project directory relative to the selected workspace. Use '.' only when that directory itself is the project. Never supply a URL, a parent of multiple repositories, or a path guessed from keywords."}
}

func changeTool() contract.Tool {
	return contract.Tool{Name: "prepare_change", Description: "Before changing project files, locate a concrete target by reading first. This host validates the path, selects the owning repository and schedules an isolated working copy for a fresh step. Finish this step immediately after success. For separate repositories use one delegate_task with change_path per repository instead. Never call for questions, research, analysis, reading code or generating deliverables.",
		Schema: map[string]any{"type": "object", "properties": map[string]any{"path": changePathSchema()}, "required": []string{"path"}, "additionalProperties": false}}
}

func (e *Engine) resolveChange(ctx context.Context, run domexec.Run, step domexec.Step, path string) (*domtask.ChangeTarget, error) {
	if e.Executions == nil || !maySelectProject(run, step) {
		return nil, errors.New("project changes require a writable task with isolated execution")
	}
	return worktree.ResolveChangeTarget(ctx, run.Workspace.Root, path)
}

func selectChange(tx *store.Tx, run *domexec.Run, target *domtask.ChangeTarget) error {
	task, err := tx.Task(run.TaskID)
	if err != nil {
		return err
	}
	if run.WriteBranch || run.ExecutionRef != "" || run.Input.PlanOnly || !slices.Contains(run.GrantActions, "write") || task.CurrentRevision != run.TaskRevision || (task.CurrentRunID != "" && task.CurrentRunID != run.ID) {
		return domid.ErrConflict
	}
	// A promotion reserves its writer in TaskRunStarted. A task already in
	// progress must claim its writer here, in the same transaction as selection.
	if run.BudgetStarted {
		account, err := tx.BudgetAccount(run.BudgetAccountID)
		if err != nil {
			return err
		}
		if account.ActiveWriters >= account.Policy.WriterBranches {
			return domid.ErrExecutionBusy
		}
		account.ActiveWriters++
		account.Revision++
		account.UpdatedAt = domid.Now()
		if err := tx.SaveBudgetAccount(account, account.Revision-1); err != nil {
			return err
		}
	}
	run.WriteBranch, run.ChangeTarget = true, target
	run.Workspace = run.Workspace.ForChange(target)
	return tasksvc.BindChangeTarget(tx, &task, target)
}

func (x *stepRuntime) prepareChange(ctx context.Context, raw json.RawMessage) (string, error) {
	if !canPrepareChange(x.run, x.step) {
		return "", errors.New("this step cannot select a change target")
	}
	var in struct {
		Path string `json:"path"`
	}
	if err := registry.Decode(raw, &in); err != nil {
		return "", err
	}
	target, err := x.engine.resolveChange(ctx, x.run, x.step, in.Path)
	if err != nil {
		return "", err
	}
	err = x.engine.Store.Write(ctx, func(tx *store.Tx) error {
		run, err := tx.Run(x.run.ID)
		if err != nil {
			return err
		}
		if run.Status != "running" || !canPrepareChange(run, x.step) {
			return domid.ErrConflict
		}
		if err := x.engine.validateMember(tx, run, x.step.AgentID); err != nil {
			return err
		}
		steps, err := tx.Steps(run.ID)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(steps, func(s domexec.Step) bool { return s.ID == x.step.ID && s.Status == "running" }) {
			return domid.ErrConflict
		}
		if slices.ContainsFunc(steps, func(s domexec.Step) bool { return s.ID != x.step.ID && s.Status == "running" }) {
			return errors.New("wait for parallel reads to finish before preparing a change")
		}
		if err := selectChange(tx, &run, target); err != nil {
			return err
		}
		run.ChangeStepID = x.step.ID
		if err := tx.SaveRun(run); err != nil {
			return err
		}
		if err := continueInFreshStep(tx, steps, x.step, "Work in the prepared project root. "+x.step.Instruction); err != nil {
			return err
		}
		return tx.AppendEvent(run.ID, x.step.ID, x.step.AgentID, "change_target_selected", map[string]any{"project": filepath.Base(target.Root), "git": target.Git, "pr": target.RepoURL != ""})
	})
	if err != nil {
		return "", err
	}
	x.mu.Lock()
	x.changePrepared, x.delegated = true, true
	x.mu.Unlock()
	x.mutated.Store(true)
	return fmt.Sprintf("Target selected (%s). End this invocation now. Continue the original goal in the next isolated step.", filepath.Base(target.Root)), nil
}

func continueInFreshStep(tx *store.Tx, steps []domexec.Step, origin domexec.Step, instruction string) error {
	next := domexec.Step{ID: domid.NewID(), RunID: origin.RunID, AgentID: origin.AgentID, AgentName: origin.AgentName, Role: origin.Role, Status: "pending", Kind: "continuation", FromStepID: origin.ID, DependsOn: []string{origin.ID}, Instruction: instruction, ReadOnly: origin.ReadOnly, Depth: origin.Depth}
	next.ApplyAudience(origin.AudienceMeta())
	next.ContextRefs = slices.Clone(origin.ContextRefs)
	next.FromAgentID = origin.AgentID
	for _, step := range steps {
		if step.Status != "pending" {
			continue
		}
		for i, id := range step.DependsOn {
			if id == origin.ID {
				step.DependsOn[i] = next.ID
				if err := tx.SaveStep(step); err != nil {
					return err
				}
			}
		}
	}
	return tx.SaveStep(next)
}
