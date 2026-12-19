package pi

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
	"path/filepath"
	"strings"
)

// piAgentDir is the user configuration directory Pi itself reads. A scoped
// copy is written per attempt so user MCP servers, extensions and context
// files never enter the invocation.
func piAgentDir() string {
	if dir := os.Getenv("PI_CODING_AGENT_DIR"); dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".pi", "agent")
}

// readPiFile keeps a bounded snapshot of one user configuration file.
func readPiFile(path string) ([]byte, error) {
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read Pi %s", filepath.Base(path))
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 1024*1024+1))
	if err != nil || len(data) > 1024*1024 || !json.Valid(data) {
		return nil, fmt.Errorf("Pi %s must be valid JSON within 1 MiB", filepath.Base(path))
	}
	return data, nil
}

// piSettingsForScope removes user resources from the copied settings. Provider,
// model, proxy, retry and thinking defaults stay because they define the
// existing connection; packages, extensions, skills, prompts and themes would
// load external code or content and are disabled for a scoped step.
func piSettingsForScope(raw []byte) []byte {
	if len(raw) == 0 {
		return []byte("{}")
	}
	var settings map[string]any
	if json.Unmarshal(raw, &settings) != nil {
		return raw
	}
	for _, key := range []string{"packages", "extensions", "skills", "prompts", "themes", "defaultProjectTrust", "sessionDir", "shellCommandPrefix", "shellPath"} {
		delete(settings, key)
	}
	encoded, err := json.Marshal(settings)
	if err != nil {
		return raw
	}
	return encoded
}

func piProbeModels(probeURL string) []byte {
	encoded, _ := json.Marshal(map[string]any{"providers": map[string]any{"cocogem-probe": map[string]any{
		"name": "Cocogem probe", "baseUrl": probeURL + "/v1", "api": "openai-completions", "apiKey": "cocogem-probe-token",
		"models": []any{map[string]any{"id": "cocogem-probe", "name": "Cocogem probe", "reasoning": false, "input": []string{"text"}, "contextWindow": 128000, "maxTokens": 64}},
	}}})
	return encoded
}

const piProbeSettings = `{"defaultProvider":"cocogem-probe","defaultModel":"cocogem-probe","defaultThinkingLevel":"off"}`

func piSessionArgs(request contract.Request) ([]string, error) {
	if !bridge.ManagedNativeSession(request) {
		return []string{"--no-session"}, nil
	}
	root := bridge.NativeStateRoot("pi")
	if root == "" {
		return nil, errors.New("cannot locate native Pi session storage")
	}
	if request.SessionMode == "resume" && !bridge.SessionPattern.MatchString(request.SessionID) {
		return nil, errors.New("Pi resume requires an exact session ID")
	}
	dir := filepath.Join(root, "sessions")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, errors.New("cannot open native Pi session storage")
	}
	args := []string{"--session-dir", dir}
	if request.SessionMode == "resume" {
		args = append(args, "--session", request.SessionID)
	}
	return args, nil
}

// preparePi writes the scoped agent directory and returns the Pi invocation.
// The bridge is the model's only tool source; Pi's own read/bash/edit/write
// tools stay disabled because they have no deny-rule equivalent that would
// honor the bounded workspace root.
func preparePi(request contract.Request, workdir string, gate *bridge.Bridge, probeURL string, launch *Plan) ([]string, map[string]string, error) {
	var plan Plan
	switch {
	case probeURL != "":
		plan = Plan{Auth: []byte("{}"), Models: piProbeModels(probeURL), Settings: []byte(piProbeSettings)}
	case launch != nil:
		plan = *launch
	default:
		return nil, nil, errors.New("Pi connection was not resolved before launch")
	}
	dir, err := writePiConfig(workdir, plan)
	if err != nil {
		return nil, nil, err
	}
	// Direct exposure declares exactly the host MCP tools to the model. The
	// default codemode exposure would hide them behind an extension script.
	if err := writePiMCP(dir, gate); err != nil {
		return nil, nil, err
	}
	names := make([]string, 0, len(request.Tools))
	for _, tool := range request.Tools {
		names = append(names, "mcp__cocogem__"+tool.Name)
	}
	// --no-extensions disables user and project extensions; explicit
	// -e builtin:mcp keeps the built-in MCP client enabled.
	sessionArgs, err := piSessionArgs(request)
	if err != nil {
		return nil, nil, err
	}
	args := append([]string{"--mode", "json", "--print"}, sessionArgs...)
	args = append(args, "--no-skills", "--no-prompt-templates", "--no-themes", "--no-context-files", "--no-approve", "--no-extensions", "-e", "builtin:mcp")
	if gate.TrustedNative() && !request.ReadOnly {
		names = append(names, "read", "bash", "edit", "write", "grep", "find", "ls")
	} else {
		args = append(args, "--no-builtin-tools")
	}
	if plan.Model != "" {
		args = append(args, "--model", plan.Model)
		if plan.Thinking != "" {
			args = append(args, "--thinking", plan.Thinking)
		}
	}
	args = append(args, piAppendSystemArgs(request.System)...)
	if len(names) == 0 {
		args = append(args, "--no-tools")
	} else {
		args = append(args, "--tools", strings.Join(names, ","))
	}
	return args, piScopedEnv(dir), nil
}

// piAppendSystemArgs routes static Layer-1 system instructions through Pi's
// native --append-system-prompt flag. Pi treats an argument matching an
// existing file path as a file to read, so any colliding single-line string is
// prefixed with a newline to force inline text interpretation.
func piAppendSystemArgs(system string) []string {
	trimmed := strings.TrimSpace(system)
	if trimmed == "" {
		return nil
	}
	if !strings.Contains(trimmed, "\n") {
		if _, err := os.Stat(trimmed); err == nil {
			trimmed = "\n" + trimmed
		}
	}
	return []string{"--append-system-prompt", trimmed}
}

func writePiMCP(dir string, gate *bridge.Bridge) error {
	server := map[string]any{"type": "http", "url": gate.URL(), "headers": map[string]string{"Authorization": "Bearer " + gate.Token()}, "exposure": "direct"}
	encoded, err := json.Marshal(map[string]any{"mcpServers": map[string]any{"cocogem": server}})
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "mcp.json"), encoded, 0600); err != nil {
		return errors.New("write scoped Pi MCP configuration")
	}
	return nil
}

type piUsage struct {
	Input      *int `json:"input"`
	Output     *int `json:"output"`
	CacheRead  *int `json:"cacheRead"`
	CacheWrite *int `json:"cacheWrite"`
	Cost       *struct {
		Total *float64 `json:"total"`
	} `json:"cost"`
}

// Pi reports cumulative usage per assistant response, not per invocation.
type piUsageTotals struct {
	input, output                     int
	cacheRead, cacheWrite             int
	costUSD                           float64
	currentInput, currentOutput       int
	currentCacheRead, currentCacheWrt int
	currentCostUSD                    float64
	inputKnown, outputKnown           bool
	currentCostKnown, anyCostKnown    bool
	previousKnown                     bool
}

func (u *piUsageTotals) next() {
	u.input += u.currentInput
	u.output += u.currentOutput
	u.cacheRead += u.currentCacheRead
	u.cacheWrite += u.currentCacheWrt
	if u.currentCostKnown {
		u.costUSD += u.currentCostUSD
		u.anyCostKnown = true
	}
	u.previousKnown = u.previousKnown && u.inputKnown && u.outputKnown
	u.currentInput, u.currentOutput = 0, 0
	u.currentCacheRead, u.currentCacheWrt = 0, 0
	u.currentCostUSD, u.currentCostKnown = 0, false
	u.inputKnown, u.outputKnown = false, false
}

func (u *piUsageTotals) record(gate *bridge.Bridge, usage piUsage) error {
	maxInt := int(^uint(0) >> 1)
	if usage.Input != nil {
		if *usage.Input < 0 || *usage.Input > maxInt-u.input {
			return contract.NewFailure(contract.FailureProtocol, "native CLI returned invalid token usage")
		}
		u.currentInput, u.inputKnown = *usage.Input, true
	}
	if usage.Output != nil {
		if *usage.Output < 0 || *usage.Output > maxInt-u.output {
			return contract.NewFailure(contract.FailureProtocol, "native CLI returned invalid token usage")
		}
		u.currentOutput, u.outputKnown = *usage.Output, true
	}
	if usage.CacheRead != nil {
		if *usage.CacheRead < 0 || *usage.CacheRead > maxInt-u.cacheRead {
			return contract.NewFailure(contract.FailureProtocol, "native CLI returned invalid token usage")
		}
		u.currentCacheRead = *usage.CacheRead
	}
	if usage.CacheWrite != nil {
		if *usage.CacheWrite < 0 || *usage.CacheWrite > maxInt-u.cacheWrite {
			return contract.NewFailure(contract.FailureProtocol, "native CLI returned invalid token usage")
		}
		u.currentCacheWrt = *usage.CacheWrite
	}
	if usage.Cost != nil && usage.Cost.Total != nil {
		if !bridge.ValidCost(usage.Cost.Total) {
			return contract.NewFailure(contract.FailureProtocol, "native CLI returned invalid token usage")
		}
		u.currentCostUSD, u.currentCostKnown = *usage.Cost.Total, true
	}
	gate.SetCumulativeUsage(
		u.input+u.currentInput,
		u.output+u.currentOutput,
		u.cacheRead+u.currentCacheRead,
		u.cacheWrite+u.currentCacheWrt,
		u.costUSD+u.currentCostUSD,
		u.anyCostKnown || u.currentCostKnown,
		u.previousKnown && u.inputKnown && u.outputKnown,
	)
	return nil
}

// parsePi reads Pi's JSONL session events. A run can retry internally; only
// agent_settled, or an explicit retry failure, is terminal. Pi exits 0 after a
// fully failed retry loop, so the exit status alone proves nothing.
func parsePi(reader io.Reader, gate *bridge.Bridge, live *bridge.Liveness) error {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 4096), bridge.MaxCLIFrameBytes)
	initialized, finished := false, false
	sessionID := ""
	messageSeq := 0
	usage := piUsageTotals{previousKnown: true}
	sawAssistant, lastStop, lastError := false, "", ""
	activity := bridge.NewActivityTracker()
	streams := bridge.NewTextStreams()
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var event struct {
			Type                  string          `json:"type"`
			ID                    string          `json:"id"`
			Message               json.RawMessage `json:"message"`
			AssistantMessageEvent json.RawMessage `json:"assistantMessageEvent"`
			Usage                 piUsage         `json:"usage"`
			Aborted               bool            `json:"aborted"`
			Success               bool            `json:"success"`
			FinalError            string          `json:"finalError"`
			ToolName              string          `json:"toolName"`
		}
		if json.Unmarshal(line, &event) != nil || event.Type == "" {
			return contract.NewFailure(contract.FailureProtocol, "native CLI emitted a malformed event")
		}
		if finished {
			return contract.NewFailure(contract.FailureProtocol, "native CLI emitted data after its terminal result")
		}
		switch event.Type {
		case "session":
			if initialized || !bridge.SessionPattern.MatchString(event.ID) {
				return contract.NewFailure(contract.FailureProtocol, "native CLI session initialization is invalid")
			}
			initialized, sessionID = true, event.ID
			if err := gate.AcknowledgeSession("pi", sessionID, "isolated"); err != nil {
				return err
			}
		case "message_start":
			if !initialized {
				return contract.NewFailure(contract.FailureProtocol, "native CLI replied before session initialization")
			}
			if role := piMessageRole(event.Message); role == "assistant" {
				if messageSeq > 0 {
					usage.next()
				}
				messageSeq++
				lastStop, lastError = "", ""
				if err := usage.record(gate, piUsage{}); err != nil {
					return err
				}
			}
		case "message_update":
			if !initialized {
				return contract.NewFailure(contract.FailureProtocol, "native CLI replied before session initialization")
			}
			if messageSeq == 0 {
				return contract.NewFailure(contract.FailureProtocol, "native CLI streamed content before an assistant message")
			}
			if err := usage.record(gate, event.Usage); err != nil {
				return err
			}
			var update struct {
				Type         string `json:"type"`
				ContentIndex int    `json:"contentIndex"`
				Content      string `json:"content"`
				Delta        string `json:"delta"`
				ToolCall     struct {
					ID   string `json:"id"`
					Name string `json:"name"`
				} `json:"toolCall"`
			}
			if json.Unmarshal(event.AssistantMessageEvent, &update) != nil || update.Type == "" {
				return contract.NewFailure(contract.FailureProtocol, "native CLI emitted an invalid stream update")
			}
			key := fmt.Sprintf("assistant-%d#%d", messageSeq, update.ContentIndex)
			switch update.Type {
			case "text_start":
			case "text_delta":
				text, err := streams.Delta(key, update.Delta)
				if err != nil {
					return contract.NewFailure(contract.FailureProtocol, "native CLI emitted invalid text")
				}
				if err := piText(gate, live, text); err != nil {
					return err
				}
			case "text_end":
				text, streamed, err := streams.Authoritative(key, update.Content)
				if err != nil {
					return contract.NewFailure(contract.FailureProtocol, "native CLI text conflicted with its stream: %v", err)
				}
				if streamed {
					if err := piText(gate, live, text); err != nil {
						return err
					}
				} else if activity.NewBlockText(key, update.ContentIndex, update.Content) {
					if err := piText(gate, live, update.Content); err != nil {
						return err
					}
				}
			case "thinking_start", "thinking_end":
			case "thinking_delta":
				if update.Delta != "" {
					if strings.TrimSpace(update.Delta) != "" {
						live.Valid("reasoning")
						if err := gate.Activity(bridge.ActivityReasoning); err != nil {
							return err
						}
					}
					if err := gate.Emit("thinking", map[string]any{"block_id": key, "text": update.Delta}); err != nil {
						return err
					}
				}
			case "toolcall_start", "toolcall_delta":
			case "toolcall_end":
				if !gate.AllowedToolName(update.ToolCall.Name) {
					// Pi itself rejects an undeclared tool; the bridge never runs it.
					if err := gate.Notice("unapproved_tool_call", "the CLI reported a tool call outside this step's inventory"); err != nil {
						return err
					}
					break
				}
				callID := update.ToolCall.ID
				if callID == "" {
					return contract.NewFailure(contract.FailureProtocol, "native CLI requested a tool without a call identity")
				}
				if activity.NewTool(key, callID) {
					live.Valid("tool_call")
				}
			case "start", "done", "error":
			default:
				if strings.Contains(strings.ToLower(update.Type), "tool") {
					return contract.NewFailure(contract.FailureProtocol, "native CLI emitted an unknown tool action")
				}
				live.Notice(update.Type)
				if err := gate.Notice(update.Type, "ignored unknown stream update"); err != nil {
					return err
				}
			}
		case "message_end":
			if !initialized {
				return contract.NewFailure(contract.FailureProtocol, "native CLI ended a message before initialization")
			}
			var message struct {
				Role         string  `json:"role"`
				StopReason   string  `json:"stopReason"`
				ErrorMessage string  `json:"errorMessage"`
				Usage        piUsage `json:"usage"`
			}
			if json.Unmarshal(event.Message, &message) != nil {
				return contract.NewFailure(contract.FailureProtocol, "native CLI returned an invalid message")
			}
			if message.Role == "assistant" {
				if err := usage.record(gate, message.Usage); err != nil {
					return err
				}
				sawAssistant = true
				lastStop, lastError = message.StopReason, message.ErrorMessage
			}
		case "tool_execution_start":
			if event.ToolName != "" {
				live.Valid("tool_call")
				if gate.TrustedNative() && !strings.HasPrefix(event.ToolName, "mcp__") {
					if err := gate.Emit("native_action", map[string]any{"name": event.ToolName, "event": event.Type, "observation": "runner_reported; native_effect_audit=partial"}); err != nil {
						return err
					}
				}
			}
		case "tool_execution_end":
		case "tool_execution_update":
			if !gate.TrustedNative() {
				return contract.NewFailure(contract.FailureProtocol, "native CLI emitted native tool progress outside the authorized tools")
			}
			live.Valid("tool_result")
		case "auto_retry_start":
			live.Notice("auto_retry")
			if err := gate.Notice("auto_retry_start", "the CLI is retrying a transient failure"); err != nil {
				return err
			}
		case "auto_retry_end":
			if !event.Success {
				return contract.ClassifiedNativeFailure("", "retry_exhausted", event.FinalError)
			}
		case "agent_settled":
			if !initialized {
				return contract.NewFailure(contract.FailureProtocol, "native CLI finished without a session identity")
			}
			if event.Aborted {
				return contract.ClassifiedNativeFailure("", "aborted", "native CLI aborted the run")
			}
			if !sawAssistant {
				return contract.NewFailure(contract.FailureProtocol, "native CLI finished without an assistant response")
			}
			if lastStop == "error" || lastStop == "aborted" {
				return contract.ClassifiedNativeFailure(lastError, "message_ended", lastError)
			}
			if lastStop == "length" {
				return contract.ConfirmedFailure(contract.FailureProtocol, "native CLI reply was truncated at the model output token limit")
			}
			if lastStop != "stop" {
				return contract.NewFailure(contract.FailureProtocol, "native CLI did not confirm a completed assistant reply")
			}
			if err := gate.RequireTools(); err != nil {
				return err
			}
			finished = true
			gate.MarkTerminal()
		case "agent_start", "agent_end", "turn_start", "turn_end", "entry_appended", "session_info_changed", "thinking_level_changed", "queue_update", "compaction_start", "compaction_end", "summarization_retry_start", "summarization_retry_end", "summarization_retry_scheduled", "summarization_retry_attempt_start", "summarization_retry_finished", "extension_ui_request", "extension_error":
			live.Notice(event.Type)
			if err := gate.Notice(event.Type, "ignored non-terminal session notification"); err != nil {
				return err
			}
		default:
			if strings.Contains(strings.ToLower(event.Type), "tool") || bridge.SuspiciousToolAction(line) {
				return contract.NewFailure(contract.FailureProtocol, "native CLI emitted an unknown tool action: %s", contract.SafeToken(event.Type))
			}
			live.Notice(event.Type)
			if err := gate.Notice(event.Type, "ignored unknown non-terminal notification"); err != nil {
				return err
			}
		}
	}
	if err := scanner.Err(); err != nil {
		if finished && errors.Is(err, os.ErrDeadlineExceeded) {
			// RunProcess bounded the post-terminal EOF wait; agent_settled
			// was already validated above.
		} else if errors.Is(err, bufio.ErrTooLong) {
			return contract.NewFailure(contract.FailureProtocol, "native CLI output frame exceeds the 16 MiB frame limit")
		} else {
			return contract.NewFailure(contract.FailureProtocol, "native CLI output could not be read")
		}
	}
	if !finished {
		return contract.NewFailure(contract.FailureProtocol, "native CLI ended without a confirmed terminal result")
	}
	return nil
}

func piMessageRole(raw json.RawMessage) string {
	var message struct {
		Role string `json:"role"`
	}
	_ = json.Unmarshal(raw, &message)
	return message.Role
}

// piText emits one validated text fragment. Whitespace keeps its exact form but
// never counts as progress.
func piText(gate *bridge.Bridge, live *bridge.Liveness, text string) error {
	if text == "" {
		return nil
	}
	visible := strings.TrimSpace(text) != ""
	if visible {
		if err := gate.RequireTools(); err != nil {
			return err
		}
		live.Valid("text")
	}
	return gate.Emit("text", map[string]any{"text": text, "activity": visible})
}
