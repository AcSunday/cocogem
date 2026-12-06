package adapter

import (
	"context"
	"io"
	"net/http"
	"os"
	"os/exec"

	"github.com/AcSunday/cocogem/internal/adapter/agy"
	"github.com/AcSunday/cocogem/internal/adapter/bridge"
	"github.com/AcSunday/cocogem/internal/adapter/claude"
	"github.com/AcSunday/cocogem/internal/adapter/codex"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/adapter/opencode"
	"github.com/AcSunday/cocogem/internal/adapter/pi"
	"github.com/AcSunday/cocogem/internal/adapter/probe"
)

type runOptions = contract.RunOptions

const (
	piSession        = "22222222-2222-4222-8222-222222222222"
	piProbeSettings  = pi.ProbeSettings
	hostToolDeadline = bridge.HostToolDeadline
	activityItems    = bridge.ActivityItems
	activityInterval = bridge.ActivityInterval
)

func check(ctx context.Context, id string, command func(string, ...string) *exec.Cmd) (contract.AdapterInfo, error) {
	return probe.CheckWithLauncher(ctx, id, command)
}

func capabilityError(id, version, help string) error {
	return probe.CapabilityError(id, version, help)
}

func programIdentity(path string, info os.FileInfo) string {
	return probe.ProgramIdentity(path, info)
}

func contextProbeTools() []contract.Tool { return probe.ContextProbeTools() }

func writeSSEJSON(w http.ResponseWriter, value any) { probe.WriteSSEJSON(w, value) }

type probeResult struct {
	passed bool
	reason string
}

func runIsolationProbe(ctx context.Context, info contract.AdapterInfo) probeResult {
	passed, reason := probe.RunIsolationProbe(ctx, info, (Provider{}).run)
	return probeResult{passed: passed, reason: reason}
}

func parseClaude(r io.Reader, gate *bridge.Bridge, live *bridge.Liveness) error {
	return claude.Parse(r, gate, live)
}

func parseCodex(r io.Reader, gate *bridge.Bridge, live *bridge.Liveness) error {
	return codex.Parse(r, gate, live)
}

func parseAgy(r io.Reader, gate *bridge.Bridge, live *bridge.Liveness) error {
	return agy.Parse(r, gate, live)
}

func parsePi(r io.Reader, gate *bridge.Bridge, live *bridge.Liveness) error {
	return pi.Parse(r, gate, live)
}

func streamProcess(ctx context.Context, executor string, cmd *exec.Cmd, gate *bridge.Bridge, live *bridge.Liveness) error {
	return bridge.RunProcess(ctx, cmd, gate, live, bridge.ProcessHooks{
		ParseStdout: func(stdout io.Reader) error {
			switch executor {
			case "codex":
				return codex.Parse(stdout, gate, live)
			case "agy":
				return agy.Parse(stdout, gate, live)
			case "pi":
				return pi.Parse(stdout, gate, live)
			default:
				return claude.Parse(stdout, gate, live)
			}
		},
	})
}

func agyStepSettings(base map[string]any, probeURL string) map[string]any {
	return agy.StepSettings(base, probeURL)
}

func prepareAgy(req contract.Request, configDir string, gate *bridge.Bridge, broker *bridge.GateBroker, base map[string]any, probeURL string) ([]string, error) {
	return agy.Prepare(req, configDir, gate, broker, base, probeURL)
}

func agyStartupFailure(streamErr error, stderr string, stdoutBytes int64) error {
	return agy.StartupFailure(streamErr, stderr, stdoutBytes)
}

func claudeArgs(configPath, settingsPath string, native []string) []string {
	return claude.Args(configPath, settingsPath, native)
}

func claudeExecutionArgs(configPath, settingsPath string, native []string, request contract.Request) []string {
	return claude.ExecutionArgs(configPath, settingsPath, native, request)
}

func claudeBidirectionalArgs(configPath, settingsPath string, native []string, request contract.Request) []string {
	return claude.BidirectionalArgs(configPath, settingsPath, native, request)
}

func claudeStepSettings(base map[string]any, configDir string) map[string]any {
	return claude.StepSettings(base, configDir)
}

func claudeConnectionSettings() (map[string]any, error) {
	return claude.ConnectionSettings()
}

func claudeInfoFromSettings(settings map[string]any, selectedModel string) contract.ConnectionInfo {
	return claude.InfoFromSettings(settings, selectedModel)
}

func codexConnectionConfig(selectedModel string) (string, []string, map[string]string, error) {
	return codex.ConnectionConfig(selectedModel)
}

func codexConnectionInfo(selectedModel string) (contract.ConnectionInfo, error) {
	return codex.New().InspectConnection(context.Background(), selectedModel, "")
}

func codexNamedProfileSupported(version string) bool {
	return codex.NamedProfileSupported(version)
}

func prepareCodex(req contract.Request, workdir string, gate *bridge.Bridge, probeMode bool, launch *codex.Plan) ([]string, map[string]string, error) {
	return codex.Prepare(req, workdir, gate, probeMode, launch)
}

func prepareCodexAppServer(req contract.Request, workdir string, gate *bridge.Bridge, launch *codex.Plan, profile string, roots, denies []string, threadConfig *map[string]any) ([]string, map[string]string, error) {
	return codex.PrepareAppServer(req, workdir, gate, launch, profile, roots, denies, threadConfig)
}

func preparePi(req contract.Request, workdir string, gate *bridge.Bridge, probeURL string, launch *pi.Plan) ([]string, map[string]string, error) {
	return pi.Prepare(req, workdir, gate, probeURL, launch)
}

func piSessionArgs(req contract.Request) ([]string, error) { return pi.SessionArgs(req) }
func piConfigIdentity(raw []byte) string                   { return contract.RedactedConfigDigest(raw) }
func jsonString(v string) string                           { return pi.JSONString(v) }

func openCodeProbeConfig(endpoint string) map[string]any { return opencode.ProbeConfig(endpoint) }

func (p Provider) effectiveProxy(req contract.Request, skipCheck bool) string {
	return (contract.RunOptions{SkipCheck: skipCheck, DefaultProxy: p.DefaultProxy}).EffectiveProxy(req)
}

func (p Provider) piPlan(ctx context.Context, selectedModel string) (pi.Plan, error) {
	return pi.New(p.command).ResolvePlan(ctx, selectedModel)
}

func (p Provider) openCodePlan(ctx context.Context, selected string) (opencode.Plan, error) {
	return opencode.New(p.command, p.DefaultProxy).ResolvePlan(ctx, selected)
}

func (p Provider) writeOpenCodeConfig(ctx context.Context, dir string, plan opencode.Plan, config map[string]any) error {
	return opencode.New(p.command, p.DefaultProxy).WriteConfig(ctx, dir, plan, config)
}

func (p Provider) openCodeAPI(ctx context.Context, dir string, env []string, operation string) ([]byte, error) {
	return opencode.New(p.command, p.DefaultProxy).API(ctx, dir, env, operation)
}

func (p Provider) prepareOpenCode(ctx context.Context, req contract.Request, dir string, gate *bridge.Bridge, probeURL string, launch *opencode.Plan) ([]string, map[string]string, error) {
	return opencode.New(p.command, p.DefaultProxy).Prepare(ctx, req, dir, gate, probeURL, launch)
}

func sanitizeNativeTools(executor string, requested []string, root string) (files, web []string) {
	return bridge.SanitizeNativeTools(executor, requested, root)
}
