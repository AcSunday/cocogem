package engine

import (
	"errors"

	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func grantDigest(g domws.RepositoryGrant, s domws.Settings) string {
	return tasksvc.Digest([]any{g, s.PermissionEpoch, s.EffectivePRDeliveryPolicy().MergeStrategy})
}

// Independent QA is internal task work. Its reservation cannot authorize
// a push, acceptance or merge, including when a new grant is added later.
func internalQADigest(pr *domtask.TaskPRState, s domws.Settings) string {
	if p := s.DeliveryAutomation; p != nil {
		if p.Paused {
			return ""
		}
		for _, grant := range p.Repositories {
			if grant.RepoURL == pr.RepoURL && grant.BaseBranch == pr.BaseBranch && grant.Paused {
				return ""
			}
		}
	}
	return tasksvc.Digest([]any{"qa", pr.HeadCommitSHA, pr.RepoURL, pr.BaseBranch, s.PermissionEpoch})
}

func reportGrantDigest(s domws.Settings) string {
	return tasksvc.Digest([]any{domtask.ScopeReport, s.PermissionEpoch, true})
}

// A queue slot is not consent to spend a model call later. An unstarted
// review can be withdrawn without abandoning the already delivered work.
func (e *Engine) cancelWithdrawnReview(tx *store.Tx, r domexec.Run) (bool, error) {
	t, err := tx.Task(r.TaskID)
	if err != nil {
		return false, err
	}
	a := t.Automation
	if a == nil || a.RunID != r.ID || a.Phase != domtask.AutomationReview || r.ContinuedFromRun == "" {
		return false, nil
	}
	settings, err := tx.Settings()
	if err != nil {
		return false, err
	}
	policy := settings.DeliveryAutomation
	digest := ""
	if a.Category == domtask.ScopeCombination {
		tree, err := tx.TaskTree(t.ID)
		if err != nil {
			return false, err
		}
		d, err := e.combinationParts(tx, t, r, tree)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return false, err
		}
		if err == nil && d.allowed() {
			digest = d.digest
		}
	} else if a.Category == domtask.ScopeReport && policy.ReportsEnabled() {
		digest = reportGrantDigest(settings)
	} else if pr := t.PR; pr != nil && pr.RunID == r.ContinuedFromRun {
		if grant, ok := policy.Grant(pr.RepoURL, pr.BaseBranch, pr.Assessment); ok {
			digest = grantDigest(grant, settings)
		} else {
			digest = internalQADigest(pr, settings)
		}
	}
	if digest != "" && digest == a.GrantDigest && matchesPREvaluation(r, t) {
		return false, nil
	}
	original, err := tx.Run(r.ContinuedFromRun)
	if err != nil {
		return false, err
	}
	steps, err := tx.Steps(r.ID)
	if err != nil {
		return false, err
	}
	now := domid.Now()
	for _, s := range steps {
		if s.Status == "pending" {
			s.Status = "canceled"
			if err := tx.SaveStep(s); err != nil {
				return false, err
			}
		}
	}
	r.Status, r.FinishedAt, r.ReservationReleaseReason = "canceled", now, "review_withdrawn"
	if err := tx.TaskRunFinished(r); err != nil {
		return false, err
	}
	r.BudgetReserved = false
	if err := tx.SaveRun(r); err != nil {
		return false, err
	}
	if err := tx.AppendEvent(r.ID, "", "", "run_canceled", r); err != nil {
		return false, err
	}
	t, err = tx.Task(t.ID)
	if err != nil {
		return false, err
	}
	t.Automation = &domtask.DeliveryAutomation{RunID: original.ID, Category: a.Category, Phase: domtask.AutomationManual, Reason: "permission"}
	t.UpdatedAt = now
	if err := tx.SaveTask(t, t.CurrentRevision); err != nil {
		return false, err
	}
	if t.ParentID != "" {
		if _, err := e.tasks().OnChildTaskSettledInTx(tx, t.ID, "review_withdrawn:"+r.ID); err != nil {
			return false, err
		}
	}
	if matchesPREvaluation(original, t) && t.Status == "ready" {
		return true, e.tasks().RecordRunNotificationInTx(tx, original)
	}
	return true, nil
}
