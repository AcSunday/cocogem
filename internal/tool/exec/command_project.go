package exec

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/AcSunday/cocogem/internal/security/pathscope"
	toolfs "github.com/AcSunday/cocogem/internal/tool/fs"
	"github.com/AcSunday/cocogem/internal/tool/registry"
)

// executeProjectCommand runs one argv under the OS sandbox with writes confined to
// the project's working directory (and any explicitly approved scope), reads
// limited to the runtime trees plus those roots, and secret paths denied. The
// argv itself is never passed through a shell.
func executeProjectCommand(ctx context.Context, raw json.RawMessage, scope registry.Scope) (string, error) {
	var in struct {
		Argv    []string `json:"argv"`
		CWD     string   `json:"cwd"`
		Timeout int      `json:"timeout_seconds"`
	}
	if err := registry.Decode(raw, &in); err != nil {
		return "", err
	}
	if len(in.Argv) == 0 || len(in.Argv) > 128 || in.Argv[0] == "" {
		return "", errors.New("argv must contain an executable and at most 128 arguments")
	}
	for _, arg := range in.Argv {
		if strings.ContainsRune(arg, 0) {
			return "", errors.New("command arguments cannot contain NUL")
		}
	}
	if in.Timeout == 0 {
		in.Timeout = 120
	}
	if in.Timeout < 1 || in.Timeout > 600 {
		return "", errors.New("command timeout must be between 1 and 600 seconds")
	}
	workDir := scope.WorkDir
	if workDir == "" {
		workDir = scope.Root
	}
	if workDir == "" {
		return "", errors.New("no task working directory is bound")
	}
	r, local, err := toolfs.OpenPath(workDir, in.CWD)
	if err != nil {
		return "", err
	}
	r.Close()
	absWork, err := filepath.Abs(workDir)
	if err != nil {
		return "", errors.New("task working directory is unavailable")
	}
	// Seatbelt matches real paths; a /var -> /private/var temp dir must be
	// resolved or the cwd itself is denied.
	if resolved, err := filepath.EvalSymlinks(absWork); err == nil {
		absWork = resolved
	}
	temp, err := os.MkdirTemp("", "cocogem-command-*")
	if err != nil {
		return "", errors.New("could not create a private command directory")
	}
	defer os.RemoveAll(temp)
	if resolved, err := filepath.EvalSymlinks(temp); err == nil {
		temp = resolved
	}
	env := commandEnv(temp)
	// The exchange area is orthogonal to the code root: inputs are readable,
	// outputs are writable, and both absolute paths are exported so a command
	// never resolves an attachment relative to the candidate tree.
	// Seatbelt matches real paths, so a /var -> /private/var exchange directory
	// must be resolved for both the sandbox rule and the exported variable.
	ioInputs, ioOutputs := "", ""
	if scope.IOInputs != "" {
		if resolved, err := filepath.EvalSymlinks(scope.IOInputs); err == nil {
			ioInputs = resolved
			env = append(env, "COCOGEM_IO_INPUTS="+resolved)
			env = append(env, "COCOGEM_IO_DIR="+filepath.Dir(resolved))
		}
	}
	if scope.IOOutputs != "" {
		if resolved, err := filepath.EvalSymlinks(scope.IOOutputs); err == nil {
			ioOutputs = resolved
			env = append(env, "COCOGEM_IO_OUTPUTS="+resolved)
			if ioInputs == "" {
				env = append(env, "COCOGEM_IO_DIR="+filepath.Dir(resolved))
			}
		}
	}
	spec := sandboxSpec{
		Root:                absWork,
		Temp:                temp,
		ReadOnly:            scope.ReadOnly,
		AllowLoopback:       true,
		AllowTmp:            !scope.PrivateTemp,
		AllowUserToolchains: true,
		Toolchain:           PreviewCommandToolchain(in.Argv, env),
	}
	if scope.ReadOnlySource != "" {
		source, err := filepath.EvalSymlinks(scope.ReadOnlySource)
		if err != nil || !filepath.IsAbs(source) || pathscope.ScopeContains(source, absWork) {
			return "", errors.New("analysis requires a separate exchange directory")
		}
		spec.SensitiveReadOnly = append(spec.SensitiveReadOnly, source)
		spec.DenyWrites = append(spec.DenyWrites, source)
		spec.AllowTmp = false
	}
	// A linked worktree's per-worktree git dir and shared object store must be
	// writable so git status/add/diff can lock the index and write objects, while
	// hooks, config, refs/heads and packed-refs stay write-denied in the source repo.
	if worktreeGit, commonGit := WorktreeMeta(absWork); worktreeGit != "" {
		spec.ExtraWrites = append(spec.ExtraWrites, worktreeGit)
		if commonGit != "" {
			spec.ExtraReads = append(spec.ExtraReads, commonGit)
			spec.ExtraWrites = append(spec.ExtraWrites, filepath.Join(commonGit, "objects"))
		}
		spec.DenyWrites = append(spec.DenyWrites, GitMetadataDenies(absWork)...)
	}
	// Attachment inputs are read-only; collected deliverables are a separate
	// writable root. Neither one widens the code root.
	if ioInputs != "" {
		spec.ExtraReads = append(spec.ExtraReads, ioInputs)
	}
	if ioOutputs != "" {
		spec.ExtraWrites = append(spec.ExtraWrites, ioOutputs)
	}
	for _, approved := range scope.ApprovedRoots {
		// An approved outside write target widens exactly that root, resolved to
		// its real path like every other sandbox path.
		resolved := approved
		if real, err := filepath.EvalSymlinks(approved); err == nil {
			resolved = real
		}
		spec.ExtraWrites = append(spec.ExtraWrites, resolved)
		if pathscope.SensitivePath(resolved) || pathscope.DeniedPath(resolved) {
			spec.AllowSensitive = append(spec.AllowSensitive, resolved)
		}
	}
	plan, err := prepareCommandSandbox(ctx, spec)
	if err != nil {
		return "", err
	}
	argv := append(append([]string{}, plan.Prefix...), in.Argv...)
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(in.Timeout)*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, argv[0], argv[1:]...)
	cmd.Dir = filepath.Join(absWork, local)
	cmd.Env = spec.Toolchain.Env
	output := &boundedBuffer{limit: maxTestOutputBytes}
	cmd.Stdout, cmd.Stderr = output, output
	if err := configureTestProcess(cmd); err != nil {
		return "", err
	}
	started := time.Now()
	if err := cmd.Start(); err != nil {
		return "", errors.New("command could not start")
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var waitErr error
	select {
	case waitErr = <-done:
	case <-runCtx.Done():
		terminateTestGroup(cmd)
		waitErr = <-done
	}
	_ = cleanupTestGroup(cmd)
	exitCode := -1
	if cmd.ProcessState != nil {
		exitCode = cmd.ProcessState.ExitCode()
	}
	record := struct {
		Argv     []string `json:"argv"`
		CWD      string   `json:"cwd"`
		ExitCode int      `json:"exit_code"`
		Output   string   `json:"output"`
		Duration int64    `json:"duration_ms"`
	}{Argv: in.Argv, CWD: filepath.Join(absWork, local), ExitCode: exitCode, Output: output.String(), Duration: time.Since(started).Milliseconds()}
	encoded, err := json.Marshal(record)
	if err != nil {
		return "", errors.New("could not encode the command receipt")
	}
	if waitErr != nil {
		return string(encoded), errors.New("command failed with exit code " + itoa(exitCode))
	}
	return string(encoded), nil
}

// commandEnv is a credential-free environment for a sandboxed project command.
func commandEnv(temp string) []string {
	return []string{
		"PATH=/usr/local/bin:/opt/homebrew/bin:/usr/bin:/bin:/usr/sbin:/sbin",
		"HOME=" + temp, "TMPDIR=" + temp,
		"GOCACHE=" + filepath.Join(temp, "gocache"), "GOPATH=" + filepath.Join(temp, "gopath"),
		"npm_config_cache=" + filepath.Join(temp, "npm-cache"),
	}
}

func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	negative := value < 0
	if negative {
		value = -value
	}
	digits := []byte{}
	for value > 0 {
		digits = append([]byte{byte('0' + value%10)}, digits...)
		value /= 10
	}
	if negative {
		return "-" + string(digits)
	}
	return string(digits)
}
