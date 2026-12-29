package worktree

import (
	"context"
	"time"

	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	"github.com/AcSunday/cocogem/internal/security/pathscope"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// CleanupAdvisor receives metadata only. An empty response means no call was
// available. Only "archive" requests preservation outside the worktree.
type CleanupAdvisor func(context.Context, CleanupEvidence) string

type inspection struct {
	epoch, revision           int
	status, workspace, origin string
	target                    *domtask.ChangeTarget
	request                   *archivePlan
	archive                   bool
}

// ReclaimIdle revisits only durable, terminal tasks. A previous PR approval,
// an expired lease, or a model's opinion alone is never a delivery proof.
func (m *Manager) ReclaimIdle(ctx context.Context, candidate domexec.WorkspaceExecution, advise CleanupAdvisor) error {
	check := &inspection{epoch: candidate.LeaseEpoch}
	var proof DeliveredCandidate
	if err := m.store.Read(ctx, func(tx *store.Tx) error {
		task, err := tx.Task(candidate.TaskID)
		if err != nil {
			return err
		}
		ws, err := tx.Workspace(task.WorkspaceID)
		if err != nil {
			return err
		}
		check.revision, check.status, check.workspace, check.target = task.CurrentRevision, task.Status, ws.Root, task.ChangeTarget
		if task.PR != nil {
			check.origin = task.PR.RepoURL
		}
		proof, err = check.proof(tx, candidate)
		return err
	}); err != nil {
		return err
	}

	clean, deleted, err := m.cleanup(ctx, proof, check)
	// No repository lock, write transaction or lease around inference. On
	// return, re-claim the same task/version and repeat all local checks.
	if err == nil && !clean && check.request != nil && advise != nil {
		switch advise(ctx, check.request.evidence) {
		case "archive":
			check.archive = true
			clean, deleted, err = m.cleanup(ctx, proof, check)
		case "", "retry": // unavailable or deferred until the next cooldown
			return nil
		default:
			return m.store.Write(context.WithoutCancel(ctx), func(tx *store.Tx) error {
				item, err := tx.Execution(candidate.ID)
				if err != nil {
					return err
				}
				if item.Status != "completed" || item.LeaseEpoch != check.epoch {
					return domid.ErrConflict
				}
				item.Observation = retainedObservation
				return tx.SaveExecutionEpoch(item, item.LeaseEpoch)
			})
		}
	}
	if clean && proof.Merged {
		// Repair the task projection even if branch cleanup was interrupted.
		saveErr := m.store.Write(context.WithoutCancel(ctx), func(tx *store.Tx) error {
			task, err := tx.Task(candidate.TaskID)
			if err != nil {
				return err
			}
			if !check.matches(task, candidate) {
				return domid.ErrConflict
			}
			task.PR.WorktreeCleaned = true
			task.PR.BranchDeleted = task.PR.BranchDeleted || deleted
			task.PR.UpdatedAt = domid.Now()
			return tx.SaveTask(task, task.CurrentRevision)
		})
		if saveErr != nil {
			return saveErr
		}
	}
	return err
}

func (c *inspection) matches(task domtask.Task, item domexec.WorkspaceExecution) bool {
	state := task.PR
	return task.Status == "completed" && task.CurrentRevision == c.revision && state != nil &&
		state.ExecutionID == item.ID && state.TaskRevision == c.revision && state.Status == domtask.PRStatusMerged &&
		state.PRNumber > 0 && state.PRURL != "" && state.BaseSHA == item.BaseRevision &&
		state.PushedCommitSHA == item.LastCommittedOID && state.HeadCommitSHA == item.LastCommittedOID &&
		state.BranchName == item.BranchName && state.BranchName != "" && item.PRMode
}

func (c *inspection) proof(tx *store.Tx, item domexec.WorkspaceExecution) (DeliveredCandidate, error) {
	var proof DeliveredCandidate
	task, err := tx.Task(item.TaskID)
	if err != nil {
		return proof, err
	}
	if item.LeaseEpoch != c.epoch || item.WorkspaceID != task.WorkspaceID || item.ThreadID != task.ThreadID ||
		task.CurrentRevision != c.revision || task.Status != c.status || (task.Status != "completed" && task.Status != "canceled") {
		return proof, domid.ErrConflict
	}
	ws, err := tx.Workspace(task.WorkspaceID)
	if err != nil {
		return proof, err
	}
	root, err := canonical(ws.Root)
	if err != nil || c.workspace != ws.Root || !pathscope.ScopeContains(root, item.CanonicalRoot) {
		return proof, errCandidateOwnership
	}
	if task.ChangeTarget != nil {
		if c.target == nil || *c.target != *task.ChangeTarget || !task.ChangeTarget.Git || task.ChangeTarget.Root != item.CanonicalRoot {
			return proof, errCandidateOwnership
		}
	} else if c.target != nil || root != item.CanonicalRoot {
		return proof, errCandidateOwnership
	}
	proof = DeliveredCandidate{ExecutionID: item.ID, TaskID: task.ID, Root: item.CanonicalRoot, Branch: item.BranchName, Head: item.BaseRevision}
	if task.PR == nil && item.BranchName == "" && item.LastCommittedOID == "" {
		// An untouched detached checkout, including an abandoned task with
		// no private commits. Local modifications still block removal.
		return proof, nil
	}
	if !c.matches(task, item) || c.origin == "" || task.PR.RepoURL != c.origin || ws.DeliveryFor(task).RepoURL != c.origin || task.PR.BaseBranch != item.BaseBranch {
		return DeliveredCandidate{}, errCandidateOwnership
	}
	proof.Head, proof.Merged = item.LastCommittedOID, true
	return proof, nil
}

func (m *Manager) cleanupLease(item domexec.WorkspaceExecution, check *inspection) error {
	switch item.Status {
	case "completed", "delivered":
		return nil
	case "quarantined":
		if item.Observation != reclaiming {
			return domid.ErrConflict
		}
	case "active":
		if check == nil || check.status != "canceled" {
			return domid.ErrExecutionBusy
		}
	default:
		return domid.ErrExecutionBusy
	}
	expires, err := time.Parse(time.RFC3339Nano, item.LeaseExpiresAt)
	if err != nil || expires.After(m.now()) {
		return domid.ErrExecutionBusy
	}
	return nil
}

func (c *inspection) checkTarget(ctx context.Context, root string) error {
	if c == nil {
		return nil
	}
	if c.target != nil {
		if err := ValidateChangeTarget(ctx, c.workspace, c.target); err != nil {
			return err
		}
	}
	if c.origin != "" {
		return CheckPRDestination(ctx, root, c.origin)
	}
	return nil
}
