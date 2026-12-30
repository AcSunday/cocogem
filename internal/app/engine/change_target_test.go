package engine

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	"github.com/AcSunday/cocogem/internal/codehost"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/testutil"
	toolexec "github.com/AcSunday/cocogem/internal/tool/exec"
	"github.com/AcSunday/cocogem/internal/worktree"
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
			verifyLocalDiscoveryAcceptance(t, e, got)
		})
	}
}

func verifyLocalDiscoveryAcceptance(t *testing.T, e *Engine, run domexec.Run) {
	t.Helper()
	v, err := e.tasks().Task(t.Context(), run.TaskID)
	if err != nil || v.PRMode || v.Progress == nil || v.Progress.Phase != "review" {
		t.Fatalf("local acceptance missing: %+v %v", v.Progress, err)
	}
	if len(v.Progress.Results) != 1 || v.Progress.Results[0].Kind != "local_git" || v.Progress.Results[0].Title != "orders" || v.Progress.Results[0].URL != "" || !v.Progress.Results[0].PendingAcceptance {
		t.Errorf("local branch not identified: %+v", v.Progress.Results)
	}
	refs := tasksvc.DeliveredRefs(run)
	in := tasksvc.RecordCompletionInput{DeliveryVersion: v.DeliveryVersion, EvaluationGeneration: v.Task.EvaluationGeneration, InputSnapshotDigest: v.Revision.Digest, CandidateRefs: refs, Results: tasksvc.PassedCriteria(v.Revision, refs), JudgeMemberID: "user", EvidenceProducer: "human_confirmed"}
	held, err := os.Open(filepath.Join(run.ExecutionRoot, "addition.txt"))
	if err != nil {
		t.Fatal(err)
	}
	_, blocked := e.CompleteTask(t.Context(), run.TaskID, in)
	held.Close()
	after, err := e.tasks().Task(t.Context(), run.TaskID)
	if err != nil || blocked == nil || after.Task.Status != v.Task.Status || len(after.Completions) != 0 {
		t.Fatalf("occupied tree consumed acceptance: %v, %v, %s", blocked, err, after.Task.Status)
	}
	rec, err := e.CompleteTask(t.Context(), run.TaskID, in)
	if err != nil || rec.AutoDelivery == nil || rec.AutoDelivery.Incomplete() || len(rec.AutoDelivery.Targets) != 1 {
		t.Fatalf("missing local receipt %+v %v", rec.AutoDelivery, err)
	}
	state := readDelivery(t, e, run)
	if len(state.cards) != 1 || state.cards[0].Target == nil || !state.cards[0].Target.LocalOnly || state.cards[0].Target.PRNumber != 0 {
		t.Fatalf("local acceptance should replace the one local notification: %+v", state.cards)
	}
	result := rec.AutoDelivery.Targets[0]
	if !result.WorktreeClean || result.CommitSHA == "" || result.PRMerged || result.AppliedFiles != 1 {
		t.Fatalf("invalid local acceptance: %+v", result)
	}
	if _, err := os.Stat(run.ExecutionRoot); !os.IsNotExist(err) {
		t.Fatal("accepted local worktree remained")
	}
	if b, err := os.ReadFile(filepath.Join(run.ChangeTarget.Root, "addition.txt")); err != nil || string(b) != "changes" {
		t.Fatalf("missing local delivery %s: %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(run.Workspace.Root, "stock", "addition.txt")); !os.IsNotExist(err) {
		t.Fatal("local delivery modified another service")
	}
	if runGitWorkflowTest(t, run.ChangeTarget.Root, "remote") != "" || runGitWorkflowTest(t, run.ChangeTarget.Root, "status", "--porcelain") != "" {
		t.Fatal("local delivery changed the remote or left uncommitted changes")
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
	twoServiceTask(t, false)
}

type serviceTask struct {
	engine    *Engine
	root      domexec.Run
	children  map[string]domexec.Run
	providers map[string]*stubPRProvider
}

func twoServiceTask(t *testing.T, withRemotes bool, scenario ...string) serviceTask {
	automated := len(scenario) > 0
	live := automated && scenario[0] == "live"
	goal := "update both services"
	if live {
		goal = "为这个工作空间里的库存和订单服务添加测试环境标识。每个仓库根目录增加 candidate.txt，内容恰好是 test，末尾不要换行。服务各自的验收在 checks 目录，联合验收在订单项目根目录，均用 Python unittest。按已有检查决定交付顺序，保留原有测试，按项目约定独立验证并交付。"
	}
	// Keep a mixed Go/Python rollout. Exercise the other paths with the
	// standard library so each one need not build two isolated Go runtimes.
	pythonServices := automated && scenario[0] != "success"

	t.Helper()
	result := serviceTask{children: map[string]domexec.Run{}, providers: map[string]*stubPRProvider{}}
	db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	names := []string{"stock", "orders"}
	if automated && scenario[0] == "partial" {
		// Create orders first. Integration testing establishes the opposite rollout order.
		slices.Reverse(names)
	}
	for _, name := range names {
		dir := filepath.Join(root, name)
		runGitWorkflowTest(t, root, "init", "-q", "-b", "main", dir)
		if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
		if withRemotes {
			for file, content := range map[string]string{
				"go.mod":            "module example.test/" + name + "\n\ngo 1.20\n",
				"candidate_test.go": "package service\nimport (\"testing\"; \"os\")\nfunc TestService(t *testing.T) { b,err:=os.ReadFile(\"candidate.txt\"); if err != nil || string(b)!=\"test\" {t.Fatal(err)} }\n",
			} {
				if err := os.WriteFile(filepath.Join(dir, file), []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if pythonServices {
				serviceTest := `from pathlib import Path
import unittest
class Service(unittest.TestCase):
    def test_candidate(self):
        marker = Path("../candidate.txt")
        self.assertTrue(marker.is_file())
        self.assertEqual(marker.read_text(), "test")
`
				if err := os.Mkdir(filepath.Join(dir, "checks"), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "checks", "test_service.py"), []byte(serviceTest), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if automated && name == "orders" {
				suite := `from pathlib import Path
import unittest
class Integration(unittest.TestCase):
    def test_rollout(self):
        self.assertTrue(Path("../stock/candidate.txt").is_file())
        self.assertEqual(Path("../stock/candidate.txt").read_text(), "test")
`
				if scenario[0] != "peer_only" {
					suite += `        deployed = Path("candidate.txt")
        if deployed.exists():
            self.assertEqual(deployed.read_text(), "test")
`
				}
				if scenario[0] == "unrelated" {
					suite = "import unittest\nclass Local(unittest.TestCase):\n    def test_local(self): self.assertTrue(True)\n"
				}
				if err := os.WriteFile(filepath.Join(dir, "test_integration.py"), []byte(suite), 0600); err != nil {
					t.Fatal(err)
				}
			}
			runGitWorkflowTest(t, dir, "config", "user.name", "Team")
			runGitWorkflowTest(t, dir, "config", "user.email", "team@example.invalid")
		}
		runGitWorkflowTest(t, dir, "add", ".")
		runGitWorkflowTest(t, dir, "commit", "-qm", "initial")
		if withRemotes {
			bare := filepath.Join(t.TempDir(), name+".git")
			runGitWorkflowTest(t, dir, "clone", "--bare", ".", bare)
			runGitWorkflowTest(t, dir, "remote", "add", "origin", bare)
			serveTestGit(t, dir, bare, "git@github.invalid:org/"+name+".git")
			result.providers[name] = &stubPRProvider{}
		}
	}
	run := seedCustomRun(t, db, []customStepSpec{{Agent: 0, Role: "coordinator", Instruction: goal}})
	service := tasksvc.New(db, nil)
	if automated {
		independent := run.Agents[1]
		independent.ID, independent.DisplayName, independent.Handle = domid.NewID(), "D", "custom-d"
		collaborationWrite(t, db, func(tx *store.Tx) error { return tx.SaveAgent(independent) })
		run.Agents = append(run.Agents, independent)
	}
	run.Workspace.Root = root
	run.CoordinatorID = run.Agents[0].ID
	if live {
		configureLiveServices(t, db, &run, goal)
	}
	if err := db.Write(t.Context(), func(tx *store.Tx) error { return tx.SaveWorkspace(run.Workspace) }); err != nil {
		t.Fatal(err)
	}
	task, err := service.CreateTask(t.Context(), tasksvc.CreateTaskInput{WorkspaceID: run.WorkspaceID, ThreadID: run.ThreadID, OwnerMemberID: run.CoordinatorID, Goal: goal, SourceMessageID: "multi", AcceptedBy: "user"})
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
	var noSandbox atomic.Bool
	runner := nativeRunnerFunc(func(ctx context.Context, req contract.Request, execute contract.Execute, observe contract.Observe) error {
		if req.WorkspaceRoot == root {
			if !req.ReadOnly {
				return errors.New("coordinator received writable parent")
			}
			if automated && strings.Contains(req.System, "Current role=reviewer") {
				id := map[string]string{}
				if err := db.Read(ctx, func(tx *store.Tx) error {
					ts, err := tx.TaskTree(run.TaskID)
					for _, t := range ts {
						if t.ChangeTarget != nil {
							id[filepath.Base(t.ChangeTarget.Root)] = t.ID
						}
					}
					return err
				}); err != nil {
					return err
				}
				args := jointTestInput{Order: []string{id["stock"], id["orders"]}, Target: id["orders"], Toolchain: "unittest"}
				if scenario[0] == "wrong_order" {
					slices.Reverse(args.Order)
				}
				if !hasRequestTool(req, "verify_combination") || !strings.Contains(req.StepTail, "risk.verification=combination") {
					return errors.New("joint review tool not offered")
				}
				_, err := execute(ctx, "verify_combination", collaborationJSON(t, args))
				if err != nil && scenario[0] != "unrelated" && scenario[0] != "peer_only" && scenario[0] != "wrong_order" {
					return err
				}
				assessment := verifiedRisk("combination")
				if scenario[0] == "funds" {
					assessment.Boundary = "funds"
				}
				_, err = execute(ctx, "submit_review_verdict", collaborationJSON(t, verdictInput{Verdict: "approved", Risk: assessment, Summary: "Stock is compatible with either orders version."}))
				if err != nil {
					return err
				}
				return observe("text", map[string]any{"text": "已核对新旧版本。"})
			}
			if automated && strings.Contains(req.StepTail, "verify_combination") && !strings.Contains(req.StepTail, "continue from the durable work record") {
				if _, err := execute(ctx, "handoff_task", collaborationJSON(t, handoffInput{Mode: "relay", Role: "reviewer", TargetAgentID: run.Agents[3].ID, RequestID: "joint", Task: "Check both services and the rollout order."})); err != nil {
					return err
				}
				return observe("text", map[string]any{"text": "已交给独立成员联测。"})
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
		if withRemotes && strings.Contains(req.System, "Current role=qa") {
			if automated && (scenario[0] == "missing_check" || scenario[0] == "partial") && !strings.Contains(req.StepTail, "Check marker bytes including whitespace.") {
				return errors.New("missing review focus")
			}
			check := map[string]any{"toolchain": "go", "filter": "TestService"}
			if pythonServices {
				check = map[string]any{"toolchain": "unittest", "target": "checks"}
			}
			if _, err := execute(ctx, "run_test", reviewTestJSON(t, check)); err != nil {
				if runtime.GOOS != "darwin" && errors.Is(err, toolexec.ErrSandboxUnavailable) {
					noSandbox.Store(true)
				}
				return err
			}
			if _, err := execute(ctx, "submit_review_verdict", collaborationJSON(t, verdictInput{Risk: verifiedRisk("change"), Verdict: "approved", Summary: "Verified the service in its own worktree."})); err != nil {
				return err
			}
			return observe("text", map[string]any{"text": "Verified candidate."})
		}
		if automated && scenario[0] == "missing_check" && strings.Contains(req.StepTail, "Fill missing evidence") {
			_, err := execute(ctx, "handoff_task", collaborationJSON(t, handoffInput{Mode: "relay", Role: "qa", RequestID: "verify-child", TargetAgentID: run.CoordinatorID, Task: "Check this service."}))
			if err != nil {
				return err
			}
			return observe("text", map[string]any{"text": "Sent for an independent check."})
		}
		if !hasRequestTool(req, "handoff_task") || !hasRequestTool(req, "write_file") {
			return errors.New("child lost handoff or write tools")
		}
		if _, err := execute(ctx, "write_file", json.RawMessage(`{"path":"candidate.txt","content":"test"}`)); err != nil {
			return err
		}
		if withRemotes {
			delivery := map[string]any{"risk": verifiedRisk("change"), "commit_subject": "feat(service): include the service marker", "summary_bullets": []string{"Add a service marker."}}
			if automated && (scenario[0] == "missing_check" || scenario[0] == "partial") {
				delivery["risks"] = []string{"Check marker bytes including whitespace."}
			}
			if _, err := execute(ctx, "submit_delivery", reviewTestJSON(t, delivery)); err != nil {
				return err
			}
			if automated && scenario[0] == "missing_check" {
				return observe("text", map[string]any{"text": "Candidate submitted without a check."})
			}
			if _, err := execute(ctx, "handoff_task", collaborationJSON(t, handoffInput{Mode: "relay", Role: "qa", RequestID: "qa-service", TargetAgentID: run.CoordinatorID, Task: "Verify the marker with TestService."})); err != nil {
				return err
			}
		}
		return observe("text", map[string]any{"text": "已在工作树中修改。"})
	})
	e := &Engine{Store: db, Executions: worktree.New(db, filepath.Join(t.TempDir(), "executions"), "owner"), Runners: map[string]contract.Runner{"claude": runner}, Web: testutil.Web{}}
	if live {
		useLiveProvider(e, root, run.Agents[0].Executor)
	}
	result.engine = e
	if automated {
		var grants []domws.RepositoryGrant
		for _, name := range names {
			result.providers[name].autoReady = true
			wfDigest, err := e.Executions.WorkflowDigest(t.Context(), filepath.Join(root, name), "main")
			if err != nil {
				t.Fatal(err)
			}
			grants = append(grants, domws.RepositoryGrant{RepoURL: "git@github.invalid:org/" + name + ".git", BaseBranch: "main", WorkflowDigest: wfDigest, EffectsConfirmed: true, AutoPush: true, AutoMerge: true, AutoAccept: true, Categories: []string{domtask.ScopeVerified}})
		}
		if scenario[0] == "partial" {
			result.providers["orders"].mergeErr = errors.New("unavailable")
		}
		setAutomation(t, e, &domws.DeliveryAutomationPolicy{Repositories: grants})
	}
	e.PRProviderFactory = func(w domws.Workspace) codehost.ChangeRequestProvider {
		for name, provider := range result.providers {
			if w.RepoURL == "git@github.invalid:org/"+name+".git" {
				return provider
			}
		}
		t.Errorf("unexpected delivery destination %q", w.RepoURL)
		return &stubPRProvider{}
	}
	_, wait := startEngine(t, e)
	defer wait()
	if live {
		waitForCondition(t, 5*time.Minute, func() (bool, error) {
			r, err := e.currentRun(t.Context(), run.ID)
			return domexec.Terminal(r.Status), err
		})
	}
	got := awaitRun(t, db, run.ID)
	if got.Status != "yielded" || got.ExecutionRef != "" {
		t.Fatalf("root run %s error %s", got.Status, got.Error)
	}
	limit := 10 * time.Second
	if withRemotes {
		limit = 100 * time.Second
	}
	if live {
		limit = 12 * time.Minute
	}
	waitForCondition(t, limit, func() (bool, error) {
		ready := false
		err := db.Read(t.Context(), func(tx *store.Tx) error {
			latest, err := tx.LatestTaskRun(run.TaskID)
			if err != nil {
				return err
			}
			ready = noSandbox.Load() || latest.ID != run.ID && domexec.Terminal(latest.Status)
			if automated && ready && !noSandbox.Load() {
				task, err := tx.Task(run.TaskID)
				if err != nil {
					return err
				}
				if task.Automation.Pending() {
					ready = false
				}
				if task.Status == "completed" {
					records, err := tx.Completions(task.ID)
					if err != nil {
						return err
					}
					ready = len(records) > 0 && !records[0].AutoDelivery.Pending
				}
			}
			return nil
		})
		return ready, err
	})
	if noSandbox.Load() {
		t.Skip("run_test sandbox unavailable")
	}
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
			if live {
				t.Logf("root=%t task=%s run=%s automation=%+v", item.ParentID == "", item.Status, latest.Status, item.Automation)
				if item.ParentID == "" && item.Status != "completed" {
					tree, _ := tx.TaskTree(item.ID)
					if len(tree) > 1 {
						d, err := e.combinationParts(tx, item, latest, tree)
						t.Logf("joint evidence: eligible=%t reason=%s err=%v", d.allowed(), d.reason, err)
					}
				}
			}
			if latest.Status != "succeeded" {
				t.Fatalf("task %s failed: %s %s", item.ID, latest.Status, latest.Error)
			}
			if item.ID == run.TaskID {
				result.root = latest
				if item.ChangeTarget != nil || latest.ExecutionRoot != "" {
					t.Error("parent received a candidate")
				}
				continue
			}
			if item.ChangeTarget == nil {
				t.Fatal("missing child target")
			}
			result.children[filepath.Base(item.ChangeTarget.Root)] = latest
			if _, err := os.Stat(filepath.Join(latest.ExecutionRoot, "candidate.txt")); err != nil && !automated {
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
	return result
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

// The provider is synthetic. Both transports, isolated candidates, tests,
// worktree cleanup and the complete reservation protocol run for real.
func TestPartialServiceDeliveryResumesOnlyOutstandingMerge(t *testing.T) {
	ctx := t.Context()
	f := twoServiceTask(t, true)
	e := f.engine
	service := e.tasks()
	stock, orders := f.children["stock"], f.children["orders"]
	first, second := f.providers["stock"], f.providers["orders"]
	first.nextNumber, second.nextNumber = 47, 128
	for _, name := range []string{"orders", "stock"} {
		child := f.children[name]
		pr := readTaskPR(t, e, child)
		if pr == nil || pr.Verification == nil || !pr.Verification.IndependentTestsPassed || pr.Verification.VerifiedHeadSHA != pr.HeadCommitSHA {
			t.Fatalf("missing verified %s child PR: %+v", name, pr)
		}
		draft := false
		pushed, err := e.PushTaskPR(ctx, child.TaskID, &PushTaskPROptions{ExpectedHead: pr.HeadCommitSHA, Draft: &draft})
		if err != nil || pushed.PRNumber != f.providers[name].nextNumber || pushed.PushedCommitSHA != pr.HeadCommitSHA {
			t.Fatalf("could not push %s child PR: %d %v", name, pushed.PRNumber, err)
		}
	}
	collaborationWrite(t, e.Store, func(tx *store.Tx) error {
		return tx.SaveDependency(domtask.TaskDependency{ID: domid.NewID(), ProducerTaskID: stock.TaskID, ConsumerTaskID: orders.TaskID, Mode: "consume", Valid: true, ConsumedTaskRevision: stock.TaskRevision, CreatedAt: domid.Now()})
	})
	view := func() tasksvc.TaskView {
		v, err := service.Task(ctx, f.root.TaskID)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	ready := view()
	if ready.Progress == nil || ready.Progress.Phase != "review" || !ready.PRMode || len(ready.Progress.Results) != 2 {
		t.Fatalf("expected one decision for both repositories: %+v", ready.Progress)
	}
	refs := tasksvc.DeliveredRefs(f.root)
	in := tasksvc.RecordCompletionInput{DecisionActiveMS: 4242, DeliveryVersion: ready.DeliveryVersion, EvaluationGeneration: ready.Task.EvaluationGeneration, InputSnapshotDigest: ready.Revision.Digest, CandidateRefs: refs, Results: tasksvc.PassedCriteria(ready.Revision, refs), JudgeMemberID: "user", EvidenceProducer: "human_confirmed", AcceptAction: domws.PROnAcceptMergePR}
	second.mergeErr = errors.New("protected branch check rejected the merge")
	rec, err := e.CompleteTask(ctx, f.root.TaskID, in)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Store.Read(ctx, func(tx *store.Tx) error {
		facts, err := tx.GoalFacts(f.root.WorkspaceID, "")
		if err == nil && (len(facts) != 1 || facts[0].Decisions != 1 || facts[0].DecisionSamples != 1 || facts[0].DecisionMS != in.DecisionActiveMS) {
			t.Errorf("one timed submission across two children: %+v", facts)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	d := rec.AutoDelivery
	if d == nil || d.Pending || !d.Incomplete() || d.PRMerged || len(d.Targets) != 2 || !d.Targets[0].PRMerged || d.Targets[0].PRNumber != 47 || d.Targets[1].PRNumber != 128 || d.Targets[1].Status != domtask.DeliveryFailed || len(first.mergeCalls) != 1 || len(second.mergeCalls) != 1 {
		t.Fatalf("incorrect partial receipt: %+v", d)
	}
	if _, err := os.Stat(stock.ExecutionRoot); !os.IsNotExist(err) {
		t.Fatalf("confirmed tree still present: %v", err)
	}
	if _, err := os.Stat(filepath.Join(orders.ExecutionRoot, "candidate.txt")); err != nil {
		t.Fatalf("lost pending service worktree: %v", err)
	}
	partial := view()
	if partial.Progress == nil || partial.Progress.Phase != "delivery_issue" || partial.Progress.Decisions != 1 {
		t.Fatalf("partial merge disappeared: %+v", partial.Progress)
	}
	second.mergeErr = nil
	rec, err = e.RetryDelivery(ctx, f.root.TaskID, rec.ID, partial.DeliveryVersion, d.Sequence)
	if err != nil {
		t.Fatal(err)
	}
	if rec.AutoDelivery.Incomplete() || !rec.AutoDelivery.PRMerged || len(first.mergeCalls) != 1 || len(second.mergeCalls) != 2 || view().Progress.Phase != "completed" {
		t.Fatalf("unexpected retry outcome: %+v", rec.AutoDelivery)
	}
	if _, err := os.Stat(orders.ExecutionRoot); !os.IsNotExist(err) {
		t.Fatalf("retry left candidate behind: %v", err)
	}
	if result := readDelivery(t, e, f.root); len(result.cards) != 1 || len(result.records) != 1 {
		t.Fatalf("got %d notifications and %d root receipts", len(result.cards), len(result.records))
	}
}

func TestProjectInSharedTemporaryStorageKeepsScratchSpacePrivate(t *testing.T) {
	original, err := os.MkdirTemp("/tmp", "cocogem-project-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(original)
	alias := filepath.Join(t.TempDir(), "service")
	if err := os.Symlink(original, alias); err != nil {
		t.Fatal(err)
	}
	run := domexec.Run{TaskID: "task", Workspace: domws.Workspace{Root: alias}}
	if !privateProjectTemp(run) {
		t.Fatal("workspace alias exposed source projects")
	}
	run.ChangeTarget = &domtask.ChangeTarget{Root: original}
	run.ExecutionRoot = t.TempDir()
	if !privateProjectTemp(run) {
		t.Fatal("candidate exposed temporary source or sibling projects")
	}
	run.ChangeTarget.Root = "/usr/local/example"
	if privateProjectTemp(run) {
		t.Fatal("a normal project should retain scratch access")
	}
}

func TestVerifiedServiceDelivery(t *testing.T) {
	for _, scenario := range []string{"success", "wrong_order", "funds", "unrelated", "peer_only", "partial", "missing_check"} {
		t.Run(scenario, func(t *testing.T) {
			f := twoServiceTask(t, true, scenario)
			state := readDelivery(t, f.engine, f.root)
			first, second := f.providers["stock"], f.providers["orders"]
			if scenario == "wrong_order" || scenario == "unrelated" || scenario == "peer_only" || scenario == "funds" {
				if len(first.createCalls)+len(second.createCalls)+len(state.records) != 0 || state.t.Automation == nil || state.t.Automation.Reason != "joint_check" && state.t.Automation.Reason != "risk_funds" {
					t.Fatalf("unchecked rollout: %+v", state.t.Automation)
				}
				return
			}
			if len(state.records) != 1 || len(first.mergeCalls) != 1 || len(second.mergeCalls) != 1 {
				for _, step := range deliverySteps(t, f.engine.Store, f.root.ID) {
					t.Logf("%s %s %s %+v", step.Role, step.Status, step.Error, step.ReviewEvidence)
				}
				t.Fatalf("missing ordered delivery: %+v %d/%d pushes %d/%d merges", state.t.Automation, len(first.createCalls), len(second.createCalls), len(first.mergeCalls), len(second.mergeCalls))
			}
			if scenario == "missing_check" {
				for _, child := range f.children {
					if child.ContinuedFromRun == "" || child.InitialDelivery() {
						t.Fatal("missing child evidence did not trigger a bounded independent check")
					}
				}
			}
			d := state.records[0].AutoDelivery
			if !d.Automatic || len(d.Targets) != 2 || d.Targets[0].TaskID != f.children["stock"].TaskID || !first.mergeCalls[0].Automatic || !second.mergeCalls[0].Automatic {
				t.Fatalf("wrong order or authority %+v", d)
			}
			if d.Incomplete() != (scenario == "partial") {
				t.Fatalf("lost partial result %+v", d)
			}
			if _, err := os.Stat(f.children["stock"].ExecutionRoot); !os.IsNotExist(err) {
				t.Fatal("confirmed candidate not cleaned")
			}
			if scenario == "partial" {
				if _, err := os.Stat(f.children["orders"].ExecutionRoot); err != nil {
					t.Fatal("unconfirmed candidate lost")
				}
				second.mergeErr = nil
				v, err := f.engine.tasks().Task(t.Context(), f.root.TaskID)
				if err != nil {
					t.Fatal(err)
				}
				rec, err := f.engine.RetryDelivery(t.Context(), f.root.TaskID, state.records[0].ID, v.DeliveryVersion, d.Sequence)
				if err != nil || rec.AutoDelivery.Incomplete() || !rec.AutoDelivery.UserRetried || len(first.mergeCalls) != 1 || len(second.mergeCalls) != 2 {
					t.Fatalf("resume in verified order: %v, merges %d/%d", err, len(first.mergeCalls), len(second.mergeCalls))
				}
				if _, err := os.Stat(f.children["orders"].ExecutionRoot); !os.IsNotExist(err) {
					t.Fatal("recovered delivery left a worktree")
				}
			}
		})
	}
}

func TestDeliveryLocksIsolateParentAndChildWithoutLeaking(t *testing.T) {
	// These IDs fell in the same bucket in the old 64-lock implementation.
	e := &Engine{}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	parent, err := e.lockDelivery(ctx, "parent")
	if err != nil {
		t.Fatal(err)
	}
	child, err := e.lockDelivery(ctx, "child-36")
	if err != nil {
		t.Fatal("parent blocked a distinct child", err)
	}
	wait, stop := context.WithTimeout(ctx, 20*time.Millisecond)
	defer stop()
	if unlock, err := e.lockDelivery(wait, "child-36"); !errors.Is(err, context.DeadlineExceeded) {
		if unlock != nil {
			unlock()
		}
		t.Fatal("same candidate got a second writer", err)
	}
	child()
	again, err := e.lockDelivery(ctx, "child-36")
	if err != nil {
		t.Fatal(err)
	}
	again()
	parent()
	e.deliveryLocks.Range(func(key, _ any) bool {
		t.Errorf("leaked lock for %v", key)
		return true
	})
}
