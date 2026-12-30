package worktree

import (
	"os"
	"path/filepath"
	"testing"

	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func deliveryFixture(t *testing.T) (*prGitFixture, DeliveredCandidate, string) {
	t.Helper()
	fx := newPRGitFixture(t)
	run := fx.seedTaskRun(t, "task-reclaim", "run-reclaim", nil)
	item, err := fx.manager.Prepare(t.Context(), run)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(item.Path, "doc.md"), []byte("ready"), 0600); err != nil {
		t.Fatal(err)
	}
	commit, err := fx.manager.CommitPRCandidate(t.Context(), item.ID, run.TaskID, "docs(app): correct usage", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fx.manager.PushBranch(t.Context(), PushRequest{Root: fx.repoRoot, RepoURL: fx.bareDir, Branch: commit.BranchName, Head: commit.CommitOID}); err != nil {
		t.Fatal(err)
	}
	if err := fx.manager.Finish(t.Context(), item.ID); err != nil {
		t.Fatal(err)
	}
	return fx, DeliveredCandidate{ExecutionID: item.ID, Root: fx.repoRoot, TaskID: run.TaskID, Head: commit.CommitOID, Branch: commit.BranchName, Merged: true}, item.Path
}

func TestReclaimRequiresExactTaskHeadLocationAndLease(t *testing.T) {
	fx, proof, path := deliveryFixture(t)
	ctx := t.Context()
	for _, modify := range []func(*DeliveredCandidate){
		func(p *DeliveredCandidate) { p.TaskID = "task-other" },
		func(p *DeliveredCandidate) { p.Branch = "main" },
		func(p *DeliveredCandidate) { p.Root = t.TempDir() },
		func(p *DeliveredCandidate) { p.Head = runGitCmd(t, p.Root, "rev-parse", "main") },
		func(p *DeliveredCandidate) { p.ExecutionID = "" },
	} {
		bad := proof
		modify(&bad)
		if cleaned, deleted, err := fx.manager.CleanupDeliveredPR(ctx, bad); err == nil || cleaned || deleted {
			t.Errorf("accepted drifted proof: %t %t %v", cleaned, deleted, err)
		}
	}
	original := runGitCmd(t, fx.repoRoot, "rev-parse", "main")
	runGitCmd(t, path, "commit", "--allow-empty", "-m", "unpublished local work")
	if cleaned, deleted, err := fx.manager.CleanupDeliveredPR(ctx, proof); err == nil || cleaned || deleted {
		t.Fatalf("lost new commit %t %t %v", cleaned, deleted, err)
	}
	if head := runGitCmd(t, path, "rev-parse", "HEAD"); head == proof.Head {
		t.Fatal("local commit no longer checked out")
	}
	if head := runGitCmd(t, fx.repoRoot, "rev-parse", "main"); head != original {
		t.Fatal("source branch moved")
	}
}

func TestReclaimRefusesReplacedPathAndPreservesUnrelatedGitMetadata(t *testing.T) {
	fx, proof, path := deliveryFixture(t)
	userTree := filepath.Join(t.TempDir(), "my-checkout")
	runGitCmd(t, fx.repoRoot, "worktree", "add", "--detach", userTree, "main")
	if err := os.Rename(path, path+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(userTree, path); err != nil {
		t.Fatal(err)
	}
	if ok, deleted, err := fx.manager.CleanupDeliveredPR(t.Context(), proof); ok || deleted || err == nil {
		t.Fatal("followed substituted worktree")
	}
	if _, err := os.Stat(filepath.Join(userTree, "app.go")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".saved", path); err != nil {
		t.Fatal(err)
	}
	// The user's temporarily offline worktree must not be swept via git prune.
	if err := os.Rename(userTree, userTree+"-unmounted"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if ok, deleted, err := fx.manager.CleanupDeliveredPR(t.Context(), proof); err != nil || !ok || !deleted {
			t.Fatalf("cleanup %d: %v %t %t", i, err, ok, deleted)
		}
	}
	if err := fx.manager.Prune(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(userTree+"-unmounted", userTree); err != nil {
		t.Fatal(err)
	}
	if got := runGitCmd(t, userTree, "rev-parse", "--is-inside-work-tree"); got != "true" {
		t.Fatal("lost unrelated Git worktree metadata")
	}
}

func TestManagedCommitCannotOverwriteExistingBranchOrUseLocalFallback(t *testing.T) {
	fx := newPRGitFixture(t)
	run := fx.seedTaskRun(t, "task-existing", "run-existing", nil)
	branch := TaskBranchName(run.TaskID)
	runGitCmd(t, fx.repoRoot, "branch", branch, "main")
	before := runGitCmd(t, fx.repoRoot, "rev-parse", branch)
	c, err := fx.manager.Prepare(t.Context(), run)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(c.Path, "fix.txt"), []byte("change"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.manager.CommitPRCandidate(t.Context(), c.ID, run.TaskID, "fix(app): adjust copy", false); err == nil {
		t.Fatal("overwrote existing branch")
	}
	if got := runGitCmd(t, fx.repoRoot, "rev-parse", branch); got != before {
		t.Fatal("existing ref advanced")
	}
	run = fx.seedTaskRun(t, "task-other", "run-other", nil)
	run.Workspace.BaseBranch = "local-only"
	runGitCmd(t, fx.repoRoot, "branch", "local-only", "main")
	if _, err := fx.manager.Prepare(t.Context(), run); err == nil {
		t.Fatal("unpublished local branch silently used as a remote base")
	}
}

func TestCleanupPreservesEditsHiddenByGitIndex(t *testing.T) {
	for _, flag := range []string{"--assume-unchanged", "--skip-worktree"} {
		t.Run(flag, func(t *testing.T) {
			fx, proof, dir := deliveryFixture(t)
			runGitCmd(t, dir, "update-index", flag, "app.go")
			file := filepath.Join(dir, "app.go")
			if err := os.WriteFile(file, []byte("personal changes"), 0600); err != nil {
				t.Fatal(err)
			}
			if clean, deleted, _ := fx.manager.CleanupDeliveredPR(t.Context(), proof); clean || deleted {
				t.Fatal("discarded edits hidden by the index")
			}
			if data, err := os.ReadFile(file); err != nil || string(data) != "personal changes" {
				t.Fatalf("lost private work: %q %v", data, err)
			}
		})
	}
}

func TestExportVersionSkipsSensitiveAndSymlinks(t *testing.T) {
	root := t.TempDir()
	runGitCmd(t, root, "init", "--initial-branch=main")
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".env.example"), []byte("KEY=val\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("main.go", filepath.Join(root, "link.go")); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, root, "add", "main.go", ".env.example", "link.go")
	runGitCmd(t, root, "commit", "-m", "init")
	oid := runGitCmd(t, root, "rev-parse", "HEAD")
	dest := filepath.Join(t.TempDir(), "out")
	m := &Manager{}
	if err := m.ExportVersion(t.Context(), root, oid, dest); err != nil {
		t.Fatalf("ExportVersion failed on repo with .env.example and symlink: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "main.go")); err != nil {
		t.Fatalf("expected main.go exported: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dest, ".env.example")); !os.IsNotExist(err) {
		t.Fatalf("expected .env.example skipped: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dest, "link.go")); !os.IsNotExist(err) {
		t.Fatalf("expected symlink skipped: %v", err)
	}
}

func TestArchivePreserveHandlesReadOnlyIgnoredDir(t *testing.T) {
	fx, proof, dir := deliveryFixture(t)
	var item domexec.WorkspaceExecution
	if err := fx.db.Read(t.Context(), func(tx *store.Tx) error {
		var err error
		item, err = tx.Execution(proof.ExecutionID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(dir, "rocache", "sub")
	if err := os.MkdirAll(sub, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "item.txt"), []byte("cached"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(sub, 0555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(sub, 0700) })
	extra := []string{"rocache"}
	plan, err := fx.manager.proposeArchive(t.Context(), item, extra)
	if err != nil {
		t.Fatal(err)
	}
	backup, err := plan.preserve(t.Context(), item, extra)
	if err != nil {
		t.Fatalf("preserve failed on 0555 dir: %v", err)
	}
	t.Cleanup(func() {
		_ = filepath.WalkDir(backup, func(p string, d os.DirEntry, _ error) error {
			if d != nil && d.IsDir() {
				_ = os.Chmod(p, 0700)
			}
			return nil
		})
	})
	if data, err := os.ReadFile(filepath.Join(backup, "rocache", "sub", "item.txt")); err != nil || string(data) != "cached" {
		t.Fatalf("backup missing cached file: %q %v", data, err)
	}
}

func TestTestPlanUnchangedAllowsVerifiedClonedNodeModules(t *testing.T) {
	fx := newPRGitFixture(t)
	if err := os.WriteFile(filepath.Join(fx.repoRoot, ".gitignore"), []byte("node_modules/\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fx.repoRoot, "package.json"), []byte(`{"name":"demo"}`), 0600); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, fx.repoRoot, "add", ".gitignore", "package.json")
	runGitCmd(t, fx.repoRoot, "commit", "-m", "add package")
	runGitCmd(t, fx.repoRoot, "push", "origin", "main")
	depFile := filepath.Join(fx.repoRoot, "node_modules", "@playwright", "test", "LICENSE")
	if err := os.MkdirAll(filepath.Dir(depFile), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(depFile, []byte("Apache-2.0"), 0600); err != nil {
		t.Fatal(err)
	}
	run := fx.seedTaskRun(t, "task-deps", "run-deps", nil)
	item, err := fx.manager.Prepare(t.Context(), run)
	if err != nil {
		t.Fatal(err)
	}
	base := item.BaseRevision
	tree := runGitCmd(t, item.Path, "rev-parse", base+"^{tree}")
	matchAnyTest := func(name string) bool {
		return filepath.Base(name) == "LICENSE" || filepath.Base(filepath.Dir(name)) == "test"
	}
	if !fx.manager.TestPlanUnchanged(t.Context(), item.ID, base, tree, matchAnyTest) {
		t.Fatal("verified cloned node_modules falsely broke TestPlanUnchanged")
	}
	tampered := filepath.Join(item.Path, "node_modules", "@playwright", "test", "LICENSE")
	if err := os.WriteFile(tampered, []byte("tampered"), 0600); err != nil {
		t.Fatal(err)
	}
	if fx.manager.TestPlanUnchanged(t.Context(), item.ID, base, tree, matchAnyTest) {
		t.Fatal("tampered cloned node_modules passed TestPlanUnchanged")
	}
}

func TestCopyCandidateFilesAtomicRollsBackOnBackupError(t *testing.T) {
	srcDir := t.TempDir()
	dstDir := t.TempDir()
	src1 := filepath.Join(srcDir, "one.txt")
	src2 := filepath.Join(srcDir, "two.txt")
	if err := os.WriteFile(src1, []byte("new-one"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src2, []byte("new-two"), 0600); err != nil {
		t.Fatal(err)
	}
	target1 := filepath.Join(dstDir, "one.txt")
	target2 := filepath.Join(dstDir, "two.txt")
	if err := os.WriteFile(target1, []byte("orig-one"), 0600); err != nil {
		t.Fatal(err)
	}
	// Make target2 a directory so backupTarget fails after target1 was renamed.
	if err := os.Mkdir(target2, 0700); err != nil {
		t.Fatal(err)
	}
	m := &Manager{}
	candidate := domexec.WorkspaceExecution{Path: srcDir, CanonicalRoot: dstDir}
	if err := m.copyCandidateFilesAtomic(candidate, []string{"one.txt", "two.txt"}); err == nil {
		t.Fatal("expected error when backing up directory target")
	}
	data, err := os.ReadFile(target1)
	if err != nil || string(data) != "orig-one" {
		t.Fatalf("target1 not rolled back: data=%q err=%v", data, err)
	}
	entries, err := os.ReadDir(dstDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("leftover temp/backup files in dstDir: %v", entries)
	}
}
