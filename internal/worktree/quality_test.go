package worktree

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCandidateProofMatchesCommittedFilesAndSurvivesLaterEdits(t *testing.T) {
	f := newPRGitFixture(t)
	run := f.seedTaskRun(t, "quality", "initial", nil)
	m, ctx := f.manager, t.Context()
	candidate, err := m.Prepare(ctx, run)
	if err != nil {
		t.Fatal(err)
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(candidate.Path, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("added.go", "package app\n")
	tree, err := m.CandidateTreeOID(ctx, candidate.ID)
	if err != nil || tree == "" {
		t.Fatalf("candidate tree %q: %v", tree, err)
	}
	write("ignored.tmp", "scratch")
	if staged := runGitCmd(t, candidate.Path, "diff", "--cached", "--name-only"); staged != "" {
		t.Fatalf("snapshot staged files: %s", staged)
	}
	result, err := m.CommitPRCandidate(ctx, candidate.ID, run.TaskID, "test(app): verify project", false)
	if err != nil || !result.HasChanges {
		t.Fatalf("commit: %+v %v", result, err)
	}
	write("added.go", "package changed\n")
	committed, err := m.CommitTreeOID(ctx, candidate.ID, result.CommitOID)
	if err != nil || committed != tree {
		t.Fatalf("reviewed %q, committed %q: %v", tree, committed, err)
	}
	if after, err := m.CandidateTreeOID(ctx, candidate.ID); err != nil || after == committed {
		t.Fatalf("edits did not invalidate the proof: %q %v", after, err)
	}
	for _, ref := range []string{"HEAD", result.ShortSHA, "--help", tree} {
		if _, err := m.CommitTreeOID(ctx, candidate.ID, ref); err == nil {
			t.Errorf("accepted a non-commit ref %q", ref)
		}
	}
}

func TestCandidateProofIncludesTrackedFilesNowIgnored(t *testing.T) {
	f := newPRGitFixture(t)
	run := f.seedTaskRun(t, "tracked", "initial", nil)
	m, ctx := f.manager, t.Context()
	candidate, err := m.Prepare(ctx, run)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(candidate.Path, ".gitignore"), []byte("*.tmp\napp.go\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	before, err := m.CandidateTreeOID(ctx, candidate.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(candidate.Path, "app.go"), []byte("package app\n// revised\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	after, err := m.CandidateTreeOID(ctx, candidate.ID)
	if err != nil || after == before {
		t.Fatalf("tracked edit was hidden from reviewers by .gitignore: %q -> %q, %v", before, after, err)
	}
	if staged := runGitCmd(t, candidate.Path, "diff", "--cached", "--name-only"); staged != "" {
		t.Fatalf("snapshot changed the real index: %s", staged)
	}
	if names := runGitCmd(t, candidate.Path, "ls-tree", "--name-only", after, "--", "app.go"); names != "app.go" {
		t.Fatalf("snapshot dropped tracked file: %q", names)
	}
}
