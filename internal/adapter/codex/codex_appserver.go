package codex

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/AcSunday/cocogem/internal/adapter/bridge"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/adapter/probe"
	"github.com/AcSunday/cocogem/internal/security/pathscope"
)

// codexAppServer is the bidirectional Codex transport used for
// project_autonomous. Codex executes its own sandboxed commands and asks the
// host before an effect that needs approval; the adapter answers the original
// JSON-RPC request instead of restarting the turn.
type codexRPCResponse struct {
	result   json.RawMessage
	rpcError json.RawMessage
	err      error
}

type codexAppServer struct {
	gate       *bridge.Bridge
	live       *bridge.Liveness
	approver   *bridge.NativeApprover
	stdin      io.WriteCloser
	write      sync.Mutex
	pendingMu  sync.Mutex
	nextID     int
	pending    map[int]chan codexRPCResponse
	readClosed bool
	readErr    error
	threadID   string
	turnID     string
	finished   bool
	failure    error

	agentText     strings.Builder
	deltaSeen     map[string]bool
	reasoningSeen map[string]bool
	completed     map[string]bool
	startedItem   map[string]string
	fileChanges   map[string]json.RawMessage
	roots         []string
	denies        []string
	profile       string
	threadConfig  map[string]any

	// Per-turn token accumulation from thread/tokenUsage/updated notifications.
	// lastTotal deduplicates repeated notifications and lets resumed threads
	// count only this attempt's model calls.
	usageInput          int
	usageCached         int
	usageCacheWrite     int
	usageCacheWriteSeen bool
	usageOutput         int
	usageSeen           bool
	lastTotalValid      bool
	lastTotalInput      int
	lastTotalCached     int
	lastTotalCacheWrite int
	lastTotalOutput     int
}

func prepareCodexAppServer(request contract.Request, workdir string, gate *bridge.Bridge, launch *Plan, profile string, roots, hardlinkDenies []string, threadConfig *map[string]any) ([]string, map[string]string, error) {
	// Reuse the scoped connection/snapshot logic, but launch app-server rather
	// than exec. The app-server owns the thread and approval channel.
	var resolved string
	connectionArgs := []string{}
	env := map[string]string{}
	if launch != nil {
		resolved, connectionArgs, env = launch.Resolved, launch.Args, launch.Env
	} else {
		var err error
		resolved, connectionArgs, env, err = codexConnectionConfig(request.Model)
		if err != nil {
			return nil, nil, err
		}
	}
	fullAccess := request.ExecutionMode == "full_access" && !request.ReadOnly
	shell := !request.ReadOnly && (fullAccess || slices.Contains(request.NativeTools, bridge.NativeCodexCommand) || slices.Contains(request.NativeTools, bridge.NativeBash))
	patch := !request.ReadOnly && (fullAccess || slices.Contains(request.NativeTools, bridge.NativeCodexFile) || slices.Contains(request.NativeTools, bridge.NativeWrite))
	image := fullAccess || slices.Contains(request.NativeTools, bridge.NativeCodexImage)
	entry := map[string]any{
		"slug": resolved, "display_name": resolved, "description": "Scoped collaboration agent", "supported_reasoning_levels": []any{}, "shell_type": "disabled", "visibility": "list", "supported_in_api": true, "priority": 0,
		"support_verbosity": false, "truncation_policy": map[string]any{"mode": "bytes", "limit": 10000}, "experimental_supported_tools": []string{}, "include_skills_usage_instructions": false, "include_apps_usage_instructions": false, "include_plugin_usage_instructions": false,
		"tool_mode": nil, "multi_agent_version": nil, "node_repl_disabled": true, "use_responses_lite": false, "input_modalities": []string{"text"}, "model_messages": map[string]any{"instructions_template": codexInstructionsTemplate(request)},
	}
	if shell {
		entry["shell_type"] = "shell_command"
	}
	if patch {
		entry["apply_patch_tool_type"] = "freeform"
	}
	if image {
		entry["input_modalities"] = []string{"text", "image"}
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
	if request.ExecutionMode == "workspace_autonomous" {
		if err := os.WriteFile(filepath.Join(workdir, "config.toml"), []byte(codexPermissionProfile(profile, roots, hardlinkDenies)), 0600); err != nil {
			return nil, nil, errors.New("write scoped Codex permission profile")
		}
	}
	var disabledMCPServers []string
	if bridge.ManagedNativeSession(request) {
		// Keep the user's own Codex home for a managed session: OAuth refresh,
		// prompt cache and the user's own history all live there. The scoped MCP
		// config still arrives through single-invocation flags, so this never
		// mutates the user's global Codex settings.
		if state := bridge.NativeStateRoot("codex"); state != "" {
			env = bridge.MergeEnv(env, map[string]string{"CODEX_HOME": state})
			var err error
			disabledMCPServers, err = readCodexUserMCPServerNames(state)
			if err != nil {
				return nil, nil, err
			}
		}
	} else if err := snapshotCodexAuth(workdir); err != nil {
		// A disposable run stays in the private workdir; its login snapshot is
		// copied there and never points at the user's real home.
		return nil, nil, err
	}
	nativeWeb := slices.Contains(request.NativeTools, bridge.NativeCodexWeb)
	webSearch := "disabled"
	if nativeWeb {
		webSearch = "live"
	}
	args := []string{"app-server", "--stdio", "--strict-config"}
	args = append(args, connectionArgs...)
	if nativeWeb && hasScopedCodexProvider(args) {
		args = append(args, "-c", "model_providers.cocogem_connection.supports_standalone_web_search=true")
	}
	if request.ThinkingLevel != "" {
		// The scoped catalog reports no reasoning levels, so this explicit
		// config override is the supported per-invocation effort switch. It
		// replaces any configured default carried in the connection snapshot.
		args = withoutReasoningEffort(args)
		args = append(args, "-c", `model_reasoning_effort="`+request.ThinkingLevel+`"`)
	}
	args = append(args, "-c", "model="+quoted(resolved))
	args = append(args, codexDisableMCPServerArgs(disabledMCPServers)...)
	features := map[string]any{}
	for _, config := range []string{"approval_policy=\"on-request\"", "model_catalog_json=" + quoted(path), "web_search=" + quoted(webSearch), "skills.include_instructions=false", "project_doc_max_bytes=0", "tools.update_plan.enabled=false", "tools.experimental_request_user_input.enabled=false", "mcp_servers.cocogem.url=" + quoted(gate.URL()), "mcp_servers.cocogem.bearer_token_env_var=\"COCOGEM_MCP_TOKEN\"", "mcp_servers.cocogem.default_tools_approval_mode=\"auto\"", codexShellEnvFlag()} {
		args = append(args, "-c", config)
	}
	for _, feature := range codexFeatureKeys {
		enabled := feature == "shell_tool" && shell || feature == "view_image" && image
		features[feature] = enabled
		args = append(args, "-c", fmt.Sprintf("features.%s=%t", feature, enabled))
	}
	if (request.ExecutionMode == "workspace_autonomous" || request.ReadOnly) && threadConfig != nil {
		toolConfig := map[string]any{}
		for _, tool := range request.Tools {
			toolConfig[tool.Name] = map[string]any{"approval_mode": "approve"}
		}
		cocogem := map[string]any{"url": gate.URL(), "bearer_token_env_var": "COCOGEM_MCP_TOKEN", "default_tools_approval_mode": "auto"}
		if len(toolConfig) != 0 {
			cocogem["tools"] = toolConfig
		}
		mcpServers := map[string]any{"cocogem": cocogem}
		for _, name := range disabledMCPServers {
			mcpServers[name] = map[string]any{"enabled": false}
		}
		thread := map[string]any{
			"model":                    resolved,
			"model_catalog_json":       path,
			"approval_policy":          "on-request",
			"web_search":               webSearch,
			"skills":                   map[string]any{"include_instructions": false},
			"project_doc_max_bytes":    0,
			"features":                 features,
			"mcp_servers":              mcpServers,
			"shell_environment_policy": map[string]any{"exclude": codexShellEnvExclusions, "ignore_default_excludes": false},
			"default_permissions":      profile,
			"permissions": map[string]any{profile: map[string]any{
				"filesystem":      codexFilesystemEntries(roots, hardlinkDenies, request.ReadOnly),
				"workspace_roots": codexWorkspaceRoots(roots),
				"network":         map[string]any{"enabled": false},
			}},
		}
		if request.ReadOnly {
			thread["sandbox"] = "read-only"
		}
		if request.ThinkingLevel != "" {
			thread["model_reasoning_effort"] = request.ThinkingLevel
		}
		*threadConfig = thread
	}
	for _, tool := range request.Tools {
		args = append(args, "-c", "mcp_servers.cocogem.tools."+tool.Name+".approval_mode=\"approve\"")
	}
	env = bridge.MergeEnv(env, map[string]string{"COCOGEM_MCP_TOKEN": gate.Token()})
	if _, set := env["CODEX_HOME"]; !set {
		// A disposable or unmanaged run stays in the private workdir; a managed
		// session already chose the user's own Codex home above.
		env["CODEX_HOME"] = workdir
	}
	return args, env, nil
}

// codexExecutableReadPaths returns narrow read-only paths for a standalone
// Codex binary installed under $HOME (outside system paths covered by :minimal)
// so Codex's Seatbelt fs sandbox helper can execvp codex without exposing
// $HOME or ~/.codex state/credentials.
func codexExecutableReadPaths() []string {
	exe, err := exec.LookPath("codex")
	if err != nil || exe == "" {
		return nil
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return nil
	}
	home = pathscope.ResolvePhysical(filepath.Clean(home))
	codexDir := pathscope.ResolvePhysical(filepath.Join(home, ".codex"))
	absExe, err := filepath.Abs(exe)
	if err != nil {
		return nil
	}
	resolved, err := filepath.EvalSymlinks(absExe)
	if err != nil {
		resolved = pathscope.ResolvePhysical(filepath.Clean(absExe))
	} else {
		resolved = pathscope.ResolvePhysical(filepath.Clean(resolved))
	}
	if resolved == "" || resolved == home || resolved == codexDir || !pathscope.WithinAnyRoot(resolved, []string{home}) {
		return nil
	}
	target := resolved
	binDir := filepath.Dir(resolved)
	pkgDir := filepath.Dir(binDir)
	if filepath.Base(binDir) == "bin" && pkgDir != "" && pkgDir != home && pkgDir != codexDir && pathscope.WithinAnyRoot(pkgDir, []string{home}) {
		if info, statErr := os.Stat(filepath.Join(pkgDir, "codex-package.json")); statErr == nil && !info.IsDir() {
			target = pkgDir
		}
	}
	return []string{target}
}

func codexFilesystemEntries(roots, hardlinkDenies []string, readOnly bool) map[string]any {
	mode := "write"
	if readOnly {
		mode = "read"
	}
	entries := map[string]any{":root": "deny", ":minimal": "read", ":workspace_roots": mode}
	for _, path := range codexExecutableReadPaths() {
		entries[path] = "read"
	}
	for _, path := range hardlinkDenies {
		if path != "" {
			entries[pathscope.ResolvePhysical(path)] = "deny"
		}
	}
	return entries
}

func codexWorkspaceRoots(roots []string) map[string]any {
	out := map[string]any{}
	for _, root := range codexNativeRoots(roots...) {
		out[root] = true
	}
	return out
}

// codexPermissionProfile builds the narrow named profile. The explicit
// :root deny is load-bearing: Codex only refuses an implicit unsandboxed retry
// after a sandbox denial when the policy has an explicit denied-read entry.
// Without it, an accepted command can be retried outside the sandbox. Exact
// project/task roots stay writable and exact hardlink aliases are denied.
func codexPermissionProfile(profile string, roots, hardlinkDenies []string) string {
	quoted := func(value string) string { raw, _ := json.Marshal(value); return string(raw) }
	var out strings.Builder
	out.WriteString("default_permissions = " + quoted(profile) + "\n\n[permissions." + quoted(profile) + ".filesystem]\n")
	out.WriteString("\":root\" = \"deny\"\n\":minimal\" = \"read\"\n\":workspace_roots\" = \"write\"\n")
	denied := map[string]bool{}
	denies := make([]string, 0, len(hardlinkDenies))
	for _, path := range hardlinkDenies {
		if path == "" {
			continue
		}
		resolved := pathscope.ResolvePhysical(path)
		if !denied[resolved] {
			denied[resolved] = true
			denies = append(denies, resolved)
		}
	}
	for _, path := range codexExecutableReadPaths() {
		if denied[path] {
			continue
		}
		out.WriteString(quoted(path) + " = \"read\"\n")
	}
	for _, path := range denies {
		out.WriteString(quoted(path) + " = \"deny\"\n")
	}
	out.WriteString("\n[permissions." + quoted(profile) + ".workspace_roots]\n")
	seen := map[string]bool{}
	for _, root := range roots {
		if root == "" {
			continue
		}
		absolute, err := filepath.Abs(root)
		if err != nil {
			continue
		}
		absolute = pathscope.ResolvePhysical(filepath.Clean(absolute))
		if seen[absolute] {
			continue
		}
		seen[absolute] = true
		out.WriteString(quoted(absolute) + " = true\n")
	}
	out.WriteString("\n[permissions." + quoted(profile) + ".network]\nenabled = false\n")
	return out.String()
}

// snapshotCodexAuth forwards the existing local Codex login into the private
// CODEX_HOME so a default openai provider keeps working without a new login.
// The copy is private 0600 and stays outside the project/task write roots.
func snapshotCodexAuth(workdir string) error {
	home, err := codexHome()
	if err != nil {
		return err
	}
	source := filepath.Join(home, "auth.json")
	info, err := os.Stat(source)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4<<20 {
		return errors.New("native Codex authentication snapshot is unavailable")
	}
	target := filepath.Join(workdir, "auth.json")
	if filepath.Clean(source) == filepath.Clean(target) {
		return nil
	}
	data, err := os.ReadFile(source)
	if err != nil {
		return errors.New("read native Codex authentication snapshot")
	}
	if err := os.WriteFile(target, data, 0600); err != nil {
		return errors.New("write scoped Codex authentication snapshot")
	}
	return nil
}

var (
	codexProfileSecretOnce sync.Once
	codexProfileSecret     [32]byte
	codexProfileSecretOK   bool
)

func initCodexProfileSecret() bool {
	codexProfileSecretOnce.Do(func() {
		if _, err := rand.Read(codexProfileSecret[:]); err == nil {
			codexProfileSecretOK = true
		}
	})
	return codexProfileSecretOK
}

// newCodexProfileName derives a deterministic per-session profile name using a
// process-ephemeral HMAC secret when sessionKey is set, keeping resumed threads
// stable while remaining cryptographically unguessable to untrusted repository
// .codex/config.toml files. Ephemeral runs fall back to a fresh random nonce.
func newCodexProfileName(sessionKey string) string {
	if sessionKey != "" && initCodexProfileSecret() {
		mac := hmac.New(sha256.New, codexProfileSecret[:])
		_, _ = mac.Write([]byte(sessionKey))
		sum := mac.Sum(nil)
		return "cocogem-project-" + hex.EncodeToString(sum[:12])
	}
	var nonce [12]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return ""
	}
	return "cocogem-project-" + hex.EncodeToString(nonce[:])
}

func codexInstructionsTemplate(request contract.Request) string {
	if system := strings.TrimSpace(request.System); system != "" {
		return system
	}
	return "You are a collaboration agent. Use only the tools supplied for this step. Follow the supplied task and finish this turn."
}

func codexNamedProfileSupported(version string) bool {
	if runtime.GOOS != "darwin" {
		// Named filesystem profiles are only installed-verified on macOS. Other
		// platforms must use the scoped host path until their boundary is tested.
		return false
	}
	parsed, _, ok := probe.ParseVersion(version)
	if !ok {
		return false
	}
	return probe.VersionAtLeast(parsed, [3]int{0, 166, 0})
}

func codexNativeRoots(roots ...string) []string {
	out := make([]string, 0, len(roots))
	seen := map[string]bool{}
	for _, root := range roots {
		if root == "" {
			continue
		}
		absolute, err := filepath.Abs(root)
		if err != nil {
			continue
		}
		absolute = pathscope.ResolvePhysical(filepath.Clean(absolute))
		if seen[absolute] {
			continue
		}
		seen[absolute] = true
		out = append(out, absolute)
	}
	return out
}

func withoutNativeImageTool(tools []string) []string {
	out := make([]string, 0, len(tools))
	for _, tool := range tools {
		if tool == bridge.NativeCodexImage {
			continue
		}
		out = append(out, tool)
	}
	return out
}

func withoutNativeFileEffectTools(tools []string) []string {
	out := make([]string, 0, len(tools))
	for _, tool := range tools {
		switch tool {
		case bridge.NativeCodexCommand, bridge.NativeCodexFile, bridge.NativeCodexImage, bridge.NativeBash, bridge.NativeWrite:
			continue
		}
		out = append(out, tool)
	}
	return out
}

func (Driver) streamCodexAppServer(ctx context.Context, cmd *exec.Cmd, gate *bridge.Bridge, live *bridge.Liveness, prompt string, approver *bridge.NativeApprover, profile string, roots, denies []string, threadConfig map[string]any) error {
	if err := bridge.ConfigureProcess(cmd); err != nil {
		return err
	}
	stderr := bridge.NewBoundedBuffer(8192, true)
	cmd.Stderr = stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return contract.NewFailure(contract.FailureProcess, "open native CLI output")
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return contract.NewFailure(contract.FailureProcess, "open native CLI input")
	}
	if err := cmd.Start(); err != nil {
		return contract.NewFailure(contract.FailureProcess, "start native CLI: executable unavailable")
	}
	if live != nil {
		live.Dispatched()
	}
	server := &codexAppServer{gate: gate, live: live, approver: approver, stdin: stdin, pending: map[int]chan codexRPCResponse{}, deltaSeen: map[string]bool{}, reasoningSeen: map[string]bool{}, completed: map[string]bool{}, startedItem: map[string]string{}, fileChanges: map[string]json.RawMessage{}, roots: roots, denies: denies, profile: profile, threadConfig: threadConfig}
	identity, owned, err := bridge.InspectOwnership(cmd.Process.Pid, cmd.Path)
	if err != nil {
		bridge.TerminateProcess(cmd)
		_ = cmd.Wait()
		return contract.NewFailure(contract.FailureProcessUncertain, "native CLI process ownership could not be recorded")
	}
	if owned {
		if err := gate.Emit("native_process", map[string]any{"pid": identity.PID, "pgid": identity.PGID, "start": identity.Start, "executable": identity.Executable}); err != nil {
			bridge.TerminateProcess(cmd)
			_ = cmd.Wait()
			return err
		}
	}
	joinCancel := bridge.WatchCancel(ctx, func() { bridge.TerminateProcess(cmd) })
	streamErr := server.serve(ctx, stdout, prompt)
	if streamErr != nil {
		bridge.TerminateProcess(cmd)
	}
	_ = stdin.Close()
	waitDone := make(chan error, 1)
	go func() { waitDone <- cmd.Wait() }()
	var waitErr error
	select {
	case waitErr = <-waitDone:
	case <-time.After(2 * time.Second):
		bridge.TerminateProcess(cmd)
		waitErr = <-waitDone
	}
	joinCancel()
	groupErr := bridge.ConvergeProcessGroup(cmd, identity, owned)
	if bridge.DebugNative() && stderr.String() != "" {
		fmt.Fprintf(os.Stderr, "native debug: codex stderr=%s\n", stderr.String())
	}
	return bridge.StreamFailure(ctx.Err(), groupErr, streamErr, waitErr)
}

func (s *codexAppServer) writeMessage(value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return contract.NewFailure(contract.FailureProtocol, "cannot encode Codex request")
	}
	s.write.Lock()
	defer s.write.Unlock()
	if _, err := s.stdin.Write(append(raw, '\n')); err != nil {
		return contract.NewFailure(contract.FailureProcess, "Codex app-server control stream is unavailable")
	}
	return nil
}

func (s *codexAppServer) request(ctx context.Context, method string, params any) (json.RawMessage, error) {
	wait := make(chan codexRPCResponse, 1)
	s.pendingMu.Lock()
	if s.readClosed {
		err := s.readErr
		s.pendingMu.Unlock()
		if err != nil {
			return nil, err
		}
		return nil, contract.NewFailure(contract.FailureProtocol, "Codex app-server closed before answering %s", contract.SafeToken(strings.ReplaceAll(method, "/", "_")))
	}
	if s.pending == nil {
		s.pending = map[int]chan codexRPCResponse{}
	}
	s.nextID++
	id := s.nextID
	s.pending[id] = wait
	s.pendingMu.Unlock()
	defer func() {
		s.pendingMu.Lock()
		delete(s.pending, id)
		s.pendingMu.Unlock()
	}()
	if bridge.DebugNative() {
		raw, _ := json.Marshal(params)
		fmt.Fprintf(os.Stderr, "native debug: codex request %s params=%s\n", method, bridge.TruncateDebug(raw))
	}
	if err := s.writeMessage(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		return nil, err
	}
	select {
	case resp := <-wait:
		if resp.err != nil {
			return nil, resp.err
		}
		if trimmed := bytes.TrimSpace(resp.rpcError); len(trimmed) != 0 && !bytes.Equal(trimmed, []byte("null")) {
			var rpcErr struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			}
			_ = json.Unmarshal(trimmed, &rpcErr)
			detail := strings.TrimSpace(rpcErr.Message)
			if detail == "" {
				detail = string(trimmed)
			}
			return nil, contract.ClassifiedNativeFailure("", "rpc_"+contract.SafeToken(strings.ReplaceAll(method, "/", "_")), detail)
		}
		if bridge.DebugNative() {
			fmt.Fprintf(os.Stderr, "native debug: codex %s result=%s\n", method, bridge.TruncateDebug(resp.result))
		}
		return resp.result, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(60 * time.Second):
		return nil, contract.NewFailure(contract.FailureProtocol, "Codex app-server did not answer %s", contract.SafeToken(strings.ReplaceAll(method, "/", "_")))
	}
}

type codexMessage struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  json.RawMessage `json:"error"`
}

func (s *codexAppServer) serve(ctx context.Context, reader io.Reader, prompt string) error {
	done := make(chan error, 1)
	go func() { done <- s.readLoop(ctx, reader) }()
	initialized := make(chan error, 1)
	go func() {
		_, err := s.request(ctx, "initialize", map[string]any{"clientInfo": map[string]any{"name": "cocogem", "version": "0.1.0"}})
		initialized <- err
	}()
	select {
	case err := <-initialized:
		if err != nil {
			return err
		}
	case err := <-done:
		if err == nil {
			err = contract.NewFailure(contract.FailureProtocol, "Codex app-server exited before initialization")
		}
		return err
	}
	if err := s.writeMessage(map[string]any{"jsonrpc": "2.0", "method": "initialized", "params": map[string]any{}}); err != nil {
		return err
	}
	// Keep every native command behind a before-effect host callback. The
	// explicit :root deny in the named profile makes sandbox denial
	// non-escalatable, so an accepted command cannot be retried outside it.
	approvalPolicy := "untrusted"
	managed := s.gate != nil && s.gate.ManagedSession()
	resuming := managed && s.gate.SessionMode() == "resume" && s.gate.SessionID() != ""
	threadParams := map[string]any{
		"cwd": s.gate.CWD(), "ephemeral": !managed, "approvalPolicy": approvalPolicy,
		"approvalsReviewer": "user",
	}
	if s.gate != nil && s.gate.ReadOnly() {
		threadParams["sandbox"] = "read-only"
	} else if s.gate != nil && s.gate.NativeFullAccess() {
		threadParams["sandbox"] = "danger-full-access"
	} else if len(s.threadConfig) != 0 {
		threadParams["config"] = s.threadConfig
	}
	method := "thread/start"
	if resuming {
		method = "thread/resume"
		threadParams["threadId"] = s.gate.SessionID()
	}
	thread, err := s.request(ctx, method, threadParams)
	if err != nil {
		return err
	}
	var started struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	if json.Unmarshal(thread, &started) != nil || started.Thread.ID == "" {
		return contract.NewFailure(contract.FailureProtocol, "Codex app-server returned an invalid thread identity")
	}
	s.threadID = started.Thread.ID
	if !s.gate.NativeFullAccess() {
		if err := s.gate.Notice("codex_external_scope_unavailable", "Codex app-server approvals cannot express a one-time outside path or call scope; native outside effects stay denied and host MCP tools remain the scoped fallback"); err != nil {
			return err
		}
	}
	if err := s.gate.AcknowledgeSession("codex", s.threadID, "native_home"); err != nil {
		return err
	}
	turnParams := map[string]any{
		"threadId": s.threadID, "input": []any{map[string]any{"type": "text", "text": prompt}},
		"approvalPolicy": approvalPolicy,
	}
	if s.gate.ReadOnly() {
		turnParams["sandboxPolicy"] = map[string]any{"type": "readOnly"}
	} else if s.gate.NativeFullAccess() {
		turnParams["sandboxPolicy"] = map[string]any{"type": "dangerFullAccess"}
	}
	if _, err := s.request(ctx, "turn/start", turnParams); err != nil {
		return err
	}
	select {
	case err := <-done:
		if bridge.DebugNative() {
			fmt.Fprintf(os.Stderr, "native debug: codex serve done err=%v\n", err)
		}
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *codexAppServer) readLoop(ctx context.Context, reader io.Reader) (loopErr error) {
	defer func() {
		closeErr := loopErr
		if closeErr == nil {
			closeErr = contract.NewFailure(contract.FailureProtocol, "Codex app-server closed before answering request")
		}
		s.pendingMu.Lock()
		s.readClosed = true
		s.readErr = closeErr
		for id, wait := range s.pending {
			delete(s.pending, id)
			wait <- codexRPCResponse{err: closeErr}
		}
		s.pendingMu.Unlock()
	}()
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 4096), bridge.MaxCLIFrameBytes)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var message codexMessage
		if json.Unmarshal(line, &message) != nil || message.Method == "" && len(message.ID) == 0 {
			return contract.NewFailure(contract.FailureProtocol, "Codex app-server emitted a malformed frame")
		}
		if message.Method == "" {
			var id int
			if json.Unmarshal(message.ID, &id) == nil {
				s.pendingMu.Lock()
				wait, ok := s.pending[id]
				if ok {
					delete(s.pending, id)
				}
				s.pendingMu.Unlock()
				if ok {
					if bridge.DebugNative() {
						fmt.Fprintf(os.Stderr, "native debug: codex response raw=%s\n", bridge.TruncateDebug(line))
					}
					wait <- codexRPCResponse{result: message.Result, rpcError: message.Error}
					continue
				}
			}
			continue
		}
		if len(message.ID) != 0 {
			if err := s.handleServerRequest(ctx, message); err != nil {
				return err
			}
			continue
		}
		if err := s.handleNotification(message); err != nil {
			return err
		}
		if s.finished {
			break
		}
	}
	if bridge.DebugNative() {
		fmt.Fprintf(os.Stderr, "native debug: codex read loop ended finished=%v failure=%v\n", s.finished, s.failure)
	}
	if err := scanner.Err(); err != nil {
		return contract.NewFailure(contract.FailureProtocol, "Codex app-server output could not be read")
	}
	if s.failure != nil {
		return s.failure
	}
	if !s.finished {
		return contract.NewFailure(contract.FailureProtocol, "Codex app-server ended without a confirmed turn result")
	}
	return s.gate.RequireTools()
}

func (s *codexAppServer) handleServerRequest(ctx context.Context, message codexMessage) error {
	if bridge.DebugNative() {
		fmt.Fprintf(os.Stderr, "native debug: codex server request %s params=%s\n", message.Method, bridge.TruncateDebug(message.Params))
	}
	var params struct {
		ThreadID    string          `json:"threadId"`
		TurnID      string          `json:"turnId"`
		ItemID      string          `json:"itemId"`
		CallID      string          `json:"callId"`
		Command     json.RawMessage `json:"command"`
		CWD         string          `json:"cwd"`
		Reason      string          `json:"reason"`
		Kind        string          `json:"kind"`
		GrantRoot   string          `json:"grantRoot"`
		FileChanges json.RawMessage `json:"fileChanges"`
	}
	_ = json.Unmarshal(message.Params, &params)
	rawID := bridge.FirstString(params.ItemID, params.CallID)
	callID := "cli:" + contract.SafeToken(rawID)
	if rawID == "" {
		callID = "cli:codex-approval"
	}
	switch message.Method {
	case "item/permissions/requestApproval":
		// The installed response only offers turn/session scope. Returning the
		// requested profile would turn one host approval into broader authority,
		// so an unrepresentable permission overlay is denied instead of widened.
		if s.gate != nil {
			_ = s.gate.Notice("codex_permission_scope_unrepresentable", "Codex requested a permission overlay that can only be granted for the whole turn; it was declined and host MCP tools remain available")
		}
		return s.writeMessage(map[string]any{"jsonrpc": "2.0", "id": message.ID, "result": map[string]any{"permissions": map[string]any{}, "scope": "turn"}})
	case "mcpServer/elicitation/request":
		return s.writeMessage(map[string]any{"jsonrpc": "2.0", "id": message.ID, "result": map[string]any{"action": "decline"}})
	case "item/tool/requestUserInput":
		return s.writeMessage(map[string]any{"jsonrpc": "2.0", "id": message.ID, "result": map[string]any{"answers": map[string]any{}}})
	case "item/tool/call":
		return s.writeMessage(map[string]any{"jsonrpc": "2.0", "id": message.ID, "result": map[string]any{"success": false, "errorMessage": "dynamic tool calls are not permitted"}})
	case "item/fileChange/requestApproval", "applyPatchApproval":
		legacyReview := message.Method == "applyPatchApproval"
		changes := params.FileChanges
		if len(changes) == 0 {
			changes = s.fileChanges[rawID]
		}
		paths, ok := codexChangePaths(changes)
		if !ok || len(paths) == 0 {
			// Without the exact changed paths the host cannot bind authority to
			// this effect. The approval request carries no patch by itself.
			if s.gate != nil {
				_ = s.gate.Notice("codex_filechange_unrepresentable", "a file-change approval did not include its exact changed paths; the patch was declined")
			}
			return s.declineServerRequest(message, legacyReview)
		}
		baseCWD := bridge.FirstString(params.CWD, s.gate.CWD())
		resolvedPaths := make([]string, 0, len(paths))
		seen := map[string]struct{}{}
		for _, path := range paths {
			checkPath := path
			if !filepath.IsAbs(checkPath) && baseCWD != "" {
				checkPath = filepath.Join(baseCWD, checkPath)
			}
			resolved := pathscope.ResolvePhysical(checkPath)
			if resolved == "" {
				resolved = filepath.Clean(checkPath)
			}
			if _, dup := seen[resolved]; dup {
				continue
			}
			seen[resolved] = struct{}{}
			resolvedPaths = append(resolvedPaths, resolved)
		}
		resolvedGrantRoot := params.GrantRoot
		if resolvedGrantRoot != "" {
			if !filepath.IsAbs(resolvedGrantRoot) && baseCWD != "" {
				resolvedGrantRoot = filepath.Join(baseCWD, resolvedGrantRoot)
			}
			if physical := pathscope.ResolvePhysical(resolvedGrantRoot); physical != "" {
				resolvedGrantRoot = physical
			}
		}
		if !s.gate.NativeFullAccess() {
			outside := []string{}
			for _, resolved := range resolvedPaths {
				if !pathscope.WithinAnyRoot(resolved, s.roots) {
					outside = append(outside, resolved)
				}
			}
			if resolvedGrantRoot != "" && !pathscope.WithinAnyRoot(resolvedGrantRoot, s.roots) {
				outside = append(outside, resolvedGrantRoot)
			}
			if len(outside) != 0 {
				if s.gate != nil {
					_ = s.gate.Notice("codex_filechange_outside", "a file-change approval touched a path outside this invocation's OS boundary; the patch was declined and host MCP tools remain available")
				}
				return s.declineServerRequest(message, legacyReview)
			}
		}
		for i, target := range resolvedPaths {
			targetCallID := callID
			if i > 0 {
				targetCallID = fmt.Sprintf("%s:%d", callID, i)
			}
			input, _ := json.Marshal(map[string]any{"changes": changes, "paths": resolvedPaths, "path": target, "cwd": baseCWD, "grant_root": resolvedGrantRoot})
			authorization, err := s.approver.Authorize(ctx, targetCallID, "Edit", input, params.Reason)
			if err != nil {
				_ = s.declineServerRequest(message, legacyReview)
				return err
			}
			if !authorization.Allow {
				return s.declineServerRequest(message, legacyReview)
			}
		}
		if bridge.DebugNative() {
			fmt.Fprintf(os.Stderr, "native debug: codex approval response id=%s decision=accept\n", message.ID)
		}
		if legacyReview {
			return s.writeMessage(map[string]any{"jsonrpc": "2.0", "id": message.ID, "result": map[string]any{"decision": "approved"}})
		}
		return s.writeMessage(map[string]any{"jsonrpc": "2.0", "id": message.ID, "result": map[string]any{"decision": "accept"}})
	case "item/commandExecution/requestApproval", "execCommandApproval":
		legacyReview := message.Method == "execCommandApproval"
		if params.Kind == "writeStdin" {
			if s.gate != nil {
				_ = s.gate.Notice("codex_stdin_scope_unrepresentable", "Codex requested terminal stdin authority without an exact call scope; it was declined")
			}
			return s.declineServerRequest(message, legacyReview)
		}
		command := codexCommandString(params.Command)
		input := json.RawMessage(`{}`)
		if command != "" {
			input, _ = json.Marshal(map[string]string{"command": command, "cwd": params.CWD})
		}
		if !s.gate.NativeFullAccess() && command != "" {
			commandCWD := bridge.FirstString(params.CWD, s.gate.CWD())
			if commandCWD != "" && !pathscope.WithinAnyRoot(commandCWD, s.roots) {
				if s.gate != nil {
					_ = s.gate.Notice("codex_external_scope_unavailable", "Codex cannot authorize a native command in an outside working directory for one call; it was declined and host MCP tools remain the scoped fallback")
				}
				return s.declineServerRequest(message, legacyReview)
			}
			action, _, targets, network := bridge.ClassifyNativeCall("Bash", input, commandCWD, s.roots)
			if !network && action == "execute" {
				if outside := bridge.FirstOutside(targets, s.roots); outside != "" {
					if s.gate != nil {
						_ = s.gate.Notice("codex_external_scope_unavailable", "Codex cannot authorize an exact outside native command target for one call; it was declined and host MCP tools remain the scoped fallback")
					}
					// Do not consume a host approval for an operation the named
					// profile cannot represent as a one-call outside scope.
					return s.declineServerRequest(message, legacyReview)
				}
			}
		}
		return s.authorizeServerRequest(ctx, message, callID, "Bash", input, params.Reason, legacyReview)
	default:
		return s.writeMessage(map[string]any{
			"jsonrpc": "2.0",
			"id":      message.ID,
			"error":   map[string]any{"code": -32601, "message": "method not found"},
		})
	}
}

func (s *codexAppServer) authorizeServerRequest(ctx context.Context, message codexMessage, callID, name string, input json.RawMessage, reason string, legacyReview bool) error {
	authorization, err := s.approver.Authorize(ctx, callID, name, input, reason)
	if err != nil {
		_ = s.declineServerRequest(message, legacyReview)
		return err
	}
	if !authorization.Allow {
		return s.declineServerRequest(message, legacyReview)
	}
	if bridge.DebugNative() {
		fmt.Fprintf(os.Stderr, "native debug: codex approval response id=%s decision=accept\n", message.ID)
	}
	if legacyReview {
		return s.writeMessage(map[string]any{"jsonrpc": "2.0", "id": message.ID, "result": map[string]any{"decision": "approved"}})
	}
	return s.writeMessage(map[string]any{"jsonrpc": "2.0", "id": message.ID, "result": map[string]any{"decision": "accept"}})
}

func (s *codexAppServer) declineServerRequest(message codexMessage, legacyReview bool) error {
	if legacyReview {
		return s.writeMessage(map[string]any{"jsonrpc": "2.0", "id": message.ID, "result": map[string]any{"decision": map[string]any{"denied": map[string]any{"rejection": "declined by the host boundary"}}}})
	}
	return s.writeMessage(map[string]any{"jsonrpc": "2.0", "id": message.ID, "result": map[string]any{"decision": "decline"}})
}

func codexCommandString(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	var single string
	if json.Unmarshal(trimmed, &single) == nil {
		return single
	}
	var argv []string
	if json.Unmarshal(trimmed, &argv) != nil || len(argv) == 0 {
		return ""
	}
	if len(argv) == 3 && (argv[1] == "-c" || argv[1] == "-lc") {
		switch filepath.Base(argv[0]) {
		case "sh", "bash", "zsh":
			return argv[2]
		}
	}
	quoted := make([]string, len(argv))
	for i, arg := range argv {
		quoted[i] = bridge.ShellQuote(arg)
	}
	return strings.Join(quoted, " ")
}

// firstString lives in bridge.FirstString.

func (s *codexAppServer) handleNotification(message codexMessage) error {
	if bridge.DebugNative() {
		fmt.Fprintf(os.Stderr, "native debug: codex notification %s\n", message.Method)
	}
	switch message.Method {
	case "thread/tokenUsage/updated":
		if bridge.DebugNative() {
			fmt.Fprintf(os.Stderr, "native debug: codex %s params=%s\n", message.Method, bridge.TruncateDebug(message.Params))
		}
		return s.handleTokenUsage(message.Params)
	case "thread/started", "turn/started", "thread/status/changed", "turn/plan/updated", "turn/diff/updated", "serverRequest/resolved", "mcpServer/startupStatus/updated", "account/updated", "account/rateLimits/updated", "warning", "deprecationNotice", "hook/started", "hook/completed", "item/autoApprovalReview/started", "item/autoApprovalReview/completed", "autoApprovalReview/strictReviewRequired", "remoteControl/status/changed":
		if bridge.DebugNative() {
			fmt.Fprintf(os.Stderr, "native debug: codex %s params=%s\n", message.Method, bridge.TruncateDebug(message.Params))
		}
		return nil
	case "item/fileChange/patchUpdated":
		var params struct {
			ItemID  string          `json:"itemId"`
			Changes json.RawMessage `json:"changes"`
		}
		if json.Unmarshal(message.Params, &params) != nil {
			return contract.NewFailure(contract.FailureProtocol, "Codex emitted an invalid file-change patch update")
		}
		if params.ItemID != "" && len(params.Changes) != 0 {
			if s.fileChanges == nil {
				s.fileChanges = map[string]json.RawMessage{}
			}
			s.fileChanges[params.ItemID] = append(json.RawMessage{}, params.Changes...)
		}
		return nil
	case "error":
		var params struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
			WillRetry bool `json:"willRetry"`
		}
		_ = json.Unmarshal(message.Params, &params)
		if params.WillRetry {
			if s.gate != nil {
				_ = s.gate.Notice("codex_retry", "Codex reported a transient error and is retrying")
			}
			return nil
		}
		s.failure = contract.ClassifiedNativeFailure("", "codex_error", params.Error.Message)
		return nil
	case "item/agentMessage/delta":
		var params struct {
			Delta  string `json:"delta"`
			ItemID string `json:"itemId"`
		}
		if json.Unmarshal(message.Params, &params) != nil {
			return contract.NewFailure(contract.FailureProtocol, "Codex emitted an invalid message delta")
		}
		if params.Delta == "" {
			return nil
		}
		s.deltaSeen[params.ItemID] = true
		if s.live != nil {
			s.live.Valid("text")
		}
		return s.gate.Emit("text", map[string]any{"text": params.Delta, "activity": strings.TrimSpace(params.Delta) != ""})
	case "item/reasoning/summaryPartAdded":
		var params struct {
			ItemID string `json:"itemId"`
		}
		if json.Unmarshal(message.Params, &params) == nil && params.ItemID != "" && s.reasoningSeen[params.ItemID] && s.gate != nil {
			return s.gate.Emit("thinking", map[string]any{"block_id": "codex:" + params.ItemID, "text": "\n\n"})
		}
		return nil
	case "item/reasoning/summaryTextDelta", "item/reasoning/textDelta":
		var params struct {
			Delta  string `json:"delta"`
			ItemID string `json:"itemId"`
		}
		if json.Unmarshal(message.Params, &params) != nil || params.Delta == "" {
			return nil
		}
		if s.reasoningSeen == nil {
			s.reasoningSeen = map[string]bool{}
		}
		if params.ItemID != "" {
			s.reasoningSeen[params.ItemID] = true
		}
		if strings.TrimSpace(params.Delta) != "" {
			if s.live != nil {
				s.live.Valid("reasoning")
			}
			if s.gate != nil {
				if err := s.gate.Activity(bridge.ActivityReasoning); err != nil {
					return err
				}
			}
		}
		if s.gate != nil {
			return s.gate.Emit("thinking", map[string]any{"block_id": "codex:" + params.ItemID, "text": params.Delta})
		}
		return nil
	case "item/started", "item/completed":
		var params struct {
			Item struct {
				ID      string          `json:"id"`
				Type    string          `json:"type"`
				Text    string          `json:"text"`
				Summary json.RawMessage `json:"summary"`
				Content json.RawMessage `json:"content"`
				Command string          `json:"command"`
				Server  string          `json:"server"`
				Tool    string          `json:"tool"`
				Status  string          `json:"status"`
				Error   json.RawMessage `json:"error"`
				Changes json.RawMessage `json:"changes"`
			} `json:"item"`
		}
		if json.Unmarshal(message.Params, &params) != nil || params.Item.ID == "" || params.Item.Type == "" {
			return contract.NewFailure(contract.FailureProtocol, "Codex emitted an invalid thread item")
		}
		switch params.Item.Type {
		case "userMessage":
			return nil
		case "agentMessage":
			if message.Method == "item/completed" && !s.deltaSeen[params.Item.ID] && params.Item.Text != "" {
				if s.live != nil {
					s.live.Valid("text")
				}
				if err := s.gate.Emit("text", map[string]any{"text": params.Item.Text, "activity": true}); err != nil {
					return err
				}
			}
		case "commandExecution":
			id := "cli:" + params.Item.ID
			if message.Method == "item/started" {
				s.startedItem[params.Item.ID] = "Bash"
				if s.live != nil {
					s.live.Valid("tool_call")
				}
				input, _ := json.Marshal(map[string]string{"command": params.Item.Command})
				return s.gate.Emit("tool_started", map[string]any{"tool_call_id": id, "name": "Bash", "input": input, "origin": "native"})
			}
			if s.completed[params.Item.ID] {
				return nil
			}
			s.completed[params.Item.ID] = true
			status := "ok"
			if params.Item.Status != "" && params.Item.Status != "completed" {
				status = "error"
			}
			return s.gate.Emit("tool_finished", map[string]any{"tool_call_id": id, "name": "Bash", "status": status, "output": "", "origin": "native"})
		case "fileChange":
			// v2 file-change approvals carry only the item id; bind the actual
			// changed paths from the streamed item before any approval can run.
			if len(params.Item.Changes) != 0 {
				s.fileChanges[params.Item.ID] = append(json.RawMessage{}, params.Item.Changes...)
			}
			id := "cli:" + params.Item.ID
			if message.Method == "item/completed" && !s.completed[params.Item.ID] {
				s.completed[params.Item.ID] = true
				if s.live != nil {
					s.live.Valid("tool_result")
				}
				status := "ok"
				if params.Item.Status != "" && params.Item.Status != "completed" {
					status = "error"
				}
				payload := map[string]any{"tool_call_id": id, "name": "Edit", "status": status, "origin": "native"}
				if paths, ok := codexChangePaths(s.fileChanges[params.Item.ID]); ok && len(paths) > 0 {
					if encoded, err := json.Marshal(map[string]any{"path": paths[0], "paths": paths}); err == nil {
						payload["input"] = json.RawMessage(encoded)
					}
				}
				return s.gate.Emit("tool_finished", payload)
			}
		case "mcpToolCall":
			if params.Item.Server != "cocogem" {
				return contract.NewFailure(contract.FailureProtocol, "Codex app-server requested an unapproved MCP server: %s", contract.SafeToken(params.Item.Server))
			}
			if s.live != nil {
				s.live.Valid("tool_call")
			}
		case "webSearch":
			if s.live != nil {
				s.live.Valid("tool_call")
			}
		case "reasoning":
			if s.live != nil {
				s.live.Valid("reasoning")
			}
			if message.Method == "item/completed" && !s.reasoningSeen[params.Item.ID] {
				text := strings.TrimSpace(params.Item.Text)
				if text == "" {
					text = extractCodexItemText(params.Item.Summary)
				}
				if text == "" {
					text = extractCodexItemText(params.Item.Content)
				}
				if text != "" && s.gate != nil {
					if err := s.gate.Activity(bridge.ActivityReasoning); err != nil {
						return err
					}
					if err := s.gate.Emit("thinking", map[string]any{"block_id": "codex:" + params.Item.ID, "text": text}); err != nil {
						return err
					}
				}
			}
		default:
			if s.gate != nil {
				_ = s.gate.Notice("codex.item."+contract.SafeToken(params.Item.Type), "ignored non-terminal thread item")
			}
		}
		return nil
	case "turn/completed":
		var params struct {
			Turn struct {
				Status string `json:"status"`
				Error  struct {
					Message string `json:"message"`
				} `json:"error"`
			} `json:"turn"`
		}
		if json.Unmarshal(message.Params, &params) != nil {
			return contract.NewFailure(contract.FailureProtocol, "Codex emitted an invalid turn completion")
		}
		// Flush any started native command items that never received a matching
		// item/completed frame (for example when Codex's own sandbox rejected
		// process startup) so the UI does not show them as permanently running.
		if s.gate != nil {
			pendingIDs := make([]string, 0, len(s.startedItem))
			for itemID := range s.startedItem {
				if !s.completed[itemID] {
					pendingIDs = append(pendingIDs, itemID)
				}
			}
			slices.Sort(pendingIDs)
			for _, itemID := range pendingIDs {
				s.completed[itemID] = true
				if err := s.gate.Emit("tool_finished", map[string]any{
					"tool_call_id": "cli:" + itemID,
					"name":         s.startedItem[itemID],
					"status":       "error",
					"output":       "",
					"origin":       "native",
				}); err != nil {
					return err
				}
			}
		}
		if params.Turn.Status != "completed" {
			s.failure = contract.ClassifiedNativeFailure("", "turn_"+contract.SafeToken(params.Turn.Status), params.Turn.Error.Message)
			return nil
		}
		s.finished = true
		return nil
	default:
		if s.gate != nil {
			_ = s.gate.Notice(message.Method, "ignored non-terminal Codex notification")
		}
		return nil
	}
}

func (s *codexAppServer) handleTokenUsage(raw json.RawMessage) error {
	if s.gate == nil || len(raw) == 0 {
		return nil
	}
	type breakdown struct {
		InputTokens                *int `json:"inputTokens"`
		CachedInputTokens          *int `json:"cachedInputTokens"`
		CacheWriteInputTokens      *int `json:"cacheWriteInputTokens"`
		OutputTokens               *int `json:"outputTokens"`
		InputTokensSnake           *int `json:"input_tokens"`
		CachedInputTokensSnake     *int `json:"cached_input_tokens"`
		CacheWriteInputTokensSnake *int `json:"cache_write_input_tokens"`
		OutputTokensSnake          *int `json:"output_tokens"`
	}
	resolve := func(b *breakdown) (input, cached, cacheWrite, output *int) {
		if b == nil {
			return nil, nil, nil, nil
		}
		return bridge.FirstIntPtr(b.InputTokens, b.InputTokensSnake),
			bridge.FirstIntPtr(b.CachedInputTokens, b.CachedInputTokensSnake),
			bridge.FirstIntPtr(b.CacheWriteInputTokens, b.CacheWriteInputTokensSnake),
			bridge.FirstIntPtr(b.OutputTokens, b.OutputTokensSnake)
	}
	var params struct {
		TokenUsage *struct {
			Total *breakdown `json:"total"`
			Last  *breakdown `json:"last"`
		} `json:"tokenUsage"`
		TokenUsageSnake *struct {
			Total *breakdown `json:"total"`
			Last  *breakdown `json:"last"`
		} `json:"token_usage"`
	}
	if json.Unmarshal(raw, &params) != nil {
		return nil
	}
	tu := params.TokenUsage
	if tu == nil {
		tu = params.TokenUsageSnake
	}
	if tu == nil {
		return nil
	}
	totIn, totCached, totCacheWrite, totOut := resolve(tu.Total)
	lastIn, lastCached, lastCacheWrite, lastOut := resolve(tu.Last)
	// Deduplicate identical cumulative notifications.
	if totIn != nil && totOut != nil {
		tc := 0
		if totCached != nil {
			tc = *totCached
		}
		tw := 0
		if totCacheWrite != nil {
			tw = *totCacheWrite
		}
		if s.lastTotalValid && s.lastTotalInput == *totIn && s.lastTotalCached == tc && s.lastTotalCacheWrite == tw && s.lastTotalOutput == *totOut {
			return nil
		}
		s.lastTotalValid = true
		s.lastTotalInput, s.lastTotalCached, s.lastTotalCacheWrite, s.lastTotalOutput = *totIn, tc, tw, *totOut
	}
	if lastIn != nil && lastOut != nil {
		if *lastIn < 0 || *lastOut < 0 || (lastCached != nil && *lastCached < 0) || (lastCacheWrite != nil && *lastCacheWrite < 0) {
			return contract.NewFailure(contract.FailureProtocol, "native CLI returned invalid token usage")
		}
		s.usageInput += *lastIn
		s.usageOutput += *lastOut
		if lastCached != nil {
			s.usageCached += *lastCached
		}
		if lastCacheWrite != nil {
			s.usageCacheWrite += *lastCacheWrite
			s.usageCacheWriteSeen = true
		}
		s.usageSeen = true
		in, cached, out := s.usageInput, s.usageCached, s.usageOutput
		usage := bridge.TokenUsage{
			Input:              &in,
			CachedInput:        &cached,
			Output:             &out,
			InputIncludesCache: true,
		}
		if s.usageCacheWriteSeen {
			cw := s.usageCacheWrite
			usage.CacheCreation = &cw
		}
		return s.gate.RecordUsage(usage)
	}
	if totIn != nil || totOut != nil || totCached != nil || totCacheWrite != nil {
		return s.gate.RecordUsage(bridge.TokenUsage{
			Input:              totIn,
			CachedInput:        totCached,
			CacheCreation:      totCacheWrite,
			Output:             totOut,
			InputIncludesCache: true,
		})
	}
	return nil
}

// codexChangePaths returns the exact changed paths from either the legacy
// applyPatch map or the v2 fileChange array shape, including move destinations.
func codexChangePaths(raw json.RawMessage) ([]string, bool) {
	if len(raw) == 0 {
		return nil, false
	}
	var byPath map[string]json.RawMessage
	if json.Unmarshal(raw, &byPath) == nil {
		paths := make([]string, 0, len(byPath))
		for path, detailRaw := range byPath {
			if path != "" {
				paths = bridge.AppendUnique(paths, path)
			}
			var detail struct {
				MovePath      string `json:"move_path"`
				MovePathCamel string `json:"movePath"`
			}
			if json.Unmarshal(detailRaw, &detail) == nil {
				if dst := bridge.FirstString(detail.MovePath, detail.MovePathCamel); dst != "" {
					paths = bridge.AppendUnique(paths, dst)
				}
			}
		}
		slices.Sort(paths)
		return paths, len(paths) != 0
	}
	var list []struct {
		Path string          `json:"path"`
		Kind json.RawMessage `json:"kind"`
	}
	if json.Unmarshal(raw, &list) == nil {
		paths := make([]string, 0, len(list))
		for _, change := range list {
			if change.Path != "" {
				paths = bridge.AppendUnique(paths, change.Path)
			}
			if len(change.Kind) != 0 {
				var kind struct {
					MovePath      string `json:"move_path"`
					MovePathCamel string `json:"movePath"`
				}
				if json.Unmarshal(change.Kind, &kind) == nil {
					if dst := bridge.FirstString(kind.MovePath, kind.MovePathCamel); dst != "" {
						paths = bridge.AppendUnique(paths, dst)
					}
				}
			}
		}
		return paths, len(paths) != 0
	}
	return nil, false
}

// extractCodexItemText extracts plain text from Codex item summary/content
// fields, supporting string, []string, and structured block arrays.
func extractCodexItemText(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	var single string
	if json.Unmarshal(trimmed, &single) == nil {
		return strings.TrimSpace(single)
	}
	var items []json.RawMessage
	if json.Unmarshal(trimmed, &items) != nil {
		return ""
	}
	parts := make([]string, 0, len(items))
	for _, item := range items {
		var s string
		if json.Unmarshal(item, &s) == nil {
			if t := strings.TrimSpace(s); t != "" {
				parts = append(parts, t)
			}
			continue
		}
		var block struct {
			Text    string `json:"text"`
			Summary string `json:"summary"`
		}
		if json.Unmarshal(item, &block) == nil {
			if t := strings.TrimSpace(block.Text); t != "" {
				parts = append(parts, t)
			} else if t := strings.TrimSpace(block.Summary); t != "" {
				parts = append(parts, t)
			}
		}
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}
