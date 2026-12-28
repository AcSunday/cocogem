package engine

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/testutil"
	"github.com/AcSunday/cocogem/internal/worktree"
	"strings"
	"time"
)

// Exercise both entry points through the scheduler, native catalog and scoped
// MCP executor. The parent is not a repo and has an obsolete workspace URL.
func TestConversationLocatesTargetBeforeFirstProjectWrite(t *testing.T) {
	for _, tc := range []struct {
		mode string
		late bool
	}{
		{domperm.ExecutionFullAccess, false}, {domperm.ExecutionWorkspaceAutonomous, true},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"orders", "stock"} {
				dir := filepath.Join(root, name)
				runGitWorkflowTest(t, root, "init", "-q", "-b", "main", dir)
				if err := os.WriteFile(filepath.Join(dir, "readme.txt"), []byte(name), 0600); err != nil {
					t.Fatal(err)
				}
				runGitWorkflowTest(t, dir, "add", "readme.txt")
				runGitWorkflowTest(t, dir, "commit", "-qm", "initial")
			}
			run := seedRun(t, db)
			enableExecutor(t, db, &run, "claude")
			const goal = "更新订单服务中的文档"
			if err := db.Write(t.Context(), func(tx *store.Tx) error {
				settings, err := tx.Settings()
				if err != nil {
					return err
				}
				settings.ExecutionMode = tc.mode
				settings.Revision++
				if err := tx.SaveSettings(settings); err != nil {
					return err
				}
				ws, err := tx.Workspace(run.WorkspaceID)
				if err != nil {
					return err
				}
				ws.Root, ws.RepoURL, ws.BaseBranch = root, "https://github.com/example/old.git", "legacy"
				if err := tx.SaveWorkspace(ws); err != nil {
					return err
				}
				run.TaskIntake, run.Input.Message = true, goal
				run.Workspace = ws.ForChange(nil)
				run.RequestedExecutionMode, run.EffectiveExecutionMode = tc.mode, tc.mode
				run.PermissionEpoch = settings.PermissionEpoch
				if err := tx.SaveRun(run); err != nil {
					return err
				}
				return tx.SaveMessage(domconv.Message{ID: "intake-user", ThreadID: run.ThreadID, RunID: run.ID, Role: "user", Content: goal, Status: "completed", CreatedAt: domid.Now()})
			}); err != nil {
				t.Fatal(err)
			}

			calls := 0
			runner := &testRunner{run: func(ctx context.Context, req contract.Request, _ int, execute contract.Execute, observe contract.Observe) error {
				calls++
				if req.WorkspaceRoot == root {
					if !req.ReadOnly || !req.ProjectDiscovery || req.TrustedExecution || hasToolDef(req.Tools, "write_file") || slices.Contains(req.NativeTools, "Bash") {
						return errors.New("source exposed as writable")
					}
					if req.AuthorizeNative != nil {
						decision, err := req.AuthorizeNative(ctx, contract.NativePermissionRequest{CallID: "attempt", Name: "Write", Resource: "orders/readme.txt", Action: "write"})
						if err != nil || decision.Allow {
							return errors.New("discovery allowed a native write")
						}
					}
					if calls == 1 {
						in := taskPromotionInput{Title: "订单文档", Goal: goal, EvidenceQuote: goal}
						if !tc.late {
							in.ChangePath = "orders/readme.txt"
						}
						raw, _ := json.Marshal(in)
						if _, err := execute(ctx, "promote_to_task", raw); err != nil {
							return err
						}
					} else {
						if !tc.late || calls > 2 || !hasToolDef(req.Tools, "prepare_change") {
							return errors.New("missing scoped project selection")
						}
						if _, err := execute(ctx, "prepare_change", json.RawMessage(`{"path":"orders/readme.txt"}`)); err != nil {
							return err
						}
					}
					return observe("text", map[string]any{"text": "准备修改订单文档。"})
				}
				if req.WorkspaceRoot == "" || req.ReadOnly || req.TrustedExecution || req.ExecutionMode != domperm.ExecutionWorkspaceAutonomous {
					return errors.New("candidate was not isolated")
				}
				if b, err := os.ReadFile(filepath.Join(req.WorkspaceRoot, "readme.txt")); err != nil || string(b) != "orders" {
					return errors.New("wrong project selected")
				}
				if _, err := execute(ctx, "write_file", json.RawMessage(`{"path":"addition.txt","content":"changes"}`)); err != nil {
					return err
				}
				return observe("text", map[string]any{"text": "已更新文档。"})
			}}
			e := &Engine{Store: db, Executions: worktree.New(db, filepath.Join(t.TempDir(), "executions"), "owner"), Runners: map[string]contract.Runner{"claude": runner}, Web: testutil.Web{}}
			_, stop := startEngine(t, e)
			got := awaitRun(t, db, run.ID)
			stop()
			if got.Status != "succeeded" || got.ExecutionRef == "" || got.ChangeTarget == nil || got.ChangeTarget.Root != filepath.Join(root, "orders") || !got.ChangeTarget.Git || got.Workspace.RepoURL != "" || got.Workspace.Root != root {
				t.Fatalf("status=%s error=%q calls=%d change=%v execution=%s", got.Status, got.Error, calls, got.ChangeTarget, got.ExecutionRef)
			}
			if _, err := os.Stat(filepath.Join(got.ExecutionRoot, "addition.txt")); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"orders", "stock"} {
				dir := filepath.Join(root, name)
				if runGitWorkflowTest(t, dir, "status", "--porcelain") != "" || runGitWorkflowTest(t, dir, "branch", "--show-current") != "main" {
					t.Errorf("%s modified", name)
				}
			}
			if err := db.Read(t.Context(), func(tx *store.Tx) error {
				list, err := tx.Executions(run.WorkspaceID)
				if err != nil {
					return err
				}
				if len(list) != 1 || list[0].Kind != "git_worktree" || list[0].CanonicalRoot != got.ChangeTarget.Root || list[0].TaskID != got.TaskID || list[0].PRMode {
					return errors.New("incorrect worktree ownership")
				}
				acc, err := tx.BudgetAccount(got.BudgetAccountID)
				if err != nil {
					return err
				}
				if acc.ActiveWriters != 0 || acc.ActiveBranches != 0 {
					return errors.New("leaked budget after promotion")
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}
func TestReadOnlyOrRestrictedStepsCannotSelectProject(t *testing.T) {
	var r domexec.Run
	r.Workspace.Root = "source"
	r.TaskID = "task"
	r.GrantActions = []string{"write", "collaborate"}
	for _, step := range []domexec.Step{{ReadOnly: true}, {Role: "reviewer"}, {Role: "critic"}, {Role: "qa"}, {Audience: "private"}} {
		if canPrepareChange(r, step) {
			t.Fatalf("step accepted %+v", step)
		}
	}
	r.Input.PlanOnly = true
	if canPrepareChange(r, domexec.Step{}) || !isReadOnlyForbiddenTool("delegate_task", nil) {
		t.Fatal("planning widened permissions")
	}
}

func TestDelegateDistinctRepositoriesKeepsOneCandidatePerService(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	names := []string{"stock", "orders"}
	for _, name := range names {
		dir := filepath.Join(root, name)
		runGitWorkflowTest(t, root, "init", "-q", "-b", "main", dir)
		if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
		runGitWorkflowTest(t, dir, "add", ".")
		runGitWorkflowTest(t, dir, "commit", "-qm", "initial")
	}
	run := seedCustomRun(t, db, []customStepSpec{{Agent: 0, Role: "coordinator", Instruction: "update both services"}})
	service := tasksvc.New(db, nil)
	run.Workspace.Root = root
	run.CoordinatorID = run.Agents[0].ID
	if err := db.Write(t.Context(), func(tx *store.Tx) error { return tx.SaveWorkspace(run.Workspace) }); err != nil {
		t.Fatal(err)
	}
	task, err := service.CreateTask(t.Context(), tasksvc.CreateTaskInput{WorkspaceID: run.WorkspaceID, ThreadID: run.ThreadID, OwnerMemberID: run.CoordinatorID, Goal: "update both services", SourceMessageID: "multi", AcceptedBy: "user"})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		run.TaskID = task.Task.ID
		run.TaskRevision, run.BudgetAccountID = task.Task.CurrentRevision, task.Budget.ID
		if err := service.Perms().EnsureRunAuthorization(tx, &run, "multi"); err != nil {
			return err
		}
		manifest, err := service.PrepareContextInTx(tx, run.TaskID, run.TaskRevision, tasksvc.ContextHostInput(run))
		if err != nil {
			return err
		}
		run.ContextRef, run.InputDigest = manifest.ID, tasksvc.ContextInputDigest(task, manifest, "multi", run.Input)
		return tx.SaveRun(run)
	}); err != nil {
		t.Fatal(err)
	}
	runner := nativeRunnerFunc(func(ctx context.Context, req contract.Request, execute contract.Execute, observe contract.Observe) error {
		if req.WorkspaceRoot == root {
			if !req.ReadOnly {
				return errors.New("coordinator received writable parent")
			}
			if strings.Contains(reqPromptText(req), "continue from the durable work record") {
				return observe("text", map[string]any{"text": "已汇总两个服务的改动。"})
			}
			for i, name := range names {
				input := map[string]string{"owner_member_id": run.Agents[i+1].ID, "request_id": "edit-" + name, "goal": "edit " + name, "change_path": name + "/README.md"}
				raw, _ := json.Marshal(input)
				out, err := execute(ctx, "delegate_task", raw)
				if err != nil {
					return err
				}
				var child tasksvc.DelegationView
				if err := json.Unmarshal([]byte(out), &child); err != nil {
					return err
				}
				if child.Run.ChangeTarget == nil || child.Run.ChangeTarget.Root != filepath.Join(root, name) || len(child.Run.Agents) < 2 || !child.Run.WriteBranch || child.Task.Task.ParentID != run.TaskID {
					return errors.New("bad child selection or review roster")
				}
				if i == 0 {
					input["request_id"] = "duplicate"
					input["change_path"] = name
					dupe, _ := json.Marshal(input)
					if _, err := execute(ctx, "delegate_task", dupe); err == nil {
						return errors.New("second writer on same repository")
					}
				}
			}
			return observe("text", map[string]any{"text": "已分派。"})
		}
		if !hasRequestTool(req, "handoff_task") || !hasRequestTool(req, "write_file") {
			return errors.New("child lost handoff or write tools")
		}
		if _, err := execute(ctx, "write_file", json.RawMessage(`{"path":"candidate.txt","content":"test"}`)); err != nil {
			return err
		}
		return observe("text", map[string]any{"text": "已在工作树中修改。"})
	})
	e := &Engine{Store: db, Executions: worktree.New(db, filepath.Join(t.TempDir(), "executions"), "owner"), Runners: map[string]contract.Runner{"claude": runner}, Web: testutil.Web{}}
	_, wait := startEngine(t, e)
	defer wait()
	got := awaitRun(t, db, run.ID)
	if got.Status != "yielded" || got.ExecutionRef != "" {
		t.Fatalf("root run %s error %s", got.Status, got.Error)
	}
	waitForCondition(t, 10*time.Second, func() (bool, error) {
		ready := false
		err := db.Read(t.Context(), func(tx *store.Tx) error {
			latest, err := tx.LatestTaskRun(run.TaskID)
			if err != nil {
				return err
			}
			ready = latest.ID != run.ID && domexec.Terminal(latest.Status)
			return nil
		})
		return ready, err
	})
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		family, err := tx.TaskFamily(run.TaskID)
		if err != nil {
			return err
		}
		if len(family) != 3 {
			t.Fatalf("duplicate target created a new task %d", len(family))
		}
		for _, item := range family {
			latest, err := tx.LatestTaskRun(item.ID)
			if err != nil {
				return err
			}
			if latest.Status != "succeeded" {
				t.Fatalf("task %s failed: %s %s", item.ID, latest.Status, latest.Error)
			}
			if item.ID == run.TaskID {
				if item.ChangeTarget != nil || latest.ExecutionRoot != "" {
					t.Error("parent received a candidate")
				}
				continue
			}
			if item.ChangeTarget == nil {
				t.Fatal("missing child target")
			}
			if _, err := os.Stat(filepath.Join(latest.ExecutionRoot, "candidate.txt")); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(item.ChangeTarget.Root, "candidate.txt")); !os.IsNotExist(err) {
				t.Fatal("source changed")
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestManagedWritesStayInCandidateBeforeGrant(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		j := newHostApprovalJourney(t)
		r := &j.runtime.run
		r.WriteBranch, r.ExecutionRef = true, "managed"
		if !legacy {
			r.ChangeTarget = &domtask.ChangeTarget{Root: r.Workspace.Root}
		}
		src := filepath.Join(r.Workspace.Root, "settings.json")
		for _, name := range []string{"write_file", "patch_file"} {
			raw, _ := json.Marshal(map[string]any{"path": src, "content": "example"})
			if _, _, _, err := j.runtime.decideHostAccess(t.Context(), "call", name, raw); !errors.Is(err, errManagedProjectWrite) {
				t.Fatalf("%s legacy=%v: %v", name, legacy, err)
			}
		}
		if _, err := j.callWrite(t, "write-original", src); !errors.Is(err, errManagedProjectWrite) {
			t.Fatalf("write legacy=%v: %v", legacy, err)
		}
		if _, err := os.Stat(src); !os.IsNotExist(err) {
			t.Fatal("original file changed")
		}
	}
}
