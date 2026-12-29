package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"

	"github.com/AcSunday/cocogem/internal/skill"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/testutil"

	builtinassets "github.com/AcSunday/cocogem/skills"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

func TestCollaborationTools(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name      string
		members   int
		skillIDs  []string
		wantNames []string
	}{
		{name: "multi member collaboration", members: 3, wantNames: []string{"read_context", "list_history", "list_sources", "read_skill", "handoff_task", "get_task"}},
		{name: "two members", members: 2, wantNames: []string{"read_context", "list_history", "list_sources", "read_skill", "handoff_task", "get_task"}},
		{name: "single member", members: 1, wantNames: []string{"read_context", "list_history", "list_sources", "read_skill"}},
		{name: "skills disabled", members: 3, skillIDs: []string{}, wantNames: []string{"read_context", "list_history", "list_sources", "handoff_task", "get_task"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			run := domexec.Run{Agents: make([]domws.Agent, tt.members), Workspace: domws.Workspace{SkillIDs: tt.skillIDs}}
			defs := collaborationTools(run)
			names := []string{}
			for _, def := range defs {
				names = append(names, def.Name)
			}
			if !slices.Equal(names, tt.wantNames) {
				t.Fatalf("tools = %v, want %v", names, tt.wantNames)
			}
		})
	}
	defs := collaborationTools(domexec.Run{Agents: make([]domws.Agent, 2)})
	for _, def := range defs {
		t.Run("schema/"+def.Name, func(t *testing.T) {
			t.Parallel()
			schema := compileCollaborationSchema(t, def)
			var valid map[string]any
			switch def.Name {
			case "read_context":
				valid = map[string]any{"kind": "artifact", "id": domid.NewID(), "version": 1}
			case "list_history":
				valid = map[string]any{"limit": 10, "query": "budget"}
			case "read_skill":
				valid = map[string]any{"skill_id": "task-handoff"}
			case "handoff_task":
				valid = map[string]any{"request_id": "research-1", "target_agent_id": domid.NewID(), "task": "Compare the allowed sources", "role": "researcher"}
			case "get_task":
				valid = map[string]any{"task_id": domid.NewID()}
			case "list_sources":
				valid = map[string]any{}
			}
			if err := schema.Validate(valid); err != nil {
				t.Fatalf("valid tool input rejected: %v", err)
			}
			if def.Name != "list_sources" && def.Name != "list_history" {
				if err := schema.Validate(map[string]any{}); err == nil {
					t.Fatal("schema allowed missing required fields")
				}
			}
			valid["shell"] = "unregistered"
			if err := schema.Validate(valid); err == nil {
				t.Fatal("schema allowed unknown fields")
			}
		})
	}
}

func TestListHistoryMountedConsistentlyAcrossTurn1AndTurn2(t *testing.T) {
	t.Parallel()
	e, run, step := collaborationFixture(t)
	allowed := e.allowedTools(run, run.Agents[0], step)
	toolNames := func(tools []contract.Tool) []string {
		names := make([]string, 0, len(tools))
		for _, tool := range tools {
			names = append(names, tool.Name)
		}
		return names
	}

	var turn1Scope *readScope
	if err := e.Store.Read(t.Context(), func(tx *store.Tx) error {
		var err error
		turn1Scope, err = buildReadScope(tx, run, step, nil, nil)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if turn1Scope.HasHistory() {
		t.Fatal("turn 1 fixture unexpectedly has prior history")
	}

	turn1Req, err := e.buildRequest(t.Context(), run, step, run.Agents[0], allowed, "", contract.ConnectionInfo{}, contract.AdapterInfo{}, domconv.Message{ID: domid.NewID(), RunID: run.ID, StepID: step.ID}, Handoff{}, turn1Scope, nil, nil, nil, nil, domexec.Attempt{})
	if err != nil {
		t.Fatal(err)
	}

	listed, err := e.listHistory(t.Context(), run, step, turn1Scope, json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("list_history on empty turn 1 scope failed: %v", err)
	}
	var emptyResp struct {
		Messages      json.RawMessage `json:"messages"`
		TotalMessages int             `json:"total_messages"`
		HasMore       bool            `json:"has_more"`
		NextCursor    string          `json:"next_cursor"`
	}
	if err := json.Unmarshal([]byte(listed), &emptyResp); err != nil {
		t.Fatalf("list_history returned invalid JSON %q: %v", listed, err)
	}
	if string(emptyResp.Messages) != "[]" || emptyResp.TotalMessages != 0 || emptyResp.HasMore || emptyResp.NextCursor != "" {
		t.Fatalf("list_history on empty turn 1 scope = %s, want empty page", listed)
	}

	priorCompletedRun(t, e.Store, run, []domconv.Message{
		{ID: domid.NewID(), Role: "user", Content: "turn 1 question"},
		{ID: domid.NewID(), Role: "assistant", AgentName: run.Agents[0].DisplayName, Content: "turn 1 reply"},
	})
	var all []domconv.Message
	var turn2Scope *readScope
	if err := e.Store.Read(t.Context(), func(tx *store.Tx) error {
		var readErr error
		if all, readErr = tx.MessagePreviews(run.ThreadID, 6000); readErr != nil {
			return readErr
		}
		selected := recentHistory(all, run.ID, historyMessages, historyTokens)
		ids := make([]string, 0, len(selected))
		for _, m := range selected {
			ids = append(ids, m.ID)
		}
		turn2Scope, readErr = buildReadScope(tx, run, step, ids, nil)
		return readErr
	}); err != nil {
		t.Fatal(err)
	}
	if !turn2Scope.HasHistory() {
		t.Fatal("turn 2 fixture missing prior history")
	}

	turn2Req, err := e.buildRequest(t.Context(), run, step, run.Agents[0], allowed, "", contract.ConnectionInfo{}, contract.AdapterInfo{}, domconv.Message{ID: domid.NewID(), RunID: run.ID, StepID: step.ID}, Handoff{}, turn2Scope, all, all, nil, nil, domexec.Attempt{})
	if err != nil {
		t.Fatal(err)
	}

	turn1Tools := toolNames(turn1Req.Tools)
	turn2Tools := toolNames(turn2Req.Tools)
	if !slices.Contains(turn1Tools, "list_history") {
		t.Errorf("turn 1 request tools omitted list_history: got %v", turn1Tools)
	}
	if !slices.Equal(turn1Tools, turn2Tools) {
		t.Fatalf("turn 1 tools diverged from turn 2 tools:\n  turn1 = %v\n  turn2 = %v", turn1Tools, turn2Tools)
	}
}

func TestReadSkillUsesSnapshotAndRecordsReceipt(t *testing.T) {
	t.Parallel()
	e, run, sender := collaborationFixture(t)
	version := skillVersion(t, "task-handoff")
	run.SkillVersions = map[string]string{"task-handoff": version}
	run.Workspace.SkillIDs = []string{"independent-review"}
	for _, resource := range []string{"", "references/contract.md"} {
		response, err := e.readSkillForAttempt(t.Context(), run, sender, collaborationJSON(t, map[string]any{"skill_id": "task-handoff", "resource": resource}), "attempt", "call")
		if err != nil {
			t.Fatal(err)
		}
		var receipt struct {
			ID       string `json:"skill_id"`
			Version  string `json:"version"`
			Resource string `json:"resource"`
			Content  string `json:"content"`
		}
		if err := json.Unmarshal([]byte(response), &receipt); err != nil {
			t.Fatal(err)
		}
		wantResource := resource
		if wantResource == "" {
			wantResource = "SKILL.md"
		}
		wantContent, _ := e.SkillRegistry().Read("task-handoff", wantResource)
		if strings.Contains(response, "content_digest") || strings.Contains(response, "attempt_id") {
			t.Fatal("observation leaked into tool response")
		}
		if receipt.ID != "task-handoff" || receipt.Version != version || receipt.Resource != wantResource || receipt.Content != wantContent {
			t.Fatalf("incorrect versioned skill receipt: %+v", receipt)
		}
	}
	events := collaborationEvents(t, e.Store, run.ID)
	if len(events) != 2 {
		t.Fatalf("skill read events = %d, want 2", len(events))
	}
	for _, event := range events {
		var receipt map[string]any
		if err := json.Unmarshal(event.Data, &receipt); err != nil {
			t.Fatal(err)
		}
		body, err := e.SkillRegistry().Read("task-handoff", receipt["resource"].(string))
		if err != nil || receipt["attempt_id"] != "attempt" || receipt["call_id"] != "call" || receipt["content_digest"] != domid.ContentDigestString(body) {
			t.Fatalf("missing exact receipt: %v", receipt)
		}
		if event.Type != "skill_read" || event.StepID != sender.ID || event.AgentID != sender.AgentID || receipt["version"] != version || receipt["content"] != nil {
			t.Fatalf("incorrect persisted skill receipt: %+v, %v", event, receipt)
		}
	}
	for _, tt := range []struct {
		name string
		run  domexec.Run
		raw  json.RawMessage
	}{
		{name: "disabled by snapshot", run: run, raw: collaborationJSON(t, map[string]any{"skill_id": "independent-review"})},
		{name: "unknown skill", run: run, raw: collaborationJSON(t, map[string]any{"skill_id": "unknown"})},
		{name: "resource escape", run: run, raw: collaborationJSON(t, map[string]any{"skill_id": "task-handoff", "resource": "../BOOTSTRAP.md"})},
		{name: "unknown field", run: run, raw: json.RawMessage(`{"skill_id":"task-handoff","shell":"x"}`)},
		{name: "trailing JSON", run: run, raw: json.RawMessage(`{"skill_id":"task-handoff"} {}`)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if result, err := e.readSkill(t.Context(), tt.run, sender, tt.raw); err == nil || result != "" {
				t.Fatalf("forbidden read returned %q, %v", result, err)
			}
		})
	}
	for _, tt := range []struct {
		name     string
		versions map[string]string
		ids      []string
	}{
		{name: "all disabled in workspace", ids: []string{}},
		{name: "all disabled in snapshot", versions: map[string]string{}},
		{name: "stale version", versions: map[string]string{"task-handoff": "previous-version"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			copy := run
			copy.SkillVersions, copy.Workspace.SkillIDs = tt.versions, tt.ids
			if result, err := e.readSkill(t.Context(), copy, sender, json.RawMessage(`{"skill_id":"task-handoff"}`)); err == nil || result != "" {
				t.Fatalf("disabled or stale skill returned %q, %v", result, err)
			}
			for _, def := range collaborationTools(copy) {
				if def.Name == "read_skill" {
					t.Fatal("read_skill advertised without readable skills")
				}
			}
		})
	}
	if events := collaborationEvents(t, e.Store, run.ID); len(events) != 2 {
		t.Fatalf("failed reads wrote successful receipts: %v", events)
	}
}

func TestSubmitHandoffIsDurableAndIdempotent(t *testing.T) {
	t.Parallel()
	e, run, sender := collaborationFixture(t)
	message, source, _ := collaborationEvidence(t, e.Store, run, run.Agents[2].ID)
	in := handoffInput{RequestID: "research-1", TargetAgentID: run.Agents[1].ID, Task: "Compare the captured evidence", Role: "researcher", ContextRefs: []string{message.ID, source.ID}}
	first := submitCollaboration(t, e, run, sender, in)
	in.ContextRefs[0], in.ContextRefs[1] = in.ContextRefs[1], in.ContextRefs[0]
	second := submitCollaboration(t, e, run, sender, in)
	if first != second {
		t.Fatalf("retry changed receipt: first=%+v second=%+v", first, second)
	}
	steps := collaborationSteps(t, e.Store, run.ID)
	if len(steps) != 4 {
		t.Fatalf("retry duplicated tasks: %+v", steps)
	}
	child, continuation := collaborationStep(t, steps, first.TaskID), collaborationStep(t, steps, first.ContinuationID)
	if child.Kind != "handoff" || child.AgentID != in.TargetAgentID || child.FromStepID != sender.ID || child.FromAgentID != sender.AgentID || child.Status != "pending" || child.Depth != sender.Depth+1 || !slices.Equal(child.DependsOn, []string{sender.ID}) {
		t.Fatalf("incorrect durable task: %+v", child)
	}
	if continuation.Kind != "continuation" || continuation.AgentID != sender.AgentID || !slices.Contains(continuation.DependsOn, child.ID) || !slices.Contains(continuation.DependsOn, sender.ID) {
		t.Fatalf("incorrect return continuation: %+v", continuation)
	}
	events := collaborationEvents(t, e.Store, run.ID)
	if len(events) != 1 || events[0].Type != "task_submitted" {
		t.Fatalf("retry duplicated submission event: %+v", events)
	}
	in.Task = "Different work under the same request ID"
	if _, err := e.submitHandoff(t.Context(), run, sender, collaborationJSON(t, in)); err == nil {
		t.Fatal("idempotency collision was accepted")
	}
	if len(collaborationSteps(t, e.Store, run.ID)) != 4 || len(collaborationEvents(t, e.Store, run.ID)) != 1 {
		t.Fatal("rejected collision changed durable state")
	}
	// A second independent submission shares the sender's continuation.
	in.RequestID, in.TargetAgentID = "research-2", run.Agents[2].ID
	third := submitCollaboration(t, e, run, sender, in)
	if third.TaskID == first.TaskID || third.ContinuationID != first.ContinuationID {
		t.Fatalf("parallel submissions did not share a return: %+v, %+v", first, third)
	}
	continuation = collaborationStep(t, collaborationSteps(t, e.Store, run.ID), first.ContinuationID)
	if !slices.Contains(continuation.DependsOn, first.TaskID) || !slices.Contains(continuation.DependsOn, third.TaskID) {
		t.Fatalf("continuation lost a parallel dependency: %+v", continuation)
	}
}

func TestSubmitHandoffRetryPreservesReceiptAfterRevocationAndBudget(t *testing.T) {
	t.Parallel()
	e, run, sender := collaborationFixture(t)
	in := handoffInput{RequestID: "stable-request", TargetAgentID: run.Agents[1].ID, Task: "A bounded task", Role: "member"}
	first := submitCollaboration(t, e, run, sender, in)
	collaborationWrite(t, e.Store, func(tx *store.Tx) error {
		for _, id := range []string{sender.AgentID, in.TargetAgentID} {
			profile, err := tx.Agent(id)
			if err != nil {
				return err
			}
			profile.DisplayName += "-edited"
			profile.Disabled = true
			profile.Revision++
			if err := tx.SaveAgent(profile); err != nil {
				return err
			}
		}
		for i := 1; i < domtask.DefaultBudgetPolicy().MaxHandoffs; i++ {
			if err := tx.SaveStep(domexec.Step{ID: domid.NewID(), RunID: run.ID, Status: "succeeded", Kind: "handoff", AgentID: in.TargetAgentID, RequestID: fmt.Sprintf("old-%d", i)}); err != nil {
				return err
			}
		}
		return nil
	})
	before := len(collaborationSteps(t, e.Store, run.ID))
	// Omitted and explicitly empty optional references describe the same request.
	raw := collaborationJSON(t, map[string]any{"request_id": in.RequestID, "target_agent_id": in.TargetAgentID, "task": in.Task, "role": in.Role, "context_refs": []string{}})
	response, err := e.submitHandoff(t.Context(), run, sender, raw)
	if err != nil {
		t.Fatal(err)
	}
	var retry collaborationReceipt
	if err := json.Unmarshal([]byte(response), &retry); err != nil {
		t.Fatal(err)
	}
	if retry != first || len(collaborationSteps(t, e.Store, run.ID)) != before || len(collaborationEvents(t, e.Store, run.ID)) != 1 {
		t.Fatalf("retry changed the accepted task after current policy changed: first=%+v retry=%+v", first, retry)
	}
	in.RequestID = "new-request"
	if _, err := e.submitHandoff(t.Context(), run, sender, collaborationJSON(t, in)); err == nil {
		t.Fatal("a new request bypassed current policy after idempotent replay")
	}
}

func TestSubmitHandoffRejectsInvalidTargetsAndInput(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name   string
		mutate func(*testing.T, *Engine, *domexec.Run, *domexec.Step, *handoffInput)
	}{
		{name: "unknown target", mutate: func(_ *testing.T, _ *Engine, _ *domexec.Run, _ *domexec.Step, in *handoffInput) {
			in.TargetAgentID = domid.NewID()
		}},
		{name: "self target", mutate: func(_ *testing.T, _ *Engine, _ *domexec.Run, sender *domexec.Step, in *handoffInput) {
			in.TargetAgentID = sender.AgentID
		}},
		{name: "display name instead of ID", mutate: func(_ *testing.T, _ *Engine, run *domexec.Run, _ *domexec.Step, in *handoffInput) {
			in.TargetAgentID = run.Agents[1].DisplayName
		}},
		{name: "disabled in snapshot", mutate: func(_ *testing.T, _ *Engine, run *domexec.Run, _ *domexec.Step, _ *handoffInput) {
			run.Agents[1].Disabled = true
		}},
		{name: "workspace member outside run roster", mutate: func(t *testing.T, e *Engine, run *domexec.Run, _ *domexec.Step, in *handoffInput) {
			outside := run.Agents[2]
			run.Agents = run.Agents[:2]
			in.TargetAgentID = outside.ID
		}},
		{name: "empty request ID", mutate: func(_ *testing.T, _ *Engine, _ *domexec.Run, _ *domexec.Step, in *handoffInput) { in.RequestID = " " }},
		{name: "oversized request ID", mutate: func(_ *testing.T, _ *Engine, _ *domexec.Run, _ *domexec.Step, in *handoffInput) {
			in.RequestID = strings.Repeat("r", 101)
		}},
		{name: "empty task", mutate: func(_ *testing.T, _ *Engine, _ *domexec.Run, _ *domexec.Step, in *handoffInput) { in.Task = "\n " }},
		{name: "oversized task", mutate: func(_ *testing.T, _ *Engine, _ *domexec.Run, _ *domexec.Step, in *handoffInput) {
			in.Task = strings.Repeat("t", 6001)
		}},
		{name: "unknown role", mutate: func(_ *testing.T, _ *Engine, _ *domexec.Run, _ *domexec.Step, in *handoffInput) {
			in.Role = "administrator"
		}},
		{name: "canceled run", mutate: func(t *testing.T, e *Engine, run *domexec.Run, _ *domexec.Step, _ *handoffInput) {
			collaborationWrite(t, e.Store, func(tx *store.Tx) error { copy := *run; copy.Status = "canceling"; return tx.SaveRun(copy) })
		}},
		{name: "sender no longer running", mutate: func(t *testing.T, e *Engine, _ *domexec.Run, sender *domexec.Step, _ *handoffInput) {
			collaborationWrite(t, e.Store, func(tx *store.Tx) error { copy := *sender; copy.Status = "succeeded"; return tx.SaveStep(copy) })
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e, run, sender := collaborationFixture(t)
			in := handoffInput{RequestID: "task-1", TargetAgentID: run.Agents[1].ID, Task: "A bounded task", Role: "member"}
			tt.mutate(t, e, &run, &sender, &in)
			if result, err := e.submitHandoff(t.Context(), run, sender, collaborationJSON(t, in)); err == nil || result != "" {
				t.Fatalf("invalid handoff returned %q, %v", result, err)
			}
			if len(collaborationSteps(t, e.Store, run.ID)) != 1 || len(collaborationEvents(t, e.Store, run.ID)) != 0 {
				t.Fatal("rejected request changed durable state")
			}
		})
	}
}

func TestSubmitHandoffRechecksCurrentGrants(t *testing.T) {
	t.Parallel()
	for _, who := range []string{"sender", "target"} {
		// Legacy tool arrays no longer revoke anything; dispatch is gated by
		// membership, enablement and the live permission decision instead.
		for _, change := range []string{"profile disabled", "membership disabled", "membership removed"} {
			t.Run(who+"/"+change, func(t *testing.T) {
				t.Parallel()
				e, run, sender := collaborationFixture(t)
				id := run.Agents[1].ID
				if who == "sender" {
					id = sender.AgentID
				}
				collaborationWrite(t, e.Store, func(tx *store.Tx) error {
					switch change {
					case "profile disabled":
						current, err := tx.Agent(id)
						if err != nil {
							return err
						}
						current.Revision++
						current.Disabled = true
						return tx.SaveAgent(current)
					case "membership removed":
						return tx.DeleteMember(run.WorkspaceID, id)
					default:
						member, err := tx.Member(run.WorkspaceID, id)
						if err != nil {
							return err
						}
						member.Revision++
						member.Enabled = false
						return tx.SaveMember(member)
					}
				})
				in := handoffInput{RequestID: "task-1", TargetAgentID: run.Agents[1].ID, Task: "A bounded task", Role: "member"}
				if _, err := e.submitHandoff(t.Context(), run, sender, collaborationJSON(t, in)); err == nil {
					t.Fatalf("handoff survived %s %s", who, change)
				}
				if len(collaborationSteps(t, e.Store, run.ID)) != 1 {
					t.Fatal("permission failure left a task behind")
				}
			})
		}
	}
}

func TestSubmitHandoffRequiresExactCommittedReferences(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		refs func(domconv.Message, domconv.Source, domconv.Artifact) []string
		bad  bool
	}{
		{name: "committed message", refs: func(m domconv.Message, _ domconv.Source, _ domconv.Artifact) []string { return []string{m.ID} }},
		{name: "captured source", refs: func(_ domconv.Message, s domconv.Source, _ domconv.Artifact) []string { return []string{s.ID} }},
		{name: "exact artifact version", refs: func(_ domconv.Message, _ domconv.Source, a domconv.Artifact) []string {
			return []string{fmt.Sprintf("%s@%d", a.ID, a.Version)}
		}},
		{name: "unknown reference", bad: true, refs: func(domconv.Message, domconv.Source, domconv.Artifact) []string { return []string{domid.NewID()} }},
		{name: "artifact without version", bad: true, refs: func(_ domconv.Message, _ domconv.Source, a domconv.Artifact) []string { return []string{a.ID} }},
		{name: "wrong artifact version", bad: true, refs: func(_ domconv.Message, _ domconv.Source, a domconv.Artifact) []string {
			return []string{fmt.Sprintf("%s@%d", a.ID, a.Version+1)}
		}},
		{name: "empty reference", bad: true, refs: func(domconv.Message, domconv.Source, domconv.Artifact) []string { return []string{""} }},
		{name: "duplicate reference", bad: true, refs: func(m domconv.Message, _ domconv.Source, _ domconv.Artifact) []string { return []string{m.ID, m.ID} }},
		{name: "too many references", bad: true, refs: func(m domconv.Message, _ domconv.Source, _ domconv.Artifact) []string {
			out := make([]string, 13)
			for i := range out {
				out[i] = m.ID
			}
			return out
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e, run, sender := collaborationFixture(t)
			m, s, a := collaborationEvidence(t, e.Store, run, run.Agents[2].ID)
			in := handoffInput{RequestID: "task-1", TargetAgentID: run.Agents[1].ID, Task: "Inspect these inputs", Role: "member", ContextRefs: tt.refs(m, s, a)}
			_, err := e.submitHandoff(t.Context(), run, sender, collaborationJSON(t, in))
			if (err != nil) != tt.bad {
				t.Fatalf("reference validation error = %v, want rejected=%v", err, tt.bad)
			}
		})
	}
	for _, status := range []string{"processing", "failed", "interrupted"} {
		t.Run("uncommitted message/"+status, func(t *testing.T) {
			t.Parallel()
			e, run, sender := collaborationFixture(t)
			m, _, _ := collaborationEvidence(t, e.Store, run, run.Agents[2].ID)
			m.Status = status
			collaborationWrite(t, e.Store, func(tx *store.Tx) error { return tx.SaveMessage(m) })
			in := handoffInput{RequestID: "task-1", TargetAgentID: run.Agents[1].ID, Task: "Inspect this input", Role: "member", ContextRefs: []string{m.ID}}
			if _, err := e.submitHandoff(t.Context(), run, sender, collaborationJSON(t, in)); err == nil {
				t.Fatal("unfinished message accepted as committed input")
			}
		})
	}
	t.Run("other thread", func(t *testing.T) {
		t.Parallel()
		e, run, sender := collaborationFixture(t)
		other := seedRun(t, e.Store)
		m, s, a := collaborationEvidence(t, e.Store, other, other.Agents[2].ID)
		for _, ref := range []string{m.ID, s.ID, fmt.Sprintf("%s@%d", a.ID, a.Version)} {
			in := handoffInput{RequestID: "task-1", TargetAgentID: run.Agents[1].ID, Task: "Inspect this input", Role: "member", ContextRefs: []string{ref}}
			if _, err := e.submitHandoff(t.Context(), run, sender, collaborationJSON(t, in)); err == nil {
				t.Fatalf("cross-thread reference accepted: %s", ref)
			}
		}
	})
}

func TestIndependentReviewExcludesReferencedAuthor(t *testing.T) {
	t.Parallel()
	for _, role := range []string{"reviewer", "critic"} {
		for _, reference := range []string{"message", "artifact", "source only", "no work"} {
			t.Run(role+"/"+reference, func(t *testing.T) {
				t.Parallel()
				e, run, sender := collaborationFixture(t)
				m, source, a := collaborationEvidence(t, e.Store, run, run.Agents[1].ID)
				refs := []string{}
				if reference == "message" {
					refs = []string{m.ID}
				}
				if reference == "artifact" {
					refs = []string{fmt.Sprintf("%s@%d", a.ID, a.Version)}
				}
				if reference == "source only" {
					refs = []string{source.ID}
				}
				in := handoffInput{RequestID: "review-1", TargetAgentID: run.Agents[1].ID, Task: "Independently verify this work", Role: role, ContextRefs: refs}
				if _, err := e.submitHandoff(t.Context(), run, sender, collaborationJSON(t, in)); err == nil {
					t.Fatal("self-review or review without work reference was accepted")
				}
				if reference == "message" || reference == "artifact" {
					in.TargetAgentID = run.Agents[2].ID
					submitCollaboration(t, e, run, sender, in)
				}
			})
		}
	}
}

func TestSubmitHandoffAllowsDeepDelegationWhenWithinHandoffBudget(t *testing.T) {
	t.Parallel()
	e, run, sender := collaborationFixture(t)
	durable := sender
	durable.Depth = 8
	collaborationWrite(t, e.Store, func(tx *store.Tx) error { return tx.SaveStep(durable) })
	in := handoffInput{RequestID: "deep-delegate", TargetAgentID: run.Agents[1].ID, Task: "A bounded task", Role: "member"}
	if _, err := e.submitHandoff(t.Context(), run, sender, collaborationJSON(t, in)); err != nil {
		t.Fatalf("deep delegation within handoff budget rejected: %v", err)
	}
}

func TestSubmitHandoffUsesDurableSenderIdentity(t *testing.T) {
	t.Parallel()
	e, run, sender := collaborationFixture(t)
	forged := sender
	forged.AgentID = run.Agents[2].ID
	in := handoffInput{RequestID: "self-bypass", TargetAgentID: sender.AgentID, Task: "A bounded task", Role: "member"}
	if _, err := e.submitHandoff(t.Context(), run, forged, collaborationJSON(t, in)); err == nil {
		t.Fatal("non-authoritative sender identity bypassed the self-handoff check")
	}
}

func TestSubmitHandoffReusesContinuationAcrossManySteps(t *testing.T) {
	t.Parallel()
	e, run, sender := collaborationFixture(t)
	first := submitCollaboration(t, e, run, sender, handoffInput{RequestID: "first", TargetAgentID: run.Agents[1].ID, Task: "A bounded task", Role: "member"})
	collaborationWrite(t, e.Store, func(tx *store.Tx) error {
		steps, err := tx.Steps(run.ID)
		if err != nil {
			return err
		}
		for len(steps) < 40 {
			step := domexec.Step{ID: domid.NewID(), RunID: run.ID, Status: "succeeded", AgentID: run.Agents[1].ID}
			if err := tx.SaveStep(step); err != nil {
				return err
			}
			steps = append(steps, step)
		}
		return nil
	})
	second := submitCollaboration(t, e, run, sender, handoffInput{RequestID: "second", TargetAgentID: run.Agents[2].ID, Task: "Another independent bounded task", Role: "member"})
	if first.ContinuationID != second.ContinuationID || len(collaborationSteps(t, e.Store, run.ID)) != 41 {
		t.Fatal("existing continuation was not reused beyond old 32-step limit")
	}
}

func intPtr(v int) *int { return &v }

func TestSubmitHandoffEnforcesBudgets(t *testing.T) {
	t.Parallel()
	defaultHandoffs := domtask.DefaultBudgetPolicy().MaxHandoffs
	for _, tt := range []struct {
		name        string
		maxHandoffs *int
		handoffs    int
		stepCount   int
		depth       int
		bad         bool
	}{
		{name: "default handoff limit", handoffs: defaultHandoffs, bad: true},
		{name: "last default handoff allowed", handoffs: defaultHandoffs - 1},
		{name: "custom handoff limit", maxHandoffs: intPtr(3), handoffs: 3, bad: true},
		{name: "unlimited handoffs", maxHandoffs: intPtr(0), handoffs: 80, stepCount: 90, depth: 10, bad: false},
		{name: "high step count allowed", stepCount: 60, depth: 10, bad: false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e, run, sender := collaborationFixture(t)
			sender.Depth = tt.depth
			collaborationWrite(t, e.Store, func(tx *store.Tx) error {
				if tt.maxHandoffs != nil {
					p := domtask.DefaultBudgetPolicy()
					p.MaxHandoffs = *tt.maxHandoffs
					run.CollaborationPolicy = &p
					if err := tx.SaveRun(run); err != nil {
						return err
					}
				}
				if err := tx.SaveStep(sender); err != nil {
					return err
				}
				for i := 0; i < tt.handoffs; i++ {
					if err := tx.SaveStep(domexec.Step{ID: domid.NewID(), RunID: run.ID, Status: "succeeded", Kind: "handoff", AgentID: run.Agents[1].ID, RequestID: fmt.Sprintf("old-%d", i)}); err != nil {
						return err
					}
				}
				steps, err := tx.Steps(run.ID)
				if err != nil {
					return err
				}
				for len(steps) < tt.stepCount {
					step := domexec.Step{ID: domid.NewID(), RunID: run.ID, Status: "succeeded", AgentID: run.Agents[1].ID}
					if err := tx.SaveStep(step); err != nil {
						return err
					}
					steps = append(steps, step)
				}
				return nil
			})
			before := len(collaborationSteps(t, e.Store, run.ID))
			in := handoffInput{RequestID: "new-task", TargetAgentID: run.Agents[1].ID, Task: "A bounded task", Role: "member"}
			_, err := e.submitHandoff(t.Context(), run, sender, collaborationJSON(t, in))
			if (err != nil) != tt.bad {
				t.Fatalf("budget result = %v, want rejected=%v", err, tt.bad)
			}
			want := before + 2
			if tt.bad {
				want = before
			}
			if got := len(collaborationSteps(t, e.Store, run.ID)); got != want {
				t.Fatalf("step count = %d, want %d", got, want)
			}
		})
	}
}

func TestNestedHandoffRewiresDownstreamDependencies(t *testing.T) {
	t.Parallel()
	e, run, sender := collaborationFixture(t)
	original := collaborationSteps(t, e.Store, run.ID)
	first := submitCollaboration(t, e, run, sender, handoffInput{RequestID: "first", TargetAgentID: run.Agents[1].ID, Task: "Research", Role: "researcher"})
	steps := collaborationSteps(t, e.Store, run.ID)
	for _, old := range original[1:] {
		consumer := collaborationStep(t, steps, old.ID)
		if slices.Contains(consumer.DependsOn, sender.ID) || !slices.Contains(consumer.DependsOn, first.ContinuationID) {
			t.Fatalf("consumer did not wait for first return: %+v", consumer)
		}
	}
	worker := collaborationStep(t, steps, first.TaskID)
	worker.Status = "running"
	collaborationWrite(t, e.Store, func(tx *store.Tx) error {
		sender.Status = "succeeded"
		if err := tx.SaveStep(sender); err != nil {
			return err
		}
		return tx.SaveStep(worker)
	})
	nested := submitCollaboration(t, e, run, worker, handoffInput{RequestID: "nested", TargetAgentID: run.Agents[2].ID, Task: "Collect supporting evidence", Role: "member"})
	steps = collaborationSteps(t, e.Store, run.ID)
	outerReturn := collaborationStep(t, steps, first.ContinuationID)
	innerReturn := collaborationStep(t, steps, nested.ContinuationID)
	child := collaborationStep(t, steps, nested.TaskID)
	if slices.Contains(outerReturn.DependsOn, worker.ID) || !slices.Contains(outerReturn.DependsOn, innerReturn.ID) {
		t.Fatalf("outer return bypasses nested completion: %+v", outerReturn)
	}
	if !slices.Equal(innerReturn.DependsOn, []string{worker.ID, child.ID}) || innerReturn.AgentID != worker.AgentID || child.Depth != worker.Depth+1 {
		t.Fatalf("incorrect nested return graph: return=%+v child=%+v", innerReturn, child)
	}
	if !slices.Equal(child.DependsOn, []string{worker.ID}) {
		t.Fatalf("nested child waits on its own continuation: %+v", child)
	}
	for _, old := range original[1:] {
		consumer := collaborationStep(t, steps, old.ID)
		if !slices.Contains(consumer.DependsOn, outerReturn.ID) || slices.Contains(consumer.DependsOn, child.ID) {
			t.Fatalf("consumer lost outer return: %+v", consumer)
		}
	}
}

func TestCollaborationContextReportsCurrentAvailabilityAndGrants(t *testing.T) {
	t.Parallel()
	e, run, sender := collaborationFixture(t)
	run.CoordinatorID = sender.AgentID
	run.Agents[1].Capabilities = []string{"source-verification"}
	run.Agents[1].Model = "claude-haiku-4-5"
	run.Agents[2].Model = "claude-haiku-4-5"
	e.AllowedModels = append(e.AllowedModels, run.Agents[1].Model)
	collaborationWrite(t, e.Store, func(tx *store.Tx) error {
		return tx.DeleteMember(run.WorkspaceID, run.Agents[2].ID)
	})
	text, err := e.collaborationContext(t.Context(), run, sender)
	if err != nil {
		t.Fatal(err)
	}
	var roster struct {
		CoordinatorID string `json:"coordinator_id"`
		CurrentStepID string `json:"current_step_id"`
		Members       []struct {
			ID           string    `json:"agent_id"`
			Available    bool      `json:"available"`
			Tools        []string  `json:"tools"`
			Capabilities []string  `json:"capabilities"`
			Rates        []float64 `json:"estimated_usd_per_million_in_out"`
		} `json:"members"`
		Tasks []domexec.Step `json:"tasks"`
	}
	start := strings.Index(text, "{")
	if start < 0 {
		t.Fatal("roster missing structured state")
	}
	if err := json.NewDecoder(strings.NewReader(text[start:])).Decode(&roster); err != nil {
		t.Fatal(err)
	}
	if roster.CoordinatorID != sender.AgentID || roster.CurrentStepID != sender.ID || len(roster.Tasks) != 1 || len(roster.Members) != 3 {
		t.Fatalf("incomplete runtime context: %+v", roster)
	}
	if len(roster.Members[1].Rates) != 2 || len(roster.Members[2].Rates) != 0 {
		t.Fatal("expose comparable rates only for available members with known prices")
	}
	// The retired workspace tool array no longer hides profile capabilities, so
	// the member stays available and the roster advertises its real tools.
	if !roster.Members[1].Available || !slices.Contains(roster.Members[1].Tools, "read_source") || !slices.Equal(roster.Members[1].Capabilities, []string{"source-verification"}) {
		t.Fatalf("current capabilities missing: %+v", roster.Members[1])
	}
	if len(roster.Members[1].Tools) <= 1 {
		t.Fatalf("retired workspace tool array still hid profile capabilities: %+v", roster.Members[1])
	}
	if roster.Members[2].Available || len(roster.Members[2].Tools) != 0 {
		t.Fatalf("revoked member shown as available: %+v", roster.Members[2])
	}
}

func TestGetTaskIsRunScopedAndReturnsCommittedOutputs(t *testing.T) {
	t.Parallel()
	e, run, sender := collaborationFixture(t)
	m, _, a := collaborationEvidence(t, e.Store, run, sender.AgentID)
	response, err := e.getTask(t.Context(), run, sender, collaborationJSON(t, map[string]any{"task_id": m.StepID}))
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Task      domexec.Step       `json:"task"`
		Messages  []domconv.Message  `json:"messages"`
		Artifacts []domconv.Artifact `json:"artifacts"`
	}
	if err := json.Unmarshal([]byte(response), &result); err != nil {
		t.Fatal(err)
	}
	if result.Task.ID != m.StepID || len(result.Messages) != 1 || result.Messages[0].ID != m.ID || len(result.Artifacts) != 1 || result.Artifacts[0].ID != a.ID {
		t.Fatalf("missing exact task outputs: %+v", result)
	}
	other := seedRun(t, e.Store)
	foreign := collaborationSteps(t, e.Store, other.ID)[0]
	for _, id := range []string{foreign.ID, domid.NewID()} {
		if response, err := e.getTask(t.Context(), run, sender, collaborationJSON(t, map[string]any{"task_id": id})); err == nil || response != "" {
			t.Fatalf("out-of-run task returned %q, %v", response, err)
		}
	}
}

func TestHandoffDeliversExactHistoricalInputs(t *testing.T) {
	t.Parallel()
	e, run, sender := collaborationFixture(t)
	oldRun := run
	oldRun.ID, oldRun.Status = domid.NewID(), "succeeded"
	oldStep := domexec.Step{ID: domid.NewID(), RunID: oldRun.ID, AgentID: sender.AgentID, Status: "succeeded"}
	m := domconv.Message{ID: domid.NewID(), ThreadID: run.ThreadID, RunID: oldRun.ID, StepID: oldStep.ID, AgentID: sender.AgentID, Role: "assistant", Status: "completed", Content: "historical-exact-message"}
	a := domconv.Artifact{ID: domid.NewID(), Version: 1, Revision: 1, ThreadID: run.ThreadID, RunID: oldRun.ID, StepID: oldStep.ID, Type: "note", Title: "Old finding", Body: "historical-exact-artifact-v1"}
	newer := a
	newer.Version, newer.Body = 2, "do-not-substitute-newer-artifact-v2"
	collaborationWrite(t, e.Store, func(tx *store.Tx) error {
		if err := tx.InsertRun(oldRun, domid.NewID(), "history"); err != nil {
			return err
		}
		if err := tx.SaveStep(oldStep); err != nil {
			return err
		}
		if err := tx.SaveMessage(m); err != nil {
			return err
		}
		if err := tx.SaveArtifact(a); err != nil {
			return err
		}
		return tx.SaveArtifact(newer)
	})
	refs := []string{m.ID, fmt.Sprintf("%s@%d", a.ID, a.Version)}
	receipt := submitCollaboration(t, e, run, sender, handoffInput{RequestID: "review-history", TargetAgentID: run.Agents[1].ID, Task: "Review the exact historical message and artifact", Role: "reviewer", ContextRefs: refs})
	collaborationWrite(t, e.Store, func(tx *store.Tx) error { sender.Status = "succeeded"; return tx.SaveStep(sender) })
	child := collaborationStep(t, collaborationSteps(t, e.Store, run.ID), receipt.TaskID)
	called := false
	e.Web = testutil.Web{}
	e.Runners = map[string]contract.Runner{"": testutil.Loop{Model: collaborationInspectModel(func(_ context.Context, request contract.Request, _ func(string) error) (contract.Response, error) {
		called = true
		text := request.Messages[0].Content[0].Text
		for _, expected := range []string{m.ID, a.ID, a.Body, m.Content, refs[1]} {
			if !strings.Contains(text, expected) {
				t.Errorf("delegated context omitted exact input %q", expected)
			}
		}
		if strings.Contains(text, newer.Body) {
			t.Error("newer artifact replaced explicitly selected historical version")
		}
		return contract.Response{StopReason: "end_turn"}, nil
	})}}
	// Empty history proves selected refs are delivered separately from recent-history retention.
	got := e.executeStep(t.Context(), run, child, nil, nil, nil)
	if got.Status != "succeeded" || !called {
		t.Fatalf("delegated step failed: %+v called=%v", got, called)
	}
}

func TestGetTaskTracksOwnNestedFinalState(t *testing.T) {
	t.Parallel()
	e, run, sender := collaborationFixture(t)
	first := submitCollaboration(t, e, run, sender, handoffInput{RequestID: "outer", TargetAgentID: run.Agents[1].ID, Task: "Research", Role: "researcher"})
	worker := collaborationStep(t, collaborationSteps(t, e.Store, run.ID), first.TaskID)
	worker.Status = "running"
	collaborationWrite(t, e.Store, func(tx *store.Tx) error {
		sender.Status = "succeeded"
		if err := tx.SaveStep(sender); err != nil {
			return err
		}
		return tx.SaveStep(worker)
	})
	nested := submitCollaboration(t, e, run, worker, handoffInput{RequestID: "nested", TargetAgentID: run.Agents[2].ID, Task: "Inspect evidence", Role: "member"})
	worker.Status = "succeeded"
	collaborationWrite(t, e.Store, func(tx *store.Tx) error {
		if err := tx.SaveStep(worker); err != nil {
			return err
		}
		return tx.SaveMessage(domconv.Message{ID: domid.NewID(), ThreadID: run.ThreadID, RunID: run.ID, StepID: worker.ID, AgentID: worker.AgentID, Status: "completed", Content: "Only a submission acknowledgement"})
	})
	for _, status := range []string{"pending", "running", "failed", "succeeded"} {
		t.Run(status, func(t *testing.T) {
			final := collaborationStep(t, collaborationSteps(t, e.Store, run.ID), nested.ContinuationID)
			final.Status = status
			final.Error = ""
			if status == "failed" {
				final.Error = "nested aggregation failed"
			}
			collaborationWrite(t, e.Store, func(tx *store.Tx) error {
				if err := tx.SaveStep(final); err != nil {
					return err
				}
				if status == "succeeded" {
					return tx.SaveMessage(domconv.Message{ID: domid.NewID(), ThreadID: run.ThreadID, RunID: run.ID, StepID: final.ID, AgentID: final.AgentID, Status: "completed", Content: "Final nested result"})
				}
				return nil
			})
			response, err := e.getTask(t.Context(), run, sender, collaborationJSON(t, map[string]any{"task_id": first.TaskID}))
			if err != nil {
				t.Fatal(err)
			}
			var result struct {
				Task     domexec.Step      `json:"task"`
				Status   string            `json:"status"`
				Final    domexec.Step      `json:"final_step"`
				Messages []domconv.Message `json:"messages"`
			}
			if err := json.Unmarshal([]byte(response), &result); err != nil {
				t.Fatal(err)
			}
			if result.Task.ID != worker.ID || result.Final.ID != final.ID || result.Status != status || result.Final.Error != final.Error {
				t.Fatalf("get_task reported invocation completion instead of nested final state: %+v", result)
			}
			if status == "succeeded" {
				if len(result.Messages) != 1 || result.Messages[0].Content != "Final nested result" {
					t.Fatalf("get_task lost final nested result: %+v", result)
				}
			} else if len(result.Messages) != 0 {
				t.Fatalf("submission acknowledgement exposed as final result: %+v", result)
			}
		})
	}
}

func TestGetTaskBoundsWholeResponseIncludingFindings(t *testing.T) {
	t.Parallel()
	e, run, sender := collaborationFixture(t)
	sender.Instruction = strings.Repeat("t", 6000)
	findings := []domconv.Finding{}
	for i := 0; i < 50; i++ {
		findings = append(findings, domconv.Finding{Title: fmt.Sprintf("Finding %d", i), Detail: strings.Repeat("d", 950), Status: "insufficient_evidence", SourceIDs: []string{}})
	}
	a := domconv.Artifact{ID: domid.NewID(), Version: 1, Revision: 1, ThreadID: run.ThreadID, RunID: run.ID, StepID: sender.ID, Type: "note", Title: "Large valid report", Body: strings.Repeat("b", 6000), Findings: findings, SourceIDs: []string{}, Limitations: []string{}}
	publication := collaborationJSON(t, map[string]any{"type": a.Type, "title": a.Title, "body": a.Body, "findings": a.Findings, "source_ids": a.SourceIDs, "limitations": a.Limitations})
	if len(publication) > 65536 {
		t.Fatalf("fixture exceeds accepted tool input budget: %d", len(publication))
	}
	if err := ValidateArtifact(a, "", nil); err != nil {
		t.Fatalf("fixture is not a valid publication: %v", err)
	}
	collaborationWrite(t, e.Store, func(tx *store.Tx) error {
		if err := tx.SaveStep(sender); err != nil {
			return err
		}
		if err := tx.SaveMessage(domconv.Message{ID: domid.NewID(), ThreadID: run.ThreadID, RunID: run.ID, StepID: sender.ID, AgentID: sender.AgentID, Status: "completed", Content: strings.Repeat("m", 20000)}); err != nil {
			return err
		}
		return tx.SaveArtifact(a)
	})
	response, err := e.getTask(t.Context(), run, sender, collaborationJSON(t, map[string]any{"task_id": sender.ID}))
	if err != nil {
		t.Fatal(err)
	}
	if len(response) > 65536 {
		t.Fatalf("accepted task output would fatally exceed the MCP observation budget: %d bytes", len(response))
	}
	if !strings.Contains(response, "truncated") {
		t.Fatal("bounded response omitted explicit truncation marker")
	}
}

func TestSubmitHandoffUnicodeLimitMatchesSchema(t *testing.T) {
	t.Parallel()
	e, run, sender := collaborationFixture(t)
	in := handoffInput{RequestID: "unicode-task", TargetAgentID: run.Agents[1].ID, Task: strings.Repeat("猫", 2100), Role: "member"}
	var def contract.Tool
	for _, tool := range collaborationTools(run) {
		if tool.Name == "handoff_task" {
			def = tool
		}
	}
	var value any
	if err := json.Unmarshal(collaborationJSON(t, in), &value); err != nil {
		t.Fatal(err)
	}
	if err := compileCollaborationSchema(t, def).Validate(value); err != nil {
		t.Fatalf("input should fit advertised character limit: %v", err)
	}
	submitCollaboration(t, e, run, sender, in)
}

// TestShortTaskResultKeepsHeadAndTail is the A27 truncation regression: the
// inline preview keeps the opening and, crucially, the closing conclusion
// instead of losing a counterexample that sits at the end of a long body.
func TestShortTaskResultKeepsHeadAndTail(t *testing.T) {
	t.Parallel()
	head := "开头结论：" + strings.Repeat("a", 4000)
	tail := "尾部反证：单一来源不足以支持均价结论。"
	value := head + strings.Repeat("中", 4000) + tail
	got := shortTaskResult(value)
	if !utf8.ValidString(got) {
		t.Fatal("task result truncation cut a Unicode code point")
	}
	if len(got) >= len(value) {
		t.Fatal("large result was not truncated")
	}
	if !strings.HasPrefix(got, "开头结论：") {
		t.Fatal("head was dropped from the preview")
	}
	if !strings.HasSuffix(got, tail) {
		t.Fatalf("tail conclusion was dropped from the preview: %q", got[len(got)-40:])
	}
	if !strings.Contains(got, "省略") || !strings.Contains(got, "read_context") {
		t.Fatalf("omitted middle was not explained: %q", got)
	}
	// A body under the limit is returned byte-for-byte.
	if short := shortTaskResult("短文"); short != "短文" {
		t.Fatalf("short body changed: %q", short)
	}
}

func TestUnusedUnavailableRosterMemberDoesNotBlockDirectAnswer(t *testing.T) {
	t.Parallel()
	s, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	run := seedFreeRun(t, s)
	collaborationWrite(t, s, func(tx *store.Tx) error {
		profile, err := tx.Agent(run.Agents[2].ID)
		if err != nil {
			return err
		}
		profile.Disabled = true
		return tx.SaveAgent(profile)
	})
	called := false
	m := collaborationInspectModel(func(_ context.Context, _ contract.Request, emit func(string) error) (contract.Response, error) {
		called = true
		if err := emit("Direct answer without delegation"); err != nil {
			return contract.Response{}, err
		}
		return contract.Response{StopReason: "end_turn"}, nil
	})
	e := Engine{Store: s, Runners: map[string]contract.Runner{"": testutil.Loop{Model: m}}, AllowedModels: []string{"test"}, Web: testutil.Web{}}
	ctx, cancel := context.WithCancel(t.Context())
	if err := e.Start(ctx); err != nil {
		cancel()
		t.Fatal(err)
	}
	got := awaitRun(t, s, run.ID)
	cancel()
	e.Wait()
	if got.Status != "succeeded" || !called {
		t.Fatalf("unused unavailable teammate blocked a direct answer: %+v called=%v", got, called)
	}
}

func TestNestedReturnFailureIsDeliveredToOuterCaller(t *testing.T) {
	t.Parallel()
	s, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	run := seedFreeRun(t, s)
	returned := false
	m := collaborationInspectModel(func(ctx context.Context, request contract.Request, emit func(string) error) (contract.Response, error) {
		answer := func(text string) (contract.Response, error) {
			if err := emit(text); err != nil {
				return contract.Response{}, err
			}
			return contract.Response{StopReason: "end_turn"}, nil
		}
		if len(request.Messages) > 1 {
			return answer("Submission accepted")
		}
		text := request.Messages[0].Content[0].Text
		var roster struct {
			CurrentStepID string `json:"current_step_id"`
		}
		start := strings.Index(text, "{")
		if start < 0 {
			return contract.Response{}, errors.New("missing roster")
		}
		if err := json.NewDecoder(strings.NewReader(text[start:])).Decode(&roster); err != nil {
			return contract.Response{}, err
		}
		var steps []domexec.Step
		if err := s.Read(ctx, func(tx *store.Tx) error { var err error; steps, err = tx.Steps(run.ID); return err }); err != nil {
			return contract.Response{}, err
		}
		step := collaborationStep(t, steps, roster.CurrentStepID)
		call := func(target, task string) (contract.Response, error) {
			in := handoffInput{RequestID: task, TargetAgentID: target, Task: task, Role: "member"}
			return contract.Response{StopReason: "tool_use", Blocks: []contract.Block{{Type: "tool_use", ID: domid.NewID(), Name: "handoff_task", Input: collaborationJSON(t, in)}}}, nil
		}
		switch {
		case step.Kind == "":
			return call(run.Agents[1].ID, "outer-work")
		case step.Kind == "handoff" && step.AgentID == run.Agents[1].ID:
			return call(run.Agents[2].ID, "nested-work")
		case step.Kind == "handoff":
			return answer("Leaf result")
		case step.Kind == "continuation" && step.AgentID == run.Agents[1].ID:
			return contract.Response{}, errors.New("nested return failed to aggregate")
		case step.Kind == "continuation":
			returned = true
			if !strings.Contains(text, "nested return failed to aggregate") {
				t.Error("nested final failure was hidden from outer caller")
			}
			return answer("Nested work failed; preserving the limitation")
		}
		return contract.Response{}, errors.New("unexpected test step")
	})
	e := Engine{Store: s, Runners: map[string]contract.Runner{"": testutil.Loop{Model: m}}, AllowedModels: []string{"test"}, Web: testutil.Web{}}
	ctx, cancel := context.WithCancel(t.Context())
	if err := e.Start(ctx); err != nil {
		cancel()
		t.Fatal(err)
	}
	got := awaitRun(t, s, run.ID)
	cancel()
	e.Wait()
	if !returned || got.Status != "failed" || !strings.Contains(got.Error, "nested return failed to aggregate") {
		t.Fatalf("nested failure did not return and settle honestly: run=%+v returned=%v", got, returned)
	}
	for _, step := range collaborationSteps(t, s, run.ID) {
		if step.Status == "pending" || step.Status == "running" {
			t.Fatalf("nested failure left an unsettled task: %+v", step)
		}
	}
}

func TestRestartInterruptsDynamicChildrenAndContinuations(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "state.sqlite")
	s, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	run := seedFreeRun(t, s)
	run.Status = "running"
	sender := collaborationSteps(t, s, run.ID)[0]
	sender.Status = "running"
	collaborationWrite(t, s, func(tx *store.Tx) error {
		if err := tx.SaveRun(run); err != nil {
			return err
		}
		return tx.SaveStep(sender)
	})
	e := Engine{Store: s, AllowedModels: []string{"test"}}
	receipt := submitCollaboration(t, &e, run, sender, handoffInput{RequestID: "before-restart", TargetAgentID: run.Agents[1].ID, Task: "Read sources", Role: "member"})
	worker := collaborationStep(t, collaborationSteps(t, s, run.ID), receipt.TaskID)
	worker.Status = "running"
	partial := domconv.Message{ID: domid.NewID(), ThreadID: run.ThreadID, RunID: run.ID, StepID: worker.ID, AgentID: worker.AgentID, Status: "processing", Content: "Preserved partial result"}
	collaborationWrite(t, s, func(tx *store.Tx) error {
		sender.Status = "succeeded"
		if err := tx.SaveStep(sender); err != nil {
			return err
		}
		if err := tx.SaveStep(worker); err != nil {
			return err
		}
		if err := tx.SaveAttempt(domexec.Attempt{ID: domid.NewID(), RunID: run.ID, StepID: worker.ID, Number: 1, Status: "running", Reason: "initial", StartedAt: domid.Now(), Process: &domexec.ProcessRef{PID: 999999, PGID: 999999, Start: "Mon Jan  1 00:00:00 2001"}}); err != nil {
			return err
		}
		return tx.SaveMessage(partial)
	})
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	called := false
	e = Engine{Store: s, Runners: map[string]contract.Runner{"": testutil.Loop{Model: collaborationInspectModel(func(_ context.Context, _ contract.Request, emit func(string) error) (contract.Response, error) {
		called = true
		if err := emit("resumed dynamic result"); err != nil {
			return contract.Response{}, err
		}
		return contract.Response{StopReason: "end_turn"}, nil
	})}}, AllowedModels: []string{"test"}, Web: testutil.Web{}}
	ctx, cancel := context.WithCancel(t.Context())
	if err := e.Start(ctx); err != nil {
		cancel()
		t.Fatal(err)
	}
	got := awaitRun(t, s, run.ID)
	cancel()
	e.Wait()
	if got.Status != "succeeded" || !called || got.RecoveryCount != 1 {
		t.Fatalf("restart did not continue dynamic work: run=%+v called=%v", got, called)
	}
	steps := collaborationSteps(t, s, run.ID)
	for _, id := range []string{receipt.TaskID, receipt.ContinuationID} {
		if step := collaborationStep(t, steps, id); step.Status != "succeeded" {
			t.Fatalf("dynamic step did not resume: %+v", step)
		}
	}
	handoffs := 0
	for _, step := range steps {
		if step.Kind == "handoff" {
			handoffs++
		}
	}
	if handoffs != 1 {
		t.Fatalf("restart duplicated a handoff: %d", handoffs)
	}
	if err := s.Read(t.Context(), func(tx *store.Tx) error {
		messages, err := tx.Messages(run.ThreadID)
		if err != nil {
			return err
		}
		preserved := false
		for _, message := range messages {
			if message.Content == partial.Content && message.Status == "interrupted" {
				preserved = true
			}
		}
		if !preserved {
			return fmt.Errorf("partial result was not preserved honestly: %+v", messages)
		}
		attempts, err := tx.Attempts(run.ID)
		if err != nil {
			return err
		}
		seen := 0
		for _, attempt := range attempts {
			if attempt.StepID == receipt.TaskID {
				seen++
				if attempt.Number == 1 && attempt.Status != "interrupted" {
					return fmt.Errorf("first attempt status=%s", attempt.Status)
				}
				if attempt.Number == 2 && attempt.Status != "succeeded" {
					return fmt.Errorf("second attempt status=%s", attempt.Status)
				}
			}
		}
		if seen != 2 {
			return fmt.Errorf("retry attempts missing: %+v", attempts)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

type collaborationInspectModel func(context.Context, contract.Request, func(string) error) (contract.Response, error)

func (m collaborationInspectModel) Complete(ctx context.Context, request contract.Request, emit func(string) error) (contract.Response, error) {
	return m(ctx, request, emit)
}

type collaborationReceipt struct {
	TaskID         string `json:"task_id"`
	ContinuationID string `json:"continuation_id"`
	Status         string `json:"status"`
}

func TestIndependentReviewRejectsTheTargetsOwnReferences(t *testing.T) {
	e, run, sender := collaborationFixture(t)
	own, _, _ := collaborationEvidence(t, e.Store, run, run.Agents[2].ID)
	in := handoffInput{RequestID: "self-review", TargetAgentID: run.Agents[2].ID, Task: "Review this evidence", Role: "reviewer", ContextRefs: []string{own.ID}}
	if result, err := e.submitHandoff(t.Context(), run, sender, collaborationJSON(t, in)); err == nil || result != "" {
		t.Fatal("a reviewer was assigned their own referenced work")
	} else {
		for _, want := range []string{"target reviewer", own.ID, "omit the target's own replies"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("rejection is not correctable (%q missing): %v", want, err)
			}
		}
	}
	// The same work remains reviewable by a member who did not author it.
	in.RequestID, in.TargetAgentID = "independent-review", run.Agents[1].ID
	if _, err := e.submitHandoff(t.Context(), run, sender, collaborationJSON(t, in)); err != nil {
		t.Fatalf("independent review target was refused: %v", err)
	}
}

func collaborationFixture(t *testing.T) (*Engine, domexec.Run, domexec.Step) {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	run := seedRun(t, s)
	run.Input = domexec.RunInput{Message: "Compare the available evidence", Targets: []string{run.Agents[0].ID}}
	run.Status = "running"
	var sender domexec.Step
	collaborationWrite(t, s, func(tx *store.Tx) error {
		if err := tx.SaveRun(run); err != nil {
			return err
		}
		steps, err := tx.Steps(run.ID)
		if err != nil {
			return err
		}
		sender = steps[0]
		sender.Status, sender.Role = "running", "member"
		return tx.SaveStep(sender)
	})
	return &Engine{Store: s, AllowedModels: []string{"test"}}, run, sender
}

func collaborationEvidence(t *testing.T, s *store.Store, run domexec.Run, authorID string) (domconv.Message, domconv.Source, domconv.Artifact) {
	t.Helper()
	stepID := ""
	for _, step := range collaborationSteps(t, s, run.ID) {
		if step.AgentID == authorID {
			stepID = step.ID
			break
		}
	}
	if stepID == "" {
		// One addressed member per run means a seeded run may have no step for the
		// author under test; give the author a completed step of its own.
		author := domws.Agent{ID: authorID}
		if index := slices.IndexFunc(run.Agents, func(a domws.Agent) bool { return a.ID == authorID }); index >= 0 {
			author = run.Agents[index]
		}
		stepID = domid.NewID()
		created := domexec.Step{ID: stepID, RunID: run.ID, AgentID: authorID, AgentName: author.DisplayName, Role: "responder", Instruction: "produce evidence", Status: "succeeded"}
		collaborationWrite(t, s, func(tx *store.Tx) error { return tx.SaveStep(created) })
	}
	m := domconv.Message{ID: domid.NewID(), ThreadID: run.ThreadID, RunID: run.ID, StepID: stepID, AgentID: authorID, Role: "assistant", Content: "Evidence-based finding", Status: "completed"}
	source := domconv.Source{ID: domid.NewID(), WorkspaceID: run.WorkspaceID, ThreadID: run.ThreadID, RunID: run.ID, Kind: "web", Content: "Captured evidence"}
	a := domconv.Artifact{ID: domid.NewID(), Version: 1, Revision: 1, ThreadID: run.ThreadID, RunID: run.ID, StepID: stepID, Type: "note", Title: "Finding", Body: "Evidence-based finding"}
	collaborationWrite(t, s, func(tx *store.Tx) error {
		if err := tx.SaveMessage(m); err != nil {
			return err
		}
		if err := tx.SaveSource(source); err != nil {
			return err
		}
		return tx.SaveArtifact(a)
	})
	return m, source, a
}

func submitCollaboration(t *testing.T, e *Engine, run domexec.Run, sender domexec.Step, in handoffInput) collaborationReceipt {
	t.Helper()
	response, err := e.submitHandoff(t.Context(), run, sender, collaborationJSON(t, in))
	if err != nil {
		t.Fatal(err)
	}
	var receipt collaborationReceipt
	if err := json.Unmarshal([]byte(response), &receipt); err != nil {
		t.Fatal(err)
	}
	if receipt.TaskID == "" || receipt.ContinuationID == "" || receipt.Status != "accepted" {
		t.Fatalf("invalid submission receipt: %+v", receipt)
	}
	return receipt
}

func collaborationJSON(t *testing.T, value any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func collaborationWrite(t *testing.T, s *store.Store, fn func(*store.Tx) error) {
	t.Helper()
	if err := s.Write(t.Context(), fn); err != nil {
		t.Fatal(err)
	}
}

func collaborationSteps(t *testing.T, s *store.Store, runID string) []domexec.Step {
	t.Helper()
	var result []domexec.Step
	if err := s.Read(t.Context(), func(tx *store.Tx) error { var err error; result, err = tx.Steps(runID); return err }); err != nil {
		t.Fatal(err)
	}
	return result
}

func collaborationStep(t *testing.T, steps []domexec.Step, id string) domexec.Step {
	t.Helper()
	for _, step := range steps {
		if step.ID == id {
			return step
		}
	}
	t.Fatalf("step %s missing", id)
	return domexec.Step{}
}

func collaborationEvents(t *testing.T, s *store.Store, runID string) []domconv.Event {
	t.Helper()
	var result []domconv.Event
	if err := s.Read(context.Background(), func(tx *store.Tx) error { var err error; result, err = tx.Events(runID, 0); return err }); err != nil {
		t.Fatal(err)
	}
	return result
}

func skillVersion(t *testing.T, id string) string {
	t.Helper()
	reg, err := skill.New(builtinassets.BuiltinFS)
	if err != nil {
		t.Fatal(err)
	}
	for _, info := range reg.List() {
		if info.ID == id {
			return info.Version
		}
	}
	t.Fatalf("skill %s missing", id)
	return ""
}

func compileCollaborationSchema(t *testing.T, def contract.Tool) *jsonschema.Schema {
	t.Helper()
	compiler := jsonschema.NewCompiler()
	resource := "https://cocogem.test/" + def.Name + ".json"
	var value any
	if err := json.Unmarshal(collaborationJSON(t, def.Schema), &value); err != nil {
		t.Fatal(err)
	}
	if err := compiler.AddResource(resource, value); err != nil {
		t.Fatal(err)
	}
	schema, err := compiler.Compile(resource)
	if err != nil {
		t.Fatal(err)
	}
	return schema
}
