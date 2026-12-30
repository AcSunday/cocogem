package worktree

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/AcSunday/cocogem/internal/domain/task"
)

func TestAssessFrozenGitChange(t *testing.T) {
	root := t.TempDir()
	runGitCmd(t, root, "init", "--initial-branch=main")
	write := func(name, body string) {
		file := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		runGitCmd(t, root, "add", name)
	}
	commit := func() string {
		runGitCmd(t, root, "commit", "-m", "docs(app): update text")
		return runGitCmd(t, root, "rev-parse", "HEAD")
	}
	m := &Manager{}
	ctx := context.Background()
	judge := func(a, b string) task.ChangeAssessment { return m.AssessChange(ctx, root, a, b) }
	write("README.md", "Hello wrld\n")
	for i := range 20 {
		write(fmt.Sprintf("docs/%d.txt", i), "teh")
	}
	write("finance/pay.py", "def total(x): return x")
	base := commit()
	for i := range 20 {
		write(fmt.Sprintf("docs/%d.txt", i), "the")
	}
	head := commit()
	first := judge(base, head)
	if first.Category != task.ScopeVerified || first.Files != 20 || len(first.WorkflowDigest) != 64 || first.BaseTreeOID != runGitCmd(t, root, "rev-parse", base+"^{tree}") {
		t.Fatalf("first %+v", first)
	}
	write("finance/pay.py", "def total(x): return x+1")
	next := commit()
	if a := judge(base, next); a.Commits != 2 || a.Files != 21 || a.Category != task.ScopeVerified {
		t.Fatalf("assessment must require semantic review regardless of path or size: %+v", a)
	}
	write(".github/workflows/run.yml", "new")
	wf := commit()
	runGitCmd(t, root, "rm", ".github/workflows/run.yml")
	reverted := commit()
	if judge(base, reverted).Reason != "protected" || judge(head, wf).Category != "" {
		t.Fatal("workflow in published history")
	}
	write("app/.env", "not a real secret")
	bad := commit()
	if judge(reverted, bad).Category != "" {
		t.Fatal("sensitive path")
	}
	runGitCmd(t, root, "update-index", "--chmod=+x", "README.md")
	mode := commit()
	if judge(bad, mode).Category != "" || judge("HEAD", mode).Category != "" || judge(mode, bad).Category != "" {
		t.Fatal("mode or invalid ancestry allowed")
	}

	// Build/CI manifests, executable edits, and binary blobs must not enter ScopeVerified.
	write("Makefile", "test:\n\t@echo ok\n")
	mk := commit()
	if a := judge(mode, mk); a.Category != "" || a.Reason != "protected" {
		t.Fatalf("Makefile allowed into ScopeVerified: %+v", a)
	}
	write("package.json", "{}\n")
	pj := commit()
	if a := judge(mk, pj); a.Category != "" || a.Reason != "protected" {
		t.Fatalf("package.json allowed into ScopeVerified: %+v", a)
	}
	write("bin.dat", "abc\x00def")
	bin := commit()
	if a := judge(pj, bin); a.Category != "" || a.Reason != "file_type" {
		t.Fatalf("binary blob allowed into ScopeVerified: %+v", a)
	}
	write("script.sh", "#!/bin/sh\necho 1\n")
	runGitCmd(t, root, "update-index", "--chmod=+x", "script.sh")
	execBase := commit()
	write("script.sh", "#!/bin/sh\necho 2\n")
	execNext := commit()
	if a := judge(execBase, execNext); a.Category != "" || a.Reason != "file_type" {
		t.Fatalf("100755 edit allowed into ScopeVerified: %+v", a)
	}
	// WorkflowDigest must cover nested CODEOWNERS.
	beforeDigest := judge(execBase, execNext).WorkflowDigest
	write("docs/CODEOWNERS", "* @team\n")
	ownersBase := commit()
	write("docs/a.txt", "changed")
	ownersHead := commit()
	afterDigest := judge(ownersBase, ownersHead).WorkflowDigest
	if beforeDigest == afterDigest {
		t.Fatal("WorkflowDigest did not change after adding docs/CODEOWNERS")
	}
}
