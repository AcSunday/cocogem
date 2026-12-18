package pi

import (
	"encoding/json"
	"github.com/AcSunday/cocogem/internal/adapter/bridge"
	"net/http"
)

// piToolCallPayload is the private Pi extension's gate call. Pi supplies a stable
// toolCallId; extra fields are ignored.
type piToolCallPayload struct {
	CallID string          `json:"call_id"`
	Name   string          `json:"name"`
	Input  json.RawMessage `json:"input"`
	Reason string          `json:"reason"`
}

type piFinalizePayload struct {
	CallID  string `json:"call_id"`
	IsError bool   `json:"is_error"`
}

func mountPiGateHandler(b *bridge.GateBroker) {
	b.RegisterHandler("/gate/pi/tool_call", func(w http.ResponseWriter, r *http.Request) {
		servePiToolCall(b, w, r)
	})
	b.RegisterHandler("/gate/pi/finalize", func(w http.ResponseWriter, r *http.Request) {
		servePiFinalize(b, w, r)
	})
}

func servePiToolCall(b *bridge.GateBroker, w http.ResponseWriter, r *http.Request) {
	if !b.Authorized(r) || r.Method != http.MethodPost {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var payload piToolCallPayload
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&payload); err != nil ||
		payload.CallID == "" || payload.Name == "" {
		http.Error(w, "invalid Pi gate payload", http.StatusBadRequest)
		return
	}
	decision := b.Authorize(r.Context(), bridge.GateRequest{
		CallID: bridge.NativeToolID("pi", payload.CallID), Name: payload.Name, Input: payload.Input, Reason: payload.Reason,
	})
	bridge.WriteGateJSON(w, decision)
}

func servePiFinalize(b *bridge.GateBroker, w http.ResponseWriter, r *http.Request) {
	if !b.Authorized(r) || r.Method != http.MethodPost {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var payload piFinalizePayload
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&payload); err != nil || payload.CallID == "" {
		http.Error(w, "invalid Pi finalize payload", http.StatusBadRequest)
		return
	}
	if err := b.Finalize(bridge.NativeToolID("pi", payload.CallID), payload.IsError); err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": err.Error()})
		return
	}
	bridge.WriteGateJSON(w, map[string]any{"ok": true})
}
