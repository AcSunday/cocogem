package engine

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"

	"github.com/AcSunday/cocogem/internal/app/permissionsvc"
	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	tooldoc "github.com/AcSunday/cocogem/internal/tool/doc"
	"github.com/AcSunday/cocogem/internal/tool/registry"
)

func projectTools(run domexec.Run) []contract.Tool {
	if run.TaskID == "" {
		return nil
	}
	object := func(properties map[string]any, required ...string) map[string]any {
		return map[string]any{"type": "object", "properties": properties, "required": required, "additionalProperties": false}
	}
	text := func(max int) map[string]any {
		return map[string]any{"type": "string", "minLength": 1, "maxLength": max}
	}
	refs := map[string]any{"type": "array", "maxItems": 32, "uniqueItems": true, "items": text(180)}
	out := []contract.Tool{}
	if slices.Contains(run.GrantActions, "read") {
		out = append(out, contract.Tool{Name: "read_task", Description: "Read a durable task and current accepted revision inside this task's authorized collaboration scope.", Schema: object(map[string]any{"task_id": text(120)}, "task_id")})
	}
	if slices.Contains(run.GrantActions, "collaborate") {
		out = append(out,
			contract.Tool{Name: "ask_question", Description: "Ask the user for information or a decision that is required to continue this task. Do not ask about reversible assumptions you can state yourself. The current task invocation waits for the exact answer and then uses a budgeted continuation.", Schema: object(map[string]any{
				"blocking_scope": map[string]any{"type": "string", "enum": []string{"task"}},
				"body":           text(16000),
				"options":        map[string]any{"type": "array", "maxItems": 16, "uniqueItems": true, "items": text(1000)},
				"recommended":    text(1000),
			}, "blocking_scope", "body")},
			contract.Tool{Name: "delegate_task", Description: "Delegate one independent deliverable. Include change_path only for a requested edit to a located project. Use one child per repository, not per file or package. For review or QA use handoff_task instead. Independent children may run in parallel. Finish this turn normally to wait for them, then check each actual result before delivery.", Schema: object(map[string]any{
				"change_path":     changePathSchema(),
				"owner_member_id": text(120), "goal": text(16000), "request_id": text(120), "context_refs": refs,
			}, "owner_member_id", "goal", "request_id")},
		)
	}
	if slices.Contains(run.GrantActions, "publish_artifact") {
		out = append(out,
			contract.Tool{Name: "analyze_csv", Description: "Compute deterministic numeric statistics from one authorized immutable CSV capture and publish an SVG chart artifact. Uses no shell, network or original-file read; missing and invalid cells are counted explicitly.", Schema: object(map[string]any{
				"source_id": text(180), "column": text(256), "request_id": text(120),
			}, "source_id", "column", "request_id")},
		)
	}
	return out
}

type yieldToolInput struct {
	Predicate         string `json:"predicate"`
	ObservationCursor string `json:"observation_cursor,omitempty"`
	WakeSource        string `json:"wake_source"`
	EventID           string `json:"event_id"`
}

func (x *stepRuntime) executeProjectTool(ctx context.Context, name string, input json.RawMessage) (string, bool, error) {
	service := x.engine.tasks()
	respond := func(value any, err error) (string, bool, error) {
		if err != nil {
			return "", true, err
		}
		encoded, err := json.Marshal(value)
		return string(encoded), true, err
	}
	switch name {
	case "read_task":
		var in struct {
			TaskID string `json:"task_id"`
		}
		if err := registry.Decode(input, &in); err != nil {
			return "", true, err
		}
		var view tasksvc.TaskView
		err := x.engine.Store.Read(ctx, func(tx *store.Tx) error {
			current, err := tx.Task(x.run.TaskID)
			if err != nil {
				return err
			}
			target, err := tx.Task(in.TaskID)
			if err != nil {
				return err
			}
			if current.WorkspaceID != target.WorkspaceID || current.CollaborationScopeID != target.CollaborationScopeID {
				return errors.New("task is outside this attempt's collaboration scope")
			}
			if err := x.engine.Memory.CheckThread(tx, target.WorkspaceID, target.ThreadID, x.step.AgentID); err != nil {
				return err
			}
			view, err = service.TaskInTx(tx, in.TaskID)
			return err
		})
		if err != nil {
			return "", true, err
		}
		return respond(view, err)
	case "delegate_task":
		if x.step.AudienceMeta().IsRestricted() {
			return "", true, errors.New("restricted private or blind steps cannot delegate shared project tasks")
		}
		var in struct {
			ChangePath    string   `json:"change_path,omitempty"`
			OwnerMemberID string   `json:"owner_member_id"`
			Goal          string   `json:"goal"`
			RequestID     string   `json:"request_id"`
			ContextRefs   []string `json:"context_refs,omitempty"`
		}
		if err := registry.Decode(input, &in); err != nil {
			return "", true, err
		}
		if len(in.ContextRefs) > 0 {
			if err := x.engine.Store.Read(ctx, func(tx *store.Tx) error {
				return validateContextRefs(tx, x.run, x.step, handoffInput{ContextRefs: in.ContextRefs}, domconv.AudienceMeta{Audience: domconv.AudiencePublic})
			}); err != nil {
				return "", true, err
			}
		}
		var target *domtask.ChangeTarget
		if in.ChangePath != "" {
			resolved, err := x.engine.resolveChange(ctx, x.run, x.step, in.ChangePath)
			if err != nil {
				return "", true, err
			}
			target = resolved
		}
		view, err := service.DelegateTask(ctx, tasksvc.DelegateTaskInput{
			ChangeTarget: target,
			ParentTaskID: x.run.TaskID, ParentAttemptID: x.attempt.ID, OwnerMemberID: in.OwnerMemberID,
			Goal: in.Goal, RequestID: in.RequestID, ContextRefs: in.ContextRefs,
		})
		if err == nil {
			x.mu.Lock()
			if view.Task.Task.ID != "" && !slices.Contains(x.delegatedTaskIDs, view.Task.Task.ID) {
				x.delegatedTaskIDs = append(x.delegatedTaskIDs, view.Task.Task.ID)
			}
			x.delegated = true
			x.mu.Unlock()
			x.mutated.Store(true)
		}
		return respond(view, err)
	case "ask_question":
		var in struct {
			BlockingScope string   `json:"blocking_scope"`
			Body          string   `json:"body"`
			Options       []string `json:"options"`
			Recommended   string   `json:"recommended"`
		}
		if err := registry.Decode(input, &in); err != nil {
			return "", true, err
		}
		question, err := service.AskQuestion(ctx, x.run.TaskID, in.BlockingScope, in.Body, in.Options, in.Recommended)
		if err != nil {
			return "", true, err
		}
		x.mu.Lock()
		if x.yieldRequest != nil {
			x.mu.Unlock()
			return "", true, errors.New("a wait is already requested for this invocation")
		}
		x.yieldRequest = &yieldToolInput{Predicate: "event", WakeSource: "question", EventID: question.ID}
		x.mu.Unlock()
		return respond(question, nil)
	case "analyze_csv":
		var in struct {
			SourceID  string `json:"source_id"`
			Column    string `json:"column"`
			RequestID string `json:"request_id"`
		}
		if err := registry.Decode(input, &in); err != nil {
			return "", true, err
		}
		value, err := tooldoc.AnalyzeCSV(ctx, x.engine.Store, tooldoc.AnalyzeCSVInput{
			TaskID: x.run.TaskID, RunID: x.run.ID, StepID: x.step.ID, AttemptID: x.attempt.ID,
			MemberID: x.step.AgentID, Audience: x.step.AudienceMeta(),
			SourceID: in.SourceID, Column: in.Column, RequestID: in.RequestID,
		}, "", permissionsvc.InheritAttemptDisclosure)
		if err == nil {
			x.mutated.Store(true)
		}
		return respond(value, err)
	default:
		return "", false, nil
	}
}
