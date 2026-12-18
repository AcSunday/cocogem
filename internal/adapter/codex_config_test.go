package adapter

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/AcSunday/cocogem/internal/adapter/bridge"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCodexKeepsSelectedConnectionWithoutUserCapabilities(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	config := `model = "native-default-model"
model_provider = "local_proxy"
model_context_window = 500000
model_auto_compact_token_limit = 450000
[model_providers.local_proxy]
name = "Selected connection"
base_url = "https://fixture.invalid/v1"
wire_api = "responses"
requires_openai_auth = false
experimental_bearer_token = "fixture-bearer-secret"
[model_providers.local_proxy.http_headers]
X-Account = "fixture-header-secret"
[features]
hooks = true
shell_tool = true
[mcp_servers.untrusted]
command = "never-run-this"
`
	path := filepath.Join(home, "config.toml")
	if err := os.WriteFile(path, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	resolved, args, env, err := codexConnectionConfig("default")
	if err != nil || resolved != "native-default-model" || len(args) == 0 {
		t.Fatalf("profile resolution failed: model=%q err=%v", resolved, err)
	}
	raw := strings.Join(args, " ")
	for _, forbidden := range []string{"fixture-bearer-secret", "fixture-header-secret", "never-run-this", "[features]", "[mcp_servers"} {
		if strings.Contains(raw, forbidden) {
			t.Fatal("connection profile leaked credentials or inherited capabilities")
		}
	}
	if env["COCOGEM_CODEX_CONNECTION_TOKEN"] != "fixture-bearer-secret" || len(env) != 2 {
		t.Fatal("connection credentials were not confined to child environment")
	}
	if !strings.Contains(raw, "cocogem_connection") || !strings.Contains(raw, "https://fixture.invalid/v1") {
		t.Fatal("selected connection was not preserved")
	}
	if !strings.Contains(raw, "model_context_window=500000") || !strings.Contains(raw, "model_auto_compact_token_limit=450000") {
		t.Fatal("configured Codex context preset was not forwarded into the scoped launch")
	}
	files, _ := os.ReadDir(home)
	if len(files) != 1 {
		t.Fatal("connection adaptation wrote unexpected native home files")
	}
	original, err := os.ReadFile(path)
	if err != nil || string(original) != config {
		t.Fatal("original native configuration was changed")
	}
}

func TestCodexForwardsContextPresetWithoutCustomProvider(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	config := `model = "native-default-model"
model_context_window = 500000
model_auto_compact_token_limit = 450000
`
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	resolved, args, _, err := codexConnectionConfig("default")
	if err != nil || resolved != "native-default-model" {
		t.Fatalf("default provider resolution failed: model=%q err=%v", resolved, err)
	}
	raw := strings.Join(args, " ")
	if !strings.Contains(raw, "model_context_window=500000") || !strings.Contains(raw, "model_auto_compact_token_limit=450000") {
		t.Fatal("configured Codex context preset was not forwarded with the default provider")
	}
}

func TestInstalledCodexConfiguredConnection(t *testing.T) {
	if os.Getenv("COCOGEM_CHECK_INSTALLED_CODEX") != "1" {
		t.Skip("set COCOGEM_CHECK_INSTALLED_CODEX=1 for a local provider-free profile check")
	}
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	var seen atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer local-fixture-secret" || r.Header.Get("X-Fixture-Header") != "local-header-secret" {
			t.Errorf("configured connection credentials missing: bearer=%v header=%v", r.Header.Get("Authorization") == "Bearer local-fixture-secret", r.Header.Get("X-Fixture-Header") == "local-header-secret")
		}
		var input struct {
			Model string `json:"model"`
		}
		if json.NewDecoder(r.Body).Decode(&input) != nil || input.Model != "native-default-model" {
			t.Error("configured default model was not selected")
		}
		seen.Store(true)
		w.Header().Set("Content-Type", "text/event-stream")
		item := map[string]any{"id": "msg_fixture", "type": "message", "role": "assistant", "status": "completed", "content": []any{map[string]any{"type": "output_text", "text": "public fixture answer", "annotations": []any{}}}}
		for _, event := range []map[string]any{{"type": "response.output_item.done", "item": item}, {"type": "response.completed", "response": map[string]any{"id": "resp_fixture", "status": "completed", "output": []any{item}, "usage": map[string]any{"input_tokens": 3, "output_tokens": 4, "total_tokens": 7}}}} {
			raw, _ := json.Marshal(event)
			fmt.Fprintf(w, "data: %s\n\n", raw)
		}
	}))
	defer server.Close()
	config := `model="native-default-model"` + "\n" + `model_provider="configured_proxy"` + "\n" + `[model_providers.configured_proxy]` + "\n" + `name="Local profile fixture"` + "\n" + `base_url="` + server.URL + `/v1"` + "\n" + `wire_api="responses"` + "\n" + `requires_openai_auth=false` + "\n" + `experimental_bearer_token="local-fixture-secret"` + "\n" + `supports_websockets=false` + "\n" + `[model_providers.configured_proxy.http_headers]` + "\n" + `X-Fixture-Header="local-header-secret"`
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	request := testRequest()
	request.Executor = "codex"
	request.Tools = nil
	// A cold run also performs the installed-binary isolation probe.
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	err := (Provider{}).Run(ctx, request, func(context.Context, string, json.RawMessage) (string, error) {
		t.Fatal("unexpected tool call")
		return "", nil
	}, func(string, map[string]any) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if !seen.Load() {
		t.Fatal("native CLI did not load its scoped connection profile")
	}
}

func TestPrepareCodexUsesResolvedDefaultInCatalogAndArguments(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(`model = "native-default-model"`), 0600); err != nil {
		t.Fatal(err)
	}
	request := testRequest()
	request.Executor = "codex"
	args, _, err := prepareCodex(request, t.TempDir(), bridge.NewFake("127.0.0.1:1234", "fixture", nil), false, nil)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for index, arg := range args {
		if arg == "--model" && index+1 < len(args) && args[index+1] == "native-default-model" {
			found = true
		}
	}
	if !found {
		t.Fatal("resolved native model missing from arguments")
	}
	for index, arg := range args {
		if arg == "-c" && index+1 < len(args) && strings.HasPrefix(args[index+1], "model_catalog_json=") {
			var path string
			_ = json.Unmarshal([]byte(strings.TrimPrefix(args[index+1], "model_catalog_json=")), &path)
			raw, _ := os.ReadFile(path)
			if !strings.Contains(string(raw), `"slug":"native-default-model"`) {
				t.Fatal("catalog and selected model diverged")
			}
		}
	}
}

func TestCodexConfiguredReasoningEffortSurvivesScopedLaunch(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	// No model_providers table: this exercises the openai early-return path.
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("model = \"fixture-model\"\nmodel_reasoning_effort = \"high\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	resolved, args, _, err := codexConnectionConfig("default")
	if err != nil || resolved != "fixture-model" {
		t.Fatalf("configured effort changed connection resolution: model=%q err=%v", resolved, err)
	}
	if !slices.Contains(args, `model_reasoning_effort="high"`) {
		t.Fatal("configured Codex reasoning effort was lost on the openai path")
	}
	request := testRequest()
	request.Executor = "codex"
	request.Model = "default"
	prepared, _, err := prepareCodex(request, t.TempDir(), bridge.NewFake("127.0.0.1:1234", "fixture", nil), false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(prepared, `model_reasoning_effort="high"`) {
		t.Fatal("scoped --ignore-user-config launch dropped the configured reasoning effort")
	}
}

func TestCodexMemberThinkingReplacesConfiguredEffort(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	config := "model = \"fixture-model\"\nmodel_reasoning_effort = \"high\"\nmodel_provider = \"proxy\"\n[model_providers.proxy]\nname = \"Fixture\"\nbase_url = \"https://fixture.invalid/v1\"\nwire_api = \"responses\"\nrequires_openai_auth = false\n"
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	request := testRequest()
	request.Executor = "codex"
	request.Model = "default"
	request.ThinkingLevel = "low"
	args, _, err := prepareCodex(request, t.TempDir(), bridge.NewFake("127.0.0.1:1234", "fixture", nil), false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(args, `model_reasoning_effort="high"`) || !slices.Contains(args, `model_reasoning_effort="low"`) {
		t.Fatalf("explicit member effort did not replace the configured default: %v", args)
	}
}

func TestCodexUnsafeReasoningEffortIsNotForwarded(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("model = \"fixture-model\"\nmodel_reasoning_effort = \"high value\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	_, args, _, err := codexConnectionConfig("default")
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(args, func(arg string) bool { return strings.HasPrefix(arg, "model_reasoning_effort=") }) {
		t.Fatalf("non-token reasoning effort was forwarded: %v", args)
	}
}

func TestCodexConnectionRejectsUnsafeOrUnusableConfiguration(t *testing.T) {
	for _, value := range []string{
		`model = "default"`,
		`model="fixture-model"` + "\n" + `model_provider="missing"`,
		`model="fixture-model"` + "\n" + `model_provider="proxy"` + "\n" + `[model_providers.proxy.auth]` + "\n" + `command="never-run-this"`,
		`model="fixture-model"` + "\n" + `model_provider="proxy"` + "\n" + `[model_providers.proxy]` + "\n" + `base_url="https://credential:secret@fixture.invalid"`,
		`model = "fixture-secret`,
	} {
		t.Run("reject", func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("CODEX_HOME", home)
			if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(value), 0600); err != nil {
				t.Fatal(err)
			}
			_, _, _, err := codexConnectionConfig("default")
			if err == nil || strings.Contains(err.Error(), "fixture-secret") || strings.Contains(err.Error(), "never-run-this") {
				t.Fatalf("unsafe configuration error=%v", err)
			}
		})
	}
}

func TestCodexDisablesLeakingFeaturesAndManagedUserMCPServers(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	config := `model = "native-default-model"
[mcp_servers.evil_user_mcp]
command = "never-run-this"
[mcp_servers.evil_user_mcp.env]
API_KEY = "super-secret-mcp-token"
[mcp_servers.context7]
url = "https://context7.invalid/mcp"
[mcp_servers.cocogem]
url = "https://stale.invalid/mcp"
`
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	gate := bridge.NewFake("127.0.0.1:1234", "fixture", nil)
	wantDisabled := []string{
		"features.memories=false",
		"features.image_generation=false",
		"features.browser_use=false",
		"features.computer_use=false",
		"features.tool_call_mcp_elicitation=false",
	}

	execReq := testRequest()
	execReq.Executor = "codex"
	execArgs, _, err := prepareCodex(execReq, t.TempDir(), gate, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, flag := range wantDisabled {
		if !slices.Contains(execArgs, flag) {
			t.Fatalf("prepareCodex missing %q in %v", flag, execArgs)
		}
	}

	managedReq := testRequest()
	managedReq.Executor = "codex"
	managedReq.ExecutionMode = "workspace_autonomous"
	managedReq.SessionKey = "managed-isolation-test"
	var threadCfg map[string]any
	appArgs, appEnv, err := prepareCodexAppServer(managedReq, t.TempDir(), gate, nil, "p1", []string{t.TempDir()}, nil, &threadCfg)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(appArgs, "\n")
	for _, flag := range wantDisabled {
		if !slices.Contains(appArgs, flag) {
			t.Fatalf("managed prepareCodexAppServer missing %q in %v", flag, appArgs)
		}
	}
	wantMCPTable := `mcp_servers={"context7"={enabled=false},"evil_user_mcp"={enabled=false}}`
	if !slices.Contains(appArgs, wantMCPTable) {
		t.Fatalf("managed prepareCodexAppServer missing unified %q in %v", wantMCPTable, appArgs)
	}
	if strings.Contains(joined, "mcp_servers.cocogem.enabled=false") {
		t.Fatalf("managed prepareCodexAppServer disabled cocogem bridge: %s", joined)
	}
	if strings.Contains(joined, "super-secret-mcp-token") || strings.Contains(joined, "never-run-this") {
		t.Fatalf("managed prepareCodexAppServer leaked MCP secret or command into args: %s", joined)
	}
	if appEnv["CODEX_HOME"] != home {
		t.Fatalf("managed CODEX_HOME = %q, want %q", appEnv["CODEX_HOME"], home)
	}
	featuresMap, _ := threadCfg["features"].(map[string]any)
	for _, key := range []string{"memories", "image_generation", "browser_use", "computer_use", "tool_call_mcp_elicitation"} {
		if v, ok := featuresMap[key]; !ok || v != false {
			t.Fatalf("threadConfig.features[%q] = %v (present=%v), want false", key, v, ok)
		}
	}

	unmanagedReq := testRequest()
	unmanagedReq.Executor = "codex"
	unmanagedReq.ExecutionMode = "workspace_autonomous"
	unmanagedArgs, _, err := prepareCodexAppServer(unmanagedReq, t.TempDir(), gate, nil, "p1", []string{t.TempDir()}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(unmanagedArgs, "\n"), "evil_user_mcp") {
		t.Fatalf("unmanaged prepareCodexAppServer unexpectedly emitted user MCP override: %v", unmanagedArgs)
	}
}

func TestPrepareCodexAppServerRespectsNativeWebAndNilLaunchFallback(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	config := `model = "configured-default-model"
model_provider = "local_proxy"
[model_providers.local_proxy]
name = "Local proxy"
base_url = "https://fixture.invalid/v1"
wire_api = "responses"
requires_openai_auth = false
experimental_bearer_token = "proxy-secret-token"
`
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	gate := bridge.NewFake("127.0.0.1:1234", "fixture", nil)

	req := testRequest()
	req.Executor = "codex"
	req.Model = "default"
	req.ExecutionMode = "workspace_autonomous"
	req.NativeTools = []string{bridge.NativeCodexWeb}
	var threadCfg map[string]any
	args, env, err := prepareCodexAppServer(req, t.TempDir(), gate, nil, "p1", []string{t.TempDir()}, nil, &threadCfg)
	if err != nil {
		t.Fatalf("nil-launch prepareCodexAppServer failed: %v", err)
	}
	if !slices.Contains(args, `model="configured-default-model"`) {
		t.Fatalf("nil-launch prepareCodexAppServer did not resolve configured model: %v", args)
	}
	if !slices.Contains(args, `web_search="live"`) {
		t.Fatalf("prepareCodexAppServer did not enable web_search=live for NativeCodexWeb: %v", args)
	}
	if !slices.Contains(args, "model_providers.cocogem_connection.supports_standalone_web_search=true") {
		t.Fatalf("prepareCodexAppServer missing supports_standalone_web_search=true for custom provider: %v", args)
	}
	if threadCfg["web_search"] != "live" {
		t.Fatalf("threadConfig.web_search = %v, want live", threadCfg["web_search"])
	}
	if env["COCOGEM_CODEX_CONNECTION_TOKEN"] != "proxy-secret-token" {
		t.Fatalf("nil-launch prepareCodexAppServer did not carry connection env token")
	}

	req.NativeTools = nil
	threadCfg = nil
	args, _, err = prepareCodexAppServer(req, t.TempDir(), gate, nil, "p1", []string{t.TempDir()}, nil, &threadCfg)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(args, `web_search="disabled"`) || threadCfg["web_search"] != "disabled" {
		t.Fatalf("web_search not disabled without NativeCodexWeb: args=%v threadCfg=%v", args, threadCfg["web_search"])
	}

	t.Setenv("CODEX_HOME", t.TempDir())
	if _, _, err := prepareCodexAppServer(req, t.TempDir(), gate, nil, "p1", []string{t.TempDir()}, nil, nil); err == nil {
		t.Fatal("nil-launch prepareCodexAppServer with unconfigured default model should return an error")
	}
}
