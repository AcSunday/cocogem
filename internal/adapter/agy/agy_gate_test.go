package agy

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/AcSunday/cocogem/internal/adapter/bridge"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
)

func TestAgyGatePolicyEnforcesMCPAndNativeBoundaries(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	allowedFile := filepath.Join(root, "note.txt")
	outsideFile := filepath.Join(outside, "secret.txt")
	schemaDir := filepath.Join(t.TempDir(), ".gemini", "antigravity-cli", "mcp", "cocogem")
	if err := os.MkdirAll(schemaDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(allowedFile, []byte("ok"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outsideFile, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}

	broker, err := bridge.NewGateBroker(nil, nil, t.TempDir(), root, "agy")
	if err != nil {
		t.Fatal(err)
	}
	defer broker.Close()
	policy := newAgyGatePolicy([]string{bridge.NativeRead}, []string{bridge.NativeWebSearch}, []string{root}, schemaDir, true, false)

	callAuthorize := func(name string, args any) map[string]any {
		rawArgs, _ := json.Marshal(args)
		payload, _ := json.Marshal(map[string]any{
			"hookEventName":  "PreToolUse",
			"conversationId": "11111111-1111-4111-8111-111111111111",
			"cwd":            root,
			"stepIdx":        1,
			"toolCall": map[string]any{
				"id":   "call-1",
				"name": name,
				"args": json.RawMessage(rawArgs),
			},
		})
		req := httptest.NewRequest(http.MethodPost, broker.URL()+"/gate/agy/authorize", bytes.NewReader(payload))
		req.Host = broker.Addr()
		req.Header.Set("Authorization", "Bearer "+broker.Token())
		rw := httptest.NewRecorder()
		serveAgyAuthorize(broker, policy, rw, req)
		var out map[string]any
		if err := json.Unmarshal(rw.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	if res := callAuthorize("call_mcp_tool", map[string]any{"ServerName": "cocogem", "ToolName": "read_source"}); res["decision"] != "allow" {
		t.Fatalf("cocogem MCP denied: %+v", res)
	}
	if res := callAuthorize("call_mcp_tool", map[string]any{"ServerName": "rogue", "ToolName": "exec"}); res["decision"] != "deny" {
		t.Fatalf("external MCP allowed: %+v", res)
	}
	if res := callAuthorize("run_command", map[string]any{"CommandLine": "ls"}); res["decision"] != "deny" {
		t.Fatalf("ungranted run_command allowed: %+v", res)
	}
	if res := callAuthorize("read_file", map[string]any{"Path": filepath.Join(schemaDir, "probe.json")}); res["decision"] != "allow" {
		t.Fatalf("cocogem MCP schema doc read denied: %+v", res)
	}
	agyRoot := filepath.Dir(filepath.Dir(schemaDir))
	ownMedia := filepath.Join(agyRoot, "brain", "11111111-1111-4111-8111-111111111111", ".system_generated", "steps", "88", "media_0.png")
	ownTaskLog := filepath.Join(agyRoot, "brain", "11111111-1111-4111-8111-111111111111", ".system_generated", "tasks", "task-106.log")
	otherMedia := filepath.Join(agyRoot, "brain", "22222222-2222-4222-8222-222222222222", ".system_generated", "steps", "88", "media_0.png")
	if res := callAuthorize("read_file", map[string]any{"Path": ownMedia}); res["decision"] != "allow" {
		t.Fatalf("own step output media read denied: %+v", res)
	}
	if res := callAuthorize("read_file", map[string]any{"Path": ownTaskLog}); res["decision"] != "allow" {
		t.Fatalf("own task log read denied: %+v", res)
	}
	if res := callAuthorize("read_file", map[string]any{"Path": otherMedia}); res["decision"] != "deny" {
		t.Fatalf("foreign conversation step media read allowed: %+v", res)
	}
	if res := callAuthorize("read_file", map[string]any{"Path": allowedFile}); res["decision"] != "allow" {
		t.Fatalf("workspace read denied: %+v", res)
	}
	if res := callAuthorize("read_file", map[string]any{"Path": outsideFile}); res["decision"] != "deny" {
		t.Fatalf("outside read allowed: %+v", res)
	}
	if res := callAuthorize("search_web", map[string]any{"query": "go proxy"}); res["decision"] != "allow" {
		t.Fatalf("granted web search denied: %+v", res)
	}
	if res := callAuthorize("update_steps", map[string]any{"steps": []any{map[string]any{"title": "Check", "status": "in_progress"}}}); res["decision"] != "allow" {
		t.Fatalf("update_steps denied in non-autonomous read-only mode: %+v", res)
	}
	if res := callAuthorize("manage_task", map[string]any{"Action": "list"}); res["decision"] != "deny" {
		t.Fatalf("manage_task allowed in read-only non-autonomous mode: %+v", res)
	}
}

func TestAgyGatePolicyManageTaskAndUpdateStepsAutonomous(t *testing.T) {
	root := t.TempDir()
	req := contract.Request{
		Executor:      "agy",
		ExecutionMode: "workspace_autonomous",
		WorkspaceRoot: root,
		AuthorizeNative: func(_ context.Context, r contract.NativePermissionRequest) (contract.NativePermissionDecision, error) {
			return contract.NativePermissionDecision{Allow: true, Scope: contract.NativeScopeOnce}, nil
		},
	}
	approver := bridge.NewNativeApprover(nil, nil, req, "agy", nil)
	broker, err := bridge.NewGateBroker(approver, nil, t.TempDir(), root, "agy")
	if err != nil {
		t.Fatal(err)
	}
	defer broker.Close()

	send := func(policy *agyGatePolicy, name string, args any) map[string]any {
		t.Helper()
		rawArgs, _ := json.Marshal(args)
		payload, _ := json.Marshal(map[string]any{
			"hookEventName":  "PreToolUse",
			"conversationId": "11111111-1111-4111-8111-111111111111",
			"cwd":            root,
			"stepIdx":        2,
			"toolCall": map[string]any{
				"id":   "call-" + name,
				"name": name,
				"args": json.RawMessage(rawArgs),
			},
		})
		httpReq := httptest.NewRequest(http.MethodPost, broker.URL()+"/gate/agy/authorize", bytes.NewReader(payload))
		httpReq.Host = broker.Addr()
		httpReq.Header.Set("Authorization", "Bearer "+broker.Token())
		rw := httptest.NewRecorder()
		serveAgyAuthorize(broker, policy, rw, httpReq)
		var out map[string]any
		if err := json.Unmarshal(rw.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	bashPolicy := newAgyGatePolicy([]string{bridge.NativeBash}, nil, []string{root}, "", false, false)
	if res := send(bashPolicy, "manage_task", map[string]any{"Action": "list"}); res["decision"] != "allow" {
		t.Fatalf("manage_task denied when NativeBash granted and !readOnly: %+v", res)
	}
	if res := send(bashPolicy, "update_steps", map[string]any{"steps": []any{}}); res["decision"] != "allow" {
		t.Fatalf("update_steps denied in autonomous mode: %+v", res)
	}

	readOnlyBashPolicy := newAgyGatePolicy([]string{bridge.NativeBash}, nil, []string{root}, "", true, false)
	if res := send(readOnlyBashPolicy, "manage_task", map[string]any{"Action": "list"}); res["decision"] != "deny" {
		t.Fatalf("manage_task allowed when readOnly=true: %+v", res)
	}
	if res := send(readOnlyBashPolicy, "update_steps", map[string]any{"steps": []any{}}); res["decision"] != "allow" {
		t.Fatalf("update_steps denied when readOnly=true in autonomous mode: %+v", res)
	}

	noBashPolicy := newAgyGatePolicy([]string{bridge.NativeRead}, nil, []string{root}, "", false, false)
	if res := send(noBashPolicy, "manage_task", map[string]any{"Action": "list"}); res["decision"] != "deny" {
		t.Fatalf("manage_task allowed without NativeBash: %+v", res)
	}
}
