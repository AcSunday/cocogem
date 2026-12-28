package tasksvc

import (
	"fmt"
	"testing"

	"github.com/AcSunday/cocogem/internal/domain/conversation"
	"github.com/AcSunday/cocogem/internal/domain/execution"
	"github.com/AcSunday/cocogem/internal/domain/permission"
	"github.com/AcSunday/cocogem/internal/domain/task"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func TestBoundedTaskDeliveryReads(t *testing.T) {
	db, s, thread := setup(t)
	view := create(t, s, thread)
	add := func(n int) {
		t.Helper()
		writeProgress(t, db, func(tx *store.Tx) error {
			run := progressRun(view, fmt.Sprintf("run-%d", n))
			run.Delivery.ArtifactRefs = []conversation.ArtifactRef{{ID: "draft", Version: n}}
			if err := saveReply(tx, run); err != nil {
				return err
			}
			return tx.SaveArtifact(conversation.Artifact{ID: "draft", Version: n, Revision: 1, ThreadID: thread.ID, RunID: run.ID, Title: "Results"})
		})
	}
	queries := func(n int) int64 {
		t.Helper()
		before := db.QueryCount()
		page, err := s.Deliveries(t.Context(), view.Task.ID)
		if err != nil || len(page.Artifacts) != n || len(page.Messages) != n {
			t.Fatalf("expected %d exact deliveries, got %d reports and %d replies: %v", n, len(page.Artifacts), len(page.Messages), err)
		}
		return int64(db.QueryCount() - before)
	}
	add(1)
	small := queries(1)
	for n := 2; n <= 12; n++ {
		add(n)
	}
	large := queries(12)
	t.Logf("delivery queries for 1 and 12 versions: %d, %d", small, large)
	if large != small || large > 6 {
		t.Fatalf("reads scaled with versions: %d -> %d", small, large)
	}
}

func TestRetryProgressOnlyIncludesExplicitReadOnlyPeerDeliveries(t *testing.T) {
	for _, readOnly := range []bool{true, false} {
		t.Run(fmt.Sprintf("readonly=%t", readOnly), func(t *testing.T) {
			db, s, thread := setup(t)
			view := create(t, s, thread)
			source := progressRun(view, "first")
			source.CreatedAt = "2026-12-01T00:00:01.77Z"
			source.Status = "failed"
			source.Delivery = nil
			retry := progressRun(view, "retry")
			retry.CreatedAt = "2026-12-01T00:00:01.771Z"
			retry.RetryOfStepID = "stopped"
			retry.Input.RetryOfRunID = source.ID
			retry.Input.Targets = []string{"writer", "analyst"}
			retry.Delivery.MessageIDs = append(retry.Delivery.MessageIDs, "peer-message")
			retry.Delivery.ArtifactRefs = []conversation.ArtifactRef{{ID: "peer-result", Version: 2}}
			writeProgress(t, db, func(tx *store.Tx) error {
				if err := tx.InsertRun(source, source.ID, source.ID); err != nil {
					return err
				}
				if err := saveReply(tx, retry); err != nil {
					return err
				}
				for _, step := range []execution.Step{
					{ID: "peer", RunID: source.ID, AgentID: "analyst", Status: "succeeded", ReadOnly: readOnly},
					{ID: "stopped", RunID: source.ID, AgentID: "writer", Status: "failed", ReadOnly: true, ResourceWait: &task.ResourceWait{Reason: "quota"}},
					{ID: "replacement", RunID: retry.ID, AgentID: "writer", Status: "succeeded", ReadOnly: true, RetryOfStepID: "stopped"},
				} {
					if err := tx.SaveStep(step); err != nil {
						return err
					}
				}
				if err := tx.SaveMessage(conversation.Message{ID: "peer-message", RunID: source.ID, ThreadID: thread.ID, Status: "completed", Role: "assistant", StepID: "peer", Content: "Complete"}); err != nil {
					return err
				}
				return tx.SaveArtifact(conversation.Artifact{ID: "peer-result", Version: 2, Revision: 1, ThreadID: thread.ID, RunID: source.ID, Title: "Peer"})
			})
			p := readProgress(t, s, view.Task.ID)
			page, err := s.Deliveries(t.Context(), view.Task.ID)
			if err != nil {
				t.Fatal(err)
			}
			if readOnly != (p.Phase == "review") || readOnly != (len(p.Results) == 1) || readOnly != (len(page.Artifacts) == 1 && len(page.Messages) == 2) {
				t.Fatalf("retry evidence differs across projections: %+v, reports %d, replies %d", p, len(page.Artifacts), len(page.Messages))
			}
		})
	}
}

func TestCurrentDraftAndPermissionExpireTogether(t *testing.T) {
	db, s, thread := setup(t)
	view := create(t, s, thread)
	run := progressRun(view, "writing")
	run.Status = "running"
	run.FinishedAt = ""
	run.Delivery = nil
	writeProgress(t, db, func(tx *store.Tx) error {
		if err := tx.InsertRun(run, run.ID, run.ID); err != nil {
			return err
		}
		for v := 1; v <= 2; v++ {
			if err := tx.SaveArtifact(conversation.Artifact{ID: "paper", Version: v, Revision: 1, ThreadID: thread.ID, RunID: run.ID, Type: "research_report", Title: "Draft does not constitute a final conclusion"}); err != nil {
				return err
			}
		}
		return tx.SavePermissionRequest(permission.ToolPermissionRequest{
			ID: "ask", ThreadID: thread.ID, WorkspaceID: thread.WorkspaceID, RunID: run.ID,
			StepID: "step", AttemptID: "attempt", MemberID: "owner", ToolCallID: "call", Origin: permission.OriginHost, Action: "write", ToolName: "write_file", NormalizedResourceScope: "/tmp/outside",
			ArgumentsDigest: "digest", PermissionEpoch: 1, Status: permission.PermissionPending, Revision: 1, CreatedAt: run.CreatedAt,
		})
	})
	p := readProgress(t, s, view.Task.ID)
	if len(p.Results) != 1 || p.Results[0].Status != "draft" || p.Results[0].Version != 2 || p.Outcome != "" || p.Decisions != 1 || p.Action.Kind != "authorize" {
		t.Fatalf("incorrect writing projection: %+v", p)
	}
	writeProgress(t, db, func(tx *store.Tx) error {
		view.Task.EvaluationGeneration++
		return tx.SaveTask(view.Task, view.Task.CurrentRevision)
	})
	p = readProgress(t, s, view.Task.ID)
	if p.Decisions != 0 || len(p.Results) > 0 {
		t.Fatalf("stale approval or draft: %+v", p)
	}
}
