package claude

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/AcSunday/cocogem/internal/adapter/bridge"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
)

// Plan is the frozen Claude launch configuration cached by connection identity.
type Plan struct {
	Info     contract.ConnectionInfo
	Settings map[string]any
}

// Driver implements contract.Driver for Claude Code CLI.
type Driver struct{}

// New returns the Claude CLI adapter driver.
func New() Driver { return Driver{} }

func (Driver) ID() string { return "claude" }

// ConnectionSettings reads local Claude connection settings without echoing secrets.
func ConnectionSettings() (map[string]any, error) { return claudeConnectionSettings() }

// InfoFromSettings derives the deterministic non-secret connection identity.
func InfoFromSettings(settings map[string]any, selectedModel string) contract.ConnectionInfo {
	env, _ := settings["env"].(map[string]string)
	resolved := selectedModel
	if resolved == "" || resolved == "default" {
		if env["ANTHROPIC_MODEL"] != "" {
			resolved = env["ANTHROPIC_MODEL"]
		} else if configured, ok := settings["model"].(string); ok && configured != "" {
			resolved = configured
		} else if env["ANTHROPIC_DEFAULT_MODEL"] != "" {
			resolved = env["ANTHROPIC_DEFAULT_MODEL"]
		}
	}
	if resolved == "" || resolved == "default" {
		resolved = "cli-default"
	}
	fields := map[string]any{
		"executor":       "claude",
		"model":          resolved,
		"base_url":       env["ANTHROPIC_BASE_URL"],
		"api_key":        env["ANTHROPIC_API_KEY"] != "",
		"auth_token":     env["ANTHROPIC_AUTH_TOKEN"] != "",
		"settings":       settings["model"],
		"effort":         settings["effortLevel"],
		"effort_env":     env["CLAUDE_CODE_EFFORT_LEVEL"],
		"default_model":  env["ANTHROPIC_DEFAULT_MODEL"],
		"opus_model":     env["ANTHROPIC_DEFAULT_OPUS_MODEL"],
		"sonnet_model":   env["ANTHROPIC_DEFAULT_SONNET_MODEL"],
		"haiku_model":    env["ANTHROPIC_DEFAULT_HAIKU_MODEL"],
		"fable_model":    env["ANTHROPIC_DEFAULT_FABLE_MODEL"],
		"model_settings": settings["modelSettings"],
	}
	return contract.ConnectionInfo{ResolvedModel: resolved, Identity: contract.ConnectionDigest(fields)}
}

func (Driver) InspectConnection(_ context.Context, selectedModel, _ string) (contract.ConnectionInfo, error) {
	settings, err := claudeConnectionSettings()
	if err != nil {
		return contract.ConnectionInfo{}, err
	}
	info := InfoFromSettings(settings, selectedModel)
	contract.RememberPlan("claude", info.Identity, Plan{Info: info, Settings: settings})
	return info, nil
}

func (d Driver) ModelOptions(ctx context.Context, selectedModel string) (contract.ModelOptions, error) {
	info, err := d.InspectConnection(ctx, selectedModel, "")
	if err != nil {
		return contract.ModelOptions{}, err
	}
	return contract.ModelOptions{ResolvedModel: info.ResolvedModel}, nil
}

// Parse exposes stream parsing for cross-package protocol regression tests.
func Parse(r io.Reader, gate *bridge.Bridge, live *bridge.Liveness) error {
	return parseClaude(r, gate, live)
}

func (Driver) Run(ctx context.Context, request contract.Request, execute contract.Execute, observe contract.Observe, opts contract.RunOptions) error {
	if opts.Model != "" {
		request.Model = opts.Model
	}
	sess, err := bridge.StartSession(ctx, request, execute, observe, opts, true)
	if err != nil {
		return err
	}
	defer sess.Close()

	fullAccess := request.ExecutionMode == "full_access"
	interactive := request.ExecutionMode == "workspace_autonomous" || (fullAccess && request.AuthorizeNative != nil)
	if request.ExecutionMode == "workspace_autonomous" {
		ok, sbErr := sess.SetupWorkspaceSandbox(request, opts)
		if sbErr != nil {
			return sbErr
		}
		if !ok {
			interactive = false
		}
	}
	files, web := bridge.SanitizeExecutionNativeTools(request.Executor, request.NativeTools, request.WorkspaceRoot, request.ExecutionMode)
	files, err = sess.ScanHardlinks(request.WorkspaceRoot, files)
	if err != nil {
		return err
	}
	if !interactive && request.ExecutionMode == "workspace_autonomous" {
		files, web = bridge.SanitizeExecutionNativeTools(request.Executor, request.NativeTools, request.WorkspaceRoot, "workspace_autonomous")
	}
	if sess.Gate.TrustedNative() {
		files = []string{bridge.NativeRead, bridge.NativeGlob, bridge.NativeGrep, bridge.NativeBash, bridge.NativeWrite, bridge.NativeEdit, "NotebookEdit"}
		web = []string{bridge.NativeWebFetch, bridge.NativeWebSearch}
	}
	degraded := false
	if len(files) != 0 && !fullAccess && bridge.ConfigInsideRoot(request.WorkspaceRoot, sess.ConfigDir) {
		files, degraded = nil, true
	}
	var cwdDir string
	if len(files) != 0 && (request.WorkspaceRoot != "" || (sess.Gate.TrustedNative() && request.WorkingDirectory != "")) {
		baseRoot, cwdErr := bridge.ResolveCommandCWD(request.WorkspaceRoot, request.WorkingDirectory, sess.Gate.TrustedNative())
		if cwdErr != nil {
			return cwdErr
		}
		absolute, absErr := filepath.Abs(baseRoot)
		if absErr != nil {
			return errors.New("workspace root is unavailable for native file tools")
		}
		info, statErr := os.Stat(absolute)
		if statErr != nil || !info.IsDir() {
			return errors.New("workspace root is unavailable for native file tools")
		}
		cwdDir = absolute
	} else {
		emptyDir, emptyErr := bridge.EmptyCWD()
		if emptyErr != nil {
			return errors.New("prepare fixed read-only empty CLI working directory")
		}
		cwdDir = emptyDir
	}
	nativeNames := bridge.NativeToolNames(files, web)
	if sess.Gate.TrustedNative() {
		nativeNames = append(nativeNames, "ToolSearch")
	}
	sess.Gate.SetNative(nativeNames)
	adapter := opts.Adapter
	if err := sess.Gate.Emit("native_adapter", map[string]any{"executor": adapter.ID, "version": adapter.Version, "program": adapter.Program, "identity": adapter.Identity, "adapter": adapter.Adapter, "isolation": adapter.Isolation, "native_tools": nativeNames}); err != nil {
		return err
	}
	if degraded {
		if err := sess.Gate.Notice("native_file_degraded", "workspace root contains the isolated settings directory; native file tools are disabled for this step and the platform MCP file tools remain available"); err != nil {
			return err
		}
	}
	var approver *bridge.NativeApprover
	if interactive {
		approver = bridge.NewNativeApprover(sess.Gate, sess.Live, request, adapter.ID, sess.Sandbox)
		approver.SetDangerousPaths(sess.DangerousPaths)
		sess.Gate.SetApprover(approver)
	}
	if sess.Sandbox != nil {
		sess.Gate.SetSandbox(sess.Sandbox)
		sess.Gate.SetCWD(cwdDir)
	}
	sess.Live.Start()
	defer sess.Live.Stop()

	env := bridge.MergeEnv(nil, opts.ExtraEnv)
	if opts.SkipCheck {
		env = bridge.MergeEnv(env, map[string]string{"CLAUDE_CONFIG_DIR": sess.ConfigDir})
	}
	baseSettings := opts.Settings
	if !opts.SkipCheck && request.ExpectedConnection.Identity != "" {
		if cached, ok := contract.CachedPlan("claude", request.ExpectedConnection.Identity); ok {
			if plan, ok := cached.(Plan); ok {
				baseSettings = plan.Settings
			}
		}
	}
	if baseSettings == nil {
		baseSettings, err = claudeConnectionSettings()
		if err != nil {
			return err
		}
	}
	configPath, err := bridge.WriteMCPConfig(sess.ConfigDir, sess.Gate)
	if err != nil {
		return err
	}
	settingsPath := filepath.Join(sess.ConfigDir, "settings.json")
	var settings map[string]any
	if fullAccess {
		settings = map[string]any{}
		for key, value := range baseSettings {
			settings[key] = value
		}
		settings["disableAllHooks"] = true
		settings["enabledPlugins"] = map[string]any{}
		settings["autoMemoryEnabled"] = false
	} else {
		settings = StepSettings(baseSettings, sess.ConfigDir)
	}
	safeSettings, err := json.Marshal(settings)
	if err != nil {
		return errors.New("encode scoped CLI connection settings")
	}
	if err := os.WriteFile(settingsPath, safeSettings, 0600); err != nil {
		return errors.New("write isolated CLI settings")
	}
	var args []string
	if interactive {
		args = BidirectionalArgs(configPath, settingsPath, nativeNames, request)
	} else {
		args = ExecutionArgs(configPath, settingsPath, nativeNames, request)
	}
	args = appendClaudeCapabilityArgs(args, opts.Adapter.Capabilities)
	if !bridge.ManagedNativeSession(request) {
		env = bridge.MergeEnv(env, map[string]string{"CLAUDE_CONFIG_DIR": sess.ConfigDir})
	} else if nativeState := bridge.NativeStateRoot("claude"); nativeState != "" {
		env = bridge.MergeEnv(env, map[string]string{"CLAUDE_CONFIG_DIR": nativeState})
	}
	if request.ThinkingLevel != "" {
		args = append(args, "--effort", request.ThinkingLevel)
	}
	if request.Model != "" && request.Model != "default" {
		if strings.HasPrefix(request.Model, "-") || len(request.Model) > 200 {
			return errors.New("invalid CLI model")
		}
		args = append(args, "--model", request.Model)
	}
	env = bridge.MergeEnv(env, map[string]string{"CLAUDE_CODE_DISABLE_CLAUDE_MDS": "1", "CLAUDE_CODE_DISABLE_AUTO_MEMORY": "1"})
	cmd := sess.Command("claude", args...)
	cmd.Dir = cwdDir
	if sess.Gate.TrustedNative() && request.WorkspaceRoot == "" && request.WorkingDirectory != "" {
		cmd.Dir = request.WorkingDirectory
	}
	bridge.ApplyCommonEnv(cmd, request, env, nil, sess.EffectiveProxy, opts.SkipCheck)
	inputText := bridge.BuildInputText(request, sess.PromptJSON, sess.Gate.TrustedNative(), nativeNames, true)

	var processErr error
	if interactive {
		var control *claudeControl
		processErr = bridge.RunProcess(sess.Ctx, cmd, sess.Gate, sess.Live, bridge.ProcessHooks{
			NeedsStdin: true,
			OnStart: func(stdin io.WriteCloser) (func() error, error) {
				control = newClaudeControl(stdin, sess.Gate, sess.Live, approver, sess.Sandbox, cwdDir, inputText)
				if err := control.begin(); err != nil {
					return nil, err
				}
				return func() error {
					controlErr := control.failure()
					control.close()
					return controlErr
				}, nil
			},
			ParseStdout: func(stdout io.Reader) error {
				return parseClaudeWithControl(stdout, sess.Gate, sess.Live, control)
			},
		})
	} else {
		cmd.Stdin = strings.NewReader(inputText)
		processErr = bridge.RunProcess(sess.Ctx, cmd, sess.Gate, sess.Live, bridge.ProcessHooks{
			ParseStdout: func(stdout io.Reader) error {
				return parseClaude(stdout, sess.Gate, sess.Live)
			},
		})
	}
	return sess.Finish(processErr)
}
