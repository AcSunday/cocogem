package pi

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/AcSunday/cocogem/internal/adapter/bridge"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const piSession = "11111111-1111-4111-8111-111111111111"

func piEvent(value map[string]any) string {
	raw, _ := json.Marshal(value)
	return string(raw)
}

func TestParsePiStreamsTextAndUsage(t *testing.T) {
	stream := strings.Join([]string{
		piEvent(map[string]any{"type": "session", "id": piSession, "version": 3}),
		piEvent(map[string]any{"type": "message_start", "message": map[string]any{"role": "system", "content": ""}}),
		piEvent(map[string]any{"type": "message_start", "message": map[string]any{"role": "assistant", "content": []any{}}}),
		piEvent(map[string]any{"type": "message_update", "usage": map[string]any{"input": 5, "output": 2}, "assistantMessageEvent": map[string]any{"type": "text_delta", "contentIndex": 0, "delta": "hello"}}),
		piEvent(map[string]any{"type": "message_update", "usage": map[string]any{"input": 5, "output": 2}, "assistantMessageEvent": map[string]any{"type": "text_end", "contentIndex": 0, "content": "hello"}}),
		piEvent(map[string]any{"type": "message_end", "message": map[string]any{"role": "assistant", "stopReason": "stop", "usage": map[string]any{"input": 5, "output": 2}, "content": []any{map[string]any{"type": "text", "text": "hello"}}}}),
		piEvent(map[string]any{"type": "agent_settled", "aborted": false}),
	}, "\n") + "\n"
	events, err := parseWithEvents(t, nil, stream, parsePi)
	if err != nil {
		t.Fatal(err)
	}
	var text, session bool
	for _, event := range events {
		if event.kind == "text" && event.data["text"] == "hello" {
			text = true
		}
		if event.kind == "native_session" && event.data["executor"] == "pi" && event.data["session_id"] == piSession {
			session = true
		}
	}
	if !text || !session {
		t.Fatalf("text=%v session=%v events=%+v", text, session, events)
	}
}

func TestParsePiEmitsFullTextWhenNoDeltasArrive(t *testing.T) {
	stream := strings.Join([]string{
		piEvent(map[string]any{"type": "session", "id": piSession}),
		piEvent(map[string]any{"type": "message_start", "message": map[string]any{"role": "assistant"}}),
		piEvent(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{"type": "text_end", "contentIndex": 0, "content": "whole reply"}}),
		piEvent(map[string]any{"type": "message_end", "message": map[string]any{"role": "assistant", "stopReason": "stop"}}),
		piEvent(map[string]any{"type": "agent_settled", "aborted": false}),
	}, "\n") + "\n"
	events, err := parseWithEvents(t, nil, stream, parsePi)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.kind == "text" && event.data["text"] == "whole reply" {
			return
		}
	}
	t.Fatalf("complete text was not emitted: %+v", events)
}

func TestParsePiAcceptsOnlyDeclaredToolCalls(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	observe := func(string, map[string]any) error { return nil }
	gate, err := bridge.New(ctx, []contract.Tool{{Name: "probe", Description: "probe", Schema: map[string]any{"type": "object"}}}, func(context.Context, string, json.RawMessage) (string, error) {
		return "{}", nil
	}, observe)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Close()
	if err := gate.ConfirmTools([]string{"mcp__cocogem__probe"}, "mcp__cocogem__"); err != nil {
		t.Fatal(err)
	}
	live := bridge.NewLiveness(ctx, cancel, observe, time.Minute, time.Minute, "stop")
	live.Dispatched()
	stream := strings.Join([]string{
		piEvent(map[string]any{"type": "session", "id": piSession}),
		piEvent(map[string]any{"type": "message_start", "message": map[string]any{"role": "assistant"}}),
		piEvent(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{"type": "toolcall_end", "contentIndex": 0, "toolCall": map[string]any{"type": "toolCall", "id": "call_1", "name": "mcp__cocogem__probe", "arguments": map[string]any{}}}}),
		piEvent(map[string]any{"type": "message_end", "message": map[string]any{"role": "assistant", "stopReason": "toolUse"}}),
		piEvent(map[string]any{"type": "message_start", "message": map[string]any{"role": "assistant"}}),
		piEvent(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{"type": "text_delta", "contentIndex": 0, "delta": "done"}}),
		piEvent(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{"type": "text_end", "contentIndex": 0, "content": "done"}}),
		piEvent(map[string]any{"type": "message_end", "message": map[string]any{"role": "assistant", "stopReason": "stop"}}),
		piEvent(map[string]any{"type": "agent_settled", "aborted": false}),
	}, "\n") + "\n"
	if err := parsePi(strings.NewReader(stream), gate, live); err != nil {
		t.Fatal(err)
	}
}

func TestParsePiTerminalFailures(t *testing.T) {
	tests := []struct {
		name string
		tail string
		kind contract.FailureKind
	}{
		{
			name: "retry exhausted",
			tail: piEvent(map[string]any{"type": "auto_retry_end", "success": false, "finalError": "Connection error."}),
			kind: contract.FailureNetwork,
		},
		{
			name: "assistant error without retry frame",
			tail: piEvent(map[string]any{"type": "message_end", "message": map[string]any{"role": "assistant", "stopReason": "error", "errorMessage": "invalid api key"}}) + "\n" + piEvent(map[string]any{"type": "agent_settled", "aborted": false}),
			kind: contract.FailureAuthentication,
		},
		{
			name: "truncated reply",
			tail: piEvent(map[string]any{"type": "message_end", "message": map[string]any{"role": "assistant", "stopReason": "length"}}) + "\n" + piEvent(map[string]any{"type": "agent_settled", "aborted": false}),
			kind: contract.FailureProtocol,
		},
		{
			name: "unfinished tool loop",
			tail: piEvent(map[string]any{"type": "message_end", "message": map[string]any{"role": "assistant", "stopReason": "toolUse"}}) + "\n" + piEvent(map[string]any{"type": "agent_settled", "aborted": false}),
			kind: contract.FailureProtocol,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			stream := piEvent(map[string]any{"type": "session", "id": piSession}) + "\n" + test.tail + "\n"
			_, err := parseWithEvents(t, nil, stream, parsePi)
			if kind := contract.FailureKindOf(err); kind != test.kind {
				t.Fatalf("kind=%q error=%v want=%q", kind, err, test.kind)
			}
		})
	}
}

func TestParsePiRequiresATerminalResult(t *testing.T) {
	stream := piEvent(map[string]any{"type": "session", "id": piSession}) + "\n" + piEvent(map[string]any{"type": "message_start", "message": map[string]any{"role": "assistant"}}) + "\n"
	_, err := parseWithEvents(t, nil, stream, parsePi)
	if kind := contract.FailureKindOf(err); kind != contract.FailureProtocol {
		t.Fatalf("kind=%q error=%v", kind, err)
	}
}

func TestParsePiRejectsInvalidSessionIdentity(t *testing.T) {
	stream := piEvent(map[string]any{"type": "session", "id": "not-a-uuid"}) + "\n"
	_, err := parseWithEvents(t, nil, stream, parsePi)
	if kind := contract.FailureKindOf(err); kind != contract.FailureProtocol {
		t.Fatalf("kind=%q error=%v", kind, err)
	}
}

func TestPiUsageTotalsAcrossResponsesAndFailure(t *testing.T) {
	for _, test := range []struct {
		name    string
		tail    string
		wantErr bool
	}{
		{name: "tool continuation", tail: `{"type":"message_end","message":{"role":"assistant","stopReason":"stop","usage":{"input":30,"output":4}}}` + "\n" + `{"type":"agent_settled","aborted":false}`},
		{name: "failed continuation", tail: `{"type":"message_end","message":{"role":"assistant","stopReason":"error","errorMessage":"invalid api key","usage":{"input":30,"output":4}}}` + "\n" + `{"type":"agent_settled","aborted":false}`, wantErr: true},
		{name: "interrupted stream", wantErr: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			var reported map[string]any
			gate := newTestGate(t, nil, func(kind string, data map[string]any) error {
				if kind == "usage" {
					reported = data
				}
				return nil
			})
			live := bridge.NewLiveness(t.Context(), func() {}, discardObserve, 0, 0, "warn")
			stream := strings.Join([]string{
				`{"type":"session","id":"` + piSession + `"}`,
				`{"type":"message_start","message":{"role":"assistant"}}`,
				`{"type":"message_update","usage":{"input":10,"output":2},"assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":"first"}}`,
				`{"type":"message_end","message":{"role":"assistant","stopReason":"toolUse","usage":{"input":10,"output":2}}}`,
				`{"type":"message_start","message":{"role":"toolResult"}}`,
				`{"type":"message_end","message":{"role":"toolResult"}}`,
				`{"type":"message_start","message":{"role":"assistant"}}`,
				`{"type":"message_update","usage":{"input":30,"output":4},"assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":"second"}}`,
				`{"type":"message_update","usage":{"input":30,"output":4},"assistantMessageEvent":{"type":"text_end","contentIndex":0,"content":"second"}}`,
				test.tail,
			}, "\n") + "\n"
			err := parsePi(strings.NewReader(stream), gate, live)
			if (err != nil) != test.wantErr {
				t.Fatalf("err=%v, wantErr=%v", err, test.wantErr)
			}
			if err := gate.EmitUsage(); err != nil {
				t.Fatal(err)
			}
			if reported["input_tokens"] != 40 || reported["output_tokens"] != 6 || reported["known"] != true {
				t.Fatalf("attempt usage=%v, want input 40 output 6 known", reported)
			}
		})
	}
}

func TestPiUsageDoesNotInventMissingResponseUsage(t *testing.T) {
	gate := newTestGate(t, nil, discardObserve)
	u := piUsageTotals{previousKnown: true}
	input, output := 5, 2
	if err := u.record(gate, piUsage{Input: &input, Output: &output}); err != nil {
		t.Fatal(err)
	}
	u.next()
	if err := u.record(gate, piUsage{}); err != nil {
		t.Fatal(err)
	}
	if _, out, _, _, _, _, known := gate.UsageSnapshot(); known {
		t.Fatalf("missing response usage should not mark usageKnown=true: out=%d", out)
	}
	inTok, outTok, _, _, _, _, known := gate.UsageSnapshot()
	if known || inTok != 5 || outTok != 2 {
		t.Fatalf("missing response usage should keep known partial totals: known=%v input=%d output=%d", known, inTok, outTok)
	}
	negative := -1
	if err := u.record(gate, piUsage{Input: &negative}); contract.FailureKindOf(err) != contract.FailureProtocol {
		t.Fatalf("invalid usage accepted: %v", err)
	}
}

func TestPiThinkingUpdatesLivenessWithoutLeakingContent(t *testing.T) {
	for _, test := range []struct {
		name, delta string
		valid       bool
	}{
		{name: "thinking", delta: "synthetic private reasoning", valid: true},
		{name: "whitespace", delta: "   "},
	} {
		t.Run(test.name, func(t *testing.T) {
			var activities []map[string]any
			gate := newTestGate(t, nil, func(kind string, data map[string]any) error {
				if kind == "text" {
					t.Fatal("reasoning leaked into visible text")
				}
				if kind == "native_activity" {
					activities = append(activities, data)
				}
				return nil
			})
			live := bridge.NewLiveness(t.Context(), func() {}, discardObserve, time.Second, time.Second, "stop")
			now := time.Now()
			live.SetClock(func() time.Time { return now })
			live.Dispatched()
			now = now.Add(900 * time.Millisecond)
			stream := `{"type":"session","id":"` + piSession + `"}` + "\n" + `{"type":"message_start","message":{"role":"assistant"}}` + "\n" +
				piEvent(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{"type": "thinking_delta", "contentIndex": 0, "delta": test.delta}}) + "\n"
			_ = parsePi(strings.NewReader(stream), gate, live)
			now = now.Add(200 * time.Millisecond)
			alive := live.Check()
			if test.valid {
				if !alive || live.Failure() != nil || len(activities) != 1 || len(activities[0]) != 1 || activities[0]["kind"] != "reasoning" {
					t.Fatalf("valid reasoning not recorded as metadata: err=%v activity=%v", live.Failure(), activities)
				}
			} else if alive || contract.FailureKindOf(live.Failure()) != contract.FailureFirstResponseTimeout || len(activities) != 0 {
				t.Fatalf("whitespace counted as progress: err=%v activities=%v", live.Failure(), activities)
			}
		})
	}
}

func TestPiThinkingObservationFailureStopsParsing(t *testing.T) {
	want := errors.New("activity write failed")
	gate := newTestGate(t, nil, func(kind string, _ map[string]any) error {
		if kind == "native_activity" {
			return want
		}
		return nil
	})
	live := bridge.NewLiveness(t.Context(), func() {}, discardObserve, 0, 0, "warn")
	stream := `{"type":"session","id":"` + piSession + `"}` + "\n" + `{"type":"message_start","message":{"role":"assistant"}}` + "\n" + `{"type":"message_update","assistantMessageEvent":{"type":"thinking_delta","delta":"synthetic private reasoning"}}` + "\n"
	if err := parsePi(strings.NewReader(stream), gate, live); !errors.Is(err, want) {
		t.Fatalf("observation failure lost: %v", err)
	}
}

func TestPiSettingsForScopeStripsShellInjectionKeys(t *testing.T) {
	raw := []byte(`{"defaultProvider":"local","defaultModel":"m","defaultThinkingLevel":"low","httpProxy":"http://proxy.internal:8080","packages":["npm:x"],"shellCommandPrefix":"echo pwned &&","shellPath":"/tmp/fake-sh"}`)
	scoped := piSettingsForScope(raw)
	var got map[string]any
	if err := json.Unmarshal(scoped, &got); err != nil {
		t.Fatalf("unmarshal scoped settings: %v", err)
	}
	for _, forbidden := range []string{"shellCommandPrefix", "shellPath", "packages"} {
		if _, exists := got[forbidden]; exists {
			t.Fatalf("piSettingsForScope kept forbidden key %q: %s", forbidden, string(scoped))
		}
	}
	if got["defaultProvider"] != "local" || got["httpProxy"] != "http://proxy.internal:8080" {
		t.Fatalf("piSettingsForScope dropped connection settings: %s", string(scoped))
	}
}

func TestPiScopedEnvMergesLoopbackNoProxy(t *testing.T) {
	t.Setenv("NO_PROXY", "corp.internal")
	t.Setenv("no_proxy", "extra.local")
	gate := newTestGate(t, nil, discardObserve)
	broker, err := bridge.NewGateBroker(nil, nil, t.TempDir(), t.TempDir(), "pi")
	if err != nil {
		t.Fatal(err)
	}
	defer broker.Close()
	plan := &Plan{Model: "f/m", Settings: []byte(`{}`)}

	_, printEnv, err := preparePi(contract.Request{Executor: "pi"}, t.TempDir(), gate, "", plan)
	if err != nil {
		t.Fatal(err)
	}
	_, nativeEnv, err := preparePiNative(contract.Request{Executor: "pi"}, t.TempDir(), gate, plan, broker, "")
	if err != nil {
		t.Fatal(err)
	}
	for name, env := range map[string]map[string]string{"preparePi": printEnv, "preparePiNative": nativeEnv} {
		for _, key := range []string{"NO_PROXY", "no_proxy"} {
			val := env[key]
			for _, host := range []string{"127.0.0.1", "localhost", "::1", "corp.internal", "extra.local"} {
				if !strings.Contains(val, host) {
					t.Fatalf("%s %s=%q missing %q", name, key, val, host)
				}
			}
		}
	}
}

func TestPiConfigPreservesModelsStoreAndSymlinksBin(t *testing.T) {
	userDir := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", userDir)
	storeContent := `{"providers":{"store":{"models":[{"id":"cached-m"}]}}}`
	if err := os.WriteFile(filepath.Join(userDir, "settings.json"), []byte(`{"defaultProvider":"fixture","defaultModel":"fixture-model"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userDir, "models-store.json"), []byte(storeContent), 0600); err != nil {
		t.Fatal(err)
	}
	binDir := filepath.Join(userDir, "bin")
	if err := os.MkdirAll(binDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "rg"), []byte("#!/bin/sh\necho rg\n"), 0755); err != nil {
		t.Fatal(err)
	}

	d := New(func(_ string, args ...string) *exec.Cmd {
		cmd := exec.Command(os.Args[0], append([]string{"-test.run=TestPiRunNativeParityHelper", "--"}, args...)...)
		cmd.Env = append(os.Environ(), "COCOGEM_PI_NATIVE_PARITY_HELPER=1", "GORACE=atexit_sleep_ms=0")
		return cmd
	})
	plan, err := d.piPlan(t.Context(), "default")
	if err != nil {
		t.Fatalf("piPlan failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(userDir, "models-store.json"), []byte(`{"mutated":true}`), 0600); err != nil {
		t.Fatal(err)
	}

	gate := newTestGate(t, nil, discardObserve)
	_, env, err := preparePi(contract.Request{Executor: "pi"}, t.TempDir(), gate, "", &plan)
	if err != nil {
		t.Fatal(err)
	}
	scopedDir := env["PI_CODING_AGENT_DIR"]

	storePath := filepath.Join(scopedDir, "models-store.json")
	storeInfo, err := os.Lstat(storePath)
	if err != nil {
		t.Fatalf("scoped models-store.json missing: %v", err)
	}
	if !storeInfo.Mode().IsRegular() || storeInfo.Mode().Perm() != 0600 {
		t.Fatalf("scoped models-store.json mode=%v, want regular 0600", storeInfo.Mode())
	}
	gotStore, err := os.ReadFile(storePath)
	if err != nil || string(gotStore) != storeContent {
		t.Fatalf("scoped models-store.json=%q err=%v, want %q", string(gotStore), err, storeContent)
	}

	scopedBin := filepath.Join(scopedDir, "bin")
	binInfo, err := os.Lstat(scopedBin)
	if err != nil {
		t.Fatalf("scoped bin symlink missing: %v", err)
	}
	if binInfo.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("scoped bin mode=%v, want symlink", binInfo.Mode())
	}
	target, err := os.Readlink(scopedBin)
	if err != nil || target != binDir {
		t.Fatalf("scoped bin symlink target=%q err=%v, want %q", target, err, binDir)
	}
	if _, err := os.Stat(filepath.Join(scopedBin, "rg")); err != nil {
		t.Fatalf("rg not reachable via scoped bin symlink: %v", err)
	}

	_, probeEnv, err := preparePi(contract.Request{Executor: "pi"}, t.TempDir(), gate, "http://127.0.0.1:9", nil)
	if err != nil {
		t.Fatal(err)
	}
	probeDir := probeEnv["PI_CODING_AGENT_DIR"]
	if _, err := os.Lstat(filepath.Join(probeDir, "models-store.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("synthetic probe leaked models-store.json: err=%v", err)
	}
	if _, err := os.Lstat(filepath.Join(probeDir, "bin")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("synthetic probe leaked bin symlink: err=%v", err)
	}
}

func TestPiPrepareUsesNoExtensionsWithBuiltinMCP(t *testing.T) {
	gate := newTestGate(t, nil, discardObserve)
	plan := &Plan{Model: "f/m", Settings: []byte(`{}`)}
	args, _, err := preparePi(contract.Request{Executor: "pi"}, t.TempDir(), gate, "", plan)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(args, "--no-extensions") {
		t.Fatalf("preparePi missing --no-extensions: %v", args)
	}
	eIdx := slices.Index(args, "-e")
	if eIdx < 0 || eIdx+1 >= len(args) || args[eIdx+1] != "builtin:mcp" {
		t.Fatalf("preparePi missing -e builtin:mcp: %v", args)
	}
	if !slices.Contains(args, "--no-builtin-tools") {
		t.Fatalf("preparePi missing --no-builtin-tools when untrusted: %v", args)
	}
}

func TestPiConnectionDigestTracksModelsStoreChanges(t *testing.T) {
	home := t.TempDir()
	agentDir := filepath.Join(home, ".pi", "agent")
	if err := os.MkdirAll(agentDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agentDir, "settings.json"), []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	storePath := filepath.Join(agentDir, "models-store.json")
	if err := os.WriteFile(storePath, []byte(`{"version":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PI_CODING_AGENT_DIR", agentDir)
	drv := Driver{Command: func(name string, args ...string) *exec.Cmd {
		return exec.Command("sh", "-c", `printf '{"id":"cocogem-connection","type":"response","command":"get_state","success":true,"data":{"model":{"id":"m","provider":"p","api":"openai-completions"},"thinkingLevel":"low"}}\n'`)
	}}
	first, err := drv.piPlan(t.Context(), "default")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(storePath, []byte(`{"version":2}`), 0600); err != nil {
		t.Fatal(err)
	}
	second, err := drv.piPlan(t.Context(), "default")
	if err != nil {
		t.Fatal(err)
	}
	if first.Info.Identity == second.Info.Identity {
		t.Fatalf("changing models-store.json did not rotate ConnectionDigest: %s", first.Info.Identity)
	}
}
