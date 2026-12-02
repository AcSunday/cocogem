package project

import (
	"strings"
	"testing"

	"github.com/AcSunday/cocogem/internal/contextplan"
	"github.com/AcSunday/cocogem/internal/store"
	w "github.com/AcSunday/cocogem/internal/workspace"
)

func TestPrepareContextUsesOnlyCurrentRequirementsAndExactSources(t *testing.T) {
	db, service, th := setup(t)
	created := create(t, service, th)
	revised, err := service.ReviseTask(t.Context(), created.Task.ID, 1, ReviseTaskInput{
		Goal:           "实现幂等创建；当前决定：不得新增 Redis",
		AllowedActions: created.Revision.AllowedActions, SourceMessageID: "message-20", AcceptedBy: "user",
	})
	if err != nil {
		t.Fatal(err)
	}
	sourceRun := w.Run{ID: "source-run", WorkspaceID: th.WorkspaceID, ThreadID: th.ID, TaskID: created.Task.ID, TaskRevision: 2, Status: "succeeded", CreatedAt: w.Now(), FinishedAt: w.Now()}
	source := w.Source{ID: "source-v1", WorkspaceID: th.WorkspaceID, ThreadID: th.ID, RunID: sourceRun.ID, Kind: "file", Content: "完整原文不在启动输入中"}
	otherThread := w.Thread{ID: "other-thread-ctx", WorkspaceID: th.WorkspaceID, CoordinatorID: "owner", Revision: 1, UpdatedAt: w.Now()}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		return tx.SaveThread(otherThread)
	}); err != nil {
		t.Fatal(err)
	}
	otherTask, err := service.CreateTask(t.Context(), CreateTaskInput{
		WorkspaceID: th.WorkspaceID, ThreadID: otherThread.ID, OwnerMemberID: "owner",
		Goal: "unrelated task", SourceMessageID: "other-msg", AcceptedBy: "user",
	})
	if err != nil {
		t.Fatal(err)
	}
	privateRun := w.Run{ID: "private-run", WorkspaceID: th.WorkspaceID, ThreadID: otherThread.ID, TaskID: otherTask.Task.ID, TaskRevision: 1, Status: "succeeded", CreatedAt: w.Now(), FinishedAt: w.Now()}
	privateSource := w.Source{ID: "private-draft-source", WorkspaceID: th.WorkspaceID, ThreadID: otherThread.ID, RunID: privateRun.ID, Kind: "file", Content: "私人草稿密钥", Visibility: "private"}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.InsertRun(sourceRun, "source-run-key", "source-run-hash"); err != nil {
			return err
		}
		if err := tx.InsertRun(privateRun, "private-run-key", "private-run-hash"); err != nil {
			return err
		}
		if err := tx.SaveSource(privateSource); err != nil {
			return err
		}
		return tx.SaveSource(source)
	}); err != nil {
		t.Fatal(err)
	}
	var manifest w.ContextManifest
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		var prepareErr error
		manifest, prepareErr = service.PrepareContextInTx(tx, created.Task.ID, revised.Task.CurrentRevision, 10000)
		return prepareErr
	}); err != nil {
		t.Fatal(err)
	}
	for _, wanted := range []string{"不得新增 Redis", "source-v1", "work:"} {
		if !strings.Contains(manifest.Brief, wanted) {
			t.Fatalf("brief omitted %q: %s", wanted, manifest.Brief)
		}
	}
	for _, forbidden := range []string{"实现并验证幂等创建", "private-draft-source", "私人草稿密钥", "完整原文不在启动输入中"} {
		if strings.Contains(manifest.Brief, forbidden) {
			t.Fatalf("brief exposed stale/private/full content %q: %s", forbidden, manifest.Brief)
		}
	}
	page, receipt, err := contextplan.ReadPage(manifest, source.ID, source.Content, contextplan.Digest(source.Content), "", 8)
	if err != nil || page.Content != "完整" || receipt.Bytes == 0 {
		t.Fatalf("authorized exact page = %+v %+v %v", page, receipt, err)
	}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		_, err := service.PrepareContextInTx(tx, created.Task.ID, 1, 10000)
		return err
	}); !IsCode(err, "revision_conflict") {
		t.Fatalf("retry silently moved to another goal: %v", err)
	}
}
