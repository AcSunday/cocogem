package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	appctx "github.com/AcSunday/cocogem/internal/context"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	"github.com/AcSunday/cocogem/internal/session"

	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/testutil"
)

func seedPublicationRun(t *testing.T, s *store.Store, role string) domexec.Run {
	t.Helper()
	ws := domws.Workspace{ID: domid.NewID(), Name: "publication", Revision: 1}
	member := domws.Agent{ID: domid.NewID(), WorkspaceID: ws.ID, DisplayName: "发布者", Handle: "publisher", Model: "default", Executor: "claude", Revision: 1}
	thread := domconv.Thread{ID: domid.NewID(), WorkspaceID: ws.ID, Revision: 1, UpdatedAt: domid.Now()}
	run := domexec.Run{ID: domid.NewID(), WorkspaceID: ws.ID, Workspace: ws, ThreadID: thread.ID, Status: "queued", CreatedAt: domid.Now(), Agents: []domws.Agent{member}, Input: domexec.RunInput{Message: "验证发布契约", ResearchScope: "given_sources", SourceURLs: testutil.Sources}}
	step := domexec.Step{ID: domid.NewID(), RunID: run.ID, AgentID: member.ID, AgentName: member.DisplayName, Role: role, Instruction: "发布结果", Status: "pending"}
	if err := s.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(ws); err != nil {
			return err
		}
		if err := tx.SaveAgent(member); err != nil {
			return err
		}
		if err := tx.SaveThread(thread); err != nil {
			return err
		}
		if err := tx.InsertRun(run, domid.NewID(), "contract"); err != nil {
			return err
		}
		return tx.SaveStep(step)
	}); err != nil {
		t.Fatal(err)
	}
	return run
}

type optionalSearchWeb struct {
	testutil.Web
	enabled bool
}

func (web optionalSearchWeb) SearchEnabled() bool { return web.enabled }

func TestResearchScopeControlsDiscoveryAndMessageLinks(t *testing.T) {
	for _, tc := range []struct {
		name    string
		scope   string
		message string
		search  bool
		native  []string
		wantOK  bool
		wantErr string
	}{
		{"auto without links", "auto", "研究协作方法并独立核对", true, []string{"WebSearch", "WebFetch"}, true, ""},
		{"auto with message link and no search", "auto", "研究 " + testutil.Sources[0], false, []string{"WebFetch"}, true, ""},
		{"legacy given sources", "given_sources", "研究 " + testutil.Sources[0], true, nil, false, "given-source research scope"},
		{"legacy empty scope", "", "研究 " + testutil.Sources[0], true, nil, false, "given-source research scope"},
		{"explicit discovery requires search", "web_discovery", "研究协作方法", false, nil, false, "online search is unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			run := seedPublicationRun(t, s, "responder")
			run.Input.ResearchScope, run.Input.Message, run.Input.SourceURLs = tc.scope, tc.message, nil
			if err := s.Write(t.Context(), func(tx *store.Tx) error { return tx.SaveRun(run) }); err != nil {
				t.Fatal(err)
			}
			runner := nativeRunnerFunc(func(ctx context.Context, request contract.Request, execute contract.Execute, observe contract.Observe) error {
				if !slices.Equal(request.NativeTools, tc.native) {
					return fmt.Errorf("native tools = %v, want %v", request.NativeTools, tc.native)
				}
				if request.WorkspaceRoot != "" {
					return errors.New("empty workspace unexpectedly received a native root")
				}
				if tc.scope == "auto" && len(request.RequiredTools) != 0 {
					return fmt.Errorf("auto unexpectedly requires tools: %v", request.RequiredTools)
				}
				if tc.scope == "auto" && !strings.Contains(request.StepTail, "Reviewers must independently read evidence") {
					return errors.New("independent research guidance missing")
				}
				hasSearch := slices.ContainsFunc(request.Tools, func(tool contract.Tool) bool { return tool.Name == "web_search" })
				if hasSearch != tc.search {
					return fmt.Errorf("search exposure = %v, want %v", hasSearch, tc.search)
				}
				if !tc.search && !strings.Contains(request.StepTail, "Online search is unavailable") {
					return errors.New("search limitation missing")
				}
				if tc.scope == "auto" && tc.search {
					if _, err := execute(ctx, "web_search", json.RawMessage(`{"query":"协作方法"}`)); err != nil {
						return err
					}
				}
				_, err := execute(ctx, "fetch_url", json.RawMessage(`{"url":"`+testutil.Sources[0]+`"}`))
				if err != nil {
					return err
				}
				return observe("text", map[string]any{"text": "research result"})
			})
			e := Engine{Store: s, Runners: map[string]contract.Runner{"claude": runner}, Web: optionalSearchWeb{enabled: tc.search}}
			cancel, wait := startEngine(t, &e)
			defer wait()
			defer cancel()
			got := awaitRun(t, s, run.ID)
			if (got.Status == "succeeded") != tc.wantOK {
				t.Fatalf("run status = %s, error = %s", got.Status, got.Error)
			}
			if !tc.wantOK {
				if !strings.Contains(got.Error, tc.wantErr) {
					t.Fatalf("run error = %q, want %q", got.Error, tc.wantErr)
				}
				return
			}
			if err := s.Read(t.Context(), func(tx *store.Tx) error {
				sources, err := tx.Sources(run.ThreadID)
				if err != nil {
					return err
				}
				if !slices.ContainsFunc(sources, func(source domconv.Source) bool { return source.Kind == "web" && source.URL == testutil.Sources[0] }) {
					return errors.New("read original was not captured")
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func artifactWithStatus(kind, status string) (domconv.Artifact, []domconv.Source) {
	sources := []domconv.Source{{ID: "captured", Kind: "file"}}
	return domconv.Artifact{
		Type: kind, Title: "title", Body: "body", SourceIDs: []string{"captured"},
		Findings: []domconv.Finding{{Title: "finding", Detail: "detail", Status: status, Severity: "high", SourceIDs: []string{"captured"}}},
	}, sources
}

func TestPublishSchemaMatchesValidatorStatuses(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	cases := []struct {
		name        string
		role        string
		publishType string
		statuses    []string
	}{
		{"note", "responder", "note", []string{"supported", "confirmed", "disputed", "insufficient_evidence"}},
		{"reviewer note", "reviewer", "note", []string{"supported", "confirmed", "disputed", "insufficient_evidence"}},
	}
	runs := make([]domexec.Run, len(cases))
	for i, tc := range cases {
		runs[i] = seedPublicationRun(t, s, tc.role)
	}
	var mu sync.Mutex
	visibleStatuses := map[string][]string{}
	visibleTypes := map[string][]string{}
	runner := nativeRunnerFunc(func(ctx context.Context, request contract.Request, execute contract.Execute, observe contract.Observe) error {
		match := rolePattern.FindStringSubmatch(request.System)
		if match == nil {
			return errors.New("request has no step role")
		}
		role := match[1]
		for _, tool := range request.Tools {
			if tool.Name != "publish_artifact" {
				continue
			}
			properties := tool.Schema["properties"].(map[string]any)
			findingProperties := properties["findings"].(map[string]any)["items"].(map[string]any)["properties"].(map[string]any)
			mu.Lock()
			visibleTypes[role] = properties["type"].(map[string]any)["enum"].([]string)
			visibleStatuses[role] = findingProperties["status"].(map[string]any)["enum"].([]string)
			mu.Unlock()
		}
		mu.Lock()
		types := visibleTypes[role]
		mu.Unlock()
		if len(types) != 1 {
			return errors.New("request does not expose exactly one publish type")
		}
		payload, _ := json.Marshal(map[string]any{"type": types[0], "title": "契约检查", "body": "正文", "findings": []any{}, "source_ids": []string{}, "limitations": []string{}})
		_, err := execute(ctx, "publish_artifact", payload)
		return err
	})
	e := Engine{Store: s, Runners: map[string]contract.Runner{"claude": runner}, Web: testutil.Web{}}
	cancel, wait := startEngine(t, &e)
	defer wait()
	defer cancel()
	for i, run := range runs {
		if got := awaitRun(t, s, run.ID); got.Status != "succeeded" {
			t.Fatalf("%s run did not publish: %+v", cases[i].name, got)
		}
	}
	allStatuses := []string{"supported", "confirmed", "disputed", "insufficient_evidence"}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mu.Lock()
			types := visibleTypes[tc.role]
			statuses := visibleStatuses[tc.role]
			mu.Unlock()
			if !slices.Equal(types, []string{tc.publishType}) {
				t.Fatalf("visible publish type = %v, want %s", types, tc.publishType)
			}
			if !slices.Equal(statuses, tc.statuses) {
				t.Fatalf("visible statuses for %s = %v, want %v", tc.publishType, statuses, tc.statuses)
			}
			for _, status := range tc.statuses {
				artifact, sources := artifactWithStatus(tc.publishType, status)
				if err := ValidateArtifact(artifact, tc.publishType, sources); err != nil {
					t.Fatalf("schema allows %q but validator rejects: %v", status, err)
				}
			}
			for _, status := range allStatuses {
				if slices.Contains(tc.statuses, status) {
					continue
				}
				artifact, sources := artifactWithStatus(tc.publishType, status)
				if err := ValidateArtifact(artifact, tc.publishType, sources); err == nil {
					t.Fatalf("schema hides %q but validator accepts it", status)
				}
			}
		})
	}
}

func TestResearchReportStatusErrorGuidesCorrectionAndPublishesOneArtifact(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	run := seedPublicationRun(t, s, "responder")
	var rejection string
	runner := nativeRunnerFunc(func(ctx context.Context, request contract.Request, execute contract.Execute, observe contract.Observe) error {
		result, err := execute(ctx, "fetch_url", json.RawMessage(`{"url":"`+testutil.Sources[0]+`"}`))
		if err != nil {
			return err
		}
		var captured struct {
			SourceID string `json:"source_id"`
		}
		if err := json.Unmarshal([]byte(result), &captured); err != nil {
			return err
		}
		if captured.SourceID == "" {
			return errors.New("fetch_url did not capture a source")
		}
		publish := func(status string) (string, error) {
			payload, _ := json.Marshal(map[string]any{
				"type": "research_report", "title": "研究报告", "body": "正文", "limitations": []string{},
				"source_ids": []string{captured.SourceID},
				"findings":   []any{map[string]any{"title": "结论", "detail": "证据", "status": status, "source_ids": []string{captured.SourceID}}},
			})
			return execute(ctx, "publish_artifact", payload)
		}
		if _, err := publish("confirmed"); err == nil {
			return errors.New("confirmed research finding was accepted")
		} else {
			rejection = err.Error()
		}
		_, err = publish("supported")
		return err
	})
	e := Engine{Store: s, Runners: map[string]contract.Runner{"claude": runner}, Web: testutil.Web{}}
	cancel, wait := startEngine(t, &e)
	defer wait()
	defer cancel()
	got := awaitRun(t, s, run.ID)
	if got.Status != "succeeded" {
		t.Fatalf("corrected publication did not succeed: %+v (rejection: %s)", got, rejection)
	}
	if !strings.Contains(rejection, "invalid research finding status") ||
		!strings.Contains(rejection, `"confirmed"`) ||
		!strings.Contains(rejection, "allowed statuses: supported, disputed, insufficient_evidence") {
		t.Fatalf("rejection did not explain the legal statuses: %q", rejection)
	}
	if err := s.Read(t.Context(), func(tx *store.Tx) error {
		artifacts, err := tx.Artifacts(run.ThreadID)
		if err != nil {
			return err
		}
		if len(artifacts) != 1 {
			return fmt.Errorf("published %d artifacts, want 1", len(artifacts))
		}
		artifact := artifacts[0]
		if artifact.Type != "research_report" || len(artifact.Findings) != 1 || artifact.Findings[0].Status != "supported" {
			return fmt.Errorf("unexpected artifact: %+v", artifact)
		}
		sources, err := tx.Sources(run.ThreadID)
		if err != nil {
			return err
		}
		if len(sources) != 1 || !slices.Contains(artifact.SourceIDs, sources[0].ID) {
			return fmt.Errorf("artifact does not cite the captured source: %+v", sources)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestNativeFirstGuidanceNamesActualToolsAndMarksOnlyTheirFallbacks(t *testing.T) {
	for _, tc := range []struct {
		name       string
		executor   string
		scope      string
		root       bool
		wantNative []string
		marked     map[string]string
		unmarked   []string
		nativeWeb  bool
	}{
		{
			name: "claude auto", executor: "claude", scope: "auto", root: true,
			wantNative: []string{"Read", "Glob", "Grep", "WebSearch", "WebFetch"},
			marked:     map[string]string{"read_file": "Read", "list_files": "Glob", "search_content": "Grep", "web_search": "WebSearch", "fetch_url": "WebFetch"},
			unmarked:   []string{"read_source", "publish_artifact"},
			nativeWeb:  true,
		},
		{
			name: "claude given sources", executor: "claude", scope: "given_sources", root: true,
			wantNative: []string{"Read", "Glob", "Grep"},
			marked:     map[string]string{"read_file": "Read", "list_files": "Glob", "search_content": "Grep"},
			unmarked:   []string{"web_search", "fetch_url", "read_source", "publish_artifact"},
		},
		{
			name: "codex auto", executor: "codex", scope: "auto", root: true,
			wantNative: []string{"web_search"},
			marked:     map[string]string{"web_search": "web_search", "fetch_url": "web_search"},
			unmarked:   []string{"read_file", "list_files", "search_content", "read_source", "publish_artifact"},
			nativeWeb:  true,
		},
		{
			name: "no native capabilities", executor: "claude", scope: "given_sources",
			unmarked: []string{"web_search", "fetch_url", "read_source", "publish_artifact"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			run := seedPublicationRun(t, s, "responder")
			run.Input.ResearchScope = tc.scope
			run.Agents[0].Executor = tc.executor
			if tc.root {
				root, err := filepath.EvalSymlinks(t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				run.Workspace.Root = root
			}
			if err := s.Write(t.Context(), func(tx *store.Tx) error {
				member, err := tx.Agent(run.Agents[0].ID)
				if err != nil {
					return err
				}
				member.Executor, member.Revision = tc.executor, member.Revision+1
				if err := tx.SaveAgent(member); err != nil {
					return err
				}
				workspace, err := tx.Workspace(run.WorkspaceID)
				if err != nil {
					return err
				}
				workspace.Root = run.Workspace.Root
				if err := tx.SaveWorkspace(workspace); err != nil {
					return err
				}
				return tx.SaveRun(run)
			}); err != nil {
				t.Fatal(err)
			}
			var got contract.Request
			runner := nativeRunnerFunc(func(_ context.Context, request contract.Request, _ contract.Execute, observe contract.Observe) error {
				got = request
				return observe("text", map[string]any{"text": "native guidance reply"})
			})
			e := Engine{Store: s, Runners: map[string]contract.Runner{tc.executor: runner}, Web: testutil.Web{}}
			cancel, wait := startEngine(t, &e)
			defer wait()
			defer cancel()
			if settled := awaitRun(t, s, run.ID); settled.Status != "succeeded" {
				t.Fatalf("run status=%s error=%s", settled.Status, settled.Error)
			}
			if !slices.Equal(got.NativeTools, tc.wantNative) {
				t.Fatalf("native tools = %v, want %v", got.NativeTools, tc.wantNative)
			}
			descriptions := map[string]string{}
			for _, tool := range got.Tools {
				descriptions[tool.Name] = tool.Description
			}
			if len(tc.wantNative) == 0 {
				if strings.Contains(got.StepTail, "Native CLI tools are enabled") || strings.Contains(got.StepTail, "native web tools first") {
					t.Fatalf("no-native request still claims native tools: %s", got.StepTail)
				}
			} else {
				if !strings.Contains(got.StepTail, "Native CLI tools are enabled only for this member's existing grants: "+strings.Join(tc.wantNative, ", ")) {
					t.Fatalf("step tail does not name the actual native tools: %s", got.StepTail)
				}
				if !strings.Contains(got.StepTail, "MCP fallback mapping:") {
					t.Fatalf("step tail does not map MCP fallbacks: %s", got.StepTail)
				}
			}
			if tc.nativeWeb != strings.Contains(got.StepTail, "native web tools first") {
				t.Fatalf("native web guidance = %v, want %v: %s", strings.Contains(got.StepTail, "native web tools first"), tc.nativeWeb, got.StepTail)
			}
			if tc.scope == "given_sources" {
				contextText := got.Messages[0].Content[0].Text
				if !strings.Contains(contextText, "For given_sources") || strings.Contains(got.StepTail, "WebFetch") || strings.Contains(got.System, "WebFetch") {
					t.Fatalf("given_sources guidance changed: system=%s tail=%s", got.System, got.StepTail)
				}
			}
			for name, native := range tc.marked {
				if !strings.Contains(descriptions[name], "Fallback only") || !strings.Contains(descriptions[name], native) {
					t.Errorf("%s description is not fallback-only for %s: %s", name, native, descriptions[name])
				}
			}
			for _, name := range tc.unmarked {
				if description, ok := descriptions[name]; ok && strings.Contains(description, "Fallback only") {
					t.Errorf("%s is unexpectedly fallback-only: %s", name, description)
				}
			}
			if tc.name == "codex auto" {
				if !strings.Contains(got.StepTail, "web_search/fetch_url<-web_search") {
					t.Fatalf("codex combined web mapping missing: %s", got.StepTail)
				}
			}
			if tc.name == "claude auto" {
				for _, mapping := range []string{"read_file<-Read", "list_files<-Glob", "search_content<-Grep", "web_search<-WebSearch", "fetch_url<-WebFetch"} {
					if !strings.Contains(got.StepTail, mapping) {
						t.Fatalf("native mapping %q missing: %s", mapping, got.StepTail)
					}
				}
			}
		})
	}
}

func TestMemberExecutionOptionsReachModelRequest(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	run := seedPublicationRun(t, s, "responder")
	member := run.Agents[0]
	member.ContextSize = 64000
	member.ThinkingLevel = "high"
	step := domexec.Step{ID: domid.NewID(), RunID: run.ID, AgentID: member.ID, AgentName: member.DisplayName, Role: "responder", Instruction: "直接回答", Status: "running"}
	e := Engine{Store: s}
	request, err := e.buildRequest(t.Context(), run, step, member, nil, "", contract.ConnectionInfo{}, contract.AdapterInfo{}, domconv.Message{ID: domid.NewID(), RunID: run.ID, StepID: step.ID}, Handoff{}, nil, nil, nil, nil, nil, domexec.Attempt{})
	if err != nil {
		t.Fatal(err)
	}
	if request.ContextSize != 64000 || request.ThinkingLevel != "high" {
		t.Fatalf("execution options were not forwarded to the model request: %+v", request)
	}
}

func TestTier2StaticSystemAndDynamicTailOrder(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	run := seedPublicationRun(t, s, "responder")
	member := run.Agents[0]
	member.RoleDescription = "你是一只沉稳的分析猫。"

	priorRun := run
	priorRun.ID = domid.NewID()
	priorRun.Status = "succeeded"
	priorMsg := domconv.Message{
		ID:        domid.NewID(),
		ThreadID:  run.ThreadID,
		RunID:     priorRun.ID,
		Role:      "user",
		Content:   "这是历史对话内容",
		Status:    "completed",
		CreatedAt: domid.Now(),
	}
	priorReply := domconv.Message{
		ID:        domid.NewID(),
		ThreadID:  run.ThreadID,
		RunID:     priorRun.ID,
		AgentID:   member.ID,
		AgentName: member.DisplayName,
		Role:      "assistant",
		Content:   "这是历史回复内容",
		Status:    "completed",
		CreatedAt: domid.Now(),
	}
	sess := domexec.ExecutionSession{
		ID:              domid.NewID(),
		ThreadID:        run.ThreadID,
		MemberID:        member.ID,
		Role:            "responder",
		Adapter:         "claude",
		NativeSessionID: "11111111-1111-4111-8111-111111111111",
		ContextEpoch:    2,
		Status:          "active",
		CreatedAt:       domid.Now(),
		UpdatedAt:       domid.Now(),
	}
	if err := s.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.InsertRun(priorRun, domid.NewID(), "prior"); err != nil {
			return err
		}
		if err := tx.SaveMessage(priorMsg); err != nil {
			return err
		}
		if err := tx.SaveMessage(priorReply); err != nil {
			return err
		}
		return tx.SaveSession(sess)
	}); err != nil {
		t.Fatal(err)
	}

	e := Engine{Store: s}
	step1 := domexec.Step{ID: domid.NewID(), RunID: run.ID, AgentID: member.ID, AgentName: member.DisplayName, Role: "responder", Instruction: "第一轮分析指令", Status: "running"}
	step2 := domexec.Step{ID: domid.NewID(), RunID: run.ID, AgentID: member.ID, AgentName: member.DisplayName, Role: "responder", Instruction: "第二轮完全不同的指令", Status: "running"}
	run2 := run
	run2.Input.ResearchScope = "auto"
	run2.Input.Message = "继续追问"

	history := []domconv.Message{priorMsg, priorReply}
	scope := &appctx.ReadScope{
		Messages: map[string]appctx.ScopedMessage{
			priorMsg.ID:   {Digest: domid.ContentDigestString(priorMsg.Content)},
			priorReply.ID: {Digest: domid.ContentDigestString(priorReply.Content)},
		},
	}

	req1, err := e.buildRequest(t.Context(), run, step1, member, nil, "", contract.ConnectionInfo{}, contract.AdapterInfo{ID: "claude"}, domconv.Message{ID: domid.NewID(), RunID: run.ID, StepID: step1.ID}, Handoff{}, scope, history, history, nil, nil, domexec.Attempt{})
	if err != nil {
		t.Fatal(err)
	}
	req2, err := e.buildRequest(t.Context(), run2, step2, member, nil, "", contract.ConnectionInfo{}, contract.AdapterInfo{ID: "claude"}, domconv.Message{ID: domid.NewID(), RunID: run.ID, StepID: step2.ID}, Handoff{}, scope, history, history, nil, nil, domexec.Attempt{})
	if err != nil {
		t.Fatal(err)
	}

	// Layer 1: static system prompt is compact and byte-identical across turns.
	if req1.System != req2.System {
		t.Fatalf("static system prompt drifted across turns:\n---1---\n%s\n---2---\n%s", req1.System, req2.System)
	}
	if len(req1.System) > 1500 {
		t.Fatalf("static system prompt unexpectedly large (%d bytes): %s", len(req1.System), req1.System)
	}
	for _, forbidden := range []string{"Current date and time", "第一轮分析指令", "promote_to_task", "submit_delivery", "read_context"} {
		if strings.Contains(req1.System, forbidden) {
			t.Fatalf("static system prompt contains dynamic or duplicate tool text %q: %s", forbidden, req1.System)
		}
	}
	if !strings.Contains(req1.System, member.RoleDescription) || !strings.Contains(req1.System, "Current role=responder") {
		t.Fatalf("static system prompt missing persona or role: %s", req1.System)
	}

	// Layer 3: on fresh turns, static skill catalogue and Shared history precede
	// Runtime collaboration roster, and StepTail (instruction + UTC clock) sits at the very end.
	freshBody := req1.Messages[0].Content[0].Text
	skillsPos := strings.Index(freshBody, "# 共享技能")
	histPos := strings.Index(freshBody, "Shared history")
	rosterPos := strings.Index(freshBody, "Runtime collaboration roster")
	instrPos := strings.Index(freshBody, "第一轮分析指令")
	clockPos := strings.Index(freshBody, "Current date and time:")
	if skillsPos < 0 || histPos < 0 || rosterPos < 0 || instrPos < 0 || clockPos < 0 {
		t.Fatalf("missing expected fresh body sections: skills=%d hist=%d roster=%d instr=%d clock=%d\n%s", skillsPos, histPos, rosterPos, instrPos, clockPos, freshBody)
	}
	if !(skillsPos < histPos && histPos < rosterPos && rosterPos < instrPos && instrPos < clockPos) {
		t.Fatalf("fresh turn section ordering broke KV prefix stability: skills=%d hist=%d roster=%d instr=%d clock=%d", skillsPos, histPos, rosterPos, instrPos, clockPos)
	}
	if !strings.Contains(req1.StepTail, "第一轮分析指令") || !strings.Contains(req1.StepTail, "Current date and time:") {
		t.Fatalf("StepTail missing instruction or UTC clock: %s", req1.StepTail)
	}

	// Resume turns keep Messages[0] as pure <header>\n<DeltaPayload JSON> while StepTail carries per-step directives.
	resumed, err := e.buildRequest(t.Context(), run2, step2, member, nil, "", contract.ConnectionInfo{}, contract.AdapterInfo{ID: "claude"}, domconv.Message{ID: domid.NewID(), RunID: run.ID, StepID: step2.ID}, Handoff{}, scope, history, history, nil, nil, domexec.Attempt{
		SessionMode:         "resume",
		SessionID:           sess.NativeSessionID,
		ExecutionSessionRef: sess.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if resumed.System != req1.System {
		t.Fatalf("resumed static system drifted:\n%s\nvs\n%s", resumed.System, req1.System)
	}
	_, deltaJSON, ok := strings.Cut(resumed.Messages[0].Content[0].Text, "\n")
	if !ok {
		t.Fatalf("resumed message missing header newline: %q", resumed.Messages[0].Content[0].Text)
	}
	var parsedDelta session.DeltaPayload
	if err := json.Unmarshal([]byte(deltaJSON), &parsedDelta); err != nil {
		t.Fatalf("resumed message payload is not pure DeltaPayload JSON: %v\n%s", err, deltaJSON)
	}
	if parsedDelta.UserInput != "继续追问" || parsedDelta.Protocol != "session_delta/v1" {
		t.Fatalf("parsed delta mismatch: %+v", parsedDelta)
	}
	if !strings.Contains(resumed.StepTail, "第二轮完全不同的指令") || !strings.Contains(resumed.StepTail, "Current date and time:") {
		t.Fatalf("resumed StepTail missing instruction or clock: %s", resumed.StepTail)
	}

	// Red line 5: inputPlanDigest still tracks step.Instruction and step.ReadOnly via systemIdentity.
	var d1, d2, d3 string
	if err := s.Read(t.Context(), func(tx *store.Tx) error {
		var err error
		emptyScope := &appctx.ReadScope{}
		d1, err = inputPlanDigest(tx, step1, run, "default", contract.ConnectionInfo{}, contract.AdapterInfo{ID: "claude"}, emptyScope, []string{"list_history"}, nil)
		if err != nil {
			return err
		}
		d2, err = inputPlanDigest(tx, step2, run, "default", contract.ConnectionInfo{}, contract.AdapterInfo{ID: "claude"}, emptyScope, []string{"list_history"}, nil)
		if err != nil {
			return err
		}
		stepRO := step1
		stepRO.ReadOnly = true
		d3, err = inputPlanDigest(tx, stepRO, run, "default", contract.ConnectionInfo{}, contract.AdapterInfo{ID: "claude"}, emptyScope, []string{"list_history"}, nil)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if d1 == d2 || d1 == d3 {
		t.Fatalf("inputPlanDigest failed to distinguish instruction or read_only change: d1=%s d2=%s d3=%s", d1, d2, d3)
	}
}

func TestRequestGuidanceSeparatesToolIDsFromUserProse(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	baseRun := seedPublicationRun(t, s, "responder")
	priorRunID := domid.NewID()
	priorMsg := domconv.Message{
		ID:        domid.NewID(),
		ThreadID:  baseRun.ThreadID,
		RunID:     priorRunID,
		Role:      "user",
		Content:   "检查输出规范",
		Status:    "completed",
		CreatedAt: domid.Now(),
	}
	priorReply := domconv.Message{
		ID:        domid.NewID(),
		ThreadID:  baseRun.ThreadID,
		RunID:     priorRunID,
		AgentID:   baseRun.Agents[0].ID,
		AgentName: baseRun.Agents[0].DisplayName,
		Role:      "assistant",
		Content:   "已完成初步核验",
		Status:    "completed",
		CreatedAt: domid.Now(),
	}
	scope := &appctx.ReadScope{
		Messages: map[string]appctx.ScopedMessage{
			priorMsg.ID:   {Digest: domid.ContentDigestString(priorMsg.Content)},
			priorReply.ID: {Digest: domid.ContentDigestString(priorReply.Content)},
		},
	}
	history := []domconv.Message{priorMsg, priorReply}
	projectRoot := t.TempDir()

	cases := []struct {
		name         string
		executor     string
		scope        string
		root         string
		mode         string
		readOnly     bool
		allowed      []string
		required     string
		wantInTail   []string
		checkPublish bool
	}{
		{
			name:         "project verification with native guidance",
			executor:     "claude",
			scope:        "given_sources",
			root:         projectRoot,
			mode:         domperm.ExecutionWorkspaceAutonomous,
			allowed:      []string{"read_file", "write_file", "run_test", "publish_artifact"},
			wantInTail:   []string{"structured tool arguments (source_ids, context_refs)", "human-readable file paths and test commands", "without raw UUIDs or SHA-256 digests", "In user-facing Markdown prose"},
			checkPublish: true,
		},
		{
			name:       "full access project verification",
			executor:   "claude",
			scope:      "given_sources",
			root:       projectRoot,
			mode:       domperm.ExecutionFullAccess,
			readOnly:   true,
			allowed:    []string{"read_file"},
			wantInTail: []string{"report actual commands, file paths and observed results", "without raw internal UUIDs or SHA-256 digests in user-facing prose"},
		},
		{
			name:         "web_discovery with native web",
			executor:     "claude",
			scope:        "web_discovery",
			allowed:      []string{"web_search", "fetch_url", "publish_artifact"},
			wantInTail:   []string{"list_sources", "structured tool arguments (source_ids, context_refs)", "cite source titles or URLs without raw UUIDs or SHA-256 digests"},
			checkPublish: true,
		},
		{
			name:         "web_discovery with mcp web",
			executor:     "pi",
			scope:        "web_discovery",
			allowed:      []string{"web_search", "fetch_url", "publish_artifact"},
			wantInTail:   []string{"call web_search first", "structured tool arguments (source_ids, context_refs)", "cite source titles or URLs without raw UUIDs or SHA-256 digests"},
			checkPublish: true,
		},
		{
			name:         "auto with native web",
			executor:     "claude",
			scope:        "auto",
			allowed:      []string{"web_search", "fetch_url", "publish_artifact"},
			wantInTail:   []string{"native web tools first", "structured tool arguments (source_ids, context_refs)", "cite source titles, URLs or file paths", "without raw UUIDs or SHA-256 digests"},
			checkPublish: true,
		},
		{
			name:         "auto with mcp web",
			executor:     "pi",
			scope:        "auto",
			allowed:      []string{"web_search", "fetch_url", "publish_artifact"},
			wantInTail:   []string{"read relevant originals with fetch_url", "structured tool arguments (source_ids, context_refs)", "cite source titles, URLs or file paths", "without raw UUIDs or SHA-256 digests"},
			checkPublish: true,
		},
		{
			name:         "required artifact publication",
			executor:     "pi",
			scope:        "given_sources",
			allowed:      []string{"read_source", "publish_artifact"},
			required:     "research_report",
			wantInTail:   []string{"publish_artifact exactly once with type=research_report", "source_ids tool arguments", "Markdown body and finding details readable", "instead of raw UUIDs or SHA-256 digests"},
			checkPublish: true,
		},
	}

	e := Engine{Store: s, Web: optionalSearchWeb{enabled: true}}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			run := baseRun
			run.Input.ResearchScope = tc.scope
			run.Workspace.Root = tc.root
			run.EffectiveExecutionMode = tc.mode
			member := run.Agents[0]
			member.Executor = tc.executor
			step := domexec.Step{
				ID:          domid.NewID(),
				RunID:       run.ID,
				AgentID:     member.ID,
				AgentName:   member.DisplayName,
				Role:        "responder",
				Instruction: "按要求完成核验",
				ReadOnly:    tc.readOnly,
				ContextRefs: []string{priorMsg.ID},
				Status:      "running",
			}
			req, err := e.buildRequest(
				t.Context(), run, step, member, tc.allowed, tc.required,
				contract.ConnectionInfo{}, contract.AdapterInfo{ID: tc.executor},
				domconv.Message{ID: domid.NewID(), RunID: run.ID, StepID: step.ID},
				Handoff{ContextRefs: []string{priorMsg.ID}, Messages: []domconv.Message{priorMsg}},
				scope, history, history, nil, nil, domexec.Attempt{},
			)
			if err != nil {
				t.Fatalf("buildRequest: %v", err)
			}

			for _, want := range []string{"source_ids", "context_refs", "文件路径", "测试命令", "来源标题", "@成员", "UUID", "SHA-256"} {
				if !strings.Contains(req.System, want) {
					t.Errorf("Layer 1 system prompt missing %q:\n%s", want, req.System)
				}
			}

			for _, want := range tc.wantInTail {
				if !strings.Contains(req.StepTail, want) {
					t.Errorf("StepTail missing %q:\n%s", want, req.StepTail)
				}
			}

			body := req.Messages[0].Content[0].Text
			if !strings.Contains(body, "Shared history message_id="+priorMsg.ID) {
				t.Errorf("Shared history lost machine-readable message_id:\n%s", body)
			}
			if !strings.Contains(body, "Exact upstream handoff") || !strings.Contains(body, priorMsg.ID) {
				t.Errorf("Handoff lost exact upstream reference:\n%s", body)
			}

			if tc.checkPublish {
				var pub *contract.Tool
				for i := range req.Tools {
					if req.Tools[i].Name == "publish_artifact" {
						pub = &req.Tools[i]
						break
					}
				}
				if pub == nil {
					t.Fatalf("publish_artifact tool missing from request tools")
				}
				for _, want := range []string{"source_ids arguments", "human-readable", "raw internal UUIDs or SHA-256 digests"} {
					if !strings.Contains(pub.Description, want) {
						t.Errorf("publish_artifact description missing %q:\n%s", want, pub.Description)
					}
				}
				props := pub.Schema["properties"].(map[string]any)
				if _, ok := props["source_ids"]; !ok {
					t.Errorf("publish_artifact schema lost source_ids property")
				}
				findingProps := props["findings"].(map[string]any)["items"].(map[string]any)["properties"].(map[string]any)
				if _, ok := findingProps["source_ids"]; !ok {
					t.Errorf("publish_artifact finding schema lost source_ids property")
				}
			}
		})
	}
}

func TestStepTailShellMarkdownGuidanceScopedToShellSteps(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	e := &Engine{Store: s}
	root := t.TempDir()
	member := domws.Agent{ID: "a1", DisplayName: "Dev", Handle: "dev", Executor: "agy"}
	run := domexec.Run{
		ID: "run-1", ThreadID: "th-1", WorkspaceID: "ws-1",
		EffectiveExecutionMode: domperm.ExecutionFullAccess,
		Workspace:              domws.Workspace{ID: "ws-1", Root: root},
		Input:                  domexec.RunInput{Message: "update PR", ResearchScope: "none"},
	}

	writableStep := domexec.Step{ID: "s1", RunID: run.ID, AgentID: member.ID, Role: "responder", Instruction: "update PR"}
	req, err := e.buildRequest(
		t.Context(), run, writableStep, member, []string{"read_file", "run_command"}, "",
		contract.ConnectionInfo{}, contract.AdapterInfo{ID: "agy"},
		domconv.Message{ID: "m1", RunID: run.ID, StepID: writableStep.ID},
		Handoff{}, &readScope{}, nil, nil, nil, nil, domexec.Attempt{},
	)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(req.StepTail, "--body-file - <<'EOF'") {
		t.Fatalf("shell-enabled step missing heredoc guidance in StepTail:\n%s", req.StepTail)
	}

	readOnlyStep := domexec.Step{ID: "s2", RunID: run.ID, AgentID: member.ID, Role: "reviewer", ReadOnly: true, Instruction: "inspect only"}
	roReq, err := e.buildRequest(
		t.Context(), run, readOnlyStep, member, []string{"read_file"}, "",
		contract.ConnectionInfo{}, contract.AdapterInfo{ID: "agy"},
		domconv.Message{ID: "m2", RunID: run.ID, StepID: readOnlyStep.ID},
		Handoff{}, &readScope{}, nil, nil, nil, nil, domexec.Attempt{},
	)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(roReq.StepTail, "--body-file - <<'EOF'") {
		t.Fatalf("read-only step should not receive shell heredoc guidance:\n%s", roReq.StepTail)
	}
}
