package engine

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/worktree"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/AcSunday/cocogem/internal/app/permissionsvc"
	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"

	store "github.com/AcSunday/cocogem/internal/storage/sqlite"

	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
)

func TestTaskEditsRequireFreshIsolatedStepThroughRealCatalog(t *testing.T) {
	db, service, th, member, root := newFreeTaskFixture(t)
	mode := domperm.ExecutionWorkspaceAutonomous
	var current domws.Settings
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		var err error
		current, err = tx.Settings()
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Perms().UpdateSettings(t.Context(), current.Revision, permissionsvc.SettingsPatch{ExecutionMode: &mode}); err != nil {
		t.Fatal(err)
	}
	created, err := service.CreateTask(t.Context(), tasksvc.CreateTaskInput{
		WorkspaceID: th.WorkspaceID, ThreadID: th.ID, OwnerMemberID: member.ID,
		Goal: "在项目中新建文件", SourceMessageID: "free-file", AcceptedBy: "user",
	})
	if err != nil {
		t.Fatal(err)
	}
	run := domexec.Run{
		ID: "free-native-run", WorkspaceID: th.WorkspaceID, ThreadID: th.ID, TaskID: created.Task.ID,
		TaskRevision: created.Task.CurrentRevision, BudgetAccountID: created.Budget.ID,
		Input:  domexec.RunInput{Message: "在项目中新建文件", Targets: []string{member.ID}},
		Agents: []domws.Agent{member}, CoordinatorID: member.ID, Status: "running", CreatedAt: domid.Now(),
	}
	step := domexec.Step{ID: "free-native-step", RunID: run.ID, AgentID: member.ID, Role: "responder", Status: "running"}
	attempt := domexec.Attempt{ID: "free-native-attempt", RunID: run.ID, StepID: step.ID, Number: 1, Status: "running", StartedAt: domid.Now()}
	engine := &Engine{Store: db, Executions: worktree.New(db, filepath.Join(t.TempDir(), "executions"), "engine-owner"), AllowedRoots: []string{root}, AllowedModels: []string{"default"}}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		live, err := tx.Workspace(th.WorkspaceID)
		if err != nil {
			return err
		}
		run.Workspace = live
		if err := service.Perms().EnsureRunAuthorization(tx, &run, "free-file"); err != nil {
			return err
		}
		if err := tx.ReserveTaskRun(&run); err != nil {
			return err
		}
		run.Status = "queued"
		step.Status = "pending"
		if err := tx.InsertRun(run, "free-native-key", "free-native-digest"); err != nil {
			return err
		}
		return tx.SaveStep(step)
	}); err != nil {
		t.Fatal(err)
	}
	allowed := engine.allowedTools(run, member, step)
	if slices.Contains(allowed, "write_file") || slices.Contains(allowed, "run_test") {
		t.Fatalf("discovery got write tools: %v", allowed)
	}
	request, err := engine.buildRequest(t.Context(), run, step, member, allowed, "", contract.ConnectionInfo{}, contract.AdapterInfo{}, domconv.Message{}, Handoff{}, nil, nil, nil, nil, nil, attempt)
	if err != nil {
		t.Fatal(err)
	}
	has := func(req contract.Request, name string) bool {
		return slices.ContainsFunc(req.Tools, func(tool contract.Tool) bool { return tool.Name == name })
	}
	if !request.ReadOnly || request.TrustedExecution || !has(request, "prepare_change") || has(request, "write_file") || slices.Contains(request.NativeTools, "Write") {
		t.Fatalf("unexpected discovery catalog: %v", request.NativeTools)
	}
	readOnly := step
	readOnly.ReadOnly = true
	if canPrepareChange(run, readOnly) {
		t.Fatal("read-only step may not prepare changes")
	}
	calls := 0
	runner := &testRunner{run: func(ctx context.Context, req contract.Request, call int, execute contract.Execute, observe contract.Observe) error {
		calls++
		if calls == 1 {
			if _, err := execute(ctx, "write_file", json.RawMessage(`{"path":"oops","content":"never"}`)); err == nil {
				return errors.New("direct source write allowed")
			}
			if _, err := execute(ctx, "prepare_change", json.RawMessage(`{"path":"."}`)); err != nil {
				return err
			}
			if _, err := execute(ctx, "write_file", json.RawMessage(`{"path":"oops","content":"never"}`)); err == nil {
				return errors.New("old process inherited a new candidate")
			}
			return observe("text", map[string]any{"text": "正在准备项目。"})
		}
		if req.ReadOnly || req.WorkspaceRoot == root || !has(req, "write_file") || has(req, "prepare_change") || !slices.Contains(req.NativeTools, "Write") {
			return errors.New("missing isolated write tools")
		}
		// The host write tool takes a project-relative path; the platform MCP
		// boundary is the same one the member actually uses.
		payload, _ := json.Marshal(map[string]any{"path": "written.txt", "content": "free file bytes"})
		if _, err := execute(ctx, "write_file", payload); err != nil {
			return err
		}
		return observe("text", map[string]any{"text": "已写入临时文件。"})
	}}
	engine.Runners = map[string]contract.Runner{"claude": runner}
	engine.Fallback = runner
	run.Agents[0].Executor = "claude"
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		current, err := tx.Run(run.ID)
		if err != nil {
			return err
		}
		current.Agents = run.Agents
		return tx.SaveRun(current)
	}); err != nil {
		t.Fatal(err)
	}
	started, wait := startEngine(t, engine)
	defer wait()
	_ = started
	got := awaitRun(t, db, run.ID)
	if got.Status != "succeeded" {
		t.Fatalf("file step=%s error=%s, calls=%d", got.Status, got.Error, calls)
	}
	if calls != 2 || got.ChangeTarget == nil || got.ChangeTarget.Root != root || got.ExecutionRoot == "" {
		t.Fatalf("candidate=%v root=%s calls=%d", got.ChangeTarget, got.ExecutionRoot, calls)
	}
	for _, name := range []string{"written.txt", "oops"} {
		if _, err := os.Stat(filepath.Join(root, name)); !os.IsNotExist(err) {
			t.Fatal("source workspace changed")
		}
	}
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		b, err := tx.BudgetAccount(created.Budget.ID)
		if b.ActiveWriters != 0 || b.ActiveBranches != 0 {
			t.Fatal("writer or active branch leaked")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(got.ExecutionRoot, "written.txt")); err != nil || string(data) != "free file bytes" {
		t.Fatalf("free file task bytes = %q %v", data, err)
	}
}
