package opencode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/AcSunday/cocogem/internal/adapter/bridge"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"io"
	"strings"
	"testing"
	"time"
)

const openCodeSession = "ses_abcdefghijklmnopqrstuvwxyz"

func openCodeSSE(kind string, fields map[string]any) string {
	if fields == nil {
		fields = map[string]any{}
	}
	fields["sessionID"] = openCodeSession
	if _, ok := fields["assistantMessageID"]; !ok {
		fields["assistantMessageID"] = "msg"
	}
	raw, _ := json.Marshal(map[string]any{"id": kind + fmt.Sprint(fields), "type": kind, "data": fields})
	return "data: " + string(raw) + "\n\n"
}
func openCodeStart() string { return openCodeSSE("session.step.started", nil) }
func openCodeEnd(finish string) string {
	return openCodeSSE("session.step.ended", map[string]any{"finish": finish, "tokens": map[string]int{"input": 3, "output": 2}}) + openCodeSSE("session.execution.succeeded", nil)
}

func parseOpenCodeFixture(t *testing.T, stream string) ([]string, error) {
	t.Helper()
	var output []string
	gate, err := bridge.New(t.Context(), nil, func(context.Context, string, json.RawMessage) (string, error) { return "", nil }, func(kind string, data map[string]any) error {
		if kind == "text" {
			output = append(output, data["text"].(string))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Close()
	live := bridge.NewLiveness(t.Context(), func() {}, nil, 0, 0, "")
	err = parseOpenCodeEvents(context.Background(), newOpenCodeEvents(strings.NewReader(stream)), openCodeSession, gate, live, nil, "", "")
	return output, err
}
func TestOpenCodeTextDeltasAndFinalSnapshot(t *testing.T) {
	stream := openCodeStart() + openCodeSSE("session.text.started", map[string]any{"ordinal": 0}) +
		openCodeSSE("session.text.delta", map[string]any{"ordinal": 0, "delta": "你"}) +
		openCodeSSE("session.text.delta", map[string]any{"ordinal": 0, "delta": "好"}) +
		openCodeSSE("session.text.ended", map[string]any{"ordinal": 0, "text": "你好！"}) + openCodeEnd("stop")
	output, err := parseOpenCodeFixture(t, stream)
	if err != nil || strings.Join(output, "") != "你好！" || len(output) != 3 {
		t.Fatalf("chunks=%q err=%v", output, err)
	}
}
func TestOpenCodeEmitsBeforeFinalTextOrEOF(t *testing.T) {
	reader, writer := io.Pipe()
	defer reader.Close()
	observed := make(chan string, 2)
	gate, err := bridge.New(t.Context(), nil, func(context.Context, string, json.RawMessage) (string, error) { return "", nil }, func(kind string, data map[string]any) error {
		if kind == "text" {
			observed <- data["text"].(string)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Close()
	live := bridge.NewLiveness(t.Context(), func() {}, nil, 0, 0, "")
	done := make(chan error, 1)
	go func() {
		done <- parseOpenCodeEvents(context.Background(), newOpenCodeEvents(reader), openCodeSession, gate, live, nil, "", "")
	}()
	t.Cleanup(func() { writer.Close(); <-done })
	fmt.Fprint(writer, openCodeStart()+openCodeSSE("session.text.started", map[string]any{"ordinal": 0})+openCodeSSE("session.text.delta", map[string]any{"ordinal": 0, "delta": "早"}))
	select {
	case text := <-observed:
		if text != "早" {
			t.Fatal(text)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("delta was buffered")
	}
	fmt.Fprint(writer, openCodeSSE("session.text.ended", map[string]any{"ordinal": 0, "text": "早"})+openCodeEnd("stop"))
}
func TestOpenCodeRejectsInvalidStreams(t *testing.T) {
	for _, test := range []struct {
		name, stream string
		kind         contract.FailureKind
	}{
		{"missing execution completion", openCodeStart(), contract.FailureProtocol},
		{"no step", openCodeSSE("session.text.delta", map[string]any{"ordinal": 0, "delta": "bad"}), contract.FailureProtocol},
		{"changed final text", openCodeStart() + openCodeSSE("session.text.started", map[string]any{"ordinal": 0}) + openCodeSSE("session.text.delta", map[string]any{"ordinal": 0, "delta": "prefix"}) + openCodeSSE("session.text.ended", map[string]any{"ordinal": 0, "text": "changed"}), contract.FailureProtocol},
		{"unfinished text", openCodeStart() + openCodeSSE("session.text.started", map[string]any{"ordinal": 0}) + openCodeEnd("stop"), contract.FailureProtocol},
		{"truncation", openCodeStart() + openCodeEnd("length"), contract.FailureProtocol},
		{"unfinished tool loop", openCodeStart() + openCodeEnd("tool-calls"), contract.FailureProtocol},
		{"unapproved shell", openCodeStart() + openCodeSSE("session.tool.input.started", map[string]any{"id": "call", "name": "shell"}), contract.FailureProtocol},
		{"unmatched result", openCodeStart() + openCodeSSE("session.tool.success", map[string]any{"id": "call"}), contract.FailureProtocol},
		{"authentication", openCodeSSE("session.execution.failed", map[string]any{"error": map[string]string{"message": "synthetic invalid api key"}}), contract.FailureAuthentication},
		{"negative usage", openCodeStart() + openCodeSSE("session.step.ended", map[string]any{"finish": "stop", "tokens": map[string]int{"input": -1, "output": 2}}), contract.FailureProtocol},
		{"permission", openCodeSSE("permission.asked", map[string]any{"id": "per_1", "sessionID": openCodeSession, "action": "bash", "resources": []string{"echo"}}), contract.FailurePermission},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := parseOpenCodeFixture(t, test.stream)
			if contract.FailureKindOf(err) != test.kind {
				t.Fatalf("err=%v want=%s", err, test.kind)
			}
		})
	}
}
func TestOpenCodeReasoningDoesNotEnterVisibleText(t *testing.T) {
	stream := openCodeStart() + openCodeSSE("session.reasoning.started", map[string]any{"ordinal": 0}) + openCodeSSE("session.reasoning.delta", map[string]any{"ordinal": 0, "delta": "private reasoning"}) + openCodeSSE("session.reasoning.ended", map[string]any{"ordinal": 0, "text": "private reasoning"}) + openCodeEnd("stop")
	output, err := parseOpenCodeFixture(t, stream)
	if err != nil || len(output) != 0 {
		t.Fatalf("reasoning leaked: %q %v", output, err)
	}
}

func TestOpenCodeScopesAndDeduplicatesEventIdentities(t *testing.T) {
	first := openCodeSSE("session.text.delta", map[string]any{"ordinal": 0, "delta": "哈"})
	second := strings.Replace(first, `"id":"session.text.delta`, `"id":"next-session.text.delta`, 1)
	foreign := strings.ReplaceAll(first, openCodeSession, "ses_zyxwvutsrqponmlkjihgfedcba")
	stream := openCodeStart() + openCodeSSE("session.text.started", map[string]any{"ordinal": 0}) + foreign + first + first + second + openCodeSSE("session.text.ended", map[string]any{"ordinal": 0, "text": "哈哈"}) + openCodeEnd("stop")
	output, err := parseOpenCodeFixture(t, stream)
	if err != nil || strings.Join(output, "") != "哈哈" || len(output) != 2 {
		t.Fatalf("identity replay corrupted output: %q %v", output, err)
	}
}
func TestOpenCodeObserverFailure(t *testing.T) {
	problem := errors.New("persist failed")
	gate, err := bridge.New(t.Context(), []contract.Tool{}, func(context.Context, string, json.RawMessage) (string, error) { return "", nil }, func(kind string, _ map[string]any) error {
		if kind == "text" {
			return problem
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Close()
	live := bridge.NewLiveness(t.Context(), func() {}, nil, 0, 0, "")
	err = parseOpenCodeEvents(context.Background(), newOpenCodeEvents(strings.NewReader(openCodeStart()+openCodeSSE("session.text.started", map[string]any{"ordinal": 0})+openCodeSSE("session.text.delta", map[string]any{"ordinal": 0, "delta": "hello"}))), openCodeSession, gate, live, nil, "", "")
	if !errors.Is(err, problem) {
		t.Fatal(err)
	}
}

func TestOpenCodeReasoningEmitsThinkingWithoutLeakingVisibleText(t *testing.T) {
	var thinking, texts strings.Builder
	gate, err := bridge.New(t.Context(), []contract.Tool{}, func(context.Context, string, json.RawMessage) (string, error) {
		return "", nil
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
	live := bridge.NewLiveness(t.Context(), func() {}, discardObserve, 0, 0, "warn")
	stream := openCodeStart() +
		openCodeSSE("session.reasoning.started", map[string]any{"ordinal": 0}) +
		openCodeSSE("session.reasoning.delta", map[string]any{"ordinal": 0, "delta": "private reasoning"}) +
		openCodeSSE("session.reasoning.ended", map[string]any{"ordinal": 0, "text": "private reasoning"}) +
		openCodeSSE("session.text.started", map[string]any{"ordinal": 1}) +
		openCodeSSE("session.text.delta", map[string]any{"ordinal": 1, "delta": "final answer"}) +
		openCodeSSE("session.text.ended", map[string]any{"ordinal": 1, "text": "final answer"}) +
		openCodeEnd("stop")
	if err := parseOpenCodeEvents(t.Context(), newOpenCodeEvents(strings.NewReader(stream)), openCodeSession, gate, live, nil, "", ""); err != nil {
		t.Fatalf("parseOpenCodeEvents: %v", err)
	}
	if thinking.String() != "private reasoning" {
		t.Fatalf("thinking = %q, want %q", thinking.String(), "private reasoning")
	}
	if texts.String() != "final answer" {
		t.Fatalf("visible text = %q, want %q", texts.String(), "final answer")
	}
}

func openCodeRawSSE(id, kind string, data map[string]any) string {
	raw, _ := json.Marshal(map[string]any{"id": id, "type": kind, "data": data})
	return "data: " + string(raw) + "\n\n"
}

func parseOpenCodeFixtureWithTools(t *testing.T, stream string, tools []contract.Tool) ([]string, *bridge.Bridge, *bridge.Liveness, error) {
	t.Helper()
	var output []string
	gate, err := bridge.New(t.Context(), tools, func(context.Context, string, json.RawMessage) (string, error) { return "", nil }, func(kind string, data map[string]any) error {
		if kind == "text" {
			output = append(output, data["text"].(string))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(gate.Close)
	live := bridge.NewLiveness(t.Context(), func() {}, discardObserve, 0, 0, "")
	err = parseOpenCodeEvents(context.Background(), newOpenCodeEvents(strings.NewReader(stream)), openCodeSession, gate, live, nil, "", "")
	return output, gate, live, err
}

func TestOpenCodeRetryScheduledReopensStep(t *testing.T) {
	reader, writer := io.Pipe()
	defer reader.Close()
	gate, err := bridge.New(t.Context(), nil, func(context.Context, string, json.RawMessage) (string, error) { return "", nil }, discardObserve)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Close()
	live := bridge.NewLiveness(t.Context(), func() {}, discardObserve, 0, 0, "")
	done := make(chan struct{})
	var parseErr error
	go func() {
		defer close(done)
		parseErr = parseOpenCodeEvents(context.Background(), newOpenCodeEvents(reader), openCodeSession, gate, live, nil, "", "")
	}()
	t.Cleanup(func() { writer.Close(); <-done })

	fmt.Fprint(writer,
		openCodeRawSSE("evt_step_1", "session.step.started", map[string]any{"sessionID": openCodeSession, "assistantMessageID": "msg_retry"})+
			openCodeRawSSE("evt_retry_1", "session.retry.scheduled", map[string]any{
				"sessionID":          openCodeSession,
				"assistantMessageID": "msg_retry",
				"attempt":            1,
				"error":              map[string]any{"type": "provider.internal", "message": "temporary"},
			})+
			openCodeRawSSE("evt_step_2", "session.step.started", map[string]any{"sessionID": openCodeSession, "assistantMessageID": "msg_retry"}),
	)
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-done:
			t.Fatalf("retry followed by step.started failed prematurely: %v", parseErr)
		default:
		}
		_, _, lastType := live.State()
		if lastType == "session.retry.scheduled" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	firstSeen, _, lastType := live.State()
	if firstSeen {
		t.Fatalf("session.retry.scheduled must not mark valid liveness progress (firstSeen=%v, lastType=%q)", firstSeen, lastType)
	}
	fmt.Fprint(writer,
		openCodeSSE("session.text.started", map[string]any{"assistantMessageID": "msg_retry", "ordinal": 0})+
			openCodeSSE("session.text.delta", map[string]any{"assistantMessageID": "msg_retry", "ordinal": 0, "delta": "retried ok"})+
			openCodeSSE("session.text.ended", map[string]any{"assistantMessageID": "msg_retry", "ordinal": 0, "text": "retried ok"})+
			openCodeSSE("session.step.ended", map[string]any{"assistantMessageID": "msg_retry", "finish": "stop", "tokens": map[string]int{"input": 3, "output": 2}})+
			openCodeSSE("session.execution.succeeded", nil),
	)
	<-done
	if parseErr != nil {
		t.Fatalf("retry turn failed: %v", parseErr)
	}
}

func TestOpenCodeStepFailedNonTerminalAndStaleCleanup(t *testing.T) {
	t.Run("active step failed accumulates usage then execution failed classifies", func(t *testing.T) {
		stream := openCodeSSE("session.step.started", map[string]any{"assistantMessageID": "msg_1"}) +
			openCodeSSE("session.step.failed", map[string]any{
				"assistantMessageID": "msg_1",
				"error":              map[string]any{"type": "provider.internal", "message": "transient"},
				"cost":               0.002,
				"tokens":             map[string]any{"input": 12, "output": 4},
			}) +
			openCodeSSE("session.execution.failed", map[string]any{
				"error": map[string]any{"type": "provider.timeout", "message": "timed out"},
			})
		_, gate, _, err := parseOpenCodeFixtureWithTools(t, stream, nil)
		if contract.FailureKindOf(err) != contract.FailureNetwork {
			t.Fatalf("err=%v want=%s", err, contract.FailureNetwork)
		}
		in, out, _, _, cost, costKnown, known := gate.UsageSnapshot()
		if !known || in != 12 || out != 4 || !costKnown || cost != 0.002 {
			t.Fatalf("usage from step.failed lost: in=%d out=%d cost=%v costKnown=%v known=%v", in, out, cost, costKnown, known)
		}
	})

	t.Run("active step failed recovers on next step", func(t *testing.T) {
		stream := openCodeSSE("session.step.started", map[string]any{"assistantMessageID": "msg_1"}) +
			openCodeSSE("session.step.failed", map[string]any{
				"assistantMessageID": "msg_1",
				"error":              map[string]any{"type": "provider.internal", "message": "transient"},
			}) +
			openCodeSSE("session.step.started", map[string]any{"assistantMessageID": "msg_2"}) +
			openCodeSSE("session.text.started", map[string]any{"assistantMessageID": "msg_2", "ordinal": 0}) +
			openCodeSSE("session.text.delta", map[string]any{"assistantMessageID": "msg_2", "ordinal": 0, "delta": "recovered"}) +
			openCodeSSE("session.text.ended", map[string]any{"assistantMessageID": "msg_2", "ordinal": 0, "text": "recovered"}) +
			openCodeSSE("session.step.ended", map[string]any{"assistantMessageID": "msg_2", "finish": "stop", "tokens": map[string]int{"input": 5, "output": 3}}) +
			openCodeSSE("session.execution.succeeded", nil)
		output, gate, _, err := parseOpenCodeFixtureWithTools(t, stream, nil)
		if err != nil || strings.Join(output, "") != "recovered" {
			t.Fatalf("output=%q err=%v", output, err)
		}
		in, out, _, _, _, _, known := gate.UsageSnapshot()
		if !known || in != 5 || out != 3 {
			t.Fatalf("step.failed without tokens should keep usage known: in=%d out=%d known=%v", in, out, known)
		}
	})

	t.Run("stale cleanup before step started is ignored", func(t *testing.T) {
		stream := openCodeSSE("session.tool.failed", map[string]any{"assistantMessageID": "msg_stale", "id": "call_stale"}) +
			openCodeSSE("session.step.failed", map[string]any{"assistantMessageID": "msg_stale", "error": map[string]any{"type": "aborted", "message": "Step interrupted"}}) +
			openCodeSSE("session.step.started", map[string]any{"assistantMessageID": "msg_new"}) +
			openCodeSSE("session.text.started", map[string]any{"assistantMessageID": "msg_new", "ordinal": 0}) +
			openCodeSSE("session.text.delta", map[string]any{"assistantMessageID": "msg_new", "ordinal": 0, "delta": "resumed"}) +
			openCodeSSE("session.text.ended", map[string]any{"assistantMessageID": "msg_new", "ordinal": 0, "text": "resumed"}) +
			openCodeSSE("session.step.ended", map[string]any{"assistantMessageID": "msg_new", "finish": "stop", "tokens": map[string]int{"input": 3, "output": 2}}) +
			openCodeSSE("session.execution.succeeded", nil)
		output, _, _, err := parseOpenCodeFixtureWithTools(t, stream, nil)
		if err != nil || strings.Join(output, "") != "resumed" {
			t.Fatalf("output=%q err=%v", output, err)
		}
	})

	t.Run("uncalled tool.failed settles cleanly while uncalled tool.success and unmatched tool.failed fail", func(t *testing.T) {
		stream := openCodeStart() +
			openCodeSSE("session.tool.input.started", map[string]any{"id": "call_1", "name": "cocogem_read_file"}) +
			openCodeSSE("session.tool.failed", map[string]any{"id": "call_1"}) +
			openCodeSSE("session.step.ended", map[string]any{"finish": "tool-calls", "tokens": map[string]int{"input": 3, "output": 2}}) +
			openCodeSSE("session.step.started", map[string]any{"assistantMessageID": "msg_2"}) +
			openCodeSSE("session.text.started", map[string]any{"assistantMessageID": "msg_2", "ordinal": 0}) +
			openCodeSSE("session.text.delta", map[string]any{"assistantMessageID": "msg_2", "ordinal": 0, "delta": "ok"}) +
			openCodeSSE("session.text.ended", map[string]any{"assistantMessageID": "msg_2", "ordinal": 0, "text": "ok"}) +
			openCodeSSE("session.step.ended", map[string]any{"assistantMessageID": "msg_2", "finish": "stop", "tokens": map[string]int{"input": 3, "output": 2}}) +
			openCodeSSE("session.execution.succeeded", nil)
		output, _, _, err := parseOpenCodeFixtureWithTools(t, stream, testRequest().Tools)
		if err != nil || strings.Join(output, "") != "ok" {
			t.Fatalf("uncalled tool.failed rejected: output=%q err=%v", output, err)
		}

		badSuccess := openCodeStart() +
			openCodeSSE("session.tool.input.started", map[string]any{"id": "call_1", "name": "cocogem_read_file"}) +
			openCodeSSE("session.tool.success", map[string]any{"id": "call_1"})
		if _, _, _, err := parseOpenCodeFixtureWithTools(t, badSuccess, testRequest().Tools); contract.FailureKindOf(err) != contract.FailureProtocol {
			t.Fatalf("uncalled tool.success must fail protocol, got %v", err)
		}

		unmatchedFail := openCodeStart() +
			openCodeSSE("session.tool.failed", map[string]any{"id": "call_missing"})
		if _, _, _, err := parseOpenCodeFixtureWithTools(t, unmatchedFail, testRequest().Tools); contract.FailureKindOf(err) != contract.FailureProtocol {
			t.Fatalf("unmatched active tool.failed must fail protocol, got %v", err)
		}
	})
}

func TestOpenCodeToolDurableAndProgress(t *testing.T) {
	stream := openCodeStart() +
		openCodeSSE("session.tool.input.started", map[string]any{"id": "call_1", "name": "cocogem_read_file"}) +
		openCodeSSE("session.tool.called", map[string]any{"id": "call_1"}) +
		openCodeSSE("session.tool.durable", map[string]any{"id": "call_1"}) +
		openCodeSSE("session.tool.progress", map[string]any{"id": "call_1"}) +
		openCodeSSE("session.tool.success", map[string]any{"id": "call_1"}) +
		openCodeSSE("session.step.ended", map[string]any{"finish": "tool-calls", "tokens": map[string]int{"input": 3, "output": 2}}) +
		openCodeSSE("session.step.started", map[string]any{"assistantMessageID": "msg_2"}) +
		openCodeSSE("session.text.started", map[string]any{"assistantMessageID": "msg_2", "ordinal": 0}) +
		openCodeSSE("session.text.delta", map[string]any{"assistantMessageID": "msg_2", "ordinal": 0, "delta": "done"}) +
		openCodeSSE("session.text.ended", map[string]any{"assistantMessageID": "msg_2", "ordinal": 0, "text": "done"}) +
		openCodeSSE("session.step.ended", map[string]any{"assistantMessageID": "msg_2", "finish": "stop", "tokens": map[string]int{"input": 3, "output": 2}}) +
		openCodeSSE("session.execution.succeeded", nil)
	output, _, _, err := parseOpenCodeFixtureWithTools(t, stream, testRequest().Tools)
	if err != nil || strings.Join(output, "") != "done" {
		t.Fatalf("tool.durable stream failed: output=%q err=%v", output, err)
	}

	partial := openCodeStart() +
		openCodeSSE("session.tool.input.started", map[string]any{"id": "call_1", "name": "cocogem_read_file"}) +
		openCodeSSE("session.tool.called", map[string]any{"id": "call_1"}) +
		openCodeSSE("session.tool.durable", map[string]any{"id": "call_1"})
	_, _, live, _ := parseOpenCodeFixtureWithTools(t, partial, testRequest().Tools)
	if _, _, lastType := live.State(); lastType != "tool_progress" {
		t.Fatalf("tool.durable lastType=%q want %q", lastType, "tool_progress")
	}

	unmatched := openCodeStart() + openCodeSSE("session.tool.durable", map[string]any{"id": "missing"})
	if _, _, _, err := parseOpenCodeFixtureWithTools(t, unmatched, testRequest().Tools); contract.FailureKindOf(err) != contract.FailureProtocol {
		t.Fatalf("unmatched tool.durable must fail protocol, got %v", err)
	}
}

func TestOpenCodeOutputLimitContinuation(t *testing.T) {
	stream := openCodeSSE("session.step.started", map[string]any{"assistantMessageID": "msg_1"}) +
		openCodeSSE("session.text.started", map[string]any{"assistantMessageID": "msg_1", "ordinal": 0}) +
		openCodeSSE("session.text.delta", map[string]any{"assistantMessageID": "msg_1", "ordinal": 0, "delta": "part1 "}) +
		openCodeSSE("session.text.ended", map[string]any{"assistantMessageID": "msg_1", "ordinal": 0, "text": "part1 "}) +
		openCodeSSE("session.step.ended", map[string]any{"assistantMessageID": "msg_1", "finish": "length", "tokens": map[string]int{"input": 10, "output": 20}}) +
		openCodeSSE("session.step.started", map[string]any{"assistantMessageID": "msg_2"}) +
		openCodeSSE("session.text.started", map[string]any{"assistantMessageID": "msg_2", "ordinal": 0}) +
		openCodeSSE("session.text.delta", map[string]any{"assistantMessageID": "msg_2", "ordinal": 0, "delta": "part2"}) +
		openCodeSSE("session.text.ended", map[string]any{"assistantMessageID": "msg_2", "ordinal": 0, "text": "part2"}) +
		openCodeSSE("session.step.ended", map[string]any{"assistantMessageID": "msg_2", "finish": "stop", "tokens": map[string]int{"input": 30, "output": 10}}) +
		openCodeSSE("session.execution.succeeded", nil)
	output, err := parseOpenCodeFixture(t, stream)
	if err != nil || strings.Join(output, "") != "part1 part2" {
		t.Fatalf("output-limit continuation failed: output=%q err=%v", output, err)
	}
}

func TestOpenCodeExecutionFailureClassification(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  map[string]any
		want contract.FailureKind
	}{
		{"provider.auth", map[string]any{"type": "provider.auth", "message": "failed"}, contract.FailureAuthentication},
		{"provider.rate-limit ignores retryAfterMs and body noise", map[string]any{
			"type":         "provider.rate-limit",
			"message":      "slow down",
			"retryAfterMs": 401,
			"response":     map[string]any{"body": "401 unauthorized invalid api key"},
		}, contract.FailureQuota},
		{"provider.quota", map[string]any{"type": "provider.quota", "message": "limit"}, contract.FailureQuotaExhausted},
		{"provider.free-limit", map[string]any{"type": "provider.free-limit", "message": "limit"}, contract.FailureQuotaExhausted},
		{"provider.go-limit", map[string]any{"type": "provider.go-limit", "message": "limit"}, contract.FailureQuotaExhausted},
		{"provider.budget-limit", map[string]any{"type": "provider.budget-limit", "message": "limit"}, contract.FailureQuotaExhausted},
		{"provider.model-budget-limit", map[string]any{"type": "provider.model-budget-limit", "message": "limit"}, contract.FailureQuotaExhausted},
		{"provider.internal", map[string]any{"type": "provider.internal", "message": "boom"}, contract.FailureProviderTransient},
		{"provider.timeout", map[string]any{"type": "provider.timeout", "message": "slow"}, contract.FailureNetwork},
		{"provider.transport", map[string]any{"type": "provider.transport", "message": "broken"}, contract.FailureNetwork},
		{"permission.rejected", map[string]any{"type": "permission.rejected", "message": "nope"}, contract.FailurePermission},
		{"output-limit", map[string]any{"type": "output-limit", "message": "truncated"}, contract.FailureProtocol},
		{"provider.invalid-output", map[string]any{"type": "provider.invalid-output", "message": "bad"}, contract.FailureProtocol},
		{"provider.content-filter", map[string]any{"type": "provider.content-filter", "message": "blocked"}, contract.FailureProtocol},
		{"status fallback 503", map[string]any{"type": "provider.unknown", "status": 503, "message": "oops"}, contract.FailureProviderTransient},
		{"overflow message fallback", map[string]any{"type": "provider.invalid-request", "status": 400, "message": "prompt is too long"}, contract.FailureContextOverflow},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stream := openCodeSSE("session.execution.failed", map[string]any{"error": tc.err})
			_, err := parseOpenCodeFixture(t, stream)
			if contract.FailureKindOf(err) != tc.want {
				t.Fatalf("err=%v want=%s", err, tc.want)
			}
		})
	}
}

func TestOpenCodeFormCreatedSessionScoping(t *testing.T) {
	t.Run("foreign session form.created is ignored", func(t *testing.T) {
		stream := openCodeRawSSE("evt_form_foreign", "form.created", map[string]any{
			"form": map[string]any{"id": "frm_1", "sessionID": "ses_zyxwvutsrqponmlkjihgfedcba"},
		}) + openCodeStart() + openCodeEnd("stop")
		if _, err := parseOpenCodeFixture(t, stream); err != nil {
			t.Fatalf("foreign form.created failed active session: %v", err)
		}
	})

	t.Run("matching session form.created returns permission failure", func(t *testing.T) {
		stream := openCodeRawSSE("evt_form_mine", "form.created", map[string]any{
			"form": map[string]any{"id": "frm_2", "sessionID": openCodeSession},
		})
		_, err := parseOpenCodeFixture(t, stream)
		if contract.FailureKindOf(err) != contract.FailurePermission {
			t.Fatalf("matching form.created err=%v want=%s", err, contract.FailurePermission)
		}
	})

	for _, tc := range []struct {
		name      string
		sessionID string
	}{
		{"global form.created fails closed", "global"},
		{"empty sessionID form.created fails closed", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stream := openCodeRawSSE("evt_form_"+tc.sessionID, "form.created", map[string]any{
				"form": map[string]any{"id": "frm_g", "sessionID": tc.sessionID},
			}) + openCodeStart() + openCodeEnd("stop")
			_, err := parseOpenCodeFixture(t, stream)
			if contract.FailureKindOf(err) != contract.FailurePermission {
				t.Fatalf("%s: err=%v want=%s", tc.name, err, contract.FailurePermission)
			}
		})
	}
}

func TestOpenCodeEventsClearToolFreeOnToolPermissionAndShell(t *testing.T) {
	newGate := func(t *testing.T) *bridge.Bridge {
		t.Helper()
		sess, err := bridge.StartSession(t.Context(), contract.Request{
			Executor: "opencode",
			Tools:    []contract.Tool{{Name: "read_source", Schema: map[string]any{"type": "object"}}},
			Messages: []contract.Message{{Role: "user", Content: []contract.Block{{Type: "text", Text: "hi"}}}},
		}, func(context.Context, string, json.RawMessage) (string, error) { return "{}", nil }, discardObserve, contract.RunOptions{}, false)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(sess.Close)
		return sess.Gate
	}

	t.Run("cocogem tool input started clears toolFree", func(t *testing.T) {
		gate := newGate(t)
		live := bridge.NewLiveness(t.Context(), func() {}, discardObserve, 0, 0, "")
		stream := openCodeStart() +
			openCodeSSE("session.tool.input.started", map[string]any{"id": "call_1", "name": "cocogem_read_source"}) +
			openCodeSSE("session.execution.failed", map[string]any{"error": map[string]any{"type": "provider.internal", "message": "boom"}})
		_ = parseOpenCodeEvents(t.Context(), newOpenCodeEvents(strings.NewReader(stream)), openCodeSession, gate, live, nil, "", "")
		if gate.ToolFree() {
			t.Fatal("session.tool.input.started for cocogem tool did not clear ToolFree")
		}
	})

	t.Run("permission.asked clears toolFree", func(t *testing.T) {
		gate := newGate(t)
		live := bridge.NewLiveness(t.Context(), func() {}, discardObserve, 0, 0, "")
		stream := openCodeSSE("permission.asked", map[string]any{"id": "per_1", "sessionID": openCodeSession, "action": "bash", "resources": []string{"echo"}})
		_ = parseOpenCodeEvents(t.Context(), newOpenCodeEvents(strings.NewReader(stream)), openCodeSession, gate, live, nil, "", "")
		if gate.ToolFree() {
			t.Fatal("permission.asked did not clear ToolFree")
		}
	})

	t.Run("session.shell.started clears toolFree", func(t *testing.T) {
		gate := newGate(t)
		live := bridge.NewLiveness(t.Context(), func() {}, discardObserve, 0, 0, "")
		stream := openCodeStart() +
			openCodeRawSSE("evt_shell_1", "session.shell.started", map[string]any{"sessionID": openCodeSession}) +
			openCodeSSE("session.execution.failed", map[string]any{"error": map[string]any{"type": "provider.internal", "message": "boom"}})
		_ = parseOpenCodeEvents(t.Context(), newOpenCodeEvents(strings.NewReader(stream)), openCodeSession, gate, live, nil, "", "")
		if gate.ToolFree() {
			t.Fatal("session.shell.started did not clear ToolFree")
		}
	})
}
