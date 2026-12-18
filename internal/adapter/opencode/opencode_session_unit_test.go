package opencode

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/AcSunday/cocogem/internal/adapter/bridge"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
)

func TestOpenCodeAccumulatesCacheTokensAndCost(t *testing.T) {
	var captured map[string]any
	gate, err := bridge.New(t.Context(), testRequest().Tools, nil, func(kind string, data map[string]any) error {
		if kind == "usage" {
			captured = data
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Close()
	stream := openCodeStart() +
		openCodeSSE("session.step.ended", map[string]any{
			"finish": "tool-calls",
			"cost":   0.004,
			"tokens": map[string]any{
				"input":  150,
				"output": 40,
				"cache":  map[string]any{"read": 1000, "write": 200},
			},
		}) +
		openCodeSSE("session.step.started", map[string]any{"assistantMessageID": "msg_oc_2"}) +
		openCodeSSE("session.text.started", map[string]any{"assistantMessageID": "msg_oc_2", "ordinal": 0}) +
		openCodeSSE("session.text.delta", map[string]any{"assistantMessageID": "msg_oc_2", "ordinal": 0, "delta": "done"}) +
		openCodeSSE("session.text.ended", map[string]any{"assistantMessageID": "msg_oc_2", "ordinal": 0, "text": "done"}) +
		openCodeSSE("session.step.ended", map[string]any{
			"assistantMessageID": "msg_oc_2",
			"finish":             "stop",
			"cost":               0.0025,
			"tokens": map[string]any{
				"input":  50,
				"output": 30,
				"cache":  map[string]any{"read": 1200, "write": 0},
			},
		}) +
		openCodeSSE("session.execution.succeeded", nil)
	if err := parseOpenCodeEvents(t.Context(), newOpenCodeEvents(strings.NewReader(stream)), openCodeSession, gate, &bridge.Liveness{}, nil, "", ""); err != nil {
		t.Fatalf("parseOpenCodeEvents failed: %v", err)
	}
	if err := gate.EmitUsage(); err != nil {
		t.Fatal(err)
	}
	if captured["known"] != true || captured["input_tokens"] != 200 || captured["output_tokens"] != 70 ||
		captured["cache_read_tokens"] != 2200 || captured["cache_creation_tokens"] != 200 {
		t.Fatalf("unexpected OpenCode usage: %+v", captured)
	}
	if captured["cost_known"] != true || math.Abs(captured["reported_cost_usd"].(float64)-0.0065) >= 1e-9 {
		t.Fatalf("unexpected OpenCode cost: %+v", captured)
	}
}

func TestOpenCodeManagedSessionAcknowledgement(t *testing.T) {
	type capturedEvent struct {
		kind string
		data map[string]any
	}
	for _, test := range []struct {
		name         string
		resume       bool
		responseID   string
		getStatus    int
		promptStatus int
		wantAck      bool
	}{
		{name: "fresh", responseID: openCodeSession, wantAck: true},
		{name: "exact resume", resume: true, responseID: openCodeSession, wantAck: true},
		{name: "changed resume identity", resume: true, responseID: "ses_zyxwvutsrqponmlkjihgfedcba"},
		{name: "lost resume", resume: true, responseID: openCodeSession, getStatus: http.StatusNotFound},
		{name: "prompt rejected", resume: true, responseID: openCodeSession, promptStatus: http.StatusConflict},
	} {
		t.Run(test.name, func(t *testing.T) {
			var promptCalls, modelCalls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
				rw.Header().Set("Content-Type", "application/json")
				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/api/event":
					rw.Header().Set("Content-Type", "text/event-stream")
					_, _ = rw.Write([]byte("data: {\"type\":\"server.connected\",\"data\":{}}\n\n" + openCodeStart() + openCodeEnd("stop")))
				case r.Method == http.MethodPost && r.URL.Path == "/api/session":
					_ = json.NewEncoder(rw).Encode(map[string]any{"data": map[string]any{"id": test.responseID}})
				case r.Method == http.MethodGet && r.URL.Path == "/api/session/"+openCodeSession:
					if test.getStatus != 0 {
						rw.WriteHeader(test.getStatus)
						_, _ = rw.Write([]byte(`{"error":"missing"}`))
						return
					}
					_ = json.NewEncoder(rw).Encode(map[string]any{"data": map[string]any{"id": test.responseID}})
				case r.Method == http.MethodPost && r.URL.Path == "/api/session/"+openCodeSession+"/model":
					modelCalls.Add(1)
					rw.WriteHeader(http.StatusNoContent)
				case r.Method == http.MethodPost && r.URL.Path == "/api/session/"+openCodeSession+"/prompt":
					promptCalls.Add(1)
					if test.promptStatus != 0 {
						rw.WriteHeader(test.promptStatus)
						_, _ = rw.Write([]byte(`{"error":"rejected"}`))
						return
					}
					_, _ = rw.Write([]byte(`{}`))
				default:
					rw.WriteHeader(http.StatusNotFound)
				}
			}))
			defer server.Close()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			events := []capturedEvent{}
			observe := func(kind string, data map[string]any) error {
				events = append(events, capturedEvent{kind: kind, data: data})
				return nil
			}
			gate, err := bridge.New(ctx, nil, func(context.Context, string, json.RawMessage) (string, error) { return "", nil }, observe)
			if err != nil {
				t.Fatal(err)
			}
			defer gate.Close()
			if test.resume {
				gate.SetSession("resume", openCodeSession, true)
			}
			live := bridge.NewLiveness(ctx, cancel, observe, 0, 0, "")
			err = runOpenCodeTurn(ctx, server.Client(), server.URL, t.TempDir(), "fixture", "provider/model", "current delta", gate, live)
			if test.wantAck {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil {
				t.Fatal("invalid OpenCode resume was accepted")
			}
			acknowledged := false
			for _, event := range events {
				if event.kind != "native_session" {
					continue
				}
				acknowledged = true
				wantMode := "fresh"
				if test.resume {
					wantMode = "resume"
				}
				if event.data["session_id"] != openCodeSession || event.data["mode"] != wantMode {
					t.Fatalf("wrong OpenCode acknowledgement: %+v", event.data)
				}
			}
			if acknowledged != test.wantAck {
				t.Fatalf("acknowledged=%v want %v; events=%+v", acknowledged, test.wantAck, events)
			}
			if (test.getStatus != 0 || test.responseID != openCodeSession) && (promptCalls.Load() != 0 || modelCalls.Load() != 0) {
				t.Fatal("a prompt or model sync was submitted before the exact resume identity was verified")
			}
		})
	}
}

func TestOpenCodeUsageAccountingReasoningCompactionAndRecorded(t *testing.T) {
	t.Run("includes reasoning tokens, usage.recorded, and compaction without double counting", func(t *testing.T) {
		var captured map[string]any
		gate, err := bridge.New(t.Context(), testRequest().Tools, nil, func(kind string, data map[string]any) error {
			if kind == "usage" {
				captured = data
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		defer gate.Close()
		stream := openCodeSSE("session.step.started", map[string]any{"assistantMessageID": "msg_1"}) +
			openCodeSSE("session.step.ended", map[string]any{
				"assistantMessageID": "msg_1",
				"finish":             "tool-calls",
				"cost":               0.004,
				"tokens": map[string]any{
					"input":     100,
					"output":    40,
					"reasoning": 25,
					"cache":     map[string]any{"read": 500, "write": 50},
				},
			}) +
			// Real OpenCode v2.6.3 compaction emits usage.recorded(source=compaction) AND compaction.ended with the same totals.
			openCodeSSE("session.compaction.started", map[string]any{"reason": "auto"}) +
			openCodeSSE("session.usage.recorded", map[string]any{
				"source": "compaction",
				"cost":   0.001,
				"tokens": map[string]any{"input": 200, "output": 20, "reasoning": 5, "cache": map[string]any{"read": 100, "write": 0}},
			}) +
			openCodeSSE("session.compaction.ended", map[string]any{
				"reason": "auto",
				"cost":   0.001,
				"tokens": map[string]any{"input": 200, "output": 20, "reasoning": 5, "cache": map[string]any{"read": 100, "write": 0}},
			}) +
			// Title generation emits standalone session.usage.recorded.
			openCodeSSE("session.usage.recorded", map[string]any{
				"source": "title",
				"cost":   0.0005,
				"tokens": map[string]any{"input": 30, "output": 10, "reasoning": 0, "cache": map[string]any{"read": 0, "write": 0}},
			}) +
			openCodeSSE("session.step.started", map[string]any{"assistantMessageID": "msg_2"}) +
			openCodeSSE("session.step.ended", map[string]any{
				"assistantMessageID": "msg_2",
				"finish":             "stop",
				"cost":               0.002,
				"tokens":             map[string]any{"input": 50, "output": 15, "reasoning": 10, "cache": map[string]any{"read": 50, "write": 10}},
			}) +
			openCodeSSE("session.execution.succeeded", nil)
		if err := parseOpenCodeEvents(t.Context(), newOpenCodeEvents(strings.NewReader(stream)), openCodeSession, gate, &bridge.Liveness{}, nil, "", ""); err != nil {
			t.Fatalf("parseOpenCodeEvents failed: %v", err)
		}
		if err := gate.EmitUsage(); err != nil {
			t.Fatal(err)
		}
		if captured["known"] != true || captured["input_tokens"] != 380 || captured["output_tokens"] != 125 ||
			captured["cache_read_tokens"] != 650 || captured["cache_creation_tokens"] != 60 {
			t.Fatalf("unexpected usage: %+v", captured)
		}
		if captured["cost_known"] != true || math.Abs(captured["reported_cost_usd"].(float64)-0.0075) >= 1e-9 {
			t.Fatalf("unexpected cost: %+v", captured)
		}
	})

	t.Run("standalone compaction.ended accumulates usage when no usage.recorded preceded it", func(t *testing.T) {
		var captured map[string]any
		gate, err := bridge.New(t.Context(), nil, nil, func(kind string, data map[string]any) error {
			if kind == "usage" {
				captured = data
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		defer gate.Close()
		stream := openCodeSSE("session.compaction.ended", map[string]any{
			"reason": "auto",
			"cost":   0.002,
			"tokens": map[string]any{"input": 80, "output": 12, "reasoning": 3, "cache": map[string]any{"read": 10, "write": 5}},
		}) + openCodeStart() + openCodeEnd("stop")
		if err := parseOpenCodeEvents(t.Context(), newOpenCodeEvents(strings.NewReader(stream)), openCodeSession, gate, &bridge.Liveness{}, nil, "", ""); err != nil {
			t.Fatalf("parseOpenCodeEvents failed: %v", err)
		}
		if err := gate.EmitUsage(); err != nil {
			t.Fatal(err)
		}
		if captured["input_tokens"] != 83 || captured["output_tokens"] != 17 || captured["cache_read_tokens"] != 10 || captured["cache_creation_tokens"] != 5 {
			t.Fatalf("unexpected standalone compaction usage: %+v", captured)
		}
	})

	t.Run("rejects negative reasoning tokens", func(t *testing.T) {
		stream := openCodeStart() + openCodeSSE("session.step.ended", map[string]any{
			"finish": "stop",
			"tokens": map[string]int{"input": 5, "output": 2, "reasoning": -1},
		}) + openCodeSSE("session.execution.succeeded", nil)
		_, err := parseOpenCodeFixture(t, stream)
		if contract.FailureKindOf(err) != contract.FailureProtocol || !strings.Contains(err.Error(), "invalid token usage") {
			t.Fatalf("negative reasoning err=%v want protocol invalid token usage", err)
		}
	})
}

func TestOpenCodeResumeSyncsModelAndVariant(t *testing.T) {
	var order []string
	var syncedBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/"+openCodeSession:
			order = append(order, "get")
			_ = json.NewEncoder(rw).Encode(map[string]any{"data": map[string]any{"id": openCodeSession}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/"+openCodeSession+"/model":
			order = append(order, "model")
			_ = json.NewDecoder(r.Body).Decode(&syncedBody)
			rw.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/api/event":
			rw.Header().Set("Content-Type", "text/event-stream")
			_, _ = rw.Write([]byte("data: {\"type\":\"server.connected\",\"data\":{}}\n\n" + openCodeStart() + openCodeEnd("stop")))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/"+openCodeSession+"/prompt":
			order = append(order, "prompt")
			_, _ = rw.Write([]byte(`{}`))
		default:
			rw.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	gate, err := bridge.New(ctx, nil, func(context.Context, string, json.RawMessage) (string, error) { return "", nil }, discardObserve)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Close()
	gate.SetSession("resume", openCodeSession, true)
	live := bridge.NewLiveness(ctx, cancel, discardObserve, 0, 0, "")
	if err := runOpenCodeTurn(ctx, server.Client(), server.URL, t.TempDir(), "fixture", "provider/model-v2#high", "next turn", gate, live); err != nil {
		t.Fatalf("resume turn failed: %v", err)
	}
	if strings.Join(order, ",") != "get,model,prompt" {
		t.Fatalf("resume API call order=%v want [get model prompt]", order)
	}
	modelObj, _ := syncedBody["model"].(map[string]any)
	if modelObj["providerID"] != "provider" || modelObj["id"] != "model-v2" || modelObj["variant"] != "high" {
		t.Fatalf("unexpected model sync payload: %+v", syncedBody)
	}
}
