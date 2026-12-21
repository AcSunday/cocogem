package memorysvc

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/AcSunday/cocogem/internal/domain/conversation"
	"github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/domain/memory"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func openReflectionTestDB(t *testing.T) (*store.Store, *Service, string, string) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	now := id.Now()
	wsID := "ws-ref"
	agentID := "agent-1"
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(domws.Workspace{ID: wsID, Name: "Reflection", Revision: 1, CreatedAt: now}); err != nil {
			return err
		}
		if err := tx.SaveAgent(domws.Agent{ID: agentID, WorkspaceID: wsID, DisplayName: "Cat", Handle: "cat", Executor: "codex", Model: "m1", Revision: 1}); err != nil {
			return err
		}
		return tx.SetWorkspaceLearningSettings(wsID, memory.LearningSettings{
			MemoryEnabled:         true,
			ReflectionEnabled:     true,
			ReflectionDailyBudget: 2,
		})
	}); err != nil {
		t.Fatal(err)
	}
	return db, New(db), wsID, agentID
}

func TestReflectionWorkerCreatesProposedMemoryAndRespectsBudget(t *testing.T) {
	db, svc, wsID, _ := openReflectionTestDB(t)
	ctx := t.Context()

	j1, inserted, err := svc.EnqueueManualReflection(ctx, wsID, ManualReflectionInput{
		RequestID:      "r1",
		TriggerType:    memory.TriggerUserCorrection,
		Summary:        "导出 CSV 使用 UTF-8 BOM",
		CorrectionNote: "Excel 打开无 BOM 文件会乱码",
		Hints:          []string{"csv", "bom"},
	})
	if err != nil || !inserted || j1.Status != "queued" {
		t.Fatalf("enqueue1: inserted=%v job=%+v err=%v", inserted, j1, err)
	}
	if _, err := svc.Reflection().ProcessOne(ctx); err != nil {
		t.Fatal(err)
	}
	jobs, err := svc.ListReflectionJobs(ctx, wsID, 10)
	if err != nil || len(jobs) != 1 || jobs[0].Status != "succeeded" || jobs[0].MemoryID == "" {
		t.Fatalf("expected succeeded job with memory_id, got %+v err=%v", jobs, err)
	}
	page, err := svc.List(ctx, wsID, memory.Query{Status: "proposed", Limit: 10})
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != jobs[0].MemoryID {
		t.Fatalf("expected 1 proposed memory, got %+v err=%v", page.Items, err)
	}
	if page.Items[0].Status != "proposed" {
		t.Fatalf("reflection must never auto-activate memory, got %s", page.Items[0].Status)
	}
	// Daily budget is 2; enqueue 2 more and verify 3rd is skipped.
	for _, req := range []string{"r2", "r3"} {
		if _, _, err := svc.EnqueueManualReflection(ctx, wsID, ManualReflectionInput{
			RequestID: req, TriggerType: memory.TriggerReworkToPass, Summary: "Lesson " + req,
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.Reflection().ProcessOne(ctx); err != nil {
			t.Fatal(err)
		}
	}
	jobs, err = svc.ListReflectionJobs(ctx, wsID, 10)
	if err != nil || len(jobs) != 3 {
		t.Fatalf("expected 3 jobs, got %d err=%v", len(jobs), err)
	}
	var succeeded, skipped int
	for _, j := range jobs {
		switch j.Status {
		case "succeeded":
			succeeded++
		case "skipped":
			skipped++
		}
	}
	if succeeded != 2 || skipped != 1 {
		t.Fatalf("expected 2 succeeded and 1 skipped due to budget, got %d / %d", succeeded, skipped)
	}
	// Verify deleted thread aborts without proposing memory.
	thID := "th-deleted"
	if err := db.Write(ctx, func(tx *store.Tx) error {
		if err := tx.SaveThread(conversation.Thread{ID: thID, WorkspaceID: wsID, Title: "Deleted", Revision: 1, UpdatedAt: id.Now(), DeletedAt: id.Now()}); err != nil {
			return err
		}
		if err := tx.SetWorkspaceLearningSettings(wsID, memory.LearningSettings{
			MemoryEnabled: true, ReflectionEnabled: true, ReflectionDailyBudget: 10,
		}); err != nil {
			return err
		}
		_, _, err := tx.EnqueueReflectionJob(wsID, memory.TriggerUserCorrection, "del-1", memory.ReflectionPayload{
			WorkspaceID: wsID, ThreadID: thID, Summary: "must abort",
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Reflection().ProcessOne(ctx); err != nil {
		t.Fatal(err)
	}
	jobs, err = svc.ListReflectionJobs(ctx, wsID, 10)
	if err != nil {
		t.Fatal(err)
	}
	foundAbort := false
	for _, j := range jobs {
		if j.DedupeKey == "del-1" && j.Status == "aborted" && j.MemoryID == "" {
			foundAbort = true
		}
	}
	if !foundAbort {
		t.Fatalf("expected deleted-source job to abort cleanly: %+v", jobs)
	}
}

func TestReflectionExpiredLeaseRollsBack(t *testing.T) {
	db, _, wsID, _ := openReflectionTestDB(t)
	ctx := t.Context()
	var jobID string
	var epoch1 int
	if err := db.Write(ctx, func(tx *store.Tx) error {
		j, _, err := tx.EnqueueReflectionJob(wsID, memory.TriggerUserCorrection, "lease-1", memory.ReflectionPayload{Summary: "fence me"})
		jobID = j.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Write(ctx, func(tx *store.Tx) error {
		j, _, err := tx.ClaimNextReflectionJob("old-owner", -time.Second, 3)
		epoch1 = j.LeaseEpoch
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Write(ctx, func(tx *store.Tx) error {
		_, _, err := tx.ClaimNextReflectionJob("new-owner", time.Minute, 3)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	err := db.Write(ctx, func(tx *store.Tx) error {
		_, err := propose(tx, wsID, "reflection:"+jobID, memory.Proposal{
			RequestID: "reflection:" + jobID, Scope: "workspace", Kind: "preference", Topic: "stale", Body: "should rollback",
		})
		if err != nil {
			return err
		}
		return tx.FinishReflectionJob(jobID, "old-owner", epoch1, "succeeded", "fake", "", id.Now())
	})
	if !errors.Is(err, store.ErrReflectionLeaseExpired) {
		t.Fatalf("expected ErrReflectionLeaseExpired, got %v", err)
	}
	svc := New(db)
	page, err := svc.List(ctx, wsID, memory.Query{Status: "proposed", Limit: 10})
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("stale transaction must roll back proposed memory, got %+v err=%v", page.Items, err)
	}
}
