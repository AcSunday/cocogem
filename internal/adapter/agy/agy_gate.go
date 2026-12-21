package agy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync"

	"github.com/AcSunday/cocogem/internal/adapter/bridge"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/security/pathscope"
)

type agyStepCalls struct {
	mu     sync.Mutex
	byStep map[int]string
}

func newAgyStepCalls() *agyStepCalls {
	return &agyStepCalls{byStep: map[int]string{}}
}

func (c *agyStepCalls) bind(stepIdx int, callID string) {
	if c == nil || stepIdx < 0 || strings.TrimSpace(callID) == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.byStep[stepIdx] = callID
}

func (c *agyStepCalls) lookup(stepIdx int) string {
	if c == nil {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.byStep[stepIdx]
}

type agyGatePolicy struct {
	allowedNative map[string]bool
	allowedRoots  []string
	mcpSchemaDir  string
	readOnly      bool
	fullAccess    bool
	stepCalls     *agyStepCalls
}

func newAgyGatePolicy(files, web, roots []string, mcpSchemaDir string, readOnly, fullAccess bool) *agyGatePolicy {
	allowed := map[string]bool{
		"update_steps": true,
	}
	for _, logical := range files {
		switch logical {
		case bridge.NativeRead:
			allowed["read_file"] = true
			allowed["view_file"] = true
			allowed["view_file_outline"] = true
			allowed["view_code_item"] = true
		case bridge.NativeGlob:
			allowed["find_by_name"] = true
			allowed["list_dir"] = true
		case bridge.NativeGrep:
			allowed["grep_search"] = true
		case bridge.NativeWrite:
			if !readOnly {
				allowed["write_file"] = true
				allowed["write_to_file"] = true
			}
		case bridge.NativeEdit:
			if !readOnly {
				allowed["edit_file"] = true
				allowed["replace_file_content"] = true
				allowed["multi_replace_file_content"] = true
				allowed["sed_file"] = true
				allowed["notebook_edit"] = true
			}
		case bridge.NativeBash:
			if !readOnly {
				allowed["run_command"] = true
				allowed["notebook_execution"] = true
				allowed["command_status"] = true
				allowed["send_command_input"] = true
				allowed["read_terminal"] = true
				allowed["manage_task"] = true
			}
		}
	}
	for _, logical := range web {
		switch logical {
		case bridge.NativeWebSearch:
			allowed["search_web"] = true
		case bridge.NativeWebFetch:
			allowed["read_url_content"] = true
		}
	}
	return &agyGatePolicy{
		allowedNative: allowed,
		allowedRoots:  append([]string{}, roots...),
		mcpSchemaDir:  mcpSchemaDir,
		readOnly:      readOnly,
		fullAccess:    fullAccess,
	}
}

func (p *agyGatePolicy) isMCPSchemaRead(args json.RawMessage, cwd string) bool {
	if p == nil || p.mcpSchemaDir == "" {
		return false
	}
	var values map[string]any
	if json.Unmarshal(args, &values) != nil || values == nil {
		return false
	}
	rawPath := ""
	for _, key := range []string{"Path", "AbsolutePath"} {
		if v, ok := values[key].(string); ok && strings.TrimSpace(v) != "" {
			rawPath = v
			break
		}
	}
	if rawPath == "" {
		return false
	}
	resolved := pathscope.ResolveTarget(rawPath, cwd)
	if resolved == "" || !strings.HasSuffix(strings.ToLower(resolved), ".json") {
		return false
	}
	return pathscope.ScopeCovers(p.mcpSchemaDir, resolved)
}

// isOwnStepOutputRead allows Antigravity CLI to read media/outputs that agy
// itself materialized under its own current conversation's
// `.system_generated/steps/` directory (for example PNG captures returned by
// `view_image` or `preview_page`), without opening other conversations or
// configuration files.
func (p *agyGatePolicy) isOwnStepOutputRead(args json.RawMessage, cwd, conversationID string) bool {
	if p == nil || p.mcpSchemaDir == "" {
		return false
	}
	convID := strings.TrimSpace(conversationID)
	if convID == "" || convID == "." || convID == ".." || strings.ContainsAny(convID, `/\`) {
		return false
	}
	var values map[string]any
	if json.Unmarshal(args, &values) != nil || values == nil {
		return false
	}
	rawPath := ""
	for _, key := range []string{"Path", "AbsolutePath"} {
		if v, ok := values[key].(string); ok && strings.TrimSpace(v) != "" {
			rawPath = v
			break
		}
	}
	if rawPath == "" {
		return false
	}
	resolved := pathscope.ResolveTarget(rawPath, cwd)
	if resolved == "" {
		return false
	}
	// mcpSchemaDir is `<agyRoot>/mcp/cocogem`; derive `<agyRoot>/brain/<convID>/.system_generated`.
	agyRoot := filepath.Dir(filepath.Dir(p.mcpSchemaDir))
	sysGenDir := filepath.Join(agyRoot, "brain", convID, ".system_generated")
	return pathscope.ScopeCovers(sysGenDir, resolved)
}

type agyHookPayload struct {
	HookEventName  string `json:"hookEventName"`
	ConversationID string `json:"conversationId"`
	Cwd            string `json:"cwd"`
	StepIdx        int    `json:"stepIdx"`
	Error          string `json:"error"`
	ToolCall       struct {
		ID   string          `json:"id"`
		Name string          `json:"name"`
		Args json.RawMessage `json:"args"`
	} `json:"toolCall"`
}

func (p agyHookPayload) canonicalCallID() string {
	id := strings.TrimSpace(p.ToolCall.ID)
	if id == "" {
		id = fmt.Sprintf("step-%d-%s", p.StepIdx, contract.SafeToken(p.ToolCall.Name))
	}
	return bridge.NativeToolID("agy", id)
}

func writeAgyHookDeny(w http.ResponseWriter, reason string) {
	if strings.TrimSpace(reason) == "" {
		reason = "tool execution is not authorized for this step"
	}
	bridge.WriteGateJSON(w, map[string]any{"decision": "deny", "reason": reason})
}

func writeAgyHookAllow(w http.ResponseWriter, rewritten json.RawMessage) {
	if len(bytes.TrimSpace(rewritten)) == 0 {
		bridge.WriteGateJSON(w, map[string]any{"decision": "allow"})
		return
	}
	var overwrite map[string]any
	if json.Unmarshal(rewritten, &overwrite) != nil || overwrite == nil {
		writeAgyHookDeny(w, "rewritten native tool input was invalid")
		return
	}
	bridge.WriteGateJSON(w, map[string]any{"decision": "allow", "overwrite": overwrite})
}

func mountAgyGateHandlers(broker *bridge.GateBroker, policy *agyGatePolicy) {
	broker.RegisterHandler("/gate/agy/authorize", func(w http.ResponseWriter, r *http.Request) {
		serveAgyAuthorize(broker, policy, w, r)
	})
	broker.RegisterHandler("/gate/agy/finalize", func(w http.ResponseWriter, r *http.Request) {
		serveAgyFinalize(broker, w, r)
	})
}

func serveAgyAuthorize(b *bridge.GateBroker, policy *agyGatePolicy, w http.ResponseWriter, r *http.Request) {
	if !b.Authorized(r) || r.Method != http.MethodPost {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var payload agyHookPayload
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&payload); err != nil || strings.TrimSpace(payload.ToolCall.Name) == "" {
		writeAgyHookDeny(w, "invalid Antigravity PreToolUse hook payload")
		return
	}
	if policy == nil {
		writeAgyHookDeny(w, "Antigravity tool policy is unavailable")
		return
	}
	toolName := payload.ToolCall.Name
	args := bytes.TrimSpace(payload.ToolCall.Args)
	if len(args) == 0 {
		args = json.RawMessage("{}")
	}
	if toolName == "call_mcp_tool" {
		var mcpArgs struct {
			ServerName string `json:"ServerName"`
			ToolName   string `json:"ToolName"`
		}
		if json.Unmarshal(args, &mcpArgs) != nil || mcpArgs.ServerName != "cocogem" || strings.TrimSpace(mcpArgs.ToolName) == "" {
			writeAgyHookDeny(w, "only the scoped cocogem MCP server is permitted")
			return
		}
		writeAgyHookAllow(w, nil)
		return
	}
	if (toolName == "read_file" || toolName == "view_file") && (policy.isMCPSchemaRead(args, b.CWD()) || policy.isOwnStepOutputRead(args, b.CWD(), payload.ConversationID)) {
		writeAgyHookAllow(w, nil)
		return
	}
	if !policy.allowedNative[toolName] && !(policy.fullAccess && !policy.readOnly && b.Approver() != nil) {
		writeAgyHookDeny(w, fmt.Sprintf("tool %s is outside this step's permissions", contract.SafeToken(toolName)))
		return
	}
	call, err := bridge.ClassifyNativeCallForGate("agy", toolName, args, b.CWD())
	if err != nil {
		writeAgyHookDeny(w, err.Error())
		return
	}
	if policy.readOnly && (call.Action == "write" || call.Action == "execute") {
		writeAgyHookDeny(w, "read-only step does not permit writes or commands")
		return
	}
	if b.Approver() != nil {
		canonicalID := payload.canonicalCallID()
		policy.stepCalls.bind(payload.StepIdx, canonicalID)
		decision := b.Authorize(r.Context(), bridge.GateRequest{CallID: canonicalID, Name: toolName, Input: args})
		if !decision.Allow {
			writeAgyHookDeny(w, decision.Reason)
			return
		}
		if len(decision.Input) > 0 && !bytes.Equal(bytes.TrimSpace(decision.Input), args) {
			writeAgyHookAllow(w, decision.Input)
			return
		}
		writeAgyHookAllow(w, nil)
		return
	}
	// Non-autonomous mode: only explicitly granted read/glob/grep/web tools may run,
	// and file targets must stay inside the workspace/task roots without hitting sensitive paths.
	if call.Action == "write" || call.Action == "execute" {
		writeAgyHookDeny(w, "autonomous native writes and commands are disabled for this step")
		return
	}
	if call.IsNetwork() || !call.HasTargetSpec() {
		writeAgyHookAllow(w, nil)
		return
	}
	target := filepath.Clean(call.Target)
	if target == "" || !pathscope.WithinAnyRoot(target, policy.allowedRoots) || pathscope.DeniedPath(target) {
		writeAgyHookDeny(w, "native file path is outside the allowed step scope")
		return
	}
	writeAgyHookAllow(w, nil)
}

func serveAgyFinalize(b *bridge.GateBroker, w http.ResponseWriter, r *http.Request) {
	if !b.Authorized(r) || r.Method != http.MethodPost {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var payload agyHookPayload
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&payload); err != nil {
		http.Error(w, "invalid finalize payload", http.StatusBadRequest)
		return
	}
	_ = b.Finalize(payload.canonicalCallID(), strings.TrimSpace(payload.Error) != "")
	bridge.WriteGateJSON(w, map[string]any{})
}
