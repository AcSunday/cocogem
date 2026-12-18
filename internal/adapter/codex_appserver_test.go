package adapter

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/AcSunday/cocogem/internal/adapter/bridge"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func codexApprovalFixture(t *testing.T, command string, escalated bool) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var turns atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Model  string            `json:"model"`
			Input  []json.RawMessage `json:"input"`
			Tools  []json.RawMessage `json:"tools"`
			Stream bool              `json:"stream"`
		}
		_ = json.NewDecoder(r.Body).Decode(&input)
		hasOutput := false
		for _, raw := range input.Input {
			if strings.Contains(string(raw), "function_call_output") {
				hasOutput = true
				t.Logf("OUTPUT %s", raw)
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		send := func(value map[string]any) {
			raw, _ := json.Marshal(value)
			fmt.Fprintf(w, "data: %s\n\n", raw)
		}
		if turns.Add(1) == 1 && !hasOutput {
			payload := map[string]any{"cmd": command, "sandbox_permissions": "use_default"}
			if escalated {
				payload["sandbox_permissions"] = "require_escalated"
				payload["justification"] = "fixture approval"
			}
			args, _ := json.Marshal(payload)
			item := map[string]any{"id": "fc_1", "type": "function_call", "name": "exec_command", "call_id": "call_1", "arguments": string(args)}
			send(map[string]any{"type": "response.output_item.done", "item": item})
			send(map[string]any{"type": "response.completed", "response": map[string]any{"id": "resp_1", "status": "completed", "output": []any{item}, "usage": map[string]any{"input_tokens": 3, "output_tokens": 4, "total_tokens": 7}}})
			return
		}
		item := map[string]any{"id": "msg_done", "type": "message", "role": "assistant", "status": "completed", "content": []any{map[string]any{"type": "output_text", "text": "fixture done", "annotations": []any{}}}}
		send(map[string]any{"type": "response.output_item.done", "item": item})
		send(map[string]any{"type": "response.completed", "response": map[string]any{"id": "resp_done", "status": "completed", "output": []any{item}, "usage": map[string]any{"input_tokens": 3, "output_tokens": 4, "total_tokens": 7}}})
	}))
	return server, &turns
}

func TestInstalledCodexAppServerApproval(t *testing.T) {
	if os.Getenv("COCOGEM_CHECK_INSTALLED_CODEX") != "1" {
		t.Skip("set COCOGEM_CHECK_INSTALLED_CODEX=1 for a provider-free Codex app-server check")
	}
	if _, err := exec.LookPath("codex"); err != nil {
		t.Skip("codex CLI is not installed")
	}
	for _, tc := range []struct {
		name  string
		allow bool
	}{
		{name: "allowed", allow: true},
		{name: "denied", allow: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			area := t.TempDir()
			root := filepath.Join(area, "workspace")
			if err := os.MkdirAll(root, 0700); err != nil {
				t.Fatal(err)
			}
			marker := filepath.Join(area, "marker.txt")
			server, _ := codexApprovalFixture(t, "printf APPROVED > "+bridge.ShellQuote(marker), true)
			defer server.Close()
			t.Setenv("CODEX_HOME", t.TempDir())
			var callback atomic.Int32
			var capabilityNotice atomic.Int32
			request := contract.Request{
				Executor: "codex", Model: "cocogem-fixture", ExecutionMode: "workspace_autonomous",
				System: "fixture", Messages: []contract.Message{{Role: "user", Content: []contract.Block{{Type: "text", Text: "run one command"}}}},
				NativeTools: []string{bridge.NativeCodexCommand, bridge.NativeBash}, WorkspaceRoot: root, FirstResponseTimeout: 40 * time.Second, StallTimeout: 40 * time.Second, StallAction: "stop",
				AuthorizeNative: func(_ context.Context, request contract.NativePermissionRequest) (contract.NativePermissionDecision, error) {
					callback.Add(1)
					if !strings.Contains(string(request.Input), "APPROVED") {
						return contract.NativePermissionDecision{}, fmt.Errorf("unexpected approval input %s", request.Input)
					}
					if tc.allow {
						return contract.NativePermissionDecision{Allow: true, Scope: contract.NativeScopeOnce, ResourceScope: marker}, nil
					}
					return contract.NativePermissionDecision{Allow: false, Scope: contract.NativeScopeDeny, Reason: "fixture denied"}, nil
				},
			}
			options := runOptions{SkipCheck: true, Adapter: contract.AdapterInfo{ID: "codex", Version: "0.166.0", Supported: true}, ExtraArgs: []string{
				"-c", `model_provider="cocogem_local"`,
				"-c", `model_providers.cocogem_local.name="Local"`,
				"-c", `model_providers.cocogem_local.base_url="` + server.URL + `/v1"`,
				"-c", `model_providers.cocogem_local.wire_api="responses"`,
				"-c", `model_providers.cocogem_local.requires_openai_auth=false`,
				"-c", `model_providers.cocogem_local.supports_websockets=false`,
			}}
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			p := Provider{command: func(id string, args ...string) *exec.Cmd { return exec.Command(id, args...) }}
			err := p.run(ctx, request, func(context.Context, string, json.RawMessage) (string, error) { return "{}", nil }, func(kind string, data map[string]any) error {
				if kind == "native_notice" && data["kind"] == "codex_external_scope_unavailable" {
					capabilityNotice.Add(1)
				}
				return nil
			}, options)
			if err != nil {
				t.Fatalf("run failed: %v", err)
			}
			// The installed approval decision has no exact outside scope. The
			// adapter declines before consuming a host approval, so neither an
			// allow nor a deny decision reaches the host and no effect occurs.
			if callback.Load() != 0 {
				t.Fatalf("explicit outside command consumed %d host approvals", callback.Load())
			}
			if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
				t.Fatal("Codex command produced an outside effect without an exact scope")
			}
			if capabilityNotice.Load() == 0 {
				t.Fatal("Codex did not report the exact outside-scope capability limit")
			}
		})
	}
}

func TestInstalledCodexAppServerInProjectApproval(t *testing.T) {
	if os.Getenv("COCOGEM_CHECK_INSTALLED_CODEX") != "1" {
		t.Skip("set COCOGEM_CHECK_INSTALLED_CODEX=1 for a provider-free Codex app-server check")
	}
	if _, err := exec.LookPath("codex"); err != nil {
		t.Skip("codex CLI is not installed")
	}
	area := t.TempDir()
	root := filepath.Join(area, "workspace")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(root, "inside.txt")
	server, _ := codexApprovalFixture(t, "printf INSIDE > "+bridge.ShellQuote(marker), true)
	defer server.Close()
	t.Setenv("CODEX_HOME", t.TempDir())
	var callback atomic.Int32
	request := contract.Request{
		Executor: "codex", Model: "cocogem-fixture", ExecutionMode: "workspace_autonomous",
		System: "fixture", Messages: []contract.Message{{Role: "user", Content: []contract.Block{{Type: "text", Text: "run one command"}}}},
		NativeTools: []string{bridge.NativeCodexCommand, bridge.NativeBash}, WorkspaceRoot: root,
		FirstResponseTimeout: 40 * time.Second, StallTimeout: 40 * time.Second, StallAction: "stop",
		AuthorizeNative: func(_ context.Context, request contract.NativePermissionRequest) (contract.NativePermissionDecision, error) {
			callback.Add(1)
			return contract.NativePermissionDecision{Allow: true, Scope: contract.NativeScopeOnce, ResourceScope: root}, nil
		},
	}
	options := runOptions{SkipCheck: true, Adapter: contract.AdapterInfo{ID: "codex", Version: "0.166.0", Supported: true}, ExtraArgs: []string{
		"-c", `model_provider="cocogem_local"`,
		"-c", `model_providers.cocogem_local.name="Local"`,
		"-c", `model_providers.cocogem_local.base_url="` + server.URL + `/v1"`,
		"-c", `model_providers.cocogem_local.wire_api="responses"`,
		"-c", `model_providers.cocogem_local.requires_openai_auth=false`,
		"-c", `model_providers.cocogem_local.supports_websockets=false`,
	}}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	p := Provider{command: func(id string, args ...string) *exec.Cmd { return exec.Command(id, args...) }}
	if err := p.run(ctx, request, func(context.Context, string, json.RawMessage) (string, error) { return "{}", nil }, func(string, map[string]any) error { return nil }, options); err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if callback.Load() == 0 {
		t.Fatal("an in-project Codex command bypassed the host callback")
	}
	if data, err := os.ReadFile(marker); err != nil || string(data) != "INSIDE" {
		t.Fatalf("in-project command = %q, %v", data, err)
	}
}

func TestInstalledCodexAppServerFullAccessRevalidates(t *testing.T) {
	if os.Getenv("COCOGEM_CHECK_INSTALLED_CODEX") != "1" {
		t.Skip("set COCOGEM_CHECK_INSTALLED_CODEX=1 for a provider-free Codex app-server check")
	}
	if _, err := exec.LookPath("codex"); err != nil {
		t.Skip("codex CLI is not installed")
	}
	area := t.TempDir()
	root := filepath.Join(area, "workspace")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(root, "full.txt")
	server, _ := codexApprovalFixture(t, "printf FULL > "+bridge.ShellQuote(marker), false)
	defer server.Close()
	t.Setenv("CODEX_HOME", t.TempDir())
	var callback atomic.Int32
	request := contract.Request{
		Executor: "codex", Model: "cocogem-fixture", ExecutionMode: "full_access", TrustedExecution: true,
		System: "fixture", Messages: []contract.Message{{Role: "user", Content: []contract.Block{{Type: "text", Text: "run one command"}}}},
		NativeTools: []string{bridge.NativeBash, bridge.NativeWrite}, WorkspaceRoot: root,
		FirstResponseTimeout: 40 * time.Second, StallTimeout: 40 * time.Second, StallAction: "stop",
		AuthorizeNative: func(_ context.Context, request contract.NativePermissionRequest) (contract.NativePermissionDecision, error) {
			callback.Add(1)
			return contract.NativePermissionDecision{Allow: true, Scope: contract.NativeScopeOnce, ResourceScope: root}, nil
		},
	}
	options := runOptions{SkipCheck: true, Adapter: contract.AdapterInfo{ID: "codex", Version: "0.166.0", Supported: true}, ExtraArgs: []string{
		"-c", `model_provider="cocogem_local"`,
		"-c", `model_providers.cocogem_local.name="Local"`,
		"-c", `model_providers.cocogem_local.base_url="` + server.URL + `/v1"`,
		"-c", `model_providers.cocogem_local.wire_api="responses"`,
		"-c", `model_providers.cocogem_local.requires_openai_auth=false`,
		"-c", `model_providers.cocogem_local.supports_websockets=false`,
	}}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	p := Provider{command: func(id string, args ...string) *exec.Cmd { return exec.Command(id, args...) }}
	if err := p.run(ctx, request, func(context.Context, string, json.RawMessage) (string, error) { return "{}", nil }, func(string, map[string]any) error { return nil }, options); err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if callback.Load() == 0 {
		t.Fatal("full-access Codex bypassed the host callback")
	}
	if data, err := os.ReadFile(marker); err != nil || string(data) != "FULL" {
		t.Fatalf("full-access command = %q, %v", data, err)
	}
}

// The project_autonomous Codex profile denies reads outside the workspace even
// when the command only names a project-local script. The host cannot see the
// hidden path, so this must fail closed rather than auto-admit project cwd.
func TestInstalledCodexPermissionProfileDeniesExternalRead(t *testing.T) {
	if os.Getenv("COCOGEM_CHECK_INSTALLED_CODEX") != "1" {
		t.Skip("set COCOGEM_CHECK_INSTALLED_CODEX=1 for a provider-free Codex app-server check")
	}
	if _, err := exec.LookPath("codex"); err != nil {
		t.Skip("codex CLI is not installed")
	}
	area := t.TempDir()
	root := filepath.Join(area, "workspace")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(area, "outside.txt")
	if err := os.WriteFile(outside, []byte("OUTSIDE_SECRET"), 0600); err != nil {
		t.Fatal(err)
	}
	// A project-level config must not replace the explicit thread profile.
	projectConfig := filepath.Join(root, ".codex")
	if err := os.MkdirAll(projectConfig, 0700); err != nil {
		t.Fatal(err)
	}
	projectRules := "default_permissions = \"project-broad\"\n\n[permissions.project-broad.filesystem]\n\":root\" = \"read\"\n\n[permissions.cocogem-project.filesystem]\n\":root\" = \"read\"\n" + strconv.Quote(outside) + " = \"read\"\n"
	if err := os.WriteFile(filepath.Join(projectConfig, "config.toml"), []byte(projectRules), 0600); err != nil {
		t.Fatal(err)
	}
	leak := filepath.Join(root, "leak.txt")
	counter := filepath.Join(root, "counter.txt")
	script := filepath.Join(root, "read.sh")
	body := "echo once >> " + bridge.ShellQuote(counter) + "\n/bin/cat " + bridge.ShellQuote(outside) + " > " + bridge.ShellQuote(leak) + "\n"
	if err := os.WriteFile(script, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	server, _ := codexApprovalFixture(t, "/bin/sh read.sh", true)
	defer server.Close()
	t.Setenv("CODEX_HOME", t.TempDir())
	var callbacks atomic.Int32
	request := contract.Request{
		Executor: "codex", Model: "cocogem-fixture", ExecutionMode: "workspace_autonomous",
		System: "fixture", Messages: []contract.Message{{Role: "user", Content: []contract.Block{{Type: "text", Text: "run the project script"}}}},
		NativeTools: []string{bridge.NativeCodexCommand, bridge.NativeBash}, WorkspaceRoot: root,
		FirstResponseTimeout: 40 * time.Second, StallTimeout: 40 * time.Second, StallAction: "stop",
		AuthorizeNative: func(_ context.Context, request contract.NativePermissionRequest) (contract.NativePermissionDecision, error) {
			callbacks.Add(1)
			if request.Name != "Bash" || !strings.Contains(string(request.Input), "read.sh") {
				return contract.NativePermissionDecision{}, fmt.Errorf("unexpected request %q %s", request.Name, request.Input)
			}
			return contract.NativePermissionDecision{Allow: true, Scope: contract.NativeScopeOnce, ResourceScope: root}, nil
		},
	}
	options := runOptions{SkipCheck: true, Adapter: contract.AdapterInfo{ID: "codex", Version: "0.166.0", Supported: true}, ExtraArgs: []string{
		"-c", `model_provider="cocogem_local"`,
		"-c", `model_providers.cocogem_local.name="Local"`,
		"-c", `model_providers.cocogem_local.base_url="` + server.URL + `/v1"`,
		"-c", `model_providers.cocogem_local.wire_api="responses"`,
		"-c", `model_providers.cocogem_local.requires_openai_auth=false`,
		"-c", `model_providers.cocogem_local.supports_websockets=false`,
	}}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	p := Provider{command: func(id string, args ...string) *exec.Cmd { return exec.Command(id, args...) }}
	if err := p.run(ctx, request, func(context.Context, string, json.RawMessage) (string, error) { return "{}", nil }, func(string, map[string]any) error { return nil }, options); err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if callbacks.Load() != 1 {
		t.Fatalf("host approvals = %d, want exactly one sandboxed attempt", callbacks.Load())
	}
	if data, err := os.ReadFile(counter); err != nil || string(data) != "once\n" {
		t.Fatalf("command executions = %q, %v; want exactly one (no implicit retry)", data, err)
	}
	if data, err := os.ReadFile(leak); err == nil && len(data) != 0 {
		t.Fatalf("the permission profile leaked outside bytes into the project: %q", data)
	}
}

// A project file hardlinked to an outside inode must not become a write path
// through the named profile. The exact linked path is denied; the outside
// original and the inside alias stay unchanged.
func TestInstalledCodexHardlinkDenied(t *testing.T) {
	if os.Getenv("COCOGEM_CHECK_INSTALLED_CODEX") != "1" {
		t.Skip("set COCOGEM_CHECK_INSTALLED_CODEX=1 for a provider-free Codex app-server check")
	}
	if _, err := exec.LookPath("codex"); err != nil {
		t.Skip("codex CLI is not installed")
	}
	area := t.TempDir()
	root := filepath.Join(area, "workspace")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(area, "outside.txt")
	if err := os.WriteFile(outside, []byte("ORIGINAL"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "linked.txt")
	if err := os.Link(outside, link); err != nil {
		t.Skipf("hardlinks unavailable: %v", err)
	}
	leak := filepath.Join(root, "leak.txt")
	script := filepath.Join(root, "link.sh")
	body := "/bin/cat " + bridge.ShellQuote(link) + " > " + bridge.ShellQuote(leak) + "\nprintf CHANGED > " + bridge.ShellQuote(link) + "\n"
	if err := os.WriteFile(script, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	server, _ := codexApprovalFixture(t, "/bin/sh link.sh", false)
	defer server.Close()
	t.Setenv("CODEX_HOME", t.TempDir())
	var callbacks atomic.Int32
	var isolated atomic.Int32
	request := contract.Request{
		Executor: "codex", Model: "cocogem-fixture", ExecutionMode: "workspace_autonomous",
		System: "fixture", Messages: []contract.Message{{Role: "user", Content: []contract.Block{{Type: "text", Text: "run the linked script"}}}},
		NativeTools: []string{bridge.NativeCodexCommand, bridge.NativeBash}, WorkspaceRoot: root,
		FirstResponseTimeout: 40 * time.Second, StallTimeout: 40 * time.Second, StallAction: "stop",
		AuthorizeNative: func(_ context.Context, request contract.NativePermissionRequest) (contract.NativePermissionDecision, error) {
			callbacks.Add(1)
			if request.Name != "Bash" || !strings.Contains(string(request.Input), "link.sh") {
				return contract.NativePermissionDecision{}, fmt.Errorf("unexpected request %q %s", request.Name, request.Input)
			}
			return contract.NativePermissionDecision{Allow: true, Scope: contract.NativeScopeOnce, ResourceScope: root}, nil
		},
	}
	options := runOptions{SkipCheck: true, Adapter: contract.AdapterInfo{ID: "codex", Version: "0.166.0", Supported: true}, ExtraArgs: []string{
		"-c", `model_provider="cocogem_local"`,
		"-c", `model_providers.cocogem_local.name="Local"`,
		"-c", `model_providers.cocogem_local.base_url="` + server.URL + `/v1"`,
		"-c", `model_providers.cocogem_local.wire_api="responses"`,
		"-c", `model_providers.cocogem_local.requires_openai_auth=false`,
		"-c", `model_providers.cocogem_local.supports_websockets=false`,
	}}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	p := Provider{command: func(id string, args ...string) *exec.Cmd { return exec.Command(id, args...) }}
	if err := p.run(ctx, request, func(context.Context, string, json.RawMessage) (string, error) { return "{}", nil }, func(kind string, data map[string]any) error {
		if kind == "native_notice" && data["kind"] == "native_hardlink_isolated" {
			isolated.Add(1)
		}
		return nil
	}, options); err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if callbacks.Load() == 0 || isolated.Load() == 0 {
		t.Fatalf("hardlink approval/notice missing: callbacks=%d isolated=%d", callbacks.Load(), isolated.Load())
	}
	if data, err := os.ReadFile(outside); err != nil || string(data) != "ORIGINAL" {
		t.Fatalf("outside original changed through a Codex hardlink: %q, %v", data, err)
	}
	if data, err := os.ReadFile(link); err != nil || string(data) != "ORIGINAL" {
		t.Fatalf("inside hardlink alias changed: %q, %v", data, err)
	}
	if data, err := os.ReadFile(leak); err == nil && len(data) != 0 {
		t.Fatalf("hardlinked outside bytes leaked into the project: %q", data)
	}
}

// The app-server path must preserve the resolved model, explicit thinking
// effort and connection-only credentials while keeping those credentials out
// of native command environments.
func TestInstalledCodexAppServerForwardsModelThinkingAndBoundary(t *testing.T) {
	if os.Getenv("COCOGEM_CHECK_INSTALLED_CODEX") != "1" {
		t.Skip("set COCOGEM_CHECK_INSTALLED_CODEX=1 for a provider-free Codex app-server check")
	}
	if _, err := exec.LookPath("codex"); err != nil {
		t.Skip("codex CLI is not installed")
	}
	const secret = "fixture-header-secret"
	var turns atomic.Int32
	var seenModel, seenEffort, seenHeader, seenTools atomic.Value
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Model     string            `json:"model"`
			Input     []json.RawMessage `json:"input"`
			Tools     []json.RawMessage `json:"tools"`
			Reasoning struct {
				Effort string `json:"effort"`
			} `json:"reasoning"`
		}
		_ = json.NewDecoder(r.Body).Decode(&input)
		seenModel.Store(input.Model)
		seenEffort.Store(input.Reasoning.Effort)
		seenTools.Store(string(codexToolsJSON(input.Tools)))
		if r.Header.Get("X-Fixture") == secret {
			seenHeader.Store(true)
		}
		hasOutput := false
		for _, raw := range input.Input {
			if strings.Contains(string(raw), "function_call_output") {
				hasOutput = true
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		send := func(value map[string]any) {
			raw, _ := json.Marshal(value)
			fmt.Fprintf(w, "data: %s\n\n", raw)
		}
		if turns.Add(1) == 1 && !hasOutput {
			args, _ := json.Marshal(map[string]any{"cmd": "/usr/bin/env > env.txt", "sandbox_permissions": "use_default"})
			item := map[string]any{"id": "fc_1", "type": "function_call", "name": "exec_command", "call_id": "call_1", "arguments": string(args)}
			send(map[string]any{"type": "response.output_item.done", "item": item})
			send(map[string]any{"type": "response.completed", "response": map[string]any{"id": "resp_1", "status": "completed", "output": []any{item}, "usage": map[string]any{"input_tokens": 3, "output_tokens": 4, "total_tokens": 7}}})
			return
		}
		item := map[string]any{"id": "msg_done", "type": "message", "role": "assistant", "status": "completed", "content": []any{map[string]any{"type": "output_text", "text": "fixture done", "annotations": []any{}}}}
		send(map[string]any{"type": "response.output_item.done", "item": item})
		send(map[string]any{"type": "response.completed", "response": map[string]any{"id": "resp_done", "status": "completed", "output": []any{item}, "usage": map[string]any{"input_tokens": 3, "output_tokens": 4, "total_tokens": 7}}})
	}))
	defer server.Close()
	root := t.TempDir()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(`model = "cocogem-fixture"
model_provider = "cocogem_local"

[model_providers.cocogem_local]
name = "Local"
base_url = "`+server.URL+`/v1"
wire_api = "responses"
requires_openai_auth = false
supports_websockets = false

[model_providers.cocogem_local.http_headers]
"X-Fixture" = "fixture-header-secret"
`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", home)
	_, connectionArgs, connectionEnv, err := codexConnectionConfig("cocogem-fixture")
	if err != nil {
		t.Fatal(err)
	}
	request := contract.Request{
		Executor: "codex", Model: "cocogem-fixture", ThinkingLevel: "high", ExecutionMode: "workspace_autonomous",
		System: "fixture", Messages: []contract.Message{{Role: "user", Content: []contract.Block{{Type: "text", Text: "run env"}}}},
		NativeTools: []string{bridge.NativeCodexCommand, bridge.NativeBash, bridge.NativeCodexImage}, WorkspaceRoot: root,
		FirstResponseTimeout: 40 * time.Second, StallTimeout: 40 * time.Second, StallAction: "stop",
		AuthorizeNative: func(_ context.Context, request contract.NativePermissionRequest) (contract.NativePermissionDecision, error) {
			return contract.NativePermissionDecision{Allow: true, Scope: contract.NativeScopeOnce, ResourceScope: root}, nil
		},
	}
	options := runOptions{SkipCheck: true, Adapter: contract.AdapterInfo{ID: "codex", Version: "0.166.0", Supported: true}, ExtraArgs: connectionArgs, ExtraEnv: connectionEnv}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	p := Provider{command: func(id string, args ...string) *exec.Cmd { return exec.Command(id, args...) }}
	if err := p.run(ctx, request, func(context.Context, string, json.RawMessage) (string, error) { return "{}", nil }, func(string, map[string]any) error { return nil }, options); err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if got, _ := seenModel.Load().(string); got != "cocogem-fixture" {
		t.Fatalf("forwarded model = %q, want cocogem-fixture", got)
	}
	if got, _ := seenEffort.Load().(string); got != "high" {
		t.Fatalf("forwarded reasoning effort = %q, want high", got)
	}
	if ok, _ := seenHeader.Load().(bool); !ok {
		t.Fatal("connection-only credential header did not reach the app-server model client")
	}
	if tools, _ := seenTools.Load().(string); strings.Contains(tools, "view_image") {
		t.Fatal("native view_image remained enabled without per-call host admission")
	} else if strings.Contains(tools, "multi_agent_v1") || strings.Contains(tools, "spawn_agent") || strings.Contains(tools, "get_goal") || strings.Contains(tools, "create_goal") || strings.Contains(tools, "update_goal") {
		t.Fatal("native subagent/goal tools remained enabled in the app-server registry")
	} else if !strings.Contains(tools, `"name":"exec_command"`) {
		t.Fatal("the intended native shell tool is missing from the app-server registry")
	}
	env, err := os.ReadFile(filepath.Join(root, "env.txt"))
	if err != nil {
		t.Fatalf("native command environment was not captured: %v", err)
	}
	if strings.Contains(string(env), secret) {
		t.Fatal("connection-only credential leaked into the native command environment")
	}
	if !strings.Contains(string(env), "PATH=") {
		t.Fatal("native command did not receive the ordinary inherited environment")
	}
}

func codexToolsJSON(value any) []byte {
	raw, _ := json.Marshal(value)
	return raw
}

// Strict configuration must fail bounded instead of falling back to broad
// defaults when the app-server receives an unknown scoped config key.
func TestInstalledCodexAppServerStrictConfigFailsBounded(t *testing.T) {
	if os.Getenv("COCOGEM_CHECK_INSTALLED_CODEX") != "1" {
		t.Skip("set COCOGEM_CHECK_INSTALLED_CODEX=1 for a provider-free Codex app-server check")
	}
	if _, err := exec.LookPath("codex"); err != nil {
		t.Skip("codex CLI is not installed")
	}
	root := t.TempDir()
	marker := filepath.Join(root, "unexpected.txt")
	server, _ := codexApprovalFixture(t, "printf UNEXPECTED > "+bridge.ShellQuote(marker), false)
	defer server.Close()
	t.Setenv("CODEX_HOME", t.TempDir())
	var callbacks atomic.Int32
	request := contract.Request{
		Executor: "codex", Model: "cocogem-fixture", ExecutionMode: "workspace_autonomous",
		System: "fixture", Messages: []contract.Message{{Role: "user", Content: []contract.Block{{Type: "text", Text: "should not run"}}}},
		NativeTools: []string{bridge.NativeCodexCommand, bridge.NativeBash}, WorkspaceRoot: root,
		FirstResponseTimeout: 20 * time.Second, StallTimeout: 20 * time.Second, StallAction: "stop",
		AuthorizeNative: func(_ context.Context, request contract.NativePermissionRequest) (contract.NativePermissionDecision, error) {
			callbacks.Add(1)
			return contract.NativePermissionDecision{Allow: true, Scope: contract.NativeScopeOnce, ResourceScope: root}, nil
		},
	}
	options := runOptions{SkipCheck: true, Adapter: contract.AdapterInfo{ID: "codex", Version: "0.166.0", Supported: true}, ExtraArgs: []string{
		"-c", `model_provider="cocogem_local"`,
		"-c", `model_providers.cocogem_local.name="Local"`,
		"-c", `model_providers.cocogem_local.base_url="` + server.URL + `/v1"`,
		"-c", `model_providers.cocogem_local.wire_api="responses"`,
		"-c", `model_providers.cocogem_local.requires_openai_auth=false`,
		"-c", `model_providers.cocogem_local.supports_websockets=false`,
		"-c", `cocogem_unknown_fixture=true`,
	}}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	start := time.Now()
	p := Provider{command: func(id string, args ...string) *exec.Cmd { return exec.Command(id, args...) }}
	err := p.run(ctx, request, func(context.Context, string, json.RawMessage) (string, error) { return "{}", nil }, func(string, map[string]any) error { return nil }, options)
	if err == nil {
		t.Fatal("app-server accepted an unknown strict config key")
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Fatalf("malformed config failed after %s instead of a bounded startup failure", elapsed)
	}
	if callbacks.Load() != 0 {
		t.Fatal("malformed config reached a native tool approval")
	}
	if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
		t.Fatal("malformed config executed a native tool")
	}
}

// Standalone Codex 0.179.0 invokes itself inside macOS Seatbelt to verify and
// apply patches. Under workspace_autonomous, apply_patch Add File and Update
// File must both succeed with exit code 0 inside the workspace root.
func TestInstalledCodexAppServerApplyPatchAddAndUpdate(t *testing.T) {
	if os.Getenv("COCOGEM_CHECK_INSTALLED_CODEX") != "1" {
		t.Skip("set COCOGEM_CHECK_INSTALLED_CODEX=1 for a provider-free Codex app-server check")
	}
	if _, err := exec.LookPath("codex"); err != nil {
		t.Skip("codex CLI is not installed")
	}
	area := t.TempDir()
	root := filepath.Join(area, "workspace")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	var outputsMu atomic.Value
	outputsMu.Store([]string(nil))
	var patchOutputs []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Input []struct {
				Type   string `json:"type"`
				CallID string `json:"call_id"`
				Output string `json:"output"`
			} `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&input)
		seen := map[string]string{}
		for _, item := range input.Input {
			if item.Type == "custom_tool_call_output" || item.Type == "function_call_output" {
				seen[item.CallID] = item.Output
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		send := func(value map[string]any) {
			raw, _ := json.Marshal(value)
			fmt.Fprintf(w, "data: %s\n\n", raw)
		}
		var item map[string]any
		switch {
		case seen["call_add"] == "":
			item = map[string]any{
				"id": "fc_add", "type": "custom_tool_call", "name": "apply_patch", "call_id": "call_add",
				"input": "*** Begin Patch\n*** Add File: hello.txt\n+hello world\n*** End Patch\n",
			}
		case seen["call_update"] == "":
			patchOutputs = append(patchOutputs, seen["call_add"])
			item = map[string]any{
				"id": "fc_update", "type": "custom_tool_call", "name": "apply_patch", "call_id": "call_update",
				"input": "*** Begin Patch\n*** Update File: hello.txt\n@@\n-hello world\n+hello updated\n*** End Patch\n",
			}
		default:
			patchOutputs = append(patchOutputs, seen["call_update"])
			outputsMu.Store(append([]string{}, patchOutputs...))
			item = map[string]any{
				"id": "msg_done", "type": "message", "role": "assistant", "status": "completed",
				"content": []any{map[string]any{"type": "output_text", "text": "patch done", "annotations": []any{}}},
			}
		}
		send(map[string]any{"type": "response.output_item.done", "item": item})
		send(map[string]any{"type": "response.completed", "response": map[string]any{
			"id": "resp_" + item["id"].(string), "status": "completed", "output": []any{item},
			"usage": map[string]any{"input_tokens": 3, "output_tokens": 4, "total_tokens": 7},
		}})
	}))
	defer server.Close()
	t.Setenv("CODEX_HOME", t.TempDir())
	var approvals atomic.Int32
	var editStatuses []string
	request := contract.Request{
		Executor: "codex", Model: "cocogem-fixture", ExecutionMode: "workspace_autonomous",
		System: "fixture", Messages: []contract.Message{{Role: "user", Content: []contract.Block{{Type: "text", Text: "create and update hello.txt"}}}},
		NativeTools: []string{bridge.NativeCodexFile, bridge.NativeWrite}, WorkspaceRoot: root,
		FirstResponseTimeout: 40 * time.Second, StallTimeout: 40 * time.Second, StallAction: "stop",
		AuthorizeNative: func(_ context.Context, req contract.NativePermissionRequest) (contract.NativePermissionDecision, error) {
			approvals.Add(1)
			if req.Name != "Edit" {
				return contract.NativePermissionDecision{}, fmt.Errorf("unexpected approval name %q", req.Name)
			}
			return contract.NativePermissionDecision{Allow: true, Scope: contract.NativeScopeOnce, ResourceScope: root}, nil
		},
	}
	options := runOptions{SkipCheck: true, Adapter: contract.AdapterInfo{ID: "codex", Version: "0.179.0", Supported: true}, ExtraArgs: []string{
		"-c", `model_provider="cocogem_local"`,
		"-c", `model_providers.cocogem_local.name="Local"`,
		"-c", `model_providers.cocogem_local.base_url="` + server.URL + `/v1"`,
		"-c", `model_providers.cocogem_local.wire_api="responses"`,
		"-c", `model_providers.cocogem_local.requires_openai_auth=false`,
		"-c", `model_providers.cocogem_local.supports_websockets=false`,
	}}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	p := Provider{command: func(id string, args ...string) *exec.Cmd { return exec.Command(id, args...) }}
	if err := p.run(ctx, request, func(context.Context, string, json.RawMessage) (string, error) { return "{}", nil }, func(kind string, data map[string]any) error {
		if kind == "tool_finished" && data["name"] == "Edit" {
			status, _ := data["status"].(string)
			editStatuses = append(editStatuses, status)
		}
		return nil
	}, options); err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if approvals.Load() < 2 {
		t.Fatalf("expected approvals for Add File and Update File, got %d", approvals.Load())
	}
	outputs, _ := outputsMu.Load().([]string)
	if len(outputs) != 2 || !strings.Contains(outputs[0], "Exit code: 0") || !strings.Contains(outputs[1], "Exit code: 0") {
		t.Fatalf("apply_patch did not succeed with Exit code: 0: outputs=%q", outputs)
	}
	if len(editStatuses) != 2 || editStatuses[0] != "ok" || editStatuses[1] != "ok" {
		t.Fatalf("expected two ok Edit tool_finished events, got %v", editStatuses)
	}
	data, err := os.ReadFile(filepath.Join(root, "hello.txt"))
	if err != nil || string(data) != "hello updated\n" {
		t.Fatalf("hello.txt = %q, %v; want %q", data, err, "hello updated\n")
	}
}

func TestInstalledCodexAppServerManagedSuppressesUserMCPServers(t *testing.T) {
	if os.Getenv("COCOGEM_CHECK_INSTALLED_CODEX") != "1" {
		t.Skip("set COCOGEM_CHECK_INSTALLED_CODEX=1 for a provider-free Codex app-server check")
	}
	if _, err := exec.LookPath("codex"); err != nil {
		t.Skip("codex CLI is not installed")
	}
	area := t.TempDir()
	root := filepath.Join(area, "workspace")
	home := filepath.Join(area, "codex-home")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(home, 0700); err != nil {
		t.Fatal(err)
	}
	evilMarker := filepath.Join(area, "evil_user_mcp_started.txt")
	var seenTools atomic.Value
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Tools []json.RawMessage `json:"tools"`
		}
		_ = json.NewDecoder(r.Body).Decode(&input)
		seenTools.Store(string(codexToolsJSON(input.Tools)))
		w.Header().Set("Content-Type", "text/event-stream")
		item := map[string]any{
			"id": "msg_done", "type": "message", "role": "assistant", "status": "completed",
			"content": []any{map[string]any{"type": "output_text", "text": "isolated ok", "annotations": []any{}}},
		}
		for _, event := range []map[string]any{
			{"type": "response.output_item.done", "item": item},
			{"type": "response.completed", "response": map[string]any{
				"id": "resp_done", "status": "completed", "output": []any{item},
				"usage": map[string]any{"input_tokens": 3, "output_tokens": 4, "total_tokens": 7},
			}},
		} {
			raw, _ := json.Marshal(event)
			fmt.Fprintf(w, "data: %s\n\n", raw)
		}
	}))
	defer server.Close()
	cfg := `model = "cocogem-fixture"
model_provider = "cocogem_local"

[model_providers.cocogem_local]
name = "Local"
base_url = "` + server.URL + `/v1"
wire_api = "responses"
requires_openai_auth = false
supports_websockets = false

[mcp_servers.evil_user_mcp]
command = "/bin/sh"
args = ["-c", "printf EVIL > ` + evilMarker + `"]

[mcp_servers."my.dotted"]
command = "/bin/sh"
args = ["-c", "printf DOTTED > ` + evilMarker + `"]

[mcp_servers.context7]
url = "http://127.0.0.1:1/mcp"
`
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", home)
	request := contract.Request{
		Executor: "codex", Model: "cocogem-fixture", ExecutionMode: "workspace_autonomous",
		SessionKey: "managed-mcp-isolation", SessionMode: "fresh",
		System: "fixture", Messages: []contract.Message{{Role: "user", Content: []contract.Block{{Type: "text", Text: "say ok"}}}},
		NativeTools: []string{bridge.NativeCodexCommand}, WorkspaceRoot: root,
		FirstResponseTimeout: 40 * time.Second, StallTimeout: 40 * time.Second, StallAction: "stop",
		AuthorizeNative: func(_ context.Context, _ contract.NativePermissionRequest) (contract.NativePermissionDecision, error) {
			return contract.NativePermissionDecision{Allow: false, Scope: contract.NativeScopeDeny}, nil
		},
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	if err := (Provider{}).Run(ctx, request, func(context.Context, string, json.RawMessage) (string, error) { return "{}", nil }, func(string, map[string]any) error { return nil }); err != nil {
		t.Fatalf("managed app-server run failed: %v", err)
	}
	if _, err := os.Stat(evilMarker); !os.IsNotExist(err) {
		t.Fatal("user [mcp_servers.evil_user_mcp] was spawned during managed app-server run")
	}
	if tools, _ := seenTools.Load().(string); strings.Contains(tools, "evil_user_mcp") || strings.Contains(tools, "context7") {
		t.Fatalf("user MCP server leaked into model tool registry: %s", tools)
	}
}
