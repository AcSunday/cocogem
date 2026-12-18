package pi

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/AcSunday/cocogem/internal/adapter/bridge"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	"github.com/AcSunday/cocogem/internal/security/pathscope"
)

// RunNative is the workspace_autonomous / read-only gated Pi entry point.
func (d Driver) RunNative(ctx context.Context, request contract.Request, execute contract.Execute, observe contract.Observe, opts contract.RunOptions) error {
	if observe == nil || execute == nil {
		return errors.New("native CLI requires execution and observation handlers")
	}
	if request.AuthorizeNative == nil {
		return errors.New("project-autonomous native execution requires the host approval callback")
	}
	if request.ExecutionMode != "workspace_autonomous" && !request.ReadOnly {
		return errors.New("the gated native path is only for workspace_autonomous or read-only turns")
	}
	if err := domws.ValidateExecutionOptions(request.Executor, request.ContextSize, request.ThinkingLevel); err != nil {
		return err
	}
	if opts.Model != "" {
		request.Model = opts.Model
	}
	adapterInfo := opts.Adapter
	command := opts.Command
	if command == nil {
		command = d.Command
	}
	if command == nil {
		command = exec.Command
	}
	d.Command = command
	parent := ctx
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	gate, err := bridge.New(runCtx, request.Tools, execute, observe)
	if err != nil {
		return err
	}
	defer gate.Close()
	gate.SetStop(cancel)
	gate.SetTrustedNative(true)
	gate.SetRequired(request.RequiredTools)
	gate.SetSession(request.SessionMode, request.SessionID, bridge.ManagedNativeSession(request))
	if request.SessionMode == "resume" && (!bridge.ManagedNativeSession(request) || request.SessionID == "") {
		return errors.New("a managed session resume requires its exact native session identity")
	}
	if bridge.ManagedNativeSession(request) {
		unlock, lockErr := bridge.AcquireManagedSessionLock(ctx, request.SessionKey, "pi")
		if lockErr != nil {
			return lockErr
		}
		defer unlock()
	}
	base, err := os.MkdirTemp("", "cocogem-native-*")
	if err != nil {
		return errors.New("create isolated CLI directory")
	}
	defer os.RemoveAll(base)
	workdir := filepath.Join(base, ".cocogem")
	if err := os.MkdirAll(workdir, 0700); err != nil {
		return errors.New("create isolated CLI directory")
	}
	prompt, err := json.Marshal(request.Messages)
	if err != nil {
		return contract.NewFailure(contract.FailureHostInputLimit, "required context could not be encoded for the native CLI")
	}
	if budget, exceeded := request.ExceedsInputBudget(prompt); exceeded {
		return contract.NewFailure(contract.FailureHostInputLimit, "required context exceeds the %d-token host input budget", budget)
	}
	launch, err := d.resolveLaunchPlan(runCtx, request)
	if err != nil {
		return err
	}
	live := bridge.NewLiveness(runCtx, cancel, observe, request.FirstResponseTimeout, request.StallTimeout, request.StallAction)
	gate.SetLiveness(live)
	effectiveProxy := opts.EffectiveProxy(request)
	nativeNames := piGateToolNames(request)
	session, err := preparePiNativeSession(request, base, workdir, gate, live, launch, "", effectiveProxy)
	if err != nil {
		return err
	}
	defer session.close()
	args, env, err := session.nativeArgs()
	if err != nil {
		return err
	}
	if err := gate.Emit("native_adapter", map[string]any{
		"executor": adapterInfo.ID, "version": adapterInfo.Version, "program": adapterInfo.Program,
		"identity": adapterInfo.Identity, "adapter": "pi-rpc-gate", "isolation": "per-call-sandbox",
		"native_tools": nativeNames,
	}); err != nil {
		return err
	}
	gate.SetNative(nativeNames)
	cmd := command("pi", args...)
	cmd.Dir = request.WorkspaceRoot
	if len(opts.ExtraEnv) != 0 {
		env = bridge.MergeEnv(env, opts.ExtraEnv)
	}
	if request.WorkingDirectory != "" {
		ioRoot := pathscope.ResolvePhysical(request.WorkingDirectory)
		env = bridge.MergeEnv(env, map[string]string{
			"COCOGEM_IO_DIR":     ioRoot,
			"COCOGEM_IO_INPUTS":  filepath.Join(ioRoot, "inputs"),
			"COCOGEM_IO_OUTPUTS": filepath.Join(ioRoot, "outputs"),
		})
	}
	cmd.Env = bridge.OverrideEnv(mergeBaseEnvironment(cmd.Env, launchEnvironment(launch)), env)
	if effectiveProxy != "" {
		cmd.Env = bridge.OverrideEnv(cmd.Env, bridge.NativeProxyEnv(effectiveProxy, os.Getenv("NO_PROXY")+","+os.Getenv("no_proxy")))
	}
	live.Start()
	defer live.Stop()
	inputText := bridge.BuildInputText(request, prompt, true, nativeNames, true)
	processErr := d.streamPiNative(runCtx, cmd, gate, live, session, inputText)
	return finishGateAttempt(parent, runCtx, gate, live, processErr)
}

func finishGateAttempt(parent, ctx context.Context, gate *bridge.Bridge, live *bridge.Liveness, processErr error) error {
	usageErr := gate.EmitUsage()
	gate.Close()
	var failures []error
	failures = contract.AppendFailure(failures, parent.Err())
	failures = contract.AppendFailure(failures, live.Failure())
	failures = contract.AppendFailure(failures, gate.RequireTools())
	failures = contract.AppendFailure(failures, gate.Failure())
	failures = contract.AppendFailure(failures, processErr)
	failures = contract.AppendFailure(failures, usageErr)
	_ = ctx
	if len(failures) != 0 {
		return errors.Join(failures...)
	}
	return nil
}

func mergeBaseEnvironment(current, fallback []string) []string {
	if len(current) != 0 {
		return current
	}
	if len(fallback) != 0 {
		return fallback
	}
	return os.Environ()
}

func (d Driver) resolveLaunchPlan(ctx context.Context, request contract.Request) (*Plan, error) {
	if request.ExpectedConnection.Identity != "" {
		if cached, ok := contract.CachedPlan("pi", request.ExpectedConnection.Identity); ok {
			if plan, ok := cached.(Plan); ok {
				return &plan, nil
			}
		}
	}
	info, err := d.InspectConnection(ctx, request.Model, request.ThinkingLevel)
	if err != nil {
		return nil, err
	}
	if request.ExpectedConnection.Identity != "" && info.Identity != request.ExpectedConnection.Identity {
		return nil, errors.New("Pi connection changed before the gated launch")
	}
	cached, ok := contract.CachedPlan("pi", info.Identity)
	if !ok {
		return nil, errors.New("Pi connection snapshot is unavailable")
	}
	plan, ok := cached.(Plan)
	if !ok {
		return nil, errors.New("Pi connection snapshot is unavailable")
	}
	return &plan, nil
}

func launchEnvironment(plan *Plan) []string {
	if plan == nil || len(plan.Env) == 0 {
		return os.Environ()
	}
	return append([]string{}, plan.Env...)
}

func piGateToolNames(request contract.Request) []string {
	if request.ReadOnly {
		return []string{"read"}
	}
	return []string{"read", "bash", "edit", "write"}
}
