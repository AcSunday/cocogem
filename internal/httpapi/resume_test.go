package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	appengine "github.com/AcSunday/cocogem/internal/app/engine"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	"github.com/AcSunday/cocogem/internal/proc"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/testutil"
)

func TestRunViewAttemptsAndExplicitResume(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(dir, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithCancel(context.Background())
	engine := &appengine.Engine{Store: db, AllowedModels: []string{"default"}, Runners: map[string]contract.Runner{"": testutil.Loop{Model: testutil.Model{}}}, Web: testutil.Web{}}
	if err := engine.Start(ctx); err != nil {
		cancel()
		t.Fatal(err)
	}
	defer func() { cancel(); engine.Wait() }()
	server, err := New(Config{Host: "local.test", AuthFile: filepath.Join(dir, "auth.json"), WebDir: dir, Models: []string{"default"}, ModelConfigured: true, Model: testutil.Model{}}, db, engine)
	if err != nil {
		t.Fatal(err)
	}
	handler := server.Handler()
	var cookie *http.Cookie
	csrf := ""
	call := func(method, path string, value any) *httptest.ResponseRecorder {
		b, _ := json.Marshal(value)
		req := httptest.NewRequest(method, "http://local.test"+path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			req.AddCookie(cookie)
			req.Header.Set("X-CSRF-Token", csrf)
		}
		rw := httptest.NewRecorder()
		handler.ServeHTTP(rw, req)
		return rw
	}
	rw := call("POST", "/auth/setup", PasswordInput{Password: "local-test-password"})
	if rw.Code != 200 {
		t.Fatal(rw.Body.String())
	}
	cookie = rw.Result().Cookies()[0]
	var auth map[string]string
	json.Unmarshal(rw.Body.Bytes(), &auth)
	csrf = auth["csrf_token"]
	rw = call("POST", "/api/v1/workspaces", map[string]string{"name": "恢复空间"})
	var ws domws.Workspace
	json.Unmarshal(rw.Body.Bytes(), &ws)
	rw = call("GET", "/api/v1/workspaces/"+ws.ID+"/agents", nil)
	var members struct{ Items []domws.Agent }
	json.Unmarshal(rw.Body.Bytes(), &members)
	agent := members.Items[0]
	thread := domconv.Thread{Title: "恢复会话", AgentIDs: []string{agent.ID}, CoordinatorID: agent.ID}
	rw = call("POST", "/api/v1/workspaces/"+ws.ID+"/threads", thread)
	if rw.Code != 200 {
		t.Fatal(rw.Body.String())
	}
	json.Unmarshal(rw.Body.Bytes(), &thread)

	run := domexec.Run{ID: domid.NewID(), WorkspaceID: ws.ID, Workspace: ws, ThreadID: thread.ID, Status: "interrupted", CreatedAt: domid.Now(), FinishedAt: domid.Now(), Agents: []domws.Agent{agent}, CoordinatorID: agent.ID, Input: domexec.RunInput{Message: "继续给定任务", Targets: []string{agent.ID}, ResearchScope: "given_sources"}}
	step := domexec.Step{ID: domid.NewID(), RunID: run.ID, AgentID: agent.ID, AgentName: agent.DisplayName, Role: "responder", Instruction: "Answer the task", Status: "interrupted", Error: "capability_blocked: claude: missing --restricted"}
	attempt := domexec.Attempt{ID: domid.NewID(), RunID: run.ID, StepID: step.ID, Number: 1, Status: "blocked", Reason: "initial", Error: step.Error, StartedAt: domid.Now(), FinishedAt: domid.Now()}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.InsertRun(run, domid.NewID(), "resume"); err != nil {
			return err
		}
		if err := tx.SaveStep(step); err != nil {
			return err
		}
		if err := tx.SaveAttempt(attempt); err != nil {
			return err
		}
		return tx.SaveMessage(domconv.Message{ID: domid.NewID(), ThreadID: thread.ID, RunID: run.ID, Role: "user", Content: run.Input.Message, Status: "completed", CreatedAt: domid.Now()})
	}); err != nil {
		t.Fatal(err)
	}

	rw = call("GET", "/api/v1/runs/"+run.ID, nil)
	if rw.Code != 200 {
		t.Fatal(rw.Body.String())
	}
	var view RunView
	if err := json.Unmarshal(rw.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if len(view.Attempts) != 1 || view.Attempts[0].Status != "blocked" {
		t.Fatalf("attempts missing from run view: %+v", view)
	}
	validateResponse(t, "/api/v1/runs/{id}", "get", 200, rw.Body.Bytes())

	resumeReply := call("POST", "/api/v1/runs/"+run.ID+"/resume", map[string]any{})
	if resumeReply.Code != 202 {
		t.Fatalf("resume status=%d body=%s", resumeReply.Code, resumeReply.Body.String())
	}
	validateResponse(t, "/api/v1/runs/{id}/resume", "post", 202, resumeReply.Body.Bytes())
	var final domexec.Run
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		rw = call("GET", "/api/v1/runs/"+run.ID, nil)
		if err := json.Unmarshal(rw.Body.Bytes(), &view); err != nil {
			t.Fatal(err)
		}
		if domexec.Terminal(view.Run.Status) {
			final = view.Run
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if final.Status != "succeeded" || final.RecoveryCount != 1 {
		t.Fatalf("resume did not continue: %+v", final)
	}
	if len(view.Attempts) < 2 {
		t.Fatalf("resume did not create a new attempt: %+v", view.Attempts)
	}
}

func TestResumeRejectsCanceledRun(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(dir, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithCancel(context.Background())
	engine := &appengine.Engine{Store: db, AllowedModels: []string{"default"}, Runners: map[string]contract.Runner{"": testutil.Loop{Model: testutil.Model{}}}}
	if err := engine.Start(ctx); err != nil {
		cancel()
		t.Fatal(err)
	}
	defer func() { cancel(); engine.Wait() }()
	server, err := New(Config{Host: "local.test", AuthFile: filepath.Join(dir, "auth.json"), WebDir: dir, Models: []string{"default"}, ModelConfigured: true, Model: testutil.Model{}}, db, engine)
	if err != nil {
		t.Fatal(err)
	}
	handler := server.Handler()
	var cookie *http.Cookie
	csrf := ""
	call := func(method, path string, value any) *httptest.ResponseRecorder {
		b, _ := json.Marshal(value)
		req := httptest.NewRequest(method, "http://local.test"+path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			req.AddCookie(cookie)
			req.Header.Set("X-CSRF-Token", csrf)
		}
		rw := httptest.NewRecorder()
		handler.ServeHTTP(rw, req)
		return rw
	}
	rw := call("POST", "/auth/setup", PasswordInput{Password: "local-test-password"})
	cookie = rw.Result().Cookies()[0]
	var auth map[string]string
	json.Unmarshal(rw.Body.Bytes(), &auth)
	csrf = auth["csrf_token"]
	rw = call("POST", "/api/v1/workspaces", map[string]string{"name": "取消空间"})
	var ws domws.Workspace
	json.Unmarshal(rw.Body.Bytes(), &ws)
	rw = call("GET", "/api/v1/workspaces/"+ws.ID+"/agents", nil)
	var members struct{ Items []domws.Agent }
	json.Unmarshal(rw.Body.Bytes(), &members)
	agent := members.Items[0]
	thread := domconv.Thread{Title: "取消会话", AgentIDs: []string{agent.ID}, CoordinatorID: agent.ID}
	rw = call("POST", "/api/v1/workspaces/"+ws.ID+"/threads", thread)
	json.Unmarshal(rw.Body.Bytes(), &thread)
	run := domexec.Run{ID: domid.NewID(), WorkspaceID: ws.ID, Workspace: ws, ThreadID: thread.ID, Status: "canceled", CreatedAt: domid.Now(), FinishedAt: domid.Now(), Agents: []domws.Agent{agent}, Input: domexec.RunInput{Message: "停止", Targets: []string{agent.ID}}}
	if err := db.Write(t.Context(), func(tx *store.Tx) error { return tx.InsertRun(run, domid.NewID(), "canceled") }); err != nil {
		t.Fatal(err)
	}
	if got := call("POST", "/api/v1/runs/"+run.ID+"/resume", map[string]any{}); got.Code != 409 {
		t.Fatalf("canceled run resumed: %d %s", got.Code, got.Body.String())
	}
}

func TestDeleteRefusesAliveOwnedProcess(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(dir, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithCancel(context.Background())
	engine := &appengine.Engine{Store: db, AllowedModels: []string{"default"}, Runners: map[string]contract.Runner{"": testutil.Loop{Model: testutil.Model{}}}}
	if err := engine.Start(ctx); err != nil {
		cancel()
		t.Fatal(err)
	}
	defer func() { cancel(); engine.Wait() }()
	server, err := New(Config{Host: "local.test", AuthFile: filepath.Join(dir, "auth.json"), WebDir: dir, Models: []string{"default"}, ModelConfigured: true, Model: testutil.Model{}}, db, engine)
	if err != nil {
		t.Fatal(err)
	}
	handler := server.Handler()
	var cookie *http.Cookie
	csrf := ""
	call := func(method, path string, value any) *httptest.ResponseRecorder {
		b, _ := json.Marshal(value)
		req := httptest.NewRequest(method, "http://local.test"+path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			req.AddCookie(cookie)
			req.Header.Set("X-CSRF-Token", csrf)
		}
		rw := httptest.NewRecorder()
		handler.ServeHTTP(rw, req)
		return rw
	}
	rw := call("POST", "/auth/setup", PasswordInput{Password: "local-test-password"})
	cookie = rw.Result().Cookies()[0]
	var auth map[string]string
	json.Unmarshal(rw.Body.Bytes(), &auth)
	csrf = auth["csrf_token"]
	rw = call("POST", "/api/v1/workspaces", map[string]string{"name": "进程空间"})
	var ws domws.Workspace
	json.Unmarshal(rw.Body.Bytes(), &ws)
	rw = call("GET", "/api/v1/workspaces/"+ws.ID+"/agents", nil)
	var members struct{ Items []domws.Agent }
	json.Unmarshal(rw.Body.Bytes(), &members)
	agent := members.Items[0]
	thread := domconv.Thread{Title: "进程会话", AgentIDs: []string{agent.ID}, CoordinatorID: agent.ID}
	rw = call("POST", "/api/v1/workspaces/"+ws.ID+"/threads", thread)
	json.Unmarshal(rw.Body.Bytes(), &thread)
	self, err := proc.Inspect(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	run := domexec.Run{ID: domid.NewID(), WorkspaceID: ws.ID, Workspace: ws, ThreadID: thread.ID, Status: "interrupted", CreatedAt: domid.Now(), FinishedAt: domid.Now(), Agents: []domws.Agent{agent}, Input: domexec.RunInput{Message: "pending", Targets: []string{agent.ID}}}
	step := domexec.Step{ID: domid.NewID(), RunID: run.ID, AgentID: agent.ID, AgentName: agent.DisplayName, Role: "responder", Status: "interrupted", Instruction: "pending"}
	attempt := domexec.Attempt{ID: domid.NewID(), RunID: run.ID, StepID: step.ID, Number: 1, Status: "uncertain", StartedAt: domid.Now(), Process: &domexec.ProcessRef{PID: self.PID, PGID: self.PGID, Start: self.Start}}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.InsertRun(run, domid.NewID(), "owned"); err != nil {
			return err
		}
		if err := tx.SaveStep(step); err != nil {
			return err
		}
		return tx.SaveAttempt(attempt)
	}); err != nil {
		t.Fatal(err)
	}
	if got := call("DELETE", "/api/v1/threads/"+thread.ID, map[string]any{}); got.Code != 409 {
		t.Fatalf("live ownership deleted: %d %s", got.Code, got.Body.String())
	}
	attempt.Process = &domexec.ProcessRef{PID: 999999, PGID: 999999, Start: "Mon Jan  1 00:00:00 2001"}
	if err := db.Write(t.Context(), func(tx *store.Tx) error { return tx.SaveAttempt(attempt) }); err != nil {
		t.Fatal(err)
	}
	if got := call("DELETE", "/api/v1/threads/"+thread.ID, map[string]any{}); got.Code != 200 {
		t.Fatalf("dead ownership blocked deletion: %d %s", got.Code, got.Body.String())
	}
}

type blockingAdapter struct {
	entered chan struct{}
	release chan struct{}
}

func (b blockingAdapter) Check(ctx context.Context, executor string) (contract.AdapterInfo, error) {
	close(b.entered)
	select {
	case <-b.release:
	case <-ctx.Done():
		return contract.AdapterInfo{}, ctx.Err()
	}
	return contract.AdapterInfo{ID: executor, Installed: true, Supported: true}, nil
}

// A soft delete committed after the resume visibility guard must not be
// overwritten by the queued resume.
func TestHTTPResumeRaceWithSoftDelete(t *testing.T) {
	s, db, cookie, csrf := pagingServer(t, appengine.DefaultLimits())
	blocker := blockingAdapter{entered: make(chan struct{}), release: make(chan struct{})}
	s.engine.Runners = map[string]contract.Runner{"claude": testutil.Loop{Model: testutil.Model{}}}
	s.engine.Adapters = blocker
	ws := domws.Workspace{ID: domid.NewID(), Name: "race", Revision: 1}
	member := domws.Agent{ID: domid.NewID(), WorkspaceID: ws.ID, DisplayName: "review", Handle: "review", Executor: "claude", Model: "default", Revision: 1}
	thread := domconv.Thread{ID: domid.NewID(), WorkspaceID: ws.ID, Title: "race", Revision: 1, UpdatedAt: domid.Now(), AgentIDs: []string{member.ID}, CoordinatorID: member.ID}
	policy := domexec.ExecutionPolicy{}
	run := domexec.Run{ID: domid.NewID(), WorkspaceID: ws.ID, Workspace: ws, ThreadID: thread.ID, Status: "interrupted", CreatedAt: domid.Now(), FinishedAt: domid.Now(), Agents: []domws.Agent{member}, CoordinatorID: member.ID, ExecutionPolicy: &policy, Input: domexec.RunInput{Message: "retry", ResearchScope: "given_sources", Targets: []string{member.ID}}}
	step := domexec.Step{ID: domid.NewID(), RunID: run.ID, AgentID: member.ID, Role: "responder", Status: "interrupted", Instruction: "reply"}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(ws); err != nil {
			return err
		}
		if err := tx.SaveAgent(member); err != nil {
			return err
		}
		if err := tx.SaveThread(thread); err != nil {
			return err
		}
		if err := tx.InsertRun(run, domid.NewID(), "race"); err != nil {
			return err
		}
		return tx.SaveStep(step)
	}); err != nil {
		t.Fatal(err)
	}
	reply := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		reply <- apiCall(s, "POST", "/api/v1/runs/"+run.ID+"/resume", map[string]any{}, cookie, csrf, nil)
	}()
	select {
	case <-blocker.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("resume never reached adapter check after visibility guard")
	}
	deleted := apiCall(s, "DELETE", "/api/v1/threads/"+thread.ID, nil, cookie, csrf, map[string]string{"If-Match": "1"})
	if deleted.Code != 200 {
		close(blocker.release)
		t.Fatalf("soft-delete failed: %d %s", deleted.Code, deleted.Body.String())
	}
	close(blocker.release)
	var resumed *httptest.ResponseRecorder
	select {
	case resumed = <-reply:
	case <-time.After(3 * time.Second):
		t.Fatal("resume did not complete")
	}
	var stored domexec.Run
	if err := db.Read(t.Context(), func(tx *store.Tx) error { var err error; stored, err = tx.Run(run.ID); return err }); err != nil {
		t.Fatal(err)
	}
	if resumed.Code == 202 || stored.Status == "queued" {
		t.Fatalf("soft-delete committed before resume write, but HTTP resume returned %d and run status=%q: %s", resumed.Code, stored.Status, resumed.Body.String())
	}
}
