package engine

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	"github.com/AcSunday/cocogem/internal/domain/execution"
	"github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/domain/task"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func TestResourceWaitParallelReplies(t *testing.T) {
	for _, mode := range []string{"public", "blind", "already succeeded", "quota again"} {
		t.Run(mode, func(t *testing.T) { testResourceWaitParallelReplies(t, mode) })
	}
}

func testResourceWaitParallelReplies(t *testing.T, mode string) {
	t.Helper()
	db, view, run := seedDelegateParentFixture(t, 4)
	ctx := t.Context()
	if err := db.Write(ctx, func(tx *store.Tx) error {
		thread, err := tx.Thread(run.ThreadID)
		if err != nil {
			return err
		}
		qa := run.Agents[2]
		qa.ID, qa.DisplayName, qa.Handle = id.NewID(), "D", "custom-d"
		if err := tx.SaveAgent(qa); err != nil {
			return err
		}
		run.Agents = append(run.Agents, qa)
		for _, member := range run.Agents {
			thread.AgentIDs = append(thread.AgentIDs, member.ID)
		}
		thread.CoordinatorID = run.Agents[0].ID
		thread.Revision++
		if err := tx.SaveThread(thread); err != nil {
			return err
		}
		run.Input.Message = "@custom-a @custom-b reply"
		run.Input.Targets = slices.Clone(thread.AgentIDs[:2])
		run.Input.Audience = "public"
		if mode == "blind" {
			run.Input.Audience = ""
		}
		run.Routing = execution.Routing{Decision: "assign", Targets: run.Input.Targets}
		if err := tx.SaveRun(run); err != nil {
			return err
		}
		steps, err := tx.Steps(run.ID)
		if err != nil {
			return err
		}
		plan, err := Plan(run.ID, run.Input, run.Agents)
		if err != nil {
			return err
		}
		plan[0].ID = steps[0].ID
		if err := tx.SaveStep(plan[0]); err != nil {
			return err
		}
		return tx.SaveStep(plan[1])
	}); err != nil {
		t.Fatal(err)
	}
	blocked := nativeRunnerFunc(func(_ context.Context, req contract.Request, _ contract.Execute, o contract.Observe) error {
		if mode == "already succeeded" && strings.Contains(req.System, "(@custom-a)") {
			return o("text", map[string]any{"text": "already done"})
		}
		return contract.NativeFailure("insufficient_quota", "")
	})
	_, stop := startEngine(t, &Engine{Store: db, Fallback: blocked})
	initial := awaitRun(t, db, run.ID)
	stop()
	steps, err := loadSteps(t, db, run.ID)
	if err != nil || initial.Status != "failed" || len(steps) != 2 || steps[0].ResourceWait == nil && mode != "already succeeded" || steps[1].ResourceWait == nil {
		t.Fatalf("failed peers: %s, %+v %v", initial.Status, steps, err)
	}
	host := func() *Engine {
		return &Engine{Store: db, Fallback: nativeRunnerFunc(func(_ context.Context, _ contract.Request, _ contract.Execute, o contract.Observe) error {
			return o("text", map[string]any{"text": "reply"})
		})}
	}
	svc := tasksvc.New(db, nil)
	var firstMessage string
	for i := range steps {
		e := host()
		if i == 0 && mode == "already succeeded" {
			if err := db.Read(ctx, func(tx *store.Tx) error {
				m, err := tx.LatestStepMessage(run.ID, steps[i].ID)
				firstMessage = m.ID
				return err
			}); err != nil {
				t.Fatal(err)
			}
			continue
		}
		failed := steps[i]
		if i == 0 && mode == "quota again" {
			another, err := e.RetryStep(ctx, run.ID, failed.ID, id.NewID())
			if err != nil {
				t.Fatal(err)
			}
			_, stop := startEngine(t, &Engine{Store: db, Fallback: blocked})
			awaitRun(t, db, another.ID)
			stop()
			failed = failedStep(t, db, another.ID)
		}
		retry, err := e.RetryStep(ctx, failed.RunID, failed.ID, id.NewID())
		if err != nil {
			t.Fatal(err)
		}
		_, stop := startEngine(t, e)
		got := awaitRun(t, db, retry.ID)
		stop()
		repeated, err := e.RetryStep(ctx, failed.RunID, failed.ID, id.NewID())
		if err != nil || repeated.ID != retry.ID {
			t.Fatalf("duplicate retry returned %s, want %s, err=%v", repeated.ID, retry.ID, err)
		}
		current, err := svc.Task(ctx, run.TaskID)
		if err != nil || current.Budget.ID != view.Budget.ID || current.Budget.ActiveBranches != 0 || got.TaskRevision != run.TaskRevision || got.Status != "succeeded" {
			t.Fatalf("repair %d: status=%s task=%s err=%s %v", i, got.Status, current.Task.Status, got.Error, err)
		}
		if i == 0 {
			wait := current.Task.ResourceWait
			if wait == nil || wait.RunID != run.ID || wait.PendingStepRef != steps[1].ID || current.Task.Status != "waiting" || len(loadAttempts(t, db, got.ID)) != 1 {
				t.Fatalf("lost second peer: task=%s wait=%+v", current.Task.Status, wait)
			}
			firstMessage = got.Delivery.MessageIDs[0]
			continue
		}
		if current.Task.ResourceWait != nil || current.Task.Status != "ready" || len(got.Delivery.MessageIDs) != 2 || !slices.Contains(got.Delivery.MessageIDs, firstMessage) || len(loadAttempts(t, db, got.ID)) != 1 {
			t.Fatalf("combined delivery=%+v task=%+v attempts=%d", got.Delivery, current.Task, len(loadAttempts(t, db, got.ID)))
		}
		listed, err := svc.Deliveries(ctx, run.TaskID)
		if err != nil || len(listed.Messages) != 2 {
			t.Errorf("listed %d delivered messages, err=%v", len(listed.Messages), err)
		}
		var refs []string
		for _, msg := range got.Delivery.MessageIDs {
			refs = append(refs, "message:"+msg)
		}
		in := tasksvc.RecordCompletionInput{CandidateRefs: refs, InputSnapshotDigest: view.Revision.Digest, EvaluationGeneration: current.Task.EvaluationGeneration, JudgeMemberID: "user", EvidenceProducer: "human_confirmed"}
		for _, criterion := range view.Revision.Acceptance {
			in.Results = append(in.Results, task.CriterionResult{CriterionID: criterion.CriterionID, Result: "passed", Evidence: refs})
		}
		if _, err := svc.RecordCompletion(ctx, run.TaskID, in); err != nil {
			t.Fatal(err)
		}
	}
}
