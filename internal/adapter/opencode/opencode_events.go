package opencode

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/AcSunday/cocogem/internal/adapter/bridge"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func openCodeRequest(ctx context.Context, client *http.Client, method, endpoint, password string, input any, output any) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var body io.Reader
	if input != nil {
		raw, err := json.Marshal(input)
		if err != nil {
			return contract.NewFailure(contract.FailureProtocol, "cannot encode OpenCode request")
		}
		body = bytes.NewReader(raw)
	}
	request, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return contract.NewFailure(contract.FailureProtocol, "invalid OpenCode request")
	}
	request.SetBasicAuth("opencode", password)
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return contract.NewFailure(contract.FailureNetwork, "OpenCode private server request failed")
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, 1024*1024+1))
	if err != nil || len(raw) > 1024*1024 {
		return contract.NewFailure(contract.FailureProtocol, "OpenCode response exceeded its budget")
	}
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return contract.NativeFailure(fmt.Sprint(response.StatusCode), string(raw))
	}
	if output != nil && json.Unmarshal(raw, output) != nil {
		return contract.NewFailure(contract.FailureProtocol, "OpenCode returned an invalid response")
	}
	return nil
}

func runOpenCodeTurn(ctx context.Context, client *http.Client, endpoint, dir, password, selected, prompt string, gate *bridge.Bridge, live *bridge.Liveness) error {
	base, variant, _ := strings.Cut(selected, "#")
	provider, id, ok := strings.Cut(base, "/")
	if !ok || provider == "" || id == "" {
		return contract.NewFailure(contract.FailureModelUnavailable, "OpenCode model was not resolved")
	}
	model := map[string]any{"providerID": provider, "id": id}
	if variant != "" {
		model["variant"] = variant
	}
	var session struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	mode := "fresh"
	if gate.SessionMode() == "resume" {
		if !openCodeSessionPattern.MatchString(gate.SessionID()) {
			return contract.NewFailure(contract.FailureProtocol, "managed OpenCode resume identity is invalid")
		}
		// Unlike the CLI --session flag, this read never creates a missing
		// session. A lost cache must not silently become a fresh conversation.
		if err := openCodeRequest(ctx, client, http.MethodGet, endpoint+"/api/session/"+url.PathEscape(gate.SessionID())+"?location[directory]="+url.QueryEscape(dir), password, nil, &session); err != nil {
			return err
		}
		if session.Data.ID != gate.SessionID() {
			return contract.NewFailure(contract.FailureProtocol, "OpenCode resumed a different session identity")
		}
		if err := openCodeRequest(ctx, client, http.MethodPost, endpoint+"/api/session/"+url.PathEscape(session.Data.ID)+"/model", password, map[string]any{"model": model}, nil); err != nil {
			return err
		}
		mode = "resume"
	} else if err := openCodeRequest(ctx, client, http.MethodPost, endpoint+"/api/session", password, map[string]any{"agent": "cocogem", "title": "Cocogem step", "location": map[string]string{"directory": dir}, "model": model}, &session); err != nil {
		return err
	}
	if !openCodeSessionPattern.MatchString(session.Data.ID) {
		return contract.NewFailure(contract.FailureProtocol, "OpenCode returned an invalid session ID")
	}
	streamCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	handshake := time.AfterFunc(15*time.Second, cancel)
	defer handshake.Stop()
	request, err := http.NewRequestWithContext(streamCtx, http.MethodGet, endpoint+"/api/event", nil)
	if err != nil {
		return contract.NewFailure(contract.FailureProtocol, "cannot subscribe to OpenCode events")
	}
	request.SetBasicAuth("opencode", password)
	request.Header.Set("Accept", "text/event-stream")
	response, err := client.Do(request)
	if err != nil {
		return contract.NewFailure(contract.FailureNetwork, "cannot subscribe to OpenCode events")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || !strings.HasPrefix(response.Header.Get("Content-Type"), "text/event-stream") {
		return contract.NewFailure(contract.FailureProtocol, "OpenCode event subscription was rejected")
	}
	reader := newOpenCodeEvents(response.Body)
	connected, err := reader.next()
	if err != nil || connected.Type != "server.connected" {
		return contract.NewFailure(contract.FailureProtocol, "OpenCode did not confirm its event subscription")
	}
	if !handshake.Stop() || streamCtx.Err() != nil {
		return contract.NewFailure(contract.FailureProtocol, "OpenCode event subscription timed out")
	}
	live.Dispatched()
	if err := openCodeRequest(ctx, client, http.MethodPost, endpoint+"/api/session/"+url.PathEscape(session.Data.ID)+"/prompt", password, map[string]any{"text": prompt}, nil); err != nil {
		return err
	}
	// A resume becomes reusable only after OpenCode accepts its next turn.
	// Reading a stale session alone is not an acknowledgement of this attempt.
	if err := gate.Emit("native_session", map[string]any{"executor": "opencode", "session_id": session.Data.ID, "mode": mode, "cwd": "isolated"}); err != nil {
		return err
	}
	return parseOpenCodeEvents(ctx, reader, session.Data.ID, gate, live, client, endpoint, password)
}

type openCodeEventData struct {
	SessionID string          `json:"sessionID"`
	MessageID string          `json:"assistantMessageID"`
	Ordinal   *int            `json:"ordinal"`
	Delta     string          `json:"delta"`
	Text      string          `json:"text"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Action    string          `json:"action"`
	Resources []string        `json:"resources"`
	Message   string          `json:"message"`
	Finish    string          `json:"finish"`
	Source    string          `json:"source"`
	Error     json.RawMessage `json:"error"`
	Cost      *float64        `json:"cost"`
	Form      *struct {
		ID        string `json:"id"`
		SessionID string `json:"sessionID"`
	} `json:"form"`
	Tokens struct {
		Input     *int `json:"input"`
		Output    *int `json:"output"`
		Reasoning *int `json:"reasoning"`
		Cache     *struct {
			Read  *int `json:"read"`
			Write *int `json:"write"`
		} `json:"cache"`
		CacheRead  *int `json:"cacheRead"`
		CacheWrite *int `json:"cacheWrite"`
	} `json:"tokens"`
}

type openCodeEvent struct {
	ID   string            `json:"id"`
	Type string            `json:"type"`
	Data openCodeEventData `json:"data"`
}

type openCodeEvents struct{ scanner *bufio.Scanner }

func newOpenCodeEvents(reader io.Reader) *openCodeEvents {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 4096), bridge.MaxCLIFrameBytes)
	return &openCodeEvents{scanner: scanner}
}

// Bound an entire SSE frame, including multiline data and comment heartbeats.
func (r *openCodeEvents) next() (openCodeEvent, error) {
	var data []byte
	for r.scanner.Scan() {
		line := r.scanner.Bytes()
		if len(line) == 0 {
			if len(data) == 0 {
				continue
			}
			var event openCodeEvent
			var envelope struct {
				ID   string          `json:"id"`
				Type string          `json:"type"`
				Data json.RawMessage `json:"data"`
			}
			if json.Unmarshal(data, &envelope) != nil || envelope.Type == "" {
				return event, contract.NewFailure(contract.FailureProtocol, "OpenCode emitted a malformed event")
			}
			event.ID, event.Type = envelope.ID, envelope.Type
			switch {
			case strings.HasPrefix(event.Type, "session.text."),
				strings.HasPrefix(event.Type, "session.reasoning."),
				strings.HasPrefix(event.Type, "session.tool."),
				strings.HasPrefix(event.Type, "session.shell."),
				strings.HasPrefix(event.Type, "session.step."),
				strings.HasPrefix(event.Type, "session.execution."),
				strings.HasPrefix(event.Type, "session.compaction."),
				event.Type == "session.retry.scheduled",
				event.Type == "session.usage.recorded",
				event.Type == "permission.asked",
				event.Type == "form.created":
				if json.Unmarshal(envelope.Data, &event.Data) != nil {
					return event, contract.NewFailure(contract.FailureProtocol, "OpenCode emitted malformed execution data")
				}
				if event.Type == "form.created" && event.Data.SessionID == "" && event.Data.Form != nil {
					event.Data.SessionID = event.Data.Form.SessionID
				}
			}
			return event, nil
		}
		if bytes.HasPrefix(line, []byte("data:")) {
			part := bytes.TrimPrefix(line, []byte("data:"))
			part = bytes.TrimPrefix(part, []byte(" "))
			if len(data)+len(part)+1 > bridge.MaxCLIFrameBytes {
				return openCodeEvent{}, contract.NewFailure(contract.FailureProtocol, "OpenCode event exceeded its budget")
			}
			if len(data) > 0 {
				data = append(data, '\n')
			}
			data = append(data, part...)
		}
	}
	return openCodeEvent{}, contract.NewFailure(contract.FailureProtocol, "OpenCode event stream ended before execution completed")
}

type openCodeUsage struct {
	input, output         int
	cacheRead, cacheWrite int
	costUSD               float64
	costKnown             bool
	known                 bool
}

func openCodeHasTokenFields(data openCodeEventData) bool {
	return data.Tokens.Input != nil || data.Tokens.Output != nil || data.Tokens.Reasoning != nil ||
		data.Tokens.Cache != nil || data.Tokens.CacheRead != nil || data.Tokens.CacheWrite != nil
}

func openCodeHasUsageFields(data openCodeEventData) bool {
	return openCodeHasTokenFields(data) || data.Cost != nil
}

func (u *openCodeUsage) add(data openCodeEventData, requireTokens bool, gate *bridge.Bridge) error {
	maxInt := int(^uint(0) >> 1)
	if requireTokens || openCodeHasTokenFields(data) {
		if data.Tokens.Input == nil || data.Tokens.Output == nil {
			u.known = false
		} else {
			if *data.Tokens.Input < 0 || *data.Tokens.Output < 0 || *data.Tokens.Input > maxInt-u.input || *data.Tokens.Output > maxInt-u.output {
				return contract.NewFailure(contract.FailureProtocol, "OpenCode returned invalid token usage")
			}
			u.input += *data.Tokens.Input
			u.output += *data.Tokens.Output
		}
		if data.Tokens.Reasoning != nil {
			if *data.Tokens.Reasoning < 0 || *data.Tokens.Reasoning > maxInt-u.output {
				return contract.NewFailure(contract.FailureProtocol, "OpenCode returned invalid token usage")
			}
			u.output += *data.Tokens.Reasoning
		}
	}
	var stepCacheRead, stepCacheWrite *int
	if data.Tokens.Cache != nil {
		stepCacheRead, stepCacheWrite = data.Tokens.Cache.Read, data.Tokens.Cache.Write
	}
	stepCacheRead = bridge.FirstIntPtr(stepCacheRead, data.Tokens.CacheRead)
	stepCacheWrite = bridge.FirstIntPtr(stepCacheWrite, data.Tokens.CacheWrite)
	if stepCacheRead != nil {
		if *stepCacheRead < 0 || *stepCacheRead > maxInt-u.cacheRead {
			return contract.NewFailure(contract.FailureProtocol, "OpenCode returned invalid token usage")
		}
		u.cacheRead += *stepCacheRead
	}
	if stepCacheWrite != nil {
		if *stepCacheWrite < 0 || *stepCacheWrite > maxInt-u.cacheWrite {
			return contract.NewFailure(contract.FailureProtocol, "OpenCode returned invalid token usage")
		}
		u.cacheWrite += *stepCacheWrite
	}
	if data.Cost != nil {
		if !bridge.ValidCost(data.Cost) {
			return contract.NewFailure(contract.FailureProtocol, "OpenCode returned invalid token usage")
		}
		u.costUSD += *data.Cost
		u.costKnown = true
	}
	gate.SetCumulativeUsage(u.input, u.output, u.cacheRead, u.cacheWrite, u.costUSD, u.costKnown, u.known)
	return nil
}

func openCodeExecutionFailure(raw json.RawMessage) error {
	var payload struct {
		Type    string `json:"type"`
		Message string `json:"message"`
		Status  int    `json:"status"`
	}
	if json.Unmarshal(raw, &payload) != nil {
		var detail string
		if json.Unmarshal(raw, &detail) != nil {
			detail = ""
		}
		return contract.ClassifiedEndpointFailure("", "opencode", 0, "", detail)
	}
	subtype := payload.Type
	if subtype == "" {
		subtype = "opencode"
	}
	category := ""
	switch payload.Type {
	case "provider.auth":
		category = "authentication_error"
	case "provider.rate-limit":
		category = "rate_limited"
	case "provider.quota", "provider.free-limit", "provider.go-limit", "provider.budget-limit", "provider.model-budget-limit":
		category = "quota_exceeded"
	case "provider.internal":
		category = "server_error"
	case "provider.timeout", "provider.transport":
		category = "network_error"
	case "permission.rejected":
		category = "permission_denied"
	case "output-limit", "provider.invalid-output", "provider.content-filter":
		category = "protocol_error"
	}
	return contract.ClassifiedEndpointFailure("", subtype, payload.Status, category, payload.Message)
}

func parseOpenCodeEvents(ctx context.Context, reader *openCodeEvents, session string, gate *bridge.Bridge, live *bridge.Liveness, client *http.Client, endpoint, password string) error {
	streams := bridge.NewTextStreams()
	activity := bridge.NewActivityTracker()
	blocks := map[string]bool{}
	type toolCall struct{ called bool }
	calls := map[string]toolCall{}
	message, lastFinish := "", ""
	stepOpen := false
	compactionUsageRecorded := false
	usage := openCodeUsage{known: true}
	for {
		event, err := reader.next()
		if err != nil {
			return err
		}
		data := event.Data
		if event.Type == "form.created" {
			if data.SessionID != "" && data.SessionID != "global" && data.SessionID != session {
				continue
			}
			return contract.ConfirmedFailure(contract.FailurePermission, "OpenCode requested interaction outside this step's permissions")
		}
		if data.SessionID != session {
			continue
		}
		if event.Type == "permission.asked" {
			gate.NoteTool()
			if err := handleOpenCodePermission(ctx, gate, live, client, endpoint, password, session, data); err != nil {
				return err
			}
			continue
		}
		encoded, _ := json.Marshal(event)
		if activity.DuplicateFrame(event.ID, encoded) {
			continue
		}
		switch event.Type {
		case "session.step.started":
			if stepOpen || data.MessageID == "" || len(calls) > 0 {
				return contract.NewFailure(contract.FailureProtocol, "OpenCode started an invalid step")
			}
			message, stepOpen, lastFinish = data.MessageID, true, ""
			streams, blocks = bridge.NewTextStreams(), map[string]bool{}
		case "session.retry.scheduled":
			if stepOpen && data.MessageID == message && len(calls) == 0 {
				stepOpen = false
				streams, blocks = bridge.NewTextStreams(), map[string]bool{}
			}
			live.Notice(event.Type)
		case "session.text.started", "session.text.delta", "session.text.ended", "session.reasoning.started", "session.reasoning.delta", "session.reasoning.ended":
			if !stepOpen || data.MessageID != message || data.Ordinal == nil || *data.Ordinal < 0 {
				return contract.NewFailure(contract.FailureProtocol, "OpenCode streamed content outside its active step")
			}
			kind := "text"
			if strings.HasPrefix(event.Type, "session.reasoning.") {
				kind = "reasoning"
			}
			key := fmt.Sprintf("%s#%d", kind, *data.Ordinal)
			ended, exists := blocks[key]
			if strings.HasSuffix(event.Type, ".started") {
				if exists || len(blocks) >= bridge.MaxTextStreamStates {
					return contract.NewFailure(contract.FailureProtocol, "OpenCode started a duplicate or excessive content block")
				}
				blocks[key] = false
				continue
			}
			if !exists || ended {
				return contract.NewFailure(contract.FailureProtocol, "OpenCode updated an unknown or completed content block")
			}
			var text string
			if strings.HasSuffix(event.Type, ".delta") {
				text, err = streams.Delta(key, data.Delta)
			} else {
				text, _, err = streams.Authoritative(key, data.Text)
				blocks[key] = true
			}
			if err != nil {
				return contract.NewFailure(contract.FailureProtocol, "OpenCode final text conflicted with its streamed prefix")
			}
			if text != "" {
				live.Valid(kind)
				if kind == "text" {
					err = gate.Emit("text", map[string]any{"text": text, "activity": strings.TrimSpace(text) != ""})
				} else {
					if strings.TrimSpace(text) != "" {
						err = gate.Activity(bridge.ActivityReasoning)
					}
					if err == nil {
						err = gate.Emit("thinking", map[string]any{"block_id": message + ":" + key, "text": text})
					}
				}
				if err != nil {
					return err
				}
			}
		case "session.shell.started":
			gate.NoteTool()
			live.Notice(event.Type)
		case "session.tool.input.started":
			gate.NoteTool()
			name := strings.TrimPrefix(data.Name, "cocogem_")
			if !stepOpen || data.MessageID != message || data.ID == "" || (!gate.TrustedNative() && !gate.NativeBoundary() && (!strings.HasPrefix(data.Name, "cocogem_") || !gate.AllowedToolName("mcp__cocogem__"+name))) {
				return contract.NewFailure(contract.FailureProtocol, "OpenCode requested an unauthorized tool")
			}
			if _, ok := calls[data.ID]; ok || len(calls) >= bridge.MaxTextStreamStates {
				return contract.NewFailure(contract.FailureProtocol, "OpenCode repeated or exceeded its active tool calls")
			}
			calls[data.ID] = toolCall{}
			if (gate.TrustedNative() || gate.NativeBoundary()) && !strings.HasPrefix(data.Name, "cocogem_") {
				if err := gate.Emit("native_action", map[string]any{"name": data.Name, "event": event.Type, "observation": "runner_reported; native_effect_audit=partial"}); err != nil {
					return err
				}
			}
			live.Valid("tool_call")
		case "session.tool.called", "session.tool.input.delta", "session.tool.input.ended", "session.tool.durable", "session.tool.progress", "session.tool.success", "session.tool.failed":
			if event.Type == "session.tool.failed" && !stepOpen {
				live.Notice(event.Type)
				continue
			}
			gate.NoteTool()
			call, ok := calls[data.ID]
			if !ok || !stepOpen || data.MessageID != message {
				return contract.NewFailure(contract.FailureProtocol, "OpenCode returned an unmatched tool event")
			}
			switch event.Type {
			case "session.tool.called":
				if call.called {
					return contract.NewFailure(contract.FailureProtocol, "OpenCode repeated a tool submission")
				}
				call.called = true
				calls[data.ID] = call
				if !strings.HasPrefix(data.Name, "cocogem_") {
					live.NativeToolStarted("opencode:"+data.ID, data.Name)
				} else {
					live.Valid("tool_call")
				}
			case "session.tool.durable", "session.tool.progress":
				live.Valid("tool_progress")
			case "session.tool.success":
				if !call.called {
					return contract.NewFailure(contract.FailureProtocol, "OpenCode returned a tool result before its call")
				}
				delete(calls, data.ID)
				if !strings.HasPrefix(data.Name, "cocogem_") {
					live.NativeToolFinished("opencode:" + data.ID)
				} else {
					live.Valid("tool_result")
				}
			case "session.tool.failed":
				delete(calls, data.ID)
				if !strings.HasPrefix(data.Name, "cocogem_") {
					live.NativeToolFinished("opencode:" + data.ID)
				} else {
					live.Valid("tool_result")
				}
			}
		case "session.step.ended":
			if !stepOpen || data.MessageID != message || len(calls) > 0 {
				return contract.NewFailure(contract.FailureProtocol, "OpenCode ended a step with unsettled tool calls")
			}
			for _, ended := range blocks {
				if !ended {
					return contract.NewFailure(contract.FailureProtocol, "OpenCode ended a step with incomplete text")
				}
			}
			if err := usage.add(data, true, gate); err != nil {
				return err
			}
			if data.Finish != "stop" && data.Finish != "tool-calls" && data.Finish != "length" {
				return contract.NewFailure(contract.FailureProtocol, "OpenCode did not confirm a complete reply")
			}
			lastFinish, stepOpen = data.Finish, false
		case "session.step.failed":
			if stepOpen && data.MessageID == message {
				if openCodeHasUsageFields(data) {
					if err := usage.add(data, false, gate); err != nil {
						return err
					}
				}
				stepOpen = false
				calls = map[string]toolCall{}
				blocks = map[string]bool{}
				streams = bridge.NewTextStreams()
				lastFinish = ""
				live.Notice(event.Type)
			} else if !stepOpen {
				live.Notice(event.Type)
			} else {
				return contract.NewFailure(contract.FailureProtocol, "OpenCode failed an inactive step")
			}
		case "session.usage.recorded":
			if err := usage.add(data, true, gate); err != nil {
				return err
			}
			if data.Source == "compaction" {
				compactionUsageRecorded = true
			}
			live.Notice(event.Type)
		case "session.compaction.ended":
			if !compactionUsageRecorded && openCodeHasUsageFields(data) {
				if err := usage.add(data, true, gate); err != nil {
					return err
				}
			}
			compactionUsageRecorded = false
			live.Notice(event.Type)
		case "session.compaction.failed":
			compactionUsageRecorded = false
			live.Notice(event.Type)
		case "session.execution.succeeded":
			if stepOpen || lastFinish != "stop" {
				return contract.NewFailure(contract.FailureProtocol, "OpenCode completed with an unfinished step")
			}
			return gate.RequireTools()
		case "session.execution.failed":
			return openCodeExecutionFailure(data.Error)
		case "session.execution.interrupted":
			return contract.ConfirmedFailure(contract.FailureProtocol, "OpenCode execution was interrupted")
		default:
			if strings.HasPrefix(event.Type, "session.tool.") {
				return contract.NewFailure(contract.FailureProtocol, "OpenCode emitted an unknown tool event")
			}
			live.Notice(event.Type)
		}
	}
}

// handleOpenCodePermission answers one real permission.asked event through the
// local server API. The host decision is always sent as `once` or `reject`;
// `always` is never used because Cocogem's own conversation grant is the only
// durable authorization.
func handleOpenCodePermission(ctx context.Context, gate *bridge.Bridge, live *bridge.Liveness, client *http.Client, endpoint, password, session string, data openCodeEventData) error {
	if data.ID == "" || !strings.HasPrefix(data.ID, "per") {
		return contract.NewFailure(contract.FailureProtocol, "OpenCode emitted an invalid permission request identity")
	}
	if gate.Approver() == nil {
		return contract.ConfirmedFailure(contract.FailurePermission, "OpenCode requested an interaction without a host approval callback")
	}
	name, input := openCodePermissionCall(data)
	authorization, err := gate.Approver().Authorize(ctx, "cli:"+data.ID, name, input, data.Message)
	if err != nil {
		return err
	}
	reply := map[string]any{"decision": "reject", "message": authorization.Reason}
	if authorization.Allow {
		reply = map[string]any{"decision": "once"}
	}
	if err := openCodeRequest(ctx, client, http.MethodPost, endpoint+"/api/session/"+url.PathEscape(session)+"/permission/"+url.PathEscape(data.ID)+"/reply", password, reply, nil); err != nil {
		return err
	}
	live.Valid("permission")
	return nil
}

func openCodePermissionCall(data openCodeEventData) (string, json.RawMessage) {
	action := strings.ToLower(data.Action)
	resource := ""
	if len(data.Resources) > 0 {
		resource = data.Resources[0]
	}
	switch action {
	case "bash", "shell", "execute", "run":
		encoded, _ := json.Marshal(map[string]string{"command": resource})
		return "Bash", encoded
	case "read":
		encoded, _ := json.Marshal(map[string]string{"path": resource})
		return "Read", encoded
	case "write", "edit", "patch":
		encoded, _ := json.Marshal(map[string]string{"path": resource})
		return "Write", encoded
	case "webfetch", "fetch", "websearch", "web_search":
		encoded, _ := json.Marshal(map[string]string{"url": resource})
		return "WebFetch", encoded
	default:
		encoded, _ := json.Marshal(map[string]any{"resources": data.Resources})
		name := data.Action
		if name == "" {
			name = "Native"
		}
		return name, encoded
	}
}
