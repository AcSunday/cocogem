package sqlite

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/AcSunday/cocogem/internal/domain/conversation"
	"github.com/AcSunday/cocogem/internal/domain/execution"
	"github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/domain/workspace"
)

func TestUnsealBlindBatchUpdatesAllEntitiesWithoutClobberingChunksOrRevision(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	ws := workspace.Workspace{ID: id.NewID(), Name: "vis", Revision: 1}
	th := conversation.Thread{ID: id.NewID(), WorkspaceID: ws.ID, Title: "T", Revision: 1, UpdatedAt: id.Now()}
	run := execution.Run{ID: id.NewID(), WorkspaceID: ws.ID, ThreadID: th.ID, Status: "running", CreatedAt: id.Now()}
	batchID := "blind:" + run.ID + ":root"
	blindMeta := conversation.AudienceMeta{
		Audience:     conversation.AudienceBlind,
		VisibleTo:    []string{"cat-a"},
		BlindBatchID: batchID,
	}
	privMeta := conversation.AudienceMeta{
		Audience:  conversation.AudiencePrivate,
		VisibleTo: []string{"cat-a", "referee"},
	}

	step := execution.Step{ID: id.NewID(), RunID: run.ID, AgentID: "cat-a", Role: "responder", Status: "succeeded"}
	step.ApplyAudience(blindMeta)

	blindMsg := conversation.Message{
		ID: id.NewID(), ThreadID: th.ID, RunID: run.ID, StepID: step.ID,
		AgentID: "cat-a", Role: "assistant", ContentFormat: id.ContentFormatChunksV1,
		Status: "completed", CreatedAt: id.Now(),
	}
	blindMsg.ApplyAudience(blindMeta)

	privMsg := conversation.Message{
		ID: id.NewID(), ThreadID: th.ID, RunID: run.ID, StepID: step.ID,
		AgentID: "cat-a", Role: "assistant", Content: "secret",
		Status: "completed", CreatedAt: id.Now(),
	}
	privMsg.ApplyAudience(privMeta)

	src := conversation.Source{
		ID: id.NewID(), WorkspaceID: ws.ID, ThreadID: th.ID, RunID: run.ID,
		Kind: "web", Title: "blind source", Content: "evidence", SHA256: "abc", CapturedAt: id.Now(),
	}
	src.ApplyAudience(blindMeta)

	art := conversation.Artifact{
		ID: id.NewID(), Version: 1, Revision: 1, ThreadID: th.ID, RunID: run.ID, StepID: step.ID,
		Type: "note", Title: "blind note", Body: "findings", CreatedAt: id.Now(),
	}
	art.ApplyAudience(blindMeta)

	if err := db.Write(t.Context(), func(tx *Tx) error {
		if err := tx.SaveWorkspace(ws); err != nil {
			return err
		}
		if err := tx.SaveThread(th); err != nil {
			return err
		}
		if err := tx.InsertRun(run, id.NewID(), "hash"); err != nil {
			return err
		}
		if err := tx.SaveStep(step); err != nil {
			return err
		}
		if err := tx.SaveMessage(blindMsg); err != nil {
			return err
		}
		if err := tx.AppendMessageChunk(blindMsg.ID, 1, "chunked blind findings"); err != nil {
			return err
		}
		if err := tx.SaveMessage(privMsg); err != nil {
			return err
		}
		if err := tx.SaveSource(src); err != nil {
			return err
		}
		return tx.SaveArtifact(art)
	}); err != nil {
		t.Fatal(err)
	}

	// Verify metadata readers deserialize audience fields cleanly before unseal.
	if err := db.Read(t.Context(), func(tx *Tx) error {
		metas, err := tx.MessagesMetadata(th.ID)
		if err != nil || len(metas) != 2 {
			t.Fatalf("MessagesMetadata: %+v %v", metas, err)
		}
		if metas[0].Audience != conversation.AudienceBlind || metas[0].BlindBatchID != batchID || metas[0].UnsealedAt != "" {
			t.Fatalf("blind metadata lost: %+v", metas[0])
		}
		if metas[1].Audience != conversation.AudiencePrivate || !slices.Equal(metas[1].VisibleTo, []string{"cat-a", "referee"}) {
			t.Fatalf("private metadata lost: %+v", metas[1])
		}
		srcs, err := tx.SourceMetadata(th.ID)
		if err != nil || len(srcs) != 1 || srcs[0].Audience != conversation.AudienceBlind {
			t.Fatalf("SourceMetadata lost audience: %+v %v", srcs, err)
		}
		arts, err := tx.ArtifactsMetadata(th.ID)
		if err != nil || len(arts) != 1 || arts[0].Audience != conversation.AudienceBlind {
			t.Fatalf("ArtifactsMetadata lost audience: %+v %v", arts, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	unsealedAt := "2026-12-09T06:00:00Z"
	var unsealedIDs []string
	var changed bool
	if err := db.Write(t.Context(), func(tx *Tx) error {
		var err error
		unsealedIDs, changed, err = tx.UnsealBlindBatch(th.ID, batchID, unsealedAt)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if !changed || !slices.Equal(unsealedIDs, []string{blindMsg.ID}) {
		t.Fatalf("UnsealBlindBatch = (%v, %v), want ([%s], true)", unsealedIDs, changed, blindMsg.ID)
	}

	// Second call is idempotent and reports no changes.
	if err := db.Write(t.Context(), func(tx *Tx) error {
		ids2, changed2, err := tx.UnsealBlindBatch(th.ID, batchID, "2026-12-09T07:00:00Z")
		if err != nil {
			return err
		}
		if changed2 || len(ids2) != 0 {
			t.Fatalf("second UnsealBlindBatch was not idempotent: (%v, %v)", ids2, changed2)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	if err := db.Read(t.Context(), func(tx *Tx) error {
		msgs, err := tx.Messages(th.ID)
		if err != nil {
			return err
		}
		if msgs[0].UnsealedAt != unsealedAt {
			t.Fatalf("unsealed chunked message missing unsealed_at: %+v", msgs[0])
		}
		chunkContent, _, _, _, _, err := tx.MessageWindow(blindMsg.ID, 1, 0, 1024)
		if err != nil || chunkContent != "chunked blind findings" {
			t.Fatalf("chunked content lost after unseal: %q err=%v", chunkContent, err)
		}
		if msgs[1].Audience != conversation.AudiencePrivate || msgs[1].UnsealedAt != "" {
			t.Fatalf("private message was touched by blind unseal: %+v", msgs[1])
		}
		steps, err := tx.BlindBatchSteps(th.ID, batchID)
		if err != nil || len(steps) != 1 || steps[0].UnsealedAt != unsealedAt {
			t.Fatalf("blind step not unsealed: %+v %v", steps, err)
		}
		gotSrc, err := tx.Source(src.ID)
		if err != nil || gotSrc.UnsealedAt != unsealedAt {
			t.Fatalf("blind source not unsealed: %+v %v", gotSrc, err)
		}
		gotArt, err := tx.Artifact(art.ID, art.Version)
		if err != nil || gotArt.UnsealedAt != unsealedAt || gotArt.Revision != 1 {
			t.Fatalf("blind artifact not unsealed cleanly: %+v %v", gotArt, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
