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
			var promptCalls atomic.Int32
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
			if (test.getStatus != 0 || test.responseID != openCodeSession) && promptCalls.Load() != 0 {
				t.Fatal("a prompt was submitted before the exact resume identity was verified")
			}
		})
	}
}
