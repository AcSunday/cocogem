package opencode

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/AcSunday/cocogem/internal/adapter/bridge"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
)

// Plan is the frozen OpenCode connection snapshot cached by connection identity.
type Plan struct {
	Info        contract.ConnectionInfo
	Config      map[string]any
	Credentials []openCodeCredential
	Env         []string
	Model       string
	BaseURL     string
	Variants    []string
	Catalog     string
}

// Driver implements contract.Driver for OpenCode CLI.
type Driver struct {
	Command      func(string, ...string) *exec.Cmd
	DefaultProxy string
}

// New returns the OpenCode CLI adapter driver.
func New(command func(string, ...string) *exec.Cmd, defaultProxy string) Driver {
	return Driver{Command: command, DefaultProxy: defaultProxy}
}

func (Driver) ID() string { return "opencode" }

func (d Driver) InspectConnection(ctx context.Context, selectedModel, thinking string) (contract.ConnectionInfo, error) {
	plan, err := d.openCodePlan(ctx, selectedModel)
	if err != nil {
		return contract.ConnectionInfo{}, err
	}
	if thinking != "" {
		selected, err := openCodeModelVariant(plan, thinking)
		if err != nil {
			return contract.ConnectionInfo{}, err
		}
		if selected != plan.Model {
			plan.Info.Identity = contract.ConnectionDigest(map[string]string{"executor": "opencode", "connection": plan.Catalog, "model": selected})
			plan.Model, plan.Info.ResolvedModel = selected, selected
		}
	}
	contract.RememberPlan("opencode", plan.Info.Identity, plan)
	return plan.Info, nil
}

func (d Driver) ModelOptions(ctx context.Context, selected string) (contract.ModelOptions, error) {
	plan, err := d.openCodePlan(ctx, selected)
	if err != nil {
		return contract.ModelOptions{}, err
	}
	return contract.ModelOptions{ResolvedModel: plan.Model, ThinkingLevels: append([]string{}, plan.Variants...)}, nil
}

// ProbeConfig returns the synthetic OpenCode probe config for tests.
func ProbeConfig(endpoint string) map[string]any { return openCodeProbeConfig(endpoint) }

// ResolvePlan resolves the OpenCode connection plan without launching a turn.
func (d Driver) ResolvePlan(ctx context.Context, selected string) (Plan, error) {
	return d.openCodePlan(ctx, selected)
}

// WriteConfig writes the scoped OpenCode config and active credentials for tests.
func (d Driver) WriteConfig(ctx context.Context, dir string, plan Plan, config map[string]any) error {
	return d.writeOpenCodeConfig(ctx, dir, plan, config)
}

// API runs a standalone OpenCode API query for tests.
func (d Driver) API(ctx context.Context, dir string, env []string, operation string) ([]byte, error) {
	return d.openCodeAPI(ctx, dir, env, operation)
}

// Prepare builds scoped OpenCode config/args/env for gateway tests.
func (d Driver) Prepare(ctx context.Context, req contract.Request, dir string, gate *bridge.Bridge, probeURL string, launch *Plan) ([]string, map[string]string, error) {
	return d.prepareOpenCode(ctx, req, dir, gate, probeURL, launch, d.DefaultProxy)
}

func (d Driver) Run(ctx context.Context, request contract.Request, execute contract.Execute, observe contract.Observe, opts contract.RunOptions) error {
	if opts.Command != nil {
		d.Command = opts.Command
	}
	if opts.DefaultProxy != "" {
		d.DefaultProxy = opts.DefaultProxy
	}
	if opts.Model != "" {
		request.Model = opts.Model
	}
	sess, err := bridge.StartSession(ctx, request, execute, observe, opts, false)
	if err != nil {
		return err
	}
	defer sess.Close()

	if request.ExecutionMode == "workspace_autonomous" {
		if _, sbErr := sess.SetupWorkspaceSandbox(request, opts); sbErr != nil {
			return sbErr
		}
	}
	files, web := bridge.SanitizeExecutionNativeTools(request.Executor, request.NativeTools, request.WorkspaceRoot, request.ExecutionMode)
	files, err = sess.ScanHardlinks(request.WorkspaceRoot, files)
	if err != nil {
		return err
	}
	nativeNames := bridge.NativeToolNames(files, web)
	sess.Gate.SetNative(nativeNames)
	adapter := opts.Adapter
	if err := sess.Gate.Emit("native_adapter", map[string]any{"executor": adapter.ID, "version": adapter.Version, "program": adapter.Program, "identity": adapter.Identity, "adapter": adapter.Adapter, "isolation": adapter.Isolation, "native_tools": nativeNames}); err != nil {
		return err
	}
	cwdDir, cwdErr := bridge.ResolveCommandCWD(request.WorkspaceRoot, request.WorkingDirectory, sess.Gate.TrustedNative())
	if cwdErr != nil {
		return cwdErr
	}
	if (request.ExecutionMode == "workspace_autonomous" || request.ExecutionMode == "full_access") && request.AuthorizeNative != nil && (sess.Sandbox != nil || request.ExecutionMode == "full_access") {
		approver := bridge.NewNativeApprover(sess.Gate, sess.Live, request, adapter.ID, sess.Sandbox)
		approver.SetDangerousPaths(sess.DangerousPaths)
		sess.Gate.SetApprover(approver)
		sess.Gate.SetNativeBoundary(true)
		if sess.Sandbox != nil {
			sess.Gate.SetSandbox(sess.Sandbox)
		}
		sess.Gate.SetCWD(cwdDir)
		tokenFile := filepath.Join(sess.WorkDir, "plugin-token")
		if err := os.WriteFile(tokenFile, []byte(sess.Gate.PluginToken()), 0600); err != nil {
			return errors.New("write private OpenCode plugin token")
		}
		sess.Gate.SetPluginTokenFile(tokenFile)
		time.AfterFunc(30*time.Second, func() { _ = os.Remove(tokenFile) })
	}
	if sess.Sandbox != nil {
		sess.Gate.SetSandbox(sess.Sandbox)
		sess.Gate.SetCWD(cwdDir)
	}
	sess.Live.Start()
	defer sess.Live.Stop()

	var launch *Plan
	if !opts.SkipCheck && request.ExpectedConnection.Identity != "" {
		if cached, ok := contract.CachedPlan("opencode", request.ExpectedConnection.Identity); ok {
			if plan, ok := cached.(Plan); ok {
				launch = &plan
			}
		}
	}
	if !opts.SkipCheck && launch == nil {
		info, connErr := d.InspectConnection(ctx, request.Model, request.ThinkingLevel)
		if connErr != nil {
			return connErr
		}
		if request.ExpectedConnection.Identity != "" && request.ExpectedConnection.Identity != info.Identity {
			return errors.New("CLI model or upstream changed before launch")
		}
		cached, ok := contract.CachedPlan("opencode", info.Identity)
		if !ok {
			return errors.New("CLI connection snapshot is unavailable")
		}
		plan := cached.(Plan)
		launch = &plan
	}

	args, env, err := d.prepareOpenCode(ctx, request, sess.WorkDir, sess.Gate, opts.ProbeURL, launch, sess.EffectiveProxy)
	if err != nil {
		return err
	}
	cmd := sess.Command("opencode", args...)
	cmd.Dir = cwdDir
	var baseEnv []string
	if launch != nil {
		baseEnv = launch.Env
	}
	bridge.ApplyCommonEnv(cmd, request, bridge.MergeEnv(env, opts.ExtraEnv), baseEnv, sess.EffectiveProxy, opts.SkipCheck)
	inputText := bridge.BuildInputText(request, sess.PromptJSON, sess.Gate.TrustedNative(), nativeNames, true)
	cmd.Stdin = strings.NewReader(inputText)
	processErr := d.streamOpenCode(sess.Ctx, cmd, sess.Gate, sess.Live)
	return sess.Finish(processErr)
}
