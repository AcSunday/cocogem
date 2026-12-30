package worktree

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/security/pathscope"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	toolexec "github.com/AcSunday/cocogem/internal/tool/exec"
)

func cleanupAvailable(tx *store.Tx, item domexec.WorkspaceExecution) error {
	other, err := tx.HasCompetingExecution(item)
	if err != nil {
		return err
	}
	if other {
		return domid.ErrExecutionBusy
	}
	return nil
}

// Only an intact, registered and unlocked linked checkout is eligible.
// A clean status doesn't rule out a paused Git operation or a nested repo.
func (m *Manager) checkRegistration(ctx context.Context, item domexec.WorkspaceExecution, head string) error {
	if err := m.ValidateCandidate(ctx, item); err != nil {
		return err
	}
	dir, _ := toolexec.WorktreeMeta(item.Path)
	if dir == "" {
		return errCandidateOwnership
	}
	for _, name := range []string{"locked", "index.lock", "HEAD.lock", "MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "REBASE_HEAD", "BISECT_LOG", "rebase-apply", "rebase-merge", "sequencer", "modules", "AUTO_MERGE", "refs/bisect", "refs/worktree"} {
		if _, err := os.Lstat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			return domid.ErrExecutionBusy
		}
	}
	listing, err := m.gitBinary(ctx, item.CanonicalRoot, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return err
	}
	target, matched := false, false
	for _, record := range splitNUL(listing) {
		if name, ok := strings.CutPrefix(record, "worktree "); ok {
			target = name == item.Path
			continue
		}
		if !target {
			continue
		}
		if strings.HasPrefix(record, "locked") || strings.HasPrefix(record, "prunable") {
			return domid.ErrExecutionBusy
		}
		if ref, ok := strings.CutPrefix(record, "branch "); ok && ref != "refs/heads/"+item.BranchName {
			return errCandidateOwnership
		}
		if record == "HEAD "+head {
			matched = true
		}
	}
	if !matched {
		return errCandidateOwnership
	}
	index, err := m.gitBinary(ctx, item.Path, "ls-files", "--stage", "-z")
	if err != nil {
		return err
	}
	for _, entry := range splitNUL(index) {
		if strings.HasPrefix(entry, "160000 ") {
			return errCandidateOwnership
		}
	}
	return m.checkReflog(ctx, item.Path, "HEAD", head)
}

// A reset may leave a commit reachable only from this worktree's HEAD log
// or the branch log. Git removes those logs along with the checkout or ref.
func (m *Manager) checkReflog(ctx context.Context, dir, ref, head string, knownHostOIDs ...string) error {
	data, err := m.git(ctx, dir, "--no-replace-objects", "reflog", "show", "--format=%H", ref)
	if err != nil {
		return err
	}
	args := []string{"--no-replace-objects", "rev-list", "--max-count=1", "^" + head}
	seen := map[string]bool{head: true}
	for _, oid := range knownHostOIDs {
		if fullGitOID.MatchString(oid) {
			seen[oid] = true
		}
	}
	for _, oid := range strings.Fields(data) {
		if seen[oid] {
			continue
		}
		if !fullGitOID.MatchString(oid) || len(seen) > 1024 {
			return errCandidateOwnership
		}
		seen[oid] = true
		args = append(args, oid)
	}
	if len(args) == 4 {
		return nil
	}
	old, err := m.git(ctx, dir, args...)
	if err != nil {
		return err
	}
	if old != "" {
		return errors.New("工作树的历史记录里还有未交付的提交，已保留")
	}
	return nil
}

func (m *Manager) ignoredRemainder(ctx context.Context, item domexec.WorkspaceExecution, backup string) ([]string, error) {
	data, err := m.gitBinary(ctx, item.Path, "-c", "core.fsmonitor=false", "-c", "core.untrackedCache=false", "ls-files", "--others", "--ignored", "--exclude-standard", "--directory", "-z")
	if err != nil {
		return nil, err
	}
	var extra []string
	for _, entry := range splitNUL(data) {
		rel := filepath.Clean(entry)
		if !filepath.IsLocal(rel) || rel == "." || pathscope.SensitivePath(rel) {
			return nil, errCandidateOwnership
		}
		copyRoot := filepath.Join(item.Path, rel)
		if verifiedCopy(ctx, filepath.Join(item.CanonicalRoot, rel), copyRoot) {
			continue
		}
		if backup != "" && verifiedCopy(ctx, filepath.Join(backup, rel), copyRoot) {
			continue
		}
		extra = append(extra, rel)
	}
	return extra, nil
}

func (m *Manager) verifyRemoved(ctx context.Context, item domexec.WorkspaceExecution) error {
	if _, err := os.Lstat(item.Path); !os.IsNotExist(err) {
		return errCandidateOwnership
	}
	listing, err := m.gitBinary(ctx, item.CanonicalRoot, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return err
	}
	for _, record := range splitNUL(listing) {
		if record == "worktree "+item.Path {
			return errCandidateOwnership
		}
	}
	return nil
}

// A database lease cannot see a shell, editor or build started independently
// of the dispatcher. Inspect current-user working directories and open files.
// Unsupported platforms or an unavailable probe retain the worktree.
func usingPath(root, name string) bool {
	return root == name || strings.HasPrefix(name, root+"/")
}
