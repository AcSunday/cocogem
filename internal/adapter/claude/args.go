package claude

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"

	"github.com/AcSunday/cocogem/internal/adapter/bridge"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
)

type claudeNativeCall struct {
	name         string
	input        json.RawMessage
	resultSeen   bool
	resultDigest [32]byte
}

// A denied tool call is recoverable only when the CLI itself proves the tool
// was unavailable with its fixed, tool-specific error.
const (
	maxClaudeDeniedCalls    = 3
	claudeDenialPrefix      = "<tool_use_error>Error: No such tool available: "
	claudeDenialSuffix      = "</tool_use_error>"
	claudeDenialDisabled    = " is disabled for this session, in subagents as well as here."
	claudeDenialNotAmong    = " is not among the tools available here."
	claudeDenialNotCallable = " is not a tool you can call."
	claudeDenialEventText   = "Native tool call denied by the CLI: No such tool available: "
	claudeDisallowedTools   = "Agent,Task,TeamCreate,SendMessage,CronCreate,CronDelete,CronList,EnterWorktree,ExitWorktree,ListAgents,Monitor,ReportFindings,ScheduleWakeup,TaskStop,Workflow"
)

type deniedCall struct {
	name     string
	resolved bool
}

func claudeToolDenial(text, name string) bool {
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, claudeDenialPrefix+name) || !strings.HasSuffix(text, claudeDenialSuffix) {
		return false
	}
	rest := strings.TrimSuffix(strings.TrimPrefix(text, claudeDenialPrefix+name), claudeDenialSuffix)
	if rest == "" {
		return true
	}
	if strings.HasPrefix(name, "mcp__") || strings.Contains(rest, claudeDenialSuffix) || strings.Contains(rest, "<tool_use_error>") {
		return false
	}
	if rest == ". "+name+claudeDenialDisabled {
		return true
	}
	for _, prefix := range []string{
		". " + name + claudeDenialNotAmong,
		". " + name + claudeDenialNotCallable,
	} {
		if rest == prefix || strings.HasPrefix(rest, prefix+" ") {
			return true
		}
	}
	return false
}

func emitClaudeDelta(text, key string, streams *bridge.TextStreams, live *bridge.Liveness, gate *bridge.Bridge) error {
	text, err := streams.Delta(key, text)
	if err != nil {
		return contract.NewFailure(contract.FailureProtocol, "native CLI emitted invalid streamed text: %v", err)
	}
	if text == "" {
		return nil
	}
	if strings.TrimSpace(text) != "" {
		live.Valid("text_delta")
		if err := gate.Activity(bridge.ActivityTextDelta); err != nil {
			return err
		}
	}
	return gate.Emit("text", map[string]any{"text": text, "activity": strings.TrimSpace(text) != ""})
}

type claudeStreamEvent struct {
	kind      string
	text      string
	blockType string
	messageID string
	index     int
}

func decodeClaudeError(raw json.RawMessage) (code, message string, ok bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", "", true
	}
	if trimmed[0] == '"' {
		if json.Unmarshal(trimmed, &code) != nil {
			return "", "", false
		}
		return code, "", true
	}
	var object struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	}
	if json.Unmarshal(trimmed, &object) != nil {
		return "", "", false
	}
	return object.Type, object.Message, true
}

func parseClaudeStream(raw json.RawMessage) (claudeStreamEvent, bool) {
	if len(raw) == 0 {
		return claudeStreamEvent{}, false
	}
	var stream struct {
		Type  string `json:"type"`
		Index int    `json:"index"`
		Delta struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			Thinking string `json:"thinking"`
		} `json:"delta"`
		Message struct {
			ID string `json:"id"`
		} `json:"message"`
		ContentBlock struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			Thinking string `json:"thinking"`
		} `json:"content_block"`
	}
	if json.Unmarshal(raw, &stream) != nil || stream.Type == "" {
		return claudeStreamEvent{}, false
	}
	event := claudeStreamEvent{messageID: stream.Message.ID, index: stream.Index}
	switch stream.Type {
	case "message_start":
		event.kind = "message_start"
	case "message_stop":
		event.kind = "message_stop"
	case "content_block_start":
		event.kind, event.blockType, event.text = "block_start", stream.ContentBlock.Type, stream.ContentBlock.Text
		if event.blockType == "thinking" && event.text == "" {
			event.text = stream.ContentBlock.Thinking
		}
	case "content_block_delta":
		switch stream.Delta.Type {
		case "text_delta":
			event.kind, event.text = "text_delta", stream.Delta.Text
		case "thinking_delta":
			event.kind, event.text = "thinking_delta", stream.Delta.Thinking
		}
	}
	return event, true
}

// Args keeps the native subset and scoped MCP tools in one inventory.
func Args(configPath, settingsPath string, native []string) []string {
	return ExecutionArgs(configPath, settingsPath, native, contract.Request{})
}

// BidirectionalArgs launches the stream-json control protocol used for workspace_autonomous.
func BidirectionalArgs(configPath, settingsPath string, native []string, request contract.Request) []string {
	builtins := []string{}
	for _, name := range native {
		if request.ReadOnly && (name == "Write" || name == "Edit" || name == "Bash" || name == "NotebookEdit" || name == "MultiEdit") {
			continue
		}
		if slices.Contains(bridge.ClaudeAutonomousNames, name) {
			builtins = append(builtins, name)
		}
	}
	toolSet := strings.Join(builtins, ",")
	allowed := "mcp__cocogem__*"
	permissionMode := "manual"
	if request.ReadOnly && !request.ProjectDiscovery {
		permissionMode = "plan"
	} else if !request.ReadOnly && request.ExecutionMode == "full_access" && request.TrustedExecution {
		toolSet = "default"
		allowed = "*"
	}
	args := []string{
		"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--include-partial-messages",
		"--permission-mode", permissionMode, "--permission-prompts", "host", "--permission-prompt-tool", "stdio",
		"--tools", toolSet,
		"--strict-mcp-config", "--mcp-config", configPath,
		"--allowedTools", allowed,
		"--disallowedTools", claudeDisallowedTools,
		"--disable-slash-commands", "--no-chrome",
	}
	if !bridge.ManagedNativeSession(request) {
		args = append(args, "--no-session-persistence")
	} else if request.SessionMode == "resume" {
		args = append(args, "--resume", request.SessionID)
	}
	args = appendClaudeSystemPrompt(args, request)
	return append(args, "--setting-sources", "", "--settings", settingsPath)
}

// ExecutionArgs builds non-bidirectional Claude print-mode arguments.
func ExecutionArgs(configPath, settingsPath string, native []string, request contract.Request) []string {
	known := bridge.ClaudeNativeNames
	fullAccess := request.ExecutionMode == "full_access" && !request.ReadOnly
	if fullAccess {
		known = bridge.ClaudeFullAccessNames
	}
	builtins := []string{}
	for _, name := range native {
		if request.ReadOnly && (name == "Write" || name == "Edit" || name == "Bash" || name == "NotebookEdit" || name == "MultiEdit") {
			continue
		}
		if slices.Contains(known, name) {
			builtins = append(builtins, name)
		}
	}
	allowed := append(append([]string{}, builtins...), "mcp__cocogem__*")
	args := []string{"-p", "--output-format", "stream-json", "--verbose", "--include-partial-messages"}
	permissionMode := "dontAsk"
	if request.ReadOnly && !request.ProjectDiscovery {
		permissionMode = "plan"
		args = append(args, "--restricted")
	} else if fullAccess {
		permissionMode = "bypassPermissions"
	} else {
		args = append(args, "--restricted")
	}
	toolSet := strings.Join(builtins, ",")
	if request.TrustedExecution && fullAccess {
		toolSet = "default"
		allowed = []string{"*"}
	}
	args = append(args, "--tools", toolSet, "--strict-mcp-config", "--mcp-config", configPath, "--permission-mode", permissionMode, "--permission-prompts", "none", "--allowedTools", strings.Join(allowed, ","), "--disable-slash-commands", "--no-chrome")
	if request.TrustedExecution && fullAccess {
		args = append(args, "--disallowedTools", claudeDisallowedTools)
	}
	if !bridge.ManagedNativeSession(request) {
		args = append(args, "--no-session-persistence")
	} else if request.SessionMode == "resume" {
		args = append(args, "--resume", request.SessionID)
	}
	args = appendClaudeSystemPrompt(args, request)
	return append(args, "--setting-sources", "", "--settings", settingsPath)
}

func appendClaudeSystemPrompt(args []string, request contract.Request) []string {
	if system := strings.TrimSpace(request.System); system != "" {
		args = append(args, "--append-system-prompt", system)
	}
	return args
}

func appendClaudeCapabilityArgs(args []string, capabilities []string) []string {
	if slices.Contains(capabilities, "claude_exclude_dynamic_system=supported") {
		args = append(args, "--exclude-dynamic-system-prompt-sections")
	}
	if slices.Contains(capabilities, "claude_system_prompt_snapshot=supported") {
		args = append(args, "--system-prompt-snapshot", "on")
	}
	return args
}

// StepSettings adds sensitive-path denials aligned with pathscope.DeniedPath.
func StepSettings(base map[string]any, configDir string) map[string]any {
	settings := map[string]any{}
	for key, value := range base {
		settings[key] = value
	}
	settings["disableAllHooks"] = true
	settings["enabledPlugins"] = map[string]any{}
	settings["autoMemoryEnabled"] = false
	settings["permissions"] = map[string]any{"deny": DenyRules(configDir)}
	return settings
}

// DenyRules builds cwd-relative path denial rules plus the isolated config dir.
func DenyRules(configDir string) []string {
	patterns := []string{
		"**/.env", "**/.env.*", "**/.env*", "**/.git", "**/.git/**", "**/.cocogem", "**/.cocogem/**",
		"**/node_modules", "**/node_modules/**", "**/dist", "**/dist/**",
		"**/build", "**/build/**", "**/secrets", "**/secrets/**",
		"**/.ssh", "**/.ssh/**", "**/*.pem", "**/*.key", "**/id_rsa*",
		"**/*.sqlite", "**/.git-credentials",
	}
	if absolute, err := filepath.Abs(configDir); err == nil {
		patterns = append(patterns, absolute, filepath.Join(absolute, "**"))
	}
	rules := []string{}
	for _, tool := range []string{bridge.NativeRead, bridge.NativeGrep, bridge.NativeGlob} {
		for _, pattern := range patterns {
			rules = append(rules, tool+"("+pattern+")")
		}
	}
	return rules
}
