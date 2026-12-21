package sqlite

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/AcSunday/cocogem/internal/domain/eval"
	"github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/domain/memory"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
)

func TestReflectionJobDedupeAndLeaseFencing(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := id.Now()
	if err := db.Write(t.Context(), func(tx *Tx) error {
		return tx.SaveWorkspace(domws.Workspace{ID: "ws-1", Name: "WS", Revision: 1, CreatedAt: now})
	}); err != nil {
		t.Fatal(err)
	}
	var jobID string
	if err := db.Write(t.Context(), func(tx *Tx) error {
		hasBefore, err := tx.HasReflectionJob("ws-1", "dedupe-1")
		if err != nil || hasBefore {
			t.Fatalf("expected no job before enqueue: has=%v err=%v", hasBefore, err)
		}
		j1, inserted, err := tx.EnqueueReflectionJob("ws-1", memory.TriggerUserCorrection, "dedupe-1", memory.ReflectionPayload{Summary: "fix export"})
		if err != nil || !inserted {
			t.Fatalf("first enqueue: inserted=%v err=%v", inserted, err)
		}
		hasAfter, err := tx.HasReflectionJob("ws-1", "dedupe-1")
		if err != nil || !hasAfter {
			t.Fatalf("expected job after enqueue: has=%v err=%v", hasAfter, err)
		}
		jobID = j1.ID
		j2, inserted2, err := tx.EnqueueReflectionJob("ws-1", memory.TriggerUserCorrection, "dedupe-1", memory.ReflectionPayload{Summary: "dup"})
		if err != nil || inserted2 || j2.ID != j1.ID {
			t.Fatalf("second enqueue should dedupe: inserted=%v id=%s want=%s err=%v", inserted2, j2.ID, j1.ID, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// Expired lease can be reclaimed and stale owner cannot finish.
	var claimed1, claimed2 memory.ReflectionJob
	if err := db.Write(t.Context(), func(tx *Tx) error {
		var ok bool
		var err error
		claimed1, ok, err = tx.ClaimNextReflectionJob("worker-1", -time.Second, 3)
		if err != nil || !ok || claimed1.ID != jobID {
			t.Fatalf("claim1: ok=%v err=%v", ok, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Write(t.Context(), func(tx *Tx) error {
		var ok bool
		var err error
		claimed2, ok, err = tx.ClaimNextReflectionJob("worker-2", time.Minute, 3)
		if err != nil || !ok || claimed2.LeaseEpoch != claimed1.LeaseEpoch+1 {
			t.Fatalf("claim2: ok=%v epoch=%d err=%v", ok, claimed2.LeaseEpoch, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Write(t.Context(), func(tx *Tx) error {
		err := tx.FinishReflectionJob(jobID, "worker-1", claimed1.LeaseEpoch, "succeeded", "mem-stale", "", id.Now())
		if !errors.Is(err, ErrReflectionLeaseExpired) {
			t.Fatalf("stale worker should fail lease fencing, got %v", err)
		}
		return tx.FinishReflectionJob(jobID, "worker-2", claimed2.LeaseEpoch, "succeeded", "mem-ok", "", id.Now())
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Read(t.Context(), func(tx *Tx) error {
		count, err := tx.CountWorkspaceReflectionsSince("ws-1", "2000-01-01T00:00:00Z")
		if err != nil || count != 1 {
			t.Fatalf("count=%d err=%v", count, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestEvalSuiteBatchAndInterruptRecovery(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := id.Now()
	if err := db.Write(t.Context(), func(tx *Tx) error {
		return tx.SaveWorkspace(domws.Workspace{ID: "ws-1", Name: "WS", Revision: 1, CreatedAt: now})
	}); err != nil {
		t.Fatal(err)
	}
	suite := eval.Suite{
		ID: "suite-1", WorkspaceID: "ws-1", Name: "Core", Version: 1, Digest: "sha256:s1",
		Cases:     []eval.Case{{ID: "c1", Title: "Case 1", Goal: "do x", Grader: eval.GraderSpec{Kind: "artifact_match", RequiredSubstrings: []string{"ok"}}}},
		CreatedAt: now, UpdatedAt: now,
	}
	batch := eval.Batch{
		ID: "batch-1", WorkspaceID: "ws-1", SuiteID: "suite-1", SuiteDigest: "sha256:s1",
		Generation: 1, State: "queued", ProfileID: "p1", Executor: "codex", Model: "m1",
		Total: 1, Assignments: []eval.Assignment{{CaseID: "c1", CaseTitle: "Case 1", Status: "pending"}},
		CreatedAt: now, UpdatedAt: now,
	}
	if err := db.Write(t.Context(), func(tx *Tx) error {
		if err := tx.SaveEvalSuite(suite); err != nil {
			return err
		}
		if err := tx.InsertEvalBatch(batch, "req-1", "dig-1"); err != nil {
			return err
		}
		got, err := tx.EvalRequest("ws-1", "req-1", "dig-1")
		if err != nil || got != "batch-1" {
			t.Fatalf("EvalRequest got=%q err=%v", got, err)
		}
		if _, err := tx.EvalRequest("ws-1", "req-1", "dig-other"); !errors.Is(err, ErrEvalConflict) {
			t.Fatalf("expected conflict on mismatched digest, got %v", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Write(t.Context(), func(tx *Tx) error {
		claimed, ok, err := tx.ClaimNextEvalBatch()
		if err != nil || !ok || claimed.State != "running" {
			t.Fatalf("claim batch: ok=%v state=%s err=%v", ok, claimed.State, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Write(t.Context(), func(tx *Tx) error {
		n, err := tx.RecoverInterruptedEvalBatches()
		if err != nil || n != 1 {
			t.Fatalf("recover=%d err=%v", n, err)
		}
		b, err := tx.EvalBatch("batch-1")
		if err != nil || b.State != "incomplete" || b.Assignments[0].Status != "interrupted" {
			t.Fatalf("recovered batch=%+v err=%v", b, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
