package tasksvc

import (
	"context"
	"testing"

	"github.com/AcSunday/cocogem/internal/domain/task"
)

func TestFeedbackChecksOnlyCurrentDeliveredWorkAndLearnsOnce(t *testing.T) {
	_, svc, goal, other := completionFixture(t)
	ctx := t.Context()
	var signals int
	svc.OnAcceptanceFailed = func(_ context.Context, ws, thread, id, summary, note string) {
		signals++
		if ws != goal.Task.WorkspaceID || thread != goal.Task.ThreadID || id != goal.Task.ID || summary == "" || note != "Table 2 was missing" {
			t.Fatal("wrong learning context")
		}
	}
	c, err := svc.RecordCompletion(ctx, goal.Task.ID, RecordCompletionInput{
		EvaluationGeneration: 1, InputSnapshotDigest: goal.Revision.Digest, CandidateRefs: []string{"artifact:report@v2"},
		Results:       []task.CriterionResult{{CriterionID: "outcome", Result: "passed", Evidence: []string{"artifact:report@v2"}}},
		JudgeMemberID: "user", EvidenceProducer: "human_confirmed", DecisionActiveMS: 3200,
	})
	if err != nil || c.DecisionActiveMS != 3200 {
		t.Fatalf("completion: %+v %v", c, err)
	}
	if _, err := svc.CheckDelivery(ctx, other.Task.ID, c.ID, "missed", "", 0); err == nil {
		t.Error("feedback applied to another task")
	}
	if _, err := svc.CheckDelivery(ctx, c.TaskID, "stale", "missed", "", 0); err == nil {
		t.Error("stale feedback accepted")
	}
	check, err := svc.CheckDelivery(ctx, c.TaskID, c.ID, "ok", "", 0)
	if err != nil || check.FollowUp == nil || check.FollowUp.Outcome != "ok" || signals != 0 {
		t.Fatalf("positive feedback=%+v err=%v signals=%d", check, err, signals)
	}
	if _, err := svc.CheckDelivery(ctx, c.TaskID, c.ID, "missed", "conflicting tab", 0); err == nil {
		t.Error("stale version accepted")
	}
	for _, version := range []int{1, 1, 2} {
		if _, err := svc.CheckDelivery(ctx, c.TaskID, c.ID, "missed", "Table 2 was missing", version); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.CheckDelivery(ctx, c.TaskID, c.ID, "ok", "", 2); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CheckDelivery(ctx, c.TaskID, c.ID, "missed", "", 3); err != nil {
		t.Fatal(err)
	}
	view, err := svc.Task(ctx, c.TaskID)
	if err != nil || len(view.Completions) != 1 || view.Task.Status != "completed" || signals != 1 {
		t.Fatalf("err=%v status=%s signals=%d", err, view.Task.Status, signals)
	}
	updated := view.Completions[0]
	if updated.FollowUp == nil || updated.FollowUp.Version != 4 || updated.FollowUp.Outcome != "missed" || updated.SubjectDigest != c.SubjectDigest || !updated.Accepted(view.Task, view.Revision) {
		t.Fatal("check modified accepted work or disappeared")
	}
}

func TestAnswerDurationIsOptionalAndReplaySafe(t *testing.T) {
	_, svc, thread := setup(t)
	goal := create(t, svc, thread)
	q, err := svc.AskQuestion(t.Context(), goal.Task.ID, "task", "Proceed?", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, duration := range []int64{3500, 1000000} {
		saved, err := svc.AnswerTimedQuestion(t.Context(), goal.Task.ID, q.ID, "yes", "answer-one", 1, duration)
		if err != nil || saved.DecisionActiveMS != 3500 {
			t.Fatalf("answer=%+v %v", saved, err)
		}
	}
	if task.ActiveDecisionSample(-1) != 0 || task.ActiveDecisionSample(86_400_001) != 0 {
		t.Error("implausible sample retained")
	}
}

func TestIncompleteDeliveryCannotReceiveQualityFeedback(t *testing.T) {
	for _, d := range []task.CompletionDelivery{
		{Pending: true},
		{Targets: []task.DeliveryTarget{{Action: "merge_pr", Status: task.DeliveryConfirmed, PRMerged: false}}},
		{Targets: []task.DeliveryTarget{{Action: "merge_pr", Status: task.DeliveryFailed}}},
	} {
		_, svc, goal, _ := completionFixture(t)
		c, err := svc.RecordCompletionWithDelivery(t.Context(), goal.Task.ID, RecordCompletionInput{
			EvaluationGeneration: 1, InputSnapshotDigest: goal.Revision.Digest, CandidateRefs: []string{"artifact:report@v2"},
			Results:       []task.CriterionResult{{CriterionID: "outcome", Result: "passed", Evidence: []string{"artifact:report@v2"}}},
			JudgeMemberID: "user", EvidenceProducer: "human_confirmed",
		}, &d)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := svc.CheckDelivery(t.Context(), c.TaskID, c.ID, "ok", "", 0); err == nil {
			t.Fatalf("incomplete result was scored: %+v", d)
		}
	}
}
