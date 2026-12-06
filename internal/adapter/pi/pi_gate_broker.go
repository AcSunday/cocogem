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

func mountPiGateHandler(b *bridge.GateBroker) {
	b.RegisterHandler("/gate/pi/tool_call", func(w http.ResponseWriter, r *http.Request) {
		servePiToolCall(b, w, r)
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
