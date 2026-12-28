package engine

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func completeResultFixture(t *testing.T, db *store.Store, run domexec.Run, content string) {
	t.Helper()
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		steps, err := tx.Steps(run.ID)
		if err != nil {
			return err
		}
		for _, step := range steps {
			step.Status = "succeeded"
			if err := tx.SaveStep(step); err != nil {
				return err
			}
		}
		step := steps[len(steps)-1]
		return tx.SaveMessage(domconv.Message{ID: "answer", ThreadID: run.ThreadID, RunID: run.ID, StepID: step.ID, AgentID: step.AgentID, Role: "assistant", Status: "completed", Content: content})
	}); err != nil {
		t.Fatal(err)
	}
}

func TestResultNotificationOrdinaryAndRecoveredReply(t *testing.T) {
	for _, recovering := range []bool{false, true} {
		name := "ordinary"
		if recovering {
			name = "recovered"
		}
		t.Run(name, func(t *testing.T) {
			e, db, run, _, _ := seedMethodFixture(t, nil)
			if err := db.Write(t.Context(), func(tx *store.Tx) error {
				th, err := tx.Thread(run.ThreadID)
				if err != nil {
					return err
				}
				th.Title = "库存同步"
				return tx.SaveThread(th)
			}); err != nil {
				t.Fatal(err)
			}
			completeResultFixture(t, db, run, "已核对每条库存记录。\n不要复制第二句话。")
			for range 2 {
				if recovering {
					if err := e.recoverRun(t.Context(), run.ID); err != nil {
						t.Fatal(err)
					}
				} else {
					e.finish(t.Context(), run, "succeeded", nil)
				}
			}
			if err := db.Read(t.Context(), func(tx *store.Tx) error {
				items, unread, err := tx.ListNotifications(10)
				if err != nil || len(items) != 1 || unread != 1 {
					t.Fatalf("expected one reply: %+v unread=%d err=%v", items, unread, err)
				}
				n := items[0]
				if n.ThreadID != run.ThreadID || n.TaskID != "" || n.Target == nil || n.Target.Type != "conversation" || n.Target.MessageID != "answer" || n.Target.RunID != run.ID || !strings.Contains(n.Detail, "库存同步") || !strings.Contains(n.Detail, "已核对") || strings.Contains(n.Detail, "第二句") {
					t.Fatalf("wrong reply: %+v", n)
				}
				th, err := tx.Thread(run.ThreadID)
				if err != nil || !th.Unread {
					t.Fatalf("expected unread thread: %+v %v", th, err)
				}
				events, err := tx.ResultEventsAfter(run.WorkspaceID, 0, 10)
				if err != nil || len(events) != 1 || events[0].Target.MessageID != "answer" || events[0].ThreadID != run.ThreadID || strings.Contains(events[0].Summary, "库存") {
					t.Fatalf("expected one source-free event: %+v %v", events, err)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestResultNotificationPromotedTaskAndAcceptance(t *testing.T) {
	e, db, run, _, step := seedMethodFixture(t, nil)
	run.TaskIntake = true
	run.Input.Message = "核对每条库存记录并提交报告"
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveRun(run); err != nil {
			return err
		}
		return tx.SaveMessage(domconv.Message{ID: "user", ThreadID: run.ThreadID, RunID: run.ID, Role: "user", Status: "completed", Content: run.Input.Message})
	}); err != nil {
		t.Fatal(err)
	}
	in, _ := json.Marshal(taskPromotionInput{Title: "核对库存", Goal: run.Input.Message, EvidenceQuote: run.Input.Message})
	if _, err := e.promoteTask(t.Context(), run, step, in); err != nil {
		t.Fatal(err)
	}
	completeResultFixture(t, db, run, "已核对库存，差异为零。")
	// The caller still holds the pre-promotion snapshot.
	e.finish(t.Context(), run, "succeeded", nil)
	svc := tasksvc.New(db, nil)
	items, unread, err := svc.ListNotifications(t.Context(), 10)
	if err != nil || len(items) != 1 || unread != 1 {
		t.Fatalf("delivery: %+v %d %v", items, unread, err)
	}
	first := items[0]
	if first.Target == nil || first.Target.Type != "task" || first.TaskID == "" || first.ThreadID != run.ThreadID || first.Target.RunID != run.ID || first.EventType != "task_delivered" {
		t.Fatalf("promoted task delivered as chat: %+v", first)
	}
	if _, err := svc.MarkNotificationRead(t.Context(), first.ID); err != nil {
		t.Fatal(err)
	}
	view, err := svc.Task(t.Context(), first.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	input := tasksvc.RecordCompletionInput{
		EvaluationGeneration: view.Task.EvaluationGeneration, InputSnapshotDigest: view.Revision.Digest,
		CandidateRefs: []string{"message:answer"}, JudgeMemberID: "user", EvidenceProducer: "human_confirmed",
		Results: []domtask.CriterionResult{{CriterionID: "outcome", Result: "passed", Evidence: []string{"message:answer"}}},
	}
	if _, err := svc.RecordCompletion(t.Context(), first.TaskID, input); err != nil {
		t.Fatal(err)
	}
	items, unread, err = svc.ListNotifications(t.Context(), 10)
	if err != nil || len(items) != 1 || items[0].ID != first.ID || items[0].EventType != "task_accepted" || unread != 1 {
		t.Fatalf("acceptance must update the original result: %+v unread=%d %v", items, unread, err)
	}
}

func TestResultNotificationsSuppressRestrictedContentAndRawFailures(t *testing.T) {
	for _, mode := range []string{"internal", "private", "blind", "error", "secrets", "canceled"} {
		t.Run(mode, func(t *testing.T) {
			e, db, run, _, _ := seedMethodFixture(t, nil)
			if err := db.Write(t.Context(), func(tx *store.Tx) error {
				th, err := tx.Thread(run.ThreadID)
				if err != nil {
					return err
				}
				th.Internal = mode == "internal"
				th.Title = "检查 /Users/someone/private.env"
				if mode == "private" || mode == "blind" {
					run.Input.Audience = mode
				}
				if err := tx.SaveThread(th); err != nil {
					return err
				}
				return tx.SaveRun(run)
			}); err != nil {
				t.Fatal(err)
			}
			const secret = "Bearer abcdefghijklmnopqrstuvwxyz"
			switch mode {
			case "error":
				e.finish(t.Context(), run, "failed", errors.New(secret))
			case "canceled":
				e.finish(t.Context(), run, "canceled", nil)
			default:
				completeResultFixture(t, db, run, "token=prod-12345 "+secret)
				e.finish(t.Context(), run, "succeeded", nil)
			}
			if err := db.Read(t.Context(), func(tx *store.Tx) error {
				items, unread, err := tx.ListNotifications(10)
				if err != nil {
					return err
				}
				events, err := tx.ResultEventsAfter(run.WorkspaceID, 0, 10)
				if err != nil {
					return err
				}
				want := 0
				if mode == "error" || mode == "secrets" {
					want = 1
				}
				if len(items) != want || unread != want || len(events) != want {
					t.Fatalf("unexpected alerts: %+v events=%+v unread=%d", items, events, unread)
				}
				body, _ := json.Marshal([]any{items, events})
				for _, value := range []string{"prod-12345", "private.env", "abcdefghi"} {
					if strings.Contains(string(body), value) {
						t.Fatalf("leaked private data in %s", body)
					}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestResultNotificationRetryReplacesBlocker(t *testing.T) {
	db, source, steps := retrySource(t, []customStepSpec{{Agent: 0, Role: "responder", Instruction: "retry"}}, []string{"failed"})
	runner := nativeRunnerFunc(func(_ context.Context, _ contract.Request, _ contract.Execute, observe contract.Observe) error {
		return observe("text", map[string]any{"text": "已重新核对"})
	})
	e := Engine{Store: db, Runners: map[string]contract.Runner{"claude": runner}, Limits: DefaultLimits()}
	if err := db.Write(t.Context(), func(tx *store.Tx) error { return e.tasks().RecordRunNotificationInTx(tx, source) }); err != nil {
		t.Fatal(err)
	}
	items, unread, err := e.tasks().ListNotifications(t.Context(), 10)
	if err != nil || len(items) != 1 || unread != 1 || items[0].EventType != "conversation_blocked" {
		t.Fatalf("missing blocker: %+v %d %v", items, unread, err)
	}
	first := items[0]
	retry, err := e.RetryStep(t.Context(), source.ID, steps[0].ID, "retry-result-request")
	if err != nil {
		t.Fatal(err)
	}
	items, unread, err = e.tasks().ListNotifications(t.Context(), 10)
	if err != nil || len(items) != 0 || unread != 0 {
		t.Fatalf("queued retry kept stale blocker: %+v %d %v", items, unread, err)
	}
	_, wait := startEngine(t, &e)
	defer wait()
	run := awaitRun(t, db, retry.ID)
	if run.Status != "succeeded" {
		t.Fatalf("retry failed: %s", run.Error)
	}
	if _, err := e.RetryStep(t.Context(), source.ID, steps[0].ID, "retry-result-request"); err != nil {
		t.Fatal(err)
	}
	items, unread, err = e.tasks().ListNotifications(t.Context(), 10)
	if err != nil || len(items) != 1 || unread != 1 || items[0].ID != first.ID || items[0].EventType != "conversation_replied" || items[0].Target == nil || items[0].Target.RunID != retry.ID {
		t.Fatalf("retry result: %+v %d %v", items, unread, err)
	}
}
