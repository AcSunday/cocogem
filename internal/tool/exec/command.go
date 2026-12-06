package exec

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	osexec "os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
	"github.com/AcSunday/cocogem/internal/tool/registry"
)

type commandOutput struct {
	mu        sync.Mutex
	data      bytes.Buffer
	truncated bool
}

func (o *commandOutput) Write(data []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	left := (48 << 10) - o.data.Len()
	if len(data) > left {
		o.truncated = true
		_, _ = o.data.Write(data[:max(left, 0)])
	} else {
		_, _ = o.data.Write(data)
	}
	return len(data), nil
}

// ExecuteCommand executes one argv command either inside the OS sandbox
// (workspace_autonomous / approved scope) or directly (full_access).
func ExecuteCommand(ctx context.Context, raw json.RawMessage, scope registry.Scope) (string, error) {
	switch scope.ExecutionMode {
	case domperm.ExecutionFullAccess:
	case domperm.ExecutionWorkspaceAutonomous:
		return executeProjectCommand(ctx, raw, scope)
	default:
		if !scope.ApprovedCommand {
			return "", errors.New("command execution requires an approved scope")
		}
		if scope.WorkDir == "" {
			scope.WorkDir = scope.Root
		}
		return executeProjectCommand(ctx, raw, scope)
	}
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
	dir := scope.WorkDir
	if dir == "" {
		dir = scope.Root
	}
	if dir == "" {
		dir = os.TempDir()
	}
	if cwd := strings.TrimSpace(in.CWD); cwd != "" && cwd != "." {
		if filepath.IsAbs(cwd) {
			dir = filepath.Clean(cwd)
		} else {
			dir = filepath.Clean(filepath.Join(dir, cwd))
		}
	}
	info, statErr := os.Stat(dir)
	if statErr != nil || !info.IsDir() {
		return "", errors.New("command working directory is unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(in.Timeout)*time.Second)
	defer cancel()
	cmd := osexec.CommandContext(ctx, in.Argv[0], in.Argv[1:]...)
	cmd.Dir = dir
	if err := configureTestProcess(cmd); err != nil {
		return "", err
	}
	cmd.Cancel = func() error { terminateTestGroup(cmd); return nil }
	output := &commandOutput{}
	cmd.Stdout, cmd.Stderr = output, output
	started := domid.Now()
	runErr := cmd.Run()
	cleanupErr := cleanupTestGroup(cmd)
	exitCode := -1
	if cmd.ProcessState != nil {
		exitCode = cmd.ProcessState.ExitCode()
	}
	output.mu.Lock()
	text, truncated := output.data.String(), output.truncated
	output.mu.Unlock()
	record := struct {
		Argv        []string `json:"argv"`
		CWD         string   `json:"cwd"`
		Started     string   `json:"started_at"`
		Finished    string   `json:"finished_at"`
		ExitCode    int      `json:"exit_code"`
		TimedOut    bool     `json:"timed_out"`
		Output      string   `json:"output"`
		Truncated   bool     `json:"truncated"`
		Observation string   `json:"observation"`
	}{in.Argv, cmd.Dir, started, domid.Now(), exitCode, ctx.Err() != nil, strings.ToValidUTF8(text, ""), truncated, "host_observed_exit; external_effects=unknown; process_group_only"}
	if runErr != nil && exitCode == -1 {
		record.Output += "\n" + runErr.Error()
	}
	if cleanupErr != nil {
		record.Observation = "process_group_stop=uncertain; external_effects=unknown"
		record.Output += "\n" + cleanupErr.Error()
	}
	encoded, _ := json.Marshal(record)
	source, err := scope.Capture(domconv.Source{Kind: "command", Title: in.Argv[0], Content: string(encoded), ExitCode: exitCode, TimedOut: record.TimedOut, Truncated: truncated, CapturedAt: domid.Now()})
	if err != nil {
		return "", err
	}
	result := map[string]any{"source_id": source.ID, "exit_code": exitCode, "timed_out": record.TimedOut, "cwd": cmd.Dir, "output": record.Output, "truncated": truncated, "external_effects": "unknown"}
	encoded, err = json.Marshal(result)
	return string(encoded), err
}
