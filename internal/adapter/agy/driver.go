package agy

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/AcSunday/cocogem/internal/adapter/bridge"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
)

// Plan is the frozen Antigravity CLI launch configuration cached by connection identity.
type Plan struct {
	Info     contract.ConnectionInfo
	Settings map[string]any
}

// Driver implements contract.Driver for Antigravity CLI (`agy`).
type Driver struct{}

// New returns the Antigravity CLI adapter driver.
func New() Driver { return Driver{} }

func (Driver) ID() string { return "agy" }

func (Driver) InspectConnection(_ context.Context, selectedModel, _ string) (contract.ConnectionInfo, error) {
	settings, err := agyConnectionSettings()
	if err != nil {
		return contract.ConnectionInfo{}, err
	}
	info := agyInfoFromSettings(settings, selectedModel)
	delete(settings, "_cocogem_meta")
	contract.RememberPlan("agy", info.Identity, Plan{Info: info, Settings: settings})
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
	return parseAgy(r, gate, live)
}

// StepSettings exposes agy step settings construction for tests.
func StepSettings(base map[string]any, probeURL string) map[string]any {
	return agyStepSettings(base, probeURL)
}

// Prepare exposes agy CLI argument generation for tests.
func Prepare(req contract.Request, configDir string, gate *bridge.Bridge, broker *bridge.GateBroker, base map[string]any, probeURL string) ([]string, error) {
	rulesDir, err := ensureAgyRulesDir(req.System)
	if err != nil {
		return nil, err
	}
	return prepareAgy(req, configDir, rulesDir, gate, broker, base, probeURL)
}

// StartupFailure exposes startup-failure classification for tests.
func StartupFailure(streamErr error, stderr string, stdoutBytes int64) error {
	return agyStartupFailure(streamErr, stderr, stdoutBytes)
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
	if request.ExecutionMode == "workspace_autonomous" {
		ok, sbErr := sess.SetupWorkspaceSandbox(request, opts)
		if sbErr != nil {
			return sbErr
		}
		if !ok {
			request.NativeTools = bridge.WithoutNativeFileEffectTools(request.NativeTools)
		}
	}
	files, web := bridge.SanitizeExecutionNativeTools(request.Executor, request.NativeTools, request.WorkspaceRoot, request.ExecutionMode)
	files, err = sess.ScanHardlinks(request.WorkspaceRoot, files)
	if err != nil {
		return err
	}
	if sess.Gate.TrustedNative() {
		files = []string{bridge.NativeRead, bridge.NativeGlob, bridge.NativeGrep, bridge.NativeBash, bridge.NativeWrite, bridge.NativeEdit}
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
	if (request.ExecutionMode == "workspace_autonomous" && sess.Sandbox != nil) || (fullAccess && request.AuthorizeNative != nil) {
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
		agyHome := filepath.Join(sess.WorkDir, "agy-home")
		if err := os.MkdirAll(agyHome, 0700); err != nil {
			return errors.New("create isolated Antigravity home directory")
		}
		env = bridge.MergeEnv(env, map[string]string{"HOME": agyHome})
	}
	baseSettings := opts.Settings
	if !opts.SkipCheck && request.ExpectedConnection.Identity != "" {
		if cached, ok := contract.CachedPlan("agy", request.ExpectedConnection.Identity); ok {
			if plan, ok := cached.(Plan); ok {
				baseSettings = plan.Settings
			}
		}
	}
	if baseSettings == nil && !opts.SkipCheck {
		baseSettings, err = agyConnectionSettings()
		if err != nil {
			return err
		}
	}

	staging := filepath.Join(sess.BaseDir, "staged")
	if err := os.MkdirAll(staging, 0700); err != nil {
		return errors.New("create private staging directory")
	}
	brokerCwd := cwdDir
	if request.WorkspaceRoot != "" {
		if absRoot, absErr := filepath.Abs(request.WorkspaceRoot); absErr == nil {
			brokerCwd = absRoot
		}
	}
	agyBroker, brokerErr := bridge.NewGateBroker(approver, sess.Sandbox, staging, brokerCwd, "agy")
	if brokerErr != nil {
		return brokerErr
	}
	defer agyBroker.Close()
	agyBroker.SetFullAccess(fullAccess && approver != nil)
	mcpSchemaDir := ""
	if probeHome := env["HOME"]; probeHome != "" {
		mcpSchemaDir = filepath.Join(probeHome, ".gemini", "antigravity-cli", "mcp", "cocogem")
	} else if home, homeErr := os.UserHomeDir(); homeErr == nil && home != "" {
		mcpSchemaDir = filepath.Join(home, ".gemini", "antigravity-cli", "mcp", "cocogem")
	}
	allowedRoots := []string{}
	for _, root := range []string{request.WorkspaceRoot, request.WorkingDirectory, request.IOInputs} {
		if root != "" {
			allowedRoots = append(allowedRoots, root)
		}
	}
	stepCalls := newAgyStepCalls()
	policy := newAgyGatePolicy(files, web, allowedRoots, mcpSchemaDir, request.ReadOnly, fullAccess)
	policy.stepCalls = stepCalls
	mountAgyGateHandlers(agyBroker, policy)

	rulesDir, rulesErr := ensureAgyRulesDir(request.System)
	if rulesErr != nil {
		return rulesErr
	}
	agyConfigDir := sess.ConfigDir
	if !opts.SkipCheck && bridge.ManagedNativeSession(request) {
		stableDir, cleanupConfig, cfgErr := acquireAgySessionConfigDir(request.SessionKey)
		if cfgErr != nil {
			return cfgErr
		}
		defer cleanupConfig()
		// Never place ephemeral MCP bearer tokens inside a non-full-access workspace root.
		if fullAccess || !bridge.ConfigInsideRoot(request.WorkspaceRoot, stableDir) {
			agyConfigDir = stableDir
		}
	}
	args, err := prepareAgy(request, agyConfigDir, rulesDir, sess.Gate, agyBroker, baseSettings, opts.ProbeURL)
	if err != nil {
		return err
	}
	if opts.ProbeURL == "" && request.Model != "" && request.Model != "default" {
		if strings.HasPrefix(request.Model, "-") || len(request.Model) > 200 {
			return errors.New("invalid CLI model")
		}
		args = append(args, "--model", request.Model)
	}
	cmd := sess.Command("agy", args...)
	cmd.Dir = cwdDir
	if sess.Gate.TrustedNative() && request.WorkspaceRoot == "" && request.WorkingDirectory != "" {
		cmd.Dir = request.WorkingDirectory
	}
	bridge.ApplyCommonEnv(cmd, request, env, nil, sess.EffectiveProxy, opts.SkipCheck)
	inputText := bridge.BuildInputText(request, sess.PromptJSON, sess.Gate.TrustedNative(), nativeNames, rulesDir != "")
	agyPayload, payloadErr := agyStdinPayload(inputText)
	if payloadErr != nil {
		return payloadErr
	}
	cmd.Stdin = strings.NewReader(agyPayload)

	var agyOutput bridge.ByteCounter
	processErr := bridge.RunProcess(sess.Ctx, cmd, sess.Gate, sess.Live, bridge.ProcessHooks{
		ParseStdout: func(stdout io.Reader) error {
			return parseAgyWithCalls(io.TeeReader(stdout, &agyOutput), sess.Gate, sess.Live, stepCalls)
		},
		WrapError: func(streamErr error, stderr string) error {
			return agyStartupFailure(streamErr, stderr, int64(agyOutput))
		},
	})
	return sess.Finish(processErr)
}
