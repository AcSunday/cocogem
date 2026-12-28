package worktree

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	toolexec "github.com/AcSunday/cocogem/internal/tool/exec"
)

var errCandidateOwnership = fmt.Errorf("%w: cannot confirm ownership of this isolated directory", domid.ErrConflict)

// managedPath checks both the private directory and the durable scope. A
// symlink, a moved directory or another worktree must never become a target
// by accident, even if it lives inside an allowed source directory.
func (m *Manager) managedPath(item domexec.WorkspaceExecution) error {
	base, err := canonical(m.base)
	if err != nil || item.ID == "" || item.Path == "" || item.CanonicalRoot == "" || base != filepath.Dir(item.Path) || filepath.Clean(item.Path) != item.Path {
		return errCandidateOwnership
	}
	scope := item.ContinuityScopeID
	if scope == "" {
		scope = item.TaskID
	}
	if scope == "" {
		scope = item.ThreadID
	}
	if scope == "" || !strings.HasPrefix(filepath.Base(item.Path), scope+"-") {
		return errCandidateOwnership
	}
	info, err := os.Lstat(item.Path)
	if os.IsNotExist(err) {
		return os.ErrNotExist
	}
	if err != nil || !info.IsDir() {
		return errCandidateOwnership
	}
	root, err := canonical(item.CanonicalRoot)
	if err != nil || root != item.CanonicalRoot || item.Path == root {
		return errCandidateOwnership
	}
	return nil
}

// ValidateCandidate checks the two-way association, not just the file named
// .git inside a possibly modified directory. No shell commands run before the
// path and metadata links have been checked.
func (m *Manager) ValidateCandidate(ctx context.Context, item domexec.WorkspaceExecution) error {
	if err := m.managedPath(item); err != nil {
		return err
	}
	if item.Kind != "git_worktree" {
		if _, err := os.Lstat(filepath.Join(item.Path, ".git")); !os.IsNotExist(err) {
			return errCandidateOwnership
		}
		return nil
	}
	marker := filepath.Join(item.Path, ".git")
	if info, err := os.Lstat(marker); err != nil || !info.Mode().IsRegular() || info.Size() > 4096 {
		return errCandidateOwnership
	}
	dir, common := toolexec.WorktreeMeta(item.Path)
	if dir == "" || common == "" || filepath.Dir(dir) != filepath.Join(common, "worktrees") {
		return errCandidateOwnership
	}
	back := filepath.Join(dir, "gitdir")
	if info, err := os.Lstat(back); err != nil || !info.Mode().IsRegular() || info.Size() > 4096 {
		return errCandidateOwnership
	}
	data, err := os.ReadFile(back)
	if err != nil {
		return errCandidateOwnership
	}
	target := strings.TrimSuffix(string(data), "\n")
	if !filepath.IsAbs(target) {
		target = filepath.Join(dir, target)
	}
	pointer, err := canonical(target)
	if err != nil || pointer != marker {
		return errCandidateOwnership
	}
	expected, err := m.git(ctx, item.CanonicalRoot, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return errCandidateOwnership
	}
	real, err := canonical(expected)
	if err != nil || common != real {
		return errCandidateOwnership
	}
	return nil
}

// A new PR candidate must start at an observed remote commit. Falling back to
// local HEAD can accidentally publish the user's unpushed work.
func (m *Manager) remoteBase(ctx context.Context, root, branch string) (string, error) {
	oid, err := m.git(ctx, root, "rev-parse", "--verify", "--quiet", "refs/remotes/origin/"+branch+"^{commit}")
	if err != nil || oid == "" {
		return "", errors.New("无法确认远端基线，已保留本地原始分支")
	}
	return oid, nil
}
