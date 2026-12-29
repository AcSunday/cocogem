package usagesvc

import (
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"math"
	"path/filepath"
	"testing"
)

func TestUsageReportAggregatesTokensCacheCostFiltersAndBoundedQueries(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	svc := New(db)
	// Fixed clock: 2026-11-22 10:30:00 +08:00 (02:30:00Z)
	svc.now = func() string { return "2026-11-22T02:30:00Z" }

	ws1 := domws.Workspace{ID: "ws-1", Name: "Alpha", Revision: 1, CreatedAt: "2026-11-01T00:00:00Z"}
	ws2 := domws.Workspace{ID: "ws-2", Name: "Beta", Revision: 1, CreatedAt: "2026-11-01T00:00:00Z"}
	ag1 := domws.Agent{ID: "ag-1", DisplayName: "Architect", Handle: "architect", Executor: "claude", Model: "claude-sonnet-4-6", Revision: 1}
	ag2 := domws.Agent{ID: "ag-2", DisplayName: "Builder", Handle: "builder", Executor: "codex", Model: "gpt-5.4", Revision: 1}
	th1 := domconv.Thread{ID: "th-1", WorkspaceID: "ws-1", Title: "Refactor auth", CoordinatorID: "ag-1", AgentIDs: []string{"ag-1"}, Revision: 1, UpdatedAt: "2026-11-22T02:00:00Z"}
	th2 := domconv.Thread{ID: "th-2", WorkspaceID: "ws-2", Title: "Deleted experiment", CoordinatorID: "ag-2", AgentIDs: []string{"ag-2"}, Revision: 1, UpdatedAt: "2026-11-20T05:00:00Z", DeletedAt: "2026-11-21T00:00:00Z"}

	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		for _, ws := range []domws.Workspace{ws1, ws2} {
			if err := tx.SaveWorkspace(ws); err != nil {
				return err
			}
		}
		for _, ag := range []domws.Agent{ag1, ag2} {
			if err := tx.SaveAgent(ag); err != nil {
				return err
			}
		}
		for _, th := range []domconv.Thread{th1, th2} {
			if err := tx.SaveThread(th); err != nil {
				return err
			}
		}
		// Run 1 (today 09:15 +08:00 = 01:15Z): Claude succeeded with cache + reported cost.
		if err := tx.InsertRun(domexec.Run{ID: "run-1", WorkspaceID: "ws-1", ThreadID: "th-1", Status: "succeeded", CreatedAt: "2026-11-22T01:15:00Z"}, "k1", "h1"); err != nil {
			return err
		}
		if err := tx.SaveStep(domexec.Step{ID: "step-1", RunID: "run-1", AgentID: "ag-1", AgentName: "Architect", Status: "succeeded"}); err != nil {
			return err
		}
		if err := tx.SaveAttempt(domexec.Attempt{
			ID: "att-1", RunID: "run-1", StepID: "step-1", Number: 1, Status: "succeeded",
			Executor: "claude", Model: "claude-sonnet-4-6", ResolvedModel: "claude-sonnet-4-6",
			UsageKnown: true, UsageCompleteness: "known",
			InputTokens: 300, OutputTokens: 150, CacheReadTokens: 2000, CacheCreationTokens: 500,
			ReportedCostUSD: 0.0125, CostKnown: true,
			StartedAt: "2026-11-22T01:15:00Z", FinishedAt: "2026-11-22T01:16:00Z",
		}); err != nil {
			return err
		}
		// Attempt 2 on Run 1 (today 10:05 +08:00 = 02:05Z): failed attempt with unknown usage.
		if err := tx.SaveAttempt(domexec.Attempt{
			ID: "att-2", RunID: "run-1", StepID: "step-1", Number: 2, Status: "failed",
			Executor: "claude", Model: "claude-sonnet-4-6",
			UsageKnown: false, UsageCompleteness: "unknown",
			StartedAt: "2026-11-22T02:05:00Z", FinishedAt: "2026-11-22T02:05:30Z",
		}); err != nil {
			return err
		}
		// Run 2 (2 days ago, in trashed thread th-2): Codex failed attempt that still consumed tokens (no USD cost).
		if err := tx.InsertRun(domexec.Run{ID: "run-2", WorkspaceID: "ws-2", ThreadID: "th-2", Status: "failed", CreatedAt: "2026-11-20T05:00:00Z"}, "k2", "h2"); err != nil {
			return err
		}
		if err := tx.SaveStep(domexec.Step{ID: "step-2", RunID: "run-2", AgentID: "ag-2", AgentName: "Builder", Status: "failed"}); err != nil {
			return err
		}
		if err := tx.SaveAttempt(domexec.Attempt{
			ID: "att-3", RunID: "run-2", StepID: "step-2", Number: 1, Status: "failed",
			Executor: "codex", Model: "gpt-5.4", ResolvedModel: "gpt-5.4",
			UsageKnown: true, UsageCompleteness: "known",
			InputTokens: 400, OutputTokens: 100, CacheReadTokens: 1600,
			StartedAt: "2026-11-20T05:00:00Z", FinishedAt: "2026-11-20T05:01:00Z",
		}); err != nil {
			return err
		}
		// Run 3 (40 days ago): outside 7d and 30d, visible in "all".
		if err := tx.InsertRun(domexec.Run{ID: "run-3", WorkspaceID: "ws-1", ThreadID: "th-1", Status: "succeeded", CreatedAt: "2026-10-10T01:00:00Z"}, "k3", "h3"); err != nil {
			return err
		}
		if err := tx.SaveStep(domexec.Step{ID: "step-3", RunID: "run-3", AgentID: "ag-1", AgentName: "Architect", Status: "succeeded"}); err != nil {
			return err
		}
		return tx.SaveAttempt(domexec.Attempt{
			ID: "att-4", RunID: "run-3", StepID: "step-3", Number: 1, Status: "succeeded",
			Executor: "claude", Model: "claude-sonnet-4-6",
			UsageKnown: true, UsageCompleteness: "known",
			InputTokens: 1000, OutputTokens: 500,
			StartedAt: "2026-10-10T01:00:00Z", FinishedAt: "2026-10-10T01:02:00Z",
		})
	}); err != nil {
		t.Fatal(err)
	}

	// Verify 7d report + bounded reads (catalog, quotas, root goals, attempts).
	before := db.QueryCount()
	rep7d, err := svc.UsageReport(t.Context(), UsageQuery{Range: "7d", TZOffsetMinutes: 480})
	if err != nil {
		t.Fatal(err)
	}
	if delta := db.QueryCount() - before; delta > 4 {
		t.Fatalf("UsageReport ran %d queries, want bounded <= 4", delta)
	}
	if rep7d.Granularity != "day" || len(rep7d.Series) != 7 {
		t.Fatalf("7d series = (%s, %d), want (day, 7)", rep7d.Granularity, len(rep7d.Series))
	}
	// att-1 (300+150+2000+500=2950) + att-2 (0, unknown) + att-3 (400+100+1600=2100) = 5050.
	if rep7d.Totals.TotalTokens != 5050 || rep7d.Totals.InputTokens != 700 || rep7d.Totals.OutputTokens != 250 ||
		rep7d.Totals.CacheReadTokens != 3600 || rep7d.Totals.CacheCreationTokens != 500 {
		t.Fatalf("unexpected 7d totals: %+v", rep7d.Totals)
	}
	if rep7d.Totals.AttemptsTotal != 3 || rep7d.Totals.AttemptsKnown != 2 || rep7d.Totals.AttemptsUnknown != 1 ||
		rep7d.Totals.AttemptsWithCost != 1 || rep7d.Totals.AttemptsFailed != 2 {
		t.Fatalf("unexpected 7d attempt counts: %+v", rep7d.Totals)
	}
	if math.Abs(rep7d.Totals.ReportedCostUSD-0.0125) > 1e-9 {
		t.Fatalf("reported_cost_usd = %v, want 0.0125", rep7d.Totals.ReportedCostUSD)
	}
	// att-3 (codex/gpt-5.4, CostKnown=false, UsageKnown=true) must be estimated,
	// while att-1 (CostKnown=true) and att-2 (UsageKnown=false) must not.
	wantAtt3Est := 400*2.50/1e6 + 100*15.0/1e6 + 1600*0.25/1e6
	if rep7d.Totals.AttemptsEstimated != 1 || math.Abs(rep7d.Totals.EstimatedCostUSD-wantAtt3Est) > 1e-9 {
		t.Fatalf("7d estimate = (%d, %v), want (1, %v)", rep7d.Totals.AttemptsEstimated, rep7d.Totals.EstimatedCostUSD, wantAtt3Est)
	}
	if len(rep7d.TopTargets) != 2 || rep7d.TopTargets[0].ThreadID != "th-1" || !rep7d.TopTargets[1].Deleted {
		t.Fatalf("unexpected top targets: %+v", rep7d.TopTargets)
	}
	if math.Abs(rep7d.TopTargets[1].EstimatedCostUSD-wantAtt3Est) > 1e-9 {
		t.Fatalf("th-2 top target estimated_cost_usd = %v, want %v", rep7d.TopTargets[1].EstimatedCostUSD, wantAtt3Est)
	}

	// Verify "today" with UTC+8 puts att-1 in 09:00 and att-2 in 10:00, excludes att-3.
	repToday, err := svc.UsageReport(t.Context(), UsageQuery{Range: "today", TZOffsetMinutes: 480})
	if err != nil {
		t.Fatal(err)
	}
	if repToday.Granularity != "hour" || len(repToday.Series) != 24 {
		t.Fatalf("today series = (%s, %d), want (hour, 24)", repToday.Granularity, len(repToday.Series))
	}
	if repToday.Totals.AttemptsTotal != 2 || repToday.Series[9].TotalTokens != 2950 || repToday.Series[10].Attempts != 1 {
		t.Fatalf("unexpected today buckets: totals=%+v h09=%+v h10=%+v", repToday.Totals, repToday.Series[9], repToday.Series[10])
	}

	// Verify filters: executor=codex narrows totals to att-3 while keeping all executors listed.
	repCodex, err := svc.UsageReport(t.Context(), UsageQuery{Range: "all", Executor: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	if repCodex.Totals.TotalTokens != 2100 || repCodex.Totals.AttemptsTotal != 1 || len(repCodex.Executors) != 2 {
		t.Fatalf("unexpected codex filtered report: totals=%+v executors=%v", repCodex.Totals, repCodex.Executors)
	}

	// Verify "all" includes the 40-day-old legacy attempt att-4.
	repAll, err := svc.UsageReport(t.Context(), UsageQuery{Range: "all"})
	if err != nil {
		t.Fatal(err)
	}
	if repAll.Totals.TotalTokens != 6550 || repAll.Totals.AttemptsTotal != 4 {
		t.Fatalf("unexpected all-time totals: %+v", repAll.Totals)
	}
}

func TestUsageReportEstimatesAgyDisplayModelsAndSkipsUnspecifiedOrchestrator(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	svc := New(db)
	svc.now = func() string { return "2026-11-30T10:00:00Z" }

	ws := domws.Workspace{ID: "ws-agy", Name: "AgyLab", Revision: 1, CreatedAt: "2026-11-01T00:00:00Z"}
	ag := domws.Agent{ID: "ag-agy", DisplayName: "Orange", Handle: "orange", Executor: "agy", Model: "default", Revision: 1}
	th := domconv.Thread{ID: "th-agy", WorkspaceID: "ws-agy", Title: "Agy pricing check", CoordinatorID: "ag-agy", AgentIDs: []string{"ag-agy"}, Revision: 1, UpdatedAt: "2026-11-30T09:00:00Z"}

	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(ws); err != nil {
			return err
		}
		if err := tx.SaveAgent(ag); err != nil {
			return err
		}
		if err := tx.SaveThread(th); err != nil {
			return err
		}
		if err := tx.InsertRun(domexec.Run{ID: "run-agy", WorkspaceID: "ws-agy", ThreadID: "th-agy", Status: "succeeded", CreatedAt: "2026-11-30T09:00:00Z"}, "ka", "ha"); err != nil {
			return err
		}
		if err := tx.SaveStep(domexec.Step{ID: "step-agy", RunID: "run-agy", AgentID: "ag-agy", AgentName: "Orange", Status: "succeeded"}); err != nil {
			return err
		}
		attempts := []domexec.Attempt{
			{
				ID: "att-neon", RunID: "run-agy", StepID: "step-agy", Number: 1, Status: "succeeded",
				Executor: "agy", Model: "default", ResolvedModel: "Gemini 4 Neon (High)",
				UsageKnown: true, UsageCompleteness: "known",
				InputTokens: 1_000_000, OutputTokens: 100_000, CacheReadTokens: 1_000_000,
				StartedAt: "2026-11-30T09:00:00Z", FinishedAt: "2026-11-30T09:01:00Z",
			},
			{
				ID: "att-opus", RunID: "run-agy", StepID: "step-agy", Number: 2, Status: "succeeded",
				Executor: "agy", Model: "default", ResolvedModel: "Claude Opus 5.5 (High)",
				UsageKnown: true, UsageCompleteness: "known",
				InputTokens: 500_000, OutputTokens: 100_000, CacheReadTokens: 0,
				StartedAt: "2026-11-30T09:05:00Z", FinishedAt: "2026-11-30T09:06:00Z",
			},
			{
				ID: "att-orch-unspec", RunID: "run-agy", StepID: "step-agy", Number: 3, Status: "succeeded",
				Executor: "agy", Model: "default", ResolvedModel: "Orchestrator",
				UsageKnown: true, UsageCompleteness: "known",
				InputTokens: 500_000, OutputTokens: 100_000,
				StartedAt: "2026-11-30T09:10:00Z", FinishedAt: "2026-11-30T09:11:00Z",
			},
		}
		for _, att := range attempts {
			if err := tx.SaveAttempt(att); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	rep, err := svc.UsageReport(t.Context(), UsageQuery{Range: "today", TZOffsetMinutes: 0})
	if err != nil {
		t.Fatal(err)
	}
	wantNeon := 1_000_000*3.0/1e6 + 100_000*15.0/1e6 + 1_000_000*0.15/1e6 // $4.65
	wantOpus := 500_000*4.0/1e6 + 100_000*20.0/1e6                        // $4.00
	wantTotal := wantNeon + wantOpus                                      // $8.65

	if rep.Totals.AttemptsEstimated != 2 || math.Abs(rep.Totals.EstimatedCostUSD-wantTotal) > 1e-9 {
		t.Fatalf("totals estimate = (%d, %v), want (2, %v)", rep.Totals.AttemptsEstimated, rep.Totals.EstimatedCostUSD, wantTotal)
	}
	if math.Abs(rep.Series[9].EstimatedCostUSD-wantTotal) > 1e-9 {
		t.Fatalf("series[9].EstimatedCostUSD = %v, want %v", rep.Series[9].EstimatedCostUSD, wantTotal)
	}
}

func TestUsageReportMergesModelThinkingTiers(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	svc := New(db)
	svc.now = func() string { return "2026-11-30T10:00:00Z" }

	ws := domws.Workspace{ID: "ws-tier", Name: "TierLab", Revision: 1, CreatedAt: "2026-11-01T00:00:00Z"}
	ag := domws.Agent{ID: "ag-tier", DisplayName: "Orange", Handle: "orange", Executor: "agy", Model: "default", Revision: 1}
	th := domconv.Thread{ID: "th-tier", WorkspaceID: "ws-tier", Title: "Tier merge check", CoordinatorID: "ag-tier", AgentIDs: []string{"ag-tier"}, Revision: 1, UpdatedAt: "2026-11-30T09:00:00Z"}

	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(ws); err != nil {
			return err
		}
		if err := tx.SaveAgent(ag); err != nil {
			return err
		}
		if err := tx.SaveThread(th); err != nil {
			return err
		}
		if err := tx.InsertRun(domexec.Run{ID: "run-tier", WorkspaceID: "ws-tier", ThreadID: "th-tier", Status: "succeeded", CreatedAt: "2026-11-30T09:00:00Z"}, "kt", "ht"); err != nil {
			return err
		}
		if err := tx.SaveStep(domexec.Step{ID: "step-tier", RunID: "run-tier", AgentID: "ag-tier", AgentName: "Orange", Status: "succeeded"}); err != nil {
			return err
		}
		attempts := []domexec.Attempt{
			{
				ID: "att-1", RunID: "run-tier", StepID: "step-tier", Number: 1, Status: "succeeded",
				Executor: "agy", Model: "default", ResolvedModel: "gemini-4-neon-low",
				UsageKnown: true, InputTokens: 100_000, OutputTokens: 10_000,
				StartedAt: "2026-11-30T09:00:00Z", FinishedAt: "2026-11-30T09:01:00Z",
			},
			{
				ID: "att-2", RunID: "run-tier", StepID: "step-tier", Number: 2, Status: "succeeded",
				Executor: "agy", Model: "default", ResolvedModel: "Gemini 4 Neon (High)",
				UsageKnown: true, InputTokens: 200_000, OutputTokens: 20_000,
				StartedAt: "2026-11-30T09:02:00Z", FinishedAt: "2026-11-30T09:03:00Z",
			},
			{
				ID: "att-3", RunID: "run-tier", StepID: "step-tier", Number: 3, Status: "succeeded",
				Executor: "agy", Model: "default", ResolvedModel: "Gemini 4 Neon (Medium)",
				UsageKnown: true, InputTokens: 300_000, OutputTokens: 30_000,
				StartedAt: "2026-11-30T09:04:00Z", FinishedAt: "2026-11-30T09:05:00Z",
			},
			{
				ID: "att-4", RunID: "run-tier", StepID: "step-tier", Number: 4, Status: "succeeded",
				Executor: "opencode", Model: "default", ResolvedModel: "deepseek/deepseek-v4-pro#high",
				UsageKnown: true, InputTokens: 50_000, OutputTokens: 5_000,
				StartedAt: "2026-11-30T09:06:00Z", FinishedAt: "2026-11-30T09:07:00Z",
			},
			{
				ID: "att-5", RunID: "run-tier", StepID: "step-tier", Number: 5, Status: "succeeded",
				Executor: "opencode", Model: "default", ResolvedModel: "deepseek/deepseek-v4-pro#low",
				UsageKnown: true, InputTokens: 70_000, OutputTokens: 7_000,
				StartedAt: "2026-11-30T09:08:00Z", FinishedAt: "2026-11-30T09:09:00Z",
			},
			{
				ID: "att-6", RunID: "run-tier", StepID: "step-tier", Number: 6, Status: "succeeded",
				Executor: "agy", Model: "default", ResolvedModel: "Orchestrator (Neon)",
				UsageKnown: true, InputTokens: 10_000, OutputTokens: 1_000,
				StartedAt: "2026-11-30T09:10:00Z", FinishedAt: "2026-11-30T09:11:00Z",
			},
		}
		for _, att := range attempts {
			if err := tx.SaveAttempt(att); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	rep, err := svc.UsageReport(t.Context(), UsageQuery{Range: "today", TZOffsetMinutes: 0})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.ByModel) != 3 {
		t.Fatalf("ByModel len = %d (%+v), want 3 merged rows", len(rep.ByModel), rep.ByModel)
	}
	byKey := map[string]UsageBreakdown{}
	for _, row := range rep.ByModel {
		byKey[row.Key] = row
	}
	neon, ok := byKey["agy:gemini-4-neon"]
	if !ok {
		t.Fatalf("missing merged agy:gemini-4-neon row in %+v", rep.ByModel)
	}
	if neon.Label != "Gemini 4 Neon" || neon.Attempts != 3 || neon.InputTokens != 600_000 || neon.OutputTokens != 60_000 {
		t.Fatalf("merged neon row = %+v", neon)
	}
	ds, ok := byKey["opencode:deepseek/deepseek-v4-pro"]
	if !ok {
		t.Fatalf("missing merged deepseek row in %+v", rep.ByModel)
	}
	if ds.Label != "deepseek/deepseek-v4-pro" || ds.Attempts != 2 || ds.InputTokens != 120_000 {
		t.Fatalf("merged deepseek row = %+v", ds)
	}
	orch, ok := byKey["agy:orchestrator-neon"]
	if !ok || orch.Label != "Orchestrator (Neon)" {
		t.Fatalf("orchestrator row should preserve (Neon) identity: %+v", rep.ByModel)
	}
	// Recent attempts keep the exact raw thinking tier label for auditability.
	foundRawHigh := false
	for _, entry := range rep.Recent {
		if entry.Model == "Gemini 4 Neon (High)" {
			foundRawHigh = true
			break
		}
	}
	if !foundRawHigh {
		t.Fatalf("recent attempts lost raw thinking tier label: %+v", rep.Recent)
	}
}
