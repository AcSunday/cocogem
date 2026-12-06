package httpapi

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	appengine "github.com/AcSunday/cocogem/internal/app/engine"
	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"

	store "github.com/AcSunday/cocogem/internal/storage/sqlite"

	"github.com/AcSunday/cocogem/internal/worktree"

	"net/http"
)

type acceptanceTestClient struct {
	t      *testing.T
	server *Server
	cookie *http.Cookie
	csrf   string
}

func (c *acceptanceTestClient) call(method, path string, body any, headers map[string]string, want int, out any) {
	c.t.Helper()
	rw := apiCall(c.server, method, path, body, c.cookie, c.csrf, headers)
	if rw.Code != want {
		c.t.Fatalf("%s %s = %d, want %d: %s", method, path, rw.Code, want, rw.Body.String())
	}
	if out != nil {
		if err := json.Unmarshal(rw.Body.Bytes(), out); err != nil {
			c.t.Fatalf("unmarshal %s %s: %v\n%s", method, path, err, rw.Body.String())
		}
	}
}

func setupAcceptanceGitFixture(t *testing.T) (*Server, *store.Store, *appengine.Engine, string, *acceptanceTestClient, tasksvc.TaskView, domconv.Artifact) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is unavailable")
	}
	dir := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	repo := filepath.Join(dir, "repo")
	if err := os.Mkdir(repo, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "app.txt"), []byte("v1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "unrelated.txt"), []byte("keep\n"), 0600); err != nil {
		t.Fatal(err)
	}
	runGit := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = []string{
			"PATH=" + os.Getenv("PATH"),
			"HOME=" + home,
			"GIT_CONFIG_NOSYSTEM=1",
			"GIT_TERMINAL_PROMPT=0",
		}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return strings.TrimSpace(string(out))
	}
	runGit("init", "--quiet")
	runGit("config", "user.name", "Test User")
	runGit("config", "user.email", "test@example.invalid")
	runGit("add", ".")
	runGit("commit", "--quiet", "-m", "initial")

	db, err := store.Open(filepath.Join(dir, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	engine := &appengine.Engine{
		Store:      db,
		Limits:     appengine.DefaultLimits(),
		Executions: worktree.New(db, filepath.Join(dir, "executions"), "owner"),
	}
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("test"), 0600); err != nil {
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
	client.call("POST", "/api/v1/workspaces", WorkspaceInput{Name: "repo", Root: repo}, nil, 200, &ws)

	var created tasksvc.TaskView
	client.call("POST", "/api/v1/workspaces/"+ws.ID+"/tasks", tasksvc.CreateTaskInput{
		RequestID: "req-accept-1",
		Title:     "修复配置导出",
		Goal:      "更新 app.txt 内容",
		Acceptance: []domtask.AcceptanceCriterion{
			{CriterionID: "outcome", Statement: "更新 app.txt 内容", Required: true},
		},
	}, nil, 200, &created)

	// Ensure the task has a bound thread (tasks start without one until first run).
	if created.Task.ThreadID == "" {
		th := domconv.Thread{
			ID: "th-accept-1", WorkspaceID: ws.ID, TaskID: created.Task.ID,
			Title: created.Task.Title, Revision: 1, UpdatedAt: domid.Now(),
		}
		if err := db.Write(t.Context(), func(tx *store.Tx) error {
			if err := tx.SaveThread(th); err != nil {
				return err
			}
			task, err := tx.Task(created.Task.ID)
			if err != nil {
				return err
			}
			task.ThreadID = th.ID
			created.Task.ThreadID = th.ID
			return tx.SaveTask(task, task.CurrentRevision)
		}); err != nil {
			t.Fatal(err)
		}
	}

	// Prepare an isolated candidate worktree and mutate app.txt inside it.
	run := domexec.Run{
		ID: "run-accept-1", WorkspaceID: ws.ID, ThreadID: created.Task.ThreadID,
		TaskID: created.Task.ID, TaskRevision: created.Task.CurrentRevision,
		Workspace: ws, Status: "succeeded", WriteBranch: true,
		Delivery:  &domconv.Delivery{ArtifactRefs: []domconv.ArtifactRef{{ID: "art-accept-1", Version: 1}}},
		CreatedAt: domid.Now(),
	}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		return tx.InsertRun(run, "idem-accept-1", "hash-accept-1")
	}); err != nil {
		t.Fatal(err)
	}
	candidate, err := engine.Executions.Prepare(t.Context(), run)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(candidate.Path, "app.txt"), []byte("v2 from task\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := engine.Executions.Finish(t.Context(), candidate.ID); err != nil {
		t.Fatal(err)
	}

	// Publish an exact artifact deliverable to serve as acceptance evidence.
	artifact := domconv.Artifact{
		ID: "art-accept-1", Version: 1, ThreadID: created.Task.ThreadID, RunID: run.ID,
		Type: "report", Title: "交付说明", Body: "已完成修改", Revision: 1, CreatedAt: domid.Now(),
	}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		return tx.SaveArtifact(artifact)
	}); err != nil {
		t.Fatal(err)
	}

	return server, db, engine, repo, client, created, artifact
}

func makePassCompletion(view tasksvc.TaskView, artifact domconv.Artifact) tasksvc.RecordCompletionInput {
	ref := fmt.Sprintf("artifact:%s@v%d", artifact.ID, artifact.Version)
	return tasksvc.RecordCompletionInput{
		EvaluationGeneration: view.Task.EvaluationGeneration,
		InputSnapshotDigest:  view.Revision.Digest,
		CandidateRefs:        []string{ref},
		Results: []domtask.CriterionResult{
			{CriterionID: "outcome", Result: "passed", Evidence: []string{ref}},
		},
		JudgeMemberID:    "user",
		EvidenceProducer: "human_confirmed",
		Unresolved:       []string{},
	}
}

func TestAcceptTaskAutoAppliesAndScopedCommitsByDefault(t *testing.T) {
	_, _, _, repo, client, created, artifact := setupAcceptanceGitFixture(t)

	// Confirm global defaults are both true.
	var settings domws.Settings
	client.call("GET", "/api/v1/settings", nil, nil, 200, &settings)
	if !settings.EffectiveAutoApplyOnAccept() || !settings.EffectiveAutoCommitOnAccept() {
		t.Fatalf("expected auto-apply and auto-commit on by default: %+v", settings)
	}

	// Dirty an unrelated file in the repo to verify scoped commit ignores it.
	if err := os.WriteFile(filepath.Join(repo, "unrelated.txt"), []byte("dirty user work\n"), 0600); err != nil {
		t.Fatal(err)
	}

	var record domtask.CompletionRecord
	client.call("POST", "/api/v1/tasks/"+created.Task.ID+"/completions", makePassCompletion(created, artifact), nil, 200, &record)
	if record.AutoDelivery == nil || record.AutoDelivery.AppliedFiles != 1 || record.AutoDelivery.CommitSHA == "" || record.AutoDelivery.CommitError != "" {
		t.Fatalf("unexpected auto_delivery = %+v", record.AutoDelivery)
	}

	// Verify app.txt is updated in repo and committed alone.
	gotApp, err := os.ReadFile(filepath.Join(repo, "app.txt"))
	if err != nil || string(gotApp) != "v2 from task\n" {
		t.Fatalf("app.txt = %q, err=%v", gotApp, err)
	}
	cmd := exec.Command("git", "show", "--name-only", "--format=%s", "HEAD")
	cmd.Dir = repo
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git show HEAD: %v\n%s", err, out)
	}
	showOut := string(out)
	if !strings.Contains(showOut, "修复配置导出") || !strings.Contains(showOut, "app.txt") || strings.Contains(showOut, "unrelated.txt") {
		t.Fatalf("unexpected HEAD commit:\n%s", showOut)
	}

	// Verify task completed and pending candidates cleared.
	var after tasksvc.TaskView
	client.call("GET", "/api/v1/tasks/"+created.Task.ID, nil, nil, 200, &after)
	if after.Task.Status != "completed" {
		t.Fatalf("task status = %q, want completed", after.Task.Status)
	}
	var cands CandidateList
	client.call("GET", "/api/v1/threads/"+created.Task.ThreadID+"/candidates", nil, nil, 200, &cands)
	if len(cands.Items) != 0 {
		t.Fatalf("expected candidates cleared after auto-apply, got %d", len(cands.Items))
	}
}

func TestAcceptTaskBlocksOnAutoApplyConflict(t *testing.T) {
	_, _, _, repo, client, created, artifact := setupAcceptanceGitFixture(t)

	// Externally edit the same file to trigger a real apply conflict.
	if err := os.WriteFile(filepath.Join(repo, "app.txt"), []byte("external conflicting edit\n"), 0600); err != nil {
		t.Fatal(err)
	}

	client.call("POST", "/api/v1/tasks/"+created.Task.ID+"/completions", makePassCompletion(created, artifact), nil, 409, nil)

	// Task must remain uncompleted and file must not be overwritten.
	var after tasksvc.TaskView
	client.call("GET", "/api/v1/tasks/"+created.Task.ID, nil, nil, 200, &after)
	if after.Task.Status == "completed" {
		t.Fatalf("task should not be marked completed when auto-apply conflicts")
	}
	gotApp, _ := os.ReadFile(filepath.Join(repo, "app.txt"))
	if string(gotApp) != "external conflicting edit\n" {
		t.Fatalf("conflicting file was overwritten: %q", gotApp)
	}
}

func TestAcceptTaskRespectsAutoApplyAndAutoCommitSwitches(t *testing.T) {
	t.Run("auto_apply_off_skips_apply_and_commit", func(t *testing.T) {
		_, _, _, repo, client, created, artifact := setupAcceptanceGitFixture(t)
		var settings domws.Settings
		client.call("GET", "/api/v1/settings", nil, nil, 200, &settings)
		off := false
		client.call("PATCH", "/api/v1/settings", SettingsInput{AutoApplyOnAccept: &off}, map[string]string{"If-Match": fmt.Sprint(settings.Revision)}, 200, &settings)
		if settings.EffectiveAutoApplyOnAccept() || settings.EffectiveAutoCommitOnAccept() {
			t.Fatalf("expected both effective flags false: %+v", settings)
		}

		var record domtask.CompletionRecord
		client.call("POST", "/api/v1/tasks/"+created.Task.ID+"/completions", makePassCompletion(created, artifact), nil, 200, &record)
		if record.AutoDelivery != nil {
			t.Fatalf("expected no auto_delivery when auto_apply is off, got %+v", record.AutoDelivery)
		}
		gotApp, _ := os.ReadFile(filepath.Join(repo, "app.txt"))
		if string(gotApp) != "v1\n" {
			t.Fatalf("repo file changed despite auto_apply=false: %q", gotApp)
		}
	})

	t.Run("auto_apply_on_auto_commit_off_applies_without_committing", func(t *testing.T) {
		_, _, _, repo, client, created, artifact := setupAcceptanceGitFixture(t)
		headBeforeCmd := exec.Command("git", "rev-parse", "HEAD")
		headBeforeCmd.Dir = repo
		headBefore, _ := headBeforeCmd.CombinedOutput()

		var settings domws.Settings
		client.call("GET", "/api/v1/settings", nil, nil, 200, &settings)
		off := false
		client.call("PATCH", "/api/v1/settings", SettingsInput{AutoCommitOnAccept: &off}, map[string]string{"If-Match": fmt.Sprint(settings.Revision)}, 200, &settings)

		var record domtask.CompletionRecord
		client.call("POST", "/api/v1/tasks/"+created.Task.ID+"/completions", makePassCompletion(created, artifact), nil, 200, &record)
		if record.AutoDelivery == nil || record.AutoDelivery.AppliedFiles != 1 || record.AutoDelivery.CommitSHA != "" {
			t.Fatalf("unexpected auto_delivery with auto_commit=false: %+v", record.AutoDelivery)
		}
		gotApp, _ := os.ReadFile(filepath.Join(repo, "app.txt"))
		if string(gotApp) != "v2 from task\n" {
			t.Fatalf("app.txt not applied: %q", gotApp)
		}
		headAfterCmd := exec.Command("git", "rev-parse", "HEAD")
		headAfterCmd.Dir = repo
		headAfter, _ := headAfterCmd.CombinedOutput()
		if strings.TrimSpace(string(headAfter)) != strings.TrimSpace(string(headBefore)) {
			t.Fatalf("git HEAD moved despite auto_commit=false: %s -> %s", headBefore, headAfter)
		}
	})
}
