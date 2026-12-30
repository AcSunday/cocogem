//go:build darwin

package sandbox

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/AcSunday/cocogem/internal/security/pathscope"
)

// Executable verifies macOS sandbox-exec exists before exposing sandboxed tools.
func Executable() error {
	if _, err := exec.LookPath("sandbox-exec"); err != nil {
		return fmt.Errorf("%w: macOS sandbox-exec is unavailable", ErrUnavailable)
	}
	return nil
}

// PrepareCommand preflights sandbox-exec with a deny-default profile, writes
// the compiled SBPL profile into profileDir, and returns the execution plan.
func PrepareCommand(ctx context.Context, profileDir string, policy Policy, env []string) (Plan, error) {
	sandboxBin, err := exec.LookPath("sandbox-exec")
	if err != nil {
		return Plan{}, fmt.Errorf("%w: macOS sandbox-exec is not available", ErrUnavailable)
	}
	preflightCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	preflightPolicy := Policy{
		ReadRoots: []string{"/usr/bin/true"},
		ExecRoots: []string{"/usr/bin/true"},
	}
	preflight := exec.CommandContext(preflightCtx, sandboxBin, "-p", CompileDarwinSBPL(preflightPolicy), "/usr/bin/true")
	preflight.Env = []string{"PATH=/usr/bin:/bin"}
	if out, err := preflight.CombinedOutput(); err != nil {
		return Plan{}, fmt.Errorf("%w: sandbox-exec deny-default preflight failed: %s", ErrUnavailable, utf8Prefix(string(out), 512))
	}
	profilePath := filepath.Join(profileDir, "profile.sb")
	if err := os.WriteFile(profilePath, []byte(CompileDarwinSBPL(policy)), 0600); err != nil {
		return Plan{}, errors.New("could not write the sandbox profile")
	}
	return Plan{Prefix: []string{sandboxBin, "-f", profilePath}, Env: env}, nil
}

// CompileDarwinSBPL is the single macOS Seatbelt SBPL generator shared by all
// host tools and native CLI command wrappers.
func CompileDarwinSBPL(policy Policy) string {
	readPaths := []string{"/usr", "/bin", "/sbin", "/System", "/dev"}
	if policy.IncludeSystemRuntimeExtras {
		readPaths = append(readPaths, systemRuntimeExtras()...)
	}
	readPaths = append(readPaths, policy.ProjectRoots...)
	readPaths = append(readPaths, policy.ReadRoots...)
	readPaths = append(readPaths, policy.ReadOnlyRoots...)
	readPaths = append(readPaths, policy.SensitiveReadOnlyRoots...)
	readPaths = append(readPaths, policy.WriteRoots...)
	readPaths = append(readPaths, policy.AlwaysWritableRoots...)
	if policy.AllowUserToolchains {
		readPaths = append(readPaths, UserToolchainRoots()...)
	}
	if policy.AllowTmp {
		readPaths = append(readPaths, "/tmp", "/private/tmp")
	}

	readLiterals := append([]string{}, policy.ReadLiterals...)
	readLiterals = append(readLiterals, policy.ReadRoots...)
	readLiterals = append(readLiterals, policy.WriteRoots...)

	execPaths := []string{"/bin/sh", "/bin/bash", "/usr/bin/env"}
	if policy.IncludeSystemRuntimeExtras {
		execPaths = append(execPaths, "/usr", "/bin", "/sbin", "/opt/homebrew", "/usr/local")
	}
	execPaths = append(execPaths, policy.ExecRoots...)
	execPaths = append(execPaths, policy.ProjectRoots...)
	execPaths = append(execPaths, policy.AlwaysWritableRoots...)
	if !policy.ReadOnly {
		execPaths = append(execPaths, policy.WriteRoots...)
	}
	if policy.AllowUserToolchains {
		execPaths = append(execPaths, UserToolchainRoots()...)
	}
	if policy.AllowTmp {
		execPaths = append(execPaths, "/tmp", "/private/tmp")
	}

	var out strings.Builder
	out.WriteString("(version 1)\n(deny default)\n(deny network*)\n(deny appleevent-send)\n")
	if policy.AllowLoopback {
		out.WriteString("(allow network-bind (local ip \"localhost:*\"))\n")
		out.WriteString("(allow network-inbound (local ip \"localhost:*\"))\n")
		out.WriteString("(allow network-outbound (remote ip \"localhost:*\"))\n")
	} else {
		if policy.AllowInboundLoopback {
			out.WriteString("(allow network-inbound (local ip \"localhost:*\"))\n")
		}
		seenPorts := map[string]bool{}
		for _, address := range policy.AllowOutboundAddrs {
			_, port, err := net.SplitHostPort(address)
			if err != nil || port == "" || seenPorts[port] {
				continue
			}
			seenPorts[port] = true
			fmt.Fprintf(&out, "(allow network-outbound (remote ip \"localhost:%s\"))\n", port)
		}
	}

	out.WriteString("(allow file-read-metadata)\n")
	out.WriteString("(allow file-read-data (literal \"/\")")
	for _, path := range expandPhysical(dedupePaths(readPaths)) {
		out.WriteString(" (subpath " + sbplString(path) + ")")
	}
	for _, path := range expandPhysical(dedupePaths(readLiterals)) {
		out.WriteString(" (literal " + sbplString(path) + ")")
	}
	out.WriteString(")\n")

	out.WriteString("(allow file-write*")
	writeTargets := []string{}
	if !policy.ReadOnly {
		writeTargets = append(writeTargets, policy.ProjectRoots...)
		writeTargets = append(writeTargets, policy.WriteRoots...)
		if policy.AllowTmp {
			writeTargets = append(writeTargets, "/tmp", "/private/tmp")
		}
	}
	writeTargets = append(writeTargets, policy.AlwaysWritableRoots...)
	for _, path := range expandPhysical(dedupePaths(writeTargets)) {
		out.WriteString(" (subpath " + sbplString(path) + ")")
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			out.WriteString(" (literal " + sbplString(path) + ")")
		} else if !policy.IncludeSystemRuntimeExtras {
			// Keep literal parity only for regular files in minimal mode.
		} else {
			out.WriteString(" (literal " + sbplString(path) + ")")
		}
	}
	out.WriteString(" (literal \"/dev/null\")")
	if policy.AllowDevWrite {
		out.WriteString(" (literal \"/dev/stdout\") (literal \"/dev/stderr\") (literal \"/dev/tty\") (subpath \"/dev/fd\")")
	}
	out.WriteString(")\n")

	if policy.ReadOnly {
		for _, path := range expandPhysical(dedupePaths(append(append([]string{}, policy.ProjectRoots...), policy.WriteRoots...))) {
			fmt.Fprintf(&out, "(deny file-write* (literal %s) (subpath %s))\n", sbplString(path), sbplString(path))
		}
	}
	if policy.AllowTmp {
		out.WriteString("(deny file-read* file-write* (regex #\"^(/private)?/tmp/ssh-[^/]+(/|$)\"))\n")
	}
	if policy.DenyAllWrites {
		out.WriteString("(deny file-write* (subpath \"/\"))\n")
	}
	for _, path := range expandPhysical(dedupePaths(append(append([]string{}, policy.ReadOnlyRoots...), policy.SensitiveReadOnlyRoots...))) {
		fmt.Fprintf(&out, "(deny file-write* (literal %s) (subpath %s))\n", sbplString(path), sbplString(path))
	}
	for _, path := range expandPhysical(dedupePaths(policy.DenyWrites)) {
		fmt.Fprintf(&out, "(deny file-write* (literal %s) (subpath %s))\n", sbplString(path), sbplString(path))
	}
	for _, path := range expandPhysical(dedupePaths(policy.DenyPaths)) {
		fmt.Fprintf(&out, "(deny file-read-data (literal %s) (subpath %s))\n", sbplString(path), sbplString(path))
		fmt.Fprintf(&out, "(deny file-write* (literal %s) (subpath %s))\n", sbplString(path), sbplString(path))
	}

	out.WriteString("(allow process-exec")
	for _, path := range expandPhysical(dedupePaths(execPaths)) {
		out.WriteString(" (subpath " + sbplString(path) + ")")
	}
	out.WriteString(")\n")
	out.WriteString("(deny process-exec (literal \"/bin/launchctl\") (literal \"/usr/bin/osascript\"))\n")
	out.WriteString("(allow process-fork)\n(allow signal (target same-sandbox))\n(allow sysctl-read)\n")
	if policy.AllowIPCPosix {
		out.WriteString("(allow ipc-posix*)\n")
	}
	out.WriteString("(allow mach-lookup (global-name \"com.apple.system.logger\") (global-name \"com.apple.system.opendirectoryd.libinfo\")")
	for _, svc := range policy.ExtraMachServices {
		if svc != "" {
			out.WriteString(" (global-name " + sbplString(svc) + ")")
		}
	}
	out.WriteString(")\n")
	out.WriteString("(deny file-read-data (literal \"/bin/launchctl\") (literal \"/usr/bin/osascript\"))\n")

	approvedSensitive := map[string]bool{}
	for _, path := range policy.AllowSensitiveRead {
		if resolved := pathscope.ResolvePhysical(path); resolved != "" {
			approvedSensitive[resolved] = true
		}
	}
	if !policy.ReadOnly {
		for _, path := range policy.AllowSensitiveWrite {
			if resolved := pathscope.ResolvePhysical(path); resolved != "" {
				approvedSensitive[resolved] = true
			}
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		for _, credDir := range pathscope.UserCredentialDirs(home) {
			if approvedSensitive[credDir] {
				continue
			}
			fmt.Fprintf(&out, "(deny file-read* file-write* (literal %s) (subpath %s))\n", sbplString(credDir), sbplString(credDir))
		}
	}

	sensitiveRoots := append(append([]string{}, policy.ProjectRoots...), policy.SensitiveReadOnlyRoots...)
	for _, root := range expandPhysical(dedupePaths(sensitiveRoots)) {
		sensitive := pathscope.SensitiveRegex(root)
		out.WriteString("(deny file-read-data (regex #\"" + sensitive + "\"))\n")
		out.WriteString("(deny file-write* (regex #\"" + sensitive + "\"))\n")
	}

	// Single-use explicitly approved sensitive targets are re-allowed AFTER the
	// sensitive deny rules so one-shot human approval genuinely works.
	for _, path := range expandPhysical(dedupePaths(policy.AllowSensitiveRead)) {
		fmt.Fprintf(&out, "(allow file-read-data (literal %s))\n", sbplString(path))
	}
	if !policy.ReadOnly {
		for _, path := range expandPhysical(dedupePaths(policy.AllowSensitiveWrite)) {
			fmt.Fprintf(&out, "(allow file-read-data (literal %s))\n", sbplString(path))
			fmt.Fprintf(&out, "(allow file-write* (literal %s))\n", sbplString(path))
		}
	}
	return out.String()
}

// NewNative creates a per-attempt OS sandbox wrapper with private home, temp,
// cache and profile directories.
func NewNative(base string) (*Native, error) {
	s := &Native{Base: base, Profiles: filepath.Join(base, "sandbox")}
	for _, dir := range []struct {
		name string
		path *string
	}{
		{"home", &s.Home}, {"tmp", &s.Tmp}, {"cache", &s.Cache}, {"profiles", &s.Profiles},
	} {
		path := filepath.Join(base, dir.name)
		if err := os.MkdirAll(path, 0700); err != nil {
			return nil, errors.New("create private native sandbox directory")
		}
		if err := os.Chmod(path, 0700); err != nil {
			return nil, errors.New("secure private native sandbox directory")
		}
		*dir.path = path
	}
	return s, nil
}

func (s *Native) SetAllowedAddrs(addrs []string) {
	if s == nil {
		return
	}
	s.AllowAddrs = append([]string{}, addrs...)
}

func (s *Native) SetHardlinkDenies(paths []string, unknown bool) {
	if s == nil {
		return
	}
	s.DenyPaths = append([]string{}, paths...)
	s.DenyUnknown = unknown
}

func (s *Native) SetCA(pemBytes []byte) error {
	if s == nil {
		return errors.New("native sandbox is unavailable")
	}
	path := filepath.Join(s.Base, "egress-ca.pem")
	if err := os.WriteFile(path, pemBytes, 0600); err != nil {
		return errors.New("write native egress CA")
	}
	s.CAPath = path
	return nil
}

// AddProjectRoots registers project/worktree roots that are both writable (when
// not ReadOnly) and guarded by SensitiveRegex.
func (s *Native) AddProjectRoots(roots ...string) {
	if s == nil {
		return
	}
	for _, root := range roots {
		if root == "" {
			continue
		}
		absolute, err := filepath.Abs(root)
		if err != nil {
			continue
		}
		s.ProjectRoots = appendUnique(s.ProjectRoots, absolute)
		if resolved := pathscope.ResolvePhysical(absolute); resolved != "" && resolved != absolute {
			s.ProjectRoots = appendUnique(s.ProjectRoots, resolved)
		}
	}
}

// AddWriteRoots registers non-project writable directories (such as a linked
// worktree's per-worktree git dir or shared object store).
func (s *Native) AddWriteRoots(roots ...string) {
	if s == nil {
		return
	}
	for _, root := range roots {
		if root == "" {
			continue
		}
		absolute, err := filepath.Abs(root)
		if err != nil {
			continue
		}
		s.WriteRoots = appendUnique(s.WriteRoots, absolute)
		if resolved := pathscope.ResolvePhysical(absolute); resolved != "" && resolved != absolute {
			s.WriteRoots = appendUnique(s.WriteRoots, resolved)
		}
	}
}

func (s *Native) AddReadOnlyRoot(root string) {
	if s == nil || root == "" {
		return
	}
	absolute, err := filepath.Abs(root)
	if err != nil {
		return
	}
	s.ReadOnlyDirs = appendUnique(s.ReadOnlyDirs, absolute)
	if resolved := pathscope.ResolvePhysical(absolute); resolved != "" && resolved != absolute {
		s.ReadOnlyDirs = appendUnique(s.ReadOnlyDirs, resolved)
	}
}

func (s *Native) AddDenyWrites(paths ...string) {
	if s == nil {
		return
	}
	for _, path := range paths {
		if path == "" || !filepath.IsAbs(path) {
			continue
		}
		s.DenyWrites = appendUnique(s.DenyWrites, path)
	}
}

// Env returns the credential-free environment for a sandboxed native command.
func (s *Native) Env() map[string]string {
	modCache := filepath.Join(s.Cache, "go-mod")
	if _, hostModCache := HostGoEnv(); hostModCache != "" {
		modCache = hostModCache
	}
	env := map[string]string{
		"HOME":                    s.Home,
		"TMPDIR":                  s.Tmp + string(filepath.Separator),
		"XDG_CACHE_HOME":          s.Cache,
		"XDG_CONFIG_HOME":         filepath.Join(s.Home, ".config"),
		"GOCACHE":                 filepath.Join(s.Cache, "go-build"),
		"GOMODCACHE":              modCache,
		"GOPATH":                  filepath.Join(s.Home, "go"),
		"npm_config_cache":        filepath.Join(s.Cache, "npm"),
		"PIP_CACHE_DIR":           filepath.Join(s.Cache, "pip"),
		"GIT_CONFIG_GLOBAL":       "/dev/null",
		"GIT_CONFIG_SYSTEM":       "/dev/null",
		"GIT_TERMINAL_PROMPT":     "0",
		"PYTHONDONTWRITEBYTECODE": "1",
	}
	if s.ProxyURL != "" {
		for _, key := range []string{"HTTPS_PROXY", "HTTP_PROXY", "https_proxy", "http_proxy", "ALL_PROXY", "all_proxy"} {
			env[key] = s.ProxyURL
		}
		env["NO_PROXY"] = "127.0.0.1,localhost,::1"
		env["no_proxy"] = "127.0.0.1,localhost,::1"
		env["COCOGEM_EGRESS_PROXY"] = s.ProxyURL
	}
	if s.CAPath != "" {
		for _, key := range []string{"SSL_CERT_FILE", "CURL_CA_BUNDLE", "REQUESTS_CA_BUNDLE", "NODE_EXTRA_CA_CERTS", "GIT_SSL_CAINFO", "PIP_CERT", "npm_config_cafile", "DENO_CERT", "AWS_CA_BUNDLE"} {
			env[key] = s.CAPath
		}
	}
	return env
}

// Profile writes one compiled Seatbelt profile using the unified CompileDarwinSBPL
// builder and returns its path.
func (s *Native) Profile(name string, approvedRead, approvedWrite []string) (string, error) {
	readRoots := append([]string{}, s.ReadRoots...)
	writeRoots := append([]string{}, s.WriteRoots...)
	allowSensRead := []string{}
	allowSensWrite := []string{}

	for _, scope := range approvedRead {
		if scope == "" || !filepath.IsAbs(scope) {
			continue
		}
		readRoots = appendUnique(readRoots, scope)
		if pathscope.SensitivePath(scope) {
			allowSensRead = appendUnique(allowSensRead, scope)
		}
	}
	if !s.ReadOnly {
		for _, scope := range approvedWrite {
			if scope == "" || !filepath.IsAbs(scope) {
				continue
			}
			readRoots = appendUnique(readRoots, scope)
			writeRoots = appendUnique(writeRoots, scope)
			if pathscope.SensitivePath(scope) {
				allowSensWrite = appendUnique(allowSensWrite, scope)
			}
		}
	}

	outboundAddrs := append([]string{}, s.AllowAddrs...)
	if s.ProxyAddr != "" {
		outboundAddrs = append(outboundAddrs, s.ProxyAddr)
	}
	policy := Policy{
		ProjectRoots:               s.ProjectRoots,
		ReadRoots:                  readRoots,
		WriteRoots:                 writeRoots,
		AlwaysWritableRoots:        []string{s.Base, s.Home, s.Tmp, s.Cache, s.Profiles},
		ReadOnlyRoots:              s.ReadOnlyDirs,
		DenyWrites:                 s.DenyWrites,
		DenyPaths:                  s.DenyPaths,
		DenyAllWrites:              s.DenyUnknown,
		AllowSensitiveRead:         allowSensRead,
		AllowSensitiveWrite:        allowSensWrite,
		ReadOnly:                   s.ReadOnly,
		AllowTmp:                   s.AllowTmp,
		AllowUserToolchains:        true,
		IncludeSystemRuntimeExtras: true,
		AllowDevWrite:              true,
		AllowIPCPosix:              true,
		AllowLoopback:              s.AllowLoopback,
		AllowInboundLoopback:       s.AllowInbound,
		AllowOutboundAddrs:         outboundAddrs,
	}
	path := filepath.Join(s.Profiles, safeToken(name)+".sb")
	if err := os.WriteFile(path, []byte(CompileDarwinSBPL(policy)), 0600); err != nil {
		return "", errors.New("write native sandbox profile")
	}
	return path, nil
}

// Wrap returns a POSIX shell command that runs command inside sandbox-exec with
// credential environment variables scrubbed.
func (s *Native) Wrap(profilePath, cwd, command string) string {
	envMap := s.Env()
	var env []string
	for _, key := range sortedKeys(envMap) {
		env = append(env, key+"="+ShellQuote(envMap[key]))
	}
	inner := "cd " + ShellQuote(cwd) + " || exit 126; " + command
	scrub := ""
	for _, key := range []string{
		"COCOGEM_MCP_TOKEN", "OPENCODE_PASSWORD", "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN",
		"OPENAI_API_KEY", "GEMINI_API_KEY", "GOOGLE_API_KEY", "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY",
		"GITHUB_TOKEN", "GH_TOKEN", "NPM_TOKEN", "SSH_AUTH_SOCK", "CLAUDE_CODE_OAUTH_TOKEN",
	} {
		scrub += "-u " + key + " "
	}
	return "env " + scrub + strings.Join(env, " ") + " /usr/bin/sandbox-exec -f " + ShellQuote(profilePath) + " -- /bin/bash --noprofile --norc -c " + ShellQuote(inner)
}

func (s *Native) CanWrap() bool {
	return s != nil && s.Profiles != ""
}

func systemRuntimeExtras() []string {
	candidates := []string{
		"/Library", "/opt/homebrew", "/usr/local",
		"/private/var/db", "/private/var/select", "/private/var/run",
		"/private/etc/ssl", "/private/etc/ssh", "/private/etc/pam.d", "/private/etc/security",
		"/private/etc/hosts", "/private/etc/resolv.conf", "/private/etc/localtime",
		"/private/etc/services", "/private/etc/protocols", "/private/etc/nsswitch.conf", "/private/etc/group",
	}
	out := make([]string, 0, len(candidates))
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			out = append(out, p)
		}
	}
	return out
}

func expandPhysical(paths []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(paths))
	add := func(p string) {
		if p == "" || seen[p] {
			return
		}
		seen[p] = true
		out = append(out, p)
	}
	for _, p := range paths {
		add(p)
		if resolved := pathscope.ResolvePhysical(p); resolved != "" && resolved != p {
			add(resolved)
		}
	}
	return out
}

func sbplString(value string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(value) + `"`
}
