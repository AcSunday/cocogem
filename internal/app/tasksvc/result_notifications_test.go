package tasksvc

import (
	"encoding/json"
	"strings"
	"testing"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func resultInbox(t *testing.T, svc *Service, count, unread int) []domconv.Notification {
	t.Helper()
	items, total, err := svc.ListNotifications(t.Context(), 10)
	if err != nil || len(items) != count || total != unread {
		t.Fatalf("want %d items and %d unread, got %+v and %d: %v", count, unread, items, total, err)
	}
	return items
}

func TestTaskResultPendingExternalOutcomeAndReplay(t *testing.T) {
	db, svc, view, _ := completionFixtureAt(t, 1, 1)
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		run, err := tx.Run("run")
		if err != nil {
			return err
		}
		return svc.RecordRunNotificationInTx(tx, run)
	}); err != nil {
		t.Fatal(err)
	}
	first := resultInbox(t, svc, 1, 1)[0]
	if first.Target == nil || first.Target.Artifact == nil || first.Target.Artifact.ID != "report" || first.Target.Artifact.Version != 2 {
		t.Fatalf("expected exact artifact: %+v", first)
	}
	if _, err := svc.MarkNotificationRead(t.Context(), first.ID); err != nil {
		t.Fatal(err)
	}
	record, err := svc.RecordCompletionWithDelivery(t.Context(), view.Task.ID, RecordCompletionInput{
		EvaluationGeneration: 1, InputSnapshotDigest: view.Revision.Digest,
		CandidateRefs: []string{"artifact:report@v2"},
		Results:       []domtask.CriterionResult{{CriterionID: "outcome", Result: "passed", Evidence: []string{"artifact:report@v2"}}},
		JudgeMemberID: "user", EvidenceProducer: "human_confirmed",
	}, &domtask.CompletionDelivery{Pending: true, Action: "merge_pr", PRNumber: 31})
	if err != nil {
		t.Fatal(err)
	}
	current := resultInbox(t, svc, 1, 0)[0]
	if current.ID != first.ID || current.EventType != "task_pending" || strings.Contains(current.Title, "已合并") {
		t.Fatalf("premature merge notification: %+v", current)
	}
	update := func(outcome domtask.CompletionDelivery) {
		t.Helper()
		if err := db.Write(t.Context(), func(tx *store.Tx) error {
			task, err := tx.Task(view.Task.ID)
			if err != nil {
				return err
			}
			record.AutoDelivery = &outcome
			return RecordCompletionNotificationInTx(tx, task, record)
		}); err != nil {
			t.Fatal(err)
		}
	}
	failure := domtask.CompletionDelivery{PRNumber: 31, PRMergeError: "token=secret-value /Users/someone/local"}
	update(failure)
	blocked := resultInbox(t, svc, 1, 1)[0]
	if blocked.ID != first.ID || blocked.EventType != "task_merge_failed" || blocked.Kind != "warn" || !strings.Contains(blocked.Detail, "核对") {
		t.Fatalf("missing failure: %+v", blocked)
	}
	if _, err := svc.MarkNotificationRead(t.Context(), first.ID); err != nil {
		t.Fatal(err)
	}
	update(failure)
	resultInbox(t, svc, 1, 0)
	merged := domtask.CompletionDelivery{PRNumber: 31, PRMerged: true, PRURL: "https://token@example.com/private"}
	update(merged)
	update(failure)
	last := resultInbox(t, svc, 1, 1)[0]
	if last.EventType != "task_merged" || last.Target == nil || last.Target.PRNumber != 31 || last.ID != first.ID || !strings.Contains(last.Detail, "#31") {
		t.Fatalf("merge result: %+v", last)
	}
	if err := svc.ClearNotifications(t.Context()); err != nil {
		t.Fatal(err)
	}
	update(merged)
	resultInbox(t, svc, 0, 0)
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		events, err := tx.ResultEventsAfter(view.Task.WorkspaceID, 0, 10)
		if err != nil {
			return err
		}
		if len(events) != 4 || events[3].CompletionID != record.ID || events[3].RootTaskID != view.Task.ID || events[3].TaskRevision != 1 || events[3].Type != "task_merged" {
			t.Fatalf("event history: %+v", events)
		}
		data, _ := json.Marshal([]any{events, blocked, last})
		for _, secret := range []string{"secret-value", "example.com", "/Users/", "最终交付正文", "候选正文"} {
			if strings.Contains(string(data), secret) {
				t.Fatalf("leaked %q: %s", secret, data)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestNotificationOnlyActionableChildQuestionIsVisible(t *testing.T) {
	db, svc, th := setup(t)
	root := create(t, svc, th)
	childThread := domconv.Thread{ID: "child", WorkspaceID: th.WorkspaceID, CoordinatorID: "owner", AgentIDs: []string{"owner"}, Revision: 1, UpdatedAt: domid.Now()}
	if err := db.Write(t.Context(), func(tx *store.Tx) error { return tx.SaveThread(childThread) }); err != nil {
		t.Fatal(err)
	}
	child, err := svc.CreateTask(t.Context(), CreateTaskInput{
		WorkspaceID: th.WorkspaceID, ThreadID: childThread.ID, ParentID: root.Task.ID, OwnerMemberID: "owner",
		Title: "订单", Goal: "检查订单", SourceMessageID: "source", AcceptedBy: "user",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		run := domexec.Run{ID: "child-run", WorkspaceID: th.WorkspaceID, TaskID: child.Task.ID, TaskRevision: 1, EvaluationGeneration: 1, ThreadID: childThread.ID, Status: "succeeded", Delivery: &domconv.Delivery{MessageIDs: []string{"child-reply"}}}
		if err := tx.InsertRun(run, "key", "digest"); err != nil {
			return err
		}
		if err := tx.SaveMessage(domconv.Message{ID: "child-reply", Role: "assistant", RunID: run.ID, ThreadID: run.ThreadID, Status: "completed", Content: "内部结果"}); err != nil {
			return err
		}
		return svc.RecordRunNotificationInTx(tx, run)
	}); err != nil {
		t.Fatal(err)
	}
	resultInbox(t, svc, 0, 0)
	q, err := svc.AskQuestion(t.Context(), child.Task.ID, "task", "保留哪种格式？", []string{"文本", "表格"}, "表格")
	if err != nil {
		t.Fatal(err)
	}
	n := resultInbox(t, svc, 1, 1)[0]
	if n.Target == nil || n.Target.Type != "question" || n.Target.QuestionID != q.ID || n.TaskID != child.Task.ID || !strings.Contains(n.Detail, "表格") {
		t.Fatalf("actionable question: %+v", n)
	}
	if _, err := svc.MarkNotificationRead(t.Context(), n.ID); err != nil {
		t.Fatal(err)
	}
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		questions, err := tx.OpenQuestionsForTask(child.Task.ID)
		if err != nil || len(questions) != 1 {
			t.Fatalf("mark read answered a task: %+v %v", questions, err)
		}
		events, err := tx.ResultEventsAfter(th.WorkspaceID, 0, 10)
		if err != nil || len(events) != 1 || events[0].Action != "answer" || events[0].RootTaskID != root.Task.ID || events[0].TaskID != child.Task.ID {
			t.Fatalf("wrong root: %+v %v", events, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AnswerQuestion(t.Context(), child.Task.ID, q.ID, "表格", "answer", 1); err != nil {
		t.Fatal(err)
	}
	resultInbox(t, svc, 0, 0)
	if _, err := svc.RecordHostCompletion(t.Context(), child.Task.ID, RecordCompletionInput{
		EvaluationGeneration: 1, InputSnapshotDigest: child.Revision.Digest,
		SubjectDigest: "tree-v1", CandidateRefs: []string{"candidate@1"},
		Results:       []domtask.CriterionResult{{CriterionID: "outcome", Result: "passed", Evidence: []string{"test@1"}}},
		JudgeMemberID: "reviewer", EvidenceProducer: "host_observed",
	}); err != nil {
		t.Fatal(err)
	}
	resultInbox(t, svc, 0, 0)
}

func TestNotificationsFlagPreviousDeliveryAndRetireOldQuestion(t *testing.T) {
	db, svc, view, _ := completionFixtureAt(t, 1, 1)
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		run, err := tx.Run("run")
		if err != nil {
			return err
		}
		return svc.RecordRunNotificationInTx(tx, run)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AskQuestion(t.Context(), view.Task.ID, "task", "新旧格式？", nil, ""); err != nil {
		t.Fatal(err)
	}
	resultInbox(t, svc, 2, 2)
	if _, err := svc.ReviseTask(t.Context(), view.Task.ID, 1, ReviseTaskInput{Goal: "只做新版", AcceptedBy: "user", SourceMessageID: "new-request"}); err != nil {
		t.Fatal(err)
	}
	old := resultInbox(t, svc, 1, 1)[0]
	if !old.Previous || old.EventType != "task_delivered" {
		t.Fatalf("stale delivery: %+v", old)
	}
}

func TestBudgetPauseNotifiesOnlyOnceUntilResolved(t *testing.T) {
	_, svc, th := setup(t)
	view := create(t, svc, th)
	policy := view.Budget.Policy
	policy.AutoContinuations = 1
	if _, err := svc.AdjustBudget(t.Context(), view.Task.ID, view.Budget.Revision, policy); err != nil {
		t.Fatal(err)
	}
	account, err := svc.ReserveRun(t.Context(), view.Task.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	resultInbox(t, svc, 0, 0)
	for range 2 {
		if _, err := svc.ReserveRun(t.Context(), view.Task.ID, true); !IsCode(err, "budget_exhausted") {
			t.Fatal(err)
		}
		first := resultInbox(t, svc, 1, 1)[0]
		if first.EventType != "task_limit" || first.TaskID != view.Task.ID {
			t.Fatalf("no actionable limit: %+v", first)
		}
	}
	policy.AutoContinuations = 2
	if _, err := svc.AdjustBudget(t.Context(), view.Task.ID, account.Revision, policy); err != nil {
		t.Fatal(err)
	}
	resultInbox(t, svc, 0, 0)
}

func TestTaskResultKeepsPRAndSafeLocalFailureAdvice(t *testing.T) {
	db, svc, th := setup(t)
	view := create(t, svc, th)
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		task, err := tx.Task(view.Task.ID)
		if err != nil {
			return err
		}
		task.PR = &domtask.TaskPRState{PRNumber: 19, PRURL: "https://secret@example.com/private"}
		if err := tx.SaveTask(task, task.CurrentRevision); err != nil {
			return err
		}
		run := domexec.Run{
			ID: "r", TaskID: task.ID, TaskRevision: task.CurrentRevision, EvaluationGeneration: task.EvaluationGeneration,
			ThreadID: th.ID, WorkspaceID: th.WorkspaceID, Status: "succeeded", CreatedAt: domid.Now(),
			Delivery: &domconv.Delivery{ArtifactRefs: []domconv.ArtifactRef{{ID: "report", Version: 1}, {ID: "report", Version: 2}}},
		}
		if err := tx.InsertRun(run, "pr-key", "pr-hash"); err != nil {
			return err
		}
		for _, ref := range run.Delivery.ArtifactRefs {
			if err := tx.SaveArtifact(domconv.Artifact{ID: ref.ID, Version: ref.Version, Revision: 1, ThreadID: th.ID, RunID: run.ID, Title: "报告", Body: "交付内容"}); err != nil {
				return err
			}
		}
		return svc.RecordRunNotificationInTx(tx, run)
	}); err != nil {
		t.Fatal(err)
	}
	first := resultInbox(t, svc, 1, 1)[0]
	if !strings.Contains(first.Detail, "PR #19") {
		t.Fatalf("missing PR reference: %+v", first)
	}
	record, err := svc.RecordCompletion(t.Context(), view.Task.ID, RecordCompletionInput{
		EvaluationGeneration: 1, InputSnapshotDigest: view.Revision.Digest,
		CandidateRefs: []string{"artifact:report@v2"},
		Results:       []domtask.CriterionResult{{CriterionID: "outcome", Result: "passed", Evidence: []string{"artifact:report@v2"}}},
		JudgeMemberID: "user", EvidenceProducer: "human_confirmed",
	})
	if err != nil {
		t.Fatal(err)
	}
	accepted := resultInbox(t, svc, 1, 1)[0]
	if accepted.ID != first.ID || accepted.Target == nil || accepted.Target.PRNumber != 19 || !strings.Contains(accepted.Detail, "PR #19") {
		t.Fatalf("acceptance lost the task PR: %+v", accepted)
	}
	if accepted.Target.Artifact == nil || accepted.Target.Artifact.Version != 2 || accepted.Target.MessageID != "" {
		t.Fatalf("wrong accepted version: %+v", accepted.Target)
	}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		task, err := tx.Task(view.Task.ID)
		if err != nil {
			return err
		}
		task.PR = nil
		record.AutoDelivery = &domtask.CompletionDelivery{CommitError: "token=secret /Users/local/private"}
		return RecordCompletionNotificationInTx(tx, task, record)
	}); err != nil {
		t.Fatal(err)
	}
	blocked := resultInbox(t, svc, 1, 1)[0]
	if blocked.ID != first.ID || blocked.EventType != "task_apply_failed" || !strings.Contains(blocked.Detail, "核对") || strings.Contains(blocked.Detail, "secret") {
		t.Fatalf("unsafe local failure: %+v", blocked)
	}
}

func TestArtifactFeedbackNotificationFollowsConversationDelivery(t *testing.T) {
	db, svc, th := setup(t)
	run := domexec.Run{
		ID: "r", ThreadID: th.ID, WorkspaceID: th.WorkspaceID, Status: "succeeded", CreatedAt: domid.Now(),
		Delivery: &domconv.Delivery{ArtifactRefs: []domconv.ArtifactRef{{ID: "a", Version: 2}, {ID: "private", Version: 1}}},
	}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.InsertRun(run, "feedback-key", "feedback-hash"); err != nil {
			return err
		}
		for _, a := range []domconv.Artifact{
			{ID: "a", Version: 1, Revision: 1, ThreadID: th.ID, RunID: run.ID, Title: "旧版"},
			{ID: "a", Version: 2, Revision: 1, ThreadID: th.ID, RunID: run.ID, Title: "设计复核", Body: "token=secret"},
			{ID: "private", Version: 1, Revision: 1, ThreadID: th.ID, RunID: run.ID, Title: "私密附件", Audience: "private"},
		} {
			if err := tx.SaveArtifact(a); err != nil {
				return err
			}
		}
		return svc.RecordRunNotificationInTx(tx, run)
	}); err != nil {
		t.Fatal(err)
	}
	first := resultInbox(t, svc, 1, 1)[0]
	if _, err := svc.MarkNotificationRead(t.Context(), first.ID); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "private"} {
		if _, err := svc.SetArtifactFeedback(t.Context(), id, 1, "1", "accepted"); err != nil {
			t.Fatal(err)
		}
		resultInbox(t, svc, 1, 0)
	}
	if _, err := svc.SetArtifactFeedback(t.Context(), "a", 2, "1", "accepted"); err != nil {
		t.Fatal(err)
	}
	accepted := resultInbox(t, svc, 1, 1)[0]
	if accepted.ID != first.ID || accepted.EventType != "conversation_accepted" || accepted.Kind != "gem" ||
		accepted.Target == nil || accepted.Target.Artifact == nil || accepted.Target.Artifact.Version != 2 || !strings.Contains(accepted.Detail, "设计复核") {
		t.Fatalf("incorrect feedback notification: %+v", accepted)
	}
	if _, err := svc.MarkNotificationRead(t.Context(), first.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetArtifactFeedback(t.Context(), "a", 2, "2", "accepted"); err != nil {
		t.Fatal(err)
	}
	resultInbox(t, svc, 1, 0)
	if _, err := svc.SetArtifactFeedback(t.Context(), "a", 2, "3", "dismissed"); err != nil {
		t.Fatal(err)
	}
	if updated := resultInbox(t, svc, 1, 0)[0]; updated.Kind == "gem" {
		t.Fatalf("stale acceptance: %+v", updated)
	}
}

func TestTaskArtifactFeedbackDoesNotAcceptTaskOrNotifyTwice(t *testing.T) {
	_, svc, _, _ := completionFixtureAt(t, 1, 1)
	if _, err := svc.SetArtifactFeedback(t.Context(), "report", 2, "1", "accepted"); err != nil {
		t.Fatal(err)
	}
	resultInbox(t, svc, 0, 0)
}
