package worktree

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"

	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	toolexec "github.com/AcSunday/cocogem/internal/tool/exec"
)

// TestPlanUnchanged verifies the actual candidate, not a caller-supplied
// filename list. A new or ignored runner configuration can change discovery
// just as easily as deleting a test. Failure to inspect cannot count as proof.
func (m *Manager) TestPlanUnchanged(ctx context.Context, executionID, base, tree string, matches func(string) bool) bool {
	if matches == nil || !fullGitOID.MatchString(base) || !fullGitOID.MatchString(tree) {
		return false
	}
	var item domexec.WorkspaceExecution
	if err := m.store.Read(ctx, func(tx *store.Tx) error {
		var err error
		item, err = tx.Execution(executionID)
		return err
	}); err != nil {
		return false
	}
	dir, err := m.candidateGitDir(ctx, executionID)
	if err != nil {
		return false
	}
	out, err := m.gitBinary(ctx, dir, "--no-replace-objects", "diff-tree", "--no-commit-id", "--no-ext-diff", "--no-renames", "-r", "-z", "--name-only", base+"^{commit}^{tree}", tree, "--")
	if err != nil {
		return false
	}
	for name := range bytes.SplitSeq(out, []byte{0}) {
		if len(name) > 0 && matches(string(name)) {
			return false
		}
	}
	allowedDeps := map[string]bool{}
	if item.CanonicalRoot != "" {
		if tracked, err := m.gitBinary(ctx, item.Path, "ls-files", "-z"); err == nil {
			for _, rel := range toolexec.LocalDependencyDirs(splitNUL(tracked)) {
				allowedDeps[filepath.ToSlash(filepath.Clean(rel))] = true
			}
		}
	}
	ignored, err := m.gitBinary(ctx, dir, "ls-files", "--others", "--ignored", "--exclude-standard", "--directory", "--no-empty-directory", "-z", "--")
	if err != nil {
		return false
	}
	for rawBytes := range bytes.SplitSeq(ignored, []byte{0}) {
		if len(rawBytes) == 0 {
			continue
		}
		raw := string(rawBytes)
		if strings.HasSuffix(raw, "/") {
			rel := filepath.ToSlash(filepath.Clean(strings.TrimSuffix(raw, "/")))
			if allowedDeps[rel] && item.CanonicalRoot != "" {
				if verifiedCopy(ctx, filepath.Join(item.CanonicalRoot, rel), filepath.Join(item.Path, rel)) {
					continue
				}
				return false
			}
			nested, err := m.gitBinary(ctx, dir, "ls-files", "--others", "--ignored", "--exclude-standard", "-z", "--", rel)
			if err != nil {
				return false
			}
			for nestedName := range bytes.SplitSeq(nested, []byte{0}) {
				if len(nestedName) > 0 && matches(string(nestedName)) {
					return false
				}
			}
			continue
		}
		if matches(raw) {
			return false
		}
	}
	return true
}
