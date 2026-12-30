package exec

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	"github.com/AcSunday/cocogem/internal/proc"
	"github.com/AcSunday/cocogem/internal/security/pathscope"
	"github.com/AcSunday/cocogem/internal/security/sandbox"
	toolfs "github.com/AcSunday/cocogem/internal/tool/fs"
)

// ErrSandboxUnavailable means the host cannot enforce the OS test boundary.
// The caller must report this as blocked and must never fall back to an
// unsandboxed shell or test process.
var ErrSandboxUnavailable = sandbox.ErrUnavailable

const (
	defaultTestTimeout = 120 * time.Second
	maxTestOutputBytes = 32 << 10
)

type RunTestInput struct {
	privateTemp    bool
	readOnly       bool
	Toolchain      string `json:"toolchain"`
	Kind           string `json:"kind"`
	Target         string `json:"target"`
	Filter         string `json:"filter"`
	TimeoutSeconds int    `json:"timeout_seconds"`
}

// TestResult is one actual host test execution. Passed is true only for exit
// code 0; timeouts and killed process groups are failures. WorkspaceSHA256 is
// the delivered-tree digest only when the bounded digest completed immediately
// before and after the test and both matched; an empty value cannot verify
// delivery. WorkspaceChanged reports that the test rewrote delivered files
// (project test code can write allowed paths); such a run never qualifies as
// verification.
type TestResult struct {
	Receipt          *domconv.TestReceipt
	Toolchain        string
	Kind             string
	Target           string
	Command          string
	ExitCode         int
	Passed           bool
	TimedOut         bool
	Truncated        bool
	DurationMS       int64
	WorkspaceSHA256  string
	WorkspaceChanged bool
	EvidenceReason   string
	Filter           string
	Output           string
}

// RunTest executes a host-composed test command inside an OS sandbox. It accepts
// only a validated enum plus a bounded target and filter, never an argv, and
// never invokes a shell.
func RunTest(ctx context.Context, root string, in RunTestInput) (TestResult, error) {
	return runTest(ctx, root, in, false, "")
}

// RunGoGrading runs a read-only Go test suite emitting JSON events for objective grading.
func RunGoGrading(ctx context.Context, root, testPattern string) (TestResult, error) {
	if len(testPattern) > 120 {
		return TestResult{}, errors.New("test pattern is too long")
	}
	for _, r := range testPattern {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
			r == '_' || r == '|' || r == '^' || r == '$' || r == '.' || r == '(' || r == ')') {
			return TestResult{}, errors.New("test pattern contains unsupported characters")
		}
	}
	return runTest(ctx, root, RunTestInput{Toolchain: ToolchainGo, Kind: TestKindTest}, true, testPattern)
}

func runTest(ctx context.Context, root string, in RunTestInput, grading bool, testPattern string) (TestResult, error) {
	if err := ctx.Err(); err != nil {
		return TestResult{}, err
	}
	in, err := normalizeTestInput(in)
	if err != nil {
		return TestResult{}, err
	}
	timeout := defaultTestTimeout
	if in.TimeoutSeconds != 0 {
		timeout = time.Duration(in.TimeoutSeconds) * time.Second
	}
	if root == "" {
		return TestResult{}, errors.New("no source directory is bound")
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return TestResult{}, errors.New("source directory is unavailable")
	}
	resolvedRoot, err = filepath.Abs(resolvedRoot)
	if err != nil {
		return TestResult{}, errors.New("source directory is unavailable")
	}
	relTarget, absTarget, err := resolveTestTarget(resolvedRoot, in.Target)
	if err != nil {
		return TestResult{}, err
	}
	toolchain := in.Toolchain
	if toolchain == ToolchainAuto {
		// Resolve auto against the concrete target so a monorepo package with a
		// different manifest is detected honestly.
		toolchain, err = detectProjectCheck(resolvedRoot, relTarget, in.Kind)
		if err != nil {
			return TestResult{}, err
		}
	}
	command, err := toolchainCommand(in.Kind, toolchain, in.Filter)
	if err != nil {
		return TestResult{}, err
	}
	if grading {
		command = []string{"test", "-count=1", "-json"}
		if testPattern != "" {
			command = append(command, "-run", testPattern)
		}
		command = append(command, ".")
	}
	temp, err := os.MkdirTemp("", "cocogem-test-*")
	if err != nil {
		return TestResult{}, errors.New("could not create a private test directory")
	}
	defer os.RemoveAll(temp)
	if resolved, err := filepath.EvalSymlinks(temp); err == nil {
		temp = resolved
	}
	for _, name := range []string{"tmp", "home", "gocache", "gopath", "npm-cache", "cache", "pnpm-home", "yarn-cache", "cargo-home", "rustup-home"} {
		if err := os.Mkdir(filepath.Join(temp, name), 0700); err != nil {
			return TestResult{}, errors.New("could not create the private test workspace")
		}
	}
	// The resolved toolchain command replaces the fixed shape above; the enum
	// only selects the command family and never the bytes.
	spec, err := resolveTestToolchain(ctx, toolchain, resolvedRoot, relTarget, in.Filter, temp)
	if err != nil {
		return TestResult{}, err
	}
	// Only an adapter that requested a fresh report from a concrete runner
	// may consume one. An arbitrary script or make recipe can write XML too.
	wantJUnit := false
	reportDir := ""
	if !grading && in.Kind == TestKindTest {
		var repErr error
		switch toolchain {
		case ToolchainPytest, ToolchainUnitTest, ToolchainNPM, ToolchainPNPM, ToolchainYarn:
			reportDir, repErr = os.MkdirTemp("", "cocogem-report-*")
			if repErr != nil {
				return TestResult{}, errors.New("could not create the private report directory")
			}
			defer os.RemoveAll(reportDir)
			if resolved, err := filepath.EvalSymlinks(reportDir); err == nil {
				reportDir = resolved
			}
		}
		if reportDir != "" {
			report := filepath.Join(reportDir, reportFile)
			switch toolchain {
			case ToolchainPytest:
				command = append(command, "--junitxml="+report)
				wantJUnit = true
			case ToolchainUnitTest:
				spec.Env = append(spec.Env, "COCOGEM_TEST_REPORT="+report)
				wantJUnit = true
			case ToolchainNPM, ToolchainPNPM, ToolchainYarn:
				if extra := packageReporter(absTarget, reportDir); len(extra) > 0 {
					// Runner options precede the positional selector, especially
					// for Node where arguments after it are interpreted as files.
					command = []string{"run", "test"}
					if toolchain == ToolchainNPM {
						command = append(command, "--")
					}
					command = append(command, extra...)
					if in.Filter != "" {
						command = append(command, in.Filter)
					}
					wantJUnit = true
				}
			}
		}
	}
	spec.Command = append(spec.Command, command...)
	spec.Display = strings.ReplaceAll(displayCommand(spec), temp, "$TEST_TEMP")
	if reportDir != "" {
		spec.Display = strings.ReplaceAll(spec.Display, reportDir, "$TEST_TEMP")
	}
	if toolchain == ToolchainUnitTest {
		spec.Display = "python3 -I -B -S $TEST_TEMP/run_suite.py"
	}
	sbSpec := sandboxSpec{
		Root:      resolvedRoot,
		Temp:      temp,
		ReportDir: reportDir,
		AllowTmp:  !grading && !in.privateTemp,
		ReadOnly:  grading || in.readOnly,
		Toolchain: spec,
	}
	if worktreeGit, commonGit := WorktreeMeta(resolvedRoot); worktreeGit != "" {
		sbSpec.ExtraReads = append(sbSpec.ExtraReads, worktreeGit)
		if commonGit != "" {
			sbSpec.ExtraReads = append(sbSpec.ExtraReads, commonGit)
		}
		sbSpec.DenyWrites = append(sbSpec.DenyWrites, GitMetadataDenies(resolvedRoot)...)
	} else if denies := GitMetadataDenies(resolvedRoot); len(denies) > 0 {
		sbSpec.DenyWrites = append(sbSpec.DenyWrites, denies...)
	}
	plan, err := prepareSandbox(ctx, sbSpec)
	if err != nil {
		return TestResult{}, err
	}
	argv := append(append([]string{}, plan.Prefix...), spec.Command...)
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = absTarget
	if plan.Env != nil {
		cmd.Env = plan.Env
	} else {
		cmd.Env = spec.Env
	}
	output := &boundedBuffer{limit: maxTestOutputBytes}
	cmd.Stdout, cmd.Stderr = output, output
	var events *boundedBuffer
	if !grading && in.Kind == TestKindTest && toolchain == ToolchainGo {
		events = NewBoundedBuffer(maxReportBytes)
		cmd.Stdout = events
	}
	if err := configureTestProcess(cmd); err != nil {
		return TestResult{}, err
	}
	// The digest before the process starts is the baseline for proving that the
	// passing test ran against the tree that is delivered now.
	workspaceBefore, workspaceBeforeErr := toolfs.WorkspaceDigest(resolvedRoot)
	started := time.Now()
	if err := cmd.Start(); err != nil {
		return TestResult{}, fmt.Errorf("test process could not start: %w", err)
	}
	runCtx, stop := context.WithTimeout(ctx, timeout)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var waitErr error
	select {
	case waitErr = <-done:
	case <-runCtx.Done():
		terminateTestGroup(cmd)
		waitErr = <-done
	}
	runErr := runCtx.Err()
	stop()
	duration := time.Since(started)
	if err := cleanupTestGroup(cmd); err != nil {
		return TestResult{}, err
	}
	exitCode := 0
	if waitErr != nil {
		var exit *exec.ExitError
		if errors.As(waitErr, &exit) {
			exitCode = exit.ExitCode()
		} else {
			exitCode = -1
		}
	}
	timedOut := ctx.Err() == nil && runErr == context.DeadlineExceeded && waitErr != nil
	canceled := ctx.Err() != nil
	if canceled {
		return TestResult{}, ctx.Err()
	}
	var receipt *domconv.TestReceipt
	if !grading && in.Kind == TestKindTest {
		if events != nil {
			receipt = goEvents(events, output, in.Filter)
		} else if wantJUnit {
			receipt = captureReport(reportDir)
		}
	}
	result := TestResult{
		Receipt:   receipt,
		Toolchain: toolchain, Kind: in.Kind, Target: relTarget, Filter: in.Filter,
		Command: spec.Display, ExitCode: exitCode,
		Passed: waitErr == nil && exitCode == 0, TimedOut: timedOut,
		// Do not disqualify a complete structured receipt when only the 32 KiB
		// console display buffer clipped verbose output.
		Truncated:  (events != nil && events.truncated) || (!receipt.Valid() && output.truncated),
		DurationMS: duration.Milliseconds(),
	}
	workspaceAfter, workspaceAfterErr := toolfs.WorkspaceDigest(resolvedRoot)
	result.testWorkspaceEvidence(workspaceBefore, workspaceAfter, workspaceBeforeErr, workspaceAfterErr)
	header := "$ " + spec.Display + "\n(cwd " + relTarget + ", timeout " + timeout.String() + ")\n"
	if in.Filter != "" {
		header += "filter " + in.Filter + "\n"
	}
	if kindNote := kindEvidenceNote(in.Kind); kindNote != "" {
		header += kindNote + "\n"
	}
	if timedOut {
		header += "test killed after the bounded timeout\n"
	}
	if result.WorkspaceSHA256 == "" {
		header += result.EvidenceReason + "\n"
	}
	if !grading && in.Kind == TestKindTest {
		if result.Truncated && result.EvidenceReason == "" {
			result.EvidenceReason = "test output was truncated; run a narrower check"
		}
		if receipt.Valid() {
			header += fmt.Sprintf("observed %d passed, %d failed (%s)\n", receipt.Passed, receipt.Failed, receipt.Protocol)
		} else if result.Passed && result.EvidenceReason == "" {
			result.EvidenceReason = "no complete test cases were observed; use a supported test runner or inspect the project CI report"
			header += result.EvidenceReason + "\n"
		}
	}
	rendered := strings.ReplaceAll(output.String(), temp, "$TEST_TEMP")
	if reportDir != "" {
		rendered = strings.ReplaceAll(rendered, reportDir, "$TEST_TEMP")
	}
	result.Output = header + rendered
	return result, nil
}

// kindEvidenceNote states what a non-test kind can prove. A typecheck, lint or
// build run is supporting evidence; only an actual test verifies behaviour.
func kindEvidenceNote(kind string) string {
	switch kind {
	case TestKindTypecheck, TestKindLint, TestKindBuild:
		return "this kind is supporting evidence only; it does not verify runtime behaviour"
	}
	return ""
}

// testWorkspaceEvidence exposes the workspace digest only when the tree was
// identical immediately before and after the test. A test that writes delivered
// project files (source, tests or fixtures) cannot verify the current tree.
func (r *TestResult) testWorkspaceEvidence(before, after string, beforeErr, afterErr error) {
	switch {
	case beforeErr != nil || afterErr != nil:
		r.EvidenceReason = "workspace digest was unavailable before or after the test; this run cannot verify the delivered project files"
	case before != after:
		r.WorkspaceChanged = true
		r.EvidenceReason = "the test changed project files; this run cannot verify the delivered project files"
	default:
		r.WorkspaceSHA256 = after
	}
}

// resolveNPMCommand avoids executing an arbitrary PATH shim inside the sandbox.
// The host resolves npm's own package entry point, then Node executes that exact
// script with the same credential-free environment as the rest of the test.
func resolveNPMCommand(ctx context.Context, npmPath, npmResolved, nodePath, temp string) ([]string, string, error) {
	roots := []string{npmPackageRoot(npmResolved)}
	// Agent launchers and version managers often put a shell shim before the
	// actual installation. Inspect other configured PATH entries on the host,
	// but never execute those shims inside the sandbox.
	for _, directory := range filepath.SplitList(os.Getenv("PATH")) {
		candidate := filepath.Join(directory, "npm")
		if candidate == npmPath {
			continue
		}
		resolved := resolveExecutable(candidate)
		if resolved == npmResolved {
			continue
		}
		roots = append(roots, npmPackageRoot(resolved))
	}
	queryCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(queryCtx, npmPath, "root", "-g")
	cmd.Dir = temp
	cmd.Env = append(commonTestEnv(temp), "PATH="+strings.Join([]string{filepath.Dir(nodePath), filepath.Dir(npmPath), "/usr/local/bin", "/opt/homebrew/bin", "/usr/bin", "/bin"}, ":"))
	if output, err := cmd.Output(); err == nil {
		roots = append([]string{filepath.Join(strings.TrimSpace(string(output)), "npm")}, roots...)
	}
	for _, root := range roots {
		if root == "" || root == "." || root == string(filepath.Separator) {
			continue
		}
		entry := filepath.Join(root, "bin", "npm-cli.js")
		info, err := os.Stat(entry)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		return []string{nodePath, entry}, root, nil
	}
	return nil, "", errors.New("npm CLI package could not be resolved safely")
}

func commonTestEnv(temp string) []string {
	return []string{
		"HOME=" + filepath.Join(temp, "home"),
		"TMPDIR=" + filepath.Join(temp, "tmp"),
		"TMP=" + filepath.Join(temp, "tmp"),
		"TEMP=" + filepath.Join(temp, "tmp"),
		"LANG=C", "LC_ALL=C", "TZ=UTC", "CI=1",
	}
}

// queryGoEnv resolves the local toolchain without inheriting the server
// environment, project env files, workspace hooks or network settings. The
// query runs in the private temp directory with a bounded timeout, so a broken
// host configuration cannot hang test evidence or fetch another toolchain.
func queryGoEnv(ctx context.Context, goPath, temp string) (string, string) {
	queryCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(queryCtx, goPath, "env", "GOROOT", "GOMODCACHE")
	// A hung toolchain process must not keep the evidence path open through an
	// inherited pipe after the context deadline kills it.
	cmd.WaitDelay = 2 * time.Second
	cmd.Dir = temp
	cmd.Env = []string{
		"PATH=/usr/bin:/bin",
		"HOME=" + filepath.Join(temp, "home"),
		"TMPDIR=" + filepath.Join(temp, "tmp"),
		"GOENV=off", "GOTOOLCHAIN=local", "GOPROXY=off", "GOSUMDB=off",
		"GOWORK=off", "GOFLAGS=", "GO111MODULE=",
		"LANG=C", "LC_ALL=C",
	}
	out, err := cmd.Output()
	if err != nil {
		return "", ""
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) < 2 {
		return "", ""
	}
	goroot := strings.TrimSpace(lines[0])
	modcache := strings.TrimSpace(lines[1])
	if goroot == "" {
		return "", ""
	}
	return filepath.Clean(goroot), filepath.Clean(modcache)
}

func resolveExecutable(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	if absolute, err := filepath.Abs(path); err == nil {
		return absolute
	}
	return path
}

func resolveNodeBinary(preferred string) string {
	candidates := []string{preferred}
	for _, directory := range filepath.SplitList(os.Getenv("PATH")) {
		candidates = append(candidates, filepath.Join(directory, "node"))
	}
	seen := map[string]bool{}
	for _, candidate := range candidates {
		resolved := resolveExecutable(candidate)
		if seen[resolved] || !isExecutableFile(resolved) {
			continue
		}
		seen[resolved] = true
		file, err := os.Open(resolved)
		if err != nil {
			continue
		}
		prefix := make([]byte, 2)
		n, readErr := io.ReadFull(file, prefix)
		closeErr := file.Close()
		if readErr == nil && closeErr == nil && n == 2 && string(prefix) != "#!" {
			return resolved
		}
	}
	return ""
}

func npmPackageRoot(resolved string) string {
	marker := string(filepath.Separator) + filepath.Join("node_modules", "npm")
	if index := strings.Index(resolved, marker); index >= 0 {
		return resolved[:index+len(marker)]
	}
	dir := filepath.Dir(resolved)
	for range 5 {
		if info, err := os.Stat(filepath.Join(dir, "package.json")); err == nil && info.Mode().IsRegular() {
			return dir
		}
		dir = filepath.Dir(dir)
	}
	return filepath.Dir(resolved)
}

func isExecutableFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode()&0111 != 0
}

// resolveTestTarget confines the target to an existing real directory below root.
func resolveTestTarget(root, target string) (string, string, error) {
	if target == "" {
		target = "."
	}
	if len(target) > 512 || !filepath.IsLocal(target) || pathscope.DeniedPath(target) {
		return "", "", errors.New("test target is outside the allowed project scope")
	}
	local := filepath.Clean(target)
	r, err := os.OpenRoot(root)
	if err != nil {
		return "", "", errors.New("source directory is unavailable")
	}
	defer r.Close()
	current := ""
	parts := []string{}
	if local != "." {
		parts = strings.Split(local, string(filepath.Separator))
	}
	for _, part := range parts {
		current = filepath.Join(current, part)
		info, err := r.Lstat(current)
		if err != nil {
			return "", "", errors.New("test target directory is unavailable")
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", "", errors.New("symbolic links are not supported")
		}
		if !info.IsDir() {
			return "", "", errors.New("test target is not a directory")
		}
	}
	return filepath.ToSlash(local), filepath.Join(root, local), nil
}

func cleanupTestGroup(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	pgid := cmd.Process.Pid
	members, err := proc.GroupMembers(pgid)
	if err != nil {
		return fmt.Errorf("could not verify the test process group: %w", err)
	}
	if len(members) == 0 {
		return nil
	}
	terminateTestGroup(cmd)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		members, err = proc.GroupMembers(pgid)
		if err != nil {
			return fmt.Errorf("could not verify the test process group: %w", err)
		}
		if len(members) == 0 {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("test process group %d still has live members %v; result is uncertain", pgid, members)
}

// BoundedBuffer keeps the first bytes of combined output for evidence.
type BoundedBuffer struct {
	mu        sync.Mutex
	buf       strings.Builder
	limit     int
	truncated bool
}

// NewBoundedBuffer creates a bounded output collector capped at limit bytes.
func NewBoundedBuffer(limit int) *BoundedBuffer { return &BoundedBuffer{limit: limit} }

type boundedBuffer = BoundedBuffer

func (b *BoundedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	remaining := b.limit - b.buf.Len()
	if remaining <= 0 {
		b.truncated = true
		return len(p), nil
	}
	if len(p) > remaining {
		b.buf.Write(p[:remaining])
		b.truncated = true
		return len(p), nil
	}
	b.buf.Write(p)
	return len(p), nil
}

func (b *BoundedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// SandboxSpec describes a sandboxed command launch policy.
type SandboxSpec = sandboxSpec

// PrepareCommandSandbox compiles the OS sandbox command prefix and env for spec.
func PrepareCommandSandbox(ctx context.Context, spec SandboxSpec) (sandbox.Plan, error) {
	return prepareCommandSandbox(ctx, spec)
}

// ConfigureProcess isolates a child command in its own process group.
func ConfigureProcess(cmd *exec.Cmd) error { return configureTestProcess(cmd) }

// TerminateGroup signals an owned child process group to stop.
func TerminateGroup(cmd *exec.Cmd) { terminateTestGroup(cmd) }

// CleanupGroup waits briefly and asserts no lingering members remain in cmd's process group.
func CleanupGroup(cmd *exec.Cmd) error { return cleanupTestGroup(cmd) }

// sandboxSpec and sandboxPlan are filled by the platform-specific sandbox
// implementation. A nil error means the OS boundary is actually available.
type sandboxSpec struct {
	Root      string
	Temp      string
	ReportDir string
	Toolchain toolchainSpec
	// ReadOnly forbids writes to Root and external paths (plan-only / parallel lock).
	ReadOnly bool
	// AllowLoopback permits 127.0.0.1/localhost inbound and outbound sockets
	// (e.g. httptest.NewServer and preview_page command servers).
	AllowLoopback bool
	// AllowTmp permits /tmp (/private/tmp) read/write/exec while denying /tmp/ssh-*.
	AllowTmp bool
	// AllowUserToolchains adds read-only user language toolchain directories
	// (~/.cargo, ~/.nvm, ~/.local/share/mise, etc.) for sandboxed project commands.
	AllowUserToolchains bool
	// ExtraWrites are exact approved outside roots a project-autonomous command
	// may write, plus this scope's IO outputs directory.
	ExtraWrites []string
	// ExtraReads are exact outside roots a command may read but never write,
	// such as this scope's read-only attachment inputs.
	ExtraReads []string
	// SensitiveReadOnly are exact outside project roots a command may read
	// (never write) while keeping sensitive files (.env, .git, keys) denied.
	SensitiveReadOnly []string
	// DenyWrites are exact paths that stay denied even when a parent subtree is
	// writable, such as the source repository's hooks and branch refs.
	DenyWrites []string
	// AllowSensitive lists exact sensitive file paths explicitly approved for
	// this single invocation (emitted after the default sensitive deny rules).
	AllowSensitive []string
}

type sandboxPlan = sandbox.Plan

func prepareSandbox(ctx context.Context, spec sandboxSpec) (sandboxPlan, error) {
	return sandbox.PrepareCommand(ctx, spec.Temp, buildSandboxPolicy(spec), spec.Toolchain.Env)
}

func prepareCommandSandbox(ctx context.Context, spec sandboxSpec) (sandboxPlan, error) {
	return prepareSandbox(ctx, spec)
}

func buildSandboxPolicy(spec sandboxSpec) sandbox.Policy {
	readRoots := []string{spec.Toolchain.GoRoot, spec.Toolchain.GoModCache, spec.Toolchain.NPMRoot, spec.Toolchain.NodePath}
	readRoots = append(readRoots, spec.Toolchain.ExecRoots...)
	readRoots = append(readRoots, spec.Toolchain.ReadRoots...)
	readRoots = append(readRoots, spec.ExtraReads...)
	readLiterals := append([]string{}, spec.ExtraReads...)
	readLiterals = append(readLiterals, spec.ExtraWrites...)
	execRoots := []string{spec.Toolchain.GoRoot, spec.Toolchain.NPMRoot, spec.Toolchain.NodePath}
	execRoots = append(execRoots, spec.Toolchain.ExecRoots...)
	if len(spec.Toolchain.Command) > 0 {
		readRoots = append(readRoots, spec.Toolchain.Command[0])
		execRoots = append(execRoots, spec.Toolchain.Command[0])
	}
	var projectRoots []string
	if spec.Root != "" {
		projectRoots = []string{spec.Root}
	}
	var alwaysWritable []string
	if spec.Temp != "" {
		alwaysWritable = append(alwaysWritable, spec.Temp)
	}
	if spec.ReportDir != "" {
		alwaysWritable = append(alwaysWritable, spec.ReportDir)
	}
	allowSensitiveRead := append([]string{}, spec.AllowSensitive...)
	var allowSensitiveWrite []string
	if !spec.ReadOnly {
		allowSensitiveWrite = append([]string{}, spec.AllowSensitive...)
	}
	return sandbox.Policy{
		ProjectRoots:           projectRoots,
		ReadRoots:              readRoots,
		ReadLiterals:           readLiterals,
		SensitiveReadOnlyRoots: spec.SensitiveReadOnly,
		WriteRoots:             spec.ExtraWrites,
		AlwaysWritableRoots:    alwaysWritable,
		ExecRoots:              execRoots,
		DenyWrites:             spec.DenyWrites,
		AllowSensitiveRead:     allowSensitiveRead,
		AllowSensitiveWrite:    allowSensitiveWrite,
		ReadOnly:               spec.ReadOnly,
		AllowTmp:               spec.AllowTmp,
		AllowUserToolchains:    spec.AllowUserToolchains,
		AllowLoopback:          spec.AllowLoopback,
	}
}
