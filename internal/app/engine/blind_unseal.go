package engine

import (
	"context"
	"slices"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// maybeUnsealBlindBatches inspects every sealed blind batch touched by run and
// atomically unseals any batch whose logical steps (accounting for step retries)
// have all succeeded.
func (e *Engine) maybeUnsealBlindBatches(ctx context.Context, run domexec.Run) error {
	return e.Store.Write(ctx, func(tx *store.Tx) error {
		return maybeUnsealBlindBatchesTx(tx, run)
	})
}

func maybeUnsealBlindBatchesTx(tx *store.Tx, run domexec.Run) error {
	steps, err := tx.Steps(run.ID)
	if err != nil {
		return err
	}
	batchIDs := []string{}
	for _, step := range steps {
		if step.Audience == domconv.AudienceBlind && step.BlindBatchID != "" && step.UnsealedAt == "" {
			if !slices.Contains(batchIDs, step.BlindBatchID) {
				batchIDs = append(batchIDs, step.BlindBatchID)
			}
		}
	}
	if len(batchIDs) == 0 {
		return nil
	}
	for _, batchID := range batchIDs {
		allBatchSteps, err := tx.BlindBatchSteps(run.ThreadID, batchID)
		if err != nil {
			return err
		}
		if !blindBatchReadyToUnseal(allBatchSteps) {
			continue
		}
		unsealedAt := domid.Now()
		messageIDs, changed, err := tx.UnsealBlindBatch(run.ThreadID, batchID, unsealedAt)
		if err != nil {
			return err
		}
		if !changed {
			continue
		}
		if err := tx.AppendEvent(run.ID, "", "", "blind_batch_unsealed", map[string]any{
			"blind_batch_id": batchID,
			"unsealed_at":    unsealedAt,
			"message_ids":    messageIDs,
		}); err != nil {
			return err
		}
	}
	return nil
}

// blindBatchReadyToUnseal groups all steps in a blind batch by their root
// logical step ID (following RetryOfStepID chains) and returns true only when
// every logical slot has succeeded and no step in the batch is still active.
func blindBatchReadyToUnseal(steps []domexec.Step) bool {
	if len(steps) == 0 {
		return false
	}
	byID := make(map[string]domexec.Step, len(steps))
	for _, s := range steps {
		byID[s.ID] = s
	}
	originOf := func(s domexec.Step) string {
		cur := s
		visited := map[string]bool{cur.ID: true}
		for cur.RetryOfStepID != "" {
			parent, ok := byID[cur.RetryOfStepID]
			if !ok || visited[parent.ID] {
				break
			}
			visited[parent.ID] = true
			cur = parent
		}
		return cur.ID
	}
	slotSucceeded := map[string]bool{}
	for _, s := range steps {
		if s.Status == "pending" || s.Status == "running" {
			return false
		}
		origin := originOf(s)
		if _, exists := slotSucceeded[origin]; !exists {
			slotSucceeded[origin] = false
		}
		if s.Status == "succeeded" {
			slotSucceeded[origin] = true
		}
	}
	if len(slotSucceeded) == 0 {
		return false
	}
	for _, ok := range slotSucceeded {
		if !ok {
			return false
		}
	}
	return true
}
