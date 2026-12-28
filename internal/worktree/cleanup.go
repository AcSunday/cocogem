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
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// DeliveredCandidate is the exact version confirmed remotely by the caller.
// A zero-diff worktree has no branch and uses its remote base as the head.
type DeliveredCandidate struct {
	ExecutionID, TaskID, Root, Branch, Head string
	Merged                                  bool
}

const reclaiming = "reclaiming verified PR worktree"

// CleanupDeliveredPR uses a durable exclusive lease across the filesystem
// operation. After a crash only this cleanup is recoverable. It never makes a
// remote request and cannot promote a dirty candidate to delivered.
func (m *Manager) CleanupDeliveredPR(ctx context.Context, expected DeliveredCandidate) (cleaned, deleted bool, err error) {
	if expected.ExecutionID == "" || expected.TaskID == "" || expected.Head == "" || expected.Root == "" {
		return false, false, errCandidateOwnership
	}
	real, err := canonical(expected.Root)
	if err != nil {
		return false, false, err
	}
	err = m.withRepoLock(real, func() error {
		var item domexec.WorkspaceExecution
		var claimed bool
		if err := m.store.Write(ctx, func(tx *store.Tx) error {
			current, err := tx.Execution(expected.ExecutionID)
			if err != nil {
				return err
			}
			if !current.PRMode || current.Kind != "git_worktree" || current.TaskID != expected.TaskID || current.CanonicalRoot != real || current.BranchName != expected.Branch {
				return errCandidateOwnership
			}
			if expected.Branch == "" {
				if expected.Merged || expected.Head != current.BaseRevision || current.LastCommittedOID != "" {
					return errCandidateOwnership
				}
			} else if !strings.HasPrefix(current.BranchName, "cocogem/task-") || current.LastCommittedOID != expected.Head {
				return errCandidateOwnership
			}
			inUse, err := candidateInUse(tx, current.ID)
			if err != nil {
				return err
			}
			if inUse {
				return domid.ErrExecutionBusy
			}
			item = current
			switch current.Status {
			case "delivered":
				cleaned = true
				return nil
			case "completed":
				item.Status = "quarantined"
				item.Observation = reclaiming
				item.LeaseOwner = m.owner
				item.LeaseEpoch++
				item.UpdatedAt = domid.Now()
				item.LeaseExpiresAt = m.now().UTC().Add(leaseTTL).Format(time.RFC3339Nano)
				if err := tx.TakeOverCompletedExecution(item, current.LeaseEpoch); err != nil {
					return err
				}
			case "quarantined":
				if current.Observation != reclaiming {
					return domid.ErrConflict
				}
				if current.LeaseOwner != m.owner {
					expires, err := time.Parse(time.RFC3339Nano, current.LeaseExpiresAt)
					if err != nil || expires.After(m.now()) {
						return domid.ErrExecutionBusy
					}
				}
			default:
				return domid.ErrExecutionBusy
			}
			claimed = true
			return nil
		}); err != nil {
			return err
		}
		if claimed {
			removed, removeErr := m.removeVerifiedWorktree(ctx, item, expected)
			item.Status = "completed"
			if removed {
				item.Status = "delivered"
			}
			item.Observation = "candidate tree reconciled"
			item.UpdatedAt = domid.Now()
			item.LeaseExpiresAt = item.UpdatedAt
			if err := m.store.Write(context.WithoutCancel(ctx), func(tx *store.Tx) error { return tx.SaveExecutionEpoch(item, item.LeaseEpoch) }); err != nil {
				return errors.Join(removeErr, err)
			}
			cleaned = removed
			if removeErr != nil || !removed {
				return removeErr
			}
		}
		if !expected.Merged || !cleaned {
			return nil
		}
		// Never delete by name alone. Recheck other linked working directories
		// and use an atomic compare-and-delete of the exact local tip.
		branch := "refs/heads/" + expected.Branch
		listing, err := m.gitBinary(ctx, real, "worktree", "list", "--porcelain", "-z")
		if err != nil {
			return err
		}
		for _, line := range splitNUL(listing) {
			if line == "branch "+branch {
				return fmt.Errorf("%w: a different worktree still uses this branch", domid.ErrConflict)
			}
		}
		ref, err := m.git(ctx, real, "for-each-ref", "--format=%(refname) %(objectname)", branch)
		if err != nil {
			return err
		}
		if ref == "" {
			deleted = true
			return nil
		}
		if ref != branch+" "+expected.Head {
			return fmt.Errorf("%w: branch advanced after delivery", domid.ErrConflict)
		}
		if _, err := m.git(ctx, real, "update-ref", "--no-deref", "-d", branch, expected.Head); err != nil {
			return err
		}
		deleted = true
		return nil
	})
	return cleaned, deleted, err
}

func (m *Manager) removeVerifiedWorktree(ctx context.Context, item domexec.WorkspaceExecution, expected DeliveredCandidate) (bool, error) {
	if err := m.ValidateCandidate(ctx, item); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
		// An interrupted cleanup may already have removed the exact tree.
		entries, listErr := m.gitBinary(ctx, item.CanonicalRoot, "worktree", "list", "--porcelain", "-z")
		if listErr != nil {
			return false, listErr
		}
		for _, entry := range splitNUL(entries) {
			if entry == "worktree "+item.Path {
				return false, errCandidateOwnership
			}
		}
		return true, nil
	}
	head, err := m.git(ctx, item.Path, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil || head != expected.Head {
		return false, errCandidateOwnership
	}
	branch, err := m.git(ctx, item.Path, "branch", "--show-current")
	if err != nil || branch != "" && branch != expected.Branch {
		return false, errCandidateOwnership
	}
	// Include ignored files. Only identical project dependencies copied by
	// the host can be recreated without losing a user's local edits.
	status, err := m.gitBinary(ctx, item.Path, "status", "--porcelain=v1", "-z", "--ignored=matching", "--untracked-files=all", "--ignore-submodules=none")
	if err != nil {
		return false, err
	}
	for _, line := range splitNUL(status) {
		rel, ignored := strings.CutPrefix(line, "!! ")
		rel = filepath.Clean(rel)
		if !ignored || filepath.Base(rel) != "node_modules" || !filepath.IsLocal(rel) || !sameDependencyTree(ctx, filepath.Join(item.CanonicalRoot, rel), filepath.Join(item.Path, rel)) {
			return false, nil
		}
	}
	// An index flag (assume-unchanged or skip-worktree) can hide a
	// modified tracked file from git status. Check from a fresh index.
	reviewed, err := m.git(ctx, item.Path, "--no-replace-objects", "rev-parse", "--verify", expected.Head+"^{tree}")
	if err != nil {
		return false, err
	}
	actual, err := m.snapshotWorktreeTree(ctx, item.Path)
	if err != nil || reviewed != actual {
		return false, errCandidateOwnership
	}
	// git worktree remove performs a second native cleanliness/lock check.
	if _, err := m.git(ctx, item.CanonicalRoot, "worktree", "remove", "--", item.Path); err != nil {
		return false, err
	}
	return true, nil
}

func sameDependencyTree(ctx context.Context, source, copyRoot string) bool {
	for _, path := range []string{source, copyRoot} {
		if real, err := canonical(path); err != nil || path != real {
			return false
		}
	}
	return filepath.WalkDir(copyRoot, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		rel, err := filepath.Rel(copyRoot, path)
		if err != nil {
			return err
		}
		other := filepath.Join(source, rel)
		src, err := os.Lstat(other)
		if err != nil {
			return err
		}
		dst, err := entry.Info()
		if err != nil || dst.Mode() != src.Mode() {
			return errCandidateOwnership
		}
		if dst.IsDir() {
			return nil
		}
		if dst.Mode()&os.ModeSymlink != 0 {
			a, err := os.Readlink(path)
			if err != nil {
				return err
			}
			b, err := os.Readlink(other)
			if err != nil || a != b {
				return errCandidateOwnership
			}
			return nil
		}
		if !dst.Mode().IsRegular() || src.Size() != dst.Size() {
			return errCandidateOwnership
		}
		a, err := fileDigest(path)
		if err != nil {
			return err
		}
		b, err := fileDigest(other)
		if err != nil || a != b {
			return errCandidateOwnership
		}
		return nil
	}) == nil
}
