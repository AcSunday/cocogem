package engine

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/app/memorysvc"
	"github.com/AcSunday/cocogem/internal/domain/execution"
	"github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/domain/permission"
	"github.com/AcSunday/cocogem/internal/skill"
	"github.com/AcSunday/cocogem/internal/storage/sqlite"
)

const methodResource = "references/memory-retrieval.md"

const memoryReset = "memory_context_reset"

func canRestartWithoutHistory(r execution.Run, s execution.Step) bool {
	return r.TaskID == "" && r.ContextRef == "" && r.ExecutionRef == "" && r.Workspace.Root == "" &&
		r.Input.RetryOfRunID == "" && r.ContinuedFromRun == "" && r.TaskPromotionStepID == "" &&
		len(r.Input.ArtifactRefs)+len(r.Input.SourceIDs)+len(r.Input.SourceURLs) == 0 &&
		s.FromStepID == "" && s.RetryOfStepID == "" && len(s.ContextRefs)+len(s.DependsOn) == 0
}

func cleanTurnTool(name string) bool {
	return name == "read_skill" || name == "search_memory" || name == "read_memory" || name == "report_memory_use"
}

func memoryMethod(view *stepSkillView) string {
	if view == nil || !slices.ContainsFunc(view.enabled, func(info skill.Info) bool { return !info.Project }) {
		return ""
	}
	text, err := view.snap.Read(skill.SharedSkillID, methodResource)
	if err != nil {
		return ""
	}
	return id.ContentDigestString(text)
}

func memoryTrigger(run execution.Run, step execution.Step) string {
	switch {
	case step.FromAgentID != "" && step.FromAgentID != step.AgentID:
		return "handoff"
	case run.TaskPromotionStepID != "" && run.TaskPromotionStepID != step.ID:
		return "promotion"
	case run.TaskID != "":
		return "task"
	}
	text := memorysvc.NormalizeQuery(run.Input.Message)
	for _, phrase := range []string{"之前", "上次", "先前", "以往", "曾经", "历史", "过往", "记忆", "还记得", "经验", "previous", "last time", "remember", "prior experience", "past decisions"} {
		if strings.Contains(text, phrase) {
			return "history"
		}
	}
	return ""
}

func (e *Engine) planMemory(tx *sqlite.Tx, run execution.Run, step execution.Step, a execution.Attempt, view *stepSkillView) (*memorysvc.Plan, error) {
	if e.Memory == nil || e.Learning != nil {
		return nil, nil
	}
	enabled, err := tx.WorkspaceMemoryEnabled(run.WorkspaceID)
	if err != nil {
		return nil, err
	}
	if !enabled {
		return nil, nil
	}
	_, _, origin, err := retryOrigin(tx, run, nil, step)
	if err != nil {
		return nil, err
	}
	r := memorysvc.Recipient{Workspace: run.WorkspaceID, Member: step.AgentID, Run: run.ID, Step: step.ID, LogicalStep: origin.ID, Attempt: a.ID, Cutoff: a.StartedAt, MethodDigest: memoryMethod(view)}
	trigger := ""
	if memoryAllowed(run, step, "search_memory") {
		trigger = memoryTrigger(run, step)
	}
	text := run.Input.Message
	if step.FromAgentID != "" {
		text = step.Instruction
	}
	return e.Memory.Prepare(tx, r, trigger, text)
}

func memoryAllowed(run execution.Run, step execution.Step, name string) bool {
	if step.BlindBatchID != "" || step.Audience == "blind" {
		return false
	}
	if run.GrantSnapshot != "" && !slices.Contains(run.GrantActions, permission.ActionForTool(name)) {
		return false
	}
	if name == "propose_memory" {
		return !step.ReadOnly && !run.Input.PlanOnly && !isIndependentReview(step) && step.Audience != "private" && run.Input.Audience != "private"
	}
	return true
}

// A fresh turn includes the dynamic tail in the last user message. Resumed
// adapters send StepTail alongside their delta instead.
func includeMemory(req *contract.Request, p *memorysvc.Plan) (bool, error) {
	if p == nil || p.Block.Required == "" && p.Block.Optional == "" {
		return false, nil
	}
	budget := contract.InputTokenBudget(req.ContextSize)
	if budget == 0 {
		budget = 32768
	}
	payload, err := json.Marshal([]any{req.Messages, req.Tools})
	if err != nil {
		return false, err
	}
	budget -= id.EstimateTokens(string(payload)) + id.EstimateTokens(req.System) + req.MaxTokens
	if req.SessionMode == "resume" {
		budget -= id.EstimateTokens(req.StepTail)
	}
	cost := func(s string) int {
		if s == "" {
			return 0
		}
		raw, _ := json.Marshal("\n" + s)
		return id.EstimateTokens(string(raw))
	}
	budget -= cost(p.Block.Required)
	if p.Block.Required != "" && budget < 0 {
		return false, errors.New("必需用户约束超过剩余上下文，已停止发送，请增加上下文容量")
	}
	add := func(s string) error {
		if s == "" {
			return nil
		}
		req.StepTail += "\n" + s
		if req.SessionMode == "resume" {
			return nil
		}
		if len(req.Messages) == 0 {
			return errors.New("缺少记忆资料投递位置")
		}
		msg := &req.Messages[len(req.Messages)-1]
		msg.Content = slices.Clone(msg.Content)
		msg.Content = append(msg.Content, contract.Block{Type: "text", Text: s})
		return nil
	}
	req.Messages = slices.Clone(req.Messages)
	if err := add(p.Block.Required); err != nil {
		return false, err
	}
	if p.Block.Optional == "" || cost(p.Block.Optional)+32 > budget {
		return false, nil
	}
	return true, add(p.Block.Optional)
}
