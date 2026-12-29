package engine

import (
	"context"
	"log/slog"
	"time"

	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/worktree"
)

// SweepWorktrees is called by the existing maintenance ticker. Only old
// terminal work is considered, never arbitrary filesystem or repository
// entries. The cursor and one-inference cap bound each pass. Retained
// candidates get a cooldown via the durable execution update timestamp.
func (e *Engine) SweepWorktrees(ctx context.Context, after string) string {
	if e == nil || e.Executions == nil || e.Store == nil || ctx.Err() != nil {
		return after
	}
	const page = 12
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	var items []domexec.WorkspaceExecution
	if err := e.Store.Read(ctx, func(tx *store.Tx) error {
		var err error
		items, err = tx.StaleWorktrees(after, time.Now().Add(-2*time.Hour), page)
		return err
	}); err != nil {
		if ctx.Err() == nil {
			slog.Warn("worktree inspection unavailable", "error", err)
		}
		return after
	}
	var consulted bool
	advisor := func(ctx context.Context, evidence worktree.CleanupEvidence) string {
		if consulted || e.Learning == nil {
			return ""
		}
		result := e.Learning.AdviseCleanup(ctx, evidence)
		consulted = result != ""
		return result
	}
	for _, item := range items {
		if ctx.Err() != nil {
			return after
		}
		after = item.ID
		if item.ThreadID == "" {
			continue
		}
		if alive, err := e.OwnedProcessAlive(ctx, item.ThreadID); err != nil || alive {
			continue
		}
		if err := e.Executions.ReclaimIdle(ctx, item, advisor); err != nil && ctx.Err() == nil {
			slog.Debug("retained worktree after inspection", "execution_id", item.ID, "error", err)
		}
	}
	if len(items) < page {
		return ""
	}
	return after
}
