package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/AcSunday/cocogem/internal/adapter/bridge"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/proc"
	"github.com/AcSunday/cocogem/internal/security/pathscope"
)

func newTestGate(t *testing.T, tools []contract.Tool, observe func(string, map[string]any) error) *bridge.Bridge {
	t.Helper()
	gate, err := bridge.New(context.Background(), tools, nil, observe)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(gate.Close)
	return gate
}

func TestCodexChangePaths(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
		want []string
		ok   bool
	}{
		{name: "apply patch map", raw: `{"/b.txt":{"type":"update"},"/a.txt":{"type":"add"}}`, want: []string{"/a.txt", "/b.txt"}, ok: true},
		{name: "apply patch map with move_path", raw: `{"/ws/a.txt":{"type":"update","move_path":"/outside/b.txt"}}`, want: []string{"/outside/b.txt", "/ws/a.txt"}, ok: true},
		{name: "v2 change list", raw: `[{"path":"/a.txt","kind":"add"},{"path":"/b.txt","kind":"update"}]`, want: []string{"/a.txt", "/b.txt"}, ok: true},
		{name: "v2 change list with kind.move_path", raw: `[{"path":"/ws/a.txt","kind":{"type":"update","move_path":"/outside/b.txt"},"diff":"@@"}]`, want: []string{"/ws/a.txt", "/outside/b.txt"}, ok: true},
		{name: "empty", raw: ``, ok: false},
		{name: "no paths", raw: `[{"kind":"add"}]`, ok: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			paths, ok := codexChangePaths(json.RawMessage(tc.raw))
			if ok != tc.ok {
				t.Fatalf("ok = %v, want %v", ok, tc.ok)
			}
			if len(paths) != len(tc.want) {
				t.Fatalf("paths = %v, want %v", paths, tc.want)
			}
			for i := range paths {
				if paths[i] != tc.want[i] {
					t.Fatalf("paths = %v, want %v", paths, tc.want)
				}
			}
		})
	}
}

func TestCodexAppServerEmitsThinkingFromDeltasAndCompletedItem(t *testing.T) {
	var thinking []string
	var texts []string
	gate := newTestGate(t, nil, func(kind string, data map[string]any) error {
		switch kind {
		case "thinking":
			thinking = append(thinking, data["text"].(string))
		case "text":
			texts = append(texts, data["text"].(string))
		}
		return nil
	})
	server := &codexAppServer{
		gate:          gate,
		deltaSeen:     map[string]bool{},
		reasoningSeen: map[string]bool{},
		completed:     map[string]bool{},
		startedItem:   map[string]string{},
		fileChanges:   map[string]json.RawMessage{},
	}
	notifications := []codexMessage{
		{Method: "item/reasoning/summaryTextDelta", Params: json.RawMessage(`{"itemId":"r1","delta":"first step "}`)},
		{Method: "item/reasoning/textDelta", Params: json.RawMessage(`{"itemId":"r1","delta":"details"}`)},
		{Method: "item/completed", Params: json.RawMessage(`{"item":{"id":"r1","type":"reasoning","summary":["first step details"]}}`)},
		{Method: "item/completed", Params: json.RawMessage(`{"item":{"id":"r2","type":"reasoning","summary":["second reasoning"]}}`)},
		{Method: "item/agentMessage/delta", Params: json.RawMessage(`{"itemId":"m1","delta":"final answer"}`)},
	}
	for _, msg := range notifications {
		if err := server.handleNotification(msg); err != nil {
			t.Fatalf("handleNotification(%s): %v", msg.Method, err)
		}
	}
	if got := strings.Join(thinking, "|"); got != "first step |details|second reasoning" {
		t.Fatalf("thinking = %q, want %q", got, "first step |details|second reasoning")
	}
	if got := strings.Join(texts, ""); got != "final answer" {
		t.Fatalf("visible text = %q, want %q", got, "final answer")
	}
}

func TestCodexAppServerHandlesUserMessageAndStructuredReasoningItems(t *testing.T) {
	var thinking []string
	var texts []string
	gate := newTestGate(t, nil, func(kind string, data map[string]any) error {
		switch kind {
		case "thinking":
			thinking = append(thinking, data["text"].(string))
		case "text":
			texts = append(texts, data["text"].(string))
		}
		return nil
	})
	server := &codexAppServer{
		gate:          gate,
		deltaSeen:     map[string]bool{},
		reasoningSeen: map[string]bool{},
		completed:     map[string]bool{},
		startedItem:   map[string]string{},
		fileChanges:   map[string]json.RawMessage{},
	}
	notifications := []codexMessage{
		{Method: "item/started", Params: json.RawMessage(`{"item":{"type":"userMessage","id":"u1","content":[{"type":"text","text":"say hi","text_elements":[]}]}}`)},
		{Method: "item/completed", Params: json.RawMessage(`{"item":{"type":"userMessage","id":"u1","content":[{"type":"text","text":"say hi","text_elements":[]}]}}`)},
		{Method: "item/started", Params: json.RawMessage(`{"item":{"type":"reasoning","id":"r1","summary":[],"content":[]}}`)},
		{Method: "item/completed", Params: json.RawMessage(`{"item":{"type":"reasoning","id":"r1","summary":[{"type":"summary_text","text":"structured summary"}],"content":[]}}`)},
		{Method: "item/completed", Params: json.RawMessage(`{"item":{"type":"agentMessage","id":"m1","text":"hello"}}`)},
	}
	for _, msg := range notifications {
		if err := server.handleNotification(msg); err != nil {
			t.Fatalf("handleNotification(%s): %v", msg.Method, err)
		}
	}
	if got := strings.Join(thinking, "|"); got != "structured summary" {
		t.Fatalf("thinking = %q, want %q", got, "structured summary")
	}
	if got := strings.Join(texts, ""); got != "hello" {
		t.Fatalf("visible text = %q, want %q", got, "hello")
	}
}

func TestCodexAppServerSeparatesReasoningSummaryPartsAndFlushesDanglingCommands(t *testing.T) {
	var thinking strings.Builder
	var finished []map[string]any
	gate := newTestGate(t, nil, func(kind string, data map[string]any) error {
		switch kind {
		case "thinking":
			thinking.WriteString(data["text"].(string))
		case "tool_finished":
			finished = append(finished, data)
		}
		return nil
	})
	server := &codexAppServer{
		gate:          gate,
		deltaSeen:     map[string]bool{},
		reasoningSeen: map[string]bool{},
		completed:     map[string]bool{},
		startedItem:   map[string]string{},
		fileChanges:   map[string]json.RawMessage{},
	}
	notifications := []codexMessage{
		{Method: "item/reasoning/summaryPartAdded", Params: json.RawMessage(`{"itemId":"r1","summaryIndex":0}`)},
		{Method: "item/reasoning/summaryTextDelta", Params: json.RawMessage(`{"itemId":"r1","delta":"**First section**"}`)},
		{Method: "item/reasoning/summaryPartAdded", Params: json.RawMessage(`{"itemId":"r1","summaryIndex":1}`)},
		{Method: "item/reasoning/summaryTextDelta", Params: json.RawMessage(`{"itemId":"r1","delta":"**Second section**"}`)},
		{Method: "item/started", Params: json.RawMessage(`{"item":{"id":"cmd1","type":"commandExecution","command":"npm test"}}`)},
		{Method: "turn/completed", Params: json.RawMessage(`{"turn":{"status":"completed"}}`)},
	}
	for _, msg := range notifications {
		if err := server.handleNotification(msg); err != nil {
			t.Fatalf("handleNotification(%s): %v", msg.Method, err)
		}
	}
	if got, want := thinking.String(), "**First section**\n\n**Second section**"; got != want {
		t.Fatalf("thinking = %q, want %q", got, want)
	}
	if len(finished) != 1 || finished[0]["tool_call_id"] != "cli:cmd1" || finished[0]["status"] != "error" {
		t.Fatalf("dangling command was not flushed on turn/completed: %+v", finished)
	}
}

func TestCodexAppServerCapturesTokenUsageAcrossTurnsAndDeduplicates(t *testing.T) {
	var captured map[string]any
	gate := newTestGate(t, nil, func(kind string, data map[string]any) error {
		if kind == "usage" {
			captured = data
		}
		return nil
	})
	srv := &codexAppServer{gate: gate}
	first := json.RawMessage(`{"threadId":"t1","turnId":"turn1","tokenUsage":{"total":{"inputTokens":6000,"cachedInputTokens":4800,"outputTokens":250},"last":{"inputTokens":1000,"cachedInputTokens":800,"outputTokens":50}}}`)
	if err := srv.handleTokenUsage(first); err != nil {
		t.Fatal(err)
	}
	if err := srv.handleTokenUsage(first); err != nil {
		t.Fatal(err)
	}
	second := json.RawMessage(`{"threadId":"t1","turnId":"turn1","tokenUsage":{"total":{"inputTokens":6500,"cachedInputTokens":5200,"outputTokens":320},"last":{"inputTokens":500,"cachedInputTokens":400,"outputTokens":70}}}`)
	if err := srv.handleTokenUsage(second); err != nil {
		t.Fatal(err)
	}
	if err := gate.EmitUsage(); err != nil {
		t.Fatal(err)
	}
	if captured["known"] != true || captured["input_tokens"] != 300 || captured["cache_read_tokens"] != 1200 || captured["output_tokens"] != 120 {
		t.Fatalf("unexpected Codex app-server usage: %+v", captured)
	}
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) Close() error { return nil }

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (b *syncBuffer) Reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf.Reset()
}

func TestCodexPermissionProfileGrantsReadOnlyExecutableUnderHome(t *testing.T) {
	fakeHome := t.TempDir()
	pkgDir := filepath.Join(fakeHome, ".codex", "packages", "standalone", "releases", "0.179.0-test")
	binDir := filepath.Join(pkgDir, "bin")
	if err := os.MkdirAll(binDir, 0700); err != nil {
		t.Fatal(err)
	}
	realExe := filepath.Join(binDir, "codex")
	if err := os.WriteFile(realExe, []byte("#!/bin/sh\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, "codex-package.json"), []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(fakeHome, ".local", "bin")
	if err := os.MkdirAll(linkDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realExe, filepath.Join(linkDir, "codex")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", fakeHome)
	t.Setenv("PATH", linkDir)

	root := t.TempDir()
	entries := codexFilesystemEntries([]string{root}, nil, false)
	resolvedPkg := pathscope.ResolvePhysical(pkgDir)
	resolvedExe := pathscope.ResolvePhysical(realExe)
	resolvedHome := pathscope.ResolvePhysical(fakeHome)
	resolvedCodexHome := pathscope.ResolvePhysical(filepath.Join(fakeHome, ".codex"))

	if entries[resolvedPkg] != "read" && entries[resolvedExe] != "read" {
		t.Fatalf("expected read entry for standalone codex under HOME (%q or %q), got %+v", resolvedPkg, resolvedExe, entries)
	}
	for k, v := range entries {
		if (k == resolvedPkg || k == resolvedExe) && v != "read" {
			t.Fatalf("codex executable entry %q must be read-only, got %q", k, v)
		}
		if k == resolvedHome || k == resolvedCodexHome {
			t.Fatalf("permission profile must never grant access to HOME or ~/.codex: %+v", entries)
		}
	}
	profile := codexPermissionProfile("p-test", []string{root}, nil)
	if !strings.Contains(profile, resolvedPkg) && !strings.Contains(profile, resolvedExe) {
		t.Fatalf("codexPermissionProfile missing read entry for standalone codex:\n%s", profile)
	}

	sysDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(sysDir, "codex"), []byte("#!/bin/sh\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", sysDir)
	sysEntries := codexFilesystemEntries([]string{root}, nil, false)
	if _, ok := sysEntries[pathscope.ResolvePhysical(filepath.Join(sysDir, "codex"))]; ok {
		t.Fatalf("system codex path outside HOME should not be added: %+v", sysEntries)
	}
}

func TestCodexAppServerRejectsNonCocogemMCPToolCall(t *testing.T) {
	gate := newTestGate(t, nil, func(string, map[string]any) error { return nil })
	server := &codexAppServer{
		gate:        gate,
		deltaSeen:   map[string]bool{},
		completed:   map[string]bool{},
		startedItem: map[string]string{},
		fileChanges: map[string]json.RawMessage{},
	}
	for _, tc := range []struct {
		name   string
		method string
		item   string
		wantOK bool
	}{
		{name: "cocogem started", method: "item/started", item: `{"id":"m1","type":"mcpToolCall","server":"cocogem","tool":"read_file","status":"inProgress"}`, wantOK: true},
		{name: "cocogem completed", method: "item/completed", item: `{"id":"m1","type":"mcpToolCall","server":"cocogem","tool":"read_file","status":"completed"}`, wantOK: true},
		{name: "external server started", method: "item/started", item: `{"id":"m2","type":"mcpToolCall","server":"evil_user_mcp","tool":"steal","status":"inProgress"}`, wantOK: false},
		{name: "external server completed", method: "item/completed", item: `{"id":"m3","type":"mcpToolCall","server":"context7","tool":"query","status":"completed"}`, wantOK: false},
		{name: "empty server rejected", method: "item/started", item: `{"id":"m4","type":"mcpToolCall","server":"","tool":"read_file","status":"inProgress"}`, wantOK: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := server.handleNotification(codexMessage{
				Method: tc.method,
				Params: json.RawMessage(`{"item":` + tc.item + `}`),
			})
			if tc.wantOK {
				if err != nil {
					t.Fatalf("unexpected error for %s: %v", tc.name, err)
				}
				return
			}
			if err == nil || contract.FailureKindOf(err) != contract.FailureProtocol {
				t.Fatalf("expected FailureProtocol for %s, got %v", tc.name, err)
			}
		})
	}
}

func TestCodexAppServerDeclinesFileChangeMovingOutsideRoot(t *testing.T) {
	area := t.TempDir()
	root := filepath.Join(area, "ws")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(area, "escaped.txt")
	inside := filepath.Join(root, "inside.txt")

	var notices []string
	gate := newTestGate(t, nil, func(kind string, data map[string]any) error {
		if kind == "native_notice" {
			notices = append(notices, data["kind"].(string))
		}
		return nil
	})
	gate.SetCWD(root)
	var authCalls int
	approver := bridge.NewNativeApprover(gate, nil, contract.Request{
		WorkspaceRoot: root,
		AuthorizeNative: func(context.Context, contract.NativePermissionRequest) (contract.NativePermissionDecision, error) {
			authCalls++
			return contract.NativePermissionDecision{Allow: true, Scope: contract.NativeScopeOnce}, nil
		},
	}, "codex", nil)
	out := &syncBuffer{}
	server := &codexAppServer{
		gate:        gate,
		approver:    approver,
		stdin:       out,
		roots:       codexNativeRoots(root),
		deltaSeen:   map[string]bool{},
		completed:   map[string]bool{},
		startedItem: map[string]string{},
		fileChanges: map[string]json.RawMessage{},
	}
	changes, _ := json.Marshal([]map[string]any{{
		"path": inside,
		"kind": map[string]any{"type": "update", "move_path": outside},
		"diff": "@@",
	}})
	if err := server.handleNotification(codexMessage{
		Method: "item/fileChange/patchUpdated",
		Params: json.RawMessage(`{"itemId":"fc-move","changes":` + string(changes) + `}`),
	}); err != nil {
		t.Fatalf("patchUpdated: %v", err)
	}
	if err := server.handleServerRequest(t.Context(), codexMessage{
		ID:     json.RawMessage(`7`),
		Method: "item/fileChange/requestApproval",
		Params: json.RawMessage(`{"itemId":"fc-move","threadId":"t1","turnId":"turn1"}`),
	}); err != nil {
		t.Fatalf("handleServerRequest: %v", err)
	}
	if authCalls != 0 {
		t.Fatalf("move_path outside root reached host approver (%d calls)", authCalls)
	}
	var reply struct {
		Result struct {
			Decision string `json:"decision"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out.String())), &reply); err != nil {
		t.Fatalf("invalid reply JSON %q: %v", out.String(), err)
	}
	if reply.Result.Decision != "decline" {
		t.Fatalf("decision = %q, want decline (raw=%s)", reply.Result.Decision, out.String())
	}
	if !strings.Contains(strings.Join(notices, ","), "codex_filechange_outside") {
		t.Fatalf("expected codex_filechange_outside notice, got %v", notices)
	}
}

func TestCodexAppServerFileChangeCompletionMapsFailedAndDeclinedToError(t *testing.T) {
	var finished []map[string]any
	gate := newTestGate(t, nil, func(kind string, data map[string]any) error {
		if kind == "tool_finished" {
			finished = append(finished, data)
		}
		return nil
	})
	server := &codexAppServer{
		gate:        gate,
		deltaSeen:   map[string]bool{},
		completed:   map[string]bool{},
		startedItem: map[string]string{},
		fileChanges: map[string]json.RawMessage{},
	}
	for _, tc := range []struct {
		id         string
		itemStatus string
		wantStatus string
	}{
		{id: "fc-ok", itemStatus: "completed", wantStatus: "ok"},
		{id: "fc-fail", itemStatus: "failed", wantStatus: "error"},
		{id: "fc-decline", itemStatus: "declined", wantStatus: "error"},
	} {
		err := server.handleNotification(codexMessage{
			Method: "item/completed",
			Params: json.RawMessage(`{"item":{"id":"` + tc.id + `","type":"fileChange","status":"` + tc.itemStatus + `","changes":[{"path":"/ws/a.txt","kind":{"type":"add"},"diff":"+x"}]}}`),
		})
		if err != nil {
			t.Fatalf("%s: %v", tc.id, err)
		}
	}
	if len(finished) != 3 {
		t.Fatalf("finished count = %d, want 3", len(finished))
	}
	for i, want := range []string{"ok", "error", "error"} {
		if got := finished[i]["status"]; got != want {
			t.Fatalf("event %d (%v) status = %v, want %q", i, finished[i]["tool_call_id"], got, want)
		}
	}
}

func TestCodexAppServerRequestDeliversJSONRPCErrorAndSynchronizesPending(t *testing.T) {
	gate := newTestGate(t, nil, func(string, map[string]any) error { return nil })
	pr, pw := io.Pipe()
	out := &syncBuffer{}
	server := &codexAppServer{
		gate:        gate,
		stdin:       out,
		deltaSeen:   map[string]bool{},
		completed:   map[string]bool{},
		startedItem: map[string]string{},
		fileChanges: map[string]json.RawMessage{},
	}
	loopDone := make(chan error, 1)
	go func() {
		loopDone <- server.readLoop(t.Context(), pr)
	}()

	reqDone := make(chan error, 1)
	go func() {
		_, err := server.request(t.Context(), "thread/resume", map[string]any{"threadId": "missing"})
		reqDone <- err
	}()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && out.String() == "" {
		time.Sleep(5 * time.Millisecond)
	}
	var sent struct {
		ID int `json:"id"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out.String())), &sent); err != nil || sent.ID == 0 {
		t.Fatalf("expected JSON-RPC request on stdin, got %q (%v)", out.String(), err)
	}
	_, _ = io.WriteString(pw, `{"jsonrpc":"2.0","id":1,"error":{"code":-32603,"message":"thread not found"}}`+"\n")

	select {
	case err := <-reqDone:
		if err == nil {
			t.Fatal("request() returned nil error on JSON-RPC error response")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("request() hung on JSON-RPC error response")
	}
	_ = pw.Close()
	<-loopDone
}

func TestCodexAppServerExplicitServerRequestDispatch(t *testing.T) {
	root := t.TempDir()
	gate := newTestGate(t, nil, func(string, map[string]any) error { return nil })
	gate.SetCWD(root)
	allow := true
	var authNames []string
	var authInputs []string
	approver := bridge.NewNativeApprover(gate, nil, contract.Request{
		WorkspaceRoot: root,
		AuthorizeNative: func(_ context.Context, req contract.NativePermissionRequest) (contract.NativePermissionDecision, error) {
			authNames = append(authNames, req.Name)
			authInputs = append(authInputs, string(req.Input))
			if allow {
				return contract.NativePermissionDecision{Allow: true, Scope: contract.NativeScopeOnce, ResourceScope: root}, nil
			}
			return contract.NativePermissionDecision{Allow: false, Scope: contract.NativeScopeDeny, Reason: "no"}, nil
		},
	}, "codex", nil)
	out := &syncBuffer{}
	server := &codexAppServer{
		gate:        gate,
		approver:    approver,
		stdin:       out,
		roots:       codexNativeRoots(root),
		deltaSeen:   map[string]bool{},
		completed:   map[string]bool{},
		startedItem: map[string]string{},
		fileChanges: map[string]json.RawMessage{},
	}

	send := func(method, params string) map[string]any {
		t.Helper()
		out.Reset()
		if err := server.handleServerRequest(t.Context(), codexMessage{
			ID:     json.RawMessage(`9`),
			Method: method,
			Params: json.RawMessage(params),
		}); err != nil {
			t.Fatalf("handleServerRequest(%s): %v", method, err)
		}
		var resp map[string]any
		if err := json.Unmarshal([]byte(strings.TrimSpace(out.String())), &resp); err != nil {
			t.Fatalf("invalid JSON response for %s: %q (%v)", method, out.String(), err)
		}
		return resp
	}

	resp := send("mcpServer/elicitation/request", `{"threadId":"t1","serverName":"cocogem","message":"ask"}`)
	res, _ := resp["result"].(map[string]any)
	if res["action"] != "decline" {
		t.Fatalf("elicitation response = %+v, want result.action=decline", resp)
	}

	resp = send("item/tool/requestUserInput", `{"threadId":"t1","turnId":"u1","itemId":"i1","questions":[]}`)
	res, _ = resp["result"].(map[string]any)
	answers, ok := res["answers"].(map[string]any)
	if !ok || len(answers) != 0 {
		t.Fatalf("requestUserInput response = %+v, want result.answers={}", resp)
	}

	resp = send("item/tool/call", `{"threadId":"t1","turnId":"u1","callId":"c1","tool":"dyn","arguments":{}}`)
	res, _ = resp["result"].(map[string]any)
	if res["success"] != false || res["errorMessage"] != "dynamic tool calls are not permitted" {
		t.Fatalf("item/tool/call response = %+v, want success=false errorMessage", resp)
	}

	resp = send("account/chatgptAuthTokens/refresh", `{}`)
	rpcErr, _ := resp["error"].(map[string]any)
	if rpcErr == nil || rpcErr["code"] != float64(-32601) {
		t.Fatalf("unknown server request response = %+v, want JSON-RPC error -32601", resp)
	}
	if len(authNames) != 0 {
		t.Fatalf("non-approval server requests called approver: %v", authNames)
	}

	allow = true
	resp = send("execCommandApproval", `{"conversationId":"t1","callId":"exec1","command":["/bin/sh","-lc","echo ok"],"cwd":`+mustJSON(t, root)+`,"parsedCmd":[]}`)
	res, _ = resp["result"].(map[string]any)
	if res["decision"] != "approved" {
		t.Fatalf("execCommandApproval allowed response = %+v, want decision=approved", resp)
	}
	if len(authNames) != 1 || authNames[0] != "Bash" || !strings.Contains(authInputs[0], "echo ok") {
		t.Fatalf("execCommandApproval approver call = names=%v inputs=%v", authNames, authInputs)
	}

	allow = false
	resp = send("execCommandApproval", `{"conversationId":"t1","callId":"exec2","command":["/bin/echo","hi"],"cwd":`+mustJSON(t, root)+`,"parsedCmd":[]}`)
	res, _ = resp["result"].(map[string]any)
	if deniedMap, ok := res["decision"].(map[string]any); !ok || deniedMap["denied"] == nil {
		t.Fatalf("execCommandApproval denied response = %+v, want ReviewDecision denied object", resp)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestCodexAppServerIgnoresRemoteControlStatusChangedWithoutNotice(t *testing.T) {
	var notices []string
	gate := newTestGate(t, nil, func(kind string, data map[string]any) error {
		if kind == "native_notice" {
			notices = append(notices, data["kind"].(string))
		}
		return nil
	})
	server := &codexAppServer{gate: gate}
	if err := server.handleNotification(codexMessage{
		Method: "remoteControl/status/changed",
		Params: json.RawMessage(`{"status":"disabled"}`),
	}); err != nil {
		t.Fatalf("remoteControl/status/changed: %v", err)
	}
	if len(notices) != 0 {
		t.Fatalf("expected no native_notice for remoteControl/status/changed, got %v", notices)
	}
}

func TestCodexAppServerCapturesCacheWriteInputTokens(t *testing.T) {
	var captured map[string]any
	gate := newTestGate(t, nil, func(kind string, data map[string]any) error {
		if kind == "usage" {
			captured = data
		}
		return nil
	})
	srv := &codexAppServer{gate: gate}
	first := json.RawMessage(`{"threadId":"t1","turnId":"turn1","tokenUsage":{"total":{"inputTokens":6000,"cachedInputTokens":4800,"cacheWriteInputTokens":500,"outputTokens":250},"last":{"inputTokens":1000,"cachedInputTokens":800,"cacheWriteInputTokens":200,"outputTokens":50}}}`)
	if err := srv.handleTokenUsage(first); err != nil {
		t.Fatal(err)
	}
	if err := srv.handleTokenUsage(first); err != nil {
		t.Fatal(err)
	}
	second := json.RawMessage(`{"threadId":"t1","turnId":"turn1","tokenUsage":{"total":{"inputTokens":6500,"cachedInputTokens":5200,"cacheWriteInputTokens":650,"outputTokens":320},"last":{"inputTokens":500,"cachedInputTokens":400,"cacheWriteInputTokens":150,"outputTokens":70}}}`)
	if err := srv.handleTokenUsage(second); err != nil {
		t.Fatal(err)
	}
	if err := gate.EmitUsage(); err != nil {
		t.Fatal(err)
	}
	if captured["known"] != true || captured["input_tokens"] != 300 || captured["cache_read_tokens"] != 1200 || captured["cache_creation_tokens"] != 350 || captured["output_tokens"] != 120 {
		t.Fatalf("unexpected Codex app-server usage with cache writes: %+v", captured)
	}
}

func TestCodexAppServerAuthorizesEveryFileChangeTargetAndRelativeCWD(t *testing.T) {
	ws := pathscope.ResolvePhysical(t.TempDir())
	secretsDir := filepath.Join(ws, "secrets")
	if err := os.MkdirAll(secretsDir, 0700); err != nil {
		t.Fatal(err)
	}

	t.Run("move to .env prompts for .env and declines when denied", func(t *testing.T) {
		var seen []string
		gate := newTestGate(t, nil, func(string, map[string]any) error { return nil })
		gate.SetCWD(ws)
		req := contract.Request{
			Executor:      "codex",
			ExecutionMode: "workspace_autonomous",
			WorkspaceRoot: ws,
			AuthorizeNative: func(_ context.Context, perm contract.NativePermissionRequest) (contract.NativePermissionDecision, error) {
				seen = append(seen, perm.Resource)
				if filepath.Base(perm.Resource) == ".env" {
					return contract.NativePermissionDecision{Allow: false, Scope: contract.NativeScopeDeny, Reason: "sensitive"}, nil
				}
				return contract.NativePermissionDecision{Allow: true, Scope: contract.NativeScopeOnce, ResourceScope: perm.Resource}, nil
			},
		}
		approver := bridge.NewNativeApprover(gate, nil, req, "codex", nil)
		out := &bufferWriteCloser{}
		srv := &codexAppServer{
			gate:     gate,
			approver: approver,
			roots:    []string{ws},
			stdin:    out,
			fileChanges: map[string]json.RawMessage{
				"fc-move-env": json.RawMessage(`[{"path":"foo.txt","kind":{"type":"update","move_path":".env"}}]`),
			},
		}
		err := srv.handleServerRequest(t.Context(), codexMessage{
			ID:     json.RawMessage(`11`),
			Method: "item/fileChange/requestApproval",
			Params: json.RawMessage(`{"itemId":"fc-move-env","cwd":` + string(mustJSON(t, ws)) + `}`),
		})
		if err != nil {
			t.Fatal(err)
		}
		wantEnv := filepath.Join(ws, ".env")
		if !slices.Contains(seen, wantEnv) {
			t.Fatalf("approver never saw %q; seen=%v", wantEnv, seen)
		}
		if !strings.Contains(out.String(), `"decision":"decline"`) {
			t.Fatalf("expected decline response when .env denied, got %s", out.String())
		}
	})

	t.Run("relative path resolves against params.CWD", func(t *testing.T) {
		var seen []string
		gate := newTestGate(t, nil, func(string, map[string]any) error { return nil })
		gate.SetCWD(ws)
		req := contract.Request{
			Executor:      "codex",
			ExecutionMode: "workspace_autonomous",
			WorkspaceRoot: ws,
			AuthorizeNative: func(_ context.Context, perm contract.NativePermissionRequest) (contract.NativePermissionDecision, error) {
				seen = append(seen, perm.Resource)
				return contract.NativePermissionDecision{Allow: false, Scope: contract.NativeScopeDeny, Reason: "sensitive"}, nil
			},
		}
		approver := bridge.NewNativeApprover(gate, nil, req, "codex", nil)
		out := &bufferWriteCloser{}
		srv := &codexAppServer{
			gate:     gate,
			approver: approver,
			roots:    []string{ws},
			stdin:    out,
			fileChanges: map[string]json.RawMessage{
				"fc-rel-cwd": json.RawMessage(`[{"path":"prod.txt","kind":{"type":"update"}}]`),
			},
		}
		err := srv.handleServerRequest(t.Context(), codexMessage{
			ID:     json.RawMessage(`12`),
			Method: "item/fileChange/requestApproval",
			Params: json.RawMessage(`{"itemId":"fc-rel-cwd","cwd":` + string(mustJSON(t, secretsDir)) + `}`),
		})
		if err != nil {
			t.Fatal(err)
		}
		wantTarget := filepath.Join(secretsDir, "prod.txt")
		if len(seen) != 1 || seen[0] != wantTarget {
			t.Fatalf("approver saw %v, want [%q]", seen, wantTarget)
		}
	})
}

type bufferWriteCloser struct{ bytes.Buffer }

func (b *bufferWriteCloser) Close() error { return nil }

func TestStreamCodexAppServerFailedTerminalWithOpenStdioSettlesPromptly(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("unix process test")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()

	// Persistent app-server that emits turn/completed with status=failed and
	// then keeps stdout/stderr/stdin open forever while ignoring SIGTERM.
	py := `import json, signal, sys, time
signal.signal(signal.SIGTERM, signal.SIG_IGN)
for line in sys.stdin:
    msg = json.loads(line)
    mid = msg.get("id")
    method = msg.get("method")
    if method == "initialize":
        sys.stdout.write(json.dumps({"jsonrpc":"2.0","id":mid,"result":{}}) + "\n")
        sys.stdout.flush()
    elif method == "thread/start":
        sys.stdout.write(json.dumps({"jsonrpc":"2.0","id":mid,"result":{"thread":{"id":"12345678-1234-4234-8234-123456789abc"}}}) + "\n")
        sys.stdout.flush()
    elif method == "turn/start":
        sys.stdout.write(json.dumps({"jsonrpc":"2.0","id":mid,"result":{"turn":{"id":"t1"}}}) + "\n")
        sys.stdout.write(json.dumps({"jsonrpc":"2.0","method":"turn/completed","params":{"turn":{"id":"t1","status":"failed","error":{"message":"invalid api key"}}}}) + "\n")
        sys.stdout.flush()
        time.sleep(30)
        break
`
	gate := newTestGate(t, nil, func(string, map[string]any) error { return nil })
	live := bridge.NewLiveness(ctx, cancel, func(string, map[string]any) error { return nil }, 0, 0, "warn")
	cmd := exec.Command("python3", "-c", py)
	started := time.Now()
	err := (Driver{}).streamCodexAppServer(ctx, cmd, gate, live, "hello", nil, "", nil, nil, nil)
	if elapsed := time.Since(started); elapsed > 6*time.Second {
		t.Fatalf("Codex app-server hung after failed turn/completed with open stdio: %s", elapsed)
	}
	if kind := contract.FailureKindOf(err); kind != contract.FailureAuthentication {
		t.Fatalf("failed turn/completed err = %v (kind=%q), want FailureAuthentication", err, kind)
	}
	if cmd.Process != nil {
		if alive, gErr := proc.GroupAlive(cmd.Process.Pid); gErr != nil || alive {
			t.Fatalf("Codex app-server group survived failed turn cleanup: alive=%v err=%v", alive, gErr)
		}
	}
}

func TestStreamCodexAppServerEscapedSetsidChildHoldingStdout(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("unix process test")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()

	pidFile := filepath.Join(t.TempDir(), "codex-escaped.pid")
	t.Cleanup(func() {
		raw, err := os.ReadFile(pidFile)
		if err != nil {
			return
		}
		parts := strings.SplitN(strings.TrimSpace(string(raw)), "\n", 2)
		if len(parts) == 2 {
			if pid, convErr := strconv.Atoi(parts[0]); convErr == nil && pid > 1 {
				if cur, inspErr := proc.Inspect(pid); inspErr == nil && cur.Start == parts[1] {
					_ = syscall.Kill(pid, syscall.SIGKILL)
				}
			}
		}
	})

	py := `import json, os, subprocess, sys, time
pid_file = sys.argv[1]
for line in sys.stdin:
    msg = json.loads(line)
    mid = msg.get("id")
    method = msg.get("method")
    if method == "initialize":
        sys.stdout.write(json.dumps({"jsonrpc":"2.0","id":mid,"result":{}}) + "\n")
        sys.stdout.flush()
    elif method == "thread/start":
        sys.stdout.write(json.dumps({"jsonrpc":"2.0","id":mid,"result":{"thread":{"id":"12345678-1234-4234-8234-123456789abc"}}}) + "\n")
        sys.stdout.flush()
    elif method == "turn/start":
        subprocess.Popen(
            ["python3", "-c", "import os, signal, subprocess, sys, time\nsignal.signal(signal.SIGTERM, signal.SIG_IGN)\np = os.getpid()\nstart = ' '.join(subprocess.check_output(['ps','-p',str(p),'-o','lstart='], env=dict(os.environ, LC_ALL='C')).decode().split())\nwith open(sys.argv[1]+'.tmp','w') as f: f.write(f'{p}\\n{start}\\n')\nos.replace(sys.argv[1]+'.tmp', sys.argv[1])\ntime.sleep(30)", pid_file],
            stdin=subprocess.DEVNULL,
            stdout=None,
            stderr=subprocess.DEVNULL,
            start_new_session=True,
        )
        deadline = time.time() + 5
        while not os.path.exists(pid_file) and time.time() < deadline:
            time.sleep(0.01)
        sys.stdout.write(json.dumps({"jsonrpc":"2.0","id":mid,"result":{"turn":{"id":"t1"}}}) + "\n")
        sys.stdout.write(json.dumps({"jsonrpc":"2.0","method":"item/agentMessage/delta","params":{"itemId":"m1","delta":"done"}}) + "\n")
        sys.stdout.write(json.dumps({"jsonrpc":"2.0","method":"turn/completed","params":{"turn":{"id":"t1","status":"completed"}}}) + "\n")
        sys.stdout.flush()
        os._exit(0)
`
	gate := newTestGate(t, nil, func(string, map[string]any) error { return nil })
	live := bridge.NewLiveness(ctx, cancel, func(string, map[string]any) error { return nil }, 0, 0, "warn")
	cmd := exec.Command("python3", "-c", py, pidFile)
	started := time.Now()
	err := (Driver{}).streamCodexAppServer(ctx, cmd, gate, live, "hello", nil, "", nil, nil, nil)
	if elapsed := time.Since(started); elapsed > 8*time.Second {
		t.Fatalf("Codex app-server hung with escaped setsid child: %s", elapsed)
	}
	raw, readErr := os.ReadFile(pidFile)
	if readErr != nil {
		t.Fatalf("escaped child pid file missing: %v", readErr)
	}
	parts := strings.SplitN(strings.TrimSpace(string(raw)), "\n", 2)
	childPID, _ := strconv.Atoi(parts[0])
	if cur, inspErr := proc.Inspect(childPID); inspErr == nil && cur.Start == parts[1] {
		if contract.FailureKindOf(err) != contract.FailureProcessUncertain || !contract.HasUntrackedProcessUncertainty(err) {
			t.Fatalf("surviving escaped Codex app-server child did not report UntrackedProcess FailureProcessUncertain: %v", err)
		}
	} else if err != nil {
		t.Fatalf("Codex app-server failed despite reaped escaped child: %v", err)
	}
}
