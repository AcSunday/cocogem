package engine

import (
	"context"
	"encoding/json"
	"github.com/AcSunday/cocogem/internal/adapter"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/AcSunday/cocogem/internal/app/permissionsvc"
	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"

	store "github.com/AcSunday/cocogem/internal/storage/sqlite"

	// TestFreeFileTaskExposesNativeWriteThroughRealCatalog is the acceptance that
	// caught the gap: a free (non-engineering) responder in project_autonomous must
	// receive both the host write_file and the CLI-native Write/Edit tools from the
	// real catalog path, and the run must produce the actual bytes in a temporary
	// directory. A read-only step (step.ReadOnly=true) must stay read-only.
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
)

func TestFreeFileTaskExposesNativeWriteThroughRealCatalog(t *testing.T) {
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
		Goal: "写一个文件到临时目录", SourceMessageID: "free-file", AcceptedBy: "user",
	})
	if err != nil {
		t.Fatal(err)
	}
	run := domexec.Run{
		ID: "free-native-run", WorkspaceID: th.WorkspaceID, ThreadID: th.ID, TaskID: created.Task.ID,
		TaskRevision: created.Task.CurrentRevision, BudgetAccountID: created.Budget.ID,
		Input:  domexec.RunInput{Message: "写一个文件到临时目录", Targets: []string{member.ID}},
		Agents: []domws.Agent{member}, CoordinatorID: member.ID, Status: "running", CreatedAt: domid.Now(),
	}
	step := domexec.Step{ID: "free-native-step", RunID: run.ID, AgentID: member.ID, Role: "responder", Status: "running"}
	attempt := domexec.Attempt{ID: "free-native-attempt", RunID: run.ID, StepID: step.ID, Number: 1, Status: "running", StartedAt: domid.Now()}
	engine := &Engine{Store: db, AllowedRoots: []string{root}, AllowedModels: []string{"default"}}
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
	prep := &stepRuntime{engine: engine, run: run, step: step, agent: member, attempt: attempt}
	allowed := engine.allowedTools(run, member, step)
	if !slices.Contains(allowed, "write_file") {
		t.Fatalf("free responder catalog lacks write_file: %v", allowed)
	}
	request, err := engine.buildRequest(t.Context(), run, step, member, allowed, "", contract.ConnectionInfo{}, contract.AdapterInfo{}, domconv.Message{}, Handoff{}, nil, nil, nil, nil, nil, attempt)
	if err != nil {
		t.Fatal(err)
	}
	native := adapter.NativeExecutionTools(member.Executor, allowed, run.Input.ResearchScope, run.EffectiveExecutionMode, step.ReadOnly)
	if len(native) == 0 {
		t.Fatalf("free autonomous responder exposes no native tools (allowed=%v)", allowed)
	}
	foundNativeWrite := false
	for _, name := range request.NativeTools {
		if name == "Write" || name == "Edit" || name == "write" || name == "edit" {
			foundNativeWrite = true
		}
	}
	if !foundNativeWrite {
		t.Fatalf("free autonomous responder native catalog lacks a write tool: native=%v request_native=%v", native, request.NativeTools)
	}
	foundHostWrite := false
	for _, tool := range request.Tools {
		if tool.Name == "write_file" {
			foundHostWrite = true
		}
	}
	if !foundHostWrite {
		t.Fatal("free autonomous responder host catalog lacks write_file")
	}
	// A read-only step stays read-only: the kernel locks writing per step, not per
	// hard-coded role name.
	readOnlyStep := domexec.Step{ID: "free-native-review", RunID: run.ID, AgentID: member.ID, Role: "reviewer", Status: "running", ReadOnly: true}
	readOnlyAllowed := engine.allowedTools(run, member, readOnlyStep)
	if slices.Contains(readOnlyAllowed, "write_file") || slices.Contains(readOnlyAllowed, "patch_file") {
		t.Fatalf("a read-only step received a write tool: %v", readOnlyAllowed)
	}
	if native := adapter.NativeExecutionTools("claude", readOnlyAllowed, run.Input.ResearchScope, run.EffectiveExecutionMode, true); slices.Contains(native, "Write") || slices.Contains(native, "Edit") || slices.Contains(native, "Bash") {
		t.Fatalf("a read-only step received a native write tool: %v", native)
	}
	_ = prep

	// The real run loop writes temporary bytes through the host tool.
	target := filepath.Join(root, "written.txt")
	runner := &testRunner{run: func(ctx context.Context, req contract.Request, call int, execute contract.Execute, observe contract.Observe) error {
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
		t.Fatalf("free file step = %+v", got)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "free file bytes" {
		t.Fatalf("free file task bytes = %q %v", data, err)
	}
}
