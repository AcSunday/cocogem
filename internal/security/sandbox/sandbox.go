// Package sandbox is the single OS-level execution boundary compiler and
// runtime wrapper for both host tools (run_test, run_command, preview_page) and
// native CLI command invocations.
package sandbox

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// ErrUnavailable indicates the host OS cannot enforce a verified sandbox
// boundary. Callers must fail closed and never silently run unsandboxed.
var ErrUnavailable = errors.New("sandbox_unavailable")

// Policy describes one deny-by-default OS sandbox profile compiled into
// platform-specific rules (macOS Seatbelt SBPL on darwin; fail-closed on
// platforms without a verified boundary).
type Policy struct {
	// ReadRoots are subtrees/files readable inside the sandbox.
	ReadRoots []string
	// ReadLiterals are exact files readable without widening to a subtree.
	ReadLiterals []string
	// WriteRoots are subtrees/files writable unless ReadOnly is true.
	WriteRoots []string
	// AlwaysWritableRoots are private scratch directories (temp, sandbox home/
	// cache/profiles) that stay writable even in ReadOnly mode.
	AlwaysWritableRoots []string
	// ReadOnlyRoots are subtrees readable and explicitly write-denied (overrides
	// WriteRoots, e.g. attachment inputs or shared git metadata).
	ReadOnlyRoots []string
	// SensitiveReadOnlyRoots are subtrees readable, explicitly write-denied, and
	// guarded by SensitiveRegex like ProjectRoots (e.g. a discovery source tree).
	SensitiveReadOnlyRoots []string
	// ExecRoots are subtrees/binaries allowed for process-exec.
	ExecRoots []string
	// ProjectRoots are workspace/worktree roots guarded by SensitiveRegex so
	// project credentials (.env, .git, .ssh, secrets, *.key, etc.) stay denied
	// unless explicitly listed in AllowSensitiveRead / AllowSensitiveWrite.
	ProjectRoots []string
	// DenyWrites are exact paths/subtrees write-denied after allow rules (e.g.
	// source repository hooks, config and branch refs).
	DenyWrites []string
	// DenyPaths are exact paths/subtrees read-and-write denied after allow rules
	// (e.g. files hardlinked to an outside inode).
	DenyPaths []string
	// DenyAllWrites fails closed on all filesystem writes when external hardlink
	// absence could not be proven.
	DenyAllWrites bool
	// AllowSensitiveRead and AllowSensitiveWrite list exact sensitive file paths
	// explicitly approved one-shot by the user (emitted after deny rules).
	AllowSensitiveRead  []string
	AllowSensitiveWrite []string
	// ReadOnly denies writes to WriteRoots and ProjectRoots.
	ReadOnly bool
	// AllowTmp permits /tmp and /private/tmp while denying /tmp/ssh-*.
	AllowTmp bool
	// AllowUserToolchains grants read-only access to common user toolchain dirs
	// (never bare ~/.cargo, which holds credentials).
	AllowUserToolchains bool
	// IncludeSystemRuntimeExtras adds macOS runtime directories (/Library,
	// /opt/homebrew, /usr/local, /private/var/db, /private/etc/ssl, etc.) needed
	// by general native shell commands. Keep false for minimal host run_test.
	IncludeSystemRuntimeExtras bool
	// AllowDevWrite permits writing standard /dev endpoints beyond /dev/null
	// (/dev/stdout, /dev/stderr, /dev/tty, /dev/fd) for native shell commands.
	AllowDevWrite bool
	// AllowIPCPosix enables ipc-posix* when required by native CLI toolchains.
	AllowIPCPosix bool
	// AllowLoopback permits localhost:* bind, inbound and outbound sockets.
	AllowLoopback bool
	// AllowInboundLoopback permits localhost:* inbound sockets only.
	AllowInboundLoopback bool
	// AllowOutboundAddrs permits outbound connections only to these exact
	// loopback host:port endpoints (such as the MITM egress proxy).
	AllowOutboundAddrs []string
	// ExtraMachServices lists additional mach-lookup global-names beyond the
	// minimal system logger and libinfo pair.
	ExtraMachServices []string
}

// Plan is the executable command prefix and environment produced for one
// sandboxed host tool invocation.
type Plan struct {
	Prefix []string
	Env    []string
}

// Native holds the private directories, network proxy settings, and scope
// configuration for per-call native CLI command wrapping.
type Native struct {
	Base          string
	Home          string
	Tmp           string
	Cache         string
	Profiles      string
	ProjectRoots  []string
	WriteRoots    []string
	ReadRoots     []string
	ReadOnlyDirs  []string
	DenyWrites    []string
	ProxyURL      string
	ProxyAddr     string
	CAPath        string
	DenyPaths     []string
	DenyUnknown   bool
	AllowAddrs    []string
	AllowInbound  bool
	ReadOnly      bool
	AllowLoopback bool
	AllowTmp      bool
}

// ShellQuote wraps value in POSIX single quotes for safe command composition.
func ShellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

var (
	hostGoEnvOnce     sync.Once
	hostGoRootDir     string
	hostGoModCacheDir string
)

// HostGoEnv resolves the host's GOROOT and GOMODCACHE once so sandboxed Go
// commands can read cached toolchains/modules without exposing the user's home.
func HostGoEnv() (string, string) {
	hostGoEnvOnce.Do(func() {
		goPath, err := exec.LookPath("go")
		if err != nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, goPath, "env", "GOROOT", "GOMODCACHE").Output()
		if err != nil {
			return
		}
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		if len(lines) >= 1 {
			if candidate := strings.TrimSpace(lines[0]); candidate != "" {
				if info, statErr := os.Stat(candidate); statErr == nil && info.IsDir() {
					hostGoRootDir = candidate
				}
			}
		}
		if len(lines) >= 2 {
			if candidate := strings.TrimSpace(lines[1]); candidate != "" {
				if info, statErr := os.Stat(candidate); statErr == nil && info.IsDir() {
					hostGoModCacheDir = candidate
				}
			}
		}
	})
	return hostGoRootDir, hostGoModCacheDir
}

// UserToolchainRoots returns existing user-installed language toolchain
// directories without exposing credential paths (for example ~/.cargo/bin and
// ~/.cargo/registry instead of ~/.cargo).
func UserToolchainRoots() []string {
	var roots []string
	if goRoot, modCache := HostGoEnv(); goRoot != "" || modCache != "" {
		if goRoot != "" {
			roots = append(roots, goRoot)
		}
		if modCache != "" {
			roots = append(roots, modCache)
		}
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return roots
	}
	for _, rel := range []string{
		".nvm", ".pyenv", ".cargo/bin", ".cargo/registry", ".rustup/toolchains",
		".bun", ".volta/tools", ".asdf/installs", ".local/bin",
		".local/share/mise", ".local/share/pnpm", ".local/share/uv", ".cache/uv",
		"go/pkg/mod", "go/bin",
	} {
		path := filepath.Join(home, rel)
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			roots = append(roots, path)
		}
	}
	return roots
}

func appendUnique(list []string, value string) []string {
	for _, existing := range list {
		if existing == value {
			return list
		}
	}
	return append(list, value)
}

func dedupePaths(paths []string) []string {
	seen := map[string]bool{}
	result := make([]string, 0, len(paths))
	for _, path := range paths {
		if path == "" || !filepath.IsAbs(path) {
			continue
		}
		path = filepath.Clean(path)
		if seen[path] {
			continue
		}
		seen[path] = true
		result = append(result, path)
	}
	return result
}

func sortedKeys(values map[string]string) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func safeToken(value string) string {
	var out strings.Builder
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			out.WriteRune(r)
		default:
			out.WriteByte('_')
		}
	}
	if out.Len() == 0 {
		return "profile"
	}
	return out.String()
}

func utf8Prefix(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return value[:limit]
}
