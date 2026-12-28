package engine

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/app/admission"
	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/tool/registry"
)

type taskPromotionInput struct {
	ChangePath    string `json:"change_path,omitempty"`
	Title         string `json:"title"`
	Goal          string `json:"goal"`
	EvidenceQuote string `json:"evidence_quote"`
}

func taskIntakeTools(run domexec.Run, step domexec.Step) []contract.Tool {
	if !run.TaskIntake || run.TaskID != "" || step.AudienceMeta().IsRestricted() || run.Input.UserAudienceMeta().IsRestricted() {
		return nil
	}
	text := func(max int) map[string]any {
		return map[string]any{"type": "string", "minLength": 1, "maxLength": max}
	}
	properties := map[string]any{"title": text(150), "goal": text(16000), "evidence_quote": text(16000)}
	if maySelectProject(run, step) {
		properties["change_path"] = changePathSchema()
	}
	return []contract.Tool{{Name: "promote_to_task", Description: "Record a durable, user-requested objective in this conversation before executing deliverable work. Use for implementation/testing, producing a requested file or report, multiple dependent deliverables, or ongoing work. Simple explanations, quick comparisons, single lookups, hypothetical or negated requests stay as chat (for example '这个报错是什么意思' or '不要执行，只解释' stay chat; '帮我修复并测试' creates a task). Naming a member, choosing a workflow or using a tool alone is not a task. Quote an exact unquoted instruction from the current user message; resolve short acceptances using the visible conversation and preserve its constraints. The host binds the message, conversation, permissions and task identity. For confirmed edits to one identified project only, pass change_path when available. Otherwise locate it after promotion, then call prepare_change. If teammates are in this roster, you may immediately call handoff_task (prefer mode='relay' for peer-to-peer execution + independent review) in this same invocation, then finish; otherwise finish right after promote_to_task so a fresh execution step continues the same conversation.", Schema: map[string]any{"type": "object", "properties": properties, "required": []string{"title", "goal", "evidence_quote"}, "additionalProperties": false}}}
}

func (e *Engine) promoteTask(ctx context.Context, run domexec.Run, sender domexec.Step, raw json.RawMessage) (string, error) {
	if sender.AudienceMeta().IsRestricted() || run.Input.UserAudienceMeta().IsRestricted() {
		return "", errors.New("restricted private or blind steps cannot promote to a shared task")
	}
	var in taskPromotionInput
	if err := registry.Decode(raw, &in); err != nil {
		return "", err
	}
	if strings.TrimSpace(in.Title) == "" || utf8.RuneCountInString(in.Title) > 150 || strings.TrimSpace(in.Goal) == "" || utf8.RuneCountInString(in.Goal) > 16000 || strings.TrimSpace(in.EvidenceQuote) == "" || !strings.Contains(admission.StripFenced(run.Input.Message), in.EvidenceQuote) {
		return "", errors.New("promotion requires a bounded goal and an exact unquoted user instruction")
	}
	var target *domtask.ChangeTarget
	if in.ChangePath != "" {
		resolved, err := e.resolveChange(ctx, run, sender, in.ChangePath)
		if err != nil {
			return "", err
		}
		target = resolved
	}
	var taskID string
	err := e.Store.Write(ctx, func(tx *store.Tx) error {
		current, err := tx.Run(run.ID)
		if err != nil {
			return err
		}
		if current.Status != "running" || !current.TaskIntake {
			return domid.ErrConflict
		}
		if current.TaskID != "" {
			if current.TaskPromotionDigest != tasksvc.Digest(in) || current.TaskPromotionStepID != sender.ID {
				return domid.ErrConflict
			}
			taskID = current.TaskID
			return nil
		}
		if err := e.validateMember(tx, current, sender.AgentID); err != nil {
			return err
		}
		steps, err := tx.Steps(current.ID)
		if err != nil {
			return err
		}
		index := slices.IndexFunc(steps, func(s domexec.Step) bool { return s.ID == sender.ID && s.Status == "running" })
		if index < 0 {
			return domid.ErrConflict
		}
		origin := steps[index]
		th, err := tx.Thread(current.ThreadID)
		if err != nil {
			return err
		}
		if th.TaskID != "" {
			return domid.ErrConflict
		}
		messages, err := tx.MessagesMetadata(th.ID)
		if err != nil {
			return err
		}
		messageID := ""
		for _, m := range messages {
			if m.RunID == current.ID && m.Role == "user" && m.Status == "completed" {
				messageID = m.ID
			}
		}
		if messageID == "" {
			return errors.New("the accepted user message is unavailable")
		}
		if _, err := tx.Workspace(current.WorkspaceID); err != nil {
			return err
		}
		service := e.tasks()
		policy, err := e.perms().CurrentPolicy(tx)
		if err != nil {
			return err
		}
		view, err := service.CreateTaskInTx(tx, tasksvc.CreateTaskInput{WorkspaceID: th.WorkspaceID, ThreadID: th.ID, Title: in.Title, Goal: in.Goal, OwnerMemberID: current.CoordinatorID, AcceptedBy: "user", SourceMessageID: messageID, InputRefs: current.Input.SourceIDs, AllowedActions: tasksvc.TaskActions(policy.Mode, current.Input)})
		if err != nil {
			return err
		}
		if title := strings.TrimSpace(in.Title); title != "" && (th.Title == "" || th.Title == "新会话" || th.Title == "New conversation") {
			freshThread, loadErr := tx.Thread(th.ID)
			if loadErr != nil {
				return loadErr
			}
			freshThread.Title = title
			freshThread.Revision++
			if err := tx.SaveThread(freshThread); err != nil {
				return err
			}
		}
		current.TaskID, current.TaskRevision, current.BudgetAccountID = view.Task.ID, view.Task.CurrentRevision, view.Budget.ID
		current.TaskPromotionStepID, current.TaskPromotionDigest = origin.ID, tasksvc.Digest(in)
		current.Workspace = current.Workspace.ForChange(nil)
		current.TaskDirectory = ""
		// Existing thread executions and sessions already carry the immutable
		// ContinuityScopeID inherited by the promoted task; no cross-table FK
		// rewrite is needed.
		if err := e.perms().EnsureRunAuthorization(tx, &current, messageID); err != nil {
			return err
		}
		if target != nil {
			if err := selectChange(tx, &current, target); err != nil {
				return err
			}
		}
		manifest, err := service.PrepareContextInTx(tx, current.TaskID, current.TaskRevision, tasksvc.ContextHostInput(current))
		if err != nil {
			return err
		}
		current.ContextRef, current.InputDigest = manifest.ID, tasksvc.ContextInputDigest(view, manifest, messageID, current.Input)
		if err := tx.TaskRunStarted(&current); err != nil {
			return err
		}
		if err := tx.SaveRun(current); err != nil {
			return err
		}
		if err := continueInFreshStep(tx, steps, origin, "Continue the accepted durable objective with its frozen task context. "+origin.Instruction); err != nil {
			return err
		}
		taskID = current.TaskID
		return tx.AppendEvent(current.ID, origin.ID, origin.AgentID, "task_promoted", map[string]any{"task_id": taskID, "title": in.Title, "source_message_id": messageID, "evidence_quote": in.EvidenceQuote})
	})
	if err != nil {
		return "", err
	}
	instruction := "Finish this invocation now. The host continues the accepted objective in a fresh execution step in this same conversation."
	if len(run.Agents) > 1 {
		instruction = "Task promoted. If teammates should execute or review this work, call handoff_task (prefer mode='relay' for peer-to-peer execution and review) right now in this same invocation, then finish. Only finish without dispatching if you will execute the entire task yourself in the next step."
	}
	encoded, err := json.Marshal(map[string]any{"task_id": taskID, "accepted": true, "instruction": instruction})
	return string(encoded), err
}
