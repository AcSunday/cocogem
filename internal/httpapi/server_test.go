package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	appengine "github.com/AcSunday/cocogem/internal/app/engine"
	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"

	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/testutil"
)

func TestAuthenticatedWorkspaceToResearch(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "index.html"), []byte("test"), 0600)
	db, err := store.Open(filepath.Join(dir, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithCancel(context.Background())
	engine := &appengine.Engine{Store: db, AllowedModels: []string{"default"}, Runners: map[string]contract.Runner{"": testutil.Loop{Model: testutil.Model{}}}, Web: testutil.Web{}}
	if err := engine.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); engine.Wait() }()
	s, err := New(Config{Host: "local.test", AuthFile: filepath.Join(dir, "auth.json"), WebDir: dir, Models: []string{"default"}, ModelConfigured: true, Model: testutil.Model{}}, db, engine)
	if err != nil {
		t.Fatal(err)
	}
	handler := s.Handler()
	var cookie *http.Cookie
	csrf := ""
	call := func(method, path string, value any, headers map[string]string) *httptest.ResponseRecorder {
		b, _ := json.Marshal(value)
		req := httptest.NewRequest(method, "http://local.test"+path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			req.AddCookie(cookie)
			req.Header.Set("X-CSRF-Token", csrf)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rw := httptest.NewRecorder()
		handler.ServeHTTP(rw, req)
		return rw
	}
	if got := call("GET", "/api/v1/system", nil, nil).Code; got != 401 {
		t.Fatal(got)
	}
	if got := call("GET", "/api/v1/runs/not-visible/learning", nil, nil).Code; got != 401 {
		t.Fatal("unauthenticated trace", got)
	}
	rw := call("POST", "/auth/setup", PasswordInput{Password: "local-test-password"}, nil)
	if rw.Code != 200 {
		t.Fatal(rw.Body.String())
	}
	cookie = rw.Result().Cookies()[0]
	var auth map[string]string
	json.Unmarshal(rw.Body.Bytes(), &auth)
	csrf = auth["csrf_token"]
	if reused := call("POST", "/auth/setup", PasswordInput{Password: "another-test-password"}, nil); reused.Code != 409 {
		t.Fatal("initialized password was overwritten")
	}
	oldCSRF := csrf
	csrf = "incorrect"
	if denied := call("POST", "/api/v1/workspaces", map[string]string{"name": "bad"}, nil); denied.Code != 403 {
		t.Fatal("CSRF bypass")
	}
	csrf = oldCSRF
	validateResponse(t, "/auth/setup", "post", 200, rw.Body.Bytes())
	systemResponse := call("GET", "/api/v1/system", nil, nil)
	validateResponse(t, "/api/v1/system", "get", 200, systemResponse.Body.Bytes())
	if got := call("POST", "/api/v1/workspaces", map[string]string{"name": "x"}, map[string]string{"Origin": "https://evil.example"}).Code; got != 403 {
		t.Fatal("origin bypass", got)
	}
	rw = call("POST", "/api/v1/workspaces", map[string]string{"name": "研究空间"}, nil)
	if rw.Code != 200 {
		t.Fatal(rw.Body.String())
	}
	var ws domws.Workspace
	json.Unmarshal(rw.Body.Bytes(), &ws)
	validateResponse(t, "/api/v1/workspaces", "post", 200, rw.Body.Bytes())
	rw = call("GET", "/api/v1/workspaces/"+ws.ID+"/agents", nil, nil)
	var members struct {
		Items []domws.Agent `json:"items"`
	}
	json.Unmarshal(rw.Body.Bytes(), &members)
	if len(members.Items) != 5 {
		t.Fatal(rw.Body.String())
	}
	a := members.Items
	a[0].DisplayName = "布布"
	rw = call("PATCH", "/api/v1/agents/"+a[0].ID, a[0], map[string]string{"If-Match": "1"})
	if rw.Code != 200 {
		t.Fatal(rw.Body.String())
	}
	if got := call("PATCH", "/api/v1/agents/"+a[0].ID, a[0], map[string]string{"If-Match": "1"}).Code; got != 412 {
		t.Fatal("stale edit accepted", got)
	}
	th := domconv.Thread{Title: "研究", AgentIDs: []string{a[0].ID, a[1].ID, a[2].ID}, CoordinatorID: a[2].ID}
	rw = call("POST", "/api/v1/workspaces/"+ws.ID+"/threads", th, nil)
	if rw.Code != 200 {
		t.Fatal(rw.Body.String())
	}
	json.Unmarshal(rw.Body.Bytes(), &th)
	rw = call("POST", "/api/v1/workspaces/"+ws.ID+"/tasks", tasksvc.CreateTaskInput{ThreadID: th.ID, OwnerMemberID: th.CoordinatorID, Goal: "比较协作方法", AcceptedBy: "user"}, nil)
	if rw.Code != 200 {
		t.Fatal(rw.Body.String())
	}

	in := domexec.RunInput{SourceURLs: testutil.Sources, Message: "比较协作方法"}
	s.config.ModelConfigured = false
	denied := call("POST", "/api/v1/threads/"+th.ID+"/runs", in, map[string]string{"Idempotency-Key": "test-idempotency-key"})
	if denied.Code != 503 || !strings.Contains(denied.Body.String(), "model_unavailable") {
		t.Fatal("missing CLI silently executed a fixture", denied.Body.String())
	}
	s.config.ModelConfigured = true
	rw = call("POST", "/api/v1/threads/"+th.ID+"/runs", in, map[string]string{"Idempotency-Key": "test-idempotency-key"})
	if rw.Code != 202 {
		t.Fatal(rw.Body.String())
	}
	var run domexec.Run
	json.Unmarshal(rw.Body.Bytes(), &run)
	validateResponse(t, "/api/v1/threads/{id}/runs", "post", 202, rw.Body.Bytes())
	replay := call("POST", "/api/v1/threads/"+th.ID+"/runs", in, map[string]string{"Idempotency-Key": "test-idempotency-key"})
	var duplicate domexec.Run
	json.Unmarshal(replay.Body.Bytes(), &duplicate)
	if duplicate.ID != run.ID {
		t.Fatal("duplicate dispatch")
	}
	deadline := time.After(5 * time.Second)
	for {
		wake := db.Changed()
		var settled domexec.Run
		db.Read(ctx, func(tx *store.Tx) error { var err error; settled, err = tx.Run(run.ID); return err })
		if domexec.Terminal(settled.Status) {
			if settled.Status != "succeeded" {
				t.Fatal(settled.Error)
			}
			break
		}
		select {
		case <-deadline:
			t.Fatal("run did not settle")
		case <-wake:
		}
	}
	rw = call("GET", "/api/v1/runs/"+run.ID, nil, nil)
	var runView RunView
	if err := json.Unmarshal(rw.Body.Bytes(), &runView); err != nil {
		t.Fatal(err)
	}
	if rw.Code != 200 || runView.Run.Status != "succeeded" {
		t.Fatalf("HTTP run result = %d %+v", rw.Code, runView.Run)
	}
	tracePath := "/api/v1/runs/" + run.ID + "/learning"
	rw = call("GET", tracePath, nil, nil)
	if rw.Code != 200 || rw.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("trace status", rw.Code, rw.Body.String())
	}
	validateResponse(t, "/api/v1/runs/{id}/learning", "get", 200, rw.Body.Bytes())
	var trace domexec.Trajectory
	if err := json.Unmarshal(rw.Body.Bytes(), &trace); err != nil {
		t.Fatal(err)
	}
	if trace.RunID != run.ID || trace.EvaluationGeneration != 1 || trace.Goal == "" || trace.Usage.Attempts != len(runView.Attempts) || len(trace.Steps) == 0 || trace.Steps[0].Attempts[0].Input == nil {
		t.Fatalf("incomplete trace: %+v", trace)
	}
	rw = call("GET", "/api/v1/tasks/"+run.TaskID, nil, nil)
	var taskView struct {
		Task domtask.Task `json:"task"`
	}
	if err := json.Unmarshal(rw.Body.Bytes(), &taskView); err != nil {
		t.Fatal(err)
	}
	if rw.Code != 200 || taskView.Task.Status != "ready" || taskView.Task.EvaluationStatus != "incomplete" || taskView.Task.CurrentRevision != 1 {
		t.Fatalf("successful HTTP run changed task acceptance or replayed revision: %d %+v", rw.Code, taskView.Task)
	}
	if err := db.Read(ctx, func(tx *store.Tx) error {
		runs, err := tx.Runs(th.ID)
		if err != nil {
			return err
		}
		if len(runs) != 1 {
			t.Fatalf("idempotent replay created runs: %+v", runs)
		}
		account, err := tx.BudgetAccount(run.BudgetAccountID)
		if err != nil {
			return err
		}
		if account.UsedContinuations != 0 || account.ReservedRuns != 0 {
			t.Fatalf("idempotent replay changed the budget: %+v", account)
		}
		attempts, err := tx.Attempts(run.ID)
		if err != nil {
			return err
		}
		if len(attempts) == 0 {
			t.Fatal("host model run persisted no attempts")
		}
		steps, err := tx.Steps(run.ID)
		if err != nil {
			return err
		}
		members := make(map[string]string, len(steps))
		for _, step := range steps {
			members[step.ID] = step.AgentID
		}
		for _, attempt := range attempts {
			if attempt.ExecutionSessionRef == "" {
				t.Fatalf("host model attempt has no disclosure session: %+v", attempt)
			}
			session, err := tx.Session(attempt.ExecutionSessionRef)
			if err != nil {
				return err
			}
			if session.TaskID != run.TaskID || session.MemberID != members[attempt.StepID] || session.Status != "fresh_only" || session.Acknowledgement != "resume_unsupported" || session.NativeSessionID != "" {
				t.Fatalf("host model session is not a fresh isolated attempt: %+v", session)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	rw = call("GET", "/api/v1/runs/"+run.ID+"/events", nil, nil)
	if !strings.Contains(rw.Body.String(), "run_finished") {
		t.Fatal("SSE terminal missing")
	}
	var eventBodies []string
	lastID := ""
	for _, line := range strings.Split(rw.Body.String(), "\n") {
		if strings.HasPrefix(line, "id: ") {
			lastID = strings.TrimPrefix(line, "id: ")
		}
		if strings.HasPrefix(line, "data: ") {
			eventBodies = append(eventBodies, strings.TrimPrefix(line, "data: "))
		}
	}
	if len(eventBodies) == 0 {
		t.Fatal("no persisted event")
	}
	var eventDoc map[string]any
	if err := json.Unmarshal([]byte(eventBodies[len(eventBodies)-1]), &eventDoc); err != nil {
		t.Fatal(err)
	}
	if eventDoc["type"] != "run_finished" || eventDoc["schema_version"] != float64(1) {
		t.Fatal(eventDoc)
	}
	afterTerminal := call("GET", "/api/v1/runs/"+run.ID+"/events", nil, map[string]string{"Last-Event-ID": lastID})
	if afterTerminal.Body.Len() != 0 {
		t.Fatal("terminal event replay ignored cursor")
	}
	rw = call("GET", "/api/v1/threads/"+th.ID+"/artifacts", nil, nil)
	var artifacts struct {
		Items []domconv.Artifact `json:"items"`
	}
	json.Unmarshal(rw.Body.Bytes(), &artifacts)
	if len(artifacts.Items) != 1 {
		t.Fatal(rw.Body.String())
	}
	artifact := artifacts.Items[0]
	rw = call("GET", "/api/v1/artifacts/"+artifact.ID+"/versions/1/export", nil, nil)
	b, _ := io.ReadAll(rw.Result().Body)
	if !strings.Contains(string(b), artifact.Body) || strings.Contains(string(b), "离线演示") {
		t.Fatal("export does not preserve the artifact body")
	}

	// Deleting a conversation removes its run history; deleting the workspace removes the rest.
	rw = call("DELETE", "/api/v1/threads/"+th.ID, nil, nil)
	if rw.Code != 200 {
		t.Fatal(rw.Body.String())
	}
	validateResponse(t, "/api/v1/threads/{id}", "delete", 200, rw.Body.Bytes())
	if got := call("GET", "/api/v1/threads/"+th.ID, nil, nil).Code; got != 404 {
		t.Fatal("deleted thread still readable", got)
	}
	if got := call("GET", "/api/v1/artifacts/"+artifact.ID+"/versions/1/export", nil, nil).Code; got != 404 {
		t.Fatal("deleted thread kept its artifact", got)
	}
	if got := call("GET", "/api/v1/runs/"+run.ID, nil, nil).Code; got != 404 {
		t.Fatal("deleted thread kept its run", got)
	}
	if got := call("GET", tracePath, nil, nil).Code; got != 404 {
		t.Fatal("deleted thread trace", got)
	}
	if got := call("DELETE", "/api/v1/threads/"+th.ID, nil, nil).Code; got != 404 {
		t.Fatal("repeated delete", got)
	}
	rw = call("DELETE", "/api/v1/workspaces/"+ws.ID, nil, nil)
	if rw.Code != 200 {
		t.Fatal(rw.Body.String())
	}
	var spaces struct {
		Items []domws.Workspace `json:"items"`
	}
	json.Unmarshal(call("GET", "/api/v1/workspaces", nil, nil).Body.Bytes(), &spaces)
	if len(spaces.Items) != 0 {
		t.Fatal("workspace survived deletion")
	}
}

func TestDeleteRefusesActiveRun(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ws := domws.Workspace{ID: domid.NewID(), Name: "x", Revision: 1}
	th := domconv.Thread{ID: domid.NewID(), WorkspaceID: ws.ID, Revision: 1, UpdatedAt: domid.Now()}
	run := domexec.Run{ID: domid.NewID(), WorkspaceID: ws.ID, ThreadID: th.ID, Status: "running", CreatedAt: domid.Now()}
	if err := db.Write(context.Background(), func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(ws); err != nil {
			return err
		}
		if err := tx.SaveThread(th); err != nil {
			return err
		}
		return tx.InsertRun(run, "key", "hash")
	}); err != nil {
		t.Fatal(err)
	}
	s := &Server{store: db, tasks: tasksvc.New(db, nil)}
	for _, path := range []string{"/api/v1/threads/" + th.ID, "/api/v1/workspaces/" + ws.ID} {
		req := httptest.NewRequest("DELETE", path, nil)
		rw := httptest.NewRecorder()
		mux := http.NewServeMux()
		mux.HandleFunc("DELETE /api/v1/threads/{id}", s.deleteThread)
		mux.HandleFunc("DELETE /api/v1/workspaces/{id}", s.deleteWorkspace)
		mux.ServeHTTP(rw, req)
		if rw.Code != 409 {
			t.Fatal(path, rw.Code, rw.Body.String())
		}
	}
}

func TestPaginationUsesOpaqueBoundedCursor(t *testing.T) {
	r := httptest.NewRequest("GET", "http://local.test/?limit=2", nil)
	page, err := paginate(r, []int{1, 2, 3})
	if err != nil {
		t.Fatal(err)
	}
	cursor := page["next_cursor"].(string)
	if cursor == "2" || cursor == "" {
		t.Fatal("cursor not opaque")
	}
	r.URL.RawQuery = "limit=2&cursor=" + url.QueryEscape(cursor)
	next, err := paginate(r, []int{1, 2, 3})
	if err != nil || len(next["items"].([]int)) != 1 || next["next_cursor"] != "" {
		t.Fatal(next, err)
	}
	r.URL.RawQuery = "limit=999"
	if _, err := paginate(r, []int{}); err == nil {
		t.Fatal("unbounded limit accepted")
	}
}

func TestExecutorCapabilitiesFailClosed(t *testing.T) {
	s := &Server{config: Config{Executors: []ExecutorInfo{
		{ID: "claude", Installed: true, Supported: true},
		{ID: "codex", Installed: true, Supported: false, Reason: "restricted adapter unavailable"},
		{ID: "pi", Installed: false},
	}}}
	for _, tc := range []struct {
		name     string
		executor string
		wantErr  bool
	}{
		{"supported", "claude", false},
		{"missing explicit migration", "", true},
		{"unknown", "invented", true},
		{"unsupported", "codex", true},
		{"not installed", "pi", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := s.validateExecutor(tc.executor); (err != nil) != tc.wantErr {
				t.Fatalf("error=%v wantErr=%v", err, tc.wantErr)
			}
		})
	}
}

func TestExecutorDiscoveryRefreshesCompatibility(t *testing.T) {
	calls := 0
	s := &Server{config: Config{Discover: func(context.Context) []ExecutorInfo {
		calls++
		return []ExecutorInfo{{ID: "claude", Installed: true, Supported: calls > 1, Version: "2.1.310", Adapter: "claude-stream-json", Isolation: "enforced", Protocol: "runtime"}}
	}}}
	first := s.refreshExecutors(t.Context())
	if len(first) != 1 || first[0].Supported {
		t.Fatalf("unexpected first discovery: %+v", first)
	}
	second := s.refreshExecutors(t.Context())
	if !second[0].Supported || calls != 2 {
		t.Fatalf("compatibility was not rechecked: %+v calls=%d", second, calls)
	}
	if err := s.validateExecutor("claude"); err != nil {
		t.Fatalf("refreshed executor rejected: %v", err)
	}
}

func TestVerificationIsInvalidatedWhenProgramChanges(t *testing.T) {
	verified := map[string]string{"claude:default": "2026-10-26T00:00:00Z", "codex:default": "2026-10-26T00:00:00Z"}
	programs := map[string]string{
		"claude:default": executorSignature(ExecutorInfo{ID: "claude", Version: "2.1.310", Adapter: "claude-stream-json", Isolation: "enforced", Identity: "old"}),
		"codex:default":  executorSignature(ExecutorInfo{ID: "codex", Version: "0.164.0", Adapter: "codex-exec-json", Isolation: "enforced", Identity: "same"}),
	}
	executors := []ExecutorInfo{
		{ID: "claude", Version: "2.1.310", Adapter: "claude-stream-json", Isolation: "enforced", Identity: "new"},
		{ID: "codex", Version: "0.164.0", Adapter: "codex-exec-json", Isolation: "enforced", Identity: "same"},
	}
	filterVerifications(verified, programs, executors)
	if _, ok := verified["claude:default"]; ok {
		t.Fatal("stale program verification survived")
	}
	if _, ok := verified["codex:default"]; !ok {
		t.Fatal("unchanged program verification was dropped")
	}
}
