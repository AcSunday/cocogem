package engine

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"

	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/testutil"
)

type collaborationModel struct {
	t               *testing.T
	store           *store.Store
	run             domexec.Run
	mu              sync.Mutex
	parallel        int
	maxParallel     int
	failWorker      bool
	nested          bool
	parallelWorkers bool
	barrier         chan struct{}
	workersStarted  int
}

func (m *collaborationModel) Complete(ctx context.Context, r contract.Request, emit func(string) error) (contract.Response, error) {
	answer := func(text string) (contract.Response, error) {
		if err := emit(text); err != nil {
			return contract.Response{}, err
		}
		return contract.Response{StopReason: "end_turn", Blocks: []contract.Block{{Type: "text", Text: text}}}, nil
	}
	m.mu.Lock()
	m.parallel++
	m.maxParallel = max(m.maxParallel, m.parallel)
	m.mu.Unlock()
	defer func() { m.mu.Lock(); m.parallel--; m.mu.Unlock() }()
	if len(r.Messages) > 1 && r.Messages[len(r.Messages)-1].Role == "user" && len(r.Messages[len(r.Messages)-1].Content) > 0 && r.Messages[len(r.Messages)-1].Content[0].Type == "tool_result" {
		return answer("任务已提交，等待平台回传。")
	}
	var steps []domexec.Step
	if err := m.store.Read(ctx, func(tx *store.Tx) error { var err error; steps, err = tx.Steps(m.run.ID); return err }); err != nil {
		return contract.Response{}, err
	}
	var step domexec.Step
	for _, s := range steps {
		if s.Status == "running" && strings.Contains(r.System, "You are "+s.AgentName+" (") {
			step = s
			break
		}
	}
	if step.ID == "" {
		return contract.Response{}, errors.New("missing current running task")
	}
	if !strings.Contains(r.Messages[0].Content[0].Text, "Runtime collaboration roster") {
		m.t.Error("runtime roster missing")
	}
	call := func(in handoffInput) contract.Response {
		raw, _ := json.Marshal(in)
		return contract.Response{StopReason: "tool_use", Blocks: []contract.Block{{Type: "tool_use", ID: domid.NewID(), Name: "handoff_task", Input: raw}}}
	}
	if step.Kind == "" {
		if m.parallelWorkers {
			first := call(handoffInput{RequestID: "parallel-a", TargetAgentID: m.run.Agents[1].ID, Task: "独立分析材料A", Role: "member"})
			second := call(handoffInput{RequestID: "parallel-b", TargetAgentID: m.run.Agents[2].ID, Task: "独立分析材料B", Role: "member"})
			first.Blocks = append(first.Blocks, second.Blocks...)
			return first, nil
		}
		return call(handoffInput{RequestID: "research", TargetAgentID: m.run.Agents[1].ID, Task: "研究给定材料并说明结论", Role: "researcher"}), nil
	}
	if step.Kind == "handoff" {
		if m.parallelWorkers {
			m.mu.Lock()
			m.workersStarted++
			if m.workersStarted == 2 {
				close(m.barrier)
			}
			m.mu.Unlock()
			select {
			case <-ctx.Done():
				return contract.Response{}, ctx.Err()
			case <-m.barrier:
			}
		}
		if m.nested && step.AgentID == m.run.Agents[1].ID {
			return call(handoffInput{RequestID: "nested", TargetAgentID: m.run.Agents[2].ID, Task: "独立整理材料", Role: "member"}), nil
		}
		if m.failWorker {
			return contract.Response{}, errors.New("intentional worker failure")
		}
		return answer("研究结果：材料支持结论，未调用外部来源。")
	}
	if step.Kind == "continuation" && step.AgentID == m.run.Agents[1].ID {
		if !strings.Contains(r.Messages[0].Content[0].Text, "研究结果") {
			m.t.Error("nested result missing")
		}
		return answer("嵌套结果已整合")
	}
	if step.Kind == "continuation" {
		taskInput := r.Messages[0].Content[0].Text
		if m.failWorker {
			if !strings.Contains(taskInput, "intentional worker failure") {
				m.t.Error("failure not returned")
			}
			return answer("研究任务失败，保留缺口")
		}
		if m.nested && !strings.Contains(taskInput, "嵌套结果已整合") {
			m.t.Error("outer continuation started without final nested result")
		}
		return answer("最终汇总：已读取成员结果。")
	}
	return contract.Response{}, errors.New("unexpected task")
}

func seedFreeRun(t *testing.T, s *store.Store) domexec.Run {
	t.Helper()
	ws := domws.Workspace{ID: domid.NewID(), Name: "collaboration", Revision: 1}
	agents := []domws.Agent{}
	for _, name := range []string{"研究协调者", "资料分析员", "独立复核员"} {
		agents = append(agents, domws.Agent{ID: domid.NewID(), WorkspaceID: ws.ID, DisplayName: name, Handle: "member-" + string(rune('a'+len(agents))), Model: "test", Revision: 1})
	}
	th := domconv.Thread{ID: domid.NewID(), WorkspaceID: ws.ID, AgentIDs: []string{agents[0].ID, agents[1].ID, agents[2].ID}, CoordinatorID: agents[0].ID, Revision: 1, UpdatedAt: domid.Now()}
	run := domexec.Run{ID: domid.NewID(), WorkspaceID: ws.ID, Workspace: ws, ThreadID: th.ID, Status: "queued", CreatedAt: domid.Now(), Agents: agents, CoordinatorID: agents[0].ID, Input: domexec.RunInput{Message: "请研究给定材料并协作完成", Targets: []string{agents[0].ID}, ResearchScope: "given_sources"}}
	if err := s.Write(context.Background(), func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(ws); err != nil {
			return err
		}
		for _, a := range agents {
			if err := tx.SaveAgent(a); err != nil {
				return err
			}
		}
		if err := tx.SaveThread(th); err != nil {
			return err
		}
		if err := tx.InsertRun(run, domid.NewID(), "hash"); err != nil {
			return err
		}
		return tx.SaveStep(domexec.Step{ID: domid.NewID(), RunID: run.ID, AgentID: agents[0].ID, AgentName: agents[0].DisplayName, Role: "responder", Instruction: "Complete original task using team when relevant", Status: "pending"})
	}); err != nil {
		t.Fatal(err)
	}
	return run
}

func TestDynamicCollaborationReturnsCommittedResults(t *testing.T) {
	for _, tc := range []struct {
		name         string
		fail, nested bool
	}{{"return", false, false}, {"failure return", true, false}, {"nested return", false, true}} {
		t.Run(tc.name, func(t *testing.T) {
			s, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			run := seedFreeRun(t, s)
			m := &collaborationModel{t: t, store: s, run: run, failWorker: tc.fail, nested: tc.nested}
			e := Engine{Store: s, Runners: map[string]contract.Runner{"": testutil.Loop{Model: m}}, Web: testutil.Web{}, AllowedModels: []string{"test"}}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if err := e.Start(ctx); err != nil {
				t.Fatal(err)
			}
			defer func() { cancel(); e.Wait() }()
			got := awaitRun(t, s, run.ID)
			want := "succeeded"
			if tc.fail {
				want = "failed"
			}
			if got.Status != want {
				t.Fatalf("status=%s err=%s", got.Status, got.Error)
			}
			if err := s.Read(ctx, func(tx *store.Tx) error {
				messages, err := tx.Messages(run.ThreadID)
				if err != nil {
					return err
				}
				needle := "最终汇总"
				if tc.fail {
					needle = "研究任务失败"
				}
				if !slices.ContainsFunc(messages, func(m domconv.Message) bool { return m.Status == "completed" && strings.Contains(m.Content, needle) }) {
					t.Fatalf("missing final callback: %+v", messages)
				}
				steps, err := tx.Steps(run.ID)
				for _, step := range steps {
					if step.Status == "pending" || step.Status == "running" {
						t.Errorf("unsettled step %+v", step)
					}
				}
				return err
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestIndependentHandoffsRunInParallel(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	run := seedFreeRun(t, s)
	m := &collaborationModel{t: t, store: s, run: run, parallelWorkers: true, barrier: make(chan struct{})}
	e := Engine{Store: s, Runners: map[string]contract.Runner{"": testutil.Loop{Model: m}}, Web: testutil.Web{}, AllowedModels: []string{"test"}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := e.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); e.Wait() }()
	got := awaitRun(t, s, run.ID)
	if got.Status != "succeeded" {
		t.Fatalf("parallel run %s: %s", got.Status, got.Error)
	}
	if m.maxParallel < 2 {
		t.Fatal("independent tasks did not overlap")
	}
}

type cancelCollaborationModel struct {
	*collaborationModel
	entered chan struct{}
}

func (m cancelCollaborationModel) Complete(ctx context.Context, r contract.Request, emit func(string) error) (contract.Response, error) {
	if strings.Contains(r.System, "Current role=researcher ") {
		close(m.entered)
		<-ctx.Done()
		return contract.Response{}, ctx.Err()
	}
	return m.collaborationModel.Complete(ctx, r, emit)
}

func TestCancelDynamicRunStopsWorkerAndReturn(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	run := seedFreeRun(t, s)
	m := cancelCollaborationModel{collaborationModel: &collaborationModel{t: t, store: s, run: run}, entered: make(chan struct{})}
	e := Engine{Store: s, Runners: map[string]contract.Runner{"": testutil.Loop{Model: m}}, Web: testutil.Web{}, AllowedModels: []string{"test"}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := e.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); e.Wait() }()
	select {
	case <-m.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("worker not started")
	}
	if _, err := e.Cancel(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	got := awaitRun(t, s, run.ID)
	if got.Status != "canceled" {
		t.Fatalf("run=%+v", got)
	}
	if err := s.Read(ctx, func(tx *store.Tx) error {
		steps, err := tx.Steps(run.ID)
		if err != nil {
			return err
		}
		for _, step := range steps {
			if step.Kind == "continuation" && step.Status != "skipped" {
				t.Fatalf("return executed after stop: %+v", step)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestPageSelectedDirectoryUsesFileToolsWithoutStartupRoots(t *testing.T) {
	for _, restricted := range []bool{false, true} {
		name := "page-selected"
		if restricted {
			name = "outside-host-limit"
		}
		t.Run(name, func(t *testing.T) {
			s, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			run := seedFreeRun(t, s)
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("Public page-selected directory fixture"), 0600); err != nil {
				t.Fatal(err)
			}
			run.Workspace.Root = root
			run.Agents[0].Executor = "claude"
			if err := s.Write(t.Context(), func(tx *store.Tx) error {
				if err := tx.SaveWorkspace(run.Workspace); err != nil {
					return err
				}
				if err := tx.SaveAgent(run.Agents[0]); err != nil {
					return err
				}
				return tx.SaveRun(run)
			}); err != nil {
				t.Fatal(err)
			}
			called := false
			runner := nativeRunnerFunc(func(ctx context.Context, request contract.Request, execute contract.Execute, observe contract.Observe) error {
				called = true
				result, err := execute(ctx, "read_file", json.RawMessage(`{"path":"README.md"}`))
				if err != nil {
					return err
				}
				if !strings.Contains(result, "Public page-selected directory fixture") {
					return errors.New("bound file not read")
				}
				return observe("text", map[string]any{"text": "已读取指定目录的公开资料"})
			})
			e := Engine{Store: s, Runners: map[string]contract.Runner{"claude": runner}, AllowedModels: []string{"test"}, Web: testutil.Web{}}
			if restricted {
				other, err := filepath.EvalSymlinks(t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				e.AllowedRoots = []string{other}
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if err := e.Start(ctx); err != nil {
				t.Fatal(err)
			}
			defer func() { cancel(); e.Wait() }()
			got := awaitRun(t, s, run.ID)
			want := "succeeded"
			if restricted {
				want = "failed"
			}
			if got.Status != want {
				t.Fatalf("run %s %s", got.Status, got.Error)
			}
			if called == restricted {
				t.Fatal("dispatch failed to respect explicit host boundary")
			}
		})
	}
}
