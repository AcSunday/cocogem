package pi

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

type capturedEvent struct {
	kind string
	data map[string]any
}

func discardObserve(string, map[string]any) error { return nil }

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

// The Pi extension must be generated with the exact broker endpoint and must
// answer a failed host round-trip with a block.
func TestPiExtensionSourceFailsClosed(t *testing.T) {
	source := piGateExtensionSource("http://127.0.0.1:1", "secret-token")
	for _, want := range []string{"tool_call", "block: true", "/gate/pi/tool_call", "secret-token", "the Cocogem approval gate is unavailable"} {
		if !strings.Contains(source, want) {
			t.Fatalf("generated Pi extension is missing %q", want)
		}
	}
}
