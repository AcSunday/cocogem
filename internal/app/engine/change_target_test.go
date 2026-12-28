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

func twoServiceTask(t *testing.T, withRemotes bool) serviceTask {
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
	var noSandbox atomic.Bool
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
		if withRemotes && strings.Contains(req.System, "Current role=qa") {
			if _, err := execute(ctx, "run_test", reviewTestJSON(t, map[string]any{"toolchain": "go", "filter": "TestService"})); err != nil {
				if runtime.GOOS != "darwin" && errors.Is(err, toolexec.ErrSandboxUnavailable) {
					noSandbox.Store(true)
				}
				return err
			}
			if _, err := execute(ctx, "submit_review_verdict", collaborationJSON(t, verdictInput{Verdict: "approved", Summary: "Verified the service in its own worktree."})); err != nil {
				return err
			}
			return observe("text", map[string]any{"text": "Verified candidate."})
		}
		if !hasRequestTool(req, "handoff_task") || !hasRequestTool(req, "write_file") {
			return errors.New("child lost handoff or write tools")
		}
		if _, err := execute(ctx, "write_file", json.RawMessage(`{"path":"candidate.txt","content":"test"}`)); err != nil {
			return err
		}
		if withRemotes {
			if _, err := execute(ctx, "submit_delivery", reviewTestJSON(t, map[string]any{"commit_subject": "feat(service): include the service marker", "summary_bullets": []string{"Add a service marker."}})); err != nil {
				return err
			}
			if _, err := execute(ctx, "handoff_task", collaborationJSON(t, handoffInput{Mode: "relay", Role: "qa", RequestID: "qa-service", TargetAgentID: run.CoordinatorID, Task: "Verify the marker with TestService."})); err != nil {
				return err
			}
		}
		return observe("text", map[string]any{"text": "已在工作树中修改。"})
	})
	e := &Engine{Store: db, Executions: worktree.New(db, filepath.Join(t.TempDir(), "executions"), "owner"), Runners: map[string]contract.Runner{"claude": runner}, Web: testutil.Web{}}
	result.engine = e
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
	got := awaitRun(t, db, run.ID)
	if got.Status != "yielded" || got.ExecutionRef != "" {
		t.Fatalf("root run %s error %s", got.Status, got.Error)
	}
	limit := 10 * time.Second
	if withRemotes {
		limit = 100 * time.Second
	}
	waitForCondition(t, limit, func() (bool, error) {
		ready := false
		err := db.Read(t.Context(), func(tx *store.Tx) error {
			latest, err := tx.LatestTaskRun(run.TaskID)
			if err != nil {
				return err
			}
			ready = noSandbox.Load() || latest.ID != run.ID && domexec.Terminal(latest.Status)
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
	in := tasksvc.RecordCompletionInput{DeliveryVersion: ready.DeliveryVersion, EvaluationGeneration: ready.Task.EvaluationGeneration, InputSnapshotDigest: ready.Revision.Digest, CandidateRefs: refs, Results: tasksvc.PassedCriteria(ready.Revision, refs), JudgeMemberID: "user", EvidenceProducer: "human_confirmed", AcceptAction: domws.PROnAcceptMergePR}
	second.mergeErr = errors.New("protected branch check rejected the merge")
	rec, err := e.CompleteTask(ctx, f.root.TaskID, in)
	if err != nil {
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
