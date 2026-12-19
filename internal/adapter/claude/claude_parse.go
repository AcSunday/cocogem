package claude

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/AcSunday/cocogem/internal/adapter/bridge"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"io"
	"os"
	"strings"
)

type claudeModelUsage struct {
	CostUSD *float64 `json:"costUSD"`
}

// claudeEvent is one decoded stream-json frame. The parser validates the frame
// before any handler can turn it into persisted evidence.
type claudeEvent struct {
	Type                      string                      `json:"type"`
	Subtype                   string                      `json:"subtype"`
	SessionID                 string                      `json:"session_id"`
	UUID                      string                      `json:"uuid"`
	IsError                   bool                        `json:"is_error"`
	Result                    string                      `json:"result"`
	Errors                    []string                    `json:"errors"`
	Tools                     []string                    `json:"tools"`
	TerminalReason            string                      `json:"terminal_reason"`
	Message                   json.RawMessage             `json:"message"`
	Stream                    json.RawMessage             `json:"event"`
	ToolUseResult             json.RawMessage             `json:"tool_use_result"`
	Usage                     bridge.TokenUsage           `json:"usage"`
	TotalCostUSD              *float64                    `json:"total_cost_usd"`
	ModelUsageSinceLastResult map[string]claudeModelUsage `json:"model_usage_since_last_result"`
	Error                     json.RawMessage             `json:"error"`
	IsAPIErrorMessage         bool                        `json:"is_api_error_message"`
	// APIErrorStatus is the HTTP status of the provider request that ended the
	// turn; null when the failure was not an HTTP error response.
	APIErrorStatus *int `json:"api_error_status"`
	// Bidirectional control frames. Request/Response are only interpreted when
	// Type names a control frame; the shape is validated before use.
	RequestID string          `json:"request_id"`
	Request   json.RawMessage `json:"request"`
	Response  json.RawMessage `json:"response"`
	// Progress notifications emitted by Claude CLI v2.1+ during long tool calls.
	ToolUseID string `json:"tool_use_id"`
	ToolName  string `json:"tool_name"`
}

// claudeParser holds the state one Claude stream invocation accumulates.
type claudeParser struct {
	gate    *bridge.Bridge
	live    *bridge.Liveness
	control *claudeControl

	initialized bool
	finished    bool
	sessionID   string
	// apiErrorCode and apiErrorStatus are the last provider error category and
	// HTTP status reported by the CLI. They only classify a terminal failure
	// and are never progress.
	apiErrorCode   string
	apiErrorStatus int
	anonymous      int

	activity    *bridge.ActivityTracker
	nativeCalls map[string]*claudeNativeCall
	deniedCalls map[string]*deniedCall
	deniedCount int

	// Partial-message deltas are emitted once; the later complete assistant
	// frame is compared against a bounded length/digest window and only its
	// unseen suffix is sent. The visible body is never retained here.
	streamMessageID      string
	streamMessageSeq     int
	streams              *bridge.TextStreams
	blocks               claudeBlocks
	thinkingStreams      *bridge.TextStreams
	openThinkingBlocks   []string
	thinkingStreamedKeys map[string]bool
}

// claudeBlockWindow bounds how many unconfirmed streamed blocks and frame
// positions are remembered. A reply normally has one of each at a time.
const claudeBlockWindow = 64

// claudeBlocks pairs each text block the CLI streamed with the complete frame
// that later confirms it. Stream events carry a block's API content index, but
// the CLI delivers every completed block alone in its own assistant frame, so
// the frame's array position cannot name the block it completes: a reply that
// opens with a thinking block streams its text at index 1 and then repeats it
// at position 0. Blocks are therefore matched by message identity and content,
// in stream order. Only keys are held here, never text.
type claudeBlocks struct {
	// open lists streamed blocks no frame has confirmed yet, oldest first.
	open []claudeBlockRef
	// confirmed maps a frame position to the block it last confirmed.
	confirmed []claudeBlockRef
}

// claudeBlockRef names a recorded block by the message or frame position that
// owns it.
type claudeBlockRef struct {
	owner string
	key   string
}

// streamed notes that key received streamed text for message. A block a frame
// already confirmed is not reopened by a late delta.
func (b *claudeBlocks) streamed(message, key string) {
	for i := len(b.open) - 1; i >= 0; i-- {
		if b.open[i].key == key {
			return
		}
	}
	for _, ref := range b.confirmed {
		if ref.key == key {
			return
		}
	}
	b.open = appendBounded(b.open, claudeBlockRef{owner: message, key: key})
}

// resolve names the recorded block a complete frame's text belongs to. The
// caller reconciles the text against that block, which also reports a frame
// that contradicts what was already shown.
func (b *claudeBlocks) resolve(streams *bridge.TextStreams, message string, index int, text string) string {
	position := claudeStreamKey(message, index)
	oldest := -1
	for i, ref := range b.open {
		if ref.owner != message {
			continue
		}
		if oldest < 0 {
			oldest = i
		}
		if equal, _ := streams.Covers(ref.key, text); equal {
			return b.confirm(i, position)
		}
	}
	// A stream that stopped early is finished from its frame.
	for i, ref := range b.open {
		if ref.owner != message {
			continue
		}
		if _, extends := streams.Covers(ref.key, text); extends {
			return b.confirm(i, position)
		}
	}
	// The block this position confirmed before, delivered again or grown.
	if key := b.at(position); key != "" {
		if _, extends := streams.Covers(key, text); extends {
			return key
		}
	}
	// Streamed text that this frame contradicts.
	if oldest >= 0 {
		return b.open[oldest].key
	}
	// Text that was never streamed is its own block at this position; different
	// text there is the message's next block, not a rewrite of the last one.
	key := "frame:" + position
	if _, extends := streams.Covers(key, text); !extends {
		streams.Restart(key)
	}
	b.bind(position, key)
	return key
}

func (b *claudeBlocks) confirm(open int, position string) string {
	key := b.open[open].key
	b.open = append(b.open[:open:open], b.open[open+1:]...)
	b.bind(position, key)
	return key
}

func (b *claudeBlocks) at(position string) string {
	for i := len(b.confirmed) - 1; i >= 0; i-- {
		if b.confirmed[i].owner == position {
			return b.confirmed[i].key
		}
	}
	return ""
}

func (b *claudeBlocks) bind(position, key string) {
	for i := range b.confirmed {
		if b.confirmed[i].owner == position {
			b.confirmed = append(b.confirmed[:i:i], b.confirmed[i+1:]...)
			break
		}
	}
	b.confirmed = appendBounded(b.confirmed, claudeBlockRef{owner: position, key: key})
}

// appendBounded keeps the newest claudeBlockWindow entries.
func appendBounded(refs []claudeBlockRef, ref claudeBlockRef) []claudeBlockRef {
	refs = append(refs, ref)
	if len(refs) > claudeBlockWindow {
		refs = append([]claudeBlockRef(nil), refs[len(refs)-claudeBlockWindow:]...)
	}
	return refs
}

func parseClaude(reader io.Reader, gate *bridge.Bridge, live *bridge.Liveness) error {
	return parseClaudeWithControl(reader, gate, live, nil)
}

func parseClaudeWithControl(reader io.Reader, gate *bridge.Bridge, live *bridge.Liveness, control *claudeControl) error {
	p := &claudeParser{
		gate:                 gate,
		live:                 live,
		control:              control,
		activity:             bridge.NewActivityTracker(),
		nativeCalls:          map[string]*claudeNativeCall{},
		deniedCalls:          map[string]*deniedCall{},
		streams:              bridge.NewTextStreams(),
		thinkingStreams:      bridge.NewTextStreams(),
		thinkingStreamedKeys: map[string]bool{},
	}
	return p.parse(reader)
}

func (p *claudeParser) parse(reader io.Reader) error {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 4096), bridge.MaxCLIFrameBytes)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var event claudeEvent
		if err := json.Unmarshal(line, &event); err != nil || event.Type == "" {
			return contract.NewFailure(contract.FailureProtocol, "native CLI emitted a malformed event")
		}
		if bridge.DebugNative() {
			fmt.Fprintf(os.Stderr, "native debug: frame type=%q subtype=%q len=%d\n", event.Type, event.Subtype, len(line))
		}
		errorCode, errorMessage, errorValid := decodeClaudeError(event.Error)
		if !errorValid {
			return contract.NewFailure(contract.FailureProtocol, "native CLI emitted a malformed error field")
		}
		if p.finished {
			return contract.NewFailure(contract.FailureProtocol, "native CLI emitted data after its terminal result")
		}
		if p.initialized && event.SessionID != "" && event.SessionID != p.sessionID {
			return contract.NewFailure(contract.FailureProtocol, "native CLI changed its session identity")
		}
		switch event.Type {
		case "control_request", "control_response", "control_cancel_request":
			if p.control == nil {
				return contract.NewFailure(contract.FailureProtocol, "native CLI emitted an unexpected control frame")
			}
			if err := p.control.handle(p.gate.Context(), event, line); err != nil {
				return err
			}
			continue
		case "system":
			if err := p.handleSystem(event, errorCode); err != nil {
				return err
			}
		case "assistant":
			if err := p.handleAssistant(event, errorCode); err != nil {
				return err
			}
		case "result":
			if err := p.handleResult(event, errorCode, errorMessage); err != nil {
				return err
			}
		case "error":
			return p.handleError(event, errorCode, errorMessage)
		case "stream_event":
			if err := p.handleStreamEvent(event, line); err != nil {
				return err
			}
		case "user":
			if err := p.handleUser(event); err != nil {
				return err
			}
		case "tool_progress":
			if !p.initialized {
				return contract.NewFailure(contract.FailureProtocol, "native CLI emitted tool progress before session initialization")
			}
			// Claude CLI 2.1+ emits hook progress heartbeats (PreToolUse /
			// PostToolUse) while waiting on an interactive control_request
			// permission callback. Allow those hook names only when the host
			// control channel is active; real unapproved tools still fail closed.
			isControlHook := p.control != nil && (strings.EqualFold(event.ToolName, "PreToolUse") || strings.EqualFold(event.ToolName, "PostToolUse"))
			if !isControlHook {
				// Only accept progress notifications for an already-announced or
				// host-allowed tool call so unapproved executions still fail closed.
				if event.ToolUseID != "" {
					_, isNative := p.nativeCalls[event.ToolUseID]
					_, isDenied := p.deniedCalls[event.ToolUseID]
					if !isNative && !isDenied && !p.gate.AllowedToolName(event.ToolName) {
						return contract.NewFailure(contract.FailureProtocol, "native CLI emitted tool progress for an unapproved tool (%s)", contract.SafeToken(event.ToolName))
					}
				} else if event.ToolName != "" && !p.gate.AllowedToolName(event.ToolName) {
					return contract.NewFailure(contract.FailureProtocol, "native CLI emitted tool progress for an unapproved tool (%s)", contract.SafeToken(event.ToolName))
				}
			}
			p.live.Notice("tool_progress")
			if err := p.gate.Notice("tool_progress", "native tool execution in progress"); err != nil {
				return err
			}
		case "tool_use_summary":
			if !p.initialized {
				return contract.NewFailure(contract.FailureProtocol, "native CLI emitted tool summary before session initialization")
			}
			p.live.Notice("tool_use_summary")
			if err := p.gate.Notice("tool_use_summary", "ignored non-terminal tool summary"); err != nil {
				return err
			}
		default:
			if bytes.Contains(line, []byte(`"tool_use"`)) || bytes.Contains(line, []byte(`"tool_result"`)) || bridge.SuspiciousToolAction(line) {
				return contract.NewFailure(contract.FailureProtocol, "native CLI emitted an unknown tool action")
			}
			if err := p.gate.Notice(event.Type, "ignored unknown non-terminal notification"); err != nil {
				return err
			}
		}
	}
	if err := scanner.Err(); err != nil {
		if p.finished && errors.Is(err, os.ErrDeadlineExceeded) {
			// RunProcess bounded the post-terminal EOF wait; the terminal
			// result was already validated above.
		} else if errors.Is(err, bufio.ErrTooLong) {
			return contract.NewFailure(contract.FailureProtocol, "native CLI output frame exceeds the 16 MiB frame limit")
		} else {
			return contract.NewFailure(contract.FailureProtocol, "native CLI output could not be read")
		}
	}
	if p.control != nil {
		if err := p.control.failure(); err != nil {
			return err
		}
	}
	if !p.finished {
		return contract.NewFailure(contract.FailureProtocol, "native CLI ended without a confirmed terminal result")
	}
	return nil
}

func (p *claudeParser) controlDenied(callID string) bool {
	return p.control != nil && p.control.isDenied(callID)
}

func (p *claudeParser) handleSystem(event claudeEvent, errorCode string) error {
	if event.Subtype != "init" {
		if errorCode != "" {
			p.apiErrorCode = errorCode
		}
		p.live.Notice("system." + event.Subtype)
		return p.gate.Notice("system."+event.Subtype, "ignored non-terminal session notification")
	}
	if p.initialized || !bridge.SessionPattern.MatchString(event.SessionID) {
		return contract.NewFailure(contract.FailureProtocol, "native CLI session initialization is invalid")
	}
	p.initialized = true
	p.sessionID = event.SessionID
	for _, name := range event.Tools {
		if name == "DeferredToolPlaceholder" {
			continue
		}
		if !p.gate.AllowedToolName(name) {
			return contract.NewFailure(contract.FailureProtocol, "native CLI exposed a tool outside this step's permissions: %s", contract.SafeToken(name))
		}
	}
	if err := p.gate.ConfirmTools(event.Tools, "mcp__cocogem__"); err != nil {
		return err
	}
	if err := p.gate.RequireTools(); err != nil {
		return err
	}
	return p.gate.AcknowledgeSession("claude", p.sessionID, "scoped")
}

func (p *claudeParser) handleAssistant(event claudeEvent, errorCode string) error {
	if !p.initialized {
		return contract.NewFailure(contract.FailureProtocol, "native CLI replied before session initialization")
	}
	if event.IsAPIErrorMessage {
		// The installed CLI emits a synthetic assistant frame carrying the
		// provider error. It is not model output, must not be shown, and the
		// CLI may still retry, so it never refreshes liveness.
		if errorCode != "" {
			p.apiErrorCode = errorCode
		}
		if event.APIErrorStatus != nil {
			p.apiErrorStatus = *event.APIErrorStatus
		}
		return p.gate.Notice("assistant.api_error", "native CLI reported a provider error before a terminal result")
	}
	var message struct {
		ID      string `json:"id"`
		Content []struct {
			Type     string          `json:"type"`
			ID       string          `json:"id"`
			Name     string          `json:"name"`
			Text     string          `json:"text"`
			Thinking string          `json:"thinking"`
			Input    json.RawMessage `json:"input"`
		} `json:"content"`
	}
	if json.Unmarshal(event.Message, &message) != nil {
		return contract.NewFailure(contract.FailureProtocol, "native CLI returned an invalid assistant message")
	}
	item := message.ID
	if item == "" {
		item = event.UUID
	}
	if item == "" {
		// Without a message identity an identical frame cannot be proven to be
		// a replay, so each frame keeps its own state and legal duplicate text
		// is never dropped.
		p.anonymous++
		item = fmt.Sprintf("anonymous-%d", p.anonymous)
	} else if p.activity.Duplicate(item, event.Message) {
		return nil
	}
	for index, block := range message.Content {
		switch block.Type {
		case "tool_use":
			if err := p.handleToolUse(item, index, block.ID, block.Name, block.Input); err != nil {
				return err
			}
		case "text":
			if err := p.handleAssistantText(item, index, block.Text); err != nil {
				return err
			}
		case "thinking":
			if block.Thinking != "" {
				if err := p.handleAssistantThinking(item, index, block.Thinking); err != nil {
					return err
				}
			}
		case "redacted_thinking":
		default:
			return contract.NewFailure(contract.FailureProtocol, "native CLI emitted an unknown assistant content block")
		}
	}
	return nil
}

func (p *claudeParser) handleToolUse(item string, index int, callID, name string, input json.RawMessage) error {
	p.gate.NoteTool()
	if !p.gate.AllowedToolName(name) {
		// The CLI is the enforced boundary. A tool missing from its inventory
		// is rejected by the CLI with a fixed result; hold a bounded pending
		// denial instead of trusting the model or replaying the call. Input is
		// never retained or emitted.
		safeName := contract.SafeToken(name)
		if safeName == "unconfirmed" || callID == "" || len(callID) > 200 {
			return contract.NewFailure(contract.FailureProtocol, "native CLI requested an unapproved native tool without a safe identity (%s)", safeName)
		}
		if _, exists := p.nativeCalls[callID]; exists {
			return contract.NewFailure(contract.FailureProtocol, "native CLI reused a native tool-call identity")
		}
		if _, exists := p.deniedCalls[callID]; exists {
			return contract.NewFailure(contract.FailureProtocol, "native CLI reused a denied tool-call identity")
		}
		if p.deniedCount >= maxClaudeDeniedCalls {
			return contract.NewFailure(contract.FailureProtocol, "native CLI requested more than %d denied tools", maxClaudeDeniedCalls)
		}
		p.deniedCount++
		p.deniedCalls[callID] = &deniedCall{name: name}
		return nil
	}
	native := p.gate.NativeAllowed(name)
	if native && callID == "" {
		return contract.NewFailure(contract.FailureProtocol, "native CLI requested a native tool without a call identity")
	}
	if callID == "" {
		callID = fmt.Sprintf("%s#%d", name, index)
	}
	if _, exists := p.deniedCalls[callID]; exists {
		return contract.NewFailure(contract.FailureProtocol, "native CLI reused a denied tool-call identity")
	}
	if native {
		if _, exists := p.nativeCalls[callID]; exists {
			return contract.NewFailure(contract.FailureProtocol, "native CLI reused a native tool-call identity")
		}
		observed := append(json.RawMessage{}, input...)
		if len(observed) == 0 {
			observed = json.RawMessage("{}")
		}
		p.nativeCalls[callID] = &claudeNativeCall{name: name, input: observed}
		if p.activity.NewTool(item, callID) {
			p.live.Valid("tool_call")
			if err := p.gate.Emit("tool_started", map[string]any{"tool_call_id": "cli:" + callID, "name": name, "input": observed, "origin": "native"}); err != nil {
				return err
			}
		}
	} else if p.activity.NewTool(item, callID) {
		p.live.Valid("tool_call")
	}
	return nil
}

func (p *claudeParser) emitStreamThinking(key, text string) error {
	if text == "" {
		return nil
	}
	if strings.TrimSpace(text) != "" {
		p.live.Valid("reasoning")
		if err := p.gate.Activity(bridge.ActivityReasoning); err != nil {
			return err
		}
	} else if !p.thinkingStreamedKeys[key] {
		return nil
	}
	delta, err := p.thinkingStreams.Delta(key, text)
	if err != nil {
		return err
	}
	if !p.thinkingStreamedKeys[key] {
		p.thinkingStreamedKeys[key] = true
		p.openThinkingBlocks = append(p.openThinkingBlocks, key)
	}
	if delta == "" {
		return nil
	}
	return p.gate.Emit("thinking", map[string]any{"block_id": key, "text": delta})
}

func (p *claudeParser) handleAssistantThinking(item string, index int, thinking string) error {
	if thinking == "" {
		return nil
	}
	// Match against any open streamed thinking block whose prefix covers this
	// complete block, even when message_start omitted message.id.
	for i, key := range p.openThinkingBlocks {
		if _, extends := p.thinkingStreams.Covers(key, thinking); extends {
			p.openThinkingBlocks = append(p.openThinkingBlocks[:i:i], p.openThinkingBlocks[i+1:]...)
			suffix, _, err := p.thinkingStreams.Authoritative(key, thinking)
			if err != nil || suffix == "" {
				return nil
			}
			if strings.TrimSpace(suffix) != "" {
				p.live.Valid("reasoning")
				if err := p.gate.Activity(bridge.ActivityReasoning); err != nil {
					return err
				}
			}
			return p.gate.Emit("thinking", map[string]any{"block_id": key, "text": suffix})
		}
	}
	key := fmt.Sprintf("frame:%s#%d", item, index)
	delta, _, err := p.thinkingStreams.Authoritative(key, thinking)
	if err != nil || delta == "" {
		return nil
	}
	if strings.TrimSpace(delta) != "" {
		p.live.Valid("reasoning")
		if err := p.gate.Activity(bridge.ActivityReasoning); err != nil {
			return err
		}
	}
	return p.gate.Emit("thinking", map[string]any{"block_id": key, "text": delta})
}

func (p *claudeParser) handleAssistantText(item string, index int, text string) error {
	if text == "" {
		return nil
	}
	key := p.blocks.resolve(p.streams, item, index, text)
	suffix, streamed, err := p.streams.Authoritative(key, text)
	if err != nil {
		return contract.NewFailure(contract.FailureProtocol, "native CLI complete assistant frame conflicted with streamed text: %v", err)
	}
	if streamed {
		if suffix == "" {
			return nil
		}
		if strings.TrimSpace(suffix) != "" {
			p.live.Valid("text")
		}
		return p.gate.Emit("text", map[string]any{"text": suffix, "activity": strings.TrimSpace(suffix) != ""})
	}
	if !p.activity.NewBlockText(item, index, text) {
		return nil
	}
	if strings.TrimSpace(text) == "" {
		// Whitespace is formatting, not progress; keep it exactly so block
		// separators are not lost.
		return p.gate.Emit("text", map[string]any{"text": text, "activity": false})
	}
	p.live.Valid("text")
	return p.gate.Emit("text", map[string]any{"text": text + "\n", "activity": true})
}

func claudeReportedCost(event claudeEvent) (*float64, error) {
	var (
		sum float64
		any bool
	)
	for _, entry := range event.ModelUsageSinceLastResult {
		if entry.CostUSD == nil {
			continue
		}
		if !bridge.ValidCost(entry.CostUSD) {
			return nil, contract.NewFailure(contract.FailureProtocol, "native CLI returned invalid token usage")
		}
		sum += *entry.CostUSD
		any = true
	}
	if any {
		if !bridge.ValidCost(&sum) {
			return nil, contract.NewFailure(contract.FailureProtocol, "native CLI returned invalid token usage")
		}
		return &sum, nil
	}
	return event.TotalCostUSD, nil
}

func (p *claudeParser) handleResult(event claudeEvent, errorCode, errorMessage string) error {
	usage := event.Usage
	cost, err := claudeReportedCost(event)
	if err != nil {
		return err
	}
	usage.ReportedCostUSD = cost
	if err := p.gate.RecordUsage(usage); err != nil {
		return err
	}
	if p.control != nil {
		// A successful result still leaves a bidirectional CLI waiting for stdin
		// EOF. Close the control stream now; trailing frames are still validated
		// below because the parser keeps reading until the process closes stdout.
		p.control.close()
	}
	terminalReason := event.TerminalReason
	if terminalReason == "" && p.apiErrorCode != "" && (event.IsError || event.Subtype != "success") {
		terminalReason = p.apiErrorCode
	}
	if kind := contract.TerminalFailureKind(terminalReason); kind != "" {
		// A broad structured code such as invalid_request may be refined by an
		// explicit overflow detail; specific codes stay authoritative.
		if kind == contract.FailureProtocol && contract.ExplicitOverflowDetail(event.Result+" "+strings.Join(event.Errors, " ")) {
			kind = contract.FailureContextOverflow
		}
		return contract.ConfirmedFailure(kind, "native CLI ended with terminal reason %s", contract.SafeToken(terminalReason))
	}
	if !p.initialized || event.IsError || event.Subtype != "success" {
		detail := event.Result + " " + strings.Join(event.Errors, " ")
		if errorMessage != "" {
			detail += " " + errorMessage
		}
		// The CLI ends such a turn with terminal_reason=api_error for every
		// provider failure, so the cause is in the HTTP status and the error
		// category it reported next to the result.
		status := p.apiErrorStatus
		if event.APIErrorStatus != nil {
			status = *event.APIErrorStatus
		}
		return contract.ClassifiedEndpointFailure(terminalReason, event.Subtype, status, p.apiErrorCode, detail)
	}
	if err := p.gate.RequireTools(); err != nil {
		return err
	}
	for id, call := range p.nativeCalls {
		if !call.resultSeen && !p.controlDenied(id) {
			return contract.NewFailure(contract.FailureProtocol, "native CLI ended with an unresolved native tool call %s", contract.SafeToken(id))
		}
	}
	for id, call := range p.deniedCalls {
		if !call.resolved {
			return contract.NewFailure(contract.FailureProtocol, "native CLI ended without the fixed denial result for tool %s (call %s)", contract.SafeToken(call.name), contract.SafeToken(id))
		}
	}
	p.finished = true
	p.gate.MarkTerminal()
	return nil
}

func (p *claudeParser) handleError(event claudeEvent, errorCode, errorMessage string) error {
	usage := event.Usage
	cost, err := claudeReportedCost(event)
	if err != nil {
		return err
	}
	usage.ReportedCostUSD = cost
	if err := p.gate.RecordUsage(usage); err != nil {
		return err
	}
	detail := event.Result
	if errorMessage != "" {
		detail += " " + errorMessage
	}
	if len(event.Errors) != 0 {
		detail += " " + strings.Join(event.Errors, " ")
	}
	return contract.ClassifiedNativeFailure(errorCode, "reported_error", detail)
}

func (p *claudeParser) handleStreamEvent(event claudeEvent, line []byte) error {
	if !p.initialized {
		return contract.NewFailure(contract.FailureProtocol, "native CLI replied before session initialization")
	}
	streamEvent, ok := parseClaudeStream(event.Stream)
	if !ok {
		return contract.NewFailure(contract.FailureProtocol, "native CLI emitted an invalid stream event")
	}
	switch streamEvent.kind {
	case "message_start":
		p.streamMessageSeq++
		p.openThinkingBlocks = nil
		if streamEvent.messageID != "" {
			p.streamMessageID = streamEvent.messageID
		} else {
			p.streamMessageID = ""
		}
		return nil
	case "message_stop":
		p.streamMessageID = ""
		p.openThinkingBlocks = nil
		return nil
	}
	key := claudeStreamKey(p.streamMessageID, streamEvent.index)
	thinkingKey := key
	if p.streamMessageID == "" {
		thinkingKey = fmt.Sprintf("anon-stream-%d#%d", p.streamMessageSeq, streamEvent.index)
	}
	switch streamEvent.kind {
	case "block_start":
		switch streamEvent.blockType {
		case "", "text", "thinking", "redacted_thinking":
		default:
			// Any other block is a tool request in the making.
			p.gate.NoteTool()
		}
		p.streams.SetBlockType(key, streamEvent.blockType)
		if streamEvent.blockType == "text" && streamEvent.text != "" {
			p.blocks.streamed(p.streamMessageID, key)
			return emitClaudeDelta(streamEvent.text, key, p.streams, p.live, p.gate)
		}
		if streamEvent.blockType == "thinking" && streamEvent.text != "" {
			return p.emitStreamThinking(thinkingKey, streamEvent.text)
		}
	case "text_delta":
		if p.streams.BlockType(key) == "thinking" {
			return nil
		}
		if p.activity.DuplicateFrame(event.UUID, line) {
			return nil
		}
		if streamEvent.text != "" {
			p.blocks.streamed(p.streamMessageID, key)
		}
		return emitClaudeDelta(streamEvent.text, key, p.streams, p.live, p.gate)
	case "thinking_delta":
		if p.activity.DuplicateFrame(event.UUID, line) || streamEvent.text == "" {
			return nil
		}
		return p.emitStreamThinking(thinkingKey, streamEvent.text)
	}
	return nil
}

func (p *claudeParser) handleUser(event claudeEvent) error {
	if bridge.DebugNative() {
		fmt.Fprintf(os.Stderr, "native debug: user frame=%s\n", truncateDebug(event.Message))
	}
	if !p.initialized {
		return contract.NewFailure(contract.FailureProtocol, "native CLI returned a tool result before session initialization")
	}
	var message struct {
		Content []struct {
			Type      string          `json:"type"`
			ToolUseID string          `json:"tool_use_id"`
			Content   json.RawMessage `json:"content"`
			IsError   bool            `json:"is_error"`
			Text      string          `json:"text"`
		} `json:"content"`
	}
	if json.Unmarshal(event.Message, &message) != nil {
		return contract.NewFailure(contract.FailureProtocol, "native CLI returned an invalid tool-result message")
	}
	// The CLI's own file range metadata is the only completeness fact the host
	// may preserve; a single result makes attribution exact.
	var fileMetadata json.RawMessage
	if len(event.ToolUseResult) != 0 {
		var result struct {
			File json.RawMessage `json:"file"`
		}
		if json.Unmarshal(event.ToolUseResult, &result) == nil && len(result.File) != 0 && result.File[0] == '{' {
			fileMetadata = append(json.RawMessage{}, result.File...)
		}
	}
	nativeResults := 0
	for _, block := range message.Content {
		if _, ok := p.nativeCalls[block.ToolUseID]; ok && block.Type == "tool_result" {
			nativeResults++
		}
	}
	for _, block := range message.Content {
		switch block.Type {
		case "tool_result":
			p.gate.NoteTool()
			if err := p.handleToolResult(block.ToolUseID, block.Content, block.IsError, fileMetadata, nativeResults); err != nil {
				return err
			}
		case "text":
			// Legacy text echoes carry no tool action.
		default:
			return contract.NewFailure(contract.FailureProtocol, "native CLI emitted an unknown tool-result content block")
		}
	}
	return nil
}

func (p *claudeParser) handleToolResult(
	callID string,
	raw json.RawMessage,
	isError bool,
	fileMetadata json.RawMessage,
	nativeResults int,
) error {
	if call, denied := p.deniedCalls[callID]; denied {
		if call.resolved {
			return contract.NewFailure(contract.FailureProtocol, "native CLI replayed a denied tool result")
		}
		if !isError {
			return contract.NewFailure(contract.FailureProtocol, "native CLI reported success for a tool it never offered (%s)", contract.SafeToken(call.name))
		}
		text, unsupported := bridge.NativeResultText(raw)
		if unsupported || !claudeToolDenial(text, call.name) {
			return contract.NewFailure(contract.FailureProtocol, "native CLI denied tool %s with an unrecognized result; the host cannot prove it did not execute", contract.SafeToken(call.name))
		}
		call.resolved = true
		return p.gate.Emit("tool_finished", map[string]any{
			"tool_call_id": "cli:" + callID,
			"name":         contract.SafeToken(call.name),
			"status":       "error",
			"output":       claudeDenialEventText + contract.SafeToken(call.name),
			"denied":       true,
			"origin":       "native",
		})
	}
	call, ok := p.nativeCalls[callID]
	if !ok {
		// Host MCP results are owned and recorded by the bridge.
		return nil
	}
	if p.controlDenied(callID) {
		// The denial event was already emitted before the CLI produced its
		// synthetic error result; do not report the same call twice.
		call.resultSeen = true
		return nil
	}
	text, unsupported := bridge.NativeResultText(raw)
	status := "ok"
	if isError || unsupported {
		status = "error"
	}
	if unsupported {
		text = "native tool returned unsupported non-text content"
	}
	truncated := false
	if len(text) > bridge.NativeObservationLimit {
		text, truncated = bridge.TrimUTF8(text, bridge.NativeObservationLimit)
	}
	digest := sha256.Sum256([]byte(status + "\x00" + text))
	if call.resultSeen {
		if call.resultDigest != digest {
			return contract.NewFailure(contract.FailureProtocol, "native CLI changed a completed native tool result")
		}
		return nil
	}
	call.resultSeen, call.resultDigest = true, digest
	data := map[string]any{"tool_call_id": "cli:" + callID, "name": call.name, "input": call.input, "status": status, "output": text, "truncated": truncated, "origin": "native"}
	if fileMetadata != nil && nativeResults == 1 {
		data["file"] = fileMetadata
	}
	return p.gate.Emit("tool_finished", data)
}

func claudeStreamKey(messageID string, index int) string {
	return fmt.Sprintf("%s#%d", messageID, index)
}
