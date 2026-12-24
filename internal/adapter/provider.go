// Package adapter dispatches native CLI executions to per-CLI drivers
// (claude, codex, agy, pi, opencode) over the shared bridge and probe layers.
package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"strings"

	"github.com/AcSunday/cocogem/internal/adapter/agy"
	"github.com/AcSunday/cocogem/internal/adapter/bridge"
	"github.com/AcSunday/cocogem/internal/adapter/claude"
	"github.com/AcSunday/cocogem/internal/adapter/codex"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/adapter/opencode"
	"github.com/AcSunday/cocogem/internal/adapter/pi"
	"github.com/AcSunday/cocogem/internal/adapter/probe"
)

// Re-export key contract & bridge primitives for callers of the adapter facade.
type (
	ExecutorInfo = contract.ExecutorInfo
	Failure      = contract.Failure
	FailureKind  = contract.FailureKind
)

const (
	FailureContextOverflow      = contract.FailureContextOverflow
	FailureAuthentication       = contract.FailureAuthentication
	FailureQuota                = contract.FailureQuota
	FailureProtocol             = contract.FailureProtocol
	FailureNetwork              = contract.FailureNetwork
	FailureHostInputLimit       = contract.FailureHostInputLimit
	FailureFirstResponseTimeout = contract.FailureFirstResponseTimeout
	FailureStallTimeout         = contract.FailureStallTimeout
	FailurePermission           = contract.FailurePermission
	FailureToolUnavailable      = contract.FailureToolUnavailable
	FailureModelUnavailable     = contract.FailureModelUnavailable
	FailureProviderTransient    = contract.FailureProviderTransient
	FailureProcess              = contract.FailureProcess
	FailureProcessUncertain     = contract.FailureProcessUncertain
	FailureUnknown              = contract.FailureUnknown
)

func FailureKindOf(err error) FailureKind { return contract.FailureKindOf(err) }
func ToolFree(err error) bool             { return contract.ToolFree(err) }
func NativeTools(executor string, allowed []string, scope string) []string {
	return bridge.NativeTools(executor, allowed, scope)
}
func NativeExecutionTools(executor string, allowed []string, scope, mode string, readOnly bool) []string {
	return bridge.NativeExecutionTools(executor, allowed, scope, mode, readOnly)
}
func PauseToolDeadline(ctx context.Context) func() { return bridge.PauseToolDeadline(ctx) }

// Inspect checks CLI installation and required isolation flags without a model turn.
func Inspect(ctx context.Context, id string) (contract.AdapterInfo, error) {
	return probe.Inspect(ctx, id)
}

// Check proves installed CLI protocol and tool-boundary behavior via isolation probe.
func Check(ctx context.Context, id string) (contract.AdapterInfo, error) {
	p := Provider{}
	return probe.Check(ctx, id, p.run)
}

// Discover probes version and isolation flags for all 5 supported CLIs.
func Discover(ctx context.Context) []ExecutorInfo {
	result := make([]ExecutorInfo, 0, 5)
	for _, id := range []string{"claude", "codex", "agy", "pi", "opencode"} {
		info, _ := Inspect(ctx, id)
		result = append(result, ExecutorInfo{
			ID: info.ID, Installed: info.Installed, Version: info.Version,
			Supported: info.Supported, Reason: info.Reason, Adapter: info.Adapter,
			Isolation: info.Isolation, Program: info.Program, Identity: info.Identity,
			Capabilities: info.Capabilities,
		})
	}
	return result
}

// Provider delegates the tool loop to per-CLI drivers. Its zero value is ready.
type Provider struct {
	command      func(string, ...string) *exec.Cmd
	DefaultProxy string
}

func (p Provider) driver(id string) (contract.Driver, error) {
	switch id {
	case "claude":
		return claude.New(), nil
	case "codex":
		return codex.New(), nil
	case "agy":
		return agy.New(), nil
	case "pi":
		return pi.New(p.command), nil
	case "opencode":
		return opencode.New(p.command, p.DefaultProxy), nil
	default:
		return nil, errors.New("不支持的 CLI")
	}
}

// Check uses the injected launcher when present, keeping tests provider-free.
func (p Provider) Check(ctx context.Context, id string) (contract.AdapterInfo, error) {
	if p.command != nil {
		return probe.CheckWithLauncher(ctx, id, p.command)
	}
	info, err := Check(ctx, id)
	if err != nil {
		return info, err
	}
	if !info.Supported {
		reason := info.Reason
		if reason == "" {
			reason = "CLI isolation could not be confirmed"
		}
		return info, errors.New(reason)
	}
	return info, nil
}

// CheckConnection validates local CLI configuration without calling a model.
func (p Provider) CheckConnection(ctx context.Context, executor, selectedModel string) error {
	_, err := p.InspectConnection(ctx, executor, selectedModel)
	return err
}

// InspectConnection resolves the actual model and non-secret upstream identity.
func (p Provider) InspectConnection(ctx context.Context, executor, selectedModel string) (contract.ConnectionInfo, error) {
	return p.InspectExecutionConnection(ctx, executor, selectedModel, "")
}

// InspectExecutionConnection resolves connection identity including model/thinking selection.
func (p Provider) InspectExecutionConnection(ctx context.Context, executor, selectedModel, thinking string) (contract.ConnectionInfo, error) {
	drv, err := p.driver(executor)
	if err != nil {
		return contract.ConnectionInfo{}, err
	}
	return drv.InspectConnection(ctx, selectedModel, thinking)
}

// ModelOptions returns thinking/variant choices for the resolved model.
func (p Provider) ModelOptions(ctx context.Context, executor, selected string) (contract.ModelOptions, error) {
	if executor != "opencode" {
		return contract.ModelOptions{}, errors.New("model options are only available for OpenCode")
	}
	drv, err := p.driver(executor)
	if err != nil {
		return contract.ModelOptions{}, err
	}
	return drv.ModelOptions(ctx, selected)
}

// RunPiNative runs the workspace_autonomous gated Pi path directly.
func (p Provider) RunPiNative(ctx context.Context, request contract.Request, execute contract.Execute, observe contract.Observe) error {
	info, err := p.Check(ctx, "pi")
	if err != nil {
		return err
	}
	opts := contract.RunOptions{Adapter: info, Command: p.command, DefaultProxy: p.DefaultProxy}
	return pi.New(p.command).RunNative(ctx, request, execute, observe, opts)
}

// mcpOnly strips task/native fields for routing and connection probes.
func mcpOnly(request contract.Request) contract.Request {
	request.TrustedExecution, request.WorkingDirectory = false, ""
	request.NativeTools, request.WorkspaceRoot, request.NativeProxy = nil, "", ""
	request.ExecutionMode, request.SessionMode, request.SessionID = "", "", ""
	request.SessionKey, request.SessionContextEpoch = "", 0
	request.AuthorizeNative = nil
	return request
}

// Complete performs routing or a connection probe without an API-key dependency.
func (p Provider) Complete(ctx context.Context, request contract.Request, emit func(string) error) (contract.Response, error) {
	request = mcpOnly(request)
	var calls []contract.Block
	var text strings.Builder
	response := contract.Response{}
	observe := func(kind string, data map[string]any) error {
		if kind == "text" {
			chunk := data["text"].(string)
			text.WriteString(chunk)
			if emit != nil {
				return emit(chunk)
			}
		}
		if kind == "usage" {
			response.UsageKnown, _ = data["known"].(bool)
			response.InputTokens = usageInt(data["input_tokens"])
			response.OutputTokens = usageInt(data["output_tokens"])
			response.CacheReadTokens = usageInt(data["cache_read_tokens"])
			response.CacheCreationTokens = usageInt(data["cache_creation_tokens"])
			response.ReportedCostUSD, _ = data["reported_cost_usd"].(float64)
			response.CostKnown, _ = data["cost_known"].(bool)
		}
		return nil
	}
	execute := func(_ context.Context, name string, input json.RawMessage) (string, error) {
		if len(calls) != 0 {
			return "", errors.New("routing permits exactly one tool decision")
		}
		calls = append(calls, contract.Block{Type: "tool_use", ID: "cli-routing", Name: name, Input: append(json.RawMessage{}, input...)})
		return `{"accepted":true,"instruction":"Finish this routing-only invocation. Do not perform the task."}`, nil
	}
	if err := p.Run(ctx, request, execute, observe); err != nil {
		return contract.Response{}, err
	}
	if len(calls) != 0 {
		response.Blocks, response.StopReason = calls, "tool_use"
		return response, nil
	}
	if strings.TrimSpace(text.String()) == "" {
		return contract.Response{}, errors.New("native CLI returned an empty reply")
	}
	response.Blocks, response.StopReason = []contract.Block{{Type: "text", Text: text.String()}}, "end_turn"
	return response, nil
}

// Run starts an isolated native session using the matching CLI driver.
func (p Provider) Run(ctx context.Context, request contract.Request, execute contract.Execute, observe contract.Observe) error {
	return p.run(ctx, request, execute, observe, contract.RunOptions{})
}

func (p Provider) run(ctx context.Context, request contract.Request, execute contract.Execute, observe contract.Observe, opts contract.RunOptions) error {
	drv, err := p.driver(request.Executor)
	if err != nil {
		return err
	}
	if opts.Command == nil {
		opts.Command = p.command
	}
	if opts.DefaultProxy == "" {
		opts.DefaultProxy = p.DefaultProxy
	}
	if !opts.SkipCheck {
		info, checkErr := p.Check(ctx, request.Executor)
		if checkErr != nil {
			return checkErr
		}
		if !info.Supported {
			return errors.New(info.Reason)
		}
		opts.Adapter = info
	}
	return drv.Run(ctx, request, execute, observe, opts)
}

func usageInt(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	default:
		return 0
	}
}

var (
	_ contract.Runner                       = Provider{}
	_ contract.Model                        = Provider{}
	_ contract.AdapterChecker               = Provider{}
	_ contract.ConnectionChecker            = Provider{}
	_ contract.ConnectionInspector          = Provider{}
	_ contract.ExecutionConnectionInspector = Provider{}
	_ contract.ModelOptionsProvider         = Provider{}
)
