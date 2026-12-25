package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	appengine "github.com/AcSunday/cocogem/internal/app/engine"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	"github.com/AcSunday/cocogem/internal/httpapi/dto"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/testutil"
)

func TestNotificationsAndThreadUnreadHTTP(t *testing.T) {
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
	eng := &appengine.Engine{
		Store:         db,
		AllowedModels: []string{"default"},
		Runners:       map[string]contract.Runner{"": testutil.Loop{Model: testutil.Model{}}},
		Web:           testutil.Web{},
	}
	if err := eng.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); eng.Wait() }()
	s, err := New(Config{
		Host:            "local.test",
		AuthFile:        filepath.Join(dir, "auth.json"),
		WebDir:          dir,
		Models:          []string{"default"},
		ModelConfigured: true,
		Model:           testutil.Model{},
	}, db, eng)
	if err != nil {
		t.Fatal(err)
	}
	handler := s.Handler()
	var cookie *http.Cookie
	csrf := ""
	call := func(method, path string, value any) *httptest.ResponseRecorder {
		var body *bytes.Reader
		if value != nil {
			b, _ := json.Marshal(value)
			body = bytes.NewReader(b)
		} else {
			body = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, "http://local.test"+path, body)
		req.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			req.AddCookie(cookie)
			req.Header.Set("X-CSRF-Token", csrf)
		}
		rw := httptest.NewRecorder()
		handler.ServeHTTP(rw, req)
		return rw
	}

	setup := call("POST", "/auth/setup", map[string]string{"password": "correct-horse-battery"})
	if setup.Code != 200 {
		t.Fatalf("setup failed: %d %s", setup.Code, setup.Body.String())
	}
	cookie = setup.Result().Cookies()[0]
	var session dto.SessionReply
	if err := json.Unmarshal(setup.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	csrf = session.CSRFToken

	// Create workspace and thread.
	wsResp := call("POST", "/api/v1/workspaces", dto.WorkspaceInput{Name: "prism"})
	if wsResp.Code != 200 {
		t.Fatalf("create workspace failed: %d %s", wsResp.Code, wsResp.Body.String())
	}
	var ws dto.Workspace
	if err := json.Unmarshal(wsResp.Body.Bytes(), &ws); err != nil {
		t.Fatal(err)
	}
	thResp := call("POST", "/api/v1/workspaces/"+ws.ID+"/threads", domconv.Thread{Title: "alpha"})
	if thResp.Code != 200 {
		t.Fatalf("create thread failed: %d %s", thResp.Code, thResp.Body.String())
	}
	var th domconv.Thread
	if err := json.Unmarshal(thResp.Body.Bytes(), &th); err != nil {
		t.Fatal(err)
	}
	origRev := th.Revision
	origUpdated := th.UpdatedAt

	// Toggle unread without bumping revision or updated_at.
	unreadResp := call("PUT", "/api/v1/threads/"+th.ID+"/unread", dto.ThreadUnreadInput{Unread: true})
	if unreadResp.Code != 200 {
		t.Fatalf("set unread failed: %d %s", unreadResp.Code, unreadResp.Body.String())
	}
	var updated dto.Thread
	if err := json.Unmarshal(unreadResp.Body.Bytes(), &updated); err != nil {
		t.Fatal(err)
	}
	if !updated.Unread || updated.Revision != origRev || updated.UpdatedAt != origUpdated {
		t.Fatalf("unexpected unread update: %+v (orig rev=%d updated=%s)", updated, origRev, origUpdated)
	}

	// Notifications CRUD.
	createResp := call("POST", "/api/v1/notifications", dto.NotificationInput{
		Kind:        "cat",
		Title:       "奶牛猫摇了摇尾巴",
		Detail:      "在总览被轻抚",
		Source:      "研发室",
		WorkspaceID: ws.ID,
	})
	if createResp.Code != 200 {
		t.Fatalf("create notification failed: %d %s", createResp.Code, createResp.Body.String())
	}
	var created dto.Notification
	if err := json.Unmarshal(createResp.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.ID == "" || created.Read || created.Kind != "cat" {
		t.Fatalf("unexpected notification: %+v", created)
	}

	listResp := call("GET", "/api/v1/notifications?limit=20", nil)
	if listResp.Code != 200 {
		t.Fatalf("list notifications failed: %d %s", listResp.Code, listResp.Body.String())
	}
	var list dto.NotificationList
	if err := json.Unmarshal(listResp.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 1 || list.UnreadCount != 1 {
		t.Fatalf("unexpected notification list: %+v", list)
	}

	readResp := call("POST", "/api/v1/notifications/"+created.ID+"/read", map[string]any{})
	if readResp.Code != 200 {
		t.Fatalf("mark read failed: %d %s", readResp.Code, readResp.Body.String())
	}

	readAllResp := call("POST", "/api/v1/notifications/read-all", map[string]any{})
	if readAllResp.Code != 200 {
		t.Fatalf("mark all read failed: %d %s", readAllResp.Code, readAllResp.Body.String())
	}

	clearResp := call("DELETE", "/api/v1/notifications", nil)
	if clearResp.Code != 200 {
		t.Fatalf("clear notifications failed: %d %s", clearResp.Code, clearResp.Body.String())
	}
	listAfter := call("GET", "/api/v1/notifications", nil)
	if err := json.Unmarshal(listAfter.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 0 || list.UnreadCount != 0 {
		t.Fatalf("expected empty inbox after clear: %+v", list)
	}
}
