package learningdb

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	domlearn "github.com/AcSunday/cocogem/internal/domain/learning"
	"github.com/AcSunday/cocogem/internal/storage/learningfs"
)

func TestRebuildLosslessFromMarkdownAndWorkspaceIsolation(t *testing.T) {
	dir := t.TempDir()
	fsStore, err := learningfs.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	p3, a2 := 3, 2
	entries := []domlearn.Entry{
		{
			ID: "h-global", Type: domlearn.TypeHabit, Scope: domlearn.ScopeGlobal,
			Title: "交付 CSV 前检查 UTF-8 BOM", Body: "避免 Excel 打开中文乱码",
			Status: domlearn.StatusActive, Activation: domlearn.ActivationAlwaysOn,
			Pinned: true, Origin: domlearn.OriginExplicitChat,
			SourceThreadID: "th-1", SourceMessageID: "m-1",
			StatsKnown: true, PresentedCount: &p3, AppliedCount: &a2,
			Hints: []string{"表格", "乱码", "bom"},
		},
		{
			ID: "h-old", Type: domlearn.TypeHabit, Scope: domlearn.ScopeGlobal,
			Title: "汇报先给长篇背景", Status: domlearn.StatusRetired,
			Origin: domlearn.OriginInferred, SupersededBy: "h-global",
		},
		{
			ID: "h-dormant", Type: domlearn.TypeHabit, Scope: domlearn.ScopeGlobal,
			Title: "不要再学这条", Status: domlearn.StatusDormant,
			Origin: domlearn.OriginManual, DormantKey: "dk-abc123", DormantReason: domlearn.DormantWrong,
		},
		{
			ID: "f-ws1", Type: domlearn.TypeFact, Scope: domlearn.ScopeProject, WorkspaceID: "ws-1",
			Title: "该项目使用 pnpm", Body: "执行 pnpm test 而非 npm test",
			Status: domlearn.StatusActive, Origin: domlearn.OriginMigrated,
			StatsKnown: false,
		},
		{
			ID: "f-ws2", Type: domlearn.TypeFact, Scope: domlearn.ScopeProject, WorkspaceID: "ws-2",
			Title: "秘密项目事实", Body: "仅 ws-2 可见",
			Status: domlearn.StatusActive, Origin: domlearn.OriginManual,
		},
	}
	for _, e := range entries {
		if _, err := fsStore.SaveEntry(e); err != nil {
			t.Fatal(err)
		}
	}

	dbPath := filepath.Join(dir, "learning.sqlite")
	db, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SyncFromFS(t.Context(), fsStore); err != nil {
		t.Fatal(err)
	}

	// Verify 2-char Chinese query ("乱码") works via LIKE fallback & strict workspace isolation.
	hits, err := db.SearchHybrid(t.Context(), "乱码", nil, SearchOptions{WorkspaceID: "ws-1", Limit: 5})
	if err != nil || len(hits) == 0 || hits[0].Entry.ID != "h-global" {
		t.Fatalf("expected 2-char CJK hit h-global, got %+v err=%v", hits, err)
	}
	// Cross-workspace negative test: ws-1 must NEVER see ws-2 fact.
	hitsISO, err := db.SearchHybrid(t.Context(), "秘密项目", nil, SearchOptions{WorkspaceID: "ws-1", Limit: 5})
	if err != nil || len(hitsISO) != 0 {
		t.Fatalf("cross-workspace leak: ws-1 saw %+v err=%v", hitsISO, err)
	}

	// Delete learning.sqlite and rebuild 100% losslessly from Markdown.
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		_ = os.Remove(dbPath + suffix)
	}
	rebuilt, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer rebuilt.Close()
	if _, err := rebuilt.SyncFromFS(t.Context(), fsStore); err != nil {
		t.Fatal(err)
	}

	gotGlobal, err := rebuilt.GetEntry(t.Context(), "h-global")
	if err != nil {
		t.Fatal(err)
	}
	if !gotGlobal.Pinned || gotGlobal.SourceMessageID != "m-1" || !gotGlobal.StatsKnown || *gotGlobal.PresentedCount != 3 || *gotGlobal.AppliedCount != 2 {
		t.Fatalf("rebuild lost global habit metadata: %+v", gotGlobal)
	}
	gotOld, err := rebuilt.GetEntry(t.Context(), "h-old")
	if err != nil || gotOld.Status != domlearn.StatusRetired || gotOld.SupersededBy != "h-global" {
		t.Fatalf("rebuild lost retired chain: %+v err=%v", gotOld, err)
	}
	hasDormant, err := rebuilt.HasDormantKey(t.Context(), "dk-abc123")
	if err != nil || !hasDormant {
		t.Fatalf("rebuild lost dormant shield: %v err=%v", hasDormant, err)
	}
	gotMigrated, err := rebuilt.GetEntry(t.Context(), "f-ws1")
	if err != nil || gotMigrated.StatsKnown || gotMigrated.PresentedCount != nil {
		t.Fatalf("rebuild faked unknown stats: %+v err=%v", gotMigrated, err)
	}
}

func TestHybridRRFAsymmetricCJKAndMaintenance(t *testing.T) {
	dir := t.TempDir()
	fsStore, err := learningfs.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	e1 := domlearn.Entry{ID: "e1", Type: domlearn.TypeFact, Scope: domlearn.ScopeGlobal, Title: "数据库配置", Body: "使用连接池", Status: domlearn.StatusActive, Origin: domlearn.OriginManual}
	e1.InitStats()
	e2 := domlearn.Entry{ID: "e2", Type: domlearn.TypeFact, Scope: domlearn.ScopeGlobal, Title: "导出字符编码", Body: "中文报表需处理", Status: domlearn.StatusActive, Origin: domlearn.OriginManual}
	e2.InitStats()
	sf1, err := fsStore.SaveEntry(e1)
	if err != nil {
		t.Fatal(err)
	}
	sf2, err := fsStore.SaveEntry(e2)
	if err != nil {
		t.Fatal(err)
	}

	db, err := Open(filepath.Join(dir, "learning.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.SyncFromFS(t.Context(), fsStore); err != nil {
		t.Fatal(err)
	}
	// Anchor embedding meta and store vectors: e2 matches query [1, 0, 0].
	if _, err := db.CheckEmbeddingMeta(t.Context(), "m1", 3, "ep1"); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertVector(t.Context(), "e1", sf1.SHA256, "m1", []float32{0, 1, 0}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertVector(t.Context(), "e2", sf2.SHA256, "m1", []float32{1, 0, 0}); err != nil {
		t.Fatal(err)
	}
	hits, err := db.SearchHybrid(t.Context(), "表格怎么防乱码", []float32{1, 0, 0}, SearchOptions{Limit: 5})
	if err != nil || len(hits) == 0 || hits[0].Entry.ID != "e2" {
		t.Fatalf("expected CJK vector hit e2 ranked first, got %+v err=%v", hits, err)
	}

	// Changing model invalidates old vectors.
	changed, err := db.CheckEmbeddingMeta(t.Context(), "m2", 3, "ep1")
	if err != nil || !changed {
		t.Fatalf("expected embedding meta change to return true, got %v err=%v", changed, err)
	}

	// Maintenance rolls up and deletes >90d events and >90d terminal jobs.
	oldTime := time.Now().UTC().AddDate(0, 0, -100).Format(time.RFC3339Nano)
	if err := db.RecordUsageEvent(t.Context(), domlearn.UsageEvent{EntryID: "e1", EventType: "presented", CreatedAt: oldTime}); err != nil {
		t.Fatal(err)
	}
	j, _, err := db.EnqueueJob(t.Context(), domlearn.Job{DedupeKey: "old-job", TriggerType: domlearn.SignalExplicitChat, WorkspaceID: "ws-1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.FinishJob(t.Context(), j.ID, "succeeded", 100, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := db.db.ExecContext(t.Context(), `UPDATE learning_jobs SET finished_at=? WHERE id=?`, oldTime, j.ID); err != nil {
		t.Fatal(err)
	}
	res, err := db.RunMaintenance(t.Context(), fsStore, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if res.RolledUpEvents != 1 || res.PrunedJobs != 1 || !res.IncrementalFreed {
		t.Fatalf("unexpected maintenance result: %+v", res)
	}
}
