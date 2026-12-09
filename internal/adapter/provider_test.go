package adapter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/AcSunday/cocogem/internal/adapter/bridge"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const fakeSession = "12345678-1234-4234-8234-123456789abc"

func fakeProvider(mode string) Provider {
	return Provider{command: func(id string, args ...string) *exec.Cmd {
		cmd := exec.Command(os.Args[0], append([]string{"-test.run=TestNativeCLIHelperProcess", "--"}, args...)...)
		cmd.Env = append(os.Environ(), "COCOGEM_NATIVE_HELPER=1", "COCOGEM_NATIVE_MODE="+mode, "COCOGEM_NATIVE_EXECUTOR="+id, "GORACE=atexit_sleep_ms=0")
		return cmd
	}}
}

func testRequest() contract.Request {
	return contract.Request{Executor: "claude", Model: "default", System: "A scoped public test.", Messages: []contract.Message{{Role: "user", Content: []contract.Block{{Type: "text", Text: "read the fixture"}}}}, Tools: []contract.Tool{{Name: "read_file", Description: "Read fixture", Schema: map[string]any{"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}}, "required": []string{"path"}, "additionalProperties": false}}}}
}

func TestNativeCLIHelperProcess(t *testing.T) {
	if os.Getenv("COCOGEM_NATIVE_HELPER") != "1" {
		return
	}
	mode := os.Getenv("COCOGEM_NATIVE_MODE")
	executor := os.Getenv("COCOGEM_NATIVE_EXECUTOR")
	if path := os.Getenv("COCOGEM_NATIVE_ENV_DUMP"); path != "" && strings.Contains(strings.Join(os.Args, " "), "--prompt") {
		if err := os.WriteFile(path, []byte(strings.Join(os.Environ(), "\n")), 0600); err != nil {
			os.Exit(30)
		}
	}
	if os.Args[len(os.Args)-1] == "--version" {
		switch executor {
		case "codex":
			fmt.Println("codex-cli 0.163.0")
		default:
			fmt.Println("2.1.301 (Claude Code)")
		}
		os.Exit(0)
	}
	if os.Args[len(os.Args)-1] == "--help" {
		fmt.Println("--restricted --tools --strict-mcp-config --setting-sources --permission-prompts --no-session-persistence --settings --disable-slash-commands --extensions --allowed-mcp-server-names --approval-mode --output-format --policy --admin-policy --skip-trust --ignore-user-config --ignore-rules --ephemeral --sandbox --json")
		os.Exit(0)
	}
	arg := func(name string) string {
		for i, value := range os.Args {
			if value == name && i+1 < len(os.Args) {
				return os.Args[i+1]
			}
		}
		return "missing"
	}
	if executor != "claude" {
		runOtherNativeHelper(executor, mode, arg)
		os.Exit(0)
	}
	// The host records process ownership right after Start; a fixture that
	// exits immediately can win that race under load.
	time.Sleep(100 * time.Millisecond)
	configPath := arg("--mcp-config")
	for _, flag := range []string{"--restricted", "--strict-mcp-config", "--disable-slash-commands", "--no-session-persistence"} {
		if !strings.Contains(strings.Join(os.Args, " "), flag) {
			os.Exit(21)
		}
	}
	if arg("--tools") != "" || arg("--permission-prompts") != "none" || arg("--setting-sources") != "" || arg("--allowedTools") != "mcp__cocogem__*" {
		os.Exit(22)
	}
	data, err := os.ReadFile(configPath)
	if err != nil {
		os.Exit(23)
	}
	var config struct {
		Servers map[string]struct {
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
		} `json:"mcpServers"`
	}
	if json.Unmarshal(data, &config) != nil || len(config.Servers) != 1 {
		os.Exit(24)
	}
	cwd, _ := os.Getwd()
	cwd, _ = filepath.EvalSymlinks(cwd)
	configDir, _ := filepath.EvalSymlinks(filepath.Dir(configPath))
	expectedCwd, err := bridge.EmptyCWD()
	if err != nil {
		os.Exit(25)
	}
	expectedCwd, _ = filepath.EvalSymlinks(expectedCwd)
	info, _ := os.Stat(configPath)
	dirInfo, _ := os.Stat(configDir)
	if cwd != expectedCwd || cwd == configDir || info == nil || info.Mode().Perm() != 0600 || dirInfo == nil || dirInfo.Mode().Perm()&0077 != 0 {
		os.Exit(25)
	}
	if !strings.Contains(arg("--append-system-prompt"), "A scoped public test.") {
		os.Exit(26)
	}
	prompt, _ := io.ReadAll(os.Stdin)
	if !strings.Contains(string(prompt), "read the fixture") || strings.Contains(string(prompt), "A scoped public test.") {
		os.Exit(26)
	}
	server := config.Servers["cocogem"]
	rpc := func(method string, params any) map[string]any {
		raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		req, _ := http.NewRequest(http.MethodPost, server.URL, bytes.NewReader(raw))
		req.Header.Set("Authorization", server.Headers["Authorization"])
		req.Header.Set("Content-Type", "application/json")
		client := &http.Client{Timeout: 2 * time.Second}
		resp, err := client.Do(req)
		if err != nil {
			os.Exit(27)
		}
		defer resp.Body.Close()
		var value map[string]any
		if json.NewDecoder(resp.Body).Decode(&value) != nil || resp.StatusCode != http.StatusOK {
			os.Exit(28)
		}
		return value
	}
	rpc("initialize", map[string]any{"protocolVersion": "2025-03-26", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "fixture", "version": "1"}})
	listed := rpc("tools/list", map[string]any{})
	var toolNames []string
	for _, value := range listed["result"].(map[string]any)["tools"].([]any) {
		toolNames = append(toolNames, "mcp__cocogem__"+value.(map[string]any)["name"].(string))
	}
	if mode == "unapproved" {
		toolNames = append(toolNames, "Bash")
	}
	_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"type": "system", "subtype": "init", "session_id": fakeSession, "tools": toolNames})
	if mode == "block" {
		cmd := exec.Command("sh", "-c", "sleep 60 & wait")
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		_ = cmd.Run()
		os.Exit(0)
	}
	if mode == "truncate" {
		os.Exit(0)
	}
	if mode == "session" {
		fmt.Fprintln(os.Stdout, `{"type":"assistant","session_id":"changed","message":{"content":[]}}`)
		os.Exit(0)
	}
	if mode == "badjson" {
		fmt.Fprintln(os.Stdout, "not JSON")
		os.Exit(0)
	}
	if mode == "notice" {
		fmt.Fprintln(os.Stdout, `{"type":"status","status":"compacting"}`)
	}
	if mode == "unknown_tool" {
		fmt.Fprintln(os.Stdout, `{"type":"future","payload":{"tool_use":{"name":"Bash"}}}`)
		os.Exit(0)
	}
	if mode == "api_failure" || mode == "api_failure_after_call" {
		if mode == "api_failure_after_call" {
			rpc("tools/call", map[string]any{"name": "read_file", "arguments": map[string]any{"path": "README.md"}})
		}
		// The two frames the installed CLI ends a turn with when its endpoint
		// fails; it then exits unsuccessfully.
		fmt.Fprintln(os.Stdout, `{"type":"assistant","is_api_error_message":true,"error":"server_error","api_error_status":529,"message":{"id":"synthetic","model":"<synthetic>","content":[{"type":"text","text":"API Error: 529 fixture"}]}}`)
		fmt.Fprintln(os.Stdout, `{"type":"result","subtype":"success","is_error":true,"terminal_reason":"api_error","api_error_status":529,"result":"API Error: 529 fixture","usage":{"input_tokens":5,"output_tokens":0}}`)
		os.Exit(1)
	}
	if mode == "call" || mode == "routing" {
		name, args := "read_file", map[string]any{"path": "README.md"}
		if mode == "routing" {
			name, args = "routing_decision", map[string]any{"path": "routing"}
		}
		value := rpc("tools/call", map[string]any{"name": name, "arguments": args})
		if failed, _ := value["result"].(map[string]any)["isError"].(bool); failed {
			os.Exit(29)
		}
	}
	fmt.Fprintln(os.Stdout, `{"type":"assistant","message":{"content":[{"type":"text","text":"public fixture answer"}]}}`)
	if mode == "overflow" {
		fmt.Fprintln(os.Stdout, `{"type":"result","subtype":"success","is_error":false,"terminal_reason":"prompt_too_long","usage":{"input_tokens":5,"output_tokens":6}}`)
		os.Exit(0)
	}
	if mode == "failed_usage" {
		fmt.Fprintln(os.Stdout, `{"type":"result","subtype":"error_during_execution","is_error":true,"usage":{"input_tokens":5,"output_tokens":6}}`)
		os.Exit(0)
	}
	if mode == "usage_exit" {
		fmt.Fprintln(os.Stdout, `{"type":"result","subtype":"success","is_error":false,"usage":{"input_tokens":7,"output_tokens":11}}`)
		os.Exit(8)
	}
	if mode == "exit" {
		os.Exit(8)
	}
	if mode == "usage" {
		fmt.Fprintln(os.Stdout, `{"type":"result","subtype":"success","is_error":false,"usage":{"input_tokens":7,"output_tokens":11}}`)
	} else if mode == "failed" {
		fmt.Fprintln(os.Stdout, `{"type":"result","subtype":"error_during_execution","is_error":true}`)
	} else {
		fmt.Fprintln(os.Stdout, `{"type":"result","subtype":"success","is_error":false}`)
	}
	if mode == "after" {
		fmt.Fprintln(os.Stdout, `{"type":"assistant","message":{"content":[]}}`)
	}
	os.Exit(0)
}

func TestRunNativeToolLoop(t *testing.T) {
	t.Parallel()
	var names, events []string
	err := fakeProvider("call").Run(context.Background(), testRequest(), func(_ context.Context, name string, input json.RawMessage) (string, error) {
		names = append(names, name)
		if string(input) != `{"path":"README.md"}` {
			t.Errorf("input = %s", input)
		}
		return `{"source":"fixture"}`, nil
	}, func(kind string, _ map[string]any) error { events = append(events, kind); return nil })
	if err != nil {
		t.Fatal(err)
	}
	// The session frame is parsed from stdout while the tool call is served
	// over HTTP, so native_session may land between the two tool events.
	started, finished := slices.Index(events, "tool_started"), slices.Index(events, "tool_finished")
	joined := strings.Join(events, ",")
	if strings.Join(names, ",") != "read_file" || started < 0 || finished < started || !strings.Contains(joined, "native_process") || !strings.Contains(joined, "native_session") {
		t.Fatalf("tools=%v events=%v", names, events)
	}
}

// The whole launch path keeps the adapter's evidence: an endpoint failure is
// proven tool-free only when the CLI called no tool before reporting it.
func TestRunMarksEndpointFailureToolFreeOnlyWithoutToolCalls(t *testing.T) {
	t.Parallel()
	tests := []struct {
		mode string
		want bool
	}{
		{mode: "api_failure", want: true},
		{mode: "api_failure_after_call", want: false},
	}
	for _, test := range tests {
		t.Run(test.mode, func(t *testing.T) {
			t.Parallel()
			err := fakeProvider(test.mode).Run(context.Background(), testRequest(), func(context.Context, string, json.RawMessage) (string, error) {
				return `{"source":"fixture"}`, nil
			}, func(string, map[string]any) error { return nil })
			if contract.FailureKindOf(err) != contract.FailureProviderTransient {
				t.Fatalf("kind = %q (%v)", contract.FailureKindOf(err), err)
			}
			if got := contract.ToolFree(err); got != test.want {
				t.Fatalf("ToolFree = %v, want %v (%v)", got, test.want, err)
			}
		})
	}
}

func TestClaudeExplicitThinkingIsPassedAsEffort(t *testing.T) {
	request := testRequest()
	request.ThinkingLevel = "high"
	p := fakeProvider("call")
	command := p.command
	var launched []string
	p.command = func(id string, args ...string) *exec.Cmd {
		for _, arg := range args {
			if arg == "-p" {
				launched = append([]string{}, args...)
				break
			}
		}
		return command(id, args...)
	}
	if err := p.Run(context.Background(), request, func(context.Context, string, json.RawMessage) (string, error) { return "ok", nil }, func(string, map[string]any) error { return nil }); err != nil {
		t.Fatal(err)
	}
	for index := 0; index+1 < len(launched); index++ {
		if launched[index] == "--effort" && launched[index+1] == "high" {
			return
		}
	}
	t.Fatalf("explicit member thinking was not passed as --effort: %v", launched)
}

func TestNativeProtocolFailureAndCancellation(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"truncate", "session", "badjson", "unapproved", "after", "failed", "exit", "block"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			var mu sync.Mutex
			var canceledAt time.Time
			err := fakeProvider(mode).Run(ctx, testRequest(), func(context.Context, string, json.RawMessage) (string, error) { return "ok", nil }, func(kind string, _ map[string]any) error {
				if mode == "block" && kind == "native_session" {
					time.AfterFunc(30*time.Millisecond, func() {
						mu.Lock()
						canceledAt = time.Now()
						mu.Unlock()
						cancel()
					})
				}
				return nil
			})
			if err == nil {
				t.Fatal("unconfirmed execution succeeded")
			}
			if mode == "block" {
				mu.Lock()
				reclaimElapsed := time.Since(canceledAt)
				wasCanceled := !canceledAt.IsZero()
				mu.Unlock()
				if !wasCanceled || !errors.Is(err, context.Canceled) || reclaimElapsed > 3*time.Second {
					t.Fatalf("cancel failed to reclaim process tree: %v wasCanceled=%v reclaimElapsed=%s", err, wasCanceled, reclaimElapsed)
				}
			}
		})
	}
}

func TestNativeObserveFailureStopsExecution(t *testing.T) {
	t.Parallel()
	want := errors.New("database unavailable")
	err := fakeProvider("block").Run(context.Background(), testRequest(), func(context.Context, string, json.RawMessage) (string, error) { return "ok", nil }, func(string, map[string]any) error { return want })
	if !errors.Is(err, want) {
		t.Fatalf("error=%v want persisted error", err)
	}
}

func TestCompleteRecordsRoutingAndUnknownUsage(t *testing.T) {
	t.Parallel()
	request := testRequest()
	request.Tools[0].Name = "routing_decision"
	var text strings.Builder
	response, err := fakeProvider("routing").Complete(context.Background(), request, func(chunk string) error { text.WriteString(chunk); return nil })
	if err != nil || response.StopReason != "tool_use" || response.UsageKnown || len(response.Blocks) != 1 || response.Blocks[0].Name != "routing_decision" {
		t.Fatalf("response=%+v error=%v", response, err)
	}
	if !strings.Contains(text.String(), "public fixture answer") {
		t.Fatal("visible reply was not emitted")
	}
	request.Tools = nil
	response, err = fakeProvider("ok").Complete(context.Background(), request, nil)
	if err != nil || response.StopReason != "end_turn" || response.UsageKnown {
		t.Fatalf("verification response=%+v error=%v", response, err)
	}
}

func TestNativeFailureDiagnosticDoesNotExposeInput(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ detail, category string }{{"Failed to authenticate: OAuth session expired credential-secret", "authentication"}, {"Model quota exceeded account-secret", "quota"}, {"Permission denied for path-private", "permissions"}, {"Unknown tool private-tool", "tool_unavailable"}} {
		err := contract.NativeFailure("success", test.detail)
		if !strings.Contains(err.Error(), test.category) || strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "private") {
			t.Fatalf("unsafe or unhelpful diagnostic: %v", err)
		}
	}
}

func TestCompletePreservesNativeUsage(t *testing.T) {
	t.Parallel()
	request := testRequest()
	request.Tools = nil
	response, err := fakeProvider("usage").Complete(context.Background(), request, nil)
	if err != nil || !response.UsageKnown || response.InputTokens != 7 || response.OutputTokens != 11 {
		t.Fatalf("response=%+v error=%v", response, err)
	}
}

func collectUsage(t *testing.T, mode string) (error, []map[string]any) {
	t.Helper()
	var usage []map[string]any
	err := fakeProvider(mode).Run(context.Background(), testRequest(), func(context.Context, string, json.RawMessage) (string, error) {
		return "ok", nil
	}, func(kind string, data map[string]any) error {
		if kind == "usage" {
			usage = append(usage, data)
		}
		return nil
	})
	return err, usage
}

func TestNativeTerminalOverflowFailsDespiteSuccessSubtype(t *testing.T) {
	t.Parallel()
	err, usage := collectUsage(t, "overflow")
	if contract.FailureKindOf(err) != contract.FailureContextOverflow || !strings.Contains(err.Error(), "prompt_too_long") {
		t.Fatalf("terminal overflow was accepted: %v", err)
	}
	if len(usage) != 1 || usage[0]["known"] != true || usage[0]["input_tokens"] != 5 || usage[0]["output_tokens"] != 6 {
		t.Fatalf("known usage was dropped on failure: %v", usage)
	}
}

func TestNativeFailurePreservesKnownUsage(t *testing.T) {
	t.Parallel()
	err, usage := collectUsage(t, "failed_usage")
	if err == nil || contract.FailureKindOf(err) == "" {
		t.Fatalf("failed attempt was not a typed failure: %v", err)
	}
	if len(usage) != 1 || usage[0]["known"] != true || usage[0]["input_tokens"] != 5 || usage[0]["output_tokens"] != 6 {
		t.Fatalf("usage was lost after the terminal failure: %v", usage)
	}
}

func TestNativeFailureRecordsUnknownUsage(t *testing.T) {
	t.Parallel()
	err, usage := collectUsage(t, "failed")
	if err == nil {
		t.Fatal("failed attempt succeeded")
	}
	if len(usage) != 1 || usage[0]["known"] != false {
		t.Fatalf("unknown usage was not recorded as unknown: %v", usage)
	}
	if usage[0]["input_tokens"] != 0 || usage[0]["output_tokens"] != 0 {
		t.Fatalf("unknown usage was reported as known values: %v", usage)
	}
}

func TestNativeUsageObservationFailureIsNotSwallowed(t *testing.T) {
	t.Parallel()
	want := errors.New("usage store unavailable")
	err := fakeProvider("ok").Run(context.Background(), testRequest(), func(context.Context, string, json.RawMessage) (string, error) {
		return "ok", nil
	}, func(kind string, _ map[string]any) error {
		if kind == "usage" {
			return want
		}
		return nil
	})
	if !errors.Is(err, want) {
		t.Fatalf("usage observation failure was swallowed: %v", err)
	}
}

func TestNativeUsageSurvivesPostCheckFailure(t *testing.T) {
	t.Parallel()
	var usage []map[string]any
	err := fakeProvider("usage_exit").Run(context.Background(), testRequest(), func(context.Context, string, json.RawMessage) (string, error) {
		return "ok", nil
	}, func(kind string, data map[string]any) error {
		if kind == "usage" {
			usage = append(usage, data)
		}
		return nil
	})
	if err == nil || contract.FailureKindOf(err) != contract.FailureProcess {
		t.Fatalf("post-terminal process failure was not reported: %v", err)
	}
	if len(usage) != 1 || usage[0]["known"] != true || usage[0]["input_tokens"] != 7 || usage[0]["output_tokens"] != 11 {
		t.Fatalf("post-check failure dropped terminal usage: %v", usage)
	}
}

func TestNativeHostInputLimitIsTyped(t *testing.T) {
	t.Parallel()
	request := testRequest()
	request.ContextSize = 1024
	request.System = strings.Repeat("x", 5000)
	err := fakeProvider("ok").Run(context.Background(), request, func(context.Context, string, json.RawMessage) (string, error) {
		return "ok", nil
	}, func(string, map[string]any) error { return nil })
	if contract.FailureKindOf(err) != contract.FailureHostInputLimit {
		t.Fatalf("host input limit kind=%q error=%v", contract.FailureKindOf(err), err)
	}
}

func TestNativeWithoutMemberLimitFollowsCLIConfig(t *testing.T) {
	t.Parallel()
	request := testRequest()
	request.System = "A scoped public test.\n" + strings.Repeat("x", 100001)
	if err := fakeProvider("ok").Run(context.Background(), request, func(context.Context, string, json.RawMessage) (string, error) {
		return "ok", nil
	}, func(string, map[string]any) error { return nil }); err != nil {
		t.Fatalf("empty context_size should leave the limit to the CLI: %v", err)
	}
}

func TestCapabilitiesFailClosed(t *testing.T) {
	t.Parallel()
	if capabilityError("claude", "2.1.301", "--tools") == nil || capabilityError("codex", "1", "--tools") == nil {
		t.Fatal("uninspected CLI capabilities were accepted")
	}
}

func TestUnsupportedExecutorsFailBeforeSpawn(t *testing.T) {
	t.Parallel()
	for _, id := range []string{"unknown"} {
		request := testRequest()
		request.Executor = id
		p := Provider{command: func(string, ...string) *exec.Cmd { t.Fatal("unsupported executor spawned"); return nil }}
		if p.Run(context.Background(), request, nil, nil) == nil {
			t.Errorf("%s unsupported executor succeeded", id)
		}
	}
}

func TestBridgeSecurityAndSerialization(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	inFlight, maximum, calls := 0, 0, 0
	b, err := bridge.New(context.Background(), testRequest().Tools, func(context.Context, string, json.RawMessage) (string, error) {
		mu.Lock()
		inFlight++
		maximum = max(maximum, inFlight)
		calls++
		mu.Unlock()
		time.Sleep(time.Millisecond)
		mu.Lock()
		inFlight--
		mu.Unlock()
		return "ok", nil
	}, func(string, map[string]any) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	invoke := func(host, origin, auth, name, arguments string) (int, bool) {
		raw := `{"jsonrpc":"2.0","id":1,"method":"tools/call","_meta":{"progressToken":"fixture"},"params":{"name":"` + name + `","arguments":` + arguments + `}}`
		req, _ := http.NewRequest(http.MethodPost, b.URL(), strings.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", auth)
		req.Header.Set("Origin", origin)
		if host != "" {
			req.Host = host
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Errorf("HTTP: %v", err)
			return 0, true
		}
		defer resp.Body.Close()
		var body struct {
			Result struct{ IsError bool } `json:"result"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&body)
		return resp.StatusCode, body.Result.IsError
	}
	auth := "Bearer " + b.Token()
	for _, fields := range [][3]string{{"evil.test", "", auth}, {"", "https://evil.test", auth}, {"", "", "Bearer wrong"}} {
		if code, _ := invoke(fields[0], fields[1], fields[2], "read_file", `{"path":"README.md"}`); code != http.StatusForbidden {
			t.Errorf("untrusted request status=%d", code)
		}
	}
	for _, input := range [][2]string{{"Bash", `{}`}, {"read_file", `{"path":42}`}, {"read_file", `{"path":"a","extra":true}`}} {
		if _, failed := invoke("", "", auth, input[0], input[1]); !failed {
			t.Fatal("invalid tool call accepted")
		}
	}
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			if _, failed := invoke("", "", auth, "read_file", `{"path":"README.md"}`); failed {
				t.Error("valid tool call failed")
			}
		})
	}
	wg.Wait()
	if maximum != 1 || calls != 5 {
		t.Fatalf("maximum=%d calls=%d", maximum, calls)
	}
}

func TestBridgePersistFailureStopsExecution(t *testing.T) {
	t.Parallel()
	b, err := bridge.New(context.Background(), testRequest().Tools, func(context.Context, string, json.RawMessage) (string, error) {
		return "ok", nil
	}, func(string, map[string]any) error { return errors.New("persist failure") })
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	b.Call(json.RawMessage(`{"name":"read_file","arguments":{"path":"README.md"}}`))
	if b.Failure() == nil {
		t.Fatal("persistence failure was not retained")
	}
}

func TestDiscoverDistinguishesVersionAndIsolationFailures(t *testing.T) {
	for _, test := range []struct {
		name, version, help, reason string
		supported                   bool
	}{
		{name: "compatible", version: "codex-cli 0.163.0", help: "--ignore-user-config --ignore-rules --ephemeral --sandbox --json", supported: true},
		{name: "newer capability-compatible version", version: "codex-cli 0.164.0", help: "--ignore-user-config --ignore-rules --ephemeral --sandbox --json", supported: true},
		{name: "known incompatible", version: "codex-cli 0.99.0", help: "--ignore-user-config --ignore-rules --ephemeral --sandbox --json", reason: "低于已验证的协议基线"},
		{name: "missing isolation", version: "codex-cli 0.164.0", help: "--json", reason: "缺少受限执行参数 --ignore-user-config"},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			script := "#!/bin/sh\ncase \"$1\" in\n--version) printf '%s\\n' '" + test.version + "';;\nexec) printf '%s\\n' '" + test.help + "';;\nesac\n"
			if err := os.WriteFile(filepath.Join(dir, "codex"), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir)
			for _, info := range Discover(t.Context()) {
				if info.ID == "codex" && (!info.Installed || info.Version != test.version || info.Supported != test.supported || !strings.Contains(info.Reason, test.reason)) {
					t.Fatalf("discovery=%+v", info)
				}
			}
		})
	}
}

func TestRequiredToolsPreflight(t *testing.T) {
	t.Parallel()
	request := testRequest()
	request.RequiredTools = []string{"publish_artifact"}
	err := fakeProvider("call").Run(context.Background(), request, func(context.Context, string, json.RawMessage) (string, error) {
		return "ok", nil
	}, func(string, map[string]any) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "required_tools_unavailable") {
		t.Fatalf("missing required tool was not blocked: %v", err)
	}
}

func TestUnknownOptionalNotificationIsCompatible(t *testing.T) {
	t.Parallel()
	events := []string{}
	err := fakeProvider("notice").Run(context.Background(), testRequest(), func(context.Context, string, json.RawMessage) (string, error) {
		return "ok", nil
	}, func(kind string, _ map[string]any) error { events = append(events, kind); return nil })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(events, ","), "native_notice") {
		t.Fatalf("optional notification was not recorded: %v", events)
	}
}

func TestUnknownToolActionFailsClosed(t *testing.T) {
	t.Parallel()
	err := fakeProvider("unknown_tool").Run(context.Background(), testRequest(), func(context.Context, string, json.RawMessage) (string, error) {
		return "ok", nil
	}, func(string, map[string]any) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "unknown tool action") {
		t.Fatalf("unknown tool action was ignored: %v", err)
	}
}

func TestProgramIdentityChangesWhenExecutableChanges(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "cli")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0700); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	first := programIdentity(path, info)
	time.Sleep(10 * time.Millisecond)
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	info, err = os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	second := programIdentity(path, info)
	if first == second {
		t.Fatalf("program identity ignored a binary replacement: %q", first)
	}
}

func TestProviderCheckUsesInjectedLauncher(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if _, err := (fakeProvider("call")).Check(context.Background(), "claude"); err != nil {
		t.Fatalf("injected launcher was ignored: %v", err)
	}
}

func TestCheckConnectionValidatesLocalConfiguration(t *testing.T) {
	claudeDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(claudeDir, "settings.json"), []byte(`{"env":{"ANTHROPIC_AUTH_TOKEN":"private-value"}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", claudeDir)
	err := (Provider{}).CheckConnection(context.Background(), "claude", "default")
	if err == nil || strings.Contains(err.Error(), "private-value") {
		t.Fatalf("invalid Claude config not diagnosed safely: %v", err)
	}
	codexDir := t.TempDir()
	t.Setenv("CODEX_HOME", codexDir)
	if err := (Provider{}).CheckConnection(context.Background(), "codex", "default"); err == nil {
		t.Fatal("missing Codex default model was accepted")
	}
}

func TestBridgeHasNoCumulativeToolBudget(t *testing.T) {
	t.Parallel()
	tools := append(testRequest().Tools, contract.Tool{Name: "publish_artifact", Description: "Publish", Schema: map[string]any{"type": "object", "properties": map[string]any{"body": map[string]any{"type": "string"}}, "required": []string{"body"}, "additionalProperties": false}})
	executions := 0
	b, err := bridge.New(context.Background(), tools, func(_ context.Context, name string, _ json.RawMessage) (string, error) {
		executions++
		if name == "publish_artifact" {
			return `{"accepted":true,"publication":"after_step_success"}`, nil
		}
		return "ok", nil
	}, func(string, map[string]any) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	call := json.RawMessage(`{"name":"read_file","arguments":{"path":"README.md"}}`)
	for range 120 {
		result, _ := b.Call(call).(map[string]any)
		if failed, _ := result["isError"].(bool); failed {
			t.Fatal("a healthy tool call was refused")
		}
	}
	published, _ := b.Call(json.RawMessage(`{"name":"publish_artifact","arguments":{"body":"public fixture"}}`)).(map[string]any)
	if failed, _ := published["isError"].(bool); failed {
		t.Fatalf("artifact publication was blocked after 120 calls: %v", published)
	}
	if err := b.Failure(); err != nil {
		t.Fatalf("cumulative tool count failed the step: %v", err)
	}
	if executions != 121 {
		t.Fatalf("executions=%d", executions)
	}
}
