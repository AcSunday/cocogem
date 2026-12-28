package engine

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AcSunday/cocogem/internal/codehost"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/worktree"
)

// Use real upload-pack and receive-pack behind a local transport. The
// host must discover the nested project and never send anything to a sibling.
func nestedDelivery(t *testing.T) (*Engine, domexec.Run, *stubPRProvider, string) {
	t.Helper()
	return nestedDeliveryFixture(t, false)
}

func nestedDeliveryFixture(t *testing.T, automation bool) (*Engine, domexec.Run, *stubPRProvider, string) {
	t.Helper()
	ctx := t.Context()
	bare, root := seedPRRemoteRepo(t)
	if automation {
		if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("Current infomation.\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "service_test.go"), []byte("package svc\n\nimport \"testing\"\n\nfunc TestName(t *testing.T){ if Name()!=\"v1\" {t.Fail()} }\n"), 0600); err != nil {
			t.Fatal(err)
		}
		runGitWorkflowTest(t, root, "add", "README.md", "service_test.go")
		runGitWorkflowTest(t, root, "commit", "-m", "docs(app): add description")
		runGitWorkflowTest(t, root, "push", "origin", "main")
	}
	remote := "git@github.invalid:org/repo.git"
	serveTestGit(t, root, bare, remote)
	db := openDeliveryStore(t)
	ws := domws.Workspace{ID: "ws", Root: filepath.Dir(root), Name: "Services", Revision: 1, CreatedAt: domid.Now()}
	target, err := worktree.ResolveChangeTarget(ctx, ws.Root, "repo/service.go")
	if err != nil || target.RepoURL != remote || target.Root != root {
		t.Fatalf("target %v / %v", target, err)
	}
	task := domtask.Task{ID: "task-service", RootTaskID: "task-service", CollaborationScopeID: "scope", WorkspaceID: ws.ID, ThreadID: "thread", CurrentRevision: 1, Status: "active", BudgetAccountID: "budget", Title: "service", ChangeTarget: target, CreatedAt: domid.Now(), UpdatedAt: domid.Now()}
	run := domexec.Run{ID: "run", TaskID: task.ID, ThreadID: task.ThreadID, TaskRevision: 1, WorkspaceID: ws.ID, Workspace: ws.ForChange(target), ChangeTarget: target, WriteBranch: true, Status: "running", CreatedAt: domid.Now()}
	if automation {
		task.EvaluationGeneration, run.EvaluationGeneration = 1, 1
		task.CurrentRunID = run.ID
		task.OwnerMemberID = "dev"
		run.CoordinatorID = task.OwnerMemberID
		for _, name := range []string{"dev", "qa"} {
			run.Agents = append(run.Agents, domws.Agent{ID: name, WorkspaceID: ws.ID, DisplayName: name, Handle: name, Model: "test", Revision: 1})
		}
		run.PermissionEpoch = 1
		run.EffectiveExecutionMode = "workspace_autonomous"
		run.Input.Message = "Correct a typo in the readme"
	}
	if err := db.Write(ctx, func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(ws); err != nil {
			return err
		}
		for _, a := range run.Agents {
			if err := tx.SaveAgent(a); err != nil {
				return err
			}
		}
		if err := tx.SaveThread(domconv.Thread{ID: task.ThreadID, WorkspaceID: ws.ID, TaskID: task.ID, Revision: 1, UpdatedAt: domid.Now()}); err != nil {
			return err
		}
		if err := tx.InsertTask(task); err != nil {
			return err
		}
		rev := domtask.TaskRevision{TaskID: task.ID, Revision: 1, Goal: task.Title, Digest: "revision", CreatedAt: domid.Now()}
		if automation {
			rev = automationRevision(task)
		}
		if err := tx.InsertTaskRevision(rev); err != nil {
			return err
		}
		return tx.InsertBudgetAccount(domtask.BudgetAccount{ID: task.BudgetAccountID, RootTaskID: task.ID, Revision: 1, Policy: domtask.DefaultBudgetPolicy(), UpdatedAt: domid.Now()})
	}); err != nil {
		t.Fatal(err)
	}
	p := &stubPRProvider{}
	e := &Engine{Store: db, Executions: worktree.New(db, t.TempDir(), "delivery"), PRProviderFactory: func(w domws.Workspace) codehost.ChangeRequestProvider {
		if w.RepoURL != remote {
			t.Fatalf("selected another remote %q", w.RepoURL)
		}
		return p
	}}
	cand, err := e.Executions.Prepare(ctx, run)
	if err != nil {
		t.Fatal(err)
	}
	run.ExecutionRef, run.ExecutionRoot = cand.ID, cand.Path
	if err := db.Write(ctx, func(tx *store.Tx) error { return tx.InsertRun(run, "request", "digest") }); err != nil {
		t.Fatal(err)
	}
	return e, run, p, bare
}

func finishDeliveryRun(t *testing.T, e *Engine, run domexec.Run) {
	t.Helper()
	if err := e.Store.Write(t.Context(), func(tx *store.Tx) error {
		current, err := tx.Run(run.ID)
		if err != nil {
			return err
		}
		current.Status = "succeeded"
		return tx.SaveRun(current)
	}); err != nil {
		t.Fatal(err)
	}
	if err := e.Executions.Finish(t.Context(), run.ExecutionRef); err != nil {
		t.Fatal(err)
	}
}

func TestPRDiscoveryToRemoteAndAcceptance(t *testing.T) {
	ctx := t.Context()
	e, run, p, bare := nestedDelivery(t)
	if err := os.WriteFile(filepath.Join(run.ExecutionRoot, "README.md"), []byte("Documentation\n"), 0600); err != nil {
		t.Fatal(err)
	}
	dry := run
	dry.Input.PlanOnly = true
	e.finalizePRDelivery(ctx, dry)
	if got := readTaskPR(t, e, run); got != nil {
		t.Fatalf("plan wrote a draft: %+v", got)
	}
	e.finalizePRDelivery(ctx, run)
	finishDeliveryRun(t, e, run)
	pr := readTaskPR(t, e, run)
	if pr == nil || pr.ExecutionID != run.ExecutionRef || pr.TaskRevision != run.TaskRevision || pr.BaseSHA == "" || pr.RunID != run.ID {
		t.Fatalf("missing exact target: %+v", pr)
	}
	if _, err := e.PushTaskPR(ctx, run.TaskID, &PushTaskPROptions{ExpectedHead: strings.Repeat("c", 40)}); !errors.Is(err, domid.ErrConflict) {
		t.Fatal("outdated form could push")
	}
	pushed, err := e.PushTaskPR(ctx, run.TaskID, &PushTaskPROptions{ExpectedHead: pr.HeadCommitSHA})
	if err != nil || pushed.PushedCommitSHA != pr.HeadCommitSHA || len(p.createCalls) != 1 {
		t.Fatalf("push: %+v %v", pushed, err)
	}
	if ref := runGitWorkflowTest(t, bare, "rev-parse", "refs/heads/"+pr.BranchName); ref != pr.HeadCommitSHA {
		t.Fatalf("wrong remote: %s", ref)
	}
	root := run.ChangeTarget.Root
	runGitWorkflowTest(t, root, "remote", "set-url", "origin", "git@github.com:org/other.git")
	if _, err := e.FinalizeAcceptedPR(ctx, run.TaskID, domws.PROnAcceptMergePR, domws.PRMergeStrategySquash); err == nil || len(p.mergeCalls) != 0 {
		t.Fatal("accepted retargeted remote")
	}
	runGitWorkflowTest(t, root, "remote", "set-url", "origin", run.ChangeTarget.RepoURL)
	// No cleanup when the only known copy is local.
	runGitWorkflowTest(t, bare, "update-ref", "-d", "refs/heads/"+pr.BranchName, pr.HeadCommitSHA)
	d, err := e.FinalizeAcceptedPR(ctx, run.TaskID, domws.PROnAcceptMarkCompleteOnly, "")
	if err != nil || d.WorktreeClean {
		t.Fatalf("cleaned without remote confirmation: %+v %v", d, err)
	}
	runGitWorkflowTest(t, bare, "update-ref", "refs/heads/"+pr.BranchName, pr.HeadCommitSHA)
	d, err = e.FinalizeAcceptedPR(ctx, run.TaskID, domws.PROnAcceptMarkCompleteOnly, "")
	if err != nil || !d.WorktreeClean || d.BranchDeleted {
		t.Fatalf("expected cleanup while preserving branch: %+v %v", d, err)
	}
	if _, err := os.Stat(run.ExecutionRoot); !os.IsNotExist(err) {
		t.Fatalf("candidate still exists %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "README.md")); !os.IsNotExist(err) {
		t.Fatalf("source edited: %v", err)
	}
}

func TestPRStalePushCannotAllocateOrCommit(t *testing.T) {
	e, run, p, _ := nestedDelivery(t)
	if err := os.WriteFile(filepath.Join(run.ExecutionRoot, "readme.md"), []byte("unverified draft"), 0600); err != nil {
		t.Fatal(err)
	}
	finishDeliveryRun(t, e, run)
	for _, head := range []string{"", strings.Repeat("a", 40)} {
		if _, err := e.PushTaskPR(t.Context(), run.TaskID, &PushTaskPROptions{ExpectedHead: head}); !errors.Is(err, domid.ErrConflict) {
			t.Fatalf("stale push: %v", err)
		}
	}
	if branches := runGitWorkflowTest(t, run.ChangeTarget.Root, "branch", "--list", "cocogem/*"); branches != "" || len(p.createCalls) != 0 || readTaskPR(t, e, run) != nil {
		t.Fatalf("created stale branch %s", branches)
	}
}

func serveTestGit(t *testing.T, root, bare, remote string) {
	t.Helper()
	proxy := filepath.Join(t.TempDir(), "transport")
	if err := os.WriteFile(proxy, []byte("#!/bin/sh\nfor arg do last=$arg; done\ncase \"$last\" in\n git-upload-pack*) exec git upload-pack '"+bare+"' ;;\n git-receive-pack*) exec git receive-pack '"+bare+"' ;;\n *) exit 1 ;;\nesac\n"), 0700); err != nil {
		t.Fatal(err)
	}
	runGitWorkflowTest(t, root, "config", "core.sshCommand", "'"+proxy+"'")
	runGitWorkflowTest(t, root, "config", "ssh.variant", "ssh")
	runGitWorkflowTest(t, root, "remote", "set-url", "origin", remote)
}
