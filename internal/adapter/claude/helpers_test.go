package claude

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/AcSunday/cocogem/internal/adapter/bridge"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
)

const nativeSession = "11111111-1111-4111-8111-111111111111"

type capturedEvent struct {
	kind string
	data map[string]any
}

func discardObserve(string, map[string]any) error { return nil }

func testRequest() contract.Request {
	return contract.Request{
		Executor: "claude",
		Model:    "default",
		System:   "A scoped public test.",
		Messages: []contract.Message{{Role: "user", Content: []contract.Block{{Type: "text", Text: "read the fixture"}}}},
		Tools:    []contract.Tool{{Name: "read_file", Description: "Read fixture", Schema: map[string]any{"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}}, "required": []string{"path"}, "additionalProperties": false}}},
	}
}

func newTestGate(t *testing.T, tools []contract.Tool, observe func(string, map[string]any) error) *bridge.Bridge {
	t.Helper()
	gate, err := bridge.New(context.Background(), tools, nil, observe)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(gate.Close)
	return gate
}

func parseWithEvents(t *testing.T, native []string, stream string, parser func(io.Reader, *bridge.Bridge, *bridge.Liveness) error) ([]capturedEvent, error) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	events := []capturedEvent{}
	observe := func(kind string, data map[string]any) error {
		events = append(events, capturedEvent{kind: kind, data: data})
		return nil
	}
	gate, err := bridge.New(ctx, nil, func(context.Context, string, json.RawMessage) (string, error) {
		return "", nil
	}, observe)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Close()
	gate.SetNative(native)
	live := bridge.NewLiveness(ctx, cancel, observe, time.Minute, time.Minute, "stop")
	live.Dispatched()
	err = parser(strings.NewReader(stream), gate, live)
	return events, err
}
