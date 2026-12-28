package learningsvc

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domlearn "github.com/AcSunday/cocogem/internal/domain/learning"
	dommem "github.com/AcSunday/cocogem/internal/domain/memory"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	"github.com/AcSunday/cocogem/internal/skill"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	builtinassets "github.com/AcSunday/cocogem/skills"
)

type stubModel struct {
	fn func(req contract.Request) (contract.Response, error)
}

func (m stubModel) Complete(_ context.Context, req contract.Request, _ func(string) error) (contract.Response, error) {
	return m.fn(req)
}

func newTestService(t *testing.T, model contract.Model, nowFn func() time.Time) (*Service, *store.Store, string) {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	reg, err := skill.New(builtinassets.BuiltinFS, skill.WithDataDir(filepath.Join(dir, "skills")))
	if err != nil {
		t.Fatal(err)
	}
	svc, err := New(Config{
		DataDir:      dir,
		StateDB:      db,
		Skills:       reg,
		Model:        model,
		IdleCooldown: 2 * time.Minute,
		Now:          nowFn,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	if err := svc.Bootstrap(t.Context()); err != nil {
		t.Fatal(err)
	}
	return svc, db, dir
}

func seedWorkspaceAndAgent(t *testing.T, db *store.Store, wsID, agentID, executor string) {
	t.Helper()
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(domws.Workspace{ID: wsID, Name: "WS " + wsID, Revision: 1, CreatedAt: domid.Now()}); err != nil {
			return err
		}
		return tx.SaveAgent(domws.Agent{
			ID: agentID, DisplayName: "小猫", Handle: "cat", Executor: executor, Model: "default", Revision: 1,
		})
	}); err != nil {
		t.Fatal(err)
	}
}

func TestExplicitInferredFactSupersedeRecurrenceAndDormantShield(t *testing.T) {
	var nextOut AnalysisOutput
	var capturedReq contract.Request
	model := stubModel{fn: func(req contract.Request) (contract.Response, error) {
		capturedReq = req
		b, _ := json.Marshal(nextOut)
		return contract.Response{
			Blocks:       []contract.Block{{Type: "text", Text: string(b)}},
			UsageKnown:   true,
			InputTokens:  120,
			OutputTokens: 40,
		}, nil
	}}
	svc, db, _ := newTestService(t, model, nil)
	seedWorkspaceAndAgent(t, db, "ws-1", "ag-1", "claude")

	// 1. Explicit chat habit activates immediately; learner call is unmanaged & read-only.
	nextOut = AnalysisOutput{Items: []AnalysisItem{{
		Action: "create", Type: "habit", Scope: "global",
		Title: "交付 CSV 检查 UTF-8 BOM", Body: "避免 Excel 中文乱码", Hints: []string{"csv", "bom"},
	}}}
	queued, intent, err := svc.CaptureChatMessage(t.Context(), "ws-1", "th-1", "m-1", "r-1", "以后交付 CSV 都检查 UTF-8 BOM")
	if err != nil || !queued || intent != domlearn.IntentExplicitHabit {
		t.Fatalf("expected explicit habit queued, got queued=%v intent=%v err=%v", queued, intent, err)
	}
	if _, err := svc.ProcessNext(t.Context()); err != nil {
		t.Fatal(err)
	}
	if capturedReq.SessionKey != "" || !capturedReq.ReadOnly || len(capturedReq.NativeTools) != 0 {
		t.Fatalf("learner must be unmanaged read-only with no native tools: %+v", capturedReq)
	}
	ov, err := svc.Overview(t.Context(), "ws-1", "")
	if err != nil || len(ov.Habits) != 1 || ov.Habits[0].Status != domlearn.StatusActive {
		t.Fatalf("expected 1 active habit, got %+v err=%v", ov.Habits, err)
	}
	csvID := ov.Habits[0].ID

	// 2. Quiet day (0 items) is valid.
	nextOut = AnalysisOutput{Items: []AnalysisItem{}}
	_, _, _ = svc.CaptureChatMessage(t.Context(), "ws-1", "th-1", "m-2", "r-2", "以后没事别乱记")
	if _, err := svc.ProcessNext(t.Context()); err != nil {
		t.Fatal(err)
	}
	if ov2, _ := svc.Overview(t.Context(), "ws-1", ""); len(ov2.Habits) != 1 {
		t.Fatalf("quiet day should not add entries: %+v", ov2.Habits)
	}

	// 3. Inferred habit: 1st time observing, 2nd time promoted to active.
	nextOut = AnalysisOutput{Items: []AnalysisItem{{
		Action: "create", Type: "habit", Scope: "global",
		Title: "先给三行结论", Body: "复杂问题先总结后展开",
	}}}
	_ = svc.CaptureImplicitCorrection(t.Context(), "ws-1", "th-1", "m-3", "", "回答太长了", "先说结论")
	_, _ = svc.ProcessNext(t.Context())
	ov, _ = svc.Overview(t.Context(), "ws-1", "")
	var inferredID string
	for _, h := range ov.Habits {
		if h.Title == "先给三行结论" {
			inferredID = h.ID
			if h.Status != domlearn.StatusObserving {
				t.Fatalf("1st inferred habit must be observing, got %s", h.Status)
			}
		}
	}
	nextOut = AnalysisOutput{Items: []AnalysisItem{{
		Action: "reinforce", TargetID: inferredID, Type: "habit", Scope: "global", Title: "先给三行结论",
	}}}
	_ = svc.CaptureImplicitCorrection(t.Context(), "ws-1", "th-1", "m-4", "", "还是太长了", "先总结")
	_, _ = svc.ProcessNext(t.Context())
	if promoted, err := svc.DB().GetEntry(t.Context(), inferredID); err != nil || promoted.Status != domlearn.StatusActive {
		t.Fatalf("2nd inferred habit must promote to active, got %+v err=%v", promoted, err)
	}

	// 4. Recurrence 2x marks active habit as needs_review.
	nextOut = AnalysisOutput{Items: []AnalysisItem{{
		Action: "recurrence", TargetID: csvID, Type: "habit", Scope: "global", Title: "交付 CSV 检查 UTF-8 BOM",
	}}}
	_ = svc.CaptureImplicitCorrection(t.Context(), "ws-1", "th-1", "m-5", "", "又乱码了", "")
	_, _ = svc.ProcessNext(t.Context())
	_ = svc.CaptureImplicitCorrection(t.Context(), "ws-1", "th-1", "m-6", "", "还是乱码", "")
	_, _ = svc.ProcessNext(t.Context())
	if reviewed, _ := svc.DB().GetEntry(t.Context(), csvID); reviewed.Status != domlearn.StatusNeedsReview || reviewed.RecurrenceCount != 2 {
		t.Fatalf("expected needs_review after 2 recurrences, got %+v", reviewed)
	}

	// 5. Conflict supersede retires old entry and RestoreEntry swaps back.
	nextOut = AnalysisOutput{Items: []AnalysisItem{{
		Action: "supersede", TargetID: inferredID, Type: "habit", Scope: "global",
		Title: "先给表格对比再给结论", Body: "覆盖旧习惯",
	}}}
	_, _, _ = svc.CaptureChatMessage(t.Context(), "ws-1", "th-1", "m-7", "r-7", "以后不要先写三行结论，改为先给表格对比")
	_, _ = svc.ProcessNext(t.Context())
	oldAfter, _ := svc.DB().GetEntry(t.Context(), inferredID)
	if oldAfter.Status != domlearn.StatusRetired || oldAfter.SupersededBy == "" {
		t.Fatalf("expected old habit retired with superseded_by, got %+v", oldAfter)
	}
	if _, err := svc.RestoreEntry(t.Context(), inferredID); err != nil {
		t.Fatal(err)
	}
	restored, _ := svc.DB().GetEntry(t.Context(), inferredID)
	if restored.Status != domlearn.StatusActive {
		t.Fatalf("expected restored habit active, got %+v", restored)
	}

	// 6. Revoke writes dormant_key and blocks re-learning.
	if _, err := svc.RevokeEntry(t.Context(), csvID, domlearn.DormantWrong); err != nil {
		t.Fatal(err)
	}
	nextOut = AnalysisOutput{Items: []AnalysisItem{{
		Action: "create", Type: "habit", Scope: "global",
		Title: "交付 CSV 检查 UTF-8 BOM", Body: "试图复学",
	}}}
	_, _, _ = svc.CaptureChatMessage(t.Context(), "ws-1", "th-1", "m-8", "r-8", "以后交付 CSV 都检查 UTF-8 BOM")
	_, _ = svc.ProcessNext(t.Context())
	if ovFinal, _ := svc.Overview(t.Context(), "ws-1", ""); len(ovFinal.Habits) != 1 {
		t.Fatalf("dormant shield failed to block re-learning: %+v", ovFinal.Habits)
	}

	// 7. Fact starts pull_only and auto-promotes to active after 2 applied reports.
	f, err := svc.CreateEntry(t.Context(), CreateEntryInput{
		Type: domlearn.TypeFact, Scope: domlearn.ScopeProject, WorkspaceID: "ws-1",
		Title: "使用 pnpm", Body: "执行 pnpm test",
	})
	if err != nil {
		t.Fatal(err)
	}
	// Put it into pull_only to simulate auto-extracted fact.
	f.Status = domlearn.StatusPullOnly
	f.AppliedCount = domlearn.IntPtr(0)
	f.StatsKnown = true
	_, _ = svc.FS().SaveEntry(f)
	_, _ = svc.DB().SyncFromFS(t.Context(), svc.FS())

	turn1, _ := svc.PrepareTurn(t.Context(), "ws-1", "r-10", "s-1", "pnpm")
	if strings.Contains(turn1.FactsText, "使用 pnpm") {
		t.Fatal("pull_only fact must NOT be auto-injected")
	}
	searchWire, err := svc.SearchMemory(t.Context(), "ws-1", "r-10", "s-1", "pnpm")
	if err != nil || !strings.Contains(searchWire, "使用 pnpm") {
		t.Fatalf("pull_only fact must be searchable: %s err=%v", searchWire, err)
	}
	_, _ = svc.ReportMemoryUse(t.Context(), "ws-1", "r-10", "s-1", f.ID, "applied", "action")
	_, _ = svc.ReportMemoryUse(t.Context(), "ws-1", "r-11", "s-2", f.ID, "applied", "action")
	if promotedFact, _ := svc.DB().GetEntry(t.Context(), f.ID); promotedFact.Status != domlearn.StatusActive {
		t.Fatalf("fact must promote to active after 2 adoptions, got %+v", promotedFact)
	}
}

func TestSixBoundariesMigrationIsolationDecayQuotaBudgetAndRebuild(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	model := stubModel{fn: func(req contract.Request) (contract.Response, error) {
		return contract.Response{
			Blocks:       []contract.Block{{Type: "text", Text: `{"items":[{"action":"create","type":"habit","scope":"global","title":"测试预算","body":"测试"}]}`}},
			UsageKnown:   true,
			InputTokens:  500,
			OutputTokens: 100,
		}, nil
	}}
	svc, db, dir := newTestService(t, model, func() time.Time { return now })
	seedWorkspaceAndAgent(t, db, "ws-a", "ag-1", "claude")
	seedWorkspaceAndAgent(t, db, "ws-b", "ag-2", "claude")

	// Boundary 1: Idempotent legacy migration from state.sqlite with unknown stats (Boundary 5).
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		return tx.InsertMemory(store.MemoryRecord{
			Entry: dommem.Entry{
				ID: "legacy-1", WorkspaceID: "ws-a", Revision: 1, Generation: 1, Scope: "workspace",
				Kind: "experience", Topic: "历史GBK接口", Body: "响应体需按 GBK 解码",
				EvidenceGrade: "observation", AuthorID: "user", Status: "active", CreatedAt: domid.Now(),
			},
			ScopeKey: "ws:ws-a", TopicKey: "gbk", ConditionKey: "all", ClaimKey: "gbk",
			SearchHints: "gbk", DedupeKey: "dk-legacy", SourceDigest: "sd",
			Bindings: map[string]string{"ws-a": "b1"}, UpdatedNS: now.UnixNano(),
		})
	}); err != nil {
		t.Fatal(err)
	}
	m1, err := svc.MigrateLegacyMemories(t.Context())
	if err != nil || m1 != 1 {
		t.Fatalf("expected 1 migrated memory, got %d err=%v", m1, err)
	}
	m2, err := svc.MigrateLegacyMemories(t.Context())
	if err != nil || m2 != 0 {
		t.Fatalf("migration must be idempotent, got %d err=%v", m2, err)
	}
	migEntry, err := svc.DB().GetEntry(t.Context(), "mig-legacy-1")
	if err != nil || migEntry.Origin != domlearn.OriginMigrated || migEntry.StatsKnown || migEntry.PresentedCount != nil {
		t.Fatalf("migrated entry must preserve unknown stats: %+v err=%v", migEntry, err)
	}

	// Boundary 2: Single corrupt file isolated without blocking startup/queries.
	_ = os.WriteFile(filepath.Join(dir, "habits", "global", "bad.md"), []byte("corrupted"), 0600)
	diags, err := svc.Rebuild(t.Context())
	if err != nil || len(diags) != 1 {
		t.Fatalf("expected 1 isolated parse diagnostic, got %+v err=%v", diags, err)
	}

	// Boundary 3: Strict workspace isolation & delete cascade.
	wsBFact, _ := svc.CreateEntry(t.Context(), CreateEntryInput{
		Type: domlearn.TypeFact, Scope: domlearn.ScopeProject, WorkspaceID: "ws-b",
		Title: "ws-b 机密配置", Body: "仅属于 ws-b",
	})
	if resA, _ := svc.SearchMemory(t.Context(), "ws-a", "", "", "机密配置"); strings.Contains(resA, "ws-b") {
		t.Fatalf("cross-workspace leak: ws-a saw %s", resA)
	}
	if resEmpty, _ := svc.SearchMemory(t.Context(), "", "", "", "机密配置"); strings.Contains(resEmpty, "ws-b") || strings.Contains(resEmpty, "机密配置") {
		t.Fatalf("cross-workspace leak: empty workspace saw %s", resEmpty)
	}
	svc.OnWorkspaceDeleted(t.Context(), "ws-b")
	if _, err := svc.DB().GetEntry(t.Context(), wsBFact.ID); err == nil {
		t.Fatal("expected ws-b fact deleted on workspace cascade")
	}

	// 60-day unpinned decay (-> pull_only, NOT deleted); pinned exempt.
	oldPinned, _ := svc.CreateEntry(t.Context(), CreateEntryInput{
		Type: domlearn.TypeHabit, Scope: domlearn.ScopeGlobal, Title: "置顶习惯", Pinned: true,
	})
	oldNormal, _ := svc.CreateEntry(t.Context(), CreateEntryInput{
		Type: domlearn.TypeHabit, Scope: domlearn.ScopeGlobal, Title: "久未使用的普通习惯", Pinned: false,
	})
	oldTS := now.AddDate(0, 0, -65).Format(time.RFC3339)
	oldPinned.LastVerifiedAt = oldTS
	oldNormal.LastVerifiedAt = oldTS
	_, _ = svc.FS().SaveEntry(oldPinned)
	_, _ = svc.FS().SaveEntry(oldNormal)
	_, _ = svc.DB().SyncFromFS(t.Context(), svc.FS())
	_, _ = svc.Maintain(t.Context())
	if p, _ := svc.DB().GetEntry(t.Context(), oldPinned.ID); p.Status != domlearn.StatusActive {
		t.Fatalf("pinned habit must survive 60d decay, got %s", p.Status)
	}
	if n, _ := svc.DB().GetEntry(t.Context(), oldNormal.ID); n.Status != domlearn.StatusPullOnly {
		t.Fatalf("unpinned 60d unused habit must decay to pull_only (never deleted), got %s", n.Status)
	}

	// Default budget is unlimited (0): existing usage never triggers budget pause.
	_ = svc.DB().AddDailyUsage(t.Context(), svc.todayKey(), 1_000_000, 0)
	if st, _ := svc.Status(t.Context()); st.BudgetPaused {
		t.Fatalf("default unlimited budget must not pause, got %+v", st)
	}

	// Explicit daily token limit pauses learning once exhausted.
	customLimit := 100
	_, err = svc.UpdateSettings(t.Context(), SettingsPatch{DailyTokenLimit: &customLimit})
	if err != nil {
		t.Fatal(err)
	}
	_, _, _ = svc.CaptureChatMessage(t.Context(), "ws-a", "th-1", "m-bud", "r-bud", "以后测试预算暂停")
	if processed, _ := svc.ProcessNext(t.Context()); processed {
		t.Fatal("learning must pause when explicit daily token limit is exhausted")
	}
	if st, _ := svc.Status(t.Context()); !st.BudgetPaused || st.DailyTokenLimit != 100 {
		t.Fatalf("expected budget_paused status, got %+v", st)
	}

	// Setting daily_token_limit back to 0 clears the cap and resumes.
	unlimited := 0
	_, _ = svc.UpdateSettings(t.Context(), SettingsPatch{DailyTokenLimit: &unlimited})
	if st, _ := svc.Status(t.Context()); st.BudgetPaused {
		t.Fatalf("clearing daily token limit should unpause budget, got %+v", st)
	}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		rw := domtask.ResourceWait{AgentID: "ag-1", Provider: "claude", Reason: "quota_exhausted", ObservedAt: domid.Now()}
		th := domconv.Thread{ID: "th-q", WorkspaceID: "ws-a", Title: "quota", CoordinatorID: "ag-1", AgentIDs: []string{"ag-1"}, Revision: 1, UpdatedAt: domid.Now()}
		if err := tx.SaveThread(th); err != nil {
			return err
		}
		tk := domtask.Task{
			ID: "tk-q", WorkspaceID: "ws-a", ThreadID: "th-q", CurrentRevision: 1, RootTaskID: "tk-q",
			BudgetAccountID: "b-q", Status: "waiting", WaitingReason: "quota_exhausted", ResourceWait: &rw,
			Title: "wait", OwnerMemberID: "ag-1", UpdatedAt: domid.Now(),
		}
		return tx.InsertTask(tk)
	}); err != nil {
		t.Fatal(err)
	}
	if st, _ := svc.Status(t.Context()); !st.QuotaPaused || st.Label != "额度紧张，已暂停学习" {
		t.Fatalf("expected quota_paused status, got %+v", st)
	}
	if processed, _ := svc.ProcessNext(t.Context()); processed {
		t.Fatal("learning must pause when QuotaWaits is active")
	}

	// Boundary 6: Delete learning.sqlite and reopen -> lossless rebuild.
	_ = svc.Close()
	for _, sfx := range []string{"", "-wal", "-shm"} {
		_ = os.Remove(filepath.Join(dir, "learning.sqlite"+sfx))
	}
	rebuilt, err := New(Config{DataDir: dir, StateDB: db, Skills: svc.skills, Model: model, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	defer rebuilt.Close()
	if err := rebuilt.Bootstrap(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got, err := rebuilt.DB().GetEntry(t.Context(), oldPinned.ID); err != nil || !got.Pinned {
		t.Fatalf("rebuild lost pinned habit: %+v err=%v", got, err)
	}
	if got, err := rebuilt.DB().GetEntry(t.Context(), "mig-legacy-1"); err != nil || got.StatsKnown {
		t.Fatalf("rebuild lost migrated unknown-stats entry: %+v err=%v", got, err)
	}
}

func TestDisabledMemoryRemainsManageableWithoutReenteringContext(t *testing.T) {
	svc, db, _ := newTestService(t, stubModel{}, nil)
	seedWorkspaceAndAgent(t, db, "ws-1", "ag-1", "claude")
	ctx := t.Context()
	for _, kind := range []domlearn.EntryType{domlearn.TypeFact, domlearn.TypeHabit} {
		t.Run(string(kind), func(t *testing.T) {
			e, err := svc.CreateEntry(ctx, CreateEntryInput{
				Type: kind, Scope: domlearn.ScopeProject, WorkspaceID: "ws-1", Title: "使用 pnpm",
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := svc.RevokeEntry(ctx, e.ID, domlearn.DormantDisabled); err != nil {
				t.Fatal(err)
			}
			list := func(workspace, query string) []domlearn.Entry {
				t.Helper()
				ov, err := svc.Overview(ctx, workspace, query)
				if err != nil {
					t.Fatal(err)
				}
				return append(ov.Habits, ov.Facts...)
			}
			for _, q := range []string{"", "PNPM"} {
				if items := list("ws-1", q); len(items) != 1 || items[0].ID != e.ID || items[0].Status != domlearn.StatusDormant {
					t.Fatalf("disabled entry missing from management: %+v", items)
				}
			}
			if len(list("other", "")) != 0 {
				t.Fatal("project entry visible in another workspace")
			}
			turn, err := svc.PrepareTurn(ctx, "ws-1", "r", "s", "pnpm")
			if err != nil || strings.Contains(turn.HabitsText+turn.FactsText, "pnpm") {
				t.Fatalf("disabled entry in context: %+v err=%v", turn, err)
			}
			wire, err := svc.SearchMemory(ctx, "ws-1", "r", "s", "pnpm")
			if err != nil || strings.Contains(wire, e.ID) {
				t.Fatalf("disabled entry in retrieval: %s err=%v", wire, err)
			}
			if _, err := svc.RestoreEntry(ctx, e.ID); err != nil {
				t.Fatal(err)
			}
			if items := list("ws-1", ""); len(items) != 1 || items[0].Status != domlearn.StatusActive || items[0].DormantReason != "" {
				t.Fatalf("not restored: %+v", items)
			}
			if _, err := svc.RevokeEntry(ctx, e.ID, domlearn.DormantNotNeeded); err != nil {
				t.Fatal(err)
			}
			if len(list("ws-1", "")) != 0 {
				t.Fatal("deleted entry still visible")
			}
		})
	}
}

func TestAutomaticLearningOptOutOnlyPausesInferredJobs(t *testing.T) {
	ctx := t.Context()
	calls := 0
	model := stubModel{fn: func(contract.Request) (contract.Response, error) {
		calls++
		return contract.Response{Blocks: []contract.Block{{Type: "text", Text: "{\"items\":[]}"}}}, nil
	}}
	svc, db, _ := newTestService(t, model, nil)
	seedWorkspaceAndAgent(t, db, "ws-1", "ag-1", "claude")
	capture := func(message string) {
		t.Helper()
		if err := svc.CaptureImplicitCorrection(ctx, "ws-1", "th-1", message, "", "请给出结论", ""); err != nil {
			t.Fatal(err)
		}
	}
	capture("before")
	off := true
	if _, err := svc.UpdateSettings(ctx, SettingsPatch{AutoLearningDisabled: &off}); err != nil {
		t.Fatal(err)
	}
	cap := 100000
	if settings, err := svc.UpdateSettings(ctx, SettingsPatch{DailyTokenLimit: &cap}); err != nil || !settings.AutoLearningDisabled {
		t.Fatalf("unrelated patch lost opt-out: %v", err)
	}
	capture("during")
	if status, err := svc.Status(ctx); err != nil || status.State != "manual_only" || status.PendingJobs != 1 {
		t.Fatalf("unexpected paused status: %+v err=%v", status, err)
	}
	if processed, err := svc.ProcessNext(ctx); err != nil || processed || calls != 0 {
		t.Fatalf("inferred job ran while off: %d %v", calls, err)
	}
	if queued, _, err := svc.CaptureChatMessage(ctx, "ws-1", "th-1", "m-3", "r-3", "以后交付 CSV 都检查 UTF-8 BOM"); err != nil || !queued {
		t.Fatalf("explicit request not queued: %v", err)
	}
	if processed, err := svc.ProcessNext(ctx); err != nil || !processed || calls != 1 {
		t.Fatalf("explicit request blocked: %d %v", calls, err)
	}
	off = false
	if _, err := svc.UpdateSettings(ctx, SettingsPatch{AutoLearningDisabled: &off}); err != nil {
		t.Fatal(err)
	}
	if processed, err := svc.ProcessNext(ctx); err != nil || !processed || calls != 2 {
		t.Fatalf("paused job did not resume: %d %v", calls, err)
	}
	if status, err := svc.Status(ctx); err != nil || status.State != "idle" || status.PendingJobs != 0 || status.DailyTokenLimit != cap {
		t.Fatalf("unexpected restored status: %+v err=%v", status, err)
	}
}
