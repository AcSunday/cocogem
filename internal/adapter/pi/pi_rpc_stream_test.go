package pi

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/AcSunday/cocogem/internal/adapter/bridge"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/proc"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// blockingReader delivers the given lines and then blocks forever, like Pi's
// long-lived RPC stdout when stdin stays open. A terminal frame must end the
// read without waiting for EOF.
type blockingReader struct {
	lines []string
	index int
	done  chan struct{}
}

func newBlockingReader(lines ...string) *blockingReader {
	return &blockingReader{lines: lines, done: make(chan struct{})}
}

func (r *blockingReader) Read(p []byte) (int, error) {
	if r.index < len(r.lines) {
		line := r.lines[r.index]
		r.index++
		if len(line) > len(p) {
			// One frame per Read is enough for bufio.Scanner.
			copy(p, line[:len(p)])
			r.lines[r.index-1] = line[len(p):]
			r.index--
			return len(p), nil
		}
		copy(p, line)
		return len(line), nil
	}
	<-r.done
	return 0, io.EOF
}

// piRecord encodes one RPC line.
func piRecord(t *testing.T, value map[string]any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded) + "\n"
}

// settledLines is a complete, successful Pi run: session state, prompt
// acceptance, one assistant message and agent_settled.
func settledLines(t *testing.T) []string {
	return []string{
		piRecord(t, map[string]any{"id": "cocogem-state", "type": "response", "command": "get_state", "success": true,
			"data": map[string]any{"sessionId": piSession}}),
		piRecord(t, map[string]any{"id": "cocogem-prompt", "type": "response", "command": "prompt", "success": true,
			"data": map[string]any{"disposition": "started"}}),
		piRecord(t, map[string]any{"type": "message_start", "message": map[string]any{"role": "assistant"}}),
		piRecord(t, map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{
			"type": "text_delta", "contentIndex": 0, "delta": "done"}}),
		piRecord(t, map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{
			"type": "text_end", "contentIndex": 0, "content": "done"}}),
		piRecord(t, map[string]any{"type": "message_end", "message": map[string]any{
			"role": "assistant", "stopReason": "stop"}}),
		piRecord(t, map[string]any{"type": "agent_settled", "aborted": false}),
	}
}

// A confirmed terminal must end the read immediately, before stdin closes.
func TestParsePiRPCTerminalEndsReadWithoutEOF(t *testing.T) {
	gate := newTestGate(t, nil, discardObserve)
	reader := newBlockingReader(settledLines(t)...)
	defer close(reader.done)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- parsePiRPC(reader, gate, nil, newTestPiStdin()) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("a settled run was reported as a failure: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("parse kept reading after agent_settled; the RPC stdin never closed")
	}
}

// A failure before any terminal must also return instead of blocking on EOF.
func TestParsePiRPCFailureEndsReadWithoutEOF(t *testing.T) {
	gate := newTestGate(t, nil, discardObserve)
	reader := newBlockingReader(
		piRecord(t, map[string]any{"id": "cocogem-state", "type": "response", "command": "get_state", "success": false, "error": "no model"}),
	)
	defer close(reader.done)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- parsePiRPC(reader, gate, nil, newTestPiStdin()) }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a rejected state query was treated as success")
		}
	case <-ctx.Done():
		t.Fatal("parse blocked after a terminal failure")
	}
}

// A rejected prompt is terminal too: Pi never starts a run for it.
func TestParsePiRPCRejectedPromptIsTerminal(t *testing.T) {
	gate := newTestGate(t, nil, discardObserve)
	reader := newBlockingReader(
		piRecord(t, map[string]any{"id": "cocogem-state", "type": "response", "command": "get_state", "success": true,
			"data": map[string]any{"sessionId": piSession}}),
		piRecord(t, map[string]any{"id": "cocogem-prompt", "type": "response", "command": "prompt", "success": false,
			"error": "invalid api key"}),
	)
	defer close(reader.done)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- parsePiRPC(reader, gate, nil, newTestPiStdin()) }()
	select {
	case err := <-done:
		if contract.FailureKindOf(err) != contract.FailureAuthentication {
			t.Fatalf("rejected prompt error=%v, want authentication", err)
		}
	case <-ctx.Done():
		t.Fatal("a rejected prompt blocked the parser")
	}
}

// Text alone is not a terminal: a stream that ends without agent_settled is a
// protocol failure, never a success.
func TestParsePiRPCTextWithoutSettleIsNotSuccess(t *testing.T) {
	gate := newTestGate(t, nil, discardObserve)
	lines := settledLines(t)
	// A non-blocking reader that ends right after the text frames: EOF without
	// agent_settled must never become a successful run.
	stream := strings.NewReader(strings.Join(lines[:len(lines)-1], ""))
	err := parsePiRPC(stream, gate, nil, newTestPiStdin())
	if contract.FailureKindOf(err) != contract.FailureProtocol {
		t.Fatalf("error=%v, want a protocol failure", err)
	}
}

// The whole tool lifecycle carries one identity, and the tool output is the
// CLI's own bounded result.
func TestParsePiRPCToolLifecycleUsesOneIdentityAndRealOutput(t *testing.T) {
	var events []capturedEvent
	gate := newTestGate(t, nil, func(kind string, data map[string]any) error {
		events = append(events, capturedEvent{kind: kind, data: data})
		return nil
	})
	gate.SetNative([]string{"bash"})
	lines := []string{
		piRecord(t, map[string]any{"id": "cocogem-state", "type": "response", "command": "get_state", "success": true,
			"data": map[string]any{"sessionId": piSession}}),
		piRecord(t, map[string]any{"id": "cocogem-prompt", "type": "response", "command": "prompt", "success": true,
			"data": map[string]any{"disposition": "started"}}),
		piRecord(t, map[string]any{"type": "message_start", "message": map[string]any{"role": "assistant"}}),
		piRecord(t, map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{
			"type": "toolcall_end", "contentIndex": 0,
			"toolCall": map[string]any{"id": "call_x", "name": "bash", "arguments": map[string]any{}}}}),
		piRecord(t, map[string]any{"type": "tool_execution_start", "toolCallId": "call_x", "toolName": "bash",
			"args": map[string]any{"command": "printf hi"}}),
		piRecord(t, map[string]any{"type": "tool_execution_update", "toolCallId": "call_x", "toolName": "bash"}),
		piRecord(t, map[string]any{"type": "tool_execution_end", "toolCallId": "call_x", "toolName": "bash",
			"isError": false, "result": map[string]any{
				"content":           []any{map[string]any{"type": "text", "text": "hi from tool"}},
				"structuredContent": map[string]any{"output": "hi from tool", "exit_code": 3}}}),
		piRecord(t, map[string]any{"type": "message_end", "message": map[string]any{
			"role": "assistant", "stopReason": "stop"}}),
		piRecord(t, map[string]any{"type": "agent_settled", "aborted": false}),
	}
	reader := newBlockingReader(lines...)
	defer close(reader.done)
	if err := parsePiRPC(reader, gate, nil, newTestPiStdin()); err != nil {
		t.Fatalf("the tool run failed: %v", err)
	}
	var started, finished map[string]any
	for _, event := range events {
		switch event.kind {
		case "tool_started":
			started = event.data
		case "tool_finished":
			finished = event.data
		}
	}
	if started == nil || finished == nil {
		t.Fatalf("tool lifecycle incomplete: %+v", events)
	}
	if started["tool_call_id"] != "pi:call_x" || finished["tool_call_id"] != "pi:call_x" {
		t.Fatalf("lifecycle ids started=%v finished=%v, want one pi:call_x",
			started["tool_call_id"], finished["tool_call_id"])
	}
	output, _ := finished["output"].(string)
	if !strings.Contains(output, "hi from tool") || !strings.Contains(output, "exit_code=3") {
		t.Fatalf("tool output=%q, want the CLI's own text and exit code", output)
	}
	if finished["status"] != "succeeded" {
		t.Fatalf("status=%v, want succeeded", finished["status"])
	}
}

func TestParsePiRPCHostToolDoesNotDuplicateBridgeLifecycle(t *testing.T) {
	var events []capturedEvent
	gate := newTestGate(t, []contract.Tool{{Name: "probe", Schema: map[string]any{"type": "object"}}}, func(kind string, data map[string]any) error {
		events = append(events, capturedEvent{kind: kind, data: data})
		return nil
	})
	lines := []string{
		piRecord(t, map[string]any{"id": "cocogem-state", "type": "response", "command": "get_state", "success": true, "data": map[string]any{"sessionId": piSession}}),
		piRecord(t, map[string]any{"id": "cocogem-prompt", "type": "response", "command": "prompt", "success": true, "data": map[string]any{"disposition": "started"}}),
		piRecord(t, map[string]any{"type": "message_start", "message": map[string]any{"role": "assistant"}}),
		piRecord(t, map[string]any{"type": "tool_execution_start", "toolCallId": "host_call", "toolName": "mcp__cocogem__probe", "args": map[string]any{}}),
		piRecord(t, map[string]any{"type": "tool_execution_end", "toolCallId": "host_call", "toolName": "mcp__cocogem__probe", "isError": false}),
		piRecord(t, map[string]any{"type": "message_end", "message": map[string]any{"role": "assistant", "stopReason": "stop"}}),
		piRecord(t, map[string]any{"type": "agent_settled", "aborted": false}),
	}
	reader := newBlockingReader(lines...)
	defer close(reader.done)
	if err := parsePiRPC(reader, gate, nil, newTestPiStdin()); err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.kind == "tool_started" || event.kind == "tool_finished" {
			t.Fatalf("the Pi stream duplicated the host bridge lifecycle: %+v", event)
		}
	}
	events = nil
	lines[4] = piRecord(t, map[string]any{"type": "tool_execution_end", "toolCallId": "host_call", "toolName": "mcp__cocogem__probe", "isError": true})
	failed := newBlockingReader(lines...)
	defer close(failed.done)
	if err := parsePiRPC(failed, gate, nil, newTestPiStdin()); err != nil {
		t.Fatal(err)
	}
	var noticed bool
	for _, event := range events {
		noticed = noticed || event.kind == "native_notice" && event.data["kind"] == "pi_host_tool_failed"
	}
	if !noticed {
		t.Fatal("a failed host tool with no bridge lifecycle was hidden")
	}
}

// The identity helpers must agree for the exact forms both adapters produce.
func TestNativeToolIDIsCanonical(t *testing.T) {
	if got := bridge.NativeToolID("pi", "call_1"); got != "pi:call_1" {
		t.Fatalf("pi id=%q", got)
	}
	if got := bridge.NativeToolID("pi", "pi:call_1"); got != "pi:call_1" {
		t.Fatalf("already-prefixed pi id=%q", got)
	}
	if got := bridge.NativeToolID("agy", "abc"); got != "agy:abc" {
		t.Fatalf("agy id=%q", got)
	}
	if got := bridge.NativeToolID("agy", ""); got != "" {
		t.Fatalf("empty id=%q, want empty", got)
	}
	if !bridge.NativeToolIDMatches("pi:call_1", "call_1") || !bridge.NativeToolIDMatches("call_1", "pi:call_1") {
		t.Fatal("equivalent ids were not matched")
	}
	if bridge.NativeToolIDMatches("pi:call_1", "pi:call_2") || bridge.NativeToolIDMatches("", "pi:call_1") {
		t.Fatal("distinct ids were matched")
	}
}

// piToolResultOutput never invents output and always bounds it.
func TestPiToolResultOutputIsBoundedAndHonest(t *testing.T) {
	if got := piToolResultOutput(nil); got != "" {
		t.Fatalf("empty result rendered as %q", got)
	}
	exit, text := 7, "out"
	raw, _ := json.Marshal(map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": text}},
		"structuredContent": map[string]any{"exit_code": exit},
	})
	got := piToolResultOutput(raw)
	if !strings.Contains(got, text) || !strings.Contains(got, "exit_code=7") {
		t.Fatalf("rendered=%q", got)
	}
	long := strings.Repeat("a", 10000)
	bounded, _ := json.Marshal(map[string]any{"content": []any{map[string]any{"type": "text", "text": long}}})
	if out := piToolResultOutput(bounded); len(out) > 4096 {
		t.Fatalf("tool output not bounded: %d bytes", len(out))
	}
	if got := piToolResultOutput(json.RawMessage(`"plain"`)); got != `"plain"` {
		t.Fatalf("unexpected fallback=%q", got)
	}
}

func TestPiToolResultOutputHandlesStringStructuredContent(t *testing.T) {
	raw := json.RawMessage(`{"content":[{"type":"text","text":"line 1\nline 2"}],"structuredContent":"line 1\nline 2"}`)
	got := piToolResultOutput(raw)
	if got != "line 1\nline 2" {
		t.Fatalf("piToolResultOutput(string structuredContent) = %q, want %q", got, "line 1\nline 2")
	}
	rawNull := json.RawMessage(`{"content":[{"type":"text","text":"only text"}],"structuredContent":null}`)
	if got := piToolResultOutput(rawNull); got != "only text" {
		t.Fatalf("piToolResultOutput(null structuredContent) = %q, want %q", got, "only text")
	}
	rawObjWhitespace := json.RawMessage(`{"content":[{"type":"text","text":"cmd out"}],"structuredContent":  {"output":"cmd out","exit_code":2}}`)
	if got := piToolResultOutput(rawObjWhitespace); got != "cmd out\nexit_code=2" {
		t.Fatalf("piToolResultOutput(whitespace object structuredContent) = %q, want %q", got, "cmd out\nexit_code=2")
	}
}

func TestParsePiRPCIgnoresStandardNonTerminalEventsWithoutExhaustingNoticeCap(t *testing.T) {
	var notices []capturedEvent
	gate := newTestGate(t, []contract.Tool{{Name: "probe", Schema: map[string]any{"type": "object"}}}, func(kind string, data map[string]any) error {
		if kind == "native_notice" {
			notices = append(notices, capturedEvent{kind: kind, data: data})
		}
		return nil
	})
	standardEvents := []string{
		"agent_start", "agent_end", "turn_start", "turn_end",
		"entry_appended", "session_info_changed", "thinking_level_changed",
		"queue_update", "compaction_start", "compaction_end",
		"summarization_retry_start", "summarization_retry_end", "extension_ui_request",
	}
	lines := []string{
		piRecord(t, map[string]any{"id": "cocogem-state", "type": "response", "command": "get_state", "success": true,
			"data": map[string]any{"sessionId": piSession}}),
		piRecord(t, map[string]any{"id": "cocogem-prompt", "type": "response", "command": "prompt", "success": true,
			"data": map[string]any{"disposition": "started"}}),
	}
	for range 5 {
		for _, eventType := range standardEvents {
			lines = append(lines, piRecord(t, map[string]any{"type": eventType}))
		}
	}
	lines = append(lines,
		piRecord(t, map[string]any{"type": "message_start", "message": map[string]any{"role": "assistant"}}),
		piRecord(t, map[string]any{"type": "tool_execution_start", "toolCallId": "host_call", "toolName": "mcp__cocogem__probe", "args": map[string]any{}}),
		piRecord(t, map[string]any{"type": "tool_execution_end", "toolCallId": "host_call", "toolName": "mcp__cocogem__probe", "isError": true}),
		piRecord(t, map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{"type": "text_end", "contentIndex": 0, "content": "done"}}),
		piRecord(t, map[string]any{"type": "message_end", "message": map[string]any{"role": "assistant", "stopReason": "stop"}}),
		piRecord(t, map[string]any{"type": "agent_settled", "aborted": false}),
	)
	reader := newBlockingReader(lines...)
	defer close(reader.done)
	if err := parsePiRPC(reader, gate, nil, newTestPiStdin()); err != nil {
		t.Fatalf("parsePiRPC failed: %v", err)
	}
	if len(notices) != 1 || notices[0].data["kind"] != "pi_host_tool_failed" {
		t.Fatalf("notices = %+v (count=%d), want exactly 1 notice for pi_host_tool_failed", notices, len(notices))
	}
}

func TestPiRPCRejectsChangedResumeIdentity(t *testing.T) {
	gate := newTestGate(t, nil, discardObserve)
	gate.SetSession("resume", "11111111-1111-4111-8111-111111111111", true)
	reader := newBlockingReader(
		piRecord(t, map[string]any{"id": "cocogem-state", "type": "response", "command": "get_state", "success": true,
			"data": map[string]any{"sessionId": "22222222-2222-4222-8222-222222222222"}}),
	)
	defer close(reader.done)
	err := parsePiRPC(reader, gate, nil, newTestPiStdin())
	if err == nil || !strings.Contains(err.Error(), "session") {
		t.Fatalf("expected changed session error, got err=%v", err)
	}
}

var _ = errors.New

// newTestPiStdin builds an input sink that records nothing; the parser only
// needs somewhere to write the state query and prompt.
func newTestPiStdin() *piRPCStdin {
	return &piRPCStdin{stdin: writeCloser{discardWriter{}}}
}

// discardWriter accepts and drops RPC writes.
type discardWriter struct{}

func (discardWriter) Write(p []byte) (int, error) { return len(p), nil }

// writeCloser adapts a writer to the stdin interface.
type writeCloser struct{ discardWriter }

func (writeCloser) Close() error { return nil }

func TestStreamPiRPCRealExitWithEscapedSetsidChildHoldingStdout(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("unix process test")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()

	pidFile := filepath.Join(t.TempDir(), "pi-rpc-escaped.pid")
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
session_id = sys.argv[2]
for line in sys.stdin:
    msg = json.loads(line)
    mtype = msg.get("type")
    if mtype == "get_state":
        sys.stdout.write(json.dumps({"id":"cocogem-state","type":"response","command":"get_state","success":True,"data":{"sessionId":session_id}}) + "\n")
        sys.stdout.flush()
    elif mtype == "prompt":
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
        sys.stdout.write(json.dumps({"id":"cocogem-prompt","type":"response","command":"prompt","success":True,"data":{"disposition":"started"}}) + "\n")
        sys.stdout.write(json.dumps({"type":"message_start","message":{"role":"assistant"}}) + "\n")
        sys.stdout.write(json.dumps({"type":"message_update","assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":"done"}}) + "\n")
        sys.stdout.write(json.dumps({"type":"message_update","assistantMessageEvent":{"type":"text_end","contentIndex":0,"content":"done"}}) + "\n")
        sys.stdout.write(json.dumps({"type":"message_end","message":{"role":"assistant","stopReason":"stop"}}) + "\n")
        sys.stdout.write(json.dumps({"type":"agent_settled","aborted":False}) + "\n")
        sys.stdout.flush()
        os._exit(0)
`
	gate := newTestGate(t, nil, discardObserve)
	live := bridge.NewLiveness(ctx, cancel, discardObserve, 0, 0, "warn")
	cmd := exec.Command("python3", "-c", py, pidFile, piSession)
	started := time.Now()
	err := streamPiRPC(ctx, cmd, gate, live, "hello")
	if elapsed := time.Since(started); elapsed > 8*time.Second {
		t.Fatalf("Pi RPC hung with escaped setsid child: %s", elapsed)
	}
	raw, readErr := os.ReadFile(pidFile)
	if readErr != nil {
		t.Fatalf("escaped child pid file missing: %v", readErr)
	}
	parts := strings.SplitN(strings.TrimSpace(string(raw)), "\n", 2)
	childPID, _ := strconv.Atoi(parts[0])
	if cur, inspErr := proc.Inspect(childPID); inspErr == nil && cur.Start == parts[1] {
		if contract.FailureKindOf(err) != contract.FailureProcessUncertain || !contract.HasUntrackedProcessUncertainty(err) {
			t.Fatalf("surviving escaped Pi RPC child did not report UntrackedProcess FailureProcessUncertain: %v", err)
		}
	} else if err != nil {
		t.Fatalf("Pi RPC failed despite reaped escaped child: %v", err)
	}
}
