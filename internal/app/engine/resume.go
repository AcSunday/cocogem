package engine

import (
	"context"
	"errors"
	"fmt"
	cliadapter "github.com/AcSunday/cocogem/internal/adapter"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"slices"
	"strings"
	"time"

	domexec "github.com/AcSunday/cocogem/internal/domain/execution"

	"github.com/AcSunday/cocogem/internal/proc"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	toolfs "github.com/AcSunday/cocogem/internal/tool/fs"

	// OwnedProcessAlive refuses deletion while a recorded child may still run.
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
)

func isAttemptProcessUncertain(attempt domexec.Attempt) bool {
	return attempt.Status == "uncertain" ||
		attempt.FailureKind == string(cliadapter.FailureProcessUncertain) ||
		attempt.Recovery == recoveryProcessUncertain ||
		(attempt.Process != nil && (attempt.Process.UntrackedUncertain || attempt.Process.DescendantsTruncated))
}

func (e *Engine) OwnedProcessAlive(ctx context.Context, threadID string) (bool, error) {
	var refs []*domexec.ProcessRef
	unverifiedUncertain := false
	if err := e.Store.Read(ctx, func(tx *store.Tx) error {
		runs, err := tx.Runs(threadID)
		if err != nil {
			return err
		}
		for _, run := range runs {
			attempts, err := tx.Attempts(run.ID)
			if err != nil {
				return err
			}
			for _, attempt := range attempts {
				if attempt.Status == "succeeded" || attempt.Status == "blocked" {
					continue
				}
				uncertain := isAttemptProcessUncertain(attempt)
				if attempt.Process == nil {
					if uncertain {
						unverifiedUncertain = true
					}
					continue
				}
				if attempt.Process.UntrackedUncertain || attempt.Process.DescendantsTruncated {
					unverifiedUncertain = true
					continue
				}
				if uncertain && (attempt.Process.PID <= 0 || attempt.Process.Start == "" || attempt.Process.PGID <= 0 || attempt.Process.PGID != attempt.Process.PID) {
					unverifiedUncertain = true
					continue
				}
				procCopy := *attempt.Process
				refs = append(refs, &procCopy)
			}
		}
		return nil
	}); err != nil {
		return false, err
	}
	if unverifiedUncertain {
		return true, nil
	}
	if len(refs) == 0 {
		return false, nil
	}
	snap, err := proc.Snapshot()
	if err != nil {
		return false, err
	}
	for _, ref := range refs {
		if ref.DescendantsTruncated || ref.UntrackedUncertain {
			return true, nil
		}
		root, tracked := attemptProcessTree(ref)
		if root.PGID > 0 && root.PGID == root.PID {
			alive, err := proc.TreeAliveFromSnapshot(snap, root, tracked, proc.TreeOptions{})
			if errors.Is(err, proc.ErrOwnershipUnverified) {
				return true, nil
			}
			if errors.Is(err, proc.ErrIdentityMismatch) {
				// Root PID was reused; still check any verified tracked descendants.
				if len(tracked) > 0 {
					descAlive, descErr := proc.TreeAliveFromSnapshot(snap, proc.Identity{}, tracked, proc.TreeOptions{})
					if descErr != nil {
						return false, descErr
					}
					if descAlive {
						return true, nil
					}
				}
				continue
			}
			if err != nil {
				return false, err
			}
			if alive {
				return true, nil
			}
			continue
		}
		if root.Start != "" {
			alive, err := proc.TreeAliveFromSnapshot(snap, root, nil, proc.TreeOptions{})
			if err == nil && alive {
				return true, nil
			}
		}
		if len(tracked) > 0 {
			descAlive, descErr := proc.TreeAliveFromSnapshot(snap, proc.Identity{}, tracked, proc.TreeOptions{})
			if descErr != nil {
				return false, descErr
			}
			if descAlive {
				return true, nil
			}
		}
	}
	return false, nil
}

// Resume explicitly reopens an interrupted checkpoint; canceled or failed
// work never revives, and repeated calls are idempotent once queued.
func (e *Engine) Resume(ctx context.Context, id string) (domexec.Run, error) {
	var run domexec.Run
	var steps []domexec.Step
	var attempts []domexec.Attempt
	if err := e.Store.Read(ctx, func(tx *store.Tx) error {
		var err error
		if run, err = tx.Run(id); err != nil {
			return err
		}
		// A soft-deleted conversation is not addressable through any run API
		// or resume path, even if its visible-thread guard raced the delete.
		if _, err = tx.Thread(run.ThreadID); err != nil {
			return err
		}
		if steps, err = tx.Steps(id); err != nil {
			return err
		}
		attempts, err = tx.Attempts(id)
		return err
	}); err != nil {
		return run, err
	}
	if run.Status == "queued" || run.Status == "running" {
		return run, nil
	}
	if run.Status != "interrupted" {
		return run, domid.ErrConflict
	}
	if len(e.Runners) == 0 && e.Fallback == nil {
		return run, errors.New("model is unavailable; cannot resume")
	}
	if run.ExecutionPolicy == nil {
		// Record the one-time legacy adoption before any expiry decision, so a
		// refused resume still explains which policy it applied and when.
		if err := e.Store.Write(ctx, func(tx *store.Tx) error {
			current, err := tx.Run(id)
			if err != nil {
				return err
			}
			if _, err := tx.Thread(current.ThreadID); err != nil {
				return err
			}
			if current.Status != "interrupted" {
				run = current
				return nil
			}
			storedAttempts, err := tx.Attempts(id)
			if err != nil {
				return err
			}
			storedSteps, err := tx.Steps(id)
			if err != nil {
				return err
			}
			adoptedAt, adopted := adoptPolicy(&current, e.EffectiveLimits(), storedAttempts, time.Now())
			if !adopted {
				run = current
				return nil
			}
			if adoptStepClocks(storedSteps, storedAttempts, *current.ExecutionPolicy, adoptedAt) {
				for _, step := range storedSteps {
					if err := tx.SaveStep(step); err != nil {
						return err
					}
				}
			}
			if err := tx.UpdateRunBody(current); err != nil {
				return err
			}
			if err := tx.AppendEvent(id, "", "", "legacy_policy_adopted", map[string]any{"adopted_at": current.PolicyAdoptedAt, "policy": current.ExecutionPolicy}); err != nil {
				return err
			}
			run = current
			return nil
		}); err != nil {
			return run, err
		}
		if run.Status == "queued" || run.Status == "running" {
			return run, nil
		}
		if run.Status != "interrupted" {
			return run, domid.ErrConflict
		}
	}
	if run.SkillSnapshot != "" {
		hash, err := e.runSkillSnapshotHash(run)
		if err != nil || hash != run.SkillSnapshot {
			return run, errors.New("shared skill version changed; start a new run")
		}
	}
	// Resume is a human action: the user is unlocking the interrupted state on
	// the candidate that already exists.
	if err := verifyResumeProcesses(attempts, true); err != nil {
		return run, err
	}
	reason, changes := e.checkAdapters(ctx, run, steps, attempts)
	if reason != "" {
		return run, errors.New(reason)
	}
	identities := e.resumeIdentities(ctx, run, steps, attempts)
	var expiredResumeErr error
	err := e.Store.Write(ctx, func(tx *store.Tx) error {
		current, err := tx.Run(id)
		if err != nil {
			return err
		}
		// Re-check visibility inside the final transaction; a competing
		// soft-delete may have committed after the initial read.
		if _, err := tx.Thread(current.ThreadID); err != nil {
			return err
		}
		if current.Status == "queued" {
			run = current
			return nil
		}
		if current.Status != "interrupted" {
			return domid.ErrConflict
		}
		active, err := tx.Active()
		if err != nil {
			return err
		}
		for _, other := range active {
			if other.ThreadID == current.ThreadID && other.ID != current.ID {
				return domid.ErrConflict
			}
		}
		workspace, err := tx.Workspace(current.WorkspaceID)
		if err != nil || workspace.Root != current.Workspace.Root {
			return errors.New("source directory authorization changed; start a new run")
		}
		if err := toolfs.ValidateSourceRoot(current.Workspace.Root, e.AllowedRoots); err != nil {
			return errors.New("source directory authorization changed; start a new run")
		}
		stored, err := tx.Steps(id)
		if err != nil {
			return err
		}
		storedAttempts, err := tx.Attempts(id)
		if err != nil {
			return err
		}
		now := time.Now()
		adoptedAt, adopted := adoptPolicy(&current, e.EffectiveLimits(), storedAttempts, now)
		policy := domexec.ExecutionPolicy{}
		if current.ExecutionPolicy != nil {
			policy = *current.ExecutionPolicy
		}
		if adoptStepClocks(stored, storedAttempts, policy, adoptedAt) {
			for _, step := range stored {
				if err := tx.SaveStep(step); err != nil {
					return err
				}
			}
		}
		expiryKind, expiryReason := "", ""
		if deadline := parseMoment(current.DeadlineAt); expired(deadline, now) {
			expiryKind, expiryReason = failureRunTimeout, "run_timeout: the frozen run deadline has expired; resume cannot extend it, start a new run"
		}
		if expiryKind == "" {
			for _, step := range stored {
				if step.Status == "succeeded" || step.Status == "skipped" || step.Status == "failed" {
					continue
				}
				if deadline := parseMoment(step.DeadlineAt); expired(deadline, now) {
					expiryKind, expiryReason = failureStepTimeout, "step_timeout: a frozen step deadline has expired; resume cannot extend it, start a new run"
					break
				}
			}
		}
		if expiryKind != "" {
			// An expired checkpoint becomes a durable failed outcome; leaving
			// the run interrupted would let a later resume retry past its budget.
			for _, step := range stored {
				if step.Status == "succeeded" || step.Status == "failed" || step.Status == "skipped" {
					continue
				}
				if expiryKind == failureRunTimeout || expired(parseMoment(step.DeadlineAt), now) {
					step.Status, step.FailureKind, step.Error = "failed", expiryKind, expiryReason
				} else {
					step.Status, step.FailureKind, step.Error = "skipped", "", "run ended because a frozen deadline expired"
				}
				if err := tx.SaveStep(step); err != nil {
					return err
				}
				if err := tx.AppendEvent(id, step.ID, step.AgentID, "step_finished", step); err != nil {
					return err
				}
			}
			if err := transitionMessages(tx, id, current.ThreadID, map[string]bool{"processing": true}, "interrupted", "message_finished"); err != nil {
				return err
			}
			current.Status = "failed"
			current.FailureKind = expiryKind
			current.Error = expiryReason
			current.FinishedAt = domid.Now()
			if err := tx.TransitionRun("interrupted", current); err != nil {
				return err
			}
			if err := tx.AppendEvent(id, "", "", "run_finished", current); err != nil {
				return err
			}
			run = current
			expiredResumeErr = errors.New(expiryReason)
			return nil
		}
		for _, step := range stored {
			if step.Status == "failed" {
				return errors.New("a failed step cannot be resumed; start a new run")
			}
		}
		for _, step := range stored {
			if step.Status == "succeeded" || step.Status == "skipped" || step.Status == "failed" {
				continue
			}
			latest := latestAttempt(storedAttempts, step.ID)
			if latest == nil || latest.FailureKind != string(cliadapter.FailureContextOverflow) || latest.Recovery != "context_fresh" {
				continue
			}
			if latest.CheckpointStart == "" || latest.CheckpointStart != latest.CheckpointDigest {
				continue
			}
			value := identities[step.ID]
			digest, digestErr := e.planDigestFor(tx, current, step, value.adapter, value.connection, latest.SourceIDs)
			if digestErr != nil {
				return fmt.Errorf("context_overflow_replay_unverified: %w", digestErr)
			}
			if latest.InputPlanDigest != "" && digest == latest.InputPlanDigest {
				return errors.New("context_overflow_replay_blocked: the fresh attempt exhausted the same input plan without new content; change the input plan or start a new run")
			}
		}
		for _, step := range stored {
			if step.Status != "succeeded" && step.Status != "skipped" {
				if err := e.validateMember(tx, current, step.AgentID); err != nil {
					return err
				}
			}
			if step.Status == "running" || step.Status == "interrupted" || step.Status == "canceled" {
				step.Status = "pending"
				step.Error = ""
				step.FailureKind = ""
				if err := tx.SaveStep(step); err != nil {
					return err
				}
			}
		}
		current.Status = "queued"
		current.Error = ""
		current.FailureKind = ""
		current.FinishedAt = ""
		current.BudgetStarted = false
		current.BudgetReserved = false
		current.RecoveryCount++
		current.RecoveredAt = domid.Now()
		current.RecoveryNote = "manual_resume"
		if len(changes) > 0 {
			current.RecoveryNote += ";cli_changed:" + strings.Join(changes, ",")
			if err := tx.AppendEvent(id, "", "", "cli_changed", map[string]any{"executors": changes, "reason": "manual_resume"}); err != nil {
				return err
			}
		}
		if adopted {
			if err := tx.AppendEvent(id, "", "", "legacy_policy_adopted", map[string]any{"adopted_at": current.PolicyAdoptedAt, "policy": current.ExecutionPolicy}); err != nil {
				return err
			}
		}
		if err := tx.ReopenRun(current); err != nil {
			return err
		}
		run = current
		return tx.AppendEvent(id, "", "", "run_resumed", current)
	})
	if err != nil {
		return run, err
	}
	if expiredResumeErr != nil {
		return run, expiredResumeErr
	}
	return run, nil
}

func latestAttempt(attempts []domexec.Attempt, stepID string) *domexec.Attempt {
	var latest *domexec.Attempt
	for index := range attempts {
		if attempts[index].StepID != stepID {
			continue
		}
		if latest == nil || attempts[index].Number > latest.Number {
			candidate := attempts[index]
			latest = &candidate
		}
	}
	return latest
}

// verifyResumeProcesses refuses to reopen a checkpoint while any recorded
// process group may still be alive or its ownership cannot be proven.
//
// A human resume is different from an automatic replay: the user is explicitly
// confirming the current candidate state, so a step that already wrote files is
// resumed in place instead of being blocked forever. The machine path still
// stops, because replaying an unobserved effect without a human decision is not
// safe.
func (e *Engine) verifyResumeProcesses(attempts []domexec.Attempt) error {
	return verifyResumeProcesses(attempts, false)
}

// verifyResumeProcesses is shared by the automatic and human paths.
func verifyResumeProcesses(attempts []domexec.Attempt, humanConfirmed bool) error {
	for _, attempt := range attempts {
		uncertain := isAttemptProcessUncertain(attempt)
		if uncertain && attempt.Process == nil {
			// Without a recorded identity there is no way to prove the owned
			// group exited; never skip it and dispatch beside it. A human resume
			// still needs a stopped process, but not a recorded identity.
			if humanConfirmed {
				continue
			}
			return ErrRecoveryUncertain
		}
		// Never skip a failed attempt that also carries unverified process state
		// (for example a confirmed auth/protocol/timeout failure joined with
		// FailureProcessUncertain while an escaped descendant is still alive).
		if attempt.Status == "succeeded" || attempt.Status == "blocked" || (attempt.Status == "failed" && !uncertain) {
			continue
		}
		if attempt.Process == nil {
			continue
		}
		root, tracked := attemptProcessTree(attempt.Process)
		if attempt.Process.Start == "" || attempt.Process.PGID <= 0 || attempt.Process.PGID != attempt.Process.PID {
			// Even on human-confirmed resume, never skip verifiable live descendants.
			if len(tracked) > 0 {
				if descAlive, err := proc.TreeAlive(proc.Identity{}, tracked); err != nil || descAlive {
					return ErrRecoveryUncertain
				}
			}
			if humanConfirmed {
				continue
			}
			return ErrRecoveryUncertain
		}
		if alive, err := proc.TreeAlive(root, tracked); err != nil || alive {
			return ErrRecoveryUncertain
		}
		if (attempt.Process.DescendantsTruncated || attempt.Process.UntrackedUncertain) && !humanConfirmed {
			return ErrRecoveryUncertain
		}
	}
	return nil
}

type resumeIdentity struct {
	adapter    contract.AdapterInfo
	connection contract.ConnectionInfo
}

// resumeIdentities freezes the adapter and connection of every step that needs
// a fresh-attempt replay check, before the final resume transaction begins.
func (e *Engine) resumeIdentities(ctx context.Context, run domexec.Run, steps []domexec.Step, attempts []domexec.Attempt) map[string]resumeIdentity {
	identities := map[string]resumeIdentity{}
	for _, step := range steps {
		if step.Status == "succeeded" || step.Status == "skipped" || step.Status == "failed" {
			continue
		}
		latest := latestAttempt(attempts, step.ID)
		if latest == nil || latest.FailureKind != string(cliadapter.FailureContextOverflow) || latest.Recovery != "context_fresh" {
			continue
		}
		index := slices.IndexFunc(run.Agents, func(a domws.Agent) bool { return a.ID == step.AgentID })
		if index < 0 {
			continue
		}
		member := run.Agents[index]
		value := resumeIdentity{}
		if member.Executor != "" && e.Adapters != nil {
			value.adapter, _ = e.Adapters.Check(ctx, member.Executor)
			value.connection, _, _ = e.connectionInfo(ctx, member.Executor, member.Model, member.ThinkingLevel)
		}
		identities[step.ID] = value
	}
	return identities
}
