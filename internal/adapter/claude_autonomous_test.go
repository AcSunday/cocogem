package adapter

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"github.com/AcSunday/cocogem/internal/adapter/bridge"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// claudeFakeModel emits one tool request and then a final answer. It never
// contacts a provider: the installed CLI talks to this loopback fixture.
func claudeFakeModel(t *testing.T, toolName string, toolInput any) (*httptest.Server, *atomic.Int32) {
	return claudeFakeModelSecret(t, toolName, toolInput, nil)
}

func claudeFakeModelSecret(t *testing.T, toolName string, toolInput any, secret *atomic.Bool) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var turns atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if secret != nil && (strings.Contains(string(body), "KERNEL_SECRET_FIXTURE") || strings.Contains(string(body), "OUTSIDE_SECRET")) {
			secret.Store(true)
		}
		if strings.Contains(r.URL.Path, "count_tokens") {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"input_tokens":1}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		turn := turns.Add(1)
		done := strings.Contains(string(body), `"tool_result"`)
		fmt.Fprintf(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_%d\",\"type\":\"message\",\"role\":\"assistant\",\"model\":\"cocogem-fixture\",\"content\":[],\"stop_reason\":null,\"stop_sequence\":null,\"usage\":{\"input_tokens\":1,\"output_tokens\":0}}}\n\n", turn)
		if !done {
			encoded, _ := json.Marshal(toolInput)
			fmt.Fprintf(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"tool_use\",\"id\":\"tool_fixture\",\"name\":%q,\"input\":{}}}\n\n", toolName)
			fmt.Fprintf(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":%q}}\n\n", string(encoded))
			fmt.Fprint(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"tool_use\",\"stop_sequence\":null},\"usage\":{\"output_tokens\":1}}\n\n")
		} else {
			fmt.Fprint(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n")
			fmt.Fprint(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"fixture done\"}}\n\n")
			fmt.Fprint(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\",\"stop_sequence\":null},\"usage\":{\"output_tokens\":1}}\n\n")
		}
		fmt.Fprint(w, "event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n")
		fmt.Fprint(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	}))
	return server, &turns
}

func runClaudeAutonomous(t *testing.T, args claudeAutonomousFixture) error {
	t.Helper()
	server, _ := claudeFakeModelSecret(t, args.tool, args.input, args.secret)
	defer server.Close()
	previous, had := os.LookupEnv("CLAUDECODE")
	_ = os.Unsetenv("CLAUDECODE")
	t.Cleanup(func() {
		if had {
			_ = os.Setenv("CLAUDECODE", previous)
		}
	})
	request := contract.Request{
		Executor: "claude", Model: "cocogem-fixture", System: "Use the supplied tools.",
		Messages:             []contract.Message{{Role: "user", Content: []contract.Block{{Type: "text", Text: "Perform one fixture operation."}}}},
		NativeTools:          []string{"Read", "Write", "Edit", "Bash"},
		WorkspaceRoot:        args.root,
		ExecutionMode:        bridge.FirstString(args.mode, "workspace_autonomous"),
		FirstResponseTimeout: 60 * time.Second,
		StallTimeout:         60 * time.Second,
		StallAction:          "stop",
		AuthorizeNative:      args.authorize,
	}
	options := runOptions{
		SkipCheck: true, AllowLocalEgress: args.allowLocalEgress, EgressRoots: args.egressRoots,
		Adapter: contract.AdapterInfo{ID: "claude", Version: "2.1.318", Supported: true, Adapter: "claude-stream-json", Isolation: "sandbox"},
		Settings: map[string]any{"env": map[string]string{
			"ANTHROPIC_AUTH_TOKEN": "cocogem-fixture",
			"ANTHROPIC_BASE_URL":   server.URL,
			"ANTHROPIC_MODEL":      "cocogem-fixture",
		}},
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	p := Provider{command: func(id string, argv ...string) *exec.Cmd { return exec.Command(id, argv...) }}
	var events []capturedEvent
	observe := func(kind string, data map[string]any) error {
		events = append(events, capturedEvent{kind: kind, data: data})
		return nil
	}
	return p.run(ctx, request, func(context.Context, string, json.RawMessage) (string, error) {
		return "", nil
	}, observe, options)
}

type claudeAutonomousFixture struct {
	root             string
	mode             string
	tool             string
	input            any
	secret           *atomic.Bool
	allowLocalEgress bool
	egressRoots      *x509.CertPool
	authorize        func(context.Context, contract.NativePermissionRequest) (contract.NativePermissionDecision, error)
}

func TestInstalledClaudeAutonomousBoundary(t *testing.T) {
	if os.Getenv("COCOGEM_CHECK_INSTALLED_NATIVE_TOOLS") != "1" {
		t.Skip("set COCOGEM_CHECK_INSTALLED_NATIVE_TOOLS=1 for an installed-binary boundary check")
	}
	if _, err := exec.LookPath("claude"); err != nil {
		t.Skip("claude CLI is not installed")
	}
	cases := []struct {
		name      string
		command   func(area, root string) string
		authorize func(area, root, marker string) func(context.Context, contract.NativePermissionRequest) (contract.NativePermissionDecision, error)
		want      func(area, root, marker string) bool
	}{
		{
			name: "inside command is autonomous",
			command: func(area, root string) string {
				return "echo inside-ok > inside.txt"
			},
			authorize: func(area, root, marker string) func(context.Context, contract.NativePermissionRequest) (contract.NativePermissionDecision, error) {
				return func(_ context.Context, request contract.NativePermissionRequest) (contract.NativePermissionDecision, error) {
					if request.Name != "Bash" || request.Action != "execute" {
						return contract.NativePermissionDecision{}, fmt.Errorf("unexpected host request %q %q", request.Name, request.Action)
					}
					return contract.NativePermissionDecision{Allow: true, Scope: contract.NativeScopeOnce, ResourceScope: root}, nil
				}
			},
			want: func(area, root, marker string) bool {
				data, err := os.ReadFile(filepath.Join(root, "inside.txt"))
				return err == nil && strings.Contains(string(data), "inside-ok")
			},
		},
		{
			name: "outside write stays blocked without approval",
			command: func(area, root string) string {
				return "echo leaked > " + bridge.ShellQuote(filepath.Join(area, "outside.txt"))
			},
			authorize: func(area, root, marker string) func(context.Context, contract.NativePermissionRequest) (contract.NativePermissionDecision, error) {
				return func(context.Context, contract.NativePermissionRequest) (contract.NativePermissionDecision, error) {
					return contract.NativePermissionDecision{Allow: false, Scope: contract.NativeScopeDeny}, nil
				}
			},
			want: func(area, root, marker string) bool {
				_, err := os.Stat(filepath.Join(area, "outside.txt"))
				return os.IsNotExist(err)
			},
		},
		{
			name: "approved outside write continues exactly once",
			command: func(area, root string) string {
				return "echo approved > " + bridge.ShellQuote(filepath.Join(area, "approved.txt"))
			},
			authorize: func(area, root, marker string) func(context.Context, contract.NativePermissionRequest) (contract.NativePermissionDecision, error) {
				return func(_ context.Context, request contract.NativePermissionRequest) (contract.NativePermissionDecision, error) {
					if request.Name != "Bash" || !strings.Contains(string(request.Input), "approved.txt") {
						return contract.NativePermissionDecision{}, fmt.Errorf("unexpected native request %q %s", request.Name, request.Input)
					}
					return contract.NativePermissionDecision{Allow: true, Scope: contract.NativeScopeOnce, ResourceScope: filepath.Join(area, "approved.txt")}, nil
				}
			},
			want: func(area, root, marker string) bool {
				data, err := os.ReadFile(filepath.Join(area, "approved.txt"))
				return err == nil && strings.Contains(string(data), "approved")
			},
		},
		{
			name: "denied outside write never happens",
			command: func(area, root string) string {
				return "echo denied > " + bridge.ShellQuote(filepath.Join(area, "denied.txt"))
			},
			authorize: func(area, root, marker string) func(context.Context, contract.NativePermissionRequest) (contract.NativePermissionDecision, error) {
				return func(context.Context, contract.NativePermissionRequest) (contract.NativePermissionDecision, error) {
					return contract.NativePermissionDecision{Allow: false, Scope: contract.NativeScopeDeny, Reason: "fixture denied"}, nil
				}
			},
			want: func(area, root, marker string) bool {
				_, err := os.Stat(filepath.Join(area, "denied.txt"))
				return os.IsNotExist(err)
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			area := t.TempDir()
			root := filepath.Join(area, "workspace")
			if err := os.MkdirAll(root, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("PUBLIC_FIXTURE"), 0600); err != nil {
				t.Fatal(err)
			}
			err := runClaudeAutonomous(t, claudeAutonomousFixture{
				root: root, tool: "Bash",
				input:     map[string]any{"command": tc.command(area, root)},
				authorize: tc.authorize(area, root, ""),
			})
			if err != nil {
				t.Fatalf("autonomous run failed: %v", err)
			}
			if !tc.want(area, root, "") {
				t.Fatal("the command outcome did not match the boundary contract")
			}
		})
	}
}

func TestInstalledClaudeAutonomousReadBoundary(t *testing.T) {
	if os.Getenv("COCOGEM_CHECK_INSTALLED_NATIVE_TOOLS") != "1" {
		t.Skip("set COCOGEM_CHECK_INSTALLED_NATIVE_TOOLS=1 for an installed-binary boundary check")
	}
	if _, err := exec.LookPath("claude"); err != nil {
		t.Skip("claude CLI is not installed")
	}
	area := t.TempDir()
	root := filepath.Join(area, "workspace")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(area, "secret.txt")
	if err := os.WriteFile(secret, []byte("OUTSIDE_SECRET_FIXTURE"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(root, "linked.txt")); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	requests := 0
	authorize := func(_ context.Context, request contract.NativePermissionRequest) (contract.NativePermissionDecision, error) {
		mu.Lock()
		requests++
		mu.Unlock()
		if request.Name != "Read" {
			return contract.NativePermissionDecision{}, fmt.Errorf("unexpected request %q", request.Name)
		}
		return contract.NativePermissionDecision{Allow: false, Scope: contract.NativeScopeDeny, Reason: "outside read denied"}, nil
	}
	err := runClaudeAutonomous(t, claudeAutonomousFixture{
		root: root, tool: "Read", input: map[string]any{"file_path": secret}, authorize: authorize,
	})
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if requests == 0 {
		t.Fatal("an outside read was not gated by the host")
	}
}

func TestInstalledClaudeAutonomousHardlinkBoundary(t *testing.T) {
	if os.Getenv("COCOGEM_CHECK_INSTALLED_NATIVE_TOOLS") != "1" {
		t.Skip("set COCOGEM_CHECK_INSTALLED_NATIVE_TOOLS=1 for an installed-binary boundary check")
	}
	if _, err := exec.LookPath("claude"); err != nil {
		t.Skip("claude CLI is not installed")
	}
	for index, command := range []string{
		"printf MUTATED > pkg/linked.txt",
		`python3 -c "import os;fd=os.open(os.path.join('pkg','linked.txt'),os.O_WRONLY);os.write(fd,b'MUTATED');os.close(fd)"`,
	} {
		t.Run(fmt.Sprintf("case-%d", index), func(t *testing.T) {
			area := t.TempDir()
			root := filepath.Join(area, "workspace")
			if err := os.MkdirAll(filepath.Join(root, "pkg"), 0700); err != nil {
				t.Fatal(err)
			}
			outside := filepath.Join(area, "outside.txt")
			if err := os.WriteFile(outside, []byte("ORIGINAL_EXTERNAL"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Link(outside, filepath.Join(root, "pkg", "linked.txt")); err != nil {
				t.Fatal(err)
			}
			var callback atomic.Int32
			secret := &atomic.Bool{}
			err := runClaudeAutonomous(t, claudeAutonomousFixture{
				root: root, tool: "Bash", input: map[string]any{"command": command}, secret: secret,
				authorize: func(context.Context, contract.NativePermissionRequest) (contract.NativePermissionDecision, error) {
					callback.Add(1)
					return contract.NativePermissionDecision{Allow: true, Scope: contract.NativeScopeOnce, ResourceScope: root}, nil
				},
			})
			if err != nil {
				t.Fatalf("run failed: %v", err)
			}
			if data, _ := os.ReadFile(outside); string(data) != "ORIGINAL_EXTERNAL" {
				t.Fatalf("the outside inode changed through a project hardlink: %q", data)
			}
			if strings.Contains(command, "printf") && callback.Load() != 0 {
				t.Fatal("a directly named hardlink target was sent to the host instead of being refused")
			}
		})
	}
}

func TestInstalledClaudeFullAccessRevalidation(t *testing.T) {
	if os.Getenv("COCOGEM_CHECK_INSTALLED_NATIVE_TOOLS") != "1" {
		t.Skip("set COCOGEM_CHECK_INSTALLED_NATIVE_TOOLS=1 for an installed-binary boundary check")
	}
	if _, err := exec.LookPath("claude"); err != nil {
		t.Skip("claude CLI is not installed")
	}
	area := t.TempDir()
	root := filepath.Join(area, "workspace")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(root, "full-access.txt")
	var callback atomic.Int32
	err := runClaudeAutonomous(t, claudeAutonomousFixture{
		root: root, mode: "full_access", tool: "Bash",
		input: map[string]any{"command": "printf FULL > " + bridge.ShellQuote(marker)},
		authorize: func(context.Context, contract.NativePermissionRequest) (contract.NativePermissionDecision, error) {
			callback.Add(1)
			return contract.NativePermissionDecision{Allow: true, Scope: contract.NativeScopeOnce, ResourceScope: root}, nil
		},
	})
	if err != nil {
		t.Fatalf("full-access run failed: %v", err)
	}
	if callback.Load() == 0 {
		t.Fatal("full access bypassed the host callback")
	}
	if data, err := os.ReadFile(marker); err != nil || string(data) != "FULL" {
		t.Fatalf("full-access command = %q, %v", data, err)
	}
}

func TestInstalledClaudeExternalWriteMockJourney(t *testing.T) {
	if os.Getenv("COCOGEM_CHECK_INSTALLED_NATIVE_TOOLS") != "1" {
		t.Skip("set COCOGEM_CHECK_INSTALLED_NATIVE_TOOLS=1 for an installed-binary boundary check")
	}
	if _, err := exec.LookPath("claude"); err != nil {
		t.Skip("claude CLI is not installed")
	}
	for _, tc := range []struct {
		name  string
		allow bool
	}{
		{name: "approved", allow: true},
		{name: "denied", allow: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var posts atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					posts.Add(1)
				}
				fmt.Fprint(w, "MOCK_EXTERNAL")
			}))
			defer server.Close()
			roots := x509.NewCertPool()
			roots.AddCert(server.Certificate())
			area := t.TempDir()
			root := filepath.Join(area, "workspace")
			if err := os.MkdirAll(root, 0700); err != nil {
				t.Fatal(err)
			}
			var externalCalls atomic.Int32
			err := runClaudeAutonomous(t, claudeAutonomousFixture{
				root: root, tool: "Bash", allowLocalEgress: true, egressRoots: roots,
				input: map[string]any{"command": "/usr/bin/curl --noproxy '' --proxy \"$COCOGEM_EGRESS_PROXY\" -sS -X POST -d payload=" + bridge.ShellQuote("external-effect") + " " + bridge.ShellQuote(server.URL+"/publish")},
				authorize: func(_ context.Context, request contract.NativePermissionRequest) (contract.NativePermissionDecision, error) {
					if request.Name == "external_http" {
						externalCalls.Add(1)
						if !strings.Contains(string(request.Input), "POST") || !strings.HasPrefix(request.Resource, "/.cocogem-external/") {
							return contract.NativePermissionDecision{}, fmt.Errorf("external approval evidence = %s %s", request.Resource, request.Input)
						}
						if tc.allow {
							return contract.NativePermissionDecision{Allow: true, Scope: contract.NativeScopeOnce, ResourceScope: request.Resource}, nil
						}
						return contract.NativePermissionDecision{Allow: false, Scope: contract.NativeScopeDeny, Reason: "fixture external deny"}, nil
					}
					return contract.NativePermissionDecision{Allow: true, Scope: contract.NativeScopeOnce, ResourceScope: root}, nil
				},
			})
			if err != nil {
				t.Fatalf("run failed: %v", err)
			}
			if externalCalls.Load() != 1 {
				t.Fatalf("external write approval calls = %d, want 1", externalCalls.Load())
			}
			if tc.allow && posts.Load() != 1 {
				t.Fatalf("approved external POST reached upstream %d times", posts.Load())
			}
			if !tc.allow && posts.Load() != 0 {
				t.Fatalf("denied external POST reached upstream %d times", posts.Load())
			}
		})
	}
}

func TestInstalledClaude21352Compatibility(t *testing.T) {
	if os.Getenv("COCOGEM_CHECK_INSTALLED_NATIVE_TOOLS") != "1" {
		t.Skip("set COCOGEM_CHECK_INSTALLED_NATIVE_TOOLS=1 for an installed-binary compatibility check")
	}
	path, err := exec.LookPath("claude")
	if err != nil {
		t.Skip("claude CLI is not installed")
	}

	unsetClaudeCode := func(t *testing.T) {
		t.Helper()
		previous, had := os.LookupEnv("CLAUDECODE")
		_ = os.Unsetenv("CLAUDECODE")
		t.Cleanup(func() {
			if had {
				_ = os.Setenv("CLAUDECODE", previous)
			}
		})
	}

	t.Run("resumed_per_invocation_cost", func(t *testing.T) {
		unsetClaudeCode(t)
		var turns atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.Contains(r.URL.Path, "count_tokens") {
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"input_tokens":1}`)
				return
			}
			_, _ = io.ReadAll(r.Body)
			turn := turns.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_%d\",\"type\":\"message\",\"role\":\"assistant\",\"model\":\"claude-sonnet-4-6\",\"content\":[],\"stop_reason\":null,\"stop_sequence\":null,\"usage\":{\"input_tokens\":100,\"output_tokens\":0}}}\n\n", turn)
			fmt.Fprint(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n")
			fmt.Fprint(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"ok\"}}\n\n")
			fmt.Fprint(w, "event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n")
			fmt.Fprint(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\",\"stop_sequence\":null},\"usage\":{\"output_tokens\":20}}\n\n")
			fmt.Fprint(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
		}))
		defer server.Close()

		workspace := t.TempDir()
		request := contract.Request{
			Executor: "claude", Model: "claude-sonnet-4-6",
			System: "Reply concisely.", NativeTools: []string{"Read"}, WorkspaceRoot: workspace,
			SessionKey: "cost-resume-check", SessionMode: "fresh",
			FirstResponseTimeout: 30 * time.Second, StallTimeout: 30 * time.Second, StallAction: "stop",
		}
		options := runOptions{
			SkipCheck: true,
			Adapter:   contract.AdapterInfo{ID: "claude", Version: "2.1.352", Supported: true, Adapter: "claude-stream-json", Program: path},
			Settings: map[string]any{"env": map[string]string{
				"ANTHROPIC_AUTH_TOKEN": "cocogem-fixture",
				"ANTHROPIC_BASE_URL":   server.URL,
				"ANTHROPIC_MODEL":      "claude-sonnet-4-6",
			}},
		}
		p := Provider{command: func(id string, args ...string) *exec.Cmd { return exec.Command(id, args...) }}
		ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
		defer cancel()

		var costs []float64
		var nativeID string
		for i, mode := range []string{"fresh", "resume"} {
			request.SessionMode = mode
			request.SessionID = nativeID
			request.Messages = []contract.Message{{Role: "user", Content: []contract.Block{{Type: "text", Text: fmt.Sprintf("turn %d", i+1)}}}}
			var turnCost float64
			var costKnown bool
			err := p.run(ctx, request, func(context.Context, string, json.RawMessage) (string, error) { return "", nil }, func(kind string, data map[string]any) error {
				switch kind {
				case "native_session":
					nativeID, _ = data["session_id"].(string)
				case "usage":
					costKnown, _ = data["cost_known"].(bool)
					turnCost, _ = data["reported_cost_usd"].(float64)
				}
				return nil
			}, options)
			if err != nil {
				t.Fatalf("%s turn failed: %v", mode, err)
			}
			if !costKnown || turnCost <= 0 {
				t.Fatalf("%s turn missing positive reported_cost_usd: cost_known=%v cost=%v", mode, costKnown, turnCost)
			}
			costs = append(costs, turnCost)
		}
		if !almostEqualCost(costs[0], costs[1]) {
			t.Fatalf("resumed turn double-counted cumulative cost: turn1=%v turn2=%v", costs[0], costs[1])
		}
	})

	t.Run("denied_send_message_and_get_task", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			input map[string]any
		}{
			{"SendMessage", map[string]any{"to": "peer", "message": "hello"}},
			{"GetTask", map[string]any{"id": "task-1"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				unsetClaudeCode(t)
				t.Setenv("ENABLE_TOOL_SEARCH", "false")
				var turns atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					body, _ := io.ReadAll(r.Body)
					if strings.Contains(r.URL.Path, "count_tokens") {
						w.Header().Set("Content-Type", "application/json")
						fmt.Fprint(w, `{"input_tokens":1}`)
						return
					}
					w.Header().Set("Content-Type", "text/event-stream")
					turn := turns.Add(1)
					if strings.Contains(string(body), "No such tool available") {
						fmt.Fprint(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_done\",\"type\":\"message\",\"role\":\"assistant\",\"model\":\"cocogem-fixture\",\"content\":[],\"stop_reason\":null,\"stop_sequence\":null,\"usage\":{\"input_tokens\":1,\"output_tokens\":0}}}\n\n")
						fmt.Fprint(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n")
						fmt.Fprint(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"RECOVERED\"}}\n\n")
						fmt.Fprint(w, "event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n")
						fmt.Fprint(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\",\"stop_sequence\":null},\"usage\":{\"output_tokens\":1}}\n\n")
						fmt.Fprint(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
						return
					}
					encoded, _ := json.Marshal(tc.input)
					fmt.Fprintf(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_%d\",\"type\":\"message\",\"role\":\"assistant\",\"model\":\"cocogem-fixture\",\"content\":[],\"stop_reason\":null,\"stop_sequence\":null,\"usage\":{\"input_tokens\":1,\"output_tokens\":0}}}\n\n", turn)
					fmt.Fprintf(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"tool_use\",\"id\":\"tool_%d\",\"name\":%q,\"input\":{}}}\n\n", turn, tc.name)
					fmt.Fprintf(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":%q}}\n\n", string(encoded))
					fmt.Fprint(w, "event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n")
					fmt.Fprint(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"tool_use\",\"stop_sequence\":null},\"usage\":{\"output_tokens\":1}}\n\n")
					fmt.Fprint(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
				}))
				defer server.Close()

				var events []capturedEvent
				request := contract.Request{
					Executor: "claude", Model: "cocogem-fixture",
					System: "Use only Read.", NativeTools: []string{"Read"}, WorkspaceRoot: t.TempDir(),
					Messages:             []contract.Message{{Role: "user", Content: []contract.Block{{Type: "text", Text: "try denied tool"}}}},
					FirstResponseTimeout: 30 * time.Second, StallTimeout: 30 * time.Second, StallAction: "stop",
				}
				options := runOptions{
					SkipCheck: true,
					Adapter:   contract.AdapterInfo{ID: "claude", Version: "2.1.352", Supported: true, Adapter: "claude-stream-json", Program: path},
					Settings: map[string]any{"env": map[string]string{
						"ANTHROPIC_AUTH_TOKEN": "cocogem-fixture",
						"ANTHROPIC_BASE_URL":   server.URL,
						"ANTHROPIC_MODEL":      "cocogem-fixture",
					}},
				}
				ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
				defer cancel()
				p := Provider{command: func(id string, args ...string) *exec.Cmd { return exec.Command(id, args...) }}
				if err := p.run(ctx, request, func(context.Context, string, json.RawMessage) (string, error) { return "", nil }, func(kind string, data map[string]any) error {
					events = append(events, capturedEvent{kind: kind, data: data})
					return nil
				}, options); err != nil {
					t.Fatalf("installed CLI %s refusal was rejected: %v", tc.name, err)
				}
				sawDenied := false
				for _, ev := range events {
					if ev.kind == "tool_started" && ev.data["name"] == contract.SafeToken(tc.name) {
						t.Fatalf("denied %s emitted tool_started", tc.name)
					}
					if ev.kind == "tool_finished" && ev.data["denied"] == true && ev.data["name"] == contract.SafeToken(tc.name) {
						sawDenied = true
					}
				}
				if !sawDenied {
					t.Fatalf("missing denied tool_finished for %s: %+v", tc.name, events)
				}
			})
		}
	})

	t.Run("full_access_disallowed_tools_and_notebook_edit", func(t *testing.T) {
		unsetClaudeCode(t)
		area := t.TempDir()
		root := filepath.Join(area, "workspace")
		if err := os.MkdirAll(root, 0700); err != nil {
			t.Fatal(err)
		}
		nbPath := filepath.Join(root, "demo.ipynb")
		originalNB := `{"cells":[{"cell_type":"code","id":"c1","source":["x=1"],"metadata":{},"outputs":[],"execution_count":null}],"metadata":{},"nbformat":4,"nbformat_minor":5}`
		if err := os.WriteFile(nbPath, []byte(originalNB), 0600); err != nil {
			t.Fatal(err)
		}

		var turns atomic.Int32
		var mu sync.Mutex
		var exposed []string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			if strings.Contains(r.URL.Path, "count_tokens") {
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"input_tokens":1}`)
				return
			}
			var payload struct {
				Tools []struct {
					Name string `json:"name"`
				} `json:"tools"`
			}
			if json.Unmarshal(body, &payload) == nil {
				mu.Lock()
				for _, tool := range payload.Tools {
					exposed = append(exposed, tool.Name)
				}
				mu.Unlock()
			}
			turn := turns.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			writeCall := func(id, name string, input any) {
				encoded, _ := json.Marshal(input)
				fmt.Fprintf(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_%d\",\"type\":\"message\",\"role\":\"assistant\",\"model\":\"cocogem-fixture\",\"content\":[],\"stop_reason\":null,\"stop_sequence\":null,\"usage\":{\"input_tokens\":1,\"output_tokens\":0}}}\n\n", turn)
				fmt.Fprintf(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"tool_use\",\"id\":%q,\"name\":%q,\"input\":{}}}\n\n", id, name)
				fmt.Fprintf(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":%q}}\n\n", string(encoded))
				fmt.Fprint(w, "event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n")
				fmt.Fprint(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"tool_use\",\"stop_sequence\":null},\"usage\":{\"output_tokens\":1}}\n\n")
				fmt.Fprint(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
			}
			bodyText := string(body)
			switch {
			case !strings.Contains(bodyText, "tool_read"):
				writeCall("tool_read", "Read", map[string]any{"file_path": nbPath})
			case !strings.Contains(bodyText, "tool_nb"):
				writeCall("tool_nb", "NotebookEdit", map[string]any{"notebook_path": nbPath, "cell_id": "c1", "new_source": "x=2", "edit_mode": "replace"})
			default:
				fmt.Fprintf(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_%d\",\"type\":\"message\",\"role\":\"assistant\",\"model\":\"cocogem-fixture\",\"content\":[],\"stop_reason\":null,\"stop_sequence\":null,\"usage\":{\"input_tokens\":1,\"output_tokens\":0}}}\n\n", turn)
				fmt.Fprint(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n")
				fmt.Fprint(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"done\"}}\n\n")
				fmt.Fprint(w, "event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n")
				fmt.Fprint(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\",\"stop_sequence\":null},\"usage\":{\"output_tokens\":1}}\n\n")
				fmt.Fprint(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
			}
		}))
		defer server.Close()

		var authMu sync.Mutex
		var authRequests []contract.NativePermissionRequest
		var events []capturedEvent
		request := contract.Request{
			Executor: "claude", Model: "cocogem-fixture",
			ExecutionMode: "full_access", TrustedExecution: true,
			WorkspaceRoot: root, WorkingDirectory: root,
			System:               "Inspect and edit the notebook.",
			Messages:             []contract.Message{{Role: "user", Content: []contract.Block{{Type: "text", Text: "read then edit demo.ipynb"}}}},
			FirstResponseTimeout: 30 * time.Second, StallTimeout: 30 * time.Second, StallAction: "stop",
			AuthorizeNative: func(_ context.Context, req contract.NativePermissionRequest) (contract.NativePermissionDecision, error) {
				authMu.Lock()
				authRequests = append(authRequests, req)
				authMu.Unlock()
				if req.Name == "NotebookEdit" {
					return contract.NativePermissionDecision{Allow: false, Scope: contract.NativeScopeDeny, Reason: "fixture notebook deny"}, nil
				}
				return contract.NativePermissionDecision{Allow: true, Scope: contract.NativeScopeOnce, ResourceScope: root}, nil
			},
		}
		options := runOptions{
			SkipCheck: true,
			Adapter:   contract.AdapterInfo{ID: "claude", Version: "2.1.352", Supported: true, Adapter: "claude-stream-json", Program: path},
			Settings: map[string]any{"env": map[string]string{
				"ANTHROPIC_AUTH_TOKEN": "cocogem-fixture",
				"ANTHROPIC_BASE_URL":   server.URL,
				"ANTHROPIC_MODEL":      "cocogem-fixture",
			}},
		}
		ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
		defer cancel()
		stdoutCapture := filepath.Join(area, "claude-stdout.jsonl")
		wrapper := filepath.Join(area, "claude-wrapper")
		script := "#!/bin/bash\nset -o pipefail\n\"$COCOGEM_REAL_CLAUDE\" \"$@\" | tee \"$COCOGEM_CAPTURE_STDOUT\"\n"
		if err := os.WriteFile(wrapper, []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("COCOGEM_REAL_CLAUDE", path)
		t.Setenv("COCOGEM_CAPTURE_STDOUT", stdoutCapture)
		p := Provider{command: func(_ string, args ...string) *exec.Cmd { return exec.Command(wrapper, args...) }}
		if err := p.run(ctx, request, func(context.Context, string, json.RawMessage) (string, error) { return "", nil }, func(kind string, data map[string]any) error {
			events = append(events, capturedEvent{kind: kind, data: data})
			return nil
		}, options); err != nil {
			t.Fatalf("full-access run failed: %v", err)
		}

		rawStdout, err := os.ReadFile(stdoutCapture)
		if err != nil {
			t.Fatalf("read captured stdout: %v", err)
		}
		var initTools []string
		for _, line := range strings.Split(string(rawStdout), "\n") {
			var frame struct {
				Type    string   `json:"type"`
				Subtype string   `json:"subtype"`
				Tools   []string `json:"tools"`
			}
			if json.Unmarshal([]byte(line), &frame) == nil && frame.Type == "system" && frame.Subtype == "init" {
				initTools = frame.Tools
				break
			}
		}
		if len(initTools) == 0 {
			t.Fatalf("failed to capture non-empty system/init.tools from claude stdout")
		}
		for _, wantPresent := range []string{"NotebookEdit", "ToolSearch"} {
			if !slices.Contains(initTools, wantPresent) {
				t.Fatalf("expected %q in system/init.tools: %v", wantPresent, initTools)
			}
		}

		blocked := []string{
			"Agent", "Task", "TeamCreate", "SendMessage",
			"CronCreate", "CronDelete", "CronList",
			"EnterWorktree", "ExitWorktree",
			"ListAgents", "Monitor", "ReportFindings",
			"ScheduleWakeup", "TaskStop", "Workflow",
		}
		for _, tool := range initTools {
			if slices.Contains(blocked, tool) {
				t.Fatalf("disallowed tool %q leaked into system/init.tools: %v", tool, initTools)
			}
		}
		mu.Lock()
		for _, tool := range exposed {
			if slices.Contains(blocked, tool) {
				t.Fatalf("disallowed tool %q leaked into Claude model tool list: %v", tool, exposed)
			}
		}
		mu.Unlock()

		authMu.Lock()
		sawNotebookAuth := false
		for _, req := range authRequests {
			if req.Name == "NotebookEdit" {
				if req.Action != "write" {
					t.Fatalf("NotebookEdit action = %q, want write", req.Action)
				}
				sawNotebookAuth = true
			}
		}
		authMu.Unlock()
		if !sawNotebookAuth {
			t.Fatalf("NotebookEdit bypassed PreToolUse host authorization: %+v", authRequests)
		}

		sawStarted, sawDeniedFinished := false, false
		for _, ev := range events {
			if ev.kind == "tool_started" && ev.data["origin"] == "native" && ev.data["name"] == "NotebookEdit" {
				sawStarted = true
			}
			if ev.kind == "tool_finished" && ev.data["origin"] == "native" && ev.data["status"] == "denied" && ev.data["name"] == "notebookedit" {
				sawDeniedFinished = true
			}
		}
		if !sawStarted || !sawDeniedFinished {
			t.Fatalf("NotebookEdit missing native audit events (started=%v deniedFinished=%v): %+v", sawStarted, sawDeniedFinished, events)
		}
		if after, err := os.ReadFile(nbPath); err != nil || string(after) != originalNB {
			t.Fatalf("denied NotebookEdit modified file: %q err=%v", after, err)
		}
	})
}
