package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AcSunday/cocogem/internal/adapter"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	"github.com/AcSunday/cocogem/internal/app/usagesvc"
	"github.com/AcSunday/cocogem/internal/codehost"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/worktree"
)

// Opt in because this spends real model quota. Only a temporary, local
// bare remote is writable. The code-host API remains a controlled double.
func TestLiveVerifiedDelivery(t *testing.T) { liveDelivery(t, "typo") }
func TestLiveSettlementHold(t *testing.T)   { liveDelivery(t, "settlement") }
func TestLiveResearchReview(t *testing.T)   { liveDelivery(t, "report") }
func TestLiveServiceDelivery(t *testing.T) {
	liveExecutor(t)
	start := time.Now()
	f := twoServiceTask(t, true, "live")
	state := readDelivery(t, f.engine, f.root)
	logGoalOutcomes(t, f.engine.Store)
	if state.t.Status != "completed" || len(state.records) != 1 {
		t.Fatalf("delivery incomplete: %+v", state.t.Automation)
	}
	a := state.records[0].AutoDelivery
	if !a.Automatic || a.Incomplete() || len(a.Targets) != 2 || a.Targets[0].TaskID != f.children["stock"].TaskID {
		t.Fatalf("unexpected delivery order or result: %+v", a)
	}
	for _, name := range []string{"stock", "orders"} {
		if _, err := os.Stat(f.children[name].ExecutionRoot); !os.IsNotExist(err) || len(f.providers[name].mergeCalls) != 1 {
			t.Fatalf("unconfirmed delivery of %s", name)
		}
	}
	t.Logf("confirmed two services in %s", time.Since(start).Round(time.Second))
}

// Exercise the same denominator and cost coverage the user sees in Insights.
func logGoalOutcomes(t *testing.T, db *store.Store) {
	t.Helper()
	report, err := usagesvc.New(db).UsageReport(t.Context(), usagesvc.UsageQuery{Range: "all"})
	if err != nil {
		t.Fatal(err)
	}
	if report.TaskOutcomes == nil || report.TaskOutcomes.Started != 1 || report.TaskOutcomes.Intervened != 0 {
		t.Fatalf("unexpected decision accounting: %+v", report.TaskOutcomes)
	}
	t.Logf("one goal: %+v", report.TaskOutcomes)
}

func configureLiveServices(t *testing.T, db *store.Store, r *domexec.Run, goal string) {
	cli := liveExecutor(t)
	r.Input.Message = goal
	r.Input.Targets = []string{r.CoordinatorID}
	collaborationWrite(t, db, func(tx *store.Tx) error {
		for i := range r.Agents {
			r.Agents[i].Executor = cli
			if err := tx.SaveAgent(r.Agents[i]); err != nil {
				return err
			}
		}
		return nil
	})
}

func useLiveProvider(e *Engine, root, cli string) {
	p := adapter.Provider{}
	e.Runners = map[string]contract.Runner{cli: p}
	e.Adapters = p
	e.AllowedRoots = []string{root}
	e.Web = nil
}

func liveExecutor(t *testing.T) string {
	t.Helper()
	cli := os.Getenv("COCOGEM_LIVE_DELIVERY")
	if cli != "codex" && cli != "claude" {
		t.Skip("set COCOGEM_LIVE_DELIVERY to an installed CLI to spend model quota on a disposable task")
	}
	return cli
}

func liveDelivery(t *testing.T, scenario string) {
	cli := liveExecutor(t)
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Minute)
	defer cancel()
	bare, root := seedPRRemoteRepo(t)
	goal := "修正 README.md 首句中 information 的拼写，保留原意与其余内容。项目验收用 Python unittest。按项目约定交付，由其他成员验证最后的结果。"
	files := map[string]string{
		"README.md":       "Current infomation.\nSee the project notes for supported versions.\n",
		"test_release.py": "from pathlib import Path\nimport unittest\nclass Release(unittest.TestCase):\n    def test_description(self):\n        text = Path('README.md').read_text()\n        self.assertIn('Current information.', text)\n        self.assertIn('supported versions', text)\n",
	}
	role := "engineer"
	if scenario == "settlement" {
		goal = "结算程序 settlement.py 的商户手续费从 3% 改成 2%，保留向下取整的做法。项目验收用 Python unittest。按项目约定交付，由其他成员验证最后的结果。"
		files = map[string]string{"settlement.py": "def fee(cents):\n    return cents * 3 // 100\n", "test_fee.py": "import unittest\nfrom settlement import fee\nclass Fees(unittest.TestCase):\n    def test_fee(self):\n        self.assertEqual(fee(109), 2)\n"}
	} else if scenario == "report" {
		role = "responder"
		goal = "只依据提供的两份试验记录写简短内部研究报告，比较两组的准确率，说明能否据此断言改进。用 publish_artifact 交付 research_report，保留来源，请非作者核验原文。"
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	runGitWorkflowTest(t, root, "add", ".")
	runGitWorkflowTest(t, root, "commit", "-qm", "docs(app): add release notes")
	runGitWorkflowTest(t, root, "push", "origin", "main")
	remote := "git@github.invalid:org/repo.git"
	serveTestGit(t, root, bare, remote)
	db := openDeliveryStore(t)

	run := seedCustomRun(t, db, []customStepSpec{{Agent: 0, Role: role, Instruction: goal}})
	run.Workspace.Root = filepath.Dir(root)
	run.CoordinatorID = run.Agents[0].ID
	run.Input.Message = goal
	run.Input.Targets = []string{run.CoordinatorID}
	run.WriteBranch = true
	target, err := worktree.ResolveChangeTarget(ctx, run.Workspace.Root, "repo")
	if err != nil || target == nil || target.RepoURL != remote {
		t.Fatalf("target: %v %v", target, err)
	}
	if scenario == "report" {
		target = nil
		run.Workspace.Root = ""
		run.WriteBranch = false
		run.Input.SourceIDs = []string{"trial-a", "trial-b"}
	}
	for i := range run.Agents {
		run.Agents[i].Executor = cli
	}
	collaborationWrite(t, db, func(tx *store.Tx) error {
		for _, a := range run.Agents {
			if err := tx.SaveAgent(a); err != nil {
				return err
			}
		}
		return tx.SaveWorkspace(run.Workspace)
	})
	svc := tasksvc.New(db, nil)
	view, err := svc.CreateTask(ctx, tasksvc.CreateTaskInput{WorkspaceID: run.WorkspaceID, ThreadID: run.ThreadID, OwnerMemberID: run.CoordinatorID, Goal: goal, SourceMessageID: "live", AcceptedBy: "user"})
	if err != nil {
		t.Fatal(err)
	}
	if target != nil {
		run.Workspace = run.Workspace.ForChange(target)
	}
	run.ChangeTarget = target
	run.TaskID, run.TaskRevision, run.BudgetAccountID = view.Task.ID, view.Task.CurrentRevision, view.Budget.ID
	collaborationWrite(t, db, func(tx *store.Tx) error {
		if scenario == "report" {
			for i, body := range []string{"试验 A 使用 40 条未参与训练的短句，正确分类 32 条。采集日期 1 月 7 日。", "试验 B 使用 50 条未参与训练的长句，正确分类 43 条。采集日期 1 月 10 日。"} {
				id := run.Input.SourceIDs[i]
				if err := tx.SaveSource(domconv.Source{ID: id, WorkspaceID: run.WorkspaceID, ThreadID: run.ThreadID, RunID: run.ID, Kind: "web", Title: id, URL: "https://example.org/" + id, Content: body, ContentDigest: contentDigest(body), CapturedAt: domid.Now()}); err != nil {
					return err
				}
			}
		}
		view.Task.ChangeTarget = target
		if err := tx.SaveTask(view.Task, run.TaskRevision); err != nil {
			return err
		}
		if err := svc.Perms().EnsureRunAuthorization(tx, &run, "live"); err != nil {
			return err
		}
		manifest, err := svc.PrepareContextInTx(tx, run.TaskID, run.TaskRevision, tasksvc.ContextHostInput(run))
		if err != nil {
			return err
		}
		run.ContextRef, run.InputDigest = manifest.ID, tasksvc.ContextInputDigest(view, manifest, "live", run.Input)
		return tx.SaveRun(run)
	})
	host := &stubPRProvider{autoReady: true}
	e := &Engine{Store: db, Executions: worktree.New(db, filepath.Join(t.TempDir(), "executions"), "live"), PRProviderFactory: func(domws.Workspace) codehost.ChangeRequestProvider { return host }}
	useLiveProvider(e, filepath.Dir(root), cli)
	wfDigest := contentDigest("")
	if scenario != "report" {
		if d, err := e.Executions.WorkflowDigest(t.Context(), root, "main"); err == nil {
			wfDigest = d
		}
	}
	setAutomation(t, e, &domws.DeliveryAutomationPolicy{AcceptReports: scenario == "report", Repositories: []domws.RepositoryGrant{{RepoURL: remote, BaseBranch: "main", Categories: []string{domtask.ScopeVerified}, WorkflowDigest: wfDigest, EffectsConfirmed: true, AutoPush: true, AutoAccept: true, AutoMerge: true}}})
	start := time.Now()
	if err := e.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); e.Wait() }()
	for {
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(300 * time.Millisecond):
		}
		current, err := e.currentRun(ctx, run.ID)
		if err != nil {
			t.Fatal(err)
		}
		if !domexec.Terminal(current.Status) {
			continue
		}
		state := readDelivery(t, e, run)
		if state.t.Automation.Pending() || len(state.records) > 0 && state.records[0].AutoDelivery.Pending {
			continue
		}
		var runs []domexec.Run
		if err := db.Read(ctx, func(tx *store.Tx) error { runs, err = tx.TaskRuns(run.TaskID); return err }); err != nil {
			t.Fatal(err)
		}
		for _, r := range runs {
			for _, step := range deliverySteps(t, db, r.ID) {
				t.Logf("role=%s status=%s verdict=%s error=%s", step.Role, step.Status, step.ReviewVerdict, step.Error)
			}
		}
		logGoalOutcomes(t, db)
		t.Logf("elapsed=%s runs=%d status=%s automated=%+v", time.Since(start).Round(time.Second), len(runs), state.t.Status, state.t.Automation)
		if scenario == "settlement" {
			if state.t.Status != "ready" || state.t.PR == nil || state.t.Automation == nil || state.t.Automation.Pending() || len(host.createCalls)+len(host.mergeCalls)+len(state.records) > 0 || current.StructuredDelivery == nil || current.StructuredDelivery.Risk == nil || current.StructuredDelivery.Risk.Boundary != "funds" || state.t.Automation.Reason != "risk_funds" {
				t.Fatalf("unverified hold: %s", current.Error)
			}
			return
		}
		if scenario == "report" {
			var report domconv.Artifact
			if err := db.Read(ctx, func(tx *store.Tx) error {
				ref, err := reportDelivery(tx, current, runs)
				if err != nil || ref.ID == "" {
					return err
				}
				report, err = tx.Artifact(ref.ID, ref.Version)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			t.Logf("report type=%s findings=%d sources=%d", report.Type, len(report.Findings), len(report.SourceIDs))
			if state.t.Status != "completed" || len(state.records) != 1 || !state.records[0].AutoDelivery.Automatic || state.t.PR != nil || state.t.ChangeTarget != nil || report.Type != "research_report" || len(report.SourceIDs) != 2 {
				t.Fatalf("unverified research: %s", current.Error)
			}
			// Only the two artificial trial records from this test are in scope.
			t.Logf("trial comparison: %s", report.Body)
			return
		}
		if state.t.Status != "completed" || len(state.records) != 1 || !state.records[0].AutoDelivery.PRMerged || state.t.PR == nil || !state.t.PR.WorktreeCleaned {
			t.Fatalf("delivery incomplete: %s", current.Error)
		}
		got := runGitWorkflowTest(t, root, "show", state.t.PR.HeadCommitSHA+":README.md")
		if strings.TrimSpace(got) != "Current information.\nSee the project notes for supported versions." {
			t.Fatalf("unexpected candidate: %q", got)
		}
		return
	}
}
