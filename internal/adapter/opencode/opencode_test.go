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
