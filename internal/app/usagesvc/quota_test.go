package usagesvc

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func TestQuotaSummaryNeverAddsReportedBalances(t *testing.T) {
	older := domtask.ResourceWait{Reason: "quota", Source: "adapter", Provider: "fixture", AgentID: "a", SubscriptionRef: "shared", ObservedAt: "2026-12-16T09:00:00Z", Remaining: new(12)}
	newer := older
	newer.AgentID, newer.ObservedAt, newer.Remaining = "b", "2026-12-16T09:10:00Z", new(5)
	unknown := older
	unknown.SubscriptionRef = ""
	items := []domtask.ResourceWait{newer, older, unknown, unknown}
	totals := summarizeQuotas(items, UsageQuery{})
	if len(totals) != 2 || !totals[0].SubscriptionKnown || totals[0].Remaining == nil || *totals[0].Remaining != 5 ||
		totals[0].WaitingTasks != 2 || totals[1].SubscriptionKnown || totals[1].Remaining != nil || totals[1].WaitingTasks != 2 {
		t.Fatalf("quota groups = %+v", totals)
	}
	if filtered := summarizeQuotas(items, UsageQuery{AgentID: "b"}); len(filtered) != 1 || filtered[0].WaitingTasks != 1 {
		t.Fatalf("filtered = %+v", filtered)
	}
}

func TestQuotaUsageScaleAndQueryCount(t *testing.T) {
	measure := func(waiting int) (p50, p95 time.Duration, queries int64) {
		t.Helper()
		db, err := store.Open(filepath.Join(t.TempDir(), fmt.Sprintf("usage-%d.sqlite", waiting)))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		wsID := "ws-scale"
		now := domid.Now()
		if err := db.Write(t.Context(), func(tx *store.Tx) error {
			if err := tx.SaveWorkspace(domws.Workspace{ID: wsID, Name: "Scale", Revision: 1, CreatedAt: now}); err != nil {
				return err
			}
			for i := range 100 {
				thID := fmt.Sprintf("th-%03d", i)
				tkID := fmt.Sprintf("tk-%03d", i)
				if err := tx.SaveThread(domconv.Thread{ID: thID, WorkspaceID: wsID, Title: thID, Revision: 1, UpdatedAt: now}); err != nil {
					return err
				}
				tk := domtask.Task{
					ID: tkID, WorkspaceID: wsID, ThreadID: thID, Title: tkID,
					CurrentRevision: 1, RootTaskID: tkID, BudgetAccountID: "b-" + tkID,
					Status: "ready", EvaluationStatus: "incomplete", CreatedAt: now, UpdatedAt: now,
				}
				if i < waiting {
					rem := max(0, 10-i)
					tk.Status = "waiting"
					tk.WaitingReason = "quota_exhausted"
					tk.ResourceWait = &domtask.ResourceWait{
						RunID: "run-" + tkID, AgentID: "agent-a", Reason: "quota_exhausted",
						ObservedAt: now, ResumeCondition: "wait", PendingStepRef: "step-" + tkID,
						Source: "adapter", Provider: "codex",
						SubscriptionRef: fmt.Sprintf("sub-%d", i%3),
						Remaining:       &rem,
					}
				}
				if err := tx.InsertTask(tk); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		svc := New(db)
		// Warmup
		if _, err := svc.UsageReport(t.Context(), UsageQuery{WorkspaceID: wsID}); err != nil {
			t.Fatal(err)
		}
		const rounds = 25
		durations := make([]time.Duration, 0, rounds)
		qBefore := db.QueryCount()
		for range rounds {
			start := time.Now()
			report, err := svc.UsageReport(t.Context(), UsageQuery{WorkspaceID: wsID})
			durations = append(durations, time.Since(start))
			if err != nil {
				t.Fatal(err)
			}
			if report.TaskOutcomes == nil || report.TaskOutcomes.Started != 0 {
				t.Fatal("queued tasks without a run must not count as started goals")
			}
			totalWaiting := 0
			for _, g := range report.ResourceQuotas {
				totalWaiting += g.WaitingTasks
			}
			if totalWaiting != waiting {
				t.Fatalf("waiting tasks = %d, want %d", totalWaiting, waiting)
			}
		}
		qDelta := (db.QueryCount() - qBefore) / rounds
		slices.Sort(durations)
		return durations[rounds/2], durations[(rounds*95)/100], qDelta
	}

	baseP50, baseP95, baseQ := measure(0)
	waitP50, waitP95, waitQ := measure(20)
	deltaP50 := waitP50 - baseP50
	deltaP95 := waitP95 - baseP95
	t.Logf("100 tasks: 0 waiting -> p50=%v p95=%v sql/req=%d | 20 waiting -> p50=%v p95=%v sql/req=%d | delta_p50=%v delta_p95=%v",
		baseP50, baseP95, baseQ, waitP50, waitP95, waitQ, deltaP50, deltaP95)
	if baseQ > 3 {
		t.Fatalf("queried delivery history without any task runs: %d queries", baseQ)
	}
	if waitQ != baseQ {
		t.Fatalf("expected O(1) identical SQL query count per UsageReport: base=%d waiting=%d", baseQ, waitQ)
	}
	if deltaP50 > 15*time.Millisecond {
		t.Fatalf("usage summary p50 regression %v > 15ms budget", deltaP50)
	}
}
