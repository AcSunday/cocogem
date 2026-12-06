package codex

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/AcSunday/cocogem/internal/adapter/bridge"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
)

func newTestGate(t *testing.T, tools []contract.Tool, observe func(string, map[string]any) error) *bridge.Bridge {
	t.Helper()
	gate, err := bridge.New(context.Background(), tools, nil, observe)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(gate.Close)
	return gate
}

func TestCodexChangePaths(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
		want []string
		ok   bool
	}{
		{name: "apply patch map", raw: `{"/b.txt":{"type":"update"},"/a.txt":{"type":"add"}}`, want: []string{"/a.txt", "/b.txt"}, ok: true},
		{name: "v2 change list", raw: `[{"path":"/a.txt","kind":"add"},{"path":"/b.txt","kind":"update"}]`, want: []string{"/a.txt", "/b.txt"}, ok: true},
		{name: "empty", raw: ``, ok: false},
		{name: "no paths", raw: `[{"kind":"add"}]`, ok: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			paths, ok := codexChangePaths(json.RawMessage(tc.raw))
			if ok != tc.ok {
				t.Fatalf("ok = %v, want %v", ok, tc.ok)
			}
			if len(paths) != len(tc.want) {
				t.Fatalf("paths = %v, want %v", paths, tc.want)
			}
			for i := range paths {
				if paths[i] != tc.want[i] {
					t.Fatalf("paths = %v, want %v", paths, tc.want)
				}
			}
		})
	}
}

func TestCodexAppServerEmitsThinkingFromDeltasAndCompletedItem(t *testing.T) {
	var thinking []string
	var texts []string
	gate := newTestGate(t, nil, func(kind string, data map[string]any) error {
		switch kind {
		case "thinking":
			thinking = append(thinking, data["text"].(string))
		case "text":
			texts = append(texts, data["text"].(string))
		}
		return nil
	})
	server := &codexAppServer{
		gate:          gate,
		deltaSeen:     map[string]bool{},
		reasoningSeen: map[string]bool{},
		completed:     map[string]bool{},
		startedItem:   map[string]string{},
		fileChanges:   map[string]json.RawMessage{},
	}
	notifications := []codexMessage{
		{Method: "item/reasoning/summaryTextDelta", Params: json.RawMessage(`{"itemId":"r1","delta":"first step "}`)},
		{Method: "item/reasoning/textDelta", Params: json.RawMessage(`{"itemId":"r1","delta":"details"}`)},
		{Method: "item/completed", Params: json.RawMessage(`{"item":{"id":"r1","type":"reasoning","summary":["first step details"]}}`)},
		{Method: "item/completed", Params: json.RawMessage(`{"item":{"id":"r2","type":"reasoning","summary":["second reasoning"]}}`)},
		{Method: "item/agentMessage/delta", Params: json.RawMessage(`{"itemId":"m1","delta":"final answer"}`)},
	}
	for _, msg := range notifications {
		if err := server.handleNotification(msg); err != nil {
			t.Fatalf("handleNotification(%s): %v", msg.Method, err)
		}
	}
	if got := strings.Join(thinking, "|"); got != "first step |details|second reasoning" {
		t.Fatalf("thinking = %q, want %q", got, "first step |details|second reasoning")
	}
	if got := strings.Join(texts, ""); got != "final answer" {
		t.Fatalf("visible text = %q, want %q", got, "final answer")
	}
}

func TestCodexAppServerHandlesUserMessageAndStructuredReasoningItems(t *testing.T) {
	var thinking []string
	var texts []string
	gate := newTestGate(t, nil, func(kind string, data map[string]any) error {
		switch kind {
		case "thinking":
			thinking = append(thinking, data["text"].(string))
		case "text":
			texts = append(texts, data["text"].(string))
		}
		return nil
	})
	server := &codexAppServer{
		gate:          gate,
		deltaSeen:     map[string]bool{},
		reasoningSeen: map[string]bool{},
		completed:     map[string]bool{},
		startedItem:   map[string]string{},
		fileChanges:   map[string]json.RawMessage{},
	}
	notifications := []codexMessage{
		{Method: "item/started", Params: json.RawMessage(`{"item":{"type":"userMessage","id":"u1","content":[{"type":"text","text":"say hi","text_elements":[]}]}}`)},
		{Method: "item/completed", Params: json.RawMessage(`{"item":{"type":"userMessage","id":"u1","content":[{"type":"text","text":"say hi","text_elements":[]}]}}`)},
		{Method: "item/started", Params: json.RawMessage(`{"item":{"type":"reasoning","id":"r1","summary":[],"content":[]}}`)},
		{Method: "item/completed", Params: json.RawMessage(`{"item":{"type":"reasoning","id":"r1","summary":[{"type":"summary_text","text":"structured summary"}],"content":[]}}`)},
		{Method: "item/completed", Params: json.RawMessage(`{"item":{"type":"agentMessage","id":"m1","text":"hello"}}`)},
	}
	for _, msg := range notifications {
		if err := server.handleNotification(msg); err != nil {
			t.Fatalf("handleNotification(%s): %v", msg.Method, err)
		}
	}
	if got := strings.Join(thinking, "|"); got != "structured summary" {
		t.Fatalf("thinking = %q, want %q", got, "structured summary")
	}
	if got := strings.Join(texts, ""); got != "hello" {
		t.Fatalf("visible text = %q, want %q", got, "hello")
	}
}

func TestCodexAppServerSeparatesReasoningSummaryPartsAndFlushesDanglingCommands(t *testing.T) {
	var thinking strings.Builder
	var finished []map[string]any
	gate := newTestGate(t, nil, func(kind string, data map[string]any) error {
		switch kind {
		case "thinking":
			thinking.WriteString(data["text"].(string))
		case "tool_finished":
			finished = append(finished, data)
		}
		return nil
	})
	server := &codexAppServer{
		gate:          gate,
		deltaSeen:     map[string]bool{},
		reasoningSeen: map[string]bool{},
		completed:     map[string]bool{},
		startedItem:   map[string]string{},
		fileChanges:   map[string]json.RawMessage{},
	}
	notifications := []codexMessage{
		{Method: "item/reasoning/summaryPartAdded", Params: json.RawMessage(`{"itemId":"r1","summaryIndex":0}`)},
		{Method: "item/reasoning/summaryTextDelta", Params: json.RawMessage(`{"itemId":"r1","delta":"**First section**"}`)},
		{Method: "item/reasoning/summaryPartAdded", Params: json.RawMessage(`{"itemId":"r1","summaryIndex":1}`)},
		{Method: "item/reasoning/summaryTextDelta", Params: json.RawMessage(`{"itemId":"r1","delta":"**Second section**"}`)},
		{Method: "item/started", Params: json.RawMessage(`{"item":{"id":"cmd1","type":"commandExecution","command":"npm test"}}`)},
		{Method: "turn/completed", Params: json.RawMessage(`{"turn":{"status":"completed"}}`)},
	}
	for _, msg := range notifications {
		if err := server.handleNotification(msg); err != nil {
			t.Fatalf("handleNotification(%s): %v", msg.Method, err)
		}
	}
	if got, want := thinking.String(), "**First section**\n\n**Second section**"; got != want {
		t.Fatalf("thinking = %q, want %q", got, want)
	}
	if len(finished) != 1 || finished[0]["tool_call_id"] != "cli:cmd1" || finished[0]["status"] != "error" {
		t.Fatalf("dangling command was not flushed on turn/completed: %+v", finished)
	}
}

func TestCodexAppServerCapturesTokenUsageAcrossTurnsAndDeduplicates(t *testing.T) {
	var captured map[string]any
	gate := newTestGate(t, nil, func(kind string, data map[string]any) error {
		if kind == "usage" {
			captured = data
		}
		return nil
	})
	srv := &codexAppServer{gate: gate}
	first := json.RawMessage(`{"threadId":"t1","turnId":"turn1","tokenUsage":{"total":{"inputTokens":6000,"cachedInputTokens":4800,"outputTokens":250},"last":{"inputTokens":1000,"cachedInputTokens":800,"outputTokens":50}}}`)
	if err := srv.handleTokenUsage(first); err != nil {
		t.Fatal(err)
	}
	if err := srv.handleTokenUsage(first); err != nil {
		t.Fatal(err)
	}
	second := json.RawMessage(`{"threadId":"t1","turnId":"turn1","tokenUsage":{"total":{"inputTokens":6500,"cachedInputTokens":5200,"outputTokens":320},"last":{"inputTokens":500,"cachedInputTokens":400,"outputTokens":70}}}`)
	if err := srv.handleTokenUsage(second); err != nil {
		t.Fatal(err)
	}
	if err := gate.EmitUsage(); err != nil {
		t.Fatal(err)
	}
	if captured["known"] != true || captured["input_tokens"] != 300 || captured["cache_read_tokens"] != 1200 || captured["output_tokens"] != 120 {
		t.Fatalf("unexpected Codex app-server usage: %+v", captured)
	}
}
