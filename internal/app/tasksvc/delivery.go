package tasksvc

import (
	"context"

	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// DeliveryVersion is computed over the ordered task subtree in the same
// read as the review surface. Include peer revisions, newest results and
// changes to the delivery destination, not just the root goal.
func DeliveryVersion(items []domtask.Task) string {
	if len(items) == 0 {
		return ""
	}
	return Digest(items)
}

// CompletionGuard runs inside the completion transaction. It must do only
// local ledger reads, never Git, network calls or file mutations.
type CompletionGuard func(*store.Tx, TaskView) error

// ReserveDelivery persists a versioned decision and the exact outstanding
// actions in the same transaction. Callers cannot request host evidence
// through the external completion API.
func (s *Service) ReserveDelivery(ctx context.Context, taskID string, in RecordCompletionInput, plan *domtask.CompletionDelivery, guard CompletionGuard) (domtask.CompletionRecord, error) {
	if guard == nil || plan == nil || plan.Version == "" || plan.Version != in.DeliveryVersion ||
		plan.Automatic != (in.EvidenceProducer == "host_observed") || !plan.Automatic && in.EvidenceProducer != "human_confirmed" {
		return domtask.CompletionRecord{}, domid.ErrConflict
	}
	if !plan.Pending && !plan.Automatic {
		return s.recordCompletion(ctx, taskID, in, false, nil, guard)
	}
	return s.recordCompletion(ctx, taskID, in, plan.Automatic, plan, guard)
}
