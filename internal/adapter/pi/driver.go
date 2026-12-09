package pi

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"strings"

	"github.com/AcSunday/cocogem/internal/adapter/bridge"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
)

// Plan is the frozen Pi launch snapshot cached by connection identity.
type Plan struct {
	Info     contract.ConnectionInfo
	Auth     []byte
	Models   []byte
	Settings []byte
	Env      []string
	Model    string
	Thinking string
}

// Driver implements contract.Driver for Pi CLI (`pi`).
type Driver struct {
	Command func(string, ...string) *exec.Cmd
}

// New returns the Pi CLI adapter driver.
func New(command func(string, ...string) *exec.Cmd) Driver {
	return Driver{Command: command}
}

func (Driver) ID() string { return "pi" }

func (d Driver) InspectConnection(ctx context.Context, selectedModel, _ string) (contract.ConnectionInfo, error) {
	plan, err := d.piPlan(ctx, selectedModel)
	if err != nil {
		return contract.ConnectionInfo{}, err
	}
	contract.RememberPlan("pi", plan.Info.Identity, plan)
	return plan.Info, nil
}

func (d Driver) ModelOptions(ctx context.Context, selectedModel string) (contract.ModelOptions, error) {
	info, err := d.InspectConnection(ctx, selectedModel, "")
	if err != nil {
		return contract.ModelOptions{}, err
	}
	return contract.ModelOptions{ResolvedModel: info.ResolvedModel}, nil
}

// Parse exposes Pi JSON stream parsing for cross-package protocol tests.
func Parse(r io.Reader, gate *bridge.Bridge, live *bridge.Liveness) error {
	return parsePi(r, gate, live)
}

// Prepare exposes Pi non-gated invocation prep for session regression tests.
func Prepare(req contract.Request, workdir string, gate *bridge.Bridge, probeURL string, launch *Plan) ([]string, map[string]string, error) {
	return preparePi(req, workdir, gate, probeURL, launch)
}

// ResolvePlan exposes Pi connection plan resolution for connection tests.
func (d Driver) ResolvePlan(ctx context.Context, selectedModel string) (Plan, error) {
	return d.piPlan(ctx, selectedModel)
}

// SessionArgs exposes Pi session argument validation for session tests.
func SessionArgs(req contract.Request) ([]string, error) { return piSessionArgs(req) }

// ProbeSettings exposes the synthetic Pi probe settings JSON for tests.
const ProbeSettings = piProbeSettings

// JSONString encodes a JSON string literal for Pi gate tests.
func JSONString(v string) string { return jsonString(v) }

func (d Driver) Run(ctx context.Context, request contract.Request, execute contract.Execute, observe contract.Observe, opts contract.RunOptions) error {
	if opts.Command != nil {
		d.Command = opts.Command
	}
	if request.WorkspaceRoot != "" && (request.ExecutionMode == "workspace_autonomous" || request.ReadOnly) && request.AuthorizeNative != nil {
		if request.ExpectedConnection.Identity != "" {
			if _, ok := contract.CachedPlan("pi", request.ExpectedConnection.Identity); !ok {
				info, err := d.InspectConnection(ctx, request.Model, request.ThinkingLevel)
				if err != nil {
					return err
				}
				if info.Identity != request.ExpectedConnection.Identity {
					return errors.New("Pi connection changed before the gated launch")
				}
			}
		}
		return d.RunNative(ctx, request, execute, observe, opts)
	}
	if opts.Model != "" {
		request.Model = opts.Model
	}
	sess, err := bridge.StartSession(ctx, request, execute, observe, opts, false)
	if err != nil {
		return err
	}
	defer sess.Close()

	adapter := opts.Adapter
	sess.Gate.SetNative(nil)
	if err := sess.Gate.Emit("native_adapter", map[string]any{"executor": adapter.ID, "version": adapter.Version, "program": adapter.Program, "identity": adapter.Identity, "adapter": adapter.Adapter, "isolation": adapter.Isolation, "native_tools": []string{}}); err != nil {
		return err
	}
	sess.Live.Start()
	defer sess.Live.Stop()

	var launch *Plan
	if !opts.SkipCheck && request.ExpectedConnection.Identity != "" {
		if cached, ok := contract.CachedPlan("pi", request.ExpectedConnection.Identity); ok {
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
		cached, ok := contract.CachedPlan("pi", info.Identity)
		if !ok {
			return errors.New("CLI connection snapshot is unavailable")
		}
		plan := cached.(Plan)
		launch = &plan
	}

	args, env, err := preparePi(request, sess.ConfigDir, sess.Gate, opts.ProbeURL, launch)
	if err != nil {
		return err
	}
	if request.ThinkingLevel != "" {
		args = append(args, "--thinking", request.ThinkingLevel)
	}
	cmd := sess.Command("pi", args...)
	cwdDir, cwdErr := bridge.ResolveCommandCWD(request.WorkspaceRoot, request.WorkingDirectory, sess.Gate.TrustedNative())
	if cwdErr != nil {
		return cwdErr
	}
	cmd.Dir = cwdDir
	var baseEnv []string
	if launch != nil {
		baseEnv = launch.Env
	}
	bridge.ApplyCommonEnv(cmd, request, bridge.MergeEnv(env, opts.ExtraEnv), baseEnv, sess.EffectiveProxy, opts.SkipCheck)
	inputText := bridge.BuildInputText(request, sess.PromptJSON, sess.Gate.TrustedNative(), nil, true)
	cmd.Stdin = strings.NewReader(inputText)
	processErr := bridge.RunProcess(sess.Ctx, cmd, sess.Gate, sess.Live, bridge.ProcessHooks{
		ParseStdout: func(stdout io.Reader) error {
			return parsePi(stdout, sess.Gate, sess.Live)
		},
	})
	return sess.Finish(processErr)
}
