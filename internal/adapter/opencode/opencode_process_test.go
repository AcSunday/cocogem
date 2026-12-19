package opencode

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/AcSunday/cocogem/internal/adapter/bridge"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/proc"
	"github.com/AcSunday/cocogem/internal/security/sandbox"
)

func TestOpenCodeMCPReadiness(t *testing.T) {
	for _, test := range []struct {
		name, body string
		kind       contract.FailureKind
	}{
		{"connected", `{"data":[{"name":"cocogem","status":{"status":"connected"}}]}`, ""},
		{"foreign server", `{"data":[{"name":"other","status":{"status":"connected"}}]}`, contract.FailureProtocol},
		{"failed connection", `{"data":[{"name":"cocogem","status":{"status":"failed"}}]}`, contract.FailureToolUnavailable},
		{"malformed", `invalid`, contract.FailureProtocol},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				user, password, ok := r.BasicAuth()
				if !ok || user != "opencode" || password != "synthetic" || r.URL.Query().Get("location[directory]") != "/public fixture" {
					t.Error("private server discovery lost its scope or authentication")
				}
				fmt.Fprint(w, test.body)
			}))
			defer server.Close()
			err := waitOpenCodeMCP(t.Context(), server.Client(), server.URL, "/public fixture", "synthetic")
			if contract.FailureKindOf(err) != test.kind || test.kind == "" && err != nil {
				t.Fatalf("err=%v want=%v", err, test.kind)
			}
		})
	}
}

func TestOpenCodeMCPReadinessCancellation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `{"data":[]}`) }))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	err := waitOpenCodeMCP(ctx, server.Client(), server.URL, "/public", "synthetic")
	if contract.FailureKindOf(err) != contract.FailureToolUnavailable {
		t.Fatal(err)
	}
}

func TestOpenCodeModelReadinessWaitsForAsyncCatalog(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, password, ok := r.BasicAuth()
		if !ok || user != "opencode" || password != "synthetic" || r.URL.Query().Get("location[directory]") != "/public fixture" {
			t.Error("private server model readiness lost its scope or authentication")
		}
		calls++
		if calls < 3 {
			fmt.Fprint(w, `{"data":[{"providerID":"opencode","id":"big-pickle"}]}`)
			return
		}
		fmt.Fprint(w, `{"data":[{"providerID":"opencode","id":"big-pickle"},{"providerID":"custom","id":"model-v2"}]}`)
	}))
	defer server.Close()
	if err := waitOpenCodeModel(t.Context(), server.Client(), server.URL, "/public fixture", "synthetic", "custom/model-v2#high"); err != nil {
		t.Fatalf("waitOpenCodeModel failed: %v", err)
	}
	if calls < 3 {
		t.Fatalf("expected polling until model appears, got %d calls", calls)
	}
}

func TestOpenCodeModelReadinessTimesOut(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"data":[]}`)
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Millisecond)
	defer cancel()
	err := waitOpenCodeModel(ctx, server.Client(), server.URL, "/public", "synthetic", "custom/missing")
	if contract.FailureKindOf(err) != contract.FailureModelUnavailable {
		t.Fatalf("err=%v want=%v", err, contract.FailureModelUnavailable)
	}
}

func TestWaitOpenCodeCatalogReadyStopsOnModelUpdated(t *testing.T) {
	triggered := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/event":
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			fmt.Fprint(w, "data: {\"type\":\"server.connected\"}\n\n")
			if flusher != nil {
				flusher.Flush()
			}
			select {
			case <-triggered:
			case <-r.Context().Done():
				return
			}
			fmt.Fprint(w, "data: {\"type\":\"provider.updated\"}\n\ndata: {\"type\":\"model.updated\"}\n\n")
			if flusher != nil {
				flusher.Flush()
			}
		case "/api/model/default":
			select {
			case triggered <- struct{}{}:
			default:
			}
			fmt.Fprint(w, `{"data":null}`)
		}
	}))
	defer server.Close()
	start := time.Now()
	waitOpenCodeCatalogReady(t.Context(), server.Client(), server.URL, "?location[directory]=%2Ftmp", "synthetic", "model.default", "")
	if time.Since(start) > 2*time.Second {
		t.Fatalf("waitOpenCodeCatalogReady took too long: %v", time.Since(start))
	}
}

func TestStreamOpenCodeSandboxEnvArgsAndPluginLocation(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("sandbox-exec launcher path is darwin-specific")
	}
	t.Setenv("COCOGEM_DEBUG_NATIVE", "1")
	workDir := filepath.Join(t.TempDir(), "real-ws")
	if err := os.MkdirAll(workDir, 0700); err != nil {
		t.Fatal(err)
	}
	symlinkWorkDir := filepath.Join(t.TempDir(), "link-ws")
	if err := os.Symlink(workDir, symlinkWorkDir); err != nil {
		t.Fatal(err)
	}
	resolvedWorkDir, err := filepath.EvalSymlinks(symlinkWorkDir)
	if err != nil {
		t.Fatal(err)
	}
	tokenFile := filepath.Join(t.TempDir(), "plugin-token")
	if err := os.WriteFile(tokenFile, []byte("secret-plugin-tok"), 0600); err != nil {
		t.Fatal(err)
	}
	envOut := filepath.Join(t.TempDir(), "captured-env.txt")

	var mu sync.Mutex
	var pluginLocation string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/mcp":
			fmt.Fprint(w, `{"data":[{"name":"cocogem","status":{"status":"connected"}}]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/model":
			fmt.Fprint(w, `{"data":[{"providerID":"fixture","id":"model"}]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/plugin":
			mu.Lock()
			pluginLocation = r.URL.Query().Get("location[directory]")
			mu.Unlock()
			fmt.Fprint(w, `{"data":[{"id":"cocogem-native-gate","state":{"status":"active"}}]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/session":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"id": openCodeSession}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/event":
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"type\":\"server.connected\",\"data\":{}}\n\n"+openCodeStart()+openCodeEnd("stop"))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/"+openCodeSession+"/prompt":
			fmt.Fprint(w, `{}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	sb, err := sandbox.NewNative(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	gate, err := bridge.New(t.Context(), nil, func(context.Context, string, json.RawMessage) (string, error) { return "", nil }, discardObserve)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Close()
	gate.SetSandbox(sb)
	gate.SetCWD(symlinkWorkDir)
	gate.SetPluginTokenFile(tokenFile)

	var capturedName string
	var capturedArgs []string
	d := Driver{
		Command: func(name string, args ...string) *exec.Cmd {
			capturedName = name
			capturedArgs = append([]string{}, args...)
			return exec.Command("sh", "-c", fmt.Sprintf(`env > %q; printf '{"url":"%s"}\n'; exec cat >/dev/null`, envOut, server.URL))
		},
	}
	cmd := exec.Command("opencode", "run", "--model", "fixture/model")
	cmd.Dir = symlinkWorkDir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	cmd.Stdin = strings.NewReader("hello")
	live := bridge.NewLiveness(t.Context(), func() {}, discardObserve, 0, 0, "")
	if err := d.streamOpenCode(t.Context(), cmd, gate, live); err != nil {
		t.Fatalf("streamOpenCode failed: %v", err)
	}
	if capturedName != "sandbox-exec" {
		t.Fatalf("launcher=%q want sandbox-exec", capturedName)
	}
	for _, wantArg := range []string{"--log-level", "debug", "--print-logs"} {
		if !slices.Contains(capturedArgs, wantArg) {
			t.Errorf("sandbox-exec args dropped %q: got %v", wantArg, capturedArgs)
		}
	}
	envRaw, err := os.ReadFile(envOut)
	if err != nil {
		t.Fatal(err)
	}
	wantRootEnv := "COCOGEM_PROJECT_ROOT=" + resolvedWorkDir
	if !strings.Contains(string(envRaw), wantRootEnv) {
		t.Errorf("sandboxed server env missing %q", wantRootEnv)
	}
	mu.Lock()
	gotLocation := pluginLocation
	mu.Unlock()
	if gotLocation != resolvedWorkDir {
		t.Errorf("/api/plugin location[directory]=%q want %q", gotLocation, resolvedWorkDir)
	}
}

func TestStreamOpenCodeDetectsEscapedSetsidChildHoldingStdoutOrStderr(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("unix setsid test")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 unavailable")
	}
	for _, pipe := range []string{"stdout", "stderr"} {
		t.Run("escaped_child_holds_"+pipe, func(t *testing.T) {
			workDir := t.TempDir()
			pidFile := filepath.Join(t.TempDir(), "opencode-"+pipe+".pid")
			t.Cleanup(func() {
				raw, err := os.ReadFile(pidFile)
				if err != nil {
					return
				}
				parts := strings.SplitN(strings.TrimSpace(string(raw)), "\n", 2)
				if len(parts) == 2 {
					if pid, convErr := strconv.Atoi(parts[0]); convErr == nil && pid > 1 {
						if cur, inspErr := proc.Inspect(pid); inspErr == nil && cur.Start == parts[1] {
							_ = syscall.Kill(pid, syscall.SIGKILL)
						}
					}
				}
			})

			stdoutOpt, stderrOpt := "subprocess.DEVNULL", "subprocess.DEVNULL"
			if pipe == "stdout" {
				stdoutOpt = "None"
			} else {
				stderrOpt = "None"
			}
			// Spawn an escaped setsid child holding ONLY the chosen pipe, wait
			// until it writes its identity, emit an invalid URL to trigger
			// cleanup teardown, and exit immediately so the child reparents.
			py := fmt.Sprintf(`import os, subprocess, sys, time
pid_file = sys.argv[1]
subprocess.Popen(
    ["python3", "-c", "import os, signal, subprocess, sys, time\nsignal.signal(signal.SIGTERM, signal.SIG_IGN)\np = os.getpid()\nstart = ' '.join(subprocess.check_output(['ps','-p',str(p),'-o','lstart='], env=dict(os.environ, LC_ALL='C')).decode().split())\nwith open(sys.argv[1]+'.tmp','w') as f: f.write(f'{p}\\n{start}\\n')\nos.replace(sys.argv[1]+'.tmp', sys.argv[1])\ntime.sleep(30)", pid_file],
    stdin=subprocess.DEVNULL,
    stdout=%s,
    stderr=%s,
    start_new_session=True,
)
deadline = time.time() + 5
while not os.path.exists(pid_file) and time.time() < deadline:
    time.sleep(0.01)
sys.stdout.write('{"url":"invalid"}\n')
sys.stdout.flush()
os._exit(0)
`, stdoutOpt, stderrOpt)

			gate, err := bridge.New(t.Context(), nil, func(context.Context, string, json.RawMessage) (string, error) { return "", nil }, discardObserve)
			if err != nil {
				t.Fatal(err)
			}
			defer gate.Close()
			gate.SetCWD(workDir)

			d := Driver{
				Command: func(string, ...string) *exec.Cmd {
					return exec.Command("python3", "-c", py, pidFile)
				},
			}
			cmd := exec.Command("opencode", "run", "--model", "fixture/model")
			cmd.Dir = workDir
			cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
			cmd.Stdin = strings.NewReader("hello")
			live := bridge.NewLiveness(t.Context(), func() {}, discardObserve, 0, 0, "")
			started := time.Now()
			err = d.streamOpenCode(t.Context(), cmd, gate, live)
			if elapsed := time.Since(started); elapsed > 8*time.Second {
				t.Fatalf("streamOpenCode hung on escaped %s-holding child: %s", pipe, elapsed)
			}
			raw, readErr := os.ReadFile(pidFile)
			if readErr != nil {
				t.Fatalf("escaped child pid file missing: %v", readErr)
			}
			parts := strings.SplitN(strings.TrimSpace(string(raw)), "\n", 2)
			childPID, _ := strconv.Atoi(parts[0])
			if cur, inspErr := proc.Inspect(childPID); inspErr == nil && cur.Start == parts[1] {
				if !strings.Contains(err.Error(), string(contract.FailureProcessUncertain)) || !contract.HasUntrackedProcessUncertainty(err) {
					t.Fatalf("surviving escaped OpenCode %s-holding child did not report UntrackedProcess FailureProcessUncertain: %v", pipe, err)
				}
			}
		})
	}
}
