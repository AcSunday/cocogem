//go:build integration

package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/app/admission"
	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

type observationTimings struct {
	Admission, Preparation, Settlement, Finish, Wall time.Duration
}

var overlayTimingProbe func(context.Context, *store.Store) (observationTimings, int64, int64, error)

func TestObservationPerformance(t *testing.T) {
	if overlayTimingProbe == nil {
		t.Skip("run node scripts/compare-observation.mjs for paired measurements")
	}
	ctx := t.Context()
	db, _, _, admit, eng, ws, _, agent := newGlobalSkillsFixture(t, "")
	eng.active = make(map[string]context.CancelFunc)
	opts := admission.SubmitOptions{ModelAvailable: true, AllowedModels: []string{"default"}}
	dispatches := 0
	eng.Runners[""] = nativeRunnerFunc(func(_ context.Context, _ contract.Request, _ contract.Execute, observe contract.Observe) error {
		dispatches++
		if err := observe("usage", map[string]any{"known": true, "input_tokens": 128, "output_tokens": 1}); err != nil {
			return err
		}
		return observe("text", map[string]any{"text": "42"})
	})
	const warmup, samples = 5, 100
	var series []observationTimings
	var writes, bytes int64
	for i := range warmup + samples {
		view, err := eng.Tasks.CreateTask(ctx, tasksvc.CreateTaskInput{
			WorkspaceID: ws.ID, OwnerMemberID: agent.ID, AcceptedBy: "user", Goal: "Calculate 17 + 25 and reply with the number.",
		})
		if err != nil {
			t.Fatal(err)
		}
		_, priorWrites, priorBytes, err := overlayTimingProbe(ctx, db)
		if err != nil {
			t.Fatal(err)
		}
		started := time.Now()
		queued, err := admit.StartTaskRun(ctx, view.Task.ID, opts)
		if err != nil {
			t.Fatal(err)
		}
		eng.executeRun(ctx, queued)
		wall := time.Since(started)
		timing, commits, size, err := overlayTimingProbe(ctx, db)
		if err != nil {
			t.Fatal(err)
		}
		timing.Wall = wall
		if timing.Admission <= 0 || timing.Preparation <= 0 || timing.Settlement <= 0 || timing.Finish <= 0 || commits <= priorWrites {
			t.Fatal("missing timing or transaction samples")
		}
		if err := db.Read(ctx, func(tx *store.Tx) error {
			done, err := tx.Run(queued.ID)
			if err != nil {
				return err
			}
			attempts, err := tx.Attempts(done.ID)
			if err != nil {
				return err
			}
			if dispatches != i+1 || done.Status != "succeeded" || done.Delivery == nil || len(done.Delivery.MessageIDs) != 1 ||
				len(attempts) != 1 || attempts[0].Status != "succeeded" || !attempts[0].UsageKnown || attempts[0].InputTokens != 128 {
				return fmt.Errorf("task %d did not deliver one successful, metered attempt", i)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if i >= warmup {
			series = append(series, timing)
			writes += commits - priorWrites
			bytes += size - priorBytes
		}
	}
	raw, err := json.Marshal(map[string]any{"series": series, "commits": writes, "bytes": bytes, "warmup": warmup})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("D0A %s", raw)
}
