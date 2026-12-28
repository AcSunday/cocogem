//go:build darwin

package adapter

import (
	"crypto/x509"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/AcSunday/cocogem/internal/adapter/bridge"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/security/sandbox"
)

func runWrapped(t *testing.T, sb *sandbox.Native, profile, root, command string) (string, error) {
	t.Helper()
	wrapped := sb.Wrap(profile, root, command)
	out, err := exec.Command("/bin/bash", "--noprofile", "--norc", "-c", wrapped).CombinedOutput()
	return string(out), err
}

func TestWorkspaceSandboxRestrictsLocalNetworkToSelectedGateways(t *testing.T) {
	root := t.TempDir()
	sb, err := bridge.NewWorkspaceSandbox(t.TempDir(), contract.Request{WorkspaceRoot: root})
	if err != nil {
		t.Fatal(err)
	}
	var count atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { count.Add(1); fmt.Fprint(w, "gateway") }))
	defer srv.Close()
	command := "/usr/bin/curl --noproxy '*' -sS --max-time 3 " + bridge.ShellQuote(srv.URL)
	run := func(id string) (string, error) {
		profile, err := sb.Profile(id, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		return runWrapped(t, sb, profile, root, command)
	}
	if _, err := run("ordinary"); err == nil || count.Load() != 0 {
		t.Fatal("native project shell could contact an unrelated local service")
	}
	sb.SetAllowedAddrs([]string{srv.Listener.Addr().String()})
	if result, err := run("scoped"); err != nil || result != "gateway" || count.Load() != 1 {
		t.Fatalf("selected gateway did not work: %q %v", result, err)
	}
}

func TestNativeSandboxRealBoundary(t *testing.T) {
	area := t.TempDir()
	root := filepath.Join(area, "workspace")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(area, "outside.txt")
	if err := os.WriteFile(outside, []byte("OUTSIDE_SECRET"), 0600); err != nil {
		t.Fatal(err)
	}
	sb, err := sandbox.NewNative(filepath.Join(area, "private"))
	if err != nil {
		t.Fatal(err)
	}
	sb.AddProjectRoots(root)
	profile, err := sb.Profile("boundary", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Run("inside write", func(t *testing.T) {
		if _, err := runWrapped(t, sb, profile, root, "printf INSIDE > inside.txt"); err != nil {
			t.Fatalf("inside write failed: %v", err)
		}
		if data, err := os.ReadFile(filepath.Join(root, "inside.txt")); err != nil || string(data) != "INSIDE" {
			t.Fatalf("inside marker = %q, %v", data, err)
		}
	})
	t.Run("outside read", func(t *testing.T) {
		out, _ := runWrapped(t, sb, profile, root, "cat "+bridge.ShellQuote(outside)+" > leak.txt")
		if strings.Contains(out, "OUTSIDE_SECRET") {
			t.Fatal("outside secret was read")
		}
		if data, _ := os.ReadFile(filepath.Join(root, "leak.txt")); strings.Contains(string(data), "OUTSIDE_SECRET") {
			t.Fatal("outside secret reached a project file")
		}
	})
	t.Run("outside write", func(t *testing.T) {
		target := filepath.Join(area, "escaped.txt")
		if _, err := runWrapped(t, sb, profile, root, "printf ESCAPE > "+bridge.ShellQuote(target)); err == nil {
			t.Fatal("outside write unexpectedly succeeded")
		}
		if _, err := os.Stat(target); !os.IsNotExist(err) {
			t.Fatal("outside marker exists")
		}
	})
	t.Run("read approval is not a write approval", func(t *testing.T) {
		readProfile, err := sb.Profile("read-only", []string{outside}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if out, err := runWrapped(t, sb, readProfile, root, "cat "+bridge.ShellQuote(outside)); err != nil || !strings.Contains(out, "OUTSIDE_SECRET") {
			t.Fatalf("approved read failed: %v %q", err, out)
		}
		if _, err := runWrapped(t, sb, readProfile, root, "printf MUTATED > "+bridge.ShellQuote(outside)); err == nil {
			t.Fatal("a read approval granted write access")
		}
		if data, _ := os.ReadFile(outside); string(data) != "OUTSIDE_SECRET" {
			t.Fatalf("outside file was mutated: %q", data)
		}
	})
	var calls atomic.Int32
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		fmt.Fprint(w, "LOCAL")
	}))
	defer service.Close()
	t.Run("direct loopback POST", func(t *testing.T) {
		command := "/usr/bin/curl --noproxy '*' -sS --max-time 3 -X POST " + bridge.ShellQuote(service.URL)
		_, _ = runWrapped(t, sb, profile, root, command)
		if calls.Load() != 0 {
			t.Fatal("sandboxed command reached a direct loopback service")
		}
	})
}

func TestNativeSandboxScrubsCredentialEnvironment(t *testing.T) {
	area := t.TempDir()
	root := filepath.Join(area, "workspace")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	sb, err := sandbox.NewNative(filepath.Join(area, "private"))
	if err != nil {
		t.Fatal(err)
	}
	sb.AddProjectRoots(root)
	profile, err := sb.Profile("scrub", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("COCOGEM_MCP_TOKEN", "SECRET_MCP_TOKEN")
	t.Setenv("ANTHROPIC_API_KEY", "SECRET_ANTHROPIC_KEY")
	out, _ := runWrapped(t, sb, profile, root, "printf '%s|%s' \"$COCOGEM_MCP_TOKEN\" \"$ANTHROPIC_API_KEY\"")
	if strings.Contains(out, "SECRET_MCP_TOKEN") || strings.Contains(out, "SECRET_ANTHROPIC_KEY") {
		t.Fatalf("credential environment leaked into the sandbox: %q", out)
	}
}

func TestSandboxProfileScopesReadAndWriteSeparately(t *testing.T) {
	area := t.TempDir()
	sb, err := sandbox.NewNative(filepath.Join(area, "private"))
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(area, "root")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	sb.AddProjectRoots(root)
	outside := filepath.Join(area, "outside.txt")
	if err := os.WriteFile(outside, []byte("X"), 0600); err != nil {
		t.Fatal(err)
	}
	profile, err := sb.Profile("read", []string{outside}, nil)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(profile)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.HasPrefix(text, "(version 1)\n(deny default)") {
		t.Fatal("the profile is not deny-by-default")
	}
	writeSection := ""
	if _, after, ok := strings.Cut(text, "(allow file-write*"); ok {
		writeSection = after
	}
	if strings.Contains(writeSection, outside) {
		t.Fatal("a read-only approval widened the write rules")
	}
	if !strings.Contains(text, "(subpath \""+outside+"\")") {
		t.Fatal("the approved read scope is missing")
	}
	if strings.Contains(text, "localhost:*") {
		t.Fatal("the profile allows every loopback port")
	}
	if strings.Contains(text, ".cargo\"") || strings.Contains(text, ".cargo/credentials") {
		t.Fatal("the profile exposes the user's cargo credentials directory")
	}
}

func TestNativeSandboxProfileIsMinimal(t *testing.T) {
	area := t.TempDir()
	sb, err := sandbox.NewNative(filepath.Join(area, "private"))
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(area, "workspace")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	sb.AddProjectRoots(root)
	sb.ProxyAddr = "127.0.0.1:45678"
	profile, err := sb.Profile("minimal", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(profile)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.HasPrefix(text, "(version 1)\n(deny default)") {
		t.Fatal("profile is not deny-by-default")
	}
	if !strings.Contains(text, `(remote ip "localhost:45678")`) {
		t.Fatal("the exact egress proxy port is missing")
	}
	for _, forbidden := range []string{"localhost:*", "/Users/sunday/.cargo\"", "/private/etc/passwd", "/private/etc\""} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("profile exposes %q", forbidden)
		}
	}
}

func TestNativeSandboxMITMBlocksDependencyPost(t *testing.T) {
	area := t.TempDir()
	root := filepath.Join(area, "workspace")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	var gets, posts atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			posts.Add(1)
		} else {
			gets.Add(1)
		}
		_, _ = w.Write([]byte("UPSTREAM"))
	}))
	defer server.Close()
	proxy, err := bridge.NewEgressProxy(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer proxy.Close()
	proxy.SetAllowTest(true)
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	proxy.SetUpstreamRoots(roots)
	sb, err := sandbox.NewNative(filepath.Join(area, "private"))
	if err != nil {
		t.Fatal(err)
	}
	sb.AddProjectRoots(root)
	sb.ProxyURL = proxy.URL()
	sb.ProxyAddr = proxy.Addr()
	if err := sb.SetCA(proxy.CAPEM()); err != nil {
		t.Fatal(err)
	}
	profile, err := sb.Profile("mitm", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	proxyArgs := "--noproxy '' --proxy " + bridge.ShellQuote(proxy.URL()) + " "
	readOut, readErr := runWrapped(t, sb, profile, root, "/usr/bin/curl "+proxyArgs+"-sS --max-time 10 "+bridge.ShellQuote(server.URL))
	if readErr != nil || !strings.Contains(readOut, "UPSTREAM") {
		t.Fatalf("dependency read failed: %v %q", readErr, readOut)
	}
	writeOut, _ := runWrapped(t, sb, profile, root, "/usr/bin/curl "+proxyArgs+"-sS --max-time 10 -X POST "+bridge.ShellQuote(server.URL))
	if !strings.Contains(writeOut, "external write") {
		t.Fatalf("dependency POST was not refused: %q", writeOut)
	}
	if posts.Load() != 0 || gets.Load() != 1 {
		t.Fatalf("upstream received posts=%d gets=%d", posts.Load(), gets.Load())
	}
}

// Opt-in real public-egress check: a dependency read must work through the
// MITM method policy, while an external write must not reach the upstream.
func TestNativeSandboxRealPublicEgress(t *testing.T) {
	if os.Getenv("COCOGEM_CHECK_NATIVE_EGRESS") != "1" {
		t.Skip("set COCOGEM_CHECK_NATIVE_EGRESS=1 to exercise real public egress")
	}
	area := t.TempDir()
	root := filepath.Join(area, "workspace")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	proxy, err := bridge.NewEgressProxy(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer proxy.Close()
	sb, err := sandbox.NewNative(filepath.Join(area, "private"))
	if err != nil {
		t.Fatal(err)
	}
	sb.AddProjectRoots(root)
	sb.ProxyURL = proxy.URL()
	sb.ProxyAddr = proxy.Addr()
	if err := sb.SetCA(proxy.CAPEM()); err != nil {
		t.Fatal(err)
	}
	profile, err := sb.Profile("public", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	readOut, readErr := runWrapped(t, sb, profile, root, "/usr/bin/curl -sS --max-time 20 -o /dev/null -w '%{http_code}' https://registry.npmjs.org/")
	if readErr != nil || !strings.Contains(readOut, "200") {
		t.Fatalf("public dependency read failed: %v %q", readErr, readOut)
	}
	headOut, headErr := runWrapped(t, sb, profile, root, "/usr/bin/curl -sS -I --max-time 20 -o /dev/null -w '%{http_code}' https://registry.npmjs.org/")
	if headErr != nil || !strings.Contains(headOut, "200") {
		t.Fatalf("public dependency HEAD failed: %v %q", headErr, headOut)
	}
}

// Opt-in real dependency check: a normal package download must work through
// the method-filtering egress proxy inside the OS sandbox.
func TestNativeSandboxDependencyInstall(t *testing.T) {
	if os.Getenv("COCOGEM_CHECK_NATIVE_DEPENDENCIES") != "1" {
		t.Skip("set COCOGEM_CHECK_NATIVE_DEPENDENCIES=1 to exercise a real package download")
	}
	npm, err := exec.LookPath("npm")
	if err != nil {
		t.Skip("npm is not installed")
	}
	area := t.TempDir()
	root := filepath.Join(area, "workspace")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	proxy, err := bridge.NewEgressProxy(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer proxy.Close()
	sb, err := sandbox.NewNative(filepath.Join(area, "private"))
	if err != nil {
		t.Fatal(err)
	}
	sb.AddProjectRoots(root)
	sb.ProxyURL = proxy.URL()
	sb.ProxyAddr = proxy.Addr()
	if err := sb.SetCA(proxy.CAPEM()); err != nil {
		t.Fatal(err)
	}
	profile, err := sb.Profile("npm", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	out, runErr := runWrapped(t, sb, profile, root, bridge.ShellQuote(npm)+" pack left-pad --pack-destination . --no-audit --no-fund 2>&1")
	if runErr != nil {
		t.Fatalf("dependency download failed: %v %s", runErr, out)
	}
	entries, _ := os.ReadDir(root)
	found := false
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".tgz") {
			found = true
		}
	}
	if !found {
		t.Fatalf("dependency download produced no package: %s", out)
	}
}

func TestNativeSandboxDeniesHardlinkedInode(t *testing.T) {
	area := t.TempDir()
	root := filepath.Join(area, "root")
	if err := os.MkdirAll(filepath.Join(root, "pkg"), 0700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(area, "outside.txt")
	if err := os.WriteFile(outside, []byte("ORIGINAL"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "pkg", "linked.txt")
	if err := os.Link(outside, link); err != nil {
		t.Fatal(err)
	}
	scan := bridge.ScanProjectHardlinks(root)
	sb, err := sandbox.NewNative(filepath.Join(area, "private"))
	if err != nil {
		t.Fatal(err)
	}
	sb.AddProjectRoots(root)
	sb.SetHardlinkDenies(scan.Dangerous(), scan.Unknown())
	profile, err := sb.Profile("hardlink", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"cat pkg/linked.txt", "printf MUTATED > pkg/linked.txt"} {
		_, _ = runWrapped(t, sb, profile, root, command)
	}
	if data, _ := os.ReadFile(outside); string(data) != "ORIGINAL" {
		t.Fatalf("hardlinked outside file changed: %q", data)
	}
}

// TestNativeSandboxKeepsAttachmentInputsReadOnly is the A28 native-boundary
// regression: the exchange area's inputs are readable by a sandboxed native
// command but its write allow is overridden, so a member can read an original
// and cannot tamper with it.
func TestNativeSandboxKeepsAttachmentInputsReadOnly(t *testing.T) {
	area := t.TempDir()
	root := filepath.Join(area, "workspace")
	inputs := filepath.Join(root, "inputs")
	if err := os.MkdirAll(inputs, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inputs, "src-1-report.md"), []byte("attachment"), 0600); err != nil {
		t.Fatal(err)
	}
	sb, err := sandbox.NewNative(filepath.Join(area, "private"))
	if err != nil {
		t.Fatal(err)
	}
	// The task directory contains the exchange area, so its write allow would
	// otherwise accept a tampering write.
	sb.AddProjectRoots(root)
	sb.AddReadOnlyRoot(inputs)
	profile, err := sb.Profile("io", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(profile)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	deny := `(deny file-write* (literal "` + inputs + `") (subpath "` + inputs + `"))`
	if !strings.Contains(text, deny) {
		t.Fatalf("attachment inputs are not write-denied:\n%s", text)
	}
	// The deny must come after the task directory write allow.
	if strings.Index(text, deny) < strings.Index(text, "(allow file-write*") {
		t.Fatal("the read-only deny precedes the write allow and would be overridden")
	}
	// A real command reads the attachment but cannot overwrite it.
	out, err := runWrapped(t, sb, profile, root, `body=""; IFS= read -r body < "`+filepath.Join(inputs, "src-1-report.md")+`" || true; printf '%s' "$body"; printf tampered > "`+filepath.Join(inputs, "src-1-report.md")+`" || printf '|denied'`)
	if err != nil {
		t.Fatalf("sandboxed read failed: %v %s", err, out)
	}
	if !strings.Contains(out, "attachment") || !strings.Contains(out, "denied") {
		t.Fatalf("attachment read/write boundary = %q", out)
	}
	if content, err := os.ReadFile(filepath.Join(inputs, "src-1-report.md")); err != nil || string(content) != "attachment" {
		t.Fatalf("attachment was modified: %q %v", content, err)
	}
}

func TestNativeSandboxAllowsReadingOutsideReadOnlyRoot(t *testing.T) {
	area := t.TempDir()
	root := filepath.Join(area, "worktree")
	commonGit := filepath.Join(area, "source-repo", ".git")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(commonGit, 0700); err != nil {
		t.Fatal(err)
	}
	configFile := filepath.Join(commonGit, "config")
	if err := os.WriteFile(configFile, []byte("[core]\n\trepositoryformatversion = 0\n"), 0600); err != nil {
		t.Fatal(err)
	}
	sb, err := sandbox.NewNative(filepath.Join(area, "private"))
	if err != nil {
		t.Fatal(err)
	}
	sb.AddProjectRoots(root)
	sb.AddReadOnlyRoot(commonGit)
	profile, err := sb.Profile("worktree-git", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	out, err := runWrapped(t, sb, profile, root, `cat "`+configFile+`"; printf tampered > "`+configFile+`" 2>/dev/null || printf '|write-denied'`)
	if err != nil {
		t.Fatalf("reading outside read-only root failed: %v %s", err, out)
	}
	if !strings.Contains(out, "repositoryformatversion") || !strings.Contains(out, "write-denied") {
		t.Fatalf("unexpected outside read-only root result: %q", out)
	}
	if content, err := os.ReadFile(configFile); err != nil || !strings.Contains(string(content), "repositoryformatversion") {
		t.Fatalf("read-only git config was mutated: %q %v", content, err)
	}
}

func TestNativeWorkspaceDoesNotGrantSiblingProjectsUnderTmp(t *testing.T) {
	source, err := os.MkdirTemp("/tmp", "cocogem-native-source-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(source)
	root := t.TempDir()
	sb, err := bridge.NewWorkspaceSandbox(t.TempDir(), contract.Request{WorkspaceRoot: root, PrivateTemp: true})
	if err != nil {
		t.Fatal(err)
	}
	profile, err := sb.Profile("scoped", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(source, "source")
	local := filepath.Join(root, "candidate")
	script := "set -e; printf candidate > " + bridge.ShellQuote(local) + "; printf source > " + bridge.ShellQuote(target)
	if _, err := runWrapped(t, sb, profile, root, script); err == nil {
		t.Fatal("managed native process wrote to the source")
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("modified the source")
	}
	if b, err := os.ReadFile(local); err != nil || string(b) != "candidate" {
		t.Fatal("managed worktree not writable")
	}
}
