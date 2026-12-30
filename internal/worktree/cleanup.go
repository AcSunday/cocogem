package worktree

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/security/pathscope"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// DeliveredCandidate is the exact version confirmed remotely by the caller.
// A zero-diff worktree has no branch and uses its remote base as the head.
type DeliveredCandidate struct {
	ExecutionID, TaskID, Root, Branch, Head string
	Merged                                  bool
}

const reclaiming = "reclaiming verified PR worktree"
const retainedObservation = "reserved local files after cleanup inspection"

// CleanupDeliveredPR uses a durable exclusive lease across the filesystem
// operation. After a crash only this cleanup is recoverable. It never makes a
// remote request and cannot promote a dirty candidate to delivered.
func (m *Manager) CleanupDeliveredPR(ctx context.Context, expected DeliveredCandidate) (cleaned, deleted bool, err error) {
	return m.cleanup(ctx, expected, nil)
}

func (m *Manager) cleanup(ctx context.Context, expected DeliveredCandidate, check *inspection) (cleaned, deleted bool, err error) {
	if expected.ExecutionID == "" || expected.TaskID == "" || expected.Head == "" || expected.Root == "" {
		return false, false, errCandidateOwnership
	}
	real, err := canonical(expected.Root)
	if err != nil {
		return false, false, err
	}
	if err := check.checkTarget(ctx, real); err != nil {
		return false, false, err
	}
	var item domexec.WorkspaceExecution
	var before domexec.WorkspaceExecution
	if err := m.store.Write(ctx, func(tx *store.Tx) error {
		current, err := tx.Execution(expected.ExecutionID)
		if err != nil {
			return err
		}
		if (check == nil && !current.PRMode) || current.Kind != "git_worktree" || current.TaskID != expected.TaskID || current.CanonicalRoot != real || current.BranchName != expected.Branch {
			return errCandidateOwnership
		}
		if expected.Branch == "" {
			if expected.Merged || expected.Head != current.BaseRevision || current.LastCommittedOID != "" {
				return errCandidateOwnership
			}
		} else if current.LastCommittedOID != expected.Head || !isTaskBranchFor(tx, current.TaskID, current.BranchName) {
			return errCandidateOwnership
		}
		if err := cleanupAvailable(tx, current); err != nil {
			return err
		}
		if check != nil {
			proof, err := check.proof(tx, current)
			if err != nil || proof != expected {
				return errCandidateOwnership
			}
		}
		if err := m.cleanupLease(current, check); err != nil {
			return err
		}
		before, item = current, current
		if current.Status == "delivered" {
			return nil
		}
		item.Status = "quarantined"
		item.Observation = reclaiming
		item.LeaseOwner = m.owner
		item.LeaseEpoch++
		item.UpdatedAt = domid.Now()
		item.LeaseExpiresAt = m.now().UTC().Add(leaseTTL).Format(time.RFC3339Nano)
		return tx.ClaimCleanup(item, current)
	}); err != nil {
		return false, false, err
	}
	if before.Status == "delivered" {
		if err := m.verifyRemoved(ctx, item); err != nil {
			return false, false, err
		}
		cleaned = true
	} else {
		if check != nil {
			check.epoch = item.LeaseEpoch
		}
		removed, removeErr := m.removeVerifiedWorktree(ctx, item, expected, check, before.Observation)
		item.Status = "completed"
		item.Observation = "candidate tree reconciled"
		if removed {
			item.Status = "delivered"
			if check != nil && check.status == "canceled" {
				item.Status = "discarded"
			}
			if check != nil && check.archive {
				item.Observation = "ignored files preserved in retained/" + item.ID
			}
		} else if before.Status == "active" {
			item.Status, item.Observation = before.Status, before.Observation
		} else if before.Status == "quarantined" && check != nil && check.status == "canceled" {
			item.Status, item.Observation = before.Status, before.Observation
		} else if before.Observation == retainedObservation || (check != nil && check.archive && removeErr == nil) {
			item.Observation = retainedObservation
		}
		item.UpdatedAt = domid.Now()
		item.LeaseExpiresAt = item.UpdatedAt
		if err := m.store.Write(context.WithoutCancel(ctx), func(tx *store.Tx) error { return tx.SaveExecutionEpoch(item, item.LeaseEpoch) }); err != nil {
			return false, false, errors.Join(removeErr, err)
		}
		cleaned = removed
		if removeErr != nil || !removed {
			return cleaned, false, removeErr
		}
	}
	if !expected.Merged || !cleaned {
		return cleaned, false, nil
	}
	err = m.withRepoLock(real, func() error {
		if err := m.store.Read(ctx, func(tx *store.Tx) error { return cleanupAvailable(tx, item) }); err != nil {
			return err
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
		if err := m.checkReflog(ctx, real, branch, expected.Head, item.SnapshotOIDs...); err != nil {
			return err
		}
		if _, err := m.git(ctx, real, "update-ref", "--no-deref", "-d", branch, expected.Head); err != nil {
			return err
		}
		if ref, err := m.git(ctx, real, "for-each-ref", "--format=%(refname)", branch); err != nil || ref != "" {
			return errCandidateOwnership
		}
		deleted = true
		return nil
	})
	return cleaned, deleted, err
}

func (m *Manager) removeVerifiedWorktree(ctx context.Context, item domexec.WorkspaceExecution, expected DeliveredCandidate, check *inspection, previous string) (bool, error) {
	if err := m.ValidateCandidate(ctx, item); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
		if listErr := m.verifyRemoved(ctx, item); listErr != nil {
			return false, listErr
		}
		return true, nil
	}
	if err := m.checkRegistration(ctx, item, expected.Head); err != nil {
		return false, err
	}
	head, err := m.git(ctx, item.Path, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil || head != expected.Head {
		return false, errCandidateOwnership
	}
	branch, err := m.git(ctx, item.Path, "branch", "--show-current")
	if err != nil || branch != "" && branch != expected.Branch {
		return false, errCandidateOwnership
	}
	status, err := m.gitBinary(ctx, item.Path, "-c", "core.fsmonitor=false", "-c", "core.untrackedCache=false", "status", "--porcelain=v1", "-z", "--untracked-files=all", "--ignore-submodules=none")
	if err != nil || len(status) > 0 {
		return false, err
	}
	if externalUse(ctx, item.Path) {
		return false, domid.ErrExecutionBusy
	}
	if err := check.checkTarget(ctx, item.CanonicalRoot); err != nil {
		return false, err
	}
	var backup string
	extra, err := m.ignoredRemainder(ctx, item, "")
	if err != nil {
		return false, err
	}
	if len(extra) > 0 {
		if check == nil || !expected.Merged || previous == retainedObservation {
			return false, nil
		}
		if !check.archive {
			check.request, err = m.proposeArchive(ctx, item, extra)
			return false, err
		}
		backup, err = check.request.preserve(ctx, item, extra)
		if err != nil {
			return false, err
		}
	}
	err = m.withRepoLock(item.CanonicalRoot, func() error {
		if err := m.store.Read(ctx, func(tx *store.Tx) error {
			current, err := tx.Execution(item.ID)
			if err != nil {
				return err
			}
			if current.LeaseEpoch != item.LeaseEpoch || current.LeaseOwner != m.owner || current.Status != "quarantined" || current.Observation != reclaiming {
				return domid.ErrConflict
			}
			expires, err := time.Parse(time.RFC3339Nano, current.LeaseExpiresAt)
			if err != nil || !expires.After(m.now()) {
				return domid.ErrExecutionBusy
			}
			if check != nil {
				proof, err := check.proof(tx, current)
				if err != nil || proof != expected {
					return errCandidateOwnership
				}
			}
			return cleanupAvailable(tx, current)
		}); err != nil {
			return err
		}
		if err := m.ValidateCandidate(ctx, item); err != nil {
			return err
		}
		if head, err := m.git(ctx, item.Path, "--no-replace-objects", "rev-parse", "--verify", "HEAD^{commit}"); err != nil || head != expected.Head {
			return errCandidateOwnership
		}
		// Git removal does not protect ignored files or a process that entered while waiting for the lock.
		if err := m.checkRegistration(ctx, item, expected.Head); err != nil {
			return err
		}
		if err := check.checkTarget(ctx, item.CanonicalRoot); err != nil {
			return err
		}
		// The wait for the lock or a backup can outlive an earlier clean
		// status. Rebuild the tree here because Git's final check respects
		// assume-unchanged and skip-worktree, which can mask a local edit.
		reviewed, err := m.git(ctx, item.Path, "--no-replace-objects", "rev-parse", "--verify", expected.Head+"^{tree}")
		if err != nil {
			return err
		}
		actual, err := m.snapshotWorktreeTree(ctx, item.Path)
		if err != nil || reviewed != actual {
			return errCandidateOwnership
		}
		if remaining, err := m.ignoredRemainder(ctx, item, backup); err != nil || len(remaining) > 0 {
			return errCandidateOwnership
		}
		if externalUse(ctx, item.Path) {
			return domid.ErrExecutionBusy
		}
		if _, err := m.git(ctx, item.CanonicalRoot, "-c", "core.fsmonitor=false", "worktree", "remove", "--", item.Path); err != nil {
			return err
		}
		return m.verifyRemoved(ctx, item)
	})
	if err != nil {
		return false, err
	}
	return true, nil
}

func verifiedCopy(ctx context.Context, source, copyRoot string) bool {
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
		if pathscope.SensitivePath(rel) {
			return errCandidateOwnership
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
		a, err := digestCopy(ctx, path, dst)
		if err != nil {
			return err
		}
		b, err := digestCopy(ctx, other, src)
		if err != nil || !bytes.Equal(a, b) {
			return errCandidateOwnership
		}
		return nil
	}) == nil
}

func digestCopy(ctx context.Context, path string, want os.FileInfo) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !os.SameFile(want, st) || !st.Mode().IsRegular() {
		return nil, errCandidateOwnership
	}
	h := sha256.New()
	if n, err := io.Copy(h, f); err != nil || n != want.Size() {
		return nil, errCandidateOwnership
	}
	if st, err := os.Lstat(path); err != nil || !os.SameFile(want, st) || !want.ModTime().Equal(st.ModTime()) {
		return nil, errCandidateOwnership
	}
	return h.Sum(nil), nil
}

// isTaskBranchFor accepts both the default task branch and revision-suffixed
// branches created when reopening a task whose prior PR was merged or closed.
func isTaskBranchFor(tx *store.Tx, taskID, branch string) bool {
	if branch == TaskBranchName(taskID) {
		return true
	}
	t, err := tx.Task(taskID)
	if err != nil {
		return false
	}
	for rev := 2; rev <= t.CurrentRevision; rev++ {
		if branch == TaskBranchName(fmt.Sprintf("%s-r%d", taskID, rev)) {
			return true
		}
	}
	if t.PR != nil && t.PR.TaskRevision > 1 && branch == TaskBranchName(fmt.Sprintf("%s-r%d", taskID, t.PR.TaskRevision)) {
		return true
	}
	return false
}
