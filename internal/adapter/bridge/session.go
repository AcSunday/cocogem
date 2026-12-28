package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	"github.com/AcSunday/cocogem/internal/security/pathscope"
	"github.com/AcSunday/cocogem/internal/security/sandbox"
	toolexec "github.com/AcSunday/cocogem/internal/tool/exec"
)

// Session holds the per-attempt runtime resources shared by every native CLI
// driver (cancelable ctx, loopback MCP bridge, ephemeral workspace dirs,
// optional session lock, sandbox, egress proxy, liveness watchdog).
type Session struct {
	Parent         context.Context
	Ctx            context.Context
	Cancel         context.CancelFunc
	Gate           *Bridge
	Live           *Liveness
	BaseDir        string
	WorkDir        string
	ConfigDir      string
	PromptJSON     []byte
	EffectiveProxy string
	Command        func(string, ...string) *exec.Cmd
	Sandbox        *sandbox.Native
	Proxy          *EgressProxy
	DangerousPaths []string

	unlock func()
}

// StartSession validates request options and input budget, creates the loopback
// MCP bridge, acquires the managed-session lock (when enabled), and creates the
// isolated ephemeral working directories.
func StartSession(ctx context.Context, req contract.Request, execFn contract.Execute, obs contract.Observe, opts contract.RunOptions, separateConfigDir bool) (*Session, error) {
	if obs == nil || execFn == nil {
		return nil, errors.New("native CLI requires execution and observation handlers")
	}
	if err := domws.ValidateExecutionOptions(req.Executor, req.ContextSize, req.ThinkingLevel); err != nil {
		return nil, err
	}
	prompt, err := json.Marshal(req.Messages)
	if err != nil {
		return nil, contract.NewFailure(contract.FailureHostInputLimit, "required context could not be encoded for the native CLI")
	}
	if budget, exceeded := req.ExceedsInputBudget(prompt); exceeded {
		return nil, contract.NewFailure(contract.FailureHostInputLimit, "required context exceeds the %d-token host input budget", budget)
	}
	managed := managedNativeSession(req)
	if req.SessionKey != "" {
		switch req.Executor {
		case "claude", "codex", "agy", "pi", "opencode":
		default:
			return nil, fmt.Errorf("executor %q does not support managed sessions", req.Executor)
		}
	}
	if req.SessionMode == "resume" && (!managed || req.SessionID == "") {
		return nil, errors.New("a managed session resume requires its exact native session identity")
	}
	var unlock func()
	if managed {
		var lockErr error
		unlock, lockErr = acquireManagedSessionLock(ctx, req.SessionKey, req.Executor)
		if lockErr != nil {
			return nil, lockErr
		}
	}
	runCtx, cancel := context.WithCancel(ctx)
	gate, err := newBridge(runCtx, req.Tools, execFn, obs)
	if err != nil {
		cancel()
		if unlock != nil {
			unlock()
		}
		return nil, err
	}
	gate.stop = cancel
	gate.trustedNative = req.TrustedExecution && req.ExecutionMode == "full_access"
	gate.setRequired(req.RequiredTools)
	gate.sessionMode, gate.sessionID = req.SessionMode, req.SessionID
	gate.managedSession = managed
	gate.readOnly = req.ReadOnly
	gate.reportsEveryTool = req.Executor == "claude" || req.Executor == "agy" || req.Executor == "opencode"

	base, err := os.MkdirTemp("", "cocogem-native-*")
	if err != nil {
		gate.close()
		cancel()
		if unlock != nil {
			unlock()
		}
		return nil, errors.New("create isolated CLI directory")
	}
	workdir := filepath.Join(base, ".cocogem")
	if err := os.MkdirAll(workdir, 0700); err != nil {
		_ = os.RemoveAll(base)
		gate.close()
		cancel()
		if unlock != nil {
			unlock()
		}
		return nil, errors.New("create isolated CLI directory")
	}
	configDir := workdir
	if separateConfigDir {
		configDir = filepath.Join(workdir, "config")
		if err := os.MkdirAll(configDir, 0700); err != nil {
			_ = os.RemoveAll(base)
			gate.close()
			cancel()
			if unlock != nil {
				unlock()
			}
			return nil, errors.New("create isolated CLI configuration directory")
		}
	}
	cmdFn := opts.Command
	if cmdFn == nil {
		cmdFn = exec.Command
	}
	live := newLiveness(runCtx, cancel, obs, req.FirstResponseTimeout, req.StallTimeout, req.StallAction)
	gate.live = live
	return &Session{
		Parent:         ctx,
		Ctx:            runCtx,
		Cancel:         cancel,
		Gate:           gate,
		Live:           live,
		BaseDir:        base,
		WorkDir:        workdir,
		ConfigDir:      configDir,
		PromptJSON:     prompt,
		EffectiveProxy: opts.EffectiveProxy(req),
		Command:        cmdFn,
		unlock:         unlock,
	}, nil
}

// Close releases all attempt resources cleanly. Safe to defer immediately after
// StartSession; Finish also closes gate before aggregating failures.
func (s *Session) Close() {
	if s == nil {
		return
	}
	if s.Live != nil {
		s.Live.stop()
	}
	if s.Proxy != nil {
		s.Proxy.close()
	}
	if s.Gate != nil {
		if s.Gate.modelGateway != nil {
			s.Gate.modelGateway.close()
		}
		s.Gate.close()
	}
	if s.Cancel != nil {
		s.Cancel()
	}
	if s.BaseDir != "" {
		_ = os.RemoveAll(s.BaseDir)
	}
	if s.unlock != nil {
		s.unlock()
		s.unlock = nil
	}
}

// NewWorkspaceSandbox is shared by the per-command adapters and Pi.
// Native processes get only explicitly selected gateway and proxy ports.
// Local servers and browser previews run through dedicated host tools.
func NewWorkspaceSandbox(base string, req contract.Request) (*sandbox.Native, error) {
	if req.WorkspaceRoot == "" {
		return nil, errors.New("missing workspace for native execution")
	}
	created, err := sandbox.NewNative(base)
	if err != nil {
		return nil, err
	}
	created.ReadOnly = req.ReadOnly
	created.AllowTmp = !req.PrivateTemp
	created.AddProjectRoots(req.WorkspaceRoot, req.WorkingDirectory)
	created.AddReadOnlyRoot(req.IOInputs)
	if gitDir, commonGit := toolexec.WorktreeMeta(req.WorkspaceRoot); gitDir != "" {
		created.AddWriteRoots(gitDir)
		if commonGit != "" {
			created.AddReadOnlyRoot(commonGit)
			created.AddWriteRoots(filepath.Join(commonGit, "objects"))
		}
		created.AddDenyWrites(toolexec.GitMetadataDenies(req.WorkspaceRoot)...)
	} else if denies := toolexec.GitMetadataDenies(req.WorkspaceRoot); len(denies) > 0 {
		created.AddDenyWrites(denies...)
	}
	return created, nil
}

// SetupWorkspaceSandbox configures the OS sandbox, git metadata denies, MITM
// egress proxy and CA cert for workspace_autonomous native executions (used by
// claude, agy, opencode). Returns ok=false when the host lacks a proven OS
// boundary (recording a structured notice instead of failing the step).
func (s *Session) SetupWorkspaceSandbox(req contract.Request, opts contract.RunOptions) (ok bool, err error) {
	if req.WorkspaceRoot == "" {
		return false, errors.New("project-autonomous native execution requires a bound project root")
	}
	created, sandboxErr := NewWorkspaceSandbox(s.BaseDir, req)
	if sandboxErr != nil {
		if err := s.Gate.notice("native_boundary_unavailable", sandboxErr.Error()+"; native file/command tools are disabled for this step"); err != nil {
			return false, err
		}
		return false, nil
	}
	proxy, proxyErr := newEgressProxy(func(host, method string) {
		_ = s.Gate.notice("native_egress_blocked", "sandboxed command attempted "+method+" "+host+"; arbitrary external writes are not authorized")
	})
	if proxyErr == nil && s.EffectiveProxy != "" {
		if upErr := proxy.setUpstreamProxy(s.EffectiveProxy); upErr != nil {
			proxy.close()
			proxyErr = upErr
			proxy = nil
		}
	}
	if proxyErr != nil {
		if err := s.Gate.notice("native_boundary_unavailable", "egress policy unavailable: "+proxyErr.Error()); err != nil {
			return false, err
		}
		return false, nil
	}
	created.ProxyURL = proxy.url()
	created.ProxyAddr = proxy.addr()
	proxy.allowTest = opts.AllowLocalEgress
	proxy.upstreamRoots = opts.EgressRoots
	wireHostEgressApproval(proxy, s.Gate)
	if caErr := created.SetCA(proxy.caPEM); caErr != nil {
		proxy.close()
		if err := s.Gate.notice("native_boundary_unavailable", caErr.Error()); err != nil {
			return false, err
		}
		return false, nil
	}
	s.Sandbox = created
	s.Proxy = proxy
	return true, nil
}

// ScanHardlinks applies external-hardlink isolation onto s.Sandbox (when set),
// returning updated files slice (cleared if scan was unverified) and any notice error.
func (s *Session) ScanHardlinks(root string, files []string) ([]string, error) {
	if s.Sandbox == nil {
		return files, nil
	}
	hardlinks := scanProjectHardlinks(root)
	if hardlinks.unknown {
		if err := s.Gate.notice("native_hardlink_unverified", "the project hardlink scan could not prove that no inside file aliases an outside inode; native file and command tools are disabled for this step and host MCP tools remain available"); err != nil {
			return nil, err
		}
		return nil, nil
	}
	if len(hardlinks.dangerous) != 0 {
		s.Sandbox.SetHardlinkDenies(hardlinks.dangerous, false)
		s.DangerousPaths = hardlinks.dangerous
		if err := s.Gate.notice("native_hardlink_isolated", fmt.Sprintf("%d project file(s) link outside the project; those exact paths are denied to native commands", len(hardlinks.dangerous))); err != nil {
			return files, err
		}
	}
	return files, nil
}

// Finish emits usage, closes the bridge, marks tool-free failures, and joins
// every independent leaf failure.
func (s *Session) Finish(processErr error) error {
	if s.Gate.toolFree() {
		processErr = contract.ToolFreeFailure(processErr)
	}
	usageErr := s.Gate.emitUsage()
	s.Gate.close()
	var failures []error
	failures = contract.AppendFailure(failures, s.Parent.Err())
	failures = contract.AppendFailure(failures, s.Live.failure())
	failures = contract.AppendFailure(failures, s.Gate.requireTools())
	failures = contract.AppendFailure(failures, s.Gate.failure())
	failures = contract.AppendFailure(failures, processErr)
	failures = contract.AppendFailure(failures, usageErr)
	if len(failures) != 0 {
		return errors.Join(failures...)
	}
	return nil
}

// WriteMCPConfig writes the scoped loopback cocogem MCP server config into dir/mcp.json.
func WriteMCPConfig(dir string, gate *Bridge) (string, error) {
	server := map[string]any{"type": "http", "url": gate.url(), "headers": map[string]string{"Authorization": "Bearer " + gate.token}}
	config := map[string]any{"mcpServers": map[string]any{"cocogem": server}}
	encoded, err := json.Marshal(config)
	if err != nil {
		return "", err
	}
	configPath := filepath.Join(dir, "mcp.json")
	if err := os.WriteFile(configPath, encoded, 0600); err != nil {
		return "", errors.New("write scoped CLI configuration")
	}
	return configPath, nil
}

// BuildInputText formats the turn input passed on stdin (or control channel) to
// native CLIs. When nativeSystemChannel is true, req.System is already carried
// by the CLI's native system-instruction channel and is never duplicated into
// the user message; resumed turns send only incremental directives and the
// session_delta/v1 payload so prior KV caches stay intact.
func BuildInputText(req contract.Request, promptJSON []byte, trustedNative bool, nativeNames []string, nativeSystemChannel bool) string {
	var parts []string
	if !nativeSystemChannel && strings.TrimSpace(req.System) != "" {
		parts = append(parts, strings.TrimSpace(req.System))
	}
	resuming := req.SessionMode == "resume"
	if resuming && nativeSystemChannel {
		if trustedNative && req.WorkingDirectory != "" {
			parts = append(parts, "Task working directory: "+req.WorkingDirectory+".")
		}
		if tail := strings.TrimSpace(req.StepTail); tail != "" {
			parts = append(parts, tail)
		}
		parts = append(parts, "User messages and upstream evidence:\n"+string(promptJSON))
		return strings.Join(parts, "\n\n")
	}
	instruction := "Only use the tool set explicitly supplied for this step. Complete the assigned step, then finish."
	if trustedNative {
		instruction = "Native file, image and command tools are enabled for this authorized task. Preserve input files and put final outputs in the task working directory. Use the Cocogem tools for member handoff and final file delivery."
	}
	if trustedNative && req.WorkingDirectory != "" {
		instruction += " Task working directory: " + req.WorkingDirectory + ". The CLI may start from a private runtime directory; native commands must explicitly select the task directory or use absolute output paths."
	}
	if len(nativeNames) != 0 {
		instruction = "Prefer the supplied native tools for their granted operations (" + strings.Join(nativeNames, ", ") + "); the CLI executes them under its own permissions. If a native tool fails or returns no usable content, report the exact error, then use the corresponding platform MCP fallback when available. Native search results are leads, and native web output is a CLI-processed observation, not a raw page. " + instruction
	}
	if resuming {
		if tail := strings.TrimSpace(req.StepTail); tail != "" {
			instruction += "\n\n" + tail
		}
	}
	parts = append(parts, instruction+" User messages and upstream evidence:\n"+string(promptJSON))
	return strings.Join(parts, "\n\n")
}

// ApplyCommonEnv adds IO exchange env vars, effective proxy env, custom env
// overrides, and probe proxy scrubbing onto cmd.Env.
func ApplyCommonEnv(cmd *exec.Cmd, req contract.Request, env map[string]string, baseEnv []string, effectiveProxy string, skipCheck bool) {
	if req.WorkingDirectory != "" {
		ioRoot := pathscope.ResolvePhysical(req.WorkingDirectory)
		env = MergeEnv(env, map[string]string{
			"COCOGEM_IO_DIR":     ioRoot,
			"COCOGEM_IO_INPUTS":  filepath.Join(ioRoot, "inputs"),
			"COCOGEM_IO_OUTPUTS": filepath.Join(ioRoot, "outputs"),
		})
	}
	if effectiveProxy != "" {
		env = MergeEnv(env, nativeProxyEnv(effectiveProxy, os.Getenv("NO_PROXY")+","+os.Getenv("no_proxy")))
	}
	if len(baseEnv) != 0 {
		cmd.Env = append([]string{}, baseEnv...)
	}
	if len(env) != 0 {
		if cmd.Env == nil {
			cmd.Env = os.Environ()
		}
		cmd.Env = OverrideEnv(cmd.Env, env)
	}
	if skipCheck && effectiveProxy == "" {
		if cmd.Env == nil {
			cmd.Env = os.Environ()
		}
		cmd.Env = RemoveEnv(cmd.Env, []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy"})
	}
}

// MergeEnv returns a new map combining env and extra (extra wins).
func MergeEnv(env, extra map[string]string) map[string]string {
	if len(extra) == 0 {
		return env
	}
	result := map[string]string{}
	for key, value := range env {
		result[key] = value
	}
	for key, value := range extra {
		result[key] = value
	}
	return result
}

// OverrideEnv replaces or appends entries in env with values.
func OverrideEnv(env []string, values map[string]string) []string {
	result := make([]string, 0, len(env)+len(values))
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		if _, overridden := values[key]; !overridden {
			result = append(result, entry)
		}
	}
	for key, value := range values {
		result = append(result, key+"="+value)
	}
	return result
}

// RemoveEnv drops the named variables from an inherited environment slice.
func RemoveEnv(env []string, keys []string) []string {
	drop := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		drop[key] = struct{}{}
	}
	result := make([]string, 0, len(env))
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		if _, removed := drop[key]; !removed {
			result = append(result, entry)
		}
	}
	return result
}

// HelpArgs returns the subcommand flags used to inspect a CLI's supported options.
func HelpArgs(id string) []string {
	switch id {
	case "codex":
		return []string{"exec", "--help"}
	case "opencode":
		return []string{"run", "--help"}
	default:
		return []string{"--help"}
	}
}
