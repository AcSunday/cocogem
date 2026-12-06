package agy

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/AcSunday/cocogem/internal/adapter/bridge"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"io"
	"os"
	"strings"
)

type agyUsage struct {
	InputTokens     *int `json:"input_tokens"`
	OutputTokens    *int `json:"output_tokens"`
	ThinkingTokens  *int `json:"thinking_tokens"`
	CacheReadTokens *int `json:"cache_read_tokens"`
	TotalTokens     *int `json:"total_tokens"`
}

func (u agyUsage) toTokenUsage() bridge.TokenUsage {
	return bridge.TokenUsage{
		Input:              u.InputTokens,
		Output:             u.OutputTokens,
		CacheReadAlt:       u.CacheReadTokens,
		InputIncludesCache: false,
	}
}

type agyEvent struct {
	Event          string `json:"event"`
	ConversationID string `json:"conversation_id"`
	Init           struct {
		ConversationID string `json:"conversation_id"`
		Model          string `json:"model"`
	} `json:"init"`
	StepUpdate *struct {
		StepIndex     int       `json:"step_index"`
		State         string    `json:"state"`
		StepType      string    `json:"step_type"`
		ToolName      string    `json:"tool_name"`
		TextDelta     string    `json:"text_delta"`
		ThinkingDelta string    `json:"thinking_delta"`
		Thought       string    `json:"thought"`
		Usage         *agyUsage `json:"usage"`
		ToolInfo      *struct {
			Name       string          `json:"name"`
			Parameters json.RawMessage `json:"parameters"`
			Output     string          `json:"output"`
			Error      *struct {
				Type    string `json:"type"`
				Message string `json:"message"`
			} `json:"error"`
		} `json:"tool_info"`
	} `json:"step_update"`
	Result *struct {
		ConversationID string    `json:"conversation_id"`
		Status         string    `json:"status"`
		Response       string    `json:"response"`
		Error          string    `json:"error"`
		Usage          *agyUsage `json:"usage"`
	} `json:"result"`
}

type agyTrackedTool struct {
	id       string
	name     string
	input    json.RawMessage
	started  bool
	finished bool
	isHost   bool
}

func isAgyHostMCPCall(name string, params json.RawMessage) bool {
	if name != "call_mcp_tool" {
		return false
	}
	var args struct {
		ServerName string `json:"ServerName"`
	}
	return json.Unmarshal(params, &args) == nil && args.ServerName == "cocogem"
}

func parseAgy(reader io.Reader, gate *bridge.Bridge, live *bridge.Liveness) error {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 4096), bridge.MaxCLIFrameBytes)
	activity := bridge.NewActivityTracker()
	initialized := false
	finished := false
	sessionID := ""
	textStreamed := false
	toolsByStep := map[int]*agyTrackedTool{}

	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var event agyEvent
		if err := json.Unmarshal(line, &event); err != nil || event.Event == "" {
			return contract.NewFailure(contract.FailureProtocol, "native CLI emitted a malformed event")
		}
		if bridge.DebugNative() {
			fmt.Fprintf(os.Stderr, "native debug: agy event=%q len=%d\n", event.Event, len(line))
		}
		if finished {
			return contract.NewFailure(contract.FailureProtocol, "native CLI emitted data after its terminal result")
		}
		switch event.Event {
		case "init":
			id := strings.TrimSpace(event.ConversationID)
			if id == "" {
				id = strings.TrimSpace(event.Init.ConversationID)
			}
			if initialized || !bridge.SessionPattern.MatchString(id) {
				return contract.NewFailure(contract.FailureProtocol, "native CLI session initialization is invalid")
			}
			initialized = true
			sessionID = id
			live.Valid("init")
			if err := gate.AcknowledgeSession("agy", sessionID, "scoped"); err != nil {
				return err
			}

		case "step_update":
			if !initialized {
				return contract.NewFailure(contract.FailureProtocol, "native CLI replied before session initialization")
			}
			if event.StepUpdate == nil {
				continue
			}
			su := event.StepUpdate
			if su.Usage != nil {
				if err := gate.RecordUsage(su.Usage.toTokenUsage()); err != nil {
					return err
				}
			}
			switch su.StepType {
			case "agent_response":
				if thought := firstNonEmpty(su.ThinkingDelta, su.Thought); thought != "" {
					if strings.TrimSpace(thought) != "" {
						live.Valid("thinking")
						_ = gate.Activity(bridge.ActivityReasoning)
					}
					if err := gate.Emit("thinking", map[string]any{"block_id": fmt.Sprintf("agy:%d", su.StepIndex), "text": thought}); err != nil {
						return err
					}
				}
				if su.TextDelta != "" {
					textStreamed = true
					if strings.TrimSpace(su.TextDelta) != "" {
						live.Valid("text")
						_ = gate.Activity(bridge.ActivityTextDelta)
					}
					if err := gate.Emit("text", map[string]any{"text": su.TextDelta, "activity": strings.TrimSpace(su.TextDelta) != ""}); err != nil {
						return err
					}
				} else if su.State == "ACTIVE" {
					live.Valid("step_update")
				}

			case "planner_response", "thinking":
				live.Valid("thinking")
				_ = gate.Activity(bridge.ActivityReasoning)
				if thought := firstNonEmpty(su.ThinkingDelta, su.Thought, su.TextDelta); thought != "" {
					if err := gate.Emit("thinking", map[string]any{"block_id": fmt.Sprintf("agy:%d", su.StepIndex), "text": thought}); err != nil {
						return err
					}
				}

			case "tool":
				gate.NoteTool()
				live.Valid("tool")
				name := strings.TrimSpace(su.ToolName)
				var params json.RawMessage
				output := ""
				var toolErrMsg string
				if su.ToolInfo != nil {
					if name == "" {
						name = strings.TrimSpace(su.ToolInfo.Name)
					}
					params = su.ToolInfo.Parameters
					output = su.ToolInfo.Output
					if su.ToolInfo.Error != nil {
						toolErrMsg = strings.TrimSpace(su.ToolInfo.Error.Message)
					}
				}
				tracked := toolsByStep[su.StepIndex]
				if tracked == nil {
					tracked = &agyTrackedTool{
						id:   bridge.NativeToolID("agy", fmt.Sprintf("step-%d", su.StepIndex)),
						name: name,
					}
					toolsByStep[su.StepIndex] = tracked
				} else if tracked.name == "" && name != "" {
					tracked.name = name
				}
				if len(params) > 0 {
					tracked.input = append(json.RawMessage{}, params...)
				}
				if isAgyHostMCPCall(tracked.name, tracked.input) {
					tracked.isHost = true
				}
				if tracked.isHost {
					// Host cocogem MCP calls are already emitted by bridge.go.
					if activity.NewTool(fmt.Sprintf("%d", su.StepIndex), tracked.id) {
						live.Valid("tool_call")
					}
					continue
				}
				if tracked.name == "call_mcp_tool" && len(tracked.input) == 0 && su.State != "DONE" && su.State != "ERROR" {
					// Wait for call_mcp_tool parameters before deciding whether it
					// targets the host cocogem MCP server or an external server.
					continue
				}
				if !tracked.started && tracked.name != "" {
					tracked.started = true
					observedInput := tracked.input
					if len(observedInput) == 0 {
						observedInput = json.RawMessage("{}")
					}
					tracked.input = observedInput
					if err := gate.Emit("tool_started", map[string]any{
						"tool_call_id": tracked.id,
						"name":         contract.SafeToken(tracked.name),
						"input":        tracked.input,
						"origin":       "native",
					}); err != nil {
						return err
					}
				}
				if !tracked.finished && (su.State == "DONE" || su.State == "ERROR") {
					tracked.finished = true
					status := "ok"
					if su.State == "ERROR" || toolErrMsg != "" {
						status = "error"
					}
					if output == "" && toolErrMsg != "" {
						output = toolErrMsg
					}
					truncated := false
					if len(output) > bridge.NativeObservationLimit {
						output, truncated = bridge.TrimUTF8(output, bridge.NativeObservationLimit)
					}
					if err := gate.Emit("tool_finished", map[string]any{
						"tool_call_id": tracked.id,
						"name":         contract.SafeToken(tracked.name),
						"input":        tracked.input,
						"status":       status,
						"output":       output,
						"truncated":    truncated,
						"origin":       "native",
					}); err != nil {
						return err
					}
				}

			default:
				if su.State == "ACTIVE" || su.State == "DONE" {
					live.Valid("step_update")
				}
			}

		case "result":
			if event.Result == nil {
				return contract.NewFailure(contract.FailureProtocol, "native CLI emitted an empty result frame")
			}
			res := event.Result
			id := strings.TrimSpace(res.ConversationID)
			if id == "" {
				id = strings.TrimSpace(event.ConversationID)
			}
			if !initialized {
				if !bridge.SessionPattern.MatchString(id) {
					return contract.NewFailure(contract.FailureProtocol, "native CLI ended without session initialization")
				}
				initialized = true
				sessionID = id
				if err := gate.AcknowledgeSession("agy", sessionID, "scoped"); err != nil {
					return err
				}
			} else if id != "" && id != sessionID {
				return contract.NewFailure(contract.FailureProtocol, "native CLI changed its session identity")
			}
			if res.Usage != nil {
				if err := gate.RecordUsage(res.Usage.toTokenUsage()); err != nil {
					return err
				}
			}
			status := strings.ToUpper(strings.TrimSpace(res.Status))
			if status != "SUCCESS" || strings.TrimSpace(res.Error) != "" {
				finished = true
				detail := strings.TrimSpace(res.Error)
				if detail == "" {
					detail = strings.TrimSpace(res.Response)
				}
				return contract.ClassifiedNativeFailure("", status, detail)
			}
			if !textStreamed && res.Response != "" {
				if strings.TrimSpace(res.Response) != "" {
					live.Valid("text")
				}
				if err := gate.Emit("text", map[string]any{"text": res.Response, "activity": strings.TrimSpace(res.Response) != ""}); err != nil {
					return err
				}
			}
			if err := gate.RequireTools(); err != nil {
				return err
			}
			finished = true

		default:
			if err := gate.Notice("agy."+contract.SafeToken(event.Event), "ignored unknown Antigravity stream event"); err != nil {
				return err
			}
		}
	}
	if err := scanner.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return contract.NewFailure(contract.FailureProtocol, "native CLI output frame exceeds the 16 MiB frame limit")
		}
		return contract.NewFailure(contract.FailureProtocol, "native CLI output could not be read")
	}
	if !finished {
		return contract.NewFailure(contract.FailureProtocol, "native CLI ended without a confirmed terminal result")
	}
	return nil
}

func agyStartupFailure(streamErr error, stderr string, outputBytes int64) error {
	var failure *contract.Failure
	if outputBytes != 0 || !errors.As(streamErr, &failure) || failure.Kind != contract.FailureProtocol || failure.Reason != "native CLI ended without a confirmed terminal result" {
		return streamErr
	}
	if idx := strings.LastIndex(stderr, "AGY_ERROR:"); idx >= 0 {
		raw := strings.TrimSpace(stderr[idx+len("AGY_ERROR:"):])
		if lineEnd := strings.IndexByte(raw, '\n'); lineEnd >= 0 {
			raw = raw[:lineEnd]
		}
		var payload struct {
			Status    string `json:"status"`
			Message   string `json:"message"`
			ErrorCode int    `json:"error_code"`
		}
		if json.Unmarshal([]byte(raw), &payload) == nil && (payload.Status != "" || payload.ErrorCode != 0 || payload.Message != "") {
			return contract.ClassifiedEndpointFailure("", payload.Status, payload.ErrorCode, payload.Status, payload.Message)
		}
	}
	lower := strings.ToLower(stderr)
	if strings.Contains(lower, "unauthenticated") || strings.Contains(lower, "login") || strings.Contains(lower, "api key") {
		return contract.NewFailure(contract.FailureAuthentication, "Antigravity CLI could not authenticate with the configured credentials")
	}
	return streamErr
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
