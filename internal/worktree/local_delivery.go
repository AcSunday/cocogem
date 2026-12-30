package worktree

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	"github.com/AcSunday/cocogem/internal/security/pathscope"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// A renamed directory or a symlink may otherwise redirect an apparently
// relative patch outside the project. Never deliver repository metadata.
func safeLocalTarget(c domexec.WorkspaceExecution, name string) bool {
	if !filepath.IsLocal(name) || name == "." || filepath.Clean(name) != name {
		return false
	}
	for _, part := range strings.Split(name, string(filepath.Separator)) {
		if strings.EqualFold(part, ".git") {
			return false
		}
	}
	for _, root := range []string{c.CanonicalRoot, c.Path} {
		target := filepath.Join(root, name)
		real, err := pathscope.ResolvePhysicalStrict(target)
		if err != nil || real != target || pathscope.DeniedPath(target) {
			return false
		}
		// A child checkout owns its own files even under an otherwise
		// authorized parent. Check both copies, including new directories.
		for dir := filepath.Dir(target); dir != root; dir = filepath.Dir(dir) {
			if dir == filepath.Dir(dir) {
				return false
			}
			if _, err := os.Lstat(filepath.Join(dir, ".git")); !os.IsNotExist(err) {
				return false
			}
		}
		if st, err := os.Lstat(target); err != nil && !os.IsNotExist(err) || err == nil && !st.Mode().IsRegular() {
			return false
		}
	}
	return true
}

func (m *Manager) validateLocalTarget(ctx context.Context, item domexec.WorkspaceExecution) error {
	if item.PRMode {
		return errCandidateOwnership
	}
	if err := m.ValidateCandidate(ctx, item); err != nil {
		return err
	}
	if item.TaskID == "" {
		return nil
	}
	var target *domtask.ChangeTarget
	var source string
	if err := m.store.Read(ctx, func(tx *store.Tx) error {
		task, err := tx.Task(item.TaskID)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		target = task.ChangeTarget
		if target == nil {
			return nil
		}
		if target.RepoURL != "" || item.CanonicalRoot != target.Root || task.WorkspaceID != item.WorkspaceID {
			return errCandidateOwnership
		}
		ws, err := tx.Workspace(task.WorkspaceID)
		if err == nil {
			source = ws.Root
		}
		return err
	}); err != nil {
		return err
	}
	if target != nil {
		return ValidateChangeTarget(ctx, source, target)
	}
	return nil
}

// CheckLocalDelivery previews conflicts and validates the exact frozen version
// before an acceptance decision. The same check runs again after reservation.
func (m *Manager) CheckLocalDelivery(ctx context.Context, id, taskID, digest string) (ApplyResult, error) {
	var item domexec.WorkspaceExecution
	if err := m.store.Read(ctx, func(tx *store.Tx) error {
		var err error
		item, err = tx.Execution(id)
		if err != nil {
			return err
		}
		busy, err := candidateInUse(tx, item.ID)
		if err != nil {
			return err
		}
		if busy || item.TaskID != taskID || item.Status != "completed" || item.TreeDigest != digest || digest == "" {
			return domid.ErrConflict
		}
		return nil
	}); err != nil {
		return ApplyResult{}, err
	}
	if err := m.validateLocalTarget(ctx, item); err != nil {
		return ApplyResult{}, err
	}
	var current string
	var err error
	if strings.HasPrefix(digest, "git-tree:") && item.Kind == "git_worktree" {
		current, err = m.snapshotWorktreeTree(ctx, item.Path)
		current = "git-tree:" + current
	} else {
		current, err = m.digestTree(item.Path)
	}
	if err != nil || current != digest {
		return ApplyResult{}, fmt.Errorf("%w: 交付文件已变更，需重新检查", ErrApplyConflict)
	}
	if item.Kind == "git_worktree" {
		return m.applyWorktree(ctx, item, true)
	}
	return m.applyCopy(ctx, item, true)
}

// ApplyLocalDelivery acquires the same lease that dispatch and cleanup use.
// An interrupted write leaves an uncertain candidate for reconciliation.
func (m *Manager) ApplyLocalDelivery(ctx context.Context, id, taskID, digest string) (ApplyResult, error) {
	preview, err := m.CheckLocalDelivery(ctx, id, taskID, digest)
	if err != nil {
		return preview, err
	}
	item := preview.Execution
	epoch := item.LeaseEpoch
	item.Status = "quarantined"
	item.LeaseEpoch++
	item.LeaseOwner = m.owner
	item.LeaseExpiresAt = m.now().UTC().Add(leaseTTL).Format(time.RFC3339Nano)
	item.Observation = "local application in progress"
	if err := m.store.Write(ctx, func(tx *store.Tx) error {
		busy, err := candidateInUse(tx, id)
		if err != nil {
			return err
		}
		if busy {
			return domid.ErrConflict
		}
		return tx.TakeOverCompletedExecution(item, epoch)
	}); err != nil {
		return ApplyResult{}, err
	}
	// Re-verify target and exact tree digest after acquiring the quarantine lease
	// to close the TOCTOU window between preview and write.
	var recheckErr error
	if recheckErr = m.validateLocalTarget(ctx, item); recheckErr == nil {
		var current string
		if strings.HasPrefix(digest, "git-tree:") && item.Kind == "git_worktree" {
			var tree string
			if tree, recheckErr = m.snapshotWorktreeTree(ctx, item.Path); recheckErr == nil {
				current = "git-tree:" + tree
			}
		} else {
			current, recheckErr = m.digestTree(item.Path)
		}
		if recheckErr == nil && current != digest {
			recheckErr = fmt.Errorf("%w: 交付文件已变更，需重新检查", ErrApplyConflict)
		}
	}
	var result ApplyResult
	if recheckErr != nil {
		err = recheckErr
	} else if item.Kind == "git_worktree" {
		result, err = m.applyWorktree(ctx, item, false)
	} else {
		result, err = m.applyCopy(ctx, item, false)
	}
	if err != nil {
		item.Status = "uncertain"
		item.Observation = "local application not confirmed"
		if errors.Is(err, ErrApplyConflict) {
			item.Status = "completed"
		}
		err = errors.Join(err, m.store.Write(context.WithoutCancel(ctx), func(tx *store.Tx) error { return tx.SaveExecutionEpoch(item, item.LeaseEpoch) }))
	}
	return result, err
}
