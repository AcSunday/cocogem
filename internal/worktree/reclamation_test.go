package worktree

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func writeFixture(t *testing.T, dir, name, data string) {
	t.Helper()
	file := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestReclamationVerifiesCopiesWithoutEcosystemNames(t *testing.T) {
	fx, p, dir := deliveryFixture(t)
	const file = "ignored_dir/laboratory/nonstandard-output"
	writeFixture(t, dir, file, "generated")
	writeFixture(t, p.Root, file, "different")
	if clean, _, _ := fx.manager.CleanupDeliveredPR(t.Context(), p); clean {
		t.Fatal("lost unique bytes")
	}
	writeFixture(t, p.Root, file, "generated")
	if clean, deleted, err := fx.manager.CleanupDeliveredPR(t.Context(), p); err != nil || !clean || !deleted {
		t.Fatalf("lost cleanable duplicate %v %v %v", clean, deleted, err)
	}
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(p.Root, file)); err != nil || string(got) != "generated" {
		t.Fatal("source modified")
	}
}

func TestReclamationGuardsPrivateMetadataAndUsers(t *testing.T) {
	for _, kind := range []string{"lock", "reflog", "sensitive", "process", "operation", "submodule"} {
		t.Run(kind, func(t *testing.T) {
			fx, p, dir := deliveryFixture(t)
			switch kind {
			case "lock":
				runGitCmd(t, dir, "worktree", "lock", dir)
			case "reflog":
				runGitCmd(t, dir, "switch", "--detach")
				runGitCmd(t, dir, "commit", "--allow-empty", "-m", "unsaved local experiment")
				runGitCmd(t, dir, "reset", "--hard", p.Head)
			case "sensitive":
				writeFixture(t, p.Root, "ignored_dir/.env", "private")
				writeFixture(t, dir, "ignored_dir/.env", "private")
			case "process":
				child := exec.CommandContext(t.Context(), "sleep", "30")
				child.Dir = dir
				if err := child.Start(); err != nil {
					t.Fatal(err)
				}
				defer func() { _ = child.Process.Kill(); _ = child.Wait() }()
			case "operation":
				meta := runGitCmd(t, dir, "rev-parse", "--absolute-git-dir")
				writeFixture(t, meta, "MERGE_HEAD", p.Head+"\n")
			case "submodule":
				writeFixture(t, dir, "ignored_dir/sub/.git", "gitdir: private")
				writeFixture(t, p.Root, "ignored_dir/sub/.git", "gitdir: private")
			}
			if clean, deleted, _ := fx.manager.CleanupDeliveredPR(t.Context(), p); clean || deleted {
				t.Fatal("reclaimed protected tree")
			}
			if _, err := os.Lstat(filepath.Join(dir, "app.go")); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func cleanupItem(t *testing.T, fx *prGitFixture, p DeliveredCandidate) domexec.WorkspaceExecution {
	t.Helper()
	var item domexec.WorkspaceExecution
	if err := fx.db.Read(context.Background(), func(tx *store.Tx) error {
		var err error
		item, err = tx.Execution(p.ExecutionID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return item
}

func TestOfflineDependencyCopiesFollowTrackedProjectsOnly(t *testing.T) {
	fx := newPRGitFixture(t)
	const nested = "services/apps/www"
	writeFixture(t, fx.repoRoot, ".gitignore", "node_modules/\n")
	writeFixture(t, fx.repoRoot, nested+"/package.json", "{}")
	writeFixture(t, fx.repoRoot, "services/secret/package.json", "{}")
	writeFixture(t, fx.repoRoot, "services/links/package.json", "{}")
	runGitCmd(t, fx.repoRoot, "add", "services", ".gitignore")
	runGitCmd(t, fx.repoRoot, "commit", "-m", "chore(web): add workspace")
	runGitCmd(t, fx.repoRoot, "push", "origin", "main")
	const dep = "/node_modules/package/index.js"
	writeFixture(t, fx.repoRoot, nested+dep, "source")
	writeFixture(t, fx.repoRoot, "node_modules/dataset", "research")
	writeFixture(t, fx.repoRoot, "services/secret/node_modules/.env", "private")
	writeFixture(t, fx.repoRoot, "services/links"+dep, "source")
	if err := os.Symlink(fx.repoRoot, filepath.Join(fx.repoRoot, "services/links/node_modules/escape")); err != nil {
		t.Fatal(err)
	}
	run := fx.seedTaskRun(t, "task-nested", "run-nested", nil)
	item, err := fx.manager.Prepare(t.Context(), run)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(item.Path, nested+dep)); err != nil || string(got) != "source" {
		t.Fatalf("dependency not found: %q %v", got, err)
	}
	for _, name := range []string{"node_modules", "services/secret/node_modules", "services/links/node_modules"} {
		if _, err := os.Lstat(filepath.Join(item.Path, name)); !os.IsNotExist(err) {
			t.Fatalf("imported private directory %s", name)
		}
	}
	if err := fx.manager.Finish(t.Context(), item.ID); err != nil {
		t.Fatal(err)
	}
	proof := DeliveredCandidate{ExecutionID: item.ID, TaskID: run.TaskID, Root: item.CanonicalRoot, Head: item.BaseRevision}
	writeFixture(t, item.Path, nested+dep, "new research")
	if clean, _, _ := fx.manager.CleanupDeliveredPR(t.Context(), proof); clean {
		t.Fatal("discarded changed dependency by name")
	}
	writeFixture(t, item.Path, nested+dep, "source")
	if clean, _, err := fx.manager.CleanupDeliveredPR(t.Context(), proof); err != nil || !clean {
		t.Fatalf("could not verify exact copies: %v", err)
	}
}

func TestLocalApplyPreservesUntrackedIgnoredWork(t *testing.T) {
	db, project, run, git := gitExecutionFixture(t)
	writeFixture(t, project, ".gitignore", "lab-output/\n")
	git(project, "add", ".gitignore")
	git(project, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-m", "test: ignore lab output")
	manager := New(db, filepath.Join(t.TempDir(), "executions"), "local")
	item, err := manager.Prepare(t.Context(), run)
	if err != nil {
		t.Fatal(err)
	}
	const file = "lab-output/unique"
	writeFixture(t, item.Path, file, "irreplaceable")
	writeFixture(t, item.Path, "main.txt", "replacement")
	if err := manager.Finish(t.Context(), item.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Apply(t.Context(), item.ID); err == nil {
		t.Fatal("applied changes despite unpreserved research")
	}
	if got, err := os.ReadFile(filepath.Join(item.Path, file)); err != nil || string(got) != "irreplaceable" {
		t.Fatal("discarded ignored research")
	}
	if got, err := os.ReadFile(filepath.Join(project, "main.txt")); err != nil || string(got) == "replacement" {
		t.Fatal("mutated the project before safety checks")
	}
}

func TestCleanupRechecksLocalEditsAfterTakingRepoLock(t *testing.T) {
	for _, tc := range []struct{ name, path, flag string }{
		{"ignored", "ignored_dir/new-study", ""},
		{"assumed unchanged", "doc.md", "--assume-unchanged"},
		{"skipped", "doc.md", "--skip-worktree"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx, p, dir := deliveryFixture(t)
			if tc.flag != "" {
				runGitCmd(t, dir, "update-index", tc.flag, tc.path)
			}
			mu := fx.manager.repoMutex(cleanupItem(t, fx, p).CanonicalRoot)
			clock := fx.manager.now
			injected := false
			fx.manager.now = func() time.Time {
				if mu.TryLock() {
					mu.Unlock()
				} else if !injected {
					injected = true
					writeFixture(t, dir, tc.path, "only copy")
				}
				return clock()
			}
			cleaned, deleted, err := fx.manager.CleanupDeliveredPR(t.Context(), p)
			if !injected || cleaned || deleted {
				t.Fatalf("injected=%t cleaned=%t deleted=%t err=%v", injected, cleaned, deleted, err)
			}
			if data, err := os.ReadFile(filepath.Join(dir, tc.path)); err != nil || string(data) != "only copy" {
				t.Fatal("late data lost")
			}
		})
	}
}
