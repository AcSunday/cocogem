package codex

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"

	"github.com/AcSunday/cocogem/internal/adapter/bridge"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	toolexec "github.com/AcSunday/cocogem/internal/tool/exec"
)

// Plan is the frozen Codex connection configuration cached by identity.
type Plan struct {
	Info     contract.ConnectionInfo
	Resolved string
	Args     []string
	Env      map[string]string
}

// Driver implements contract.Driver for OpenAI Codex CLI.
type Driver struct{}

// New returns the Codex CLI adapter driver.
func New() Driver { return Driver{} }

func (Driver) ID() string { return "codex" }

// ConnectionConfig exposes config resolution for connection tests.
func ConnectionConfig(selectedModel string) (string, []string, map[string]string, error) {
	return codexConnectionConfig(selectedModel)
}

// InfoFromLaunch computes the non-secret connection digest for Codex launch args/env.
func InfoFromLaunch(resolved string, args []string, env map[string]string) contract.ConnectionInfo {
	envKeys := make([]string, 0, len(env))
	for key := range env {
		envKeys = append(envKeys, key)
	}
	sort.Strings(envKeys)
	launchArgs := append([]string{}, args...)
	sort.Strings(launchArgs)
	fields := map[string]any{
		"executor": "codex",
		"model":    resolved,
		"args":     launchArgs,
		"env_keys": envKeys,
	}
	return contract.ConnectionInfo{ResolvedModel: resolved, Identity: contract.ConnectionDigest(fields)}
}

func (Driver) InspectConnection(_ context.Context, selectedModel, _ string) (contract.ConnectionInfo, error) {
	resolved, args, env, err := codexConnectionConfig(selectedModel)
	if err != nil {
		return contract.ConnectionInfo{}, err
	}
	info := InfoFromLaunch(resolved, args, env)
	contract.RememberPlan("codex", info.Identity, Plan{Info: info, Resolved: resolved, Args: args, Env: env})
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
	return parseCodex(r, gate, live)
}

// Prepare exposes exec-mode arg preparation for session regression tests.
func Prepare(req contract.Request, workdir string, gate *bridge.Bridge, probe bool, launch *Plan) ([]string, map[string]string, error) {
	return prepareCodex(req, workdir, gate, probe, launch)
}

// PrepareAppServer exposes app-server arg preparation for session regression tests.
func PrepareAppServer(req contract.Request, workdir string, gate *bridge.Bridge, launch *Plan, profile string, roots, denies []string, threadConfig *map[string]any) ([]string, map[string]string, error) {
	return prepareCodexAppServer(req, workdir, gate, launch, profile, roots, denies, threadConfig)
}

// NamedProfileSupported reports whether the installed Codex version supports
// named filesystem permission profiles on this OS.
func NamedProfileSupported(version string) bool { return codexNamedProfileSupported(version) }

func (d Driver) Run(ctx context.Context, request contract.Request, execute contract.Execute, observe contract.Observe, opts contract.RunOptions) error {
	if opts.Model != "" {
		request.Model = opts.Model
	}
	sess, err := bridge.StartSession(ctx, request, execute, observe, opts, false)
	if err != nil {
		return err
	}
	defer sess.Close()

	adapter := opts.Adapter
	codexAppServer := (request.ExecutionMode == "workspace_autonomous" || request.ExecutionMode == "full_access") && request.AuthorizeNative != nil
	var dangerous []string
	var codexRoots []string
	codexProfile := ""
	codexThreadConfig := map[string]any{}

	if codexAppServer && request.ExecutionMode == "workspace_autonomous" && !codexNamedProfileSupported(adapter.Version) {
		codexAppServer = false
		request.NativeTools = withoutNativeFileEffectTools(request.NativeTools)
		if err := sess.Gate.Notice("native_boundary_unavailable", "the installed Codex version or platform does not prove named permission-profile support; native file, command and image tools are disabled and scoped host tools remain available"); err != nil {
			return err
		}
	}
	if codexAppServer && request.ExecutionMode == "workspace_autonomous" {
		beforeImage := len(request.NativeTools)
		request.NativeTools = withoutNativeImageTool(request.NativeTools)
		if len(request.NativeTools) != beforeImage {
			if err := sess.Gate.Notice("codex_view_image_unavailable", "native image reads cannot be bound to a per-call host approval; native image is disabled and host file tools remain available"); err != nil {
				return err
			}
		}
		codexProfile = newCodexProfileName(request.SessionKey)
		if codexProfile == "" {
			codexAppServer = false
			request.NativeTools = withoutNativeFileEffectTools(request.NativeTools)
			if err := sess.Gate.Notice("native_boundary_unavailable", "a private Codex permission profile could not be created; native file, command and image tools are disabled and scoped host tools remain available"); err != nil {
				return err
			}
		}
	}
	if codexAppServer && (request.ExecutionMode == "workspace_autonomous" || request.ReadOnly) {
		codexRoots = codexNativeRoots(request.WorkspaceRoot, request.WorkingDirectory)
		if gitDir, commonGit := toolexec.WorktreeMeta(request.WorkspaceRoot); gitDir != "" {
			extra := []string{gitDir}
			if commonGit != "" {
				extra = append(extra, filepath.Join(commonGit, "objects"))
			}
			codexRoots = codexNativeRoots(append(codexRoots, extra...)...)
			dangerous = append(dangerous, toolexec.GitMetadataDenies(request.WorkspaceRoot)...)
		} else if denies := toolexec.GitMetadataDenies(request.WorkspaceRoot); len(denies) > 0 {
			dangerous = append(dangerous, denies...)
		}
		if bridge.ConfigInsideRoot(request.WorkspaceRoot, sess.WorkDir) || bridge.ConfigInsideRoot(request.WorkingDirectory, sess.WorkDir) {
			codexAppServer = false
			request.NativeTools = withoutNativeFileEffectTools(request.NativeTools)
			if err := sess.Gate.Notice("native_boundary_unavailable", "the private Codex configuration would be readable through a native root; native file, command and image tools are disabled and scoped host tools remain available"); err != nil {
				return err
			}
		} else {
			scan := bridge.GateHardlinkScan(nil, codexRoots...)
			if scan.Unknown() {
				codexAppServer = false
				request.NativeTools = withoutNativeFileEffectTools(request.NativeTools)
				if err := sess.Gate.Notice("native_hardlink_unverified", "the Codex project/task roots could not be fully scanned for external hardlinks; native file, command and image tools are disabled and scoped host tools remain available"); err != nil {
					return err
				}
			} else if len(scan.Dangerous()) != 0 {
				dangerous = append(dangerous, scan.Dangerous()...)
				if err := sess.Gate.Notice("native_hardlink_isolated", fmt.Sprintf("%d file(s) link outside the Codex project/task roots; those exact paths are denied to native commands", len(scan.Dangerous()))); err != nil {
					return err
				}
			}
		}
	}
	files, web := bridge.SanitizeExecutionNativeTools(request.Executor, request.NativeTools, request.WorkspaceRoot, request.ExecutionMode)
	nativeNames := bridge.NativeToolNames(files, web)
	sess.Gate.SetNative(nativeNames)
	if err := sess.Gate.Emit("native_adapter", map[string]any{"executor": adapter.ID, "version": adapter.Version, "program": adapter.Program, "identity": adapter.Identity, "adapter": adapter.Adapter, "isolation": adapter.Isolation, "native_tools": nativeNames}); err != nil {
		return err
	}
	cwdDir, cwdErr := bridge.ResolveCommandCWD(request.WorkspaceRoot, request.WorkingDirectory, sess.Gate.TrustedNative())
	if cwdErr != nil {
		return cwdErr
	}
	var approver *bridge.NativeApprover
	if codexAppServer {
		approver = bridge.NewNativeApprover(sess.Gate, sess.Live, request, adapter.ID, nil)
		approver.SetDangerousPaths(dangerous)
		sess.Gate.SetApprover(approver)
		sess.Gate.SetNativeBoundary(true)
		sess.Gate.SetCWD(cwdDir)
		sess.Gate.SetNativeFullAccess(request.ExecutionMode == "full_access")
	}
	sess.Live.Start()
	defer sess.Live.Stop()

	var launch *Plan
	if !opts.SkipCheck && request.ExpectedConnection.Identity != "" {
		if cached, ok := contract.CachedPlan("codex", request.ExpectedConnection.Identity); ok {
			if plan, ok := cached.(Plan); ok {
				launch = &plan
			}
		}
	}
	var args []string
	var env map[string]string
	if codexAppServer {
		args, env, err = prepareCodexAppServer(request, sess.WorkDir, sess.Gate, launch, codexProfile, codexRoots, dangerous, &codexThreadConfig)
	} else {
		args, env, err = prepareCodex(request, sess.WorkDir, sess.Gate, opts.CodexProbe, launch)
	}
	if err != nil {
		return err
	}
	args = append(args, opts.ExtraArgs...)
	if opts.SkipCheck && !bridge.ManagedNativeSession(request) {
		env = bridge.MergeEnv(env, map[string]string{"CODEX_HOME": sess.WorkDir})
	}
	env = bridge.MergeEnv(env, opts.ExtraEnv)

	cmd := sess.Command("codex", args...)
	if codexAppServer && cmd != nil && cmd.Path != "" {
		// Resolve symlink wrappers (e.g. ~/.local/bin/codex -> standalone release)
		// so macOS Seatbelt fs sandbox helpers can execvp the physical binary
		// without broadening sandbox read rules to ~/.local/bin.
		if resolved, err := filepath.EvalSymlinks(cmd.Path); err == nil && resolved != "" {
			cmd.Path = resolved
		}
	}
	cmd.Dir = cwdDir
	bridge.ApplyCommonEnv(cmd, request, env, nil, sess.EffectiveProxy, opts.SkipCheck)
	inputText := bridge.BuildInputText(request, sess.PromptJSON, sess.Gate.TrustedNative(), nativeNames, true)

	var processErr error
	if codexAppServer {
		processErr = d.streamCodexAppServer(sess.Ctx, cmd, sess.Gate, sess.Live, inputText, approver, codexProfile, codexRoots, dangerous, codexThreadConfig)
	} else {
		cmd.Stdin = strings.NewReader(inputText)
		processErr = bridge.RunProcess(sess.Ctx, cmd, sess.Gate, sess.Live, bridge.ProcessHooks{
			ParseStdout: func(stdout io.Reader) error {
				return parseCodex(stdout, sess.Gate, sess.Live)
			},
		})
	}
	return sess.Finish(processErr)
}
