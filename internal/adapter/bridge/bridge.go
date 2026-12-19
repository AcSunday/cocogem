package bridge

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/proc"
	"github.com/AcSunday/cocogem/internal/security/sandbox"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

type bridge struct {
	ctx                 context.Context
	server              *http.Server
	addr                string
	token               string
	tools               []contract.Tool
	schemas             map[string]*jsonschema.Schema
	execute             contract.Execute
	observe             contract.Observe
	mu                  sync.Mutex
	execMu              sync.Mutex
	calls               int
	err                 error
	observeFailed       bool
	stop                context.CancelFunc
	closed              bool
	usageKnown          bool
	inputTokens         int
	outputTokens        int
	cacheReadTokens     int
	cacheCreationTokens int
	reportedCostUSD     float64
	costKnown           bool
	inputKnown          bool
	outputKnown         bool
	required            []string
	listed              map[string]bool
	listSeen            bool
	native              map[string]bool
	trustedNative       bool
	sessionMode         string
	sessionID           string
	managedSession      bool
	readOnly            bool
	live                *liveness
	approver            *nativeApprover
	sandbox             *sandbox.Native
	nativeBoundary      bool
	modelGateway        *modelGateway
	cwd                 string
	nativeFullAccess    bool
	pluginToken         string
	pluginTokenFile     string
	pluginDecisions     map[string]*pluginDecision
	notices             int
	toolLimit           time.Duration
	lastInputKey        string
	inputRepeats        int
	repeatNotice        bool
	activityAt          time.Time
	now                 func() time.Time
	// toolSeen records that the CLI requested or ran any tool, host or native,
	// during this invocation. reportsEveryTool is set for adapters whose
	// protocol shows every tool request before it runs, so only for them does
	// an unset toolSeen prove that none ran.
	toolSeen         bool
	reportsEveryTool bool
	terminalHook     func()
}

// activityInterval bounds metadata-only activity signals; the first one in an
// attempt is always sent.
const activityInterval = time.Second

// These are the complete native_activity kinds. The signal never carries
// reasoning or text content.
const (
	activityReasoning      = "reasoning"
	activityTextDelta      = "text_delta"
	activityPermissionWait = "permission_wait"
)

func newBridge(ctx context.Context, tools []contract.Tool, execute contract.Execute, observe contract.Observe) (*bridge, error) {
	b := &bridge{ctx: ctx, tools: tools, execute: execute, observe: observe, schemas: map[string]*jsonschema.Schema{}, listed: map[string]bool{}, native: map[string]bool{}, pluginDecisions: map[string]*pluginDecision{}}
	for _, tool := range tools {
		if tool.Name == "" || b.schemas[tool.Name] != nil {
			return nil, errors.New("duplicate or empty native tool name")
		}
		compiler := jsonschema.NewCompiler()
		resource := "https://cocogem.local/tool.json"
		encoded, err := json.Marshal(tool.Schema)
		if err != nil {
			return nil, errors.New("invalid host tool schema")
		}
		value, err := jsonschema.UnmarshalJSON(bytes.NewReader(encoded))
		if err != nil {
			return nil, errors.New("invalid host tool schema")
		}
		if err := compiler.AddResource(resource, value); err != nil {
			return nil, errors.New("invalid host tool schema")
		}
		schema, err := compiler.Compile(resource)
		if err != nil {
			return nil, errors.New("invalid host tool schema")
		}
		b.schemas[tool.Name] = schema
	}
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return nil, err
	}
	b.token = hex.EncodeToString(secret[:])
	var pluginSecret [24]byte
	if _, err := rand.Read(pluginSecret[:]); err != nil {
		return nil, err
	}
	b.pluginToken = hex.EncodeToString(pluginSecret[:])
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, errors.New("open scoped MCP listener")
	}
	b.addr = listener.Addr().String()
	b.server = &http.Server{Handler: b, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, IdleTimeout: 5 * time.Second, MaxHeaderBytes: 8192, BaseContext: func(net.Listener) context.Context { return ctx }}
	go func() { _ = b.server.Serve(listener) }()
	return b, nil
}

func (b *bridge) url() string { return "http://" + b.addr + "/mcp" }

func (b *bridge) pluginURL() string { return "http://" + b.addr + "/plugin" }

func (b *bridge) close() {
	b.mu.Lock()
	b.closed = true
	b.mu.Unlock()
	_ = b.server.Close()
}

func (b *bridge) failure() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.err
}

func (b *bridge) setRequired(tools []string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.required = append([]string{}, tools...)
}

// setNative records the exact CLI-owned tools this step may expose. The
// bridge executes none of them; the CLI does, under its own permissions.
func (b *bridge) setNative(names []string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.native = map[string]bool{}
	for _, name := range names {
		b.native[name] = true
	}
}

// allowedToolName covers both host MCP tools and the ordered native subset.
func (b *bridge) allowedToolName(name string) bool {
	const prefix = "mcp__cocogem__"
	if strings.HasPrefix(name, prefix) {
		return b.schemas[strings.TrimPrefix(name, prefix)] != nil
	}
	if b.trustedNative && !strings.HasPrefix(name, "mcp_") {
		return true
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.native[name]
}

func (b *bridge) nativeAllowed(name string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.native[name]
}

// confirmTools accepts an adapter's own session inventory as handshake evidence.
func (b *bridge) confirmTools(names []string, prefix string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.listSeen = true
	b.listed = map[string]bool{}
	for _, name := range names {
		if !strings.HasPrefix(name, prefix) {
			continue
		}
		tool := strings.TrimPrefix(name, prefix)
		if b.schemas[tool] == nil {
			return errors.New("native CLI exposed a tool outside this step's permissions")
		}
		b.listed[tool] = true
	}
	return nil
}

// requireTools proves the CLI received the exact host tool inventory.
func (b *bridge) requireTools() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.required) == 0 {
		return nil
	}
	if !b.listSeen {
		return errors.New("required_tools_unavailable: native CLI did not complete the MCP tool inventory handshake")
	}
	missing := []string{}
	for _, name := range b.required {
		if !b.listed[name] {
			missing = append(missing, name)
		}
	}
	if len(missing) != 0 {
		return fmt.Errorf("required_tools_unavailable: native CLI did not expose %s", strings.Join(missing, ", "))
	}
	return nil
}

// notice records a non-critical protocol extension without trusting its payload.
func (b *bridge) notice(kind, detail string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.notices >= 50 {
		return nil
	}
	b.notices++
	return b.emitLocked("native_notice", map[string]any{"kind": kind, "detail": detail})
}

// noteTool records a tool request the adapter saw but emits no event for.
func (b *bridge) noteTool() {
	b.mu.Lock()
	b.toolSeen = true
	b.mu.Unlock()
}

// toolFree reports whether this invocation provably requested no tool.
func (b *bridge) toolFree() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.reportsEveryTool && !b.toolSeen
}

// acknowledgeSession binds the CLI's reported identity to the requested turn.
func (b *bridge) acknowledgeSession(executor, id, cwd string) error {
	mode := "fresh"
	if b.sessionMode == "resume" {
		if id != b.sessionID {
			return contract.NewFailure(contract.FailureProtocol, "native CLI resumed a different session identity")
		}
		mode = "resume"
	}
	return b.emit("native_session", map[string]any{"executor": executor, "session_id": id, "mode": mode, "cwd": cwd})
}

func (b *bridge) emit(kind string, data map[string]any) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.emitLocked(kind, data)
}

func (b *bridge) emitLocked(kind string, data map[string]any) error {
	if kind == "tool_started" || kind == "tool_finished" || kind == "native_action" {
		b.toolSeen = true
	}
	if b.err != nil {
		return b.err
	}
	if err := b.ctx.Err(); err != nil {
		return err
	}
	if err := b.observe(kind, data); err != nil {
		b.err, b.observeFailed = err, true
		if b.stop != nil {
			b.stop()
		}
		return err
	}
	return nil
}

// activity acknowledges validated progress that has no visible payload. The
// window starts only after a successful write, and a failed observation stops
// the attempt instead of being swallowed.
func (b *bridge) activity(kind string) error {
	if kind != activityReasoning && kind != activityTextDelta && kind != activityPermissionWait {
		return errors.New("unsupported native activity kind")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.clock()
	if !b.activityAt.IsZero() && now.Sub(b.activityAt) < activityInterval {
		return nil
	}
	if err := b.emitLocked("native_activity", map[string]any{"kind": kind}); err != nil {
		return err
	}
	b.activityAt = now
	return nil
}

func (b *bridge) clock() time.Time {
	if b.now != nil {
		return b.now()
	}
	return time.Now()
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
	Meta    json.RawMessage `json:"_meta"`
}

type tokenUsage struct {
	Input              *int `json:"input_tokens"`
	Output             *int `json:"output_tokens"`
	CacheRead          *int `json:"cache_read_input_tokens"`
	CacheReadAlt       *int `json:"cache_read_tokens"`
	CacheCreation      *int `json:"cache_creation_input_tokens"`
	CacheWriteAlt      *int `json:"cache_write_input_tokens"`
	CachedInput        *int `json:"cached_input_tokens"`
	Cached             *int `json:"cached"`
	InputTokensDetails *struct {
		CachedTokens *int `json:"cached_tokens"`
	} `json:"input_tokens_details"`
	ReportedCostUSD    *float64 `json:"-"`
	InputIncludesCache bool     `json:"-"`
}

func firstIntPtr(values ...*int) *int {
	for _, value := range values {
		if value != nil {
			return value
		}
	}
	return nil
}

func validCost(cost *float64) bool {
	if cost == nil {
		return true
	}
	return !math.IsNaN(*cost) && !math.IsInf(*cost, 0) && *cost >= 0
}

func (b *bridge) recordUsage(usage tokenUsage) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	var detailsCached *int
	if usage.InputTokensDetails != nil {
		detailsCached = usage.InputTokensDetails.CachedTokens
	}
	cacheRead := firstIntPtr(usage.CacheRead, usage.CacheReadAlt, usage.CachedInput, usage.Cached, detailsCached)
	cacheCreation := firstIntPtr(usage.CacheCreation, usage.CacheWriteAlt)
	if usage.Input == nil && usage.Output == nil && cacheRead == nil && cacheCreation == nil && usage.ReportedCostUSD == nil {
		return nil
	}
	if (usage.Input != nil && *usage.Input < 0) ||
		(usage.Output != nil && *usage.Output < 0) ||
		(cacheRead != nil && *cacheRead < 0) ||
		(cacheCreation != nil && *cacheCreation < 0) ||
		!validCost(usage.ReportedCostUSD) {
		return contract.NewFailure(contract.FailureProtocol, "native CLI returned invalid token usage")
	}
	// Normalize providers whose input_tokens includes cached prompt tokens
	// (e.g. Codex) to disjoint uncached input + cache_read so total tokens
	// and cache hit ratios never double-count.
	inputVal := usage.Input
	if usage.InputIncludesCache && inputVal != nil && cacheRead != nil {
		uncached := *inputVal - *cacheRead
		if uncached < 0 {
			uncached = 0
		}
		inputVal = &uncached
	}
	// Usage is assigned, never summed: the same cumulative values can be
	// reported by more than one frame. A partial report must not overwrite a
	// complete known value on the failure path; partial known fields are kept
	// until the other side makes the pair complete.
	if inputVal != nil && (!b.usageKnown || usage.Output != nil) {
		b.inputTokens, b.inputKnown = *inputVal, true
	}
	if usage.Output != nil && (!b.usageKnown || inputVal != nil) {
		b.outputTokens, b.outputKnown = *usage.Output, true
	}
	if cacheRead != nil && (!b.usageKnown || (inputVal != nil && usage.Output != nil) || b.cacheReadTokens == 0) {
		b.cacheReadTokens = *cacheRead
	}
	if cacheCreation != nil && (!b.usageKnown || (inputVal != nil && usage.Output != nil) || b.cacheCreationTokens == 0) {
		b.cacheCreationTokens = *cacheCreation
	}
	if usage.ReportedCostUSD != nil {
		b.reportedCostUSD, b.costKnown = *usage.ReportedCostUSD, true
	}
	b.usageKnown = b.inputKnown && b.outputKnown
	return nil
}

// emitUsage records known or unknown usage on both success and failure paths.
// It still runs after this attempt's context was stopped (stall, protocol
// failure or cancellation) because usage belongs to the attempt; only a broken
// observer suppresses the write.
func (b *bridge) emitUsage() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.observeFailed {
		return b.err
	}
	payload := map[string]any{
		"known":                 b.usageKnown,
		"input_tokens":          b.inputTokens,
		"output_tokens":         b.outputTokens,
		"cache_read_tokens":     b.cacheReadTokens,
		"cache_creation_tokens": b.cacheCreationTokens,
	}
	if b.costKnown {
		payload["cost_known"] = true
		payload["reported_cost_usd"] = b.reportedCostUSD
	}
	if err := b.observe("usage", payload); err != nil {
		// Keep an earlier protocol failure as the attempt's primary kind; the
		// observation error is still returned and joined by the caller.
		if b.err == nil {
			b.err = err
		}
		b.observeFailed = true
		if b.stop != nil {
			b.stop()
		}
		return err
	}
	return nil
}

// setTerminalHook registers a per-RunProcess callback invoked once the parser
// validates a terminal protocol frame, allowing RunProcess to bound the
// post-terminal EOF drain.
func (b *bridge) setTerminalHook(fn func()) {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.terminalHook = fn
	b.mu.Unlock()
}

// markTerminal notifies RunProcess that the CLI emitted a valid terminal frame.
func (b *bridge) markTerminal() {
	if b == nil {
		return
	}
	b.mu.Lock()
	fn := b.terminalHook
	b.mu.Unlock()
	if fn != nil {
		fn()
	}
}

// emitProcessDescendants persists observed escaped-PGID descendants onto the
// attempt record without advancing liveness or mutating bridge error state.
func (b *bridge) emitProcessDescendants(descendants []proc.Identity) error {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	observe := b.observe
	failed := b.observeFailed
	b.mu.Unlock()
	if observe == nil {
		return nil
	}
	if failed {
		return errors.New("bridge observer unavailable")
	}
	items := make([]map[string]any, 0, len(descendants))
	for _, d := range descendants {
		if d.PID <= 1 || d.Start == "" {
			continue
		}
		items = append(items, map[string]any{
			"pid":   d.PID,
			"ppid":  d.PPID,
			"pgid":  d.PGID,
			"start": d.Start,
		})
	}
	return observe("native_process_descendants", map[string]any{"descendants": items})
}

func (b *bridge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Host != b.addr {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/plugin/") {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		b.servePlugin(w, r)
		return
	}
	if r.Header.Get("Origin") != "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+b.token)) != 1 {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost || r.URL.Path != "/mcp" {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		http.Error(w, "expected JSON", http.StatusUnsupportedMediaType)
		return
	}
	var request rpcRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 70*1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil || decoder.Decode(new(any)) != io.EOF || request.JSONRPC != "2.0" {
		http.Error(w, "invalid MCP request", http.StatusBadRequest)
		return
	}
	if len(request.ID) == 0 {
		if request.Method != "notifications/initialized" && request.Method != "notifications/cancelled" {
			_ = b.notice("mcp."+request.Method, "ignored optional MCP notification")
		}
		w.WriteHeader(http.StatusAccepted)
		return
	}
	var result any
	switch request.Method {
	case "initialize":
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(request.Params, &params)
		version := "2025-03-26"
		if params.ProtocolVersion == "2024-11-05" || params.ProtocolVersion == "2025-06-18" || params.ProtocolVersion == "2025-11-25" {
			version = params.ProtocolVersion
		}
		result = map[string]any{"protocolVersion": version, "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]any{"name": "cocogem", "version": "0.1.0"}}
	case "ping":
		result = map[string]any{}
	case "tools/list":
		b.mu.Lock()
		b.listSeen = true
		b.listed = map[string]bool{}
		list := make([]any, 0, len(b.tools))
		for _, tool := range b.tools {
			b.listed[tool.Name] = true
			list = append(list, map[string]any{"name": tool.Name, "description": tool.Description, "inputSchema": tool.Schema})
		}
		b.mu.Unlock()
		result = map[string]any{"tools": list}
	case "tools/call":
		result = b.call(request.Params)
	default:
		writeRPC(w, request.ID, nil, map[string]any{"code": -32601, "message": "method not found"})
		return
	}
	writeRPC(w, request.ID, result, nil)
}

func writeRPC(w http.ResponseWriter, id json.RawMessage, result, rpcError any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	response := map[string]any{"jsonrpc": "2.0", "id": id}
	if rpcError != nil {
		response["error"] = rpcError
	} else {
		response["result"] = result
	}
	_ = json.NewEncoder(w).Encode(response)
}

func toolResult(output string, failed bool) any {
	return map[string]any{"content": []any{map[string]any{"type": "text", "text": output}}, "isError": failed}
}

// maxObservationBytes is the protocol boundary for one tool observation.
const maxObservationBytes = 65536

// Image tool results carry up to 8 MiB of pixels as base64 in CLI protocol frames.
const maxCLIFrameBytes = 16 << 20

// controlTools carry receipts or task state that the model must receive
// intact. An oversized value is an implementation or protocol error, never a
// body that may be paged or truncated.
var controlTools = map[string]bool{"publish_artifact": true, "handoff_task": true, "promote_to_task": true, "read_skill": true, "get_task": true}

func (b *bridge) call(raw json.RawMessage) any {
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
		Meta      json.RawMessage `json:"_meta"`
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&params); err != nil || d.Decode(new(any)) != io.EOF || len(params.Arguments) > 65536 {
		return toolResult("Invalid or oversized tool arguments.", true)
	}
	schema := b.schemas[params.Name]
	if schema == nil {
		return toolResult("Tool is not allowed for this member.", true)
	}
	if len(bytes.TrimSpace(params.Arguments)) == 0 {
		params.Arguments = json.RawMessage("{}")
	}
	value, err := jsonschema.UnmarshalJSON(bytes.NewReader(params.Arguments))
	if err != nil || schema.Validate(value) != nil {
		return toolResult("Tool arguments do not match the host schema.", true)
	}
	// The call number only gives each execution a stable identity; it is not
	// a task budget and never refuses or stops legitimate work.
	b.mu.Lock()
	if b.closed || b.err != nil || b.ctx.Err() != nil {
		b.mu.Unlock()
		return toolResult("This step is stopped.", true)
	}
	b.calls++
	id := fmt.Sprintf("native-%d", b.calls)
	if err := b.recordRepeatLocked(params.Name, params.Arguments); err != nil {
		b.mu.Unlock()
		return toolResult("Could not persist native notice.", true)
	}
	if err := b.emitLocked("tool_started", map[string]any{"tool_call_id": id, "name": params.Name, "input": params.Arguments}); err != nil {
		b.mu.Unlock()
		return toolResult("Could not persist tool start.", true)
	}
	b.mu.Unlock()
	started := time.Now()
	limit := toolDeadline(params.Name)
	if b.toolLimit > 0 {
		limit = b.toolLimit
	}
	if b.live != nil {
		b.live.toolStarted(limit)
	}
	// The execution timeout is pausable: a human permission decision is not
	// execution time, and must not consume the ordinary tool window. The
	// bridge mutex is never held across execute or the human wait.
	// The deadline is pausable so a human permission decision never consumes
	// the ordinary tool window; ctx.Deadline() still reports the current window
	// to host tools.
	deadline := newPausableDeadline(b.ctx, limit)
	callCtx := context.WithValue(deadline, pausableDeadlineKey{}, deadline)
	b.execMu.Lock()
	output, callErr := b.execute(contract.WithToolCall(callCtx, id), params.Name, params.Arguments)
	b.execMu.Unlock()
	deadline.stop()
	if b.live != nil {
		b.live.toolFinished()
	}
	status := "ok"
	if callErr != nil {
		status, output = "error", "Tool error: "+callErr.Error()
	}
	if params.Name == "view_image" && callErr == nil {
		var picture struct {
			SourceID  string `json:"source_id"`
			MediaType string `json:"image_media_type"`
			Data      string `json:"image_data"`
			Width     int    `json:"width"`
			Height    int    `json:"height"`
		}
		if json.Unmarshal([]byte(output), &picture) != nil || picture.MediaType != "image/png" || len(picture.Data) > 12<<20 {
			return toolResult("Invalid host image response.", true)
		}
		if data, err := base64.StdEncoding.DecodeString(picture.Data); err != nil || len(data) == 0 {
			return toolResult("Invalid image bytes.", true)
		}
		metadata := fmt.Sprintf("Image source_id=%s, %dx%d pixels", picture.SourceID, picture.Width, picture.Height)
		if err := b.emit("tool_finished", map[string]any{"tool_call_id": id, "name": params.Name, "status": "ok", "output": metadata, "duration_ms": time.Since(started).Milliseconds()}); err != nil {
			return toolResult("Could not persist image delivery.", true)
		}
		return map[string]any{"content": []any{map[string]any{"type": "text", "text": metadata}, map[string]any{"type": "image", "mimeType": picture.MediaType, "data": picture.Data}}, "isError": false}
	}
	if len(output) > maxObservationBytes {
		if controlTools[params.Name] {
			// The receipt already exists externally; accepting a damaged or
			// paged copy would let the step look successful with incomplete
			// control data. Stop the attempt with a typed protocol failure.
			message := fmt.Sprintf("tool_receipt_too_large: tool %s returned %d bytes, exceeding the %d-byte host observation boundary; control receipts must be complete, so the step is stopped", params.Name, len(output), maxObservationBytes)
			if err := b.emit("tool_finished", map[string]any{"tool_call_id": id, "name": params.Name, "status": "error", "output": message, "duration_ms": time.Since(started).Milliseconds()}); err != nil {
				return toolResult("Could not persist tool result.", true)
			}
			b.mu.Lock()
			if b.ctx.Err() == nil && b.err == nil {
				b.err = contract.NewFailure(contract.FailureProtocol, "%s", message)
			}
			b.mu.Unlock()
			if b.stop != nil {
				b.stop()
			}
			return toolResult(message, true)
		}
		// Oversized business output becomes an explicit tool error so the model
		// can page it through a bounded read; it is never truncated or mistaken
		// for a protocol failure.
		status = "error"
		output = fmt.Sprintf("tool_observation_too_large: tool %s returned more than the %d-byte host observation limit; retrieve the captured content in bounded pages with read_source or read_context", params.Name, maxObservationBytes)
		if err := b.emit("tool_finished", map[string]any{"tool_call_id": id, "name": params.Name, "status": status, "output": output, "duration_ms": time.Since(started).Milliseconds()}); err != nil {
			return toolResult("Could not persist tool result.", true)
		}
		return toolResult(output, true)
	}
	if err := b.emit("tool_finished", map[string]any{"tool_call_id": id, "name": params.Name, "status": status, "output": output, "duration_ms": time.Since(started).Milliseconds()}); err != nil {
		return toolResult("Could not persist tool result.", true)
	}
	return toolResult(output, callErr != nil)
}

// recordRepeatLocked emits one bounded diagnostic when the same accepted tool
// input repeats consecutively. It never blocks the call.
func (b *bridge) recordRepeatLocked(name string, arguments json.RawMessage) error {
	key := name + "\x00" + canonicalToolInput(arguments)
	if key == b.lastInputKey {
		b.inputRepeats++
	} else {
		b.lastInputKey, b.inputRepeats, b.repeatNotice = key, 1, false
	}
	if b.inputRepeats != 3 || b.repeatNotice {
		return nil
	}
	b.repeatNotice = true
	if b.notices >= 50 {
		return nil
	}
	b.notices++
	return b.emitLocked("native_notice", map[string]any{"kind": "repeated_tool_input", "detail": fmt.Sprintf("%s was called 3 times consecutively with identical arguments; diagnostic only, the call was not blocked", name)})
}

// canonicalToolInput normalizes object keys and whitespace for comparison.
func canonicalToolInput(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return string(raw)
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return string(raw)
	}
	return string(encoded)
}
