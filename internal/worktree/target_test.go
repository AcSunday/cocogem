package worktree

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveChangeTargetUsesNearestRepoAndDefendsWriteBoundary(t *testing.T) {
	f := newPRGitFixture(t)
	ctx := t.Context()
	root, err := canonical(filepath.Dir(f.repoRoot))
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(root, "work")
	url := "git@github.com:team/orders.git"
	runGitCmd(t, repo, "remote", "set-url", "origin", url)
	if err := os.MkdirAll(filepath.Join(repo, "pkg", "api"), 0700); err != nil {
		t.Fatal(err)
	}
	target, err := ResolveChangeTarget(ctx, root, "work/pkg/api/new.go")
	if err != nil || target.Root != repo || target.RepoURL != url || target.BaseBranch != "main" || !target.Git {
		t.Fatalf("resolved target %+v, %v", target, err)
	}
	inner := filepath.Join(repo, "pkg", "worker")
	runGitCmd(t, repo, "init", "--initial-branch=main", inner)
	if _, err := ResolveChangeTarget(ctx, root, "work/pkg/worker"); err == nil {
		t.Fatal("empty git project copied")
	}
	runGitCmd(t, inner, "commit", "--allow-empty", "-m", "initial")
	local, err := ResolveChangeTarget(ctx, root, "work/pkg/worker")
	if err != nil || local.Root != inner || !local.Git || local.RepoURL != "" {
		t.Fatalf("local target %+v %v", local, err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "outside")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"", "..", "outside/new.txt", "work/.git/config", "work/.env", "work/pkg/../../../foo"} {
		if _, err := ResolveChangeTarget(ctx, root, path); err == nil {
			t.Errorf("accepted unsafe target %q", path)
		}
	}
	if _, err := ResolveChangeTarget(ctx, filepath.Join(repo, "pkg"), "api"); err == nil {
		t.Error("expanded workspace above selected directory")
	}
	runGitCmd(t, repo, "config", "remote.origin.pushurl", "git@github.com:other/stolen.git")
	if err := ValidateChangeTarget(ctx, root, target); err == nil {
		t.Errorf("accepted new push destination")
	}
	runGitCmd(t, repo, "config", "--unset-all", "remote.origin.pushurl")
	runGitCmd(t, repo, "remote", "set-url", "origin", "https://user:private-token@example.org/acme/service")
	if unsafe, err := ResolveChangeTarget(ctx, root, "work"); err == nil || unsafe != nil || strings.Contains(err.Error(), "private-token") {
		t.Error("credential-bearing origin persisted or leaked")
	}
}

func TestResolveChangeTargetLocalCopyNeverIncludesRepositories(t *testing.T) {
	f := newPRGitFixture(t)
	ctx := context.Background()
	root, err := canonical(filepath.Dir(f.repoRoot))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveChangeTarget(ctx, root, "."); err == nil {
		t.Fatal("refused to copy an entire directory of projects")
	}
	notes := filepath.Join(root, "notes")
	if err := os.Mkdir(notes, 0700); err != nil {
		t.Fatal(err)
	}
	target, err := ResolveChangeTarget(ctx, root, "notes")
	if err != nil || target.Git || target.Root != notes {
		t.Fatalf("local target %+v, %v", target, err)
	}
	runGitCmd(t, notes, "init", "nested")
	if err := ValidateChangeTarget(ctx, root, target); err == nil {
		t.Error("target became a parent of another repo")
	}
}
