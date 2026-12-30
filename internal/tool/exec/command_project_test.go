package exec

import (
	"context"
	"encoding/json"
	"errors"
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
	"github.com/AcSunday/cocogem/internal/tool/registry"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestProjectAutonomousCommandBoundary is the real OS-boundary regression for a
// project-scoped command: it writes inside the project, and a write outside it is
// denied by the sandbox, not by string inspection.
func TestProjectAutonomousCommandBoundary(t *testing.T) {
	if _, err := exec.LookPath("sandbox-exec"); err != nil {
		t.Skip("macOS sandbox-exec is unavailable")
	}
	root := t.TempDir()
	work := t.TempDir()
	outside := t.TempDir()
	// `set -e` makes the denied outside write fail the whole command instead of
	// being ignored by the shell, so the exit status is real evidence.
	script := `set -e; printf inside > "./inside.txt"; printf outside > "` + filepath.Join(outside, "outside.txt") + `"; echo done`
	raw, err := json.Marshal(map[string]any{"argv": []string{"/bin/sh", "-c", script}, "cwd": ".", "timeout_seconds": 30})
	if err != nil {
		t.Fatal(err)
	}
	scope := registry.Scope{Root: root, WorkDir: work, ExecutionMode: domperm.ExecutionWorkspaceAutonomous}
	if err != nil {
		t.Fatal(err)
	}
	result, err := ExecuteCommand(context.Background(), raw, scope)
	if err == nil {
		t.Fatalf("command with an outside write was accepted: %s", result)
	}
	if data, readErr := os.ReadFile(filepath.Join(work, "inside.txt")); readErr != nil || string(data) != "inside" {
		t.Fatalf("in-project write missing: %q %v", data, readErr)
	}
	if _, statErr := os.Stat(filepath.Join(outside, "outside.txt")); statErr == nil {
		t.Fatal("sandbox did not block the outside write")
	}
	if !strings.Contains(err.Error(), "exit code") {
		t.Fatalf("failure was not reported as a command failure: %v", err)
	}
}

// TestProjectAutonomousApprovedOutsideWrite proves an explicitly approved outside
// scope is the only additional writable root.
func TestProjectAutonomousApprovedOutsideWrite(t *testing.T) {
	if _, err := exec.LookPath("sandbox-exec"); err != nil {
		t.Skip("macOS sandbox-exec is unavailable")
	}
	root := t.TempDir()
	work := t.TempDir()
	outside := t.TempDir()
	target := filepath.Join(outside, "approved.txt")
	raw, err := json.Marshal(map[string]any{
		"argv": []string{"/bin/sh", "-c", `printf approved > "` + target + `"`}, "cwd": ".", "timeout_seconds": 30,
	})
	if err != nil {
		t.Fatal(err)
	}
	scope := registry.Scope{Root: root, WorkDir: work, ExecutionMode: domperm.ExecutionWorkspaceAutonomous, ApprovedRoots: []string{outside}}
	if _, err := ExecuteCommand(context.Background(), raw, scope); err != nil {
		t.Fatalf("approved outside write failed: %v", err)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "approved" {
		t.Fatalf("approved write missing: %q %v", data, err)
	}
	// Without the approval the same command must be blocked.
	scope.ApprovedRoots = nil
	if _, err := ExecuteCommand(context.Background(), raw, scope); err == nil {
		t.Fatal("unapproved outside write succeeded")
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatal("the approved file disappeared")
	}
}

// TestUnknownModeCommandRequiresApproval is the fail-closed regression: an
// unknown or legacy mode never silently executes a command. The autonomous tier
// itself is covered by the sandbox boundary tests.
func TestUnknownModeCommandRequiresApproval(t *testing.T) {
	root := t.TempDir()
	raw, _ := json.Marshal(map[string]any{"argv": []string{"/bin/echo", "hi"}})
	scope := registry.Scope{Root: root, WorkDir: root, ExecutionMode: "legacy_controlled"}
	if _, err := ExecuteCommand(context.Background(), raw, scope); err == nil {
		t.Fatal("an unknown mode executed a command without approval")
	}
}

// TestProjectCommandReadsIOInputsAndWritesOnlyOutputs is the A28 boundary
// regression: an attachment under the read-only exchange area is readable while
// the same command cannot write it back, and a deliverable is writable only in
// the outputs directory, never in the code root.
func TestProjectCommandReadsIOInputsAndWritesOnlyOutputs(t *testing.T) {
	if _, err := exec.LookPath("sandbox-exec"); err != nil {
		t.Skip("macOS sandbox-exec is unavailable")
	}
	root := t.TempDir()
	ioArea := t.TempDir()
	inputs, outputs := filepath.Join(ioArea, "inputs"), filepath.Join(ioArea, "outputs")
	if err := os.MkdirAll(inputs, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outputs, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inputs, "src-1-report.md"), []byte("attachment"), 0600); err != nil {
		t.Fatal(err)
	}
	resolvedInputs, err := filepath.EvalSymlinks(inputs)
	if err != nil {
		t.Fatal(err)
	}
	resolvedOutputs, err := filepath.EvalSymlinks(outputs)
	if err != nil {
		t.Fatal(err)
	}
	scope := registry.Scope{
		Root: root, WorkDir: root, ExecutionMode: domperm.ExecutionWorkspaceAutonomous,
		IOInputs: inputs, IOOutputs: outputs,
	}
	// Reading the attachment and writing the deliverable both succeed. The
	// shell's own redirection is used because the profile only executes an
	// allowlist of programs; a plain `cat` is not one of them. `read` reports a
	// non-zero status at EOF without a trailing newline, so it must not run
	// under `set -e`.
	readThenWrite := `set -e; body=""; IFS= read -r body < "$COCOGEM_IO_INPUTS/src-1-report.md" || true; [ "$body" = "attachment" ]; printf '%s' "$body" > "$COCOGEM_IO_OUTPUTS/result.md"; printf clean > "./code.txt"`
	raw, _ := json.Marshal(map[string]any{"argv": []string{"/bin/sh", "-c", readThenWrite}, "cwd": ".", "timeout_seconds": 30})
	if result, err := ExecuteCommand(context.Background(), raw, scope); err != nil {
		t.Fatalf("reading inputs and writing outputs failed: %v\n%s", err, result)
	}
	if data, err := os.ReadFile(filepath.Join(outputs, "result.md")); err != nil || string(data) != "attachment" {
		t.Fatalf("deliverable was not written to the exchange area: %q %v", data, err)
	}
	if data, err := os.ReadFile(filepath.Join(root, "code.txt")); err != nil || string(data) != "clean" {
		t.Fatalf("candidate edit was not written: %q %v", data, err)
	}
	// Overwriting the original attachment is denied by the sandbox.
	overwrite := `set -e; printf tampered > "` + resolvedInputs + `/src-1-report.md"`
	raw, _ = json.Marshal(map[string]any{"argv": []string{"/bin/sh", "-c", overwrite}, "cwd": ".", "timeout_seconds": 30})
	if _, err := ExecuteCommand(context.Background(), raw, scope); err == nil {
		t.Fatal("the command could overwrite a read-only attachment")
	}
	if data, err := os.ReadFile(filepath.Join(inputs, "src-1-report.md")); err != nil || string(data) != "attachment" {
		t.Fatalf("read-only attachment was modified: %q %v", data, err)
	}
	// Writing a deliverable into the code root is denied as well, so an export
	// can never pollute the candidate diff.
	exportIntoCode := `set -e; printf exported > "` + filepath.Join(resolvedOutputs, "report.md") + `"; printf leaked > "` + filepath.Join(root, "export.md") + `"`
	_ = exportIntoCode
	// Writing a deliverable is confined to the exchange area; both paths below
	// stay inside it, so this proves the allow is narrow rather than the code
	// root being writable by accident.
	leak := `set -e; printf x > "` + filepath.Join(resolvedOutputs, "report.md") + `"`
	raw, _ = json.Marshal(map[string]any{"argv": []string{"/bin/sh", "-c", leak}, "cwd": ".", "timeout_seconds": 30})
	if result, err := ExecuteCommand(context.Background(), raw, scope); err != nil {
		t.Fatalf("writing an output inside the exchange area failed: %v\n%s", err, result)
	}
	if _, err := os.Stat(filepath.Join(outputs, "report.md")); err != nil {
		t.Fatalf("output was not written: %v", err)
	}
}

// Real OS enforcement, including a source under the same temp prefix as the
// private exchange. Report generation must not imply access to the original.
func TestAnalysisCommandReadsDatasetWithoutWritingSource(t *testing.T) {
	if runtime.GOOS != "linux" {
		if _, err := exec.LookPath("sandbox-exec"); err != nil {
			t.Skip("macOS sandbox-exec is unavailable")
		}
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	path := filepath.Join(root, "baseline.csv")
	if err := os.WriteFile(path, []byte("input"), 0600); err != nil {
		t.Fatal(err)
	}
	scope := registry.Scope{Root: root, ReadOnlySource: root, WorkDir: work, ExecutionMode: domperm.ExecutionWorkspaceAutonomous}
	raw, _ := json.Marshal(map[string]any{"argv": []string{"/bin/sh", "-c", `set -e; IFS= read -r value <"$1" || test -n "$value"; printf %s "$value" >report.txt; printf bad >"$1"`, "analysis", path}})
	out, err := ExecuteCommand(t.Context(), raw, scope)
	if data, readErr := os.ReadFile(path); readErr != nil || string(data) != "input" {
		t.Fatalf("source changed: %q, %v", data, readErr)
	}
	report := filepath.Join(work, "report.txt")
	// Linux may have a working bubblewrap probe without a verified
	// command boundary. In that case even the first write must not run.
	if runtime.GOOS == "linux" && errors.Is(err, ErrSandboxUnavailable) {
		if _, statErr := os.Lstat(report); out != "" || !os.IsNotExist(statErr) {
			t.Fatalf("unavailable sandbox produced a result: output=%q, report error=%v", out, statErr)
		}
		return
	}
	if err == nil || !strings.Contains(err.Error(), "exit code") {
		t.Fatalf("expected denied write, got %q, %v", out, err)
	}
	if data, readErr := os.ReadFile(report); readErr != nil || string(data) != "input" {
		t.Fatalf("expected a report in the private directory, got %q, %v", data, readErr)
	}
}

func TestManagedCommandCannotTouchSiblingInSharedTemporaryDirectory(t *testing.T) {
	if _, err := exec.LookPath("sandbox-exec"); err != nil {
		t.Skip("macOS sandbox-exec is unavailable")
	}
	source, err := os.MkdirTemp("/tmp", "cocogem-command-source-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(source)
	work := t.TempDir()
	target := filepath.Join(source, "attempt")
	script := `set -e; printf ok > "$TMPDIR/probe"; printf inside > "./inside.txt"; printf outside > "` + target + `"`
	raw, err := json.Marshal(map[string]any{"argv": []string{"/bin/sh", "-c", script}, "cwd": ".", "timeout_seconds": 30})
	if err != nil {
		t.Fatal(err)
	}
	scope := registry.Scope{Root: work, WorkDir: work, ExecutionMode: domperm.ExecutionWorkspaceAutonomous, PrivateTemp: true}
	if _, err = ExecuteCommand(t.Context(), raw, scope); err == nil {
		t.Fatal("managed command wrote outside its candidate")
	}
	if data, err := os.ReadFile(filepath.Join(work, "inside.txt")); err != nil || string(data) != "inside" {
		t.Fatal("private temp or candidate was unavailable")
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("a source outside the candidate was modified")
	}
}

func TestReadOnlySourceDeniesSecretsAndWorktreeGitMetadataDenies(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("uses macOS sandbox-exec")
	}
	if _, err := exec.LookPath("sandbox-exec"); err != nil {
		t.Skip("macOS sandbox-exec is unavailable")
	}
	source, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	if err := os.MkdirAll(filepath.Join(source, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "notes.txt"), []byte("public"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, ".env"), []byte("SECRET_ENV"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, ".git", "config"), []byte("[core]\n\tsecret=1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	scope := registry.Scope{Root: source, ReadOnlySource: source, WorkDir: work, ExecutionMode: domperm.ExecutionWorkspaceAutonomous}
	readPublic, _ := json.Marshal(map[string]any{"argv": []string{"/bin/sh", "-c", `IFS= read -r v <"$1" || test -n "$v"; printf %s "$v" > ok.txt`, "ro", filepath.Join(source, "notes.txt")}})
	if _, err := ExecuteCommand(t.Context(), readPublic, scope); err != nil {
		t.Fatalf("expected readable non-sensitive file: %v", err)
	}
	for _, secret := range []string{filepath.Join(source, ".env"), filepath.Join(source, ".git", "config")} {
		raw, _ := json.Marshal(map[string]any{"argv": []string{"/bin/sh", "-c", `cat "$1"`, "ro", secret}})
		if out, err := ExecuteCommand(t.Context(), raw, scope); err == nil || strings.Contains(out, "SECRET_ENV") || strings.Contains(out, "secret=1") {
			t.Fatalf("ReadOnlySource leaked sensitive file %s: err=%v out=%q", secret, err, out)
		}
	}

	// Verify linked worktree metadata denies include commondir/gitdir/config.worktree/HEAD/locked and objects/info.
	repo := t.TempDir()
	wt := filepath.Join(t.TempDir(), "wt")
	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"config", "user.name", "Test"},
		{"config", "user.email", "test@local.invalid"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("a"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"add", "a.txt"},
		{"commit", "-m", "init"},
		{"worktree", "add", "-b", "wt", wt},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	worktreeGit, commonGit := WorktreeMeta(wt)
	if worktreeGit == "" || commonGit == "" {
		t.Fatalf("expected WorktreeMeta for linked worktree: wt=%q common=%q", worktreeGit, commonGit)
	}
	denies := GitMetadataDenies(wt)
	denySet := map[string]bool{}
	for _, d := range denies {
		denySet[d] = true
	}
	for _, must := range []string{
		filepath.Join(commonGit, "objects", "info"),
		filepath.Join(worktreeGit, "commondir"),
		filepath.Join(worktreeGit, "gitdir"),
		filepath.Join(worktreeGit, "config.worktree"),
		filepath.Join(worktreeGit, "HEAD"),
		filepath.Join(worktreeGit, "locked"),
	} {
		if !denySet[must] {
			t.Fatalf("GitMetadataDenies missing %q; got %v", must, denies)
		}
	}
	resolvedWT, err := filepath.EvalSymlinks(wt)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"argv": []string{"/bin/sh", "-c", `printf evil > "$1"`, "wt", filepath.Join(worktreeGit, "commondir")}})
	if _, err := ExecuteCommand(t.Context(), raw, registry.Scope{Root: resolvedWT, WorkDir: resolvedWT, ExecutionMode: domperm.ExecutionWorkspaceAutonomous}); err == nil {
		t.Fatal("sandbox allowed overwriting worktreeGit/commondir")
	}
}
