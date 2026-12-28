package worktree

import (
	"os"
	"path/filepath"
	"testing"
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
