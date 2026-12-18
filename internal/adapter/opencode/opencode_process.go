package opencode

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/AcSunday/cocogem/internal/adapter/bridge"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/proc"
)

// OpenCode loads MCP servers asynchronously. Warm the private server before
// starting a turn so the model receives the full tool menu on its first call.
func (d Driver) streamOpenCode(ctx context.Context, cmd *exec.Cmd, gate *bridge.Bridge, live *bridge.Liveness) (result error) {
	command := d.Command
	if command == nil {
		command = exec.Command
	}
	dir, err := filepath.EvalSymlinks(cmd.Dir)
	if err != nil {
		return contract.NewFailure(contract.FailureProcess, "cannot resolve OpenCode working directory")
	}
	cmd.Dir = dir
	cmd.Env = bridge.OverrideEnv(cmd.Env, map[string]string{"PWD": dir})
	serveArgs := []string{"serve", "--stdio", "--port", "0"}
	if bridge.DebugNative() {
		serveArgs = append(serveArgs, "--log-level", "debug", "--print-logs")
	}
	server := command("opencode", serveArgs...)
	server.Dir, server.Env = cmd.Dir, bridge.OverrideEnv(cmd.Env, map[string]string{"OPENCODE_PASSWORD": gate.Token()})
	if gate.PluginTokenFile() != "" {
		server.Env = bridge.OverrideEnv(server.Env, map[string]string{
			"COCOGEM_PLUGIN_URL": gate.PluginURL(), "COCOGEM_PLUGIN_TOKEN_FILE": gate.PluginTokenFile(), "COCOGEM_PROJECT_ROOT": cmd.Dir,
		})
	}
	if gate.Sandbox() != nil {
		profile, profileErr := gate.Sandbox().Profile("opencode-server", nil, nil)
		if profileErr != nil {
			return profileErr
		}
		sandboxArgs := append([]string{"-f", profile, "--", "opencode"}, serveArgs...)
		server = command("sandbox-exec", sandboxArgs...)
		server.Dir = cmd.Dir
		server.Env = bridge.OverrideEnv(cmd.Env, gate.Sandbox().Env())
		server.Env = bridge.OverrideEnv(server.Env, map[string]string{"OPENCODE_PASSWORD": gate.Token(), "PWD": cmd.Dir})
		if gate.PluginTokenFile() != "" {
			server.Env = bridge.OverrideEnv(server.Env, map[string]string{
				"COCOGEM_PLUGIN_URL": gate.PluginURL(), "COCOGEM_PLUGIN_TOKEN_FILE": gate.PluginTokenFile(), "COCOGEM_PROJECT_ROOT": cmd.Dir,
			})
		}
	}
	server.Stderr = bridge.NewBoundedBuffer(8192, true)
	lease, err := server.StdinPipe()
	if err != nil {
		return contract.NewFailure(contract.FailureProcess, "open OpenCode server lease")
	}
	defer lease.Close()
	stdout, err := server.StdoutPipe()
	if err != nil {
		return contract.NewFailure(contract.FailureProcess, "open OpenCode server output")
	}
	if err := bridge.ConfigureProcess(server); err != nil {
		return err
	}
	if err := server.Start(); err != nil {
		return contract.NewFailure(contract.FailureProcess, "start isolated OpenCode server")
	}
	join := bridge.WatchCancel(ctx, func() { bridge.TerminateProcess(server) })
	var identity proc.Identity
	var owned bool
	var drained <-chan struct{}
	defer func() {
		bridge.TerminateProcess(server)
		_ = server.Wait()
		join()
		if drained != nil {
			<-drained
		}
		result = errors.Join(result, bridge.ConvergeProcessGroup(server, identity, owned))
	}()
	identity, owned, err = bridge.InspectOwnership(server.Process.Pid, server.Path)
	if err != nil || !owned {
		return contract.NewFailure(contract.FailureProcessUncertain, "OpenCode server process ownership could not be recorded")
	}
	if err := gate.Emit("native_process", map[string]any{"pid": identity.PID, "pgid": identity.PGID, "start": identity.Start, "executable": identity.Executable}); err != nil {
		return err
	}
	ready := make(chan string, 1)
	done := make(chan struct{})
	drained = done
	go func() {
		defer close(done)
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 4096), 65536)
		endpoint := ""
		if scanner.Scan() {
			var state struct {
				URL string `json:"url"`
			}
			if json.Unmarshal(scanner.Bytes(), &state) == nil {
				endpoint = state.URL
			}
		}
		ready <- endpoint
		for scanner.Scan() {
		}
	}()
	startup, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var endpoint string
	select {
	case endpoint = <-ready:
	case <-startup.Done():
		return contract.NewFailure(contract.FailureProcess, "OpenCode server startup timed out")
	}
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Scheme != "http" || parsed.Hostname() != "127.0.0.1" || parsed.Port() == "" || parsed.User != nil {
		if bridge.DebugNative() {
			if buffer, ok := server.Stderr.(*bridge.BoundedBuffer); ok {
				fmt.Fprintf(os.Stderr, "native debug: opencode server stderr=%s\n", buffer.String())
			}
		}
		return contract.NewFailure(contract.FailureProtocol, "OpenCode returned an invalid private server address")
	}
	client := &http.Client{Transport: &http.Transport{Proxy: nil, ResponseHeaderTimeout: 15 * time.Second}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	selected := ""
	for i, arg := range cmd.Args {
		if arg == "--model" && i+1 < len(cmd.Args) {
			selected = cmd.Args[i+1]
		}
	}
	if err := waitOpenCodeMCP(startup, client, endpoint, cmd.Dir, gate.Token()); err != nil {
		return err
	}
	if err := waitOpenCodeModel(startup, client, endpoint, cmd.Dir, gate.Token(), selected); err != nil {
		return err
	}
	if gate.PluginTokenFile() != "" {
		var plugins struct {
			Data []struct {
				ID    string `json:"id"`
				State struct {
					Status string `json:"status"`
					Error  string `json:"error"`
				} `json:"state"`
			} `json:"data"`
		}
		if err := openCodeRequest(ctx, client, http.MethodGet, endpoint+"/api/plugin?location[directory]="+url.QueryEscape(cmd.Dir), gate.Token(), nil, &plugins); err != nil {
			return contract.NewFailure(contract.FailurePermission, "OpenCode plugin inventory could not be verified")
		}
		found := false
		for _, plugin := range plugins.Data {
			if plugin.ID != "cocogem-native-gate" {
				continue
			}
			if plugin.State.Status != "active" || plugin.State.Error != "" {
				return contract.NewFailure(contract.FailurePermission, "the private OpenCode permission plugin is not active: %s", contract.SafeToken(plugin.State.Error))
			}
			found = true
		}
		if !found {
			return contract.NewFailure(contract.FailurePermission, "the private OpenCode permission plugin was not loaded")
		}
	}
	prompt, err := io.ReadAll(cmd.Stdin)
	if err != nil {
		return contract.NewFailure(contract.FailureHostInputLimit, "cannot read OpenCode task input")
	}
	result = runOpenCodeTurn(ctx, client, endpoint, cmd.Dir, gate.Token(), selected, string(prompt), gate, live)
	if bridge.DebugNative() {
		if buffer, ok := server.Stderr.(*bridge.BoundedBuffer); ok {
			fmt.Fprintf(os.Stderr, "native debug: opencode stderr=%s\n", buffer.String())
		}
		filepath.WalkDir(filepath.Join(cmd.Dir, "data", "opencode", "log"), func(path string, entry os.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return nil
			}
			data, _ := os.ReadFile(path)
			if len(data) > 4000 {
				data = data[len(data)-4000:]
			}
			fmt.Fprintf(os.Stderr, "native debug: opencode log %s=%s\n", path, data)
			return nil
		})
	}
	return result
}

func waitOpenCodeMCP(ctx context.Context, client *http.Client, endpoint, dir, password string) error {
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"/api/mcp?location[directory]="+url.QueryEscape(dir), nil)
		if err != nil {
			return contract.NewFailure(contract.FailureProtocol, "invalid OpenCode MCP discovery request")
		}
		request.SetBasicAuth("opencode", password)
		response, err := client.Do(request)
		if err == nil {
			var state struct {
				Data []struct {
					Name   string
					Status struct{ Status string }
				} `json:"data"`
			}
			err = json.NewDecoder(io.LimitReader(response.Body, 65536)).Decode(&state)
			response.Body.Close()
			if response.StatusCode != http.StatusOK || err != nil {
				return contract.NewFailure(contract.FailureProtocol, "OpenCode MCP discovery failed")
			}
			for _, server := range state.Data {
				if server.Name != "cocogem" {
					return contract.NewFailure(contract.FailureProtocol, "OpenCode exposed an unexpected MCP server")
				}
				if server.Status.Status == "connected" {
					// OpenCode 2.2.5 reconciles its tool registry after a 100 ms
					// debounce following MCP.ToolsChanged. Keep the first turn behind it.
					timer := time.NewTimer(150 * time.Millisecond)
					defer timer.Stop()
					select {
					case <-timer.C:
						return nil
					case <-ctx.Done():
						return ctx.Err()
					}
				}
				if strings.Contains(server.Status.Status, "fail") {
					return contract.NewFailure(contract.FailureToolUnavailable, "OpenCode could not connect to the scoped MCP bridge")
				}
			}
		}
		select {
		case <-ctx.Done():
			return contract.NewFailure(contract.FailureToolUnavailable, "OpenCode did not finish scoped MCP initialization")
		case <-ticker.C:
		}
	}
}

// waitOpenCodeModel ensures OpenCode's asynchronous provider/model catalog boot
// has registered the selected provider/model before creating a session.
func waitOpenCodeModel(ctx context.Context, client *http.Client, endpoint, dir, password, selected string) error {
	base, _, _ := strings.Cut(selected, "#")
	provider, id, ok := strings.Cut(base, "/")
	if !ok || provider == "" || id == "" {
		return nil
	}
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"/api/model?location[directory]="+url.QueryEscape(dir), nil)
		if err != nil {
			return contract.NewFailure(contract.FailureProtocol, "invalid OpenCode model readiness request")
		}
		request.SetBasicAuth("opencode", password)
		response, err := client.Do(request)
		if err == nil {
			var state struct {
				Data []struct {
					ProviderID string `json:"providerID"`
					ID         string `json:"id"`
				} `json:"data"`
			}
			err = json.NewDecoder(io.LimitReader(response.Body, 4*1024*1024)).Decode(&state)
			response.Body.Close()
			if response.StatusCode == http.StatusOK && err == nil {
				for _, item := range state.Data {
					if item.ProviderID == provider && item.ID == id {
						return nil
					}
				}
			}
		}
		select {
		case <-ctx.Done():
			return contract.NewFailure(contract.FailureModelUnavailable, "OpenCode did not finish registering model %s/%s", provider, id)
		case <-ticker.C:
		}
	}
}
