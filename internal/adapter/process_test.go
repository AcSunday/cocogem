package adapter

import (
	"context"
	"github.com/AcSunday/cocogem/internal/adapter/bridge"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCodexCapabilityCompatibilityAndReasons(t *testing.T) {
	t.Parallel()
	help := "--ignore-user-config --ignore-rules --ephemeral --sandbox --json"
	for _, test := range []struct {
		name, version, help, reason string
	}{
		{name: "reviewed version", version: "codex-cli 0.163.0", help: help},
		{name: "newer capability-compatible version", version: "codex-cli 0.164.0", help: help},
		{name: "newer unknown version with required capabilities", version: "codex-cli 0.200.0", help: help},
		{name: "prerelease with required capabilities", version: "codex-cli 0.163.0-alpha.1", help: help},
		{name: "known incompatible baseline", version: "codex-cli 0.99.0", help: help, reason: "低于已验证的协议基线"},
		{name: "failed version probe", help: help, reason: "版本探测失败"},
		{name: "missing isolation", version: "codex-cli 0.164.0", help: "--json --sandbox", reason: "缺少受限执行参数 --ignore-user-config"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			err := capabilityError("codex", test.version, test.help)
			if test.reason == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), test.reason) {
				t.Fatalf("capability error=%v, want %q", err, test.reason)
			}
		})
	}
}

func TestNativeFailureReportsProtocolMismatchWithoutProviderDetails(t *testing.T) {
	err := contract.NativeFailure("result_error", `{"error":{"code":400,"message":"This account uses an OpenAI-compatible upstream. Use /v1/chat/completions or /v1/responses. https://private.example/v1?token=private-value"}}`)
	if !strings.Contains(err.Error(), "category=protocol_mismatch") || !strings.Contains(err.Error(), "endpoint and provider mapping") {
		t.Fatal("native API protocol rejection was not identified", err)
	}
	if strings.Contains(err.Error(), "private") || strings.Contains(err.Error(), "https://") || strings.Contains(err.Error(), "login") {
		t.Fatal("provider error leaked details or suggested credential changes", err)
	}
}

func TestCheckDetectsReplacedProgramWithSameVersion(t *testing.T) {
	dir := t.TempDir()
	script := "#!/bin/sh\ncase \"$1\" in\n--version) echo '2.1.310 (Claude Code)';;\n--help) echo '--restricted --tools --strict-mcp-config --setting-sources --permission-prompts --no-session-persistence --settings --disable-slash-commands';;\nesac\n"
	path := filepath.Join(dir, "claude")
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	first, err := Check(t.Context(), "claude")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(script+"# replaced\n"), 0700); err != nil {
		t.Fatal(err)
	}
	second, err := Check(t.Context(), "claude")
	if err != nil {
		t.Fatal(err)
	}
	if first.Version != second.Version || first.Identity == second.Identity {
		t.Fatalf("same version replacement was not detected: %q %q", first.Identity, second.Identity)
	}
}

type expiredReader struct {
	reader  io.Reader
	live    *bridge.Liveness
	expired bool
}

func (r *expiredReader) Read(p []byte) (int, error) {
	if !r.expired {
		r.expired = true
		r.live.SetLastProgress(time.Now().Add(-time.Hour))
	}
	return r.reader.Read(p)
}

func TestInspectOwnershipOfExitedProcessIsNotFatal(t *testing.T) {
	cmd := exec.Command("sh", "-c", "exit 0")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	if _, owned, err := bridge.InspectOwnership(pid, "/bin/sh"); err != nil || owned {
		t.Fatalf("an already exited CLI must not fail ownership with a lost result: owned=%v err=%v", owned, err)
	}
	live := exec.Command("sleep", "30")
	if err := live.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = live.Process.Kill(); _ = live.Wait() }()
	if _, owned, err := bridge.InspectOwnership(live.Process.Pid, live.Path); err != nil || !owned {
		t.Fatalf("a running CLI was not recorded: owned=%v err=%v", owned, err)
	}
}

func TestClaudeStatusNoticeDoesNotResetStall(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	observe := func(string, map[string]any) error { return nil }
	gate, err := bridge.New(ctx, nil, nil, observe)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Close()
	live := bridge.NewLiveness(ctx, cancel, observe, time.Hour, time.Second, "stop")
	live.Dispatched()
	live.FirstResponse()
	init := "{\"type\":\"system\",\"subtype\":\"init\",\"session_id\":\"11111111-1111-4111-8111-111111111111\",\"tools\":[]}\n"
	notice := "{\"type\":\"system\",\"subtype\":\"status\",\"status\":\"idle\"}\n"
	reader := io.MultiReader(strings.NewReader(init), &expiredReader{reader: strings.NewReader(notice), live: live})
	_ = parseClaude(reader, gate, live)
	if live.Check() {
		t.Fatal("a non-progress system status notification reset an expired stall deadline")
	}
}

func TestClaudeAPIRetryStringErrorIsNonProgressNotice(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	events := []capturedEvent{}
	observe := func(kind string, data map[string]any) error {
		events = append(events, capturedEvent{kind: kind, data: data})
		return nil
	}
	gate, err := bridge.New(ctx, nil, nil, observe)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Close()
	live := bridge.NewLiveness(ctx, cancel, observe, time.Hour, time.Hour, "stop")
	live.Dispatched()
	stream := strings.Join([]string{
		`{"type":"system","subtype":"init","session_id":"11111111-1111-4111-8111-111111111111","tools":[]}`,
		`{"type":"system","subtype":"api_retry","attempt":1,"max_retries":10,"retry_delay_ms":625,"error_status":503,"error":"server_error","session_id":"11111111-1111-4111-8111-111111111111","uuid":"u1"}`,
		`{"type":"result","subtype":"success","session_id":"11111111-1111-4111-8111-111111111111"}`,
	}, "\n") + "\n"
	if err := parseClaude(strings.NewReader(stream), gate, live); err != nil {
		t.Fatalf("a real API-retry notification was rejected: %v", err)
	}
	for _, event := range events {
		if event.kind == "text" {
			t.Fatalf("retry notification was rendered as visible text: %v", event.data)
		}
	}
	firstSeen, _, lastType := live.State()
	if firstSeen {
		t.Fatal("a retry notification refreshed first-response liveness")
	}
	if lastType != "system.api_retry" {
		t.Fatalf("last protocol event=%q, want the retry notice to stay metadata only", lastType)
	}
}

func TestClaudeAssistantAPIErrorStringIsNotVisibleText(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	events := []capturedEvent{}
	observe := func(kind string, data map[string]any) error {
		events = append(events, capturedEvent{kind: kind, data: data})
		return nil
	}
	gate, err := bridge.New(ctx, nil, nil, observe)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Close()
	live := bridge.NewLiveness(ctx, cancel, observe, time.Hour, time.Hour, "stop")
	live.Dispatched()
	stream := strings.Join([]string{
		`{"type":"system","subtype":"init","session_id":"11111111-1111-4111-8111-111111111111","tools":[]}`,
		`{"type":"assistant","message":{"id":"msg1","content":[{"type":"text","text":"API Error: 503 upstream unavailable"}]},"error":"server_error","is_api_error_message":true}`,
		`{"type":"result","subtype":"error_during_execution","is_error":true,"session_id":"11111111-1111-4111-8111-111111111111","errors":["server_error"]}`,
	}, "\n") + "\n"
	err = parseClaude(strings.NewReader(stream), gate, live)
	if err == nil {
		t.Fatal("terminal API error was accepted as success")
	}
	if kind := contract.FailureKindOf(err); kind != contract.FailureProviderTransient {
		t.Fatalf("terminal API error kind=%q (%v), want provider_transient from the real server_error code", kind, err)
	}
	if strings.Contains(err.Error(), "malformed") {
		t.Fatalf("real string error shape was rejected as malformed: %v", err)
	}
	for _, event := range events {
		if event.kind == "text" {
			t.Fatalf("assistant API error content leaked as visible text: %v", event.data)
		}
	}
}

func TestClaudeErrorEventAcceptsStringCode(t *testing.T) {
	for _, test := range []struct {
		name string
		line string
		kind contract.FailureKind
	}{
		{"string code", `{"type":"error","error":"authentication_error"}`, contract.FailureAuthentication},
		{"object code", `{"type":"error","error":{"type":"authentication_error","message":"invalid key"}}`, contract.FailureAuthentication},
	} {
		t.Run(test.name, func(t *testing.T) {
			stream := `{"type":"system","subtype":"init","session_id":"11111111-1111-4111-8111-111111111111","tools":[]}` + "\n" + test.line + "\n"
			_, err := parseWithEvents(t, nil, stream, parseClaude)
			if kind := contract.FailureKindOf(err); kind != test.kind {
				t.Fatalf("error event kind=%q (%v), want %q", kind, err, test.kind)
			}
		})
	}
}

func TestUnknownToolActionsAreRejected(t *testing.T) {
	const session = "11111111-1111-4111-8111-111111111111"
	tests := []struct {
		name   string
		parse  func(io.Reader, *bridge.Bridge, *bridge.Liveness) error
		stream string
	}{
		{"claude", parseClaude, "{\"type\":\"system\",\"subtype\":\"init\",\"session_id\":\"" + session + "\",\"tools\":[]}\n{\"type\":\"tool_started\",\"name\":\"Bash\",\"input\":{\"command\":\"synthetic-only\"}}\n{\"type\":\"result\",\"subtype\":\"success\",\"session_id\":\"" + session + "\"}\n"},
		{"codex", parseCodex, "{\"type\":\"thread.started\",\"thread_id\":\"" + session + "\"}\n{\"type\":\"turn.started\"}\n{\"type\":\"tool.started\",\"name\":\"shell\",\"arguments\":{\"command\":\"synthetic-only\"}}\n{\"type\":\"turn.completed\"}\n"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			observe := func(string, map[string]any) error { return nil }
			gate, err := bridge.New(ctx, nil, nil, observe)
			if err != nil {
				t.Fatal(err)
			}
			defer gate.Close()
			live := bridge.NewLiveness(ctx, cancel, observe, time.Minute, time.Minute, "stop")
			live.Dispatched()
			if err := test.parse(strings.NewReader(test.stream), gate, live); err == nil {
				t.Fatal("unknown tool action was ignored and a successful terminal result was accepted")
			}
		})
	}
}
