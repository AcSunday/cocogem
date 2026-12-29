package tasksvc

import (
	"context"
	"strings"

	"github.com/AcSunday/cocogem/internal/domain/task"
	"github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// CheckDelivery records optional post-delivery feedback. A late tab cannot
// rate newer work, modify an acceptance decision or trigger a rerun.
func (s *Service) CheckDelivery(ctx context.Context, taskID, completionID, outcome, note string, expectedVersion int) (task.CompletionRecord, error) {
	var result task.CompletionRecord
	note = strings.TrimSpace(note)
	if (outcome != "ok" && outcome != "missed") || expectedVersion < 0 || len([]rune(note)) > 280 || outcome == "ok" && note != "" {
		return result, errorf("invalid_request", "invalid delivery feedback")
	}
	var goal task.Task
	var report bool
	err := s.store.Write(ctx, func(tx *store.Tx) error {
		t, err := tx.Task(taskID)
		if err != nil {
			return err
		}
		revision, err := tx.TaskRevision(taskID, t.CurrentRevision)
		if err != nil {
			return err
		}
		records, err := tx.Completions(taskID)
		if err != nil {
			return err
		}
		if t.ID != t.RootTaskID || t.Status != "completed" || t.EvaluationStatus != "current" || len(records) == 0 {
			return errorf("conflict", "this goal has no current delivery")
		}
		result = records[len(records)-1]
		if result.ID != completionID || !result.Accepted(t, revision) || result.AutoDelivery.Incomplete() {
			return errorf("evidence_stale", "delivery changed or is incomplete")
		}
		if delivery := result.AutoDelivery; delivery != nil {
			for _, target := range delivery.Targets {
				if target.Action == workspace.PROnAcceptMergePR && !target.PRMerged {
					return errorf("conflict", "merge is unconfirmed")
				}
			}
		}
		var previous task.DeliveryFollowUp
		if result.FollowUp != nil {
			previous = *result.FollowUp
			if previous.Outcome == outcome {
				return nil
			}
		}
		if previous.Version != expectedVersion {
			return errorf("conflict", "feedback has changed")
		}
		goal = t
		report = outcome == "missed" && !previous.Reported
		result.FollowUp = &task.DeliveryFollowUp{Outcome: outcome, CheckedAt: s.now(), Version: previous.Version + 1, Reported: previous.Reported || report}
		return tx.SaveDeliveryFollowUp(result)
	})
	if err == nil && report && s.OnAcceptanceFailed != nil {
		s.OnAcceptanceFailed(context.WithoutCancel(ctx), goal.WorkspaceID, goal.ThreadID, goal.ID, "用户在交付后发现遗漏", note)
	}
	return result, err
}
