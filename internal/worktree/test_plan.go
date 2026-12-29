package worktree

import (
	"bytes"
	"context"
)

// TestPlanUnchanged verifies the actual candidate, not a caller-supplied
// filename list. A new or ignored runner configuration can change discovery
// just as easily as deleting a test. Failure to inspect cannot count as proof.
func (m *Manager) TestPlanUnchanged(ctx context.Context, executionID, base, tree string, matches func(string) bool) bool {
	if matches == nil || !fullGitOID.MatchString(base) || !fullGitOID.MatchString(tree) {
		return false
	}
	dir, err := m.candidateGitDir(ctx, executionID)
	if err != nil {
		return false
	}
	for _, argv := range [][]string{
		{"--no-replace-objects", "diff-tree", "--no-commit-id", "--no-ext-diff", "--no-renames", "-r", "-z", "--name-only", base + "^{commit}^{tree}", tree, "--"},
		{"ls-files", "--others", "--ignored", "--exclude-standard", "--directory", "-z", "--"},
	} {
		out, err := m.gitBinary(ctx, dir, argv...)
		if err != nil {
			return false
		}
		for name := range bytes.SplitSeq(out, []byte{0}) {
			if len(name) > 0 && matches(string(name)) {
				return false
			}
		}
	}
	return true
}
