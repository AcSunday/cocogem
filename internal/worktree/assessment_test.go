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
}
