package engine

import (
	"os"
	"testing"
	"time"

	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func TestSweepWorktreesOnlyReclaimsOldInactiveCanceledCheckouts(t *testing.T) {
	e, run, provider, _ := nestedDelivery(t)
	ctx := t.Context()
	when := time.Now().UTC().Format(time.RFC3339Nano)
	mark := func() {
		t.Helper()
		if err := e.Store.Write(ctx, func(tx *store.Tx) error {
			task, err := tx.Task(run.TaskID)
			if err != nil {
				return err
			}
			task.Status, task.UpdatedAt = "canceled", when
			if err := tx.SaveTask(task, task.CurrentRevision); err != nil {
				return err
			}
			item, err := tx.Execution(run.ExecutionRef)
			if err != nil {
				return err
			}
			item.LeaseExpiresAt, item.UpdatedAt = when, when
			return tx.SaveExecutionEpoch(item, item.LeaseEpoch)
		}); err != nil {
			t.Fatal(err)
		}
	}
	mark()
	e.SweepWorktrees(ctx, "")
	if _, err := os.Stat(run.ExecutionRoot); err != nil {
		t.Fatal("touched a fresh checkout")
	}
	when = time.Now().Add(-24 * time.Hour).UTC().Format(time.RFC3339Nano)
	mark()
	e.SweepWorktrees(ctx, "")
	if _, err := os.Stat(run.ExecutionRoot); err != nil {
		t.Fatal("touched a running checkout")
	}
	finishDeliveryRun(t, e, run)
	e.SweepWorktrees(ctx, "")
	if _, err := os.Stat(run.ExecutionRoot); err != nil {
		t.Fatal("ignored cooldown")
	}
	mark()
	e.SweepWorktrees(ctx, "")
	if _, err := os.Stat(run.ExecutionRoot); !os.IsNotExist(err) {
		t.Fatalf("stale terminal checkout still exists: %v", err)
	}
	if len(provider.createCalls)+len(provider.mergeCalls) != 0 {
		t.Fatal("maintenance replayed a remote effect")
	}
}
