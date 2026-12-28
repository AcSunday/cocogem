package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	appengine "github.com/AcSunday/cocogem/internal/app/engine"
	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	"github.com/AcSunday/cocogem/internal/codehost"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"

	store "github.com/AcSunday/cocogem/internal/storage/sqlite"

	"github.com/AcSunday/cocogem/internal/worktree"
)

type httpPRStubProvider struct {
	beforeMerge func(codehost.MergeRequest)
	mu          sync.Mutex
	remoteHead  string
	mergedHead  string
	createErr   error
	mergeErr    error
	createCount int
	updateCount int
	commentCnt  int
	mergeCount  int
	lastMerge   codehost.MergeRequest
}

func (p *httpPRStubProvider) Kind() codehost.Kind { return codehost.KindGitHub }
func (p *httpPRStubProvider) Detect(string) bool  { return true }
func (p *httpPRStubProvider) CheckAuth(context.Context, string, string) (codehost.AuthStatus, error) {
	return codehost.AuthStatus{Authenticated: true}, nil
}
func (p *httpPRStubProvider) FindOpen(context.Context, string, string, string) (*codehost.ChangeRequest, error) {
	return nil, nil
}
func (p *httpPRStubProvider) Create(_ context.Context, req codehost.CreateRequest) (codehost.ChangeRequest, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.createCount++
	if p.createErr != nil {
		return codehost.ChangeRequest{}, p.createErr
	}
	state := domtask.PRStatusOpen
	if req.Draft {
		state = domtask.PRStatusDraft
	}
	return codehost.ChangeRequest{
		Number: 101,
		URL:    "https://github.com/org/repo/pull/101",
		State:  state,
		Title:  req.Title,
	}, nil
}
func (p *httpPRStubProvider) Update(_ context.Context, req codehost.UpdateRequest) (codehost.ChangeRequest, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.updateCount++
	state := domtask.PRStatusOpen
	if req.Draft {
		state = domtask.PRStatusDraft
	}
	return codehost.ChangeRequest{Number: req.Number, URL: req.URL, State: state, Title: req.Title}, nil
}
func (p *httpPRStubProvider) Comment(context.Context, codehost.CommentRequest) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.commentCnt++
	return nil
}
func (p *httpPRStubProvider) Inspect(_ context.Context, req codehost.MergeRequest) (codehost.MergeInspection, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	head := req.ExpectedHeadSHA
	if p.remoteHead != "" {
		head = p.remoteHead
	}
	base := req.ExpectedBaseSHA
	if base == "" {
		base = strings.Repeat("b", 40)
	}
	state := domtask.PRStatusOpen
	if p.mergedHead == head {
		state = domtask.PRStatusMerged
	}
	return codehost.MergeInspection{
		ChangeRequest: codehost.ChangeRequest{Number: req.Number, URL: req.URL, State: state},
		HeadSHA:       head, BaseSHA: base, HeadBranch: req.HeadBranch, BaseBranch: req.BaseBranch,
	}, nil
}

func (p *httpPRStubProvider) Merge(_ context.Context, req codehost.MergeRequest) (codehost.ChangeRequest, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.beforeMerge != nil {
		p.beforeMerge(req)
	}
	p.mergeCount++
	p.lastMerge = req
	if p.mergeErr != nil {
		return codehost.ChangeRequest{}, p.mergeErr
	}
	p.mergedHead = req.ExpectedHeadSHA
	return codehost.ChangeRequest{Number: req.Number, URL: req.URL, State: domtask.PRStatusMerged}, nil
}

type prHTTPFixture struct {
	server   *Server
	db       *store.Store
	engine   *appengine.Engine
	provider *httpPRStubProvider
	bareDir  string
	repoDir  string
	client   *acceptanceTestClient
	ws       domws.Workspace
}

func runGitHTTPTest(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Cocogem Test",
		"GIT_AUTHOR_EMAIL=test@cocogem.local",
		"GIT_COMMITTER_NAME=Cocogem Test",
		"GIT_COMMITTER_EMAIL=test@cocogem.local",
		"GIT_TERMINAL_PROMPT=0",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s in %s: %v\n%s", strings.Join(args, " "), dir, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func setupPRHTTPFixture(t *testing.T) *prHTTPFixture {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git unavailable")
	}
	dir := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)

	bareDir := filepath.Join(dir, "origin.git")
	if err := os.MkdirAll(bareDir, 0o700); err != nil {
		t.Fatal(err)
	}
	runGitHTTPTest(t, bareDir, "init", "--bare", "--initial-branch=main")
	repoDir := filepath.Join(dir, "repo")
	runGitHTTPTest(t, dir, "clone", bareDir, repoDir)
	runGitHTTPTest(t, repoDir, "config", "user.name", "Cocogem Test")
	runGitHTTPTest(t, repoDir, "config", "user.email", "test@cocogem.local")
	if err := os.WriteFile(filepath.Join(repoDir, "main.go"), []byte("package main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGitHTTPTest(t, repoDir, "add", "main.go")
	runGitHTTPTest(t, repoDir, "commit", "-m", "chore: initial")
	runGitHTTPTest(t, repoDir, "push", "-u", "origin", "main")
	runGitHTTPTest(t, bareDir, "symbolic-ref", "HEAD", "refs/heads/main")
	runGitHTTPTest(t, repoDir, "remote", "set-head", "origin", "main")

	db, err := store.Open(filepath.Join(dir, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	provider := &httpPRStubProvider{}
	engine := &appengine.Engine{
		Store:      db,
		Limits:     appengine.DefaultLimits(),
		Executions: worktree.New(db, filepath.Join(dir, "executions"), "owner-http"),
		PRProviderFactory: func(ws domws.Workspace) codehost.ChangeRequestProvider {
			return provider
		},
	}
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("test"), 0o600); err != nil {
		t.Fatal(err)
	}
	server, err := New(Config{
		Host: "local.test", AuthFile: filepath.Join(dir, "auth.json"), WebDir: dir,
		Models: []string{"default"}, ModelConfigured: true,
	}, db, engine)
	if err != nil {
		t.Fatal(err)
	}
	auth := authCall(server, "POST", "/auth/setup", PasswordInput{Password: testPassword}, nil, "")
	if auth.Code != 200 {
		t.Fatal(auth.Body.String())
	}
	var session SessionReply
	if err := json.Unmarshal(auth.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	client := &acceptanceTestClient{t: t, server: server, cookie: auth.Result().Cookies()[0], csrf: session.CSRFToken}

	var ws domws.Workspace
	client.call("POST", "/api/v1/workspaces", WorkspaceInput{
		Name: "pr-repo",
		Root: repoDir,
	}, nil, 200, &ws)
	if ws.RepoURL != "" || ws.BaseBranch != "" || ws.PRProvider != "" {
		t.Fatal("workspace creation bound a repository")
	}
	// Simulate pre-upgrade data. Only tasks with a recorded PR may use
	// this legacy configuration. New workspace input cannot set it.
	ws.RepoURL, ws.BaseBranch, ws.PRProvider = bareDir, "main", domws.PRProviderGitHub
	if err := db.Write(t.Context(), func(tx *store.Tx) error { return tx.SaveWorkspace(ws) }); err != nil {
		t.Fatal(err)
	}

	return &prHTTPFixture{
		server:   server,
		db:       db,
		engine:   engine,
		provider: provider,
		bareDir:  bareDir,
		repoDir:  repoDir,
		client:   client,
		ws:       ws,
	}
}

func (f *prHTTPFixture) seedCommittedPRTask(t *testing.T, suffix string) (tasksvc.TaskView, domconv.Artifact, domexec.WorkspaceExecution) {
	t.Helper()
	var created tasksvc.TaskView
	f.client.call("POST", "/api/v1/workspaces/"+f.ws.ID+"/tasks", tasksvc.CreateTaskInput{
		RequestID: "req-" + suffix,
		Title:     "实现功能 " + suffix,
		Goal:      "实现功能并交付 PR " + suffix,
		Acceptance: []domtask.AcceptanceCriterion{
			{CriterionID: "outcome", Statement: "实现功能并交付 PR " + suffix, Required: true},
		},
	}, nil, 200, &created)

	thID := "th-" + suffix
	if err := f.db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveThread(domconv.Thread{ID: thID, WorkspaceID: f.ws.ID, TaskID: created.Task.ID, Title: created.Task.Title, Revision: 1, UpdatedAt: domid.Now()}); err != nil {
			return err
		}
		task, err := tx.Task(created.Task.ID)
		if err != nil {
			return err
		}
		task.ThreadID = thID
		created.Task.ThreadID = thID
		return tx.SaveTask(task, task.CurrentRevision)
	}); err != nil {
		t.Fatal(err)
	}

	artID := "art-" + suffix
	run := domexec.Run{
		ID: "run-" + suffix, WorkspaceID: f.ws.ID, ThreadID: thID,
		TaskID: created.Task.ID, TaskRevision: created.Task.CurrentRevision,
		Workspace: f.ws, Status: "succeeded", WriteBranch: true,
		Delivery:  &domconv.Delivery{ArtifactRefs: []domconv.ArtifactRef{{ID: artID, Version: 1}}},
		CreatedAt: domid.Now(),
	}
	cand, err := f.engine.Executions.Prepare(t.Context(), run)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cand.Path, "feature_"+suffix+".go"), []byte("package main\n\nconst "+suffix+" = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	commitRes, err := f.engine.Executions.CommitPRCandidate(t.Context(), cand.ID, created.Task.ID, "feat: add "+suffix, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.engine.Executions.Finish(t.Context(), cand.ID); err != nil {
		t.Fatal(err)
	}
	run.ExecutionRef, run.ExecutionRoot = cand.ID, cand.Path
	if err := f.db.Write(t.Context(), func(tx *store.Tx) error { return tx.InsertRun(run, "idem-"+suffix, "hash-"+suffix) }); err != nil {
		t.Fatal(err)
	}
	draft := appengine.AssemblePRDraft(created.Task, created.Revision, &domexec.StructuredDelivery{
		CommitSubject:  "feat: add " + suffix,
		SummaryBullets: []string{"Implement " + suffix},
	}, []string{"go test ./..."}, "QA approved.", commitRes.DiffStat, commitRes.ChangedPaths, nil, true, nil)

	artifact := domconv.Artifact{
		ID: artID, Version: 1, ThreadID: thID, RunID: run.ID,
		Type: "report", Title: "交付报告", Body: "已完成", Revision: 1, CreatedAt: domid.Now(),
	}
	if err := f.db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveArtifact(artifact); err != nil {
			return err
		}
		task, err := tx.Task(created.Task.ID)
		if err != nil {
			return err
		}
		task.PR = &domtask.TaskPRState{
			Status:        domtask.PRStatusDraftReady,
			Provider:      domws.PRProviderGitHub,
			RepoURL:       f.ws.RepoURL,
			BaseBranch:    commitRes.BaseBranch,
			BranchName:    commitRes.BranchName,
			HeadCommitSHA: commitRes.CommitOID,
			CommitCount:   commitRes.CommitCount,
			Draft:         &draft,
			UpdatedAt:     domid.Now(),
		}
		return tx.SaveTask(task, task.CurrentRevision)
	}); err != nil {
		t.Fatal(err)
	}
	var refreshed tasksvc.TaskView
	f.client.call("GET", "/api/v1/tasks/"+created.Task.ID, nil, nil, 200, &refreshed)
	return refreshed, artifact, cand
}

func TestSettingsAndLegacyPRSurviveEditingWithoutBindingProjects(t *testing.T) {
	fx := setupPRHTTPFixture(t)
	fx.client.call("POST", "/api/v1/workspaces", map[string]string{"name": "should reject", "repo_url": "https://github.com/example/another.git"}, nil, 400, nil)
	// 2. Settings field-merge PATCH updates pr_delivery_policy without clobbering local-mode fields.
	var initial domws.Settings
	fx.client.call("GET", "/api/v1/settings", nil, nil, 200, &initial)
	if initial.EffectivePRDeliveryPolicy().AutoPushOnQAPass || !initial.EffectivePRDeliveryPolicy().PRDraft {
		t.Fatalf("unexpected default PR policy: %+v", initial.EffectivePRDeliveryPolicy())
	}

	var updated domws.Settings
	fx.client.call("PATCH", "/api/v1/settings", SettingsInput{
		PRDeliveryPolicy: &domws.PRDeliveryPolicy{
			AutoPushOnQAPass: true,
			PRDraft:          false,
			OnAcceptAction:   domws.PROnAcceptMergePR,
			MergeStrategy:    domws.PRMergeStrategyRebase,
		},
	}, map[string]string{"If-Match": fmt.Sprintf("%d", initial.Revision)}, 200, &updated)
	if !updated.EffectiveAutoApplyOnAccept() || !updated.EffectiveAutoCommitOnAccept() {
		t.Fatalf("field-merge PATCH must preserve local-mode fields: %+v", updated)
	}
	if !updated.EffectivePRDeliveryPolicy().AutoPushOnQAPass || updated.EffectivePRDeliveryPolicy().MergeStrategy != domws.PRMergeStrategyRebase {
		t.Fatalf("PR policy did not persist: %+v", updated.EffectivePRDeliveryPolicy())
	}

	// Existing in-flight PRs retain their original policy, while new tasks
	// do not inherit the old workspace's destination.
	squash := domws.PRMergeStrategySquash
	markOnly := domws.PROnAcceptMarkCompleteOnly
	fx.ws.PRDeliveryOverride = &domws.PRDeliveryPolicyOverride{OnAcceptAction: &markOnly, MergeStrategy: &squash}
	if err := fx.db.Write(t.Context(), func(tx *store.Tx) error { return tx.SaveWorkspace(fx.ws) }); err != nil {
		t.Fatal(err)
	}
	var patchedWS domws.Workspace
	fx.client.call("PATCH", "/api/v1/workspaces/"+fx.ws.ID, WorkspaceInput{Name: "updated", Root: fx.ws.Root}, map[string]string{"If-Match": fmt.Sprint(fx.ws.Revision)}, 200, &patchedWS)
	fx.ws = patchedWS
	view, _, _ := fx.seedCommittedPRTask(t, "board1")
	if !view.PRMode || view.EffectivePRPolicy == nil ||
		!view.EffectivePRPolicy.AutoPushOnQAPass ||
		view.EffectivePRPolicy.OnAcceptAction != domws.PROnAcceptMarkCompleteOnly ||
		view.EffectivePRPolicy.MergeStrategy != domws.PRMergeStrategySquash {
		t.Fatalf("effective PR policy merge mismatch: pr_mode=%v policy=%+v", view.PRMode, view.EffectivePRPolicy)
	}

	var board tasksvc.TaskBoard
	fx.client.call("GET", "/api/v1/tasks", nil, nil, 200, &board)
	if len(board.Tasks) != 1 || !board.Tasks[0].PRMode || board.Tasks[0].Task.PR == nil || board.Tasks[0].Task.PR.Status != domtask.PRStatusDraftReady {
		t.Fatalf("batched task board missing PR state: %+v", board.Tasks)
	}
}

func TestPRDraftEditPushAndAcceptanceCleanupBoundaries(t *testing.T) {
	fx := setupPRHTTPFixture(t)

	// --- Task 1: unpushed task accepted with mark_complete_only MUST NOT delete worktree or branch ---
	view1, art1, cand1 := fx.seedCommittedPRTask(t, "unpushed1")
	// Edit draft with If-Match first.
	var editedPR domtask.TaskPRState
	draftFlag := true
	fx.client.call("PATCH", "/api/v1/tasks/"+view1.Task.ID+"/pr-draft", tasksvc.UpdateTaskPRDraftInput{
		Title: "feat(api): custom edited title",
		Body:  "## Summary\n- Edited body",
		Draft: &draftFlag,
	}, map[string]string{"If-Match": fmt.Sprintf("%d", view1.Task.CurrentRevision)}, 200, &editedPR)
	if editedPR.Draft == nil || editedPR.Draft.Title != "feat(api): custom edited title" || !editedPR.Draft.UserEdited {
		t.Fatalf("PR draft update did not persist: %+v", editedPR.Draft)
	}

	// Accept unpushed task with mark_complete_only -> worktree & branch MUST stay untouched!
	comp1Input := makePassCompletion(view1, art1)
	comp1Input.AcceptAction = domws.PROnAcceptMarkCompleteOnly
	var comp1 domtask.CompletionRecord
	fx.client.call("POST", "/api/v1/tasks/"+view1.Task.ID+"/completions", comp1Input, nil, 200, &comp1)
	if comp1.AutoDelivery == nil || comp1.AutoDelivery.WorktreeClean || comp1.AutoDelivery.BranchDeleted {
		t.Fatalf("unpushed task must NOT clean worktree or delete branch: %+v", comp1.AutoDelivery)
	}
	if _, err := os.Stat(cand1.Path); err != nil {
		t.Fatalf("unpushed worktree was wrongly deleted: %v", err)
	}

	// --- Task 2: pushed clean task accepted with mark_complete_only cleans worktree & PRESERVES local branch ---
	view2, art2, cand2 := fx.seedCommittedPRTask(t, "pushed2")
	var pushed2 domtask.TaskPRState
	fx.client.call("POST", "/api/v1/tasks/"+view2.Task.ID+"/pr/push", TaskPRPushInput{}, nil, 200, &pushed2)
	if pushed2.PRNumber != 101 || pushed2.Status != domtask.PRStatusDraft {
		t.Fatalf("push PR failed: %+v", pushed2)
	}
	comp2Input := makePassCompletion(view2, art2)
	comp2Input.AcceptAction = domws.PROnAcceptMarkCompleteOnly
	var comp2 domtask.CompletionRecord
	fx.client.call("POST", "/api/v1/tasks/"+view2.Task.ID+"/completions", comp2Input, nil, 200, &comp2)
	if comp2.AutoDelivery == nil || !comp2.AutoDelivery.WorktreeClean || comp2.AutoDelivery.BranchDeleted {
		t.Fatalf("pushed mark_complete_only should clean worktree & preserve branch: %+v", comp2.AutoDelivery)
	}
	if _, err := os.Stat(cand2.Path); !os.IsNotExist(err) {
		t.Fatalf("pushed clean worktree should be removed")
	}
	if ref := runGitHTTPTest(t, fx.repoDir, "rev-parse", "--verify", "refs/heads/"+pushed2.BranchName); ref == "" {
		t.Fatalf("mark_complete_only must keep local branch")
	}

	// --- Task 3: merge_pr failure MUST preserve completed acceptance record & local branch/worktree ---
	view3, art3, cand3 := fx.seedCommittedPRTask(t, "mergefail3")
	var pushed3 domtask.TaskPRState
	fx.client.call("POST", "/api/v1/tasks/"+view3.Task.ID+"/pr/push", TaskPRPushInput{}, nil, 200, &pushed3)

	fx.provider.mergeErr = errors.New("required CI status check failed")
	comp3Input := makePassCompletion(view3, art3)
	comp3Input.AcceptAction = domws.PROnAcceptMergePR
	var comp3 domtask.CompletionRecord
	fx.client.call("POST", "/api/v1/tasks/"+view3.Task.ID+"/completions", comp3Input, nil, 200, &comp3)
	if comp3.AutoDelivery == nil || comp3.AutoDelivery.PRMerged || !strings.Contains(comp3.AutoDelivery.PRMergeError, "required CI status check failed") {
		t.Fatalf("expected preserved acceptance with pr_merge_error, got: %+v", comp3.AutoDelivery)
	}
	var task3After tasksvc.TaskView
	fx.client.call("GET", "/api/v1/tasks/"+view3.Task.ID, nil, nil, 200, &task3After)
	if task3After.Task.Status != "completed" {
		t.Fatalf("task status must stay completed even if merge_pr fails, got %q", task3After.Task.Status)
	}
	if _, err := os.Stat(cand3.Path); err != nil {
		t.Fatalf("merge failure must preserve local worktree: %v", err)
	}
	if ref := runGitHTTPTest(t, fx.repoDir, "rev-parse", "--verify", "refs/heads/"+pushed3.BranchName); ref == "" {
		t.Fatalf("merge failure must preserve local branch")
	}

	// --- Task 4: merge_pr success merges PR, cleans worktree AND deletes local branch ---
	fx.provider.mergeErr = nil
	view4, art4, cand4 := fx.seedCommittedPRTask(t, "mergeok4")
	var pushed4 domtask.TaskPRState
	fx.client.call("POST", "/api/v1/tasks/"+view4.Task.ID+"/pr/push", TaskPRPushInput{}, nil, 200, &pushed4)
	comp4Input := makePassCompletion(view4, art4)
	comp4Input.AcceptAction = domws.PROnAcceptMergePR
	var comp4 domtask.CompletionRecord
	fx.client.call("POST", "/api/v1/tasks/"+view4.Task.ID+"/completions", comp4Input, nil, 200, &comp4)
	if comp4.AutoDelivery == nil || !comp4.AutoDelivery.PRMerged || !comp4.AutoDelivery.WorktreeClean || !comp4.AutoDelivery.BranchDeleted {
		t.Fatalf("merge_pr success should merge + clean worktree + delete local branch: %+v", comp4.AutoDelivery)
	}
	if _, err := os.Stat(cand4.Path); !os.IsNotExist(err) {
		t.Fatalf("merged worktree should be cleaned")
	}
	if out := runGitHTTPTest(t, fx.repoDir, "branch", "--list", pushed4.BranchName); out != "" {
		t.Fatalf("merged local branch should be deleted, still found %q", out)
	}
}

func TestAcceptanceReservesExactVersionBeforeAnyMerge(t *testing.T) {
	fx := setupPRHTTPFixture(t)
	view, art, _ := fx.seedCommittedPRTask(t, "stale")
	url := "/api/v1/tasks/" + view.Task.ID
	var old, fresh tasksvc.TaskView
	fx.client.call("GET", url, nil, nil, 200, &old)
	if old.DeliveryVersion == "" {
		t.Fatal("review has no version")
	}
	var pushed domtask.TaskPRState
	fx.client.call("POST", url+"/pr/push", TaskPRPushInput{}, nil, 200, &pushed)
	input := makePassCompletion(view, art)
	input.DeliveryVersion = old.DeliveryVersion
	input.AcceptAction = domws.PROnAcceptMergePR
	fx.client.call("POST", url+"/completions", input, nil, 409, nil)
	fx.client.call("GET", url, nil, nil, 200, &fresh)
	if len(fresh.Completions) != 0 || fresh.DeliveryVersion == old.DeliveryVersion || fx.provider.mergeCount != 0 {
		t.Fatal("accepted a stale action")
	}
	input.DeliveryVersion = fresh.DeliveryVersion
	fx.provider.beforeMerge = func(req codehost.MergeRequest) {
		if err := fx.db.Read(t.Context(), func(tx *store.Tx) error {
			pending, err := tx.PendingDeliveries()
			if err != nil {
				return err
			}
			if len(pending) != 1 || pending[0].TaskID != view.Task.ID || len(pending[0].AutoDelivery.Targets) != 1 {
				return errors.New("no durable reservation before merge")
			}
			target := pending[0].AutoDelivery.Targets[0]
			if target.HeadSHA != pushed.HeadCommitSHA || target.BaseSHA != req.ExpectedBaseSHA || target.ExecutionID != pushed.ExecutionID || req.ExpectedHeadSHA != target.HeadSHA {
				return errors.New("merge not pinned to reservation")
			}
			return nil
		}); err != nil {
			t.Error(err)
		}
	}
	var rec domtask.CompletionRecord
	fx.client.call("POST", url+"/completions", input, nil, 200, &rec)
	if rec.AutoDelivery == nil || !rec.AutoDelivery.PRMerged || rec.AutoDelivery.Pending || rec.AutoDelivery.Sequence != 1 {
		t.Fatalf("receipt: %+v", rec.AutoDelivery)
	}
	fx.client.call("POST", url+"/completions", input, nil, 409, nil)
	fx.client.call("GET", url, nil, nil, 200, &fresh)
	if fx.provider.mergeCount != 1 || len(fresh.Completions) != 1 || !fresh.Completions[0].AutoDelivery.PRMerged {
		t.Fatal("double acceptance or lost result")
	}
}

func TestInterruptedMergeReconcilesWithoutRepeating(t *testing.T) {
	for _, merged := range []bool{true, false} {
		fx := setupPRHTTPFixture(t)
		view, art, execution := fx.seedCommittedPRTask(t, "interrupt")
		url := "/api/v1/tasks/" + view.Task.ID
		var pr domtask.TaskPRState
		fx.client.call("POST", url+"/pr/push", TaskPRPushInput{}, nil, 200, &pr)
		fx.client.call("GET", url, nil, nil, 200, &view)
		input := makePassCompletion(view, art)
		input.DeliveryVersion = view.DeliveryVersion
		input.AcceptAction = domws.PROnAcceptMergePR
		var item domexec.WorkspaceExecution
		if err := fx.db.Read(t.Context(), func(tx *store.Tx) error { var err error; item, err = tx.Execution(execution.ID); return err }); err != nil {
			t.Fatal(err)
		}
		target := domtask.DeliveryTarget{TaskID: view.Task.ID, TaskRevision: view.Task.CurrentRevision, EvaluationGeneration: view.Task.EvaluationGeneration, ExecutionID: item.ID, Version: item.TreeDigest, BaseSHA: item.BaseRevision, HeadSHA: pr.HeadCommitSHA, PRURL: pr.PRURL, PRNumber: pr.PRNumber, BranchName: pr.BranchName, Action: input.AcceptAction, Status: domtask.DeliveryPending}
		_, err := fx.engine.Tasks.ReserveDelivery(t.Context(), view.Task.ID, input, &domtask.CompletionDelivery{Pending: true, Version: view.DeliveryVersion, Targets: []domtask.DeliveryTarget{target}}, func(*store.Tx, tasksvc.TaskView) error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		if merged {
			fx.provider.mergedHead = pr.HeadCommitSHA
		}
		for range 2 {
			if err := fx.engine.RecoverDeliveries(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		fx.client.call("GET", url, nil, nil, 200, &view)
		result := view.Completions[0].AutoDelivery
		if fx.provider.mergeCount != 0 || result.PRMerged != merged || result.WorktreeClean != merged || result.Pending || result.Incomplete() == merged {
			t.Fatalf("reconcile merged=%v outcome=%+v", merged, result)
		}
		_, err = os.Stat(item.Path)
		if os.IsNotExist(err) != merged {
			t.Fatalf("wrong worktree after reconcile %v", err)
		}
	}
}

func TestOnlyExplicitCurrentReceiptCanRetryAnUnconfirmedMerge(t *testing.T) {
	for _, mergedWhileAway := range []bool{false, true} {
		fx := setupPRHTTPFixture(t)
		view, art, item := fx.seedCommittedPRTask(t, "retry")
		url := "/api/v1/tasks/" + view.Task.ID
		var pr domtask.TaskPRState
		fx.client.call("POST", url+"/pr/push", TaskPRPushInput{}, nil, 200, &pr)
		fx.client.call("GET", url, nil, nil, 200, &view)
		input := makePassCompletion(view, art)
		input.DeliveryVersion = view.DeliveryVersion
		input.AcceptAction = domws.PROnAcceptMergePR
		fx.provider.mergeErr = errors.New("network failure")
		var rec domtask.CompletionRecord
		fx.client.call("POST", url+"/completions", input, nil, 200, &rec)
		if fx.provider.mergeCount != 1 || !rec.AutoDelivery.Incomplete() {
			t.Fatal("missing uncertain delivery")
		}
		fx.client.call("GET", url, nil, nil, 200, &view)
		if view.Progress.Phase != "delivery_issue" || view.Progress.Decisions != 1 {
			t.Fatalf("incomplete result hidden: %+v", view.Progress)
		}
		fx.provider.mergeErr = nil
		if mergedWhileAway {
			fx.provider.mergedHead = pr.HeadCommitSHA
		}
		retry := RetryDeliveryInput{CompletionID: rec.ID, DeliveryVersion: "stale", Sequence: rec.AutoDelivery.Sequence}
		fx.client.call("POST", url+"/retry-delivery", retry, nil, 409, nil)
		retry.DeliveryVersion = view.DeliveryVersion
		retry.Sequence++
		fx.client.call("POST", url+"/retry-delivery", retry, nil, 409, nil)
		if fx.provider.mergeCount != 1 {
			t.Fatal("stale action caused a mutation")
		}
		retry.Sequence--
		rec = domtask.CompletionRecord{}
		fx.client.call("POST", url+"/retry-delivery", retry, nil, 200, &rec)
		fx.client.call("POST", url+"/retry-delivery", retry, nil, 409, nil)
		view = tasksvc.TaskView{}
		fx.client.call("GET", url, nil, nil, 200, &view)
		want := 2
		if mergedWhileAway {
			want = 1
		}
		if fx.provider.mergeCount != want || len(view.Completions) != 1 || !rec.AutoDelivery.PRMerged || rec.AutoDelivery.Incomplete() || view.Progress.Phase != "completed" {
			t.Fatalf("remote merged=%t, count=%d, result=%+v", mergedWhileAway, fx.provider.mergeCount, rec.AutoDelivery)
		}
		if _, err := os.Stat(item.Path); !os.IsNotExist(err) {
			t.Fatal("completed clean worktree was not removed")
		}
	}
}
