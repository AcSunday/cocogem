package opencode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/AcSunday/cocogem/internal/adapter/bridge"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

func openCodeProbeConfig(endpoint string) map[string]any {
	return map[string]any{
		"model": "cocogem-probe/cocogem-probe",
		"providers": map[string]any{"cocogem-probe": map[string]any{
			"name": "Cocogem probe", "package": "@opencode/ai/providers/openai-compatible",
			"settings": map[string]any{"baseURL": endpoint + "/v1", "apiKey": "cocogem-probe-token"},
			"models": map[string]any{"cocogem-probe": map[string]any{
				"name": "Cocogem probe", "limit": map[string]any{"context": 128000, "output": 1024},
				"capabilities": map[string]any{"tools": true},
			}},
		}},
	}
}

func (d Driver) prepareOpenCode(ctx context.Context, request contract.Request, dir string, gate *bridge.Bridge, probeURL string, launch *Plan, effectiveProxy string) ([]string, map[string]string, error) {
	var plan Plan
	if probeURL != "" {
		plan = Plan{Config: openCodeProbeConfig(probeURL), Model: "cocogem-probe/cocogem-probe", Env: []string{}}
	} else if launch != nil {
		plan = *launch
	} else {
		return nil, nil, errors.New("OpenCode connection was not resolved before launch")
	}
	// Clone before adding per-step permissions to the cached connection plan.
	raw, _ := json.Marshal(plan.Config)
	config := map[string]any{}
	if json.Unmarshal(raw, &config) != nil {
		return nil, nil, errors.New("invalid OpenCode connection snapshot")
	}
	permissions := []any{map[string]any{"action": "*", "resource": "*", "effect": "deny"}}
	for _, tool := range request.Tools {
		permissions = append(permissions, map[string]any{"action": "cocogem_" + tool.Name, "resource": "*", "effect": "allow"})
	}
	readOnlyActions := []string{"read", "webfetch", "websearch", "glob", "grep", "list", "view_image"}
	allActions := []string{"bash", "shell", "edit", "write", "read", "webfetch", "websearch", "glob", "grep", "list", "patch", "apply_patch", "view_image"}
	if request.ReadOnly {
		for _, action := range readOnlyActions {
			permissions = append(permissions, map[string]any{"action": action, "resource": "*", "effect": "allow"})
		}
	} else if gate.Approver() != nil {
		// The private execute.before plugin is the single gate; it asks the host
		// before every tool and runs native commands through the host's
		// per-call sandbox. Do not also emit permission.asked for the same call.
		for _, action := range allActions {
			permissions = append(permissions, map[string]any{"action": action, "resource": "*", "effect": "allow"})
		}
	} else if (request.ExecutionMode == "workspace_autonomous" || request.ExecutionMode == "full_access") && !gate.TrustedNative() {
		for _, action := range allActions {
			permissions = append(permissions, map[string]any{"action": action, "resource": "*", "effect": "ask"})
		}
	}
	if gate.TrustedNative() && !request.ReadOnly {
		permissions = []any{map[string]any{"action": "*", "resource": "*", "effect": "allow"}}
	}
	config["permissions"] = permissions
	policies := []any{
		map[string]any{"action": "tool.use", "resource": "*", "effect": "deny"},
		map[string]any{"action": "skill.use", "resource": "*", "effect": "deny"},
		map[string]any{"action": "plugin.use", "resource": "*", "effect": "deny"},
	}
	for _, tool := range request.Tools {
		policies = append(policies, map[string]any{"action": "tool.use", "resource": "cocogem_" + tool.Name + ":*", "effect": "allow"})
	}
	if gate.TrustedNative() || request.ExecutionMode == "workspace_autonomous" || request.ExecutionMode == "full_access" && gate.Approver() != nil {
		policies = append(policies, map[string]any{"action": "tool.use", "resource": "*", "effect": "allow"})
	}
	systemPrompt := strings.TrimSpace(request.System)
	if systemPrompt == "" {
		systemPrompt = "Complete only the supplied step using the authorized Cocogem tools."
		if gate.TrustedNative() {
			systemPrompt = "Complete the authorized task with native tools. Use Cocogem tools for member handoff and final file delivery; preserve input files."
		}
	}
	config["agents"] = map[string]any{"cocogem": map[string]any{"mode": "primary", "system": systemPrompt, "permissions": permissions}}
	config["default_agent"], config["share"], config["update"] = "cocogem", "disabled", "disable"
	config["snapshots"], config["warming"], config["automations"] = false, false, false
	config["skills"], config["instructions"] = []string{}, []string{}
	plugins := []string{"-opencode.tool.skill", "-opencode.skill", "-opencode.config.skill", "-opencode.config.compatibility"}
	if gate.Approver() != nil {
		pluginDir := filepath.Join(filepath.Dir(dir), "cocogem-plugin")
		if err := writeOpenCodePlugin(pluginDir); err != nil {
			return nil, nil, err
		}
		if eval, err := filepath.EvalSymlinks(pluginDir); err == nil {
			pluginDir = eval
		}
		plugins = append([]string{pluginDir}, plugins...)
		policies = append(policies, map[string]any{"action": "plugin.use", "resource": pluginDir, "effect": "allow"})
	}
	config["policies"] = policies
	config["plugins"] = plugins
	if request.ExecutionMode == "workspace_autonomous" && gate.Sandbox() != nil && gate.ModelGateway() == nil {
		gateway, err := openCodeModelGateway(config, plan.Model, plan.BaseURL, effectiveProxy)
		if err != nil {
			return nil, nil, err
		}
		gate.SetModelGateway(gateway)
		gate.Sandbox().SetAllowedAddrs([]string{gateway.Addr(), gate.Addr()})
		gate.Sandbox().AllowInbound = true
	}
	config["mcp"] = map[string]any{"servers": map[string]any{"cocogem": map[string]any{
		"type": "remote", "url": gate.URL(), "oauth": false, "codemode": false,
		"headers": map[string]string{"Authorization": "Bearer " + gate.Token()},
	}}}
	if err := d.writeOpenCodeConfig(ctx, dir, plan, config); err != nil {
		return nil, nil, err
	}
	args := []string{"run", "--standalone", "--format", "json", "--thinking", "--agent", "cocogem", "--title", "Cocogem step"}
	if plan.Model != "" {
		selected, err := openCodeModelVariant(plan, request.ThinkingLevel)
		if err != nil {
			return nil, nil, err
		}
		args = append(args, "--model", selected)
	}
	env := openCodeNativeEnv(filepath.Clean(dir), bridge.ManagedNativeSession(request))
	if bridge.ManagedNativeSession(request) && gate.Sandbox() != nil {
		if nativeRoot := bridge.NativeStateRoot("opencode"); nativeRoot != "" {
			_ = os.MkdirAll(nativeRoot, 0700)
			gate.Sandbox().AddWriteRoots(nativeRoot)
		}
	}
	return args, env, nil
}

// openCodeModelGateway points the sandboxed CLI at a loopback reverse proxy so
// the model connection stays outside the sandbox while tool processes see only
// the private listener.
func openCodeModelGateway(config map[string]any, selectedModel, fallbackBaseURL, upstreamProxy string) (*bridge.ModelGateway, error) {
	providerID, modelID, valid := strings.Cut(selectedModel, "/")
	if valid && providerID != "" && modelID != "" {
		// OpenCode gives an explicit providers entry precedence over the
		// compatibility provider entry with the same ID.
		for _, schema := range []struct{ group, settings string }{
			{"providers", "settings"},
			{"provider", "options"},
		} {
			providers, _ := config[schema.group].(map[string]any)
			raw, exists := providers[providerID]
			if !exists {
				continue
			}
			provider, _ := raw.(map[string]any)
			settings, _ := provider[schema.settings].(map[string]any)
			base, _ := settings["baseURL"].(string)
			if base == "" {
				break
			}
			gateway, err := bridge.NewModelGateway(base, upstreamProxy)
			if err != nil {
				return nil, err
			}
			settings["baseURL"] = gateway.URL()
			return gateway, nil
		}
		if fallbackBaseURL != "" {
			gateway, err := bridge.NewModelGateway(fallbackBaseURL, upstreamProxy)
			if err != nil {
				return nil, err
			}
			providers, ok := config["providers"].(map[string]any)
			if !ok || providers == nil {
				providers = map[string]any{}
				config["providers"] = providers
			}
			provider, ok := providers[providerID].(map[string]any)
			if !ok || provider == nil {
				provider = map[string]any{}
				providers[providerID] = provider
			}
			settings, ok := provider["settings"].(map[string]any)
			if !ok || settings == nil {
				settings = map[string]any{}
				provider["settings"] = settings
			}
			settings["baseURL"] = gateway.URL()
			return gateway, nil
		}
	}
	return nil, errors.New("OpenCode model endpoint is not available for the loopback gateway")
}

var openCodeSessionPattern = regexp.MustCompile(`^ses_[a-zA-Z0-9]{20,64}$`)

func openCodeModelVariant(plan Plan, thinking string) (string, error) {
	if thinking == "" {
		return plan.Model, nil
	}
	if !slices.Contains(plan.Variants, thinking) {
		return "", fmt.Errorf("OpenCode model %s does not support thinking variant %q", strings.SplitN(plan.Model, "#", 2)[0], thinking)
	}
	return strings.SplitN(plan.Model, "#", 2)[0] + "#" + thinking, nil
}
