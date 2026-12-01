package execution

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGitCloneUsesIndependentCandidateAndPreservesSource(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is unavailable")
	}
	db, root, run := executionFixture(t)
	home := t.TempDir()
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = []string{
			"PATH=" + os.Getenv("PATH"), "HOME=" + home,
			"GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0",
		}
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, output)
		}
		return strings.TrimSpace(string(output))
	}
	git(root, "init", "--quiet")
	git(root, "add", "--", "main.txt")
	git(root, "-c", "user.name=Cocogem Test", "-c", "user.email=cocogem@example.invalid", "commit", "--quiet", "-m", "baseline")
	base := git(root, "rev-parse", "HEAD")
	before := snapshotRegularFiles(t, root)

	manager := New(db, filepath.Join(t.TempDir(), "executions"), "owner")
	candidate, err := manager.Prepare(t.Context(), run)
	if err != nil {
		t.Fatal(err)
	}
	if candidate.Kind != "git_worktree" || candidate.BaseRevision != base {
		t.Fatalf("candidate base = %+v, want %s", candidate, base)
	}
	// A worktree shares the source object pool; its .git is a file that points
	// back at the source repository's worktree metadata.
	gitInfo, err := os.Lstat(filepath.Join(candidate.Path, ".git"))
	if err != nil || gitInfo.IsDir() {
		t.Fatalf("candidate .git is not a worktree pointer: %v, %v", gitInfo, err)
	}
	if filepath.Clean(candidate.Path) == filepath.Clean(root) {
		t.Fatal("candidate reused the source directory")
	}

	sourceFiles := regularFileInfo(t, root)
	candidateFiles := regularFileInfo(t, candidate.Path)
	for sourcePath, sourceInfo := range sourceFiles {
		for candidatePath, candidateInfo := range candidateFiles {
			if os.SameFile(sourceInfo, candidateInfo) {
				t.Fatalf("hard-linked source and candidate files: %s and %s", sourcePath, candidatePath)
			}
		}
	}
	statusBefore := git(root, "status", "--porcelain")

	if err := os.WriteFile(filepath.Join(candidate.Path, "candidate.txt"), []byte("candidate only"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "candidate.txt")); !os.IsNotExist(err) {
		t.Fatalf("candidate file leaked into source: %v", err)
	}
	if got := git(root, "rev-parse", "HEAD"); got != base {
		t.Fatalf("source HEAD changed: %s -> %s", base, got)
	}
	if got := git(root, "status", "--porcelain"); got != statusBefore {
		t.Fatalf("source worktree changed: %q -> %q", statusBefore, got)
	}
	after := snapshotRegularFiles(t, root)
	for path, sum := range before {
		if path == filepath.ToSlash(filepath.Join(".git", "index")) {
			continue
		}
		if after[path] != sum {
			t.Fatalf("source file changed during clone: %s", path)
		}
	}
}

func TestCommitAppliedPathsScopedAndPreservesUnrelatedWork(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is unavailable")
	}
	db, root, _ := executionFixture(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	runGit := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = []string{
			"PATH=" + os.Getenv("PATH"),
			"HOME=" + home,
			"GIT_CONFIG_NOSYSTEM=1",
			"GIT_TERMINAL_PROMPT=0",
		}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return strings.TrimSpace(string(out))
	}
	if err := os.WriteFile(filepath.Join(root, "to_delete.txt"), []byte("remove me\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "unrelated_staged.txt"), []byte("orig staged\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "unrelated_unstaged.txt"), []byte("orig unstaged\n"), 0600); err != nil {
		t.Fatal(err)
	}
	runGit(root, "init", "--quiet")
	runGit(root, "config", "user.name", "Test Dev")
	runGit(root, "config", "user.email", "dev@example.invalid")
	runGit(root, "add", ".")
	runGit(root, "commit", "--quiet", "-m", "initial")

	// Unrelated user edits in the working tree and index.
	if err := os.WriteFile(filepath.Join(root, "unrelated_staged.txt"), []byte("user staged edit\n"), 0600); err != nil {
		t.Fatal(err)
	}
	runGit(root, "add", "--", "unrelated_staged.txt")
	if err := os.WriteFile(filepath.Join(root, "unrelated_unstaged.txt"), []byte("user unstaged edit\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "unrelated_untracked.txt"), []byte("user untracked\n"), 0600); err != nil {
		t.Fatal(err)
	}

	// Task-applied changes: modify main.txt, add nested file, delete to_delete.txt.
	if err := os.WriteFile(filepath.Join(root, "main.txt"), []byte("updated by task\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "nested", "added.txt"), []byte("new file\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "to_delete.txt")); err != nil {
		t.Fatal(err)
	}

	manager := New(db, filepath.Join(t.TempDir(), "executions"), "owner")
	sha, err := manager.CommitAppliedPaths(t.Context(), root, []string{"main.txt", "nested/added.txt", "to_delete.txt"}, "Accept task changes\n\nCocogem-Task: task-1")
	if err != nil {
		t.Fatalf("CommitAppliedPaths: %v", err)
	}
	if sha == "" {
		t.Fatal("expected non-empty commit SHA")
	}

	// Commit contains ONLY the 3 applied paths.
	committed := runGit(root, "show", "--name-status", "--format=", "HEAD")
	for _, want := range []string{"M\tmain.txt", "A\tnested/added.txt", "D\tto_delete.txt"} {
		if !strings.Contains(committed, want) {
			t.Fatalf("HEAD commit missing %q:\n%s", want, committed)
		}
	}
	for _, forbid := range []string{"unrelated_staged.txt", "unrelated_unstaged.txt", "unrelated_untracked.txt"} {
		if strings.Contains(committed, forbid) {
			t.Fatalf("HEAD commit leaked unrelated file %q:\n%s", forbid, committed)
		}
	}

	// Unrelated staged, unstaged, and untracked files remain untouched.
	if got := runGit(root, "diff", "--cached", "--name-only"); got != "unrelated_staged.txt" {
		t.Fatalf("staged files = %q, want unrelated_staged.txt", got)
	}
	if got := runGit(root, "diff", "--name-only"); got != "unrelated_unstaged.txt" {
		t.Fatalf("unstaged files = %q, want unrelated_unstaged.txt", got)
	}
	if got := runGit(root, "ls-files", "--others", "--exclude-standard"); got != "unrelated_untracked.txt" {
		t.Fatalf("untracked files = %q, want unrelated_untracked.txt", got)
	}
}

func TestCommitAppliedPathsNonGitDirectoryIsNoOp(t *testing.T) {
	db, root, _ := executionFixture(t)
	manager := New(db, filepath.Join(t.TempDir(), "executions"), "owner")
	sha, err := manager.CommitAppliedPaths(t.Context(), root, []string{"main.txt"}, "No-op commit")
	if err != nil {
		t.Fatalf("CommitAppliedPaths on non-git dir: %v", err)
	}
	if sha != "" {
		t.Fatalf("expected empty sha for non-git dir, got %q", sha)
	}
}

func snapshotRegularFiles(t *testing.T, root string) map[string]string {
	t.Helper()
	result := map[string]string{}
	if err := filepath.WalkDir(root, func(path string, item fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if item.IsDir() || item.Type()&os.ModeSymlink != 0 {
			return nil
		}
		info, err := item.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		hash := sha256.New()
		_, copyErr := io.Copy(hash, file)
		closeErr := file.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		result[filepath.ToSlash(relative)] = hex.EncodeToString(hash.Sum(nil))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return result
}

func regularFileInfo(t *testing.T, root string) map[string]os.FileInfo {
	t.Helper()
	result := map[string]os.FileInfo{}
	if err := filepath.WalkDir(root, func(path string, item fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if item.IsDir() || item.Type()&os.ModeSymlink != 0 {
			return nil
		}
		info, err := item.Info()
		if err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			result[path] = info
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return result
}
