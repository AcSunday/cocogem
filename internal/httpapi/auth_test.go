package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const testPassword = "a local test passphrase"

func authServer(t *testing.T, file string) *Server {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	server, err := New(Config{Host: "local.test", WebDir: dir, AuthFile: file}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return server
}

func authCall(server *Server, method, path string, value any, cookie *http.Cookie, csrf string) *httptest.ResponseRecorder {
	body, _ := json.Marshal(value)
	request := httptest.NewRequest(method, "http://local.test"+path, bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-CSRF-Token", csrf)
	if cookie != nil {
		request.AddCookie(cookie)
	}
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	return response
}

func TestPasswordLifecycleAndRestart(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "auth.json")
	server := authServer(t, file)
	status := authCall(server, "GET", "/auth/status", nil, nil, "")
	if !strings.Contains(status.Body.String(), `"initialized":false`) {
		t.Fatal(status.Body.String())
	}
	validateResponse(t, "/auth/status", "get", 200, status.Body.Bytes())
	for _, path := range []string{"/api/v1/system", "/api/v1/workspaces", "/api/v1/runs/private/events", "/api/v1/artifacts/private/versions/1/export"} {
		if got := authCall(server, "GET", path, nil, nil, ""); got.Code != 401 {
			t.Fatalf("%s is public: %d", path, got.Code)
		}
	}
	if got := authCall(server, "POST", "/auth/login", PasswordInput{Password: testPassword}, nil, ""); got.Code != 409 {
		t.Fatal("login before initialization", got.Body.String())
	}
	response := authCall(server, "POST", "/auth/setup", PasswordInput{Password: testPassword}, nil, "")
	if response.Code != 200 {
		t.Fatal(response.Body.String())
	}
	validateResponse(t, "/auth/setup", "post", 200, response.Body.Bytes())
	cookie := response.Result().Cookies()[0]
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.MaxAge != 86400 {
		t.Fatal("unsafe session cookie", cookie)
	}
	var session SessionReply
	json.Unmarshal(response.Body.Bytes(), &session)
	before, err := os.ReadFile(file)
	if err != nil || bytes.Contains(before, []byte(testPassword)) || bytes.Contains(response.Body.Bytes(), []byte("hash")) {
		t.Fatal("password persistence or disclosure", err)
	}
	info, err := os.Stat(file)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("password file permissions", err)
	}
	if got := authCall(server, "POST", "/auth/setup", PasswordInput{Password: "different passphrase"}, nil, ""); got.Code != 409 {
		t.Fatal("password was overwritten", got.Body.String())
	}
	after, _ := os.ReadFile(file)
	if !bytes.Equal(before, after) {
		t.Fatal("setup rewrote the password")
	}
	if got := authCall(server, "POST", "/api/v1/auth/logout", map[string]any{}, cookie, "bad"); got.Code != 403 {
		t.Fatal("logout bypassed CSRF", got.Code)
	}
	if got := authCall(server, "POST", "/api/v1/auth/logout", map[string]any{}, cookie, session.CSRFToken); got.Code != 200 || got.Result().Cookies()[0].MaxAge != -1 {
		t.Fatal("logout failed", got.Body.String())
	}
	if got := authCall(server, "GET", "/api/v1/system", nil, cookie, ""); got.Code != 401 {
		t.Fatal("logged out session still works")
	}
	server = authServer(t, file)
	if got := authCall(server, "GET", "/auth/status", nil, nil, ""); !strings.Contains(got.Body.String(), `"initialized":true`) {
		t.Fatal("restart forgot password")
	}
	if got := authCall(server, "POST", "/auth/login", PasswordInput{Password: "incorrect passphrase"}, nil, ""); got.Code != 401 {
		t.Fatal("wrong password accepted")
	}
	response = authCall(server, "POST", "/auth/login", PasswordInput{Password: testPassword}, nil, "")
	if response.Code != 200 || response.Result().Cookies()[0].Value == cookie.Value {
		t.Fatal("restart login failed or session was not rotated", response.Body.String())
	}
	validateResponse(t, "/auth/login", "post", 200, response.Body.Bytes())
	cookie = response.Result().Cookies()[0]
	server.auth.mu.Lock()
	key := sessionKey(cookie.Value)
	entry := server.auth.sessions[key]
	entry.expires = time.Now().Add(-time.Second)
	server.auth.sessions[key] = entry
	server.auth.mu.Unlock()
	if got := authCall(server, "GET", "/api/v1/system", nil, cookie, ""); got.Code != 401 {
		t.Fatal("expired session accepted")
	}
}

func TestPasswordValidationAndRequestBoundaries(t *testing.T) {
	t.Parallel()
	server := authServer(t, filepath.Join(t.TempDir(), "auth.json"))
	for _, password := range []string{"", "short", strings.Repeat("a", 129)} {
		if got := authCall(server, "POST", "/auth/setup", PasswordInput{Password: password}, nil, ""); got.Code != 400 {
			t.Fatal("invalid password accepted", got.Code)
		}
	}
	for _, header := range []string{"Origin", "Host", "Content-Type"} {
		request := httptest.NewRequest("POST", "http://local.test/auth/setup", strings.NewReader(`{"password":"a safe test passphrase"}`))
		request.Header.Set("Content-Type", "application/json")
		if header == "Host" {
			request.Host = "evil.example"
		} else {
			request.Header.Set(header, "https://evil.example")
		}
		response := httptest.NewRecorder()
		server.Handler().ServeHTTP(response, request)
		if response.Code != 403 && response.Code != 415 {
			t.Fatalf("%s bypass: %d", header, response.Code)
		}
	}
	if got := authCall(server, "POST", "/auth/setup", map[string]string{"password": testPassword, "admin": "true"}, nil, ""); got.Code != 400 {
		t.Fatal("unknown field accepted")
	}
	if got := authCall(server, "POST", "/bootstrap", map[string]string{"token": "legacy"}, nil, ""); got.Code == 200 {
		t.Fatal("old bootstrap endpoint accepted")
	}
}

func TestPasswordConcurrentSetupAndRateLimit(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "auth.json")
	servers := []*Server{authServer(t, file), authServer(t, file)}
	var group sync.WaitGroup
	codes := make([]int, 2)
	for i, server := range servers {
		group.Go(func() {
			codes[i] = authCall(server, "POST", "/auth/setup", PasswordInput{Password: testPassword}, nil, "").Code
		})
	}
	group.Wait()
	if !(codes[0] == 200 && codes[1] == 409 || codes[1] == 200 && codes[0] == 409) {
		t.Fatal("setup was not exclusive", codes)
	}
	server := authServer(t, file)
	for range 5 {
		if got := authCall(server, "POST", "/auth/login", PasswordInput{Password: "wrong password phrase"}, nil, ""); got.Code != 401 {
			t.Fatal(got.Body.String())
		}
	}
	if got := authCall(server, "POST", "/auth/login", PasswordInput{Password: testPassword}, nil, ""); got.Code != 429 || got.Header().Get("Retry-After") == "" {
		t.Fatal("missing brute-force limit", got.Body.String())
	}
	server.auth.mu.Lock()
	server.auth.blockedUntil = time.Now().Add(-time.Second)
	server.auth.mu.Unlock()
	if got := authCall(server, "POST", "/auth/login", PasswordInput{Password: testPassword}, nil, ""); got.Code != 200 {
		t.Fatal("cooldown never recovered", got.Body.String())
	}
}

func TestPasswordPersistenceFailsClosed(t *testing.T) {
	t.Parallel()
	for _, contents := range []string{"", `{}`, `{"version":2}`, "broken"} {
		file := filepath.Join(t.TempDir(), "auth.json")
		os.WriteFile(file, []byte(contents), 0600)
		if _, err := newAuthentication(file); err == nil {
			t.Fatal("corrupt file enabled setup", contents)
		}
	}
	if _, err := newAuthentication(""); err == nil {
		t.Fatal("missing path accepted")
	}
	server := authServer(t, filepath.Join(t.TempDir(), "missing", "auth.json"))
	if got := authCall(server, "POST", "/auth/setup", PasswordInput{Password: testPassword}, nil, ""); got.Code != 500 || len(got.Result().Cookies()) != 0 {
		t.Fatal("failed save established a session", got.Body.String())
	}
	if server.auth.password != nil {
		t.Fatal("failed save initialized authentication")
	}
}

type revokingWriter struct {
	*httptest.ResponseRecorder
	revoke func()
}

func (rw *revokingWriter) Flush() {
	rw.ResponseRecorder.Flush()
	if rw.revoke != nil {
		revoke := rw.revoke
		rw.revoke = nil
		revoke()
	}
}

func TestEventStreamStopsAfterSessionRevocation(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ws := domws.Workspace{ID: domid.NewID(), Name: "private", Revision: 1}
	thread := domconv.Thread{ID: domid.NewID(), WorkspaceID: ws.ID, Revision: 1, UpdatedAt: domid.Now()}
	run := domexec.Run{ID: domid.NewID(), WorkspaceID: ws.ID, ThreadID: thread.ID, Status: "running", CreatedAt: domid.Now()}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(ws); err != nil {
			return err
		}
		if err := tx.SaveThread(thread); err != nil {
			return err
		}
		return tx.InsertRun(run, "key", "hash")
	}); err != nil {
		t.Fatal(err)
	}
	server := authServer(t, filepath.Join(dir, "auth.json"))
	server.store = db
	response := authCall(server, "POST", "/auth/setup", PasswordInput{Password: testPassword}, nil, "")
	if response.Code != 200 {
		t.Fatal(response.Body.String())
	}
	cookie := response.Result().Cookies()[0]
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	request := httptest.NewRequest("GET", "http://local.test/api/v1/runs/"+run.ID+"/events", nil).WithContext(ctx)
	request.AddCookie(cookie)
	writer := &revokingWriter{ResponseRecorder: httptest.NewRecorder(), revoke: func() {
		server.auth.mu.Lock()
		delete(server.auth.sessions, sessionKey(cookie.Value))
		server.auth.mu.Unlock()
		if err := db.Write(t.Context(), func(tx *store.Tx) error {
			return tx.AppendEvent(run.ID, "", "", "private_event", map[string]string{"text": "private-after-lock"})
		}); err != nil {
			t.Fatal(err)
		}
	}}
	server.Handler().ServeHTTP(writer, request)
	if ctx.Err() != nil || strings.Contains(writer.Body.String(), "private-after-lock") {
		t.Fatal("stream kept reading after lock", writer.Body.String())
	}
}

func TestSessionPersistsAcrossRestartAndLogout(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	file := filepath.Join(dir, "auth.json")
	sessionsFile := filepath.Join(dir, "sessions.json")
	server := authServer(t, file)

	response := authCall(server, "POST", "/auth/setup", PasswordInput{Password: testPassword}, nil, "")
	if response.Code != 200 {
		t.Fatal(response.Body.String())
	}
	cookie := response.Result().Cookies()[0]
	var session SessionReply
	if err := json.Unmarshal(response.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}

	raw, err := os.ReadFile(sessionsFile)
	if err != nil {
		t.Fatalf("sessions.json was not created: %v", err)
	}
	if bytes.Contains(raw, []byte(cookie.Value)) {
		t.Fatal("raw session token was persisted on disk")
	}
	if bytes.Contains(raw, []byte(testPassword)) {
		t.Fatal("password was persisted in sessions.json")
	}
	info, err := os.Stat(sessionsFile)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("unexpected sessions.json permissions: %v %v", info, err)
	}

	// Simulate server restart / redeployment against the same data directory.
	restarted := authServer(t, file)
	got := authCall(restarted, "GET", "/api/v1/system", nil, cookie, "")
	if got.Code != 200 {
		t.Fatalf("session did not survive restart: %d %s", got.Code, got.Body.String())
	}
	var sys SystemInfo
	if err := json.Unmarshal(got.Body.Bytes(), &sys); err != nil {
		t.Fatal(err)
	}
	if sys.CSRFToken != session.CSRFToken {
		t.Fatalf("CSRF token changed across restart: got %q want %q", sys.CSRFToken, session.CSRFToken)
	}
	if bad := authCall(restarted, "POST", "/api/v1/auth/logout", map[string]any{}, cookie, "wrong-csrf"); bad.Code != 403 {
		t.Fatalf("logout bypassed CSRF after restart: %d", bad.Code)
	}
	if out := authCall(restarted, "POST", "/api/v1/auth/logout", map[string]any{}, cookie, session.CSRFToken); out.Code != 200 {
		t.Fatalf("logout failed after restart: %d %s", out.Code, out.Body.String())
	}

	// Logout must survive another restart without resurrecting the session.
	restartedAgain := authServer(t, file)
	if after := authCall(restartedAgain, "GET", "/api/v1/system", nil, cookie, ""); after.Code != 401 {
		t.Fatalf("logged out session resurrected after restart: %d", after.Code)
	}
}

func TestSessionExpiryNotExtendedAcrossRestart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	file := filepath.Join(dir, "auth.json")
	sessionsFile := filepath.Join(dir, "sessions.json")
	server := authServer(t, file)

	response := authCall(server, "POST", "/auth/setup", PasswordInput{Password: testPassword}, nil, "")
	if response.Code != 200 {
		t.Fatal(response.Body.String())
	}
	cookie := response.Result().Cookies()[0]

	// Shorten the persisted expiry to 30 minutes and ensure restart keeps it.
	var stored struct {
		Version             int    `json:"version"`
		PasswordFingerprint string `json:"password_fingerprint"`
		Sessions            map[string]struct {
			CSRF    string    `json:"csrf"`
			Expires time.Time `json:"expires"`
		} `json:"sessions"`
	}
	data, err := os.ReadFile(sessionsFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &stored); err != nil {
		t.Fatal(err)
	}
	shortExpiry := time.Now().Add(30 * time.Minute).UTC().Truncate(time.Second)
	for k, v := range stored.Sessions {
		v.Expires = shortExpiry
		stored.Sessions[k] = v
	}
	updated, err := json.Marshal(stored)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sessionsFile, updated, 0600); err != nil {
		t.Fatal(err)
	}

	restarted := authServer(t, file)
	if got := authCall(restarted, "GET", "/api/v1/system", nil, cookie, ""); got.Code != 200 {
		t.Fatalf("valid session rejected after restart: %d", got.Code)
	}
	restarted.auth.mu.Lock()
	for _, entry := range restarted.auth.sessions {
		if !entry.expires.Equal(shortExpiry) {
			restarted.auth.mu.Unlock()
			t.Fatalf("expiry changed across restart: got %v want %v", entry.expires, shortExpiry)
		}
	}
	restarted.auth.mu.Unlock()

	// Expired session in sessions.json must be rejected after restart.
	for k, v := range stored.Sessions {
		v.Expires = time.Now().Add(-time.Second).UTC()
		stored.Sessions[k] = v
	}
	expiredData, _ := json.Marshal(stored)
	if err := os.WriteFile(sessionsFile, expiredData, 0600); err != nil {
		t.Fatal(err)
	}
	restartedExpired := authServer(t, file)
	if got := authCall(restartedExpired, "GET", "/api/v1/system", nil, cookie, ""); got.Code != 401 {
		t.Fatalf("expired persisted session accepted after restart: %d", got.Code)
	}
}

func TestSessionInvalidatedWhenPasswordReplaced(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	file := filepath.Join(dir, "auth.json")
	server := authServer(t, file)

	response := authCall(server, "POST", "/auth/setup", PasswordInput{Password: testPassword}, nil, "")
	if response.Code != 200 {
		t.Fatal(response.Body.String())
	}
	oldCookie := response.Result().Cookies()[0]

	// Simulate forgot-password reset by moving auth.json and re-initializing.
	if err := os.Rename(file, filepath.Join(dir, "auth.json.bak")); err != nil {
		t.Fatal(err)
	}
	resetServer := authServer(t, file)
	if got := authCall(resetServer, "GET", "/api/v1/system", nil, oldCookie, ""); got.Code != 401 {
		t.Fatalf("old session stayed valid without auth.json: %d", got.Code)
	}
	setup := authCall(resetServer, "POST", "/auth/setup", PasswordInput{Password: testPassword}, nil, "")
	if setup.Code != 200 {
		t.Fatal(setup.Body.String())
	}
	if got := authCall(resetServer, "GET", "/api/v1/system", nil, oldCookie, ""); got.Code != 401 {
		t.Fatalf("old session stayed valid after auth.json reset: %d", got.Code)
	}
}

func TestSessionStoreCorruptAndSymlinkFailClosed(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	file := filepath.Join(dir, "auth.json")
	sessionsFile := filepath.Join(dir, "sessions.json")
	server := authServer(t, file)
	response := authCall(server, "POST", "/auth/setup", PasswordInput{Password: testPassword}, nil, "")
	if response.Code != 200 {
		t.Fatal(response.Body.String())
	}
	cookie := response.Result().Cookies()[0]

	for _, payload := range []string{"", `{}`, `{"version":2}`, "broken"} {
		if err := os.WriteFile(sessionsFile, []byte(payload), 0600); err != nil {
			t.Fatal(err)
		}
		restarted := authServer(t, file)
		if got := authCall(restarted, "GET", "/api/v1/system", nil, cookie, ""); got.Code != 401 {
			t.Fatalf("corrupt sessions.json (%q) admitted cookie: %d", payload, got.Code)
		}
		login := authCall(restarted, "POST", "/auth/login", PasswordInput{Password: testPassword}, nil, "")
		if login.Code != 200 {
			t.Fatalf("login failed after corrupt sessions.json (%q): %d %s", payload, login.Code, login.Body.String())
		}
		if got := authCall(restarted, "GET", "/api/v1/system", nil, login.Result().Cookies()[0], ""); got.Code != 200 {
			t.Fatalf("fresh login did not recover session store: %d", got.Code)
		}
	}

	// Symlink must be ignored on load and replaced without touching target.
	target := filepath.Join(dir, "decoy.txt")
	if err := os.WriteFile(target, []byte("keep-intact"), 0644); err != nil {
		t.Fatal(err)
	}
	targetBefore, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(sessionsFile)
	if err := os.Symlink(target, sessionsFile); err != nil {
		t.Fatal(err)
	}
	restarted := authServer(t, file)
	if got := authCall(restarted, "GET", "/api/v1/system", nil, cookie, ""); got.Code != 401 {
		t.Fatalf("symlink sessions.json admitted cookie: %d", got.Code)
	}
	login := authCall(restarted, "POST", "/auth/login", PasswordInput{Password: testPassword}, nil, "")
	if login.Code != 200 {
		t.Fatalf("login failed with symlink sessions.json: %d %s", login.Code, login.Body.String())
	}
	targetBytes, err := os.ReadFile(target)
	if err != nil || string(targetBytes) != "keep-intact" {
		t.Fatalf("symlink target was modified: %q %v", targetBytes, err)
	}
	targetInfo, err := os.Stat(target)
	if err != nil || targetInfo.Mode().Perm() != targetBefore.Mode().Perm() {
		t.Fatalf("symlink target permissions were modified: got %v want %v (%v)", targetInfo.Mode().Perm(), targetBefore.Mode().Perm(), err)
	}
}

func TestSessionStoreCapsAndEvictsEarliestExpiring(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	file := filepath.Join(dir, "auth.json")
	server := authServer(t, file)
	setup := authCall(server, "POST", "/auth/setup", PasswordInput{Password: testPassword}, nil, "")
	if setup.Code != 200 {
		t.Fatal(setup.Body.String())
	}
	earliest := setup.Result().Cookies()[0]
	now := time.Now()
	server.auth.mu.Lock()
	for k, v := range server.auth.sessions {
		v.expires = now.Add(time.Minute)
		server.auth.sessions[k] = v
	}
	for i := range maxSessions - 1 {
		server.auth.sessions[sessionKey(string(rune('a'+i))+":filler")] = localSession{
			csrf:    "csrf-filler",
			expires: now.Add(time.Hour + time.Duration(i)*time.Minute),
		}
	}
	if err := saveSessions(server.auth.sessionsPath, server.auth.password, server.auth.sessions); err != nil {
		server.auth.mu.Unlock()
		t.Fatal(err)
	}
	server.auth.mu.Unlock()

	login := authCall(server, "POST", "/auth/login", PasswordInput{Password: testPassword}, nil, "")
	if login.Code != 200 {
		t.Fatalf("login failed: %d %s", login.Code, login.Body.String())
	}
	latest := login.Result().Cookies()[0]
	restarted := authServer(t, file)
	if got := authCall(restarted, "GET", "/api/v1/system", nil, earliest, ""); got.Code != 401 {
		t.Fatalf("earliest expiring session was not evicted: %d", got.Code)
	}
	if got := authCall(restarted, "GET", "/api/v1/system", nil, latest, ""); got.Code != 200 {
		t.Fatalf("latest session was lost after restart: %d", got.Code)
	}
	restarted.auth.mu.Lock()
	count := len(restarted.auth.sessions)
	restarted.auth.mu.Unlock()
	if count != maxSessions {
		t.Fatalf("expected %d sessions, got %d", maxSessions, count)
	}
}

func TestSessionPersistenceWriteFailureFailsClosed(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	file := filepath.Join(dir, "auth.json")
	sessionsFile := filepath.Join(dir, "sessions.json")
	server := authServer(t, file)
	setup := authCall(server, "POST", "/auth/setup", PasswordInput{Password: testPassword}, nil, "")
	if setup.Code != 200 {
		t.Fatal(setup.Body.String())
	}
	cookie := setup.Result().Cookies()[0]
	var session SessionReply
	_ = json.Unmarshal(setup.Body.Bytes(), &session)

	// Force atomic rename to fail by replacing sessions.json with a directory.
	if err := os.Remove(sessionsFile); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(sessionsFile, 0700); err != nil {
		t.Fatal(err)
	}

	login := authCall(server, "POST", "/auth/login", PasswordInput{Password: testPassword}, nil, "")
	if login.Code != 500 || len(login.Result().Cookies()) != 0 {
		t.Fatalf("login succeeded despite session persistence failure: %d %v", login.Code, login.Result().Cookies())
	}
	logout := authCall(server, "POST", "/api/v1/auth/logout", map[string]any{}, cookie, session.CSRFToken)
	if logout.Code != 500 {
		t.Fatalf("logout hid persistence failure: %d", logout.Code)
	}
	if cookies := logout.Result().Cookies(); len(cookies) != 0 {
		t.Fatalf("logout cleared browser cookie despite persistence failure: %v", cookies)
	}
	if got := authCall(server, "GET", "/api/v1/system", nil, cookie, ""); got.Code != 200 {
		t.Fatalf("logout mutated memory despite persistence failure: %d", got.Code)
	}
}

func TestSessionLogoutWriteFailurePreservesFileAndRetries(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("chmod 0500 does not block directory writes as root")
	}
	t.Parallel()
	dir := t.TempDir()
	file := filepath.Join(dir, "auth.json")
	sessionsFile := filepath.Join(dir, "sessions.json")
	server := authServer(t, file)
	setup := authCall(server, "POST", "/auth/setup", PasswordInput{Password: testPassword}, nil, "")
	if setup.Code != 200 {
		t.Fatal(setup.Body.String())
	}
	cookie := setup.Result().Cookies()[0]
	var session SessionReply
	if err := json.Unmarshal(setup.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(sessionsFile)
	if err != nil {
		t.Fatal(err)
	}

	// Keep the real sessions.json in place and make only its directory unwritable.
	if err := os.Chmod(dir, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0700) })

	logout := authCall(server, "POST", "/api/v1/auth/logout", map[string]any{}, cookie, session.CSRFToken)
	if logout.Code != 500 {
		t.Fatalf("logout hid unwritable directory failure: %d %s", logout.Code, logout.Body.String())
	}
	if cookies := logout.Result().Cookies(); len(cookies) != 0 {
		t.Fatalf("logout cleared cookie despite write failure: %v", cookies)
	}
	if got := authCall(server, "GET", "/api/v1/system", nil, cookie, ""); got.Code != 200 {
		t.Fatalf("session disappeared from memory after failed logout: %d", got.Code)
	}
	during, err := os.ReadFile(sessionsFile)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, during) {
		t.Fatalf("failed logout altered sessions.json: got %s want %s", during, before)
	}

	// Restore permissions and retry logout with the exact same cookie and CSRF token.
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	retry := authCall(server, "POST", "/api/v1/auth/logout", map[string]any{}, cookie, session.CSRFToken)
	if retry.Code != 200 {
		t.Fatalf("logout retry failed after restoring permissions: %d %s", retry.Code, retry.Body.String())
	}
	if cookies := retry.Result().Cookies(); len(cookies) == 0 || cookies[0].MaxAge != -1 {
		t.Fatalf("successful logout retry did not clear cookie: %v", cookies)
	}
	if got := authCall(server, "GET", "/api/v1/system", nil, cookie, ""); got.Code != 401 {
		t.Fatalf("revoked session remained valid in memory: %d", got.Code)
	}

	// Restart must not resurrect the revoked session, and a fresh login yields 1 entry.
	restarted := authServer(t, file)
	if got := authCall(restarted, "GET", "/api/v1/system", nil, cookie, ""); got.Code != 401 {
		t.Fatalf("revoked session resurrected after restart: %d", got.Code)
	}
	login := authCall(restarted, "POST", "/auth/login", PasswordInput{Password: testPassword}, nil, "")
	if login.Code != 200 {
		t.Fatalf("fresh login failed after retry logout: %d %s", login.Code, login.Body.String())
	}
	afterRaw, err := os.ReadFile(sessionsFile)
	if err != nil {
		t.Fatal(err)
	}
	var after sessionFile
	if err := json.Unmarshal(afterRaw, &after); err != nil {
		t.Fatal(err)
	}
	if len(after.Sessions) != 1 {
		t.Fatalf("expected 1 persisted session after logout retry and fresh login, got %d", len(after.Sessions))
	}
}
