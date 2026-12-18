package adapter

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/AcSunday/cocogem/internal/adapter/bridge"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAgyCapabilitiesCheckAndRejection(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "agy")
	script := `#!/bin/sh
if [ "$1" = "--version" ]; then echo "1.5.18"; exit 0; fi
echo "--input-format --output-format --settings --add-dir --disable-slash-commands --conversation --effort --model"
`
	if err := os.WriteFile(good, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	info, err := check(t.Context(), "agy", func(_ string, args ...string) *exec.Cmd {
		return exec.Command(good, args...)
	})
	if err != nil {
		t.Fatalf("check(agy) error = %v (%+v)", err, info)
	}
	if !info.Supported || info.Adapter != "agy-stream-json" {
		t.Fatalf("check(agy) = %+v", info)
	}

	missingFlag := filepath.Join(dir, "agy-bad")
	if err := os.WriteFile(missingFlag, []byte("#!/bin/sh\nif [ \"$1\" = \"--version\" ]; then echo 1.5.18; else echo --settings; fi\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if badInfo, err := check(t.Context(), "agy", func(_ string, args ...string) *exec.Cmd {
		return exec.Command(missingFlag, args...)
	}); err == nil || badInfo.Supported {
		t.Fatalf("missing flag should fail capability check: %+v %v", badInfo, err)
	}
}

func TestAgyStepSettingsAndPrepareAgy(t *testing.T) {
	base := map[string]any{
		"agentMode":             "sandbox",
		"enableTerminalSandbox": true,
		"toolPermission":        "ask",
		"sharedServer":          "auto",
		"permissions":           map[string]any{"deny": []any{"Bash(*)"}},
	}
	settings := agyStepSettings(base, "http://127.0.0.1:9999")
	if settings["agentMode"] != "" {
		t.Fatalf("agentMode not cleared: %v", settings["agentMode"])
	}
	if settings["enableTerminalSandbox"] != false {
		t.Fatalf("enableTerminalSandbox not disabled: %v", settings["enableTerminalSandbox"])
	}
	if settings["toolPermission"] != "always-proceed" {
		t.Fatalf("toolPermission = %v", settings["toolPermission"])
	}
	if settings["sharedServer"] != "off" {
		t.Errorf("sharedServer = %v, want off", settings["sharedServer"])
	}
	if _, hasPerms := settings["permissions"]; hasPerms {
		t.Errorf("inherited permissions was not stripped: %+v", settings["permissions"])
	}
	if _, stillInBase := base["permissions"]; !stillInBase {
		t.Error("agyStepSettings mutated base map")
	}
	if settings["modelProvider"] != "gemini" || settings["model"] != "cocogem-probe" {
		t.Fatalf("probe settings invalid: %+v", settings)
	}

	gate, err := bridge.New(t.Context(), nil, func(context.Context, string, json.RawMessage) (string, error) {
		return "{}", nil
	}, func(string, map[string]any) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Close()
	broker, err := bridge.NewGateBroker(nil, nil, t.TempDir(), t.TempDir(), "agy")
	if err != nil {
		t.Fatal(err)
	}
	defer broker.Close()

	configDir := t.TempDir()
	req := contract.Request{
		SessionMode:   "resume",
		SessionID:     "11111111-1111-4111-8111-111111111111",
		ThinkingLevel: "xhigh",
	}
	args, err := prepareAgy(req, configDir, gate, broker, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"--input-format stream-json", "--output-format stream-json", "--disable-slash-commands", "--no-server", "--add-dir " + configDir, "--conversation 11111111-1111-4111-8111-111111111111", "--effort xhigh"} {
		if !strings.Contains(joined, want) {
			t.Errorf("args %q missing %q", joined, want)
		}
	}
	mcpData, err := os.ReadFile(filepath.Join(configDir, ".agents", "mcp_config.json"))
	if err != nil || !strings.Contains(string(mcpData), `"serverUrl"`) || !strings.Contains(string(mcpData), gate.URL()) {
		t.Fatalf("mcp_config.json invalid: err=%v body=%s", err, mcpData)
	}
	hooksData, err := os.ReadFile(filepath.Join(configDir, ".agents", "hooks.json"))
	if err != nil || !strings.Contains(string(hooksData), "PreToolUse") || !strings.Contains(string(hooksData), "PostToolUse") || !strings.Contains(string(hooksData), `"timeout":3600`) {
		t.Fatalf("hooks.json invalid: err=%v body=%s", err, hooksData)
	}
	hookScript, err := os.ReadFile(filepath.Join(configDir, "gate-hook.sh"))
	if err != nil || !strings.Contains(string(hookScript), "--max-time 3540") {
		t.Errorf("gate-hook.sh missing --max-time 3540 safety margin: err=%v body=%s", err, hookScript)
	}
}

func TestParseAgyStreamAndStartupFailure(t *testing.T) {
	var events []string
	var texts strings.Builder
	var usageSeen map[string]any
	gate, err := bridge.New(t.Context(), nil, func(context.Context, string, json.RawMessage) (string, error) {
		return "{}", nil
	}, func(kind string, data map[string]any) error {
		events = append(events, kind)
		switch kind {
		case "text":
			texts.WriteString(data["text"].(string))
		case "usage":
			usageSeen = data
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Close()
	live := bridge.NewLiveness(t.Context(), func() {}, func(string, map[string]any) error { return nil }, 0, 0, "")
	stream := strings.Join([]string{
		`{"event":"init","conversation_id":"11111111-1111-4111-8111-111111111111","init":{}}`,
		`{"event":"step_update","step_update":{"step_index":1,"state":"ACTIVE","step_type":"tool","tool_name":"call_mcp_tool","tool_info":{"name":"call_mcp_tool","parameters":{"ServerName":"cocogem","ToolName":"probe","Arguments":{}}}}}`,
		`{"event":"step_update","step_update":{"step_index":2,"state":"ACTIVE","step_type":"tool","tool_name":"read_file","tool_info":{"name":"read_file","parameters":{"Path":"README.md"}}}}`,
		`{"event":"step_update","step_update":{"step_index":2,"state":"DONE","step_type":"tool","tool_name":"read_file","tool_info":{"name":"read_file","parameters":{"Path":"README.md"},"output":"file body"}}}`,
		`{"event":"step_update","step_update":{"step_index":3,"state":"ACTIVE","step_type":"agent_response","text_delta":"hello "}}`,
		`{"event":"step_update","step_update":{"step_index":3,"state":"DONE","step_type":"agent_response","text_delta":"world"}}`,
		`{"event":"result","result":{"conversation_id":"11111111-1111-4111-8111-111111111111","status":"SUCCESS","response":"hello world","usage":{"input_tokens":10,"output_tokens":5,"cache_read_tokens":3,"total_tokens":18}}}`,
	}, "\n") + "\n"
	if err := parseAgy(strings.NewReader(stream), gate, live); err != nil {
		t.Fatalf("parseAgy error: %v", err)
	}
	if err := gate.EmitUsage(); err != nil {
		t.Fatal(err)
	}
	if texts.String() != "hello world" {
		t.Fatalf("streamed text = %q want %q", texts.String(), "hello world")
	}
	if usageSeen["input_tokens"] != 10 || usageSeen["output_tokens"] != 5 || usageSeen["cache_read_tokens"] != 3 {
		t.Fatalf("usage mismatch: %+v", usageSeen)
	}
	// call_mcp_tool must NOT emit duplicate native tool_started/tool_finished; read_file emits once.
	startedCount := 0
	for _, ev := range events {
		if ev == "tool_started" {
			startedCount++
		}
	}
	if startedCount != 1 {
		t.Fatalf("tool_started count = %d want 1 (%v)", startedCount, events)
	}

	protoErr := contract.NewFailure(contract.FailureProtocol, "native CLI ended without a confirmed terminal result")
	rateLimitErr := agyStartupFailure(protoErr, `AGY_ERROR: {"status":"RESOURCE_EXHAUSTED","error_code":429,"message":"quota reached"}`, 0)
	if f, ok := rateLimitErr.(*contract.Failure); !ok || f.Kind != contract.FailureQuota {
		t.Fatalf("429 AGY_ERROR classified as %v", rateLimitErr)
	}
	authErr := agyStartupFailure(protoErr, `AGY_ERROR: {"status":"UNAUTHENTICATED","error_code":401,"message":"bad key"}`, 0)
	if f, ok := authErr.(*contract.Failure); !ok || f.Kind != contract.FailureAuthentication {
		t.Fatalf("401 AGY_ERROR classified as %v", authErr)
	}
}

func TestParseAgyThinkingDoesNotLeakIntoVisibleText(t *testing.T) {
	var thinking, texts strings.Builder
	gate, err := bridge.New(t.Context(), nil, func(context.Context, string, json.RawMessage) (string, error) {
		return "{}", nil
	}, func(kind string, data map[string]any) error {
		switch kind {
		case "thinking":
			thinking.WriteString(data["text"].(string))
		case "text":
			texts.WriteString(data["text"].(string))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Close()
	live := bridge.NewLiveness(t.Context(), func() {}, func(string, map[string]any) error { return nil }, 0, 0, "")
	stream := strings.Join([]string{
		`{"event":"init","conversation_id":"11111111-1111-4111-8111-111111111111","init":{}}`,
		`{"event":"step_update","step_update":{"step_index":1,"state":"ACTIVE","step_type":"thinking","text_delta":"check files first"}}`,
		`{"event":"step_update","step_update":{"step_index":2,"state":"ACTIVE","step_type":"agent_response","thinking_delta":" and verify","text_delta":"Final answer."}}`,
		`{"event":"result","result":{"conversation_id":"11111111-1111-4111-8111-111111111111","status":"SUCCESS","response":"Final answer."}}`,
	}, "\n") + "\n"
	if err := parseAgy(strings.NewReader(stream), gate, live); err != nil {
		t.Fatalf("parseAgy error: %v", err)
	}
	if thinking.String() != "check files first and verify" {
		t.Fatalf("thinking = %q, want %q", thinking.String(), "check files first and verify")
	}
	if texts.String() != "Final answer." {
		t.Fatalf("visible text = %q, want %q", texts.String(), "Final answer.")
	}
}

func TestAgyFullAccessAndRunFixture(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "agy")
	body := `#!/bin/sh
if [ "$1" = "--version" ]; then echo "1.5.18"; exit 0; fi
if [ "$1" = "--help" ]; then echo "--input-format --output-format --settings --add-dir --disable-slash-commands --conversation --effort --model"; exit 0; fi
cat > /dev/null
printf '%s\n' '{"event":"init","conversation_id":"22222222-2222-4222-8222-222222222222","init":{}}'
printf '%s\n' '{"event":"step_update","step_update":{"step_index":1,"state":"DONE","step_type":"agent_response","text_delta":"agy fixture ok"}}'
printf '%s\n' '{"event":"result","result":{"conversation_id":"22222222-2222-4222-8222-222222222222","status":"SUCCESS","response":"agy fixture ok","usage":{"input_tokens":7,"output_tokens":3,"total_tokens":10}}}'
`
	if err := os.WriteFile(script, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	var gotText strings.Builder
	p := Provider{command: func(_ string, args ...string) *exec.Cmd { return exec.Command(script, args...) }}
	req := contract.Request{
		Executor: "agy",
		Model:    "default",
		System:   "fixture prompt",
		Messages: []contract.Message{{Role: "user", Content: []contract.Block{{Type: "text", Text: "hello"}}}},
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if err := p.run(ctx, req, func(context.Context, string, json.RawMessage) (string, error) {
		return "{}", nil
	}, func(kind string, data map[string]any) error {
		if kind == "text" {
			gotText.WriteString(data["text"].(string))
		}
		return nil
	}, runOptions{
		SkipCheck: true,
		Adapter:   contract.AdapterInfo{ID: "agy", Version: "1.5.18", Supported: true, Adapter: "agy-stream-json"},
	}); err != nil {
		t.Fatalf("p.run(agy) error: %v", err)
	}
	if gotText.String() != "agy fixture ok" {
		t.Fatalf("text = %q want agy fixture ok", gotText.String())
	}
}

func TestAgyOversizedSystemFallsBackToStdinPromptWithoutTruncation(t *testing.T) {
	dir := t.TempDir()
	stdinCapture := filepath.Join(dir, "stdin.json")
	argsCapture := filepath.Join(dir, "args.txt")
	script := filepath.Join(dir, "agy")
	body := `#!/bin/sh
printf '%s\n' "$@" > ` + bridge.ShellQuote(argsCapture) + `
cat > ` + bridge.ShellQuote(stdinCapture) + `
printf '%s\n' '{"event":"init","conversation_id":"22222222-2222-4222-8222-222222222222","init":{}}'
printf '%s\n' '{"event":"step_update","step_update":{"step_index":1,"state":"DONE","step_type":"agent_response","text_delta":"ok"}}'
printf '%s\n' '{"event":"result","result":{"conversation_id":"22222222-2222-4222-8222-222222222222","status":"SUCCESS","response":"ok","usage":{"input_tokens":7,"output_tokens":3,"total_tokens":10}}}'
`
	if err := os.WriteFile(script, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("COCOGEM_DATA_DIR", t.TempDir())
	tailMarker := "TAIL_MARKER_MUST_NOT_BE_TRUNCATED"
	oversizedSystem := strings.Repeat("x", 24001-len(tailMarker)) + tailMarker
	p := Provider{command: func(_ string, args ...string) *exec.Cmd { return exec.Command(script, args...) }}
	req := contract.Request{
		Executor: "agy",
		Model:    "default",
		System:   oversizedSystem,
		Messages: []contract.Message{{Role: "user", Content: []contract.Block{{Type: "text", Text: "hello"}}}},
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if err := p.run(ctx, req, func(context.Context, string, json.RawMessage) (string, error) {
		return "{}", nil
	}, func(string, map[string]any) error { return nil }, runOptions{
		SkipCheck: true,
		Adapter:   contract.AdapterInfo{ID: "agy", Version: "1.6.0", Supported: true, Adapter: "agy-stream-json"},
	}); err != nil {
		t.Fatalf("p.run(agy) error: %v", err)
	}
	rawArgs, err := os.ReadFile(argsCapture)
	if err != nil {
		t.Fatal(err)
	}
	addDirCount := 0
	for _, line := range strings.Split(strings.TrimSpace(string(rawArgs)), "\n") {
		if line == "--add-dir" {
			addDirCount++
		}
	}
	if addDirCount != 1 {
		t.Fatalf("expected only 1 --add-dir (configDir without rulesDir) for oversized system, got %d:\n%s", addDirCount, rawArgs)
	}
	rawStdin, err := os.ReadFile(stdinCapture)
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(rawStdin), &payload); err != nil {
		t.Fatalf("unmarshal captured stdin: %v", err)
	}
	if !strings.Contains(payload.Message.Content, tailMarker) || !strings.Contains(payload.Message.Content, oversizedSystem) {
		t.Fatalf("oversized system prompt missing or truncated in stdin content (len=%d)", len(payload.Message.Content))
	}
}
