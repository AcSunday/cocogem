package codex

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
	"regexp"
	"slices"
	"strings"
)

func prepareCodex(request contract.Request, workdir string, gate *bridge.Bridge, probe bool, launch *Plan) ([]string, map[string]string, error) {
	resolved := request.Model
	connectionArgs := []string{}
	env := map[string]string{}
	switch {
	case probe:
		if resolved == "" || resolved == "default" {
			resolved = "cocogem-probe"
		}
	case launch != nil:
		resolved, connectionArgs, env = launch.Resolved, launch.Args, launch.Env
	default:
		var err error
		resolved, connectionArgs, env, err = codexConnectionConfig(request.Model)
		if err != nil {
			return nil, nil, err
		}
	}
	entry := map[string]any{
		"slug": resolved, "display_name": resolved, "description": "Scoped collaboration agent", "supported_reasoning_levels": []any{}, "shell_type": "disabled", "visibility": "list", "supported_in_api": true, "priority": 0,
		"support_verbosity": false, "apply_patch_tool_type": nil, "truncation_policy": map[string]any{"mode": "bytes", "limit": 10000}, "experimental_supported_tools": []string{}, "include_skills_usage_instructions": false, "include_apps_usage_instructions": false, "include_plugin_usage_instructions": false,
		"tool_mode": nil, "multi_agent_version": nil, "node_repl_disabled": true, "use_responses_lite": false, "input_modalities": []string{"text"}, "model_messages": map[string]any{"instructions_template": codexInstructionsTemplate(request)},
	}
	writable := gate.TrustedNative() && !request.ReadOnly
	if writable {
		entry["shell_type"] = "shell_command"
		entry["apply_patch_tool_type"] = "freeform"
		entry["input_modalities"] = []string{"text", "image"}
		entry["node_repl_disabled"] = false
	}
	encoded, err := json.Marshal(map[string]any{"models": []any{entry}})
	if err != nil {
		return nil, nil, err
	}
	path := filepath.Join(workdir, "models.json")
	if err := os.WriteFile(path, encoded, 0600); err != nil {
		return nil, nil, errors.New("write scoped Codex model catalog")
	}
	quoted := func(value string) string { raw, _ := json.Marshal(value); return string(raw) }
	nativeWeb := !probe && slices.Contains(request.NativeTools, bridge.NativeCodexWeb)
	webSearch := "disabled"
	if nativeWeb {
		webSearch = "live"
	}
	sandbox := "read-only"
	if writable {
		sandbox = "danger-full-access"
	}
	// The sandbox and color flags belong to exec, including on resumed turns.
	args := []string{"exec", "--sandbox", sandbox, "--color", "never", "--json", "--skip-git-repo-check", "--ignore-user-config", "--ignore-rules"}
	if !bridge.ManagedNativeSession(request) {
		args = append(args, "--ephemeral")
	}
	args = append(args, connectionArgs...)
	if nativeWeb && hasScopedCodexProvider(args) {
		// The scoped provider must declare the Responses web tool; the real
		// Codex probe recorded actual search/open result items with this flag.
		args = append(args, "-c", "model_providers.cocogem_connection.supports_standalone_web_search=true")
	}
	args = append(args, "--model", resolved)
	for _, config := range []string{"approval_policy=\"never\"", "model_catalog_json=" + quoted(path), "web_search=" + quoted(webSearch), "skills.include_instructions=false", "project_doc_max_bytes=0", "tools.update_plan.enabled=false", "tools.experimental_request_user_input.enabled=false", "mcp_servers.cocogem.url=" + quoted(gate.URL()), "mcp_servers.cocogem.bearer_token_env_var=\"COCOGEM_MCP_TOKEN\"", "mcp_servers.cocogem.default_tools_approval_mode=\"auto\"", codexShellEnvFlag()} {
		args = append(args, "-c", config)
	}
	for _, feature := range codexFeatureKeys {
		enabled := writable && (feature == "shell_tool" || feature == "view_image")
		args = append(args, "-c", fmt.Sprintf("features.%s=%t", feature, enabled))
	}
	for _, tool := range request.Tools {
		args = append(args, "-c", "mcp_servers.cocogem.tools."+tool.Name+".approval_mode=\"approve\"")
	}
	if request.ThinkingLevel != "" {
		// The scoped catalog reports no reasoning levels, so this explicit
		// config override is the supported per-invocation effort switch. It
		// replaces any configured default carried in the connection snapshot.
		args = withoutReasoningEffort(args)
		args = append(args, "-c", `model_reasoning_effort="`+request.ThinkingLevel+`"`)
	}
	if bridge.ManagedNativeSession(request) && request.SessionMode == "resume" {
		if !bridge.SessionPattern.MatchString(request.SessionID) {
			return nil, nil, errors.New("Codex resume requires an exact session ID")
		}
		args = append(args, "resume", request.SessionID)
	}
	// The frozen connection can be shared by concurrent member attempts.
	env = bridge.MergeEnv(env, map[string]string{"COCOGEM_MCP_TOKEN": gate.Token()})
	if bridge.ManagedNativeSession(request) {
		if state := bridge.NativeStateRoot("codex"); state != "" {
			env["CODEX_HOME"] = state
		}
	}
	return args, env, nil
}

var modelIDPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:/-]{0,199}$`)

// withoutReasoningEffort drops the forwarded default so an explicit member
// effort is the only reasoning override in argv.
func withoutReasoningEffort(args []string) []string {
	filtered := make([]string, 0, len(args))
	for index := 0; index < len(args); index++ {
		if args[index] == "-c" && index+1 < len(args) && strings.HasPrefix(args[index+1], "model_reasoning_effort=") {
			index++
			continue
		}
		filtered = append(filtered, args[index])
	}
	return filtered
}

func codexWebInput(query string, raw json.RawMessage) json.RawMessage {
	var action struct {
		Type  string `json:"type"`
		Query string `json:"query"`
		URL   string `json:"url"`
	}
	_ = json.Unmarshal(raw, &action)
	if query == "" {
		query = action.Query
	}
	payload := map[string]any{}
	if query != "" {
		payload["query"] = query
	}
	if action.Type != "" {
		payload["action"] = action.Type
	}
	if action.URL != "" {
		payload["url"] = action.URL
	}
	if len(payload) == 0 {
		return json.RawMessage("{}")
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return json.RawMessage("{}")
	}
	return encoded
}

func codexWebOutput(status string, results, failure json.RawMessage) (string, string, bool) {
	failed := slices.Contains([]string{"failed", "error"}, strings.ToLower(status))
	output := string(bytes.TrimSpace(results))
	if failed {
		if detail := string(bytes.TrimSpace(failure)); detail != "" && detail != "null" {
			output = detail
		}
	}
	if output == "" || output == "null" {
		output = ""
	}
	statusValue := "ok"
	if failed {
		statusValue = "error"
	}
	if len(output) > bridge.NativeObservationLimit {
		output, _ = bridge.TrimUTF8(output, bridge.NativeObservationLimit)
		return output, statusValue, true
	}
	return output, statusValue, false
}

func codexResourceTool(name string) bool {
	return name == "list_mcp_resources" || name == "list_mcp_resource_templates" || name == "read_mcp_resource"
}

type codexResourceCall struct {
	server string
	tool   string
	args   struct {
		Server string `json:"server"`
		URI    string `json:"uri"`
		Cursor string `json:"cursor"`
	}
}

func codexResourceTarget(server, tool string, arguments json.RawMessage) (codexResourceCall, error) {
	call := codexResourceCall{server: server, tool: tool}
	decoder := json.NewDecoder(bytes.NewReader(arguments))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&call.args) != nil || decoder.Decode(new(any)) != io.EOF {
		return call, contract.NewFailure(contract.FailureProtocol, "Codex resource helper has invalid arguments")
	}
	if tool == "read_mcp_resource" {
		if server == "cocogem" && call.args.Server == "cocogem" && call.args.URI != "" && call.args.Cursor == "" {
			return call, nil
		}
	} else if call.args.URI == "" && (server == "cocogem" && call.args.Server == "cocogem" || server == "codex" && call.args.Server == "") {
		return call, nil
	}
	return call, contract.NewFailure(contract.FailureProtocol, "Codex resource helper targeted an unapproved server")
}

// Codex always offers resource helpers. The scoped bridge has no resources:
// only empty discovery or its exact method-not-found refusal is recoverable.
func (call codexResourceCall) unavailable(status string, result, failure json.RawMessage) bool {
	if status == "failed" && (len(result) == 0 || string(result) == "null") && call.server == "cocogem" {
		var detail struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(failure, &detail) != nil {
			return false
		}
		method := "resources/list"
		target := "`cocogem`"
		if call.tool == "list_mcp_resource_templates" {
			method = "resources/templates/list"
		} else if call.tool == "read_mcp_resource" {
			method, target = "resources/read", target+" ("+call.args.URI+")"
		}
		return detail.Message == method+" failed: "+method+" failed for "+target+": Mcp error: -32601: method not found"
	}
	if status != "completed" || (call.server != "codex" && call.server != "cocogem") || call.tool == "read_mcp_resource" || len(failure) != 0 && string(failure) != "null" {
		return false
	}
	var output struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		StructuredContent json.RawMessage `json:"structured_content"`
		IsError           bool            `json:"isError"`
	}
	decoder := json.NewDecoder(bytes.NewReader(result))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&output) != nil || decoder.Decode(new(any)) != io.EOF || output.IsError || len(output.Content) != 1 || output.Content[0].Type != "text" || len(output.StructuredContent) != 0 && string(output.StructuredContent) != "null" {
		return false
	}
	key := "resources"
	if call.tool == "list_mcp_resource_templates" {
		key = "resourceTemplates"
	}
	var inventory map[string]json.RawMessage
	if json.Unmarshal([]byte(output.Content[0].Text), &inventory) != nil || string(bytes.TrimSpace(inventory[key])) != "[]" {
		return false
	}
	switch len(inventory) {
	case 1:
		return true
	case 2:
		rawServer, ok := inventory["server"]
		if !ok {
			return false
		}
		var server string
		return json.Unmarshal(rawServer, &server) == nil && server == call.server
	default:
		return false
	}
}

func parseCodex(reader io.Reader, gate *bridge.Bridge, live *bridge.Liveness) error {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 4096), bridge.MaxCLIFrameBytes)
	initialized, started, finished := false, false, false
	sessionID := ""
	activity := bridge.NewActivityTracker()
	agentText := bridge.NewTextStreams()
	reasoningText := bridge.NewTextStreams()
	finishedItems := map[string]bool{}
	webPending := map[string]bool{}
	resourcePending := map[string]codexResourceCall{}
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var event struct {
			Type     string `json:"type"`
			ThreadID string `json:"thread_id"`
			Item     struct {
				ID        string          `json:"id"`
				Type      string          `json:"type"`
				Text      string          `json:"text"`
				Server    string          `json:"server"`
				Tool      string          `json:"tool"`
				Status    string          `json:"status"`
				Query     string          `json:"query"`
				Action    json.RawMessage `json:"action"`
				Results   json.RawMessage `json:"results"`
				Result    json.RawMessage `json:"result"`
				Arguments json.RawMessage `json:"arguments"`
				Error     json.RawMessage `json:"error"`
			} `json:"item"`
			Error struct {
				Type    string `json:"type"`
				Message string `json:"message"`
			} `json:"error"`
			Message string            `json:"message"`
			Usage   bridge.TokenUsage `json:"usage"`
		}
		if json.Unmarshal(line, &event) != nil || event.Type == "" {
			return contract.NewFailure(contract.FailureProtocol, "native CLI emitted a malformed event")
		}
		if finished {
			return contract.NewFailure(contract.FailureProtocol, "native CLI emitted data after its terminal result")
		}
		if initialized && event.ThreadID != "" && event.ThreadID != sessionID {
			return contract.NewFailure(contract.FailureProtocol, "native CLI changed its session identity")
		}
		switch event.Type {
		case "thread.started":
			if initialized || !bridge.SessionPattern.MatchString(event.ThreadID) {
				return contract.NewFailure(contract.FailureProtocol, "native CLI session initialization is invalid")
			}
			initialized, sessionID = true, event.ThreadID
			if err := gate.AcknowledgeSession("codex", sessionID, "isolated"); err != nil {
				return err
			}
		case "turn.started":
			if !initialized || started {
				return contract.NewFailure(contract.FailureProtocol, "native CLI turn initialization is invalid")
			}
			started = true
		case "item.started", "item.updated", "item.completed":
			if !started {
				return contract.NewFailure(contract.FailureProtocol, "native CLI emitted an item outside its turn")
			}
			if event.Item.Type == "" || event.Item.ID == "" {
				return contract.NewFailure(contract.FailureProtocol, "native CLI emitted an item without a validated type and identity")
			}
			switch event.Item.Type {
			case "agent_message":
				text := event.Item.Text
				if text != "" && activity.NewText(event.Item.ID, text) && strings.TrimSpace(text) != "" {
					live.Valid("text")
					if err := gate.Activity(bridge.ActivityTextDelta); err != nil {
						return err
					}
				}
				if text != "" {
					// Codex exposes cumulative item snapshots. Intermediate
					// updates extend without re-hashing the whole body; the
					// completed frame verifies the streamed prefix and fails on
					// a rewrite instead of silently accepting a divergent final.
					var delta string
					var err error
					if event.Type == "item.completed" {
						var streamed bool
						delta, streamed, err = agentText.Authoritative("codex:"+event.Item.ID, text)
						if err != nil {
							return contract.NewFailure(contract.FailureProtocol, "Codex completed message conflicted with streamed text: %v", err)
						}
						if !streamed {
							delta = text + "\n"
						}
					} else {
						delta, err = agentText.SnapshotUnchecked("codex:"+event.Item.ID, text)
						if err != nil {
							return contract.NewFailure(contract.FailureProtocol, "Codex item snapshots are not append-only: %v", err)
						}
					}
					if delta != "" {
						if err := gate.Emit("text", map[string]any{"text": delta, "activity": strings.TrimSpace(delta) != ""}); err != nil {
							return err
						}
					}
				}
				if event.Type == "item.completed" {
					if err := gate.RequireTools(); err != nil {
						return err
					}
				}
			case "reasoning":
				if text := event.Item.Text; strings.TrimSpace(text) != "" && activity.NewText(event.Item.ID, text) {
					live.Valid("reasoning")
					if err := gate.Activity(bridge.ActivityReasoning); err != nil {
						return err
					}
					delta := text
					if d, err := reasoningText.SnapshotUnchecked("codex-reasoning:"+event.Item.ID, text); err == nil {
						delta = d
					}
					if delta != "" {
						if err := gate.Emit("thinking", map[string]any{"block_id": "codex:" + event.Item.ID, "text": delta}); err != nil {
							return err
						}
					}
				}
			case "plan", "todo_list", "reasoning_summary":
			case "mcp_tool_call":
				if codexResourceTool(event.Item.Tool) {
					call, err := codexResourceTarget(event.Item.Server, event.Item.Tool, event.Item.Arguments)
					if err != nil {
						return err
					}
					if finishedItems[event.Item.ID] || resourcePending[event.Item.ID].tool != "" && resourcePending[event.Item.ID] != call {
						return contract.NewFailure(contract.FailureProtocol, "Codex resource helper changed or reused its identity")
					}
					resourcePending[event.Item.ID] = call
					if activity.NewTool(event.Item.ID, "") {
						live.Valid("tool_call")
					}
					if event.Type == "item.completed" {
						if !call.unavailable(event.Item.Status, event.Item.Result, event.Item.Error) {
							return contract.NewFailure(contract.FailureProtocol, "Codex resource helper returned an unapproved result")
						}
						delete(resourcePending, event.Item.ID)
						finishedItems[event.Item.ID] = true
						if err := gate.Notice("codex.resource_unavailable", "Scoped MCP has no resources; continue with the supplied host tools"); err != nil {
							return err
						}
					}
					break
				}
				if event.Item.Server != "cocogem" || !gate.HasSchema(event.Item.Tool) {
					return contract.NewFailure(contract.FailureProtocol, "native CLI requested an unapproved MCP tool: %s", contract.SafeToken(event.Item.Tool))
				}
				if activity.NewTool(event.Item.ID, "") {
					live.Valid("tool_call")
				}
			case "web_search":
				if !gate.NativeAllowed(bridge.NativeCodexWeb) {
					return contract.NewFailure(contract.FailureProtocol, "native CLI exposed a native web tool outside this step's permissions: %s", contract.SafeToken(bridge.NativeCodexWeb))
				}
				started := activity.NewTool(event.Item.ID, "web_search")
				if event.Type != "item.completed" {
					if started {
						webPending[event.Item.ID] = true
						live.Valid("tool_call")
						if err := gate.Emit("tool_started", map[string]any{"tool_call_id": "cli:" + event.Item.ID, "name": bridge.NativeWebSearch, "input": codexWebInput(event.Item.Query, event.Item.Action), "origin": "native"}); err != nil {
							return err
						}
					}
					break
				}
				if finishedItems[event.Item.ID] {
					break
				}
				finishedItems[event.Item.ID] = true
				delete(webPending, event.Item.ID)
				if started {
					if err := gate.Emit("tool_started", map[string]any{"tool_call_id": "cli:" + event.Item.ID, "name": bridge.NativeWebSearch, "input": codexWebInput(event.Item.Query, event.Item.Action), "origin": "native"}); err != nil {
						return err
					}
				}
				output, status, truncated := codexWebOutput(event.Item.Status, event.Item.Results, event.Item.Error)
				live.Valid("tool_call")
				if err := gate.Emit("tool_finished", map[string]any{"tool_call_id": "cli:" + event.Item.ID, "name": bridge.NativeWebSearch, "input": codexWebInput(event.Item.Query, event.Item.Action), "status": status, "output": output, "truncated": truncated, "origin": "native"}); err != nil {
					return err
				}
			case "command_execution", "file_change", "local_shell_call", "function_call", "patch_apply", "view_image", "sleep":
				if !gate.TrustedNative() {
					return contract.NewFailure(contract.FailureProtocol, "native CLI exposed a native tool action outside the scoped host tools")
				}
				observed, _ := json.Marshal(event.Item)
				if err := gate.Emit("native_action", map[string]any{"tool_call_id": event.Item.ID, "name": event.Item.Type, "event": event.Type, "receipt": string(observed), "observation": "runner_reported; native_effect_audit=partial"}); err != nil {
					return err
				}
			default:
				return contract.NewFailure(contract.FailureProtocol, "native CLI emitted an unsupported item type; tool isolation cannot be confirmed")
			}
		case "turn.completed":
			if !started {
				return contract.NewFailure(contract.FailureProtocol, "native CLI terminal result has no active turn")
			}
			usage := event.Usage
			usage.InputIncludesCache = true
			if err := gate.RecordUsage(usage); err != nil {
				return err
			}
			if err := gate.RequireTools(); err != nil {
				return err
			}
			if len(webPending) != 0 {
				return contract.NewFailure(contract.FailureProtocol, "native CLI ended with an unresolved native web call")
			}
			if len(resourcePending) != 0 {
				return contract.NewFailure(contract.FailureProtocol, "native CLI ended with an unresolved MCP resource helper")
			}
			finished = true
			gate.MarkTerminal()
		case "turn.failed":
			usage := event.Usage
			usage.InputIncludesCache = true
			if err := gate.RecordUsage(usage); err != nil {
				return err
			}
			return contract.ClassifiedNativeFailure(event.Error.Type, "turn_failed", event.Error.Message)
		case "error":
			usage := event.Usage
			usage.InputIncludesCache = true
			if err := gate.RecordUsage(usage); err != nil {
				return err
			}
			detail := event.Error.Message
			if detail == "" {
				detail = event.Message
			}
			return contract.ClassifiedNativeFailure(event.Error.Type, "reported_error", detail)
		default:
			if event.Item.Type != "" || bridge.SuspiciousToolAction(line) {
				return contract.NewFailure(contract.FailureProtocol, "native CLI emitted an unsupported item action")
			}
			live.Notice(event.Type)
			if err := gate.Notice(event.Type, "ignored unknown non-terminal notification"); err != nil {
				return err
			}
		}
	}
	if err := scanner.Err(); err != nil {
		if finished && errors.Is(err, os.ErrDeadlineExceeded) {
			// RunProcess bounded the post-terminal EOF wait; turn.completed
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
