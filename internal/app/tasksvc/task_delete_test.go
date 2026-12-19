package tasksvc

import (
	"context"
	"errors"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"slices"
	"testing"
)

func TestPermanentDeleteTasksRemovesOwnedTreeAndConversation(t *testing.T) {
	db, service, th := setup(t)
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		return tx.SaveAgent(domws.Agent{
			ID: "owner", WorkspaceID: th.WorkspaceID, DisplayName: "Owner",
			Handle: "owner", Model: "default", Revision: 1,
		})
	}); err != nil {
		t.Fatal(err)
	}
	root := create(t, service, th)
	child, err := service.CreateTask(t.Context(), CreateTaskInput{
		WorkspaceID: th.WorkspaceID, ParentID: root.Task.ID, OwnerMemberID: "owner",
		Goal: "完成子任务", AllowedActions: []string{"read", "write"},
		SourceMessageID: "child-source", AcceptedBy: "user",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.AskQuestion(t.Context(), root.Task.ID, "task", "选择交付格式", []string{"摘要", "完整报告"}, "摘要"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.SubmitInbox(t.Context(), child.Task.ID, SubmitInboxInput{
		SourceMessageID: "inbox-source", ExpectedRevision: child.Task.CurrentRevision,
		Kind: "supplement", Body: "补充子任务说明", ApplicationPolicy: "next_boundary",
		IdempotencyKey: "inbox-delete-test",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.AddDependency(t.Context(), domtask.TaskDependency{
		ProducerTaskID: child.Task.ID, ConsumerTaskID: root.Task.ID, Mode: "pinned",
	}); err != nil {
		t.Fatal(err)
	}
	criterion := root.Revision.Acceptance[0]
	if _, err := service.RecordHostCompletion(t.Context(), root.Task.ID, RecordCompletionInput{
		EvaluationGeneration: root.Task.EvaluationGeneration,
		InputSnapshotDigest:  root.Revision.Digest,
		SubjectDigest:        "subject-delete-test",
		Results: []domtask.CriterionResult{{
			CriterionID: criterion.CriterionID, Result: "inconclusive",
		}},
		JudgeMemberID: "user", EvidenceProducer: "host_observed",
	}); err != nil {
		t.Fatal(err)
	}

	run := domexec.Run{
		ID: "delete-run", WorkspaceID: th.WorkspaceID, ThreadID: th.ID,
		TaskID: root.Task.ID, Status: "succeeded", CreatedAt: domid.Now(),
		Input: domexec.RunInput{Message: "已完成"},
	}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.InsertRun(run, "delete-run-key", "delete-run-hash"); err != nil {
			return err
		}
		if err := tx.SaveArtifact(domconv.Artifact{
			ID: "delete-artifact", Version: 1, ThreadID: th.ID, RunID: run.ID,
			Revision: 1, Type: "note", Title: "临时产物", Body: "正文",
			CreatedAt: domid.Now(),
		}); err != nil {
			return err
		}
		return tx.SaveBootstrapReceipt("delete-bootstrap", "digest", th.WorkspaceID, th.ID)
	}); err != nil {
		t.Fatal(err)
	}

	deletion, err := service.PermanentDeleteTasks(t.Context(), []string{root.Task.ID}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if deletion.Count != 2 || !slices.Contains(deletion.Deleted, root.Task.ID) || !slices.Contains(deletion.Deleted, child.Task.ID) {
		t.Fatalf("deletion = %+v", deletion)
	}
	if !slices.Contains(deletion.ThreadIDs, th.ID) {
		t.Fatalf("deleted threads = %v", deletion.ThreadIDs)
	}
	for _, id := range []string{root.Task.ID, child.Task.ID} {
		if _, err := service.Task(t.Context(), id); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("task %s survived: %v", id, err)
		}
	}
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		if _, err := tx.ThreadAny(th.ID); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("thread survived: %v", err)
		}
		if _, err := tx.BudgetAccount(root.Budget.ID); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("budget survived: %v", err)
		}
		if _, err := tx.Artifact("delete-artifact", 1); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("artifact survived: %v", err)
		}
		if _, err := tx.Run(run.ID); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("run survived: %v", err)
		}
		questions, err := tx.Questions(root.Task.ID)
		if err != nil || len(questions) != 0 {
			t.Fatalf("questions survived: %v %v", questions, err)
		}
		inbox, err := tx.Inbox(child.Task.ID)
		if err != nil || len(inbox) != 0 {
			t.Fatalf("inbox survived: %v %v", inbox, err)
		}
		dependencies, err := tx.Dependencies(th.WorkspaceID)
		if err != nil || len(dependencies) != 0 {
			t.Fatalf("dependencies survived: %v %v", dependencies, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestPermanentDeleteTasksRefusesActiveRunAndUnresolvedEffect(t *testing.T) {
	db, service, th := setup(t)
	created := create(t, service, th)
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		return tx.InsertRun(domexec.Run{
			ID: "active-delete-run", WorkspaceID: th.WorkspaceID, ThreadID: th.ID,
			TaskID: created.Task.ID, Status: "running", CreatedAt: domid.Now(),
		}, "active-delete-key", "active-delete-hash")
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.PermanentDeleteTasks(t.Context(), []string{created.Task.ID}, nil); !IsCode(err, "conflict") {
		t.Fatalf("active run deletion error = %v", err)
	}
	if _, err := service.Task(t.Context(), created.Task.ID); err != nil {
		t.Fatalf("task was removed despite active run: %v", err)
	}

	secondThread := domconv.Thread{
		ID: "effect-thread", WorkspaceID: th.WorkspaceID, Title: "副作用任务",
		CoordinatorID: "owner", AgentIDs: []string{"owner"}, Revision: 1, UpdatedAt: domid.Now(),
	}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		return tx.SaveThread(secondThread)
	}); err != nil {
		t.Fatal(err)
	}
	second, err := service.CreateTask(t.Context(), CreateTaskInput{
		WorkspaceID: th.WorkspaceID, ThreadID: secondThread.ID, OwnerMemberID: "owner",
		Goal: "等待副作用核实", AllowedActions: []string{"read"}, SourceMessageID: "effect-source", AcceptedBy: "user",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		return tx.SaveEffect(domtask.EffectRecord{
			ID: "uncertain-delete-effect", TaskID: second.Task.ID,
			IdempotencyKey: "uncertain-delete-key", RequestDigest: "digest",
			Status: "uncertain", CreatedAt: domid.Now(), UpdatedAt: domid.Now(),
		})
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.PermanentDeleteTasks(t.Context(), []string{second.Task.ID}, nil); !IsCode(err, "conflict") {
		t.Fatalf("unresolved effect deletion error = %v", err)
	}
}

func TestPermanentDeleteTasksRefusesValidDependencyFromOutside(t *testing.T) {
	db, service, th := setup(t)
	producer := create(t, service, th)
	secondThread := domconv.Thread{
		ID: "delete-second-thread", WorkspaceID: th.WorkspaceID, Title: "第二个",
		CoordinatorID: "owner", AgentIDs: []string{"owner"}, Revision: 1, UpdatedAt: domid.Now(),
	}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		return tx.SaveThread(secondThread)
	}); err != nil {
		t.Fatal(err)
	}
	consumer, err := service.CreateTask(t.Context(), CreateTaskInput{
		WorkspaceID: th.WorkspaceID, ThreadID: secondThread.ID, OwnerMemberID: "owner",
		Goal: "消费依赖", AllowedActions: []string{"read"}, SourceMessageID: "consumer-source", AcceptedBy: "user",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.AddDependency(t.Context(), domtask.TaskDependency{
		ProducerTaskID: producer.Task.ID, ConsumerTaskID: consumer.Task.ID, Mode: "pinned",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.PermanentDeleteTasks(t.Context(), []string{producer.Task.ID}, nil); !IsCode(err, "conflict") {
		t.Fatalf("dependency deletion error = %v", err)
	}
	if _, err := service.Task(t.Context(), producer.Task.ID); err != nil {
		t.Fatalf("producer was removed despite dependency: %v", err)
	}
	if _, err := service.PermanentDeleteTasks(t.Context(), []string{producer.Task.ID, consumer.Task.ID}, nil); err != nil {
		t.Fatal(err)
	}
}

func TestPermanentDeleteTasksAndThreadRefuseLiveOwnedProcess(t *testing.T) {
	db, service, th := setup(t)
	created := create(t, service, th)
	liveCheck := func(_ context.Context, threadID string) (bool, error) {
		return threadID == th.ID, nil
	}
	if _, err := service.PermanentDeleteTasks(t.Context(), []string{created.Task.ID}, liveCheck); !IsCode(err, "conflict") {
		t.Fatalf("task permanent delete with live owned process = %v, want conflict", err)
	}
	if _, err := service.Task(t.Context(), created.Task.ID); err != nil {
		t.Fatalf("task was deleted despite live owned process: %v", err)
	}

	// Trash a standalone thread and verify PermanentDeleteThread also refuses while alive.
	trashed := domconv.Thread{
		ID: "trashed-live-thread", WorkspaceID: th.WorkspaceID, Title: "回收站活跃进程",
		CoordinatorID: "owner", AgentIDs: []string{"owner"}, Revision: 1,
		DeletedAt: domid.Now(), PurgeAt: domid.Now(), UpdatedAt: domid.Now(),
	}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		return tx.SaveThread(trashed)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.PermanentDeleteThread(t.Context(), trashed.ID, "1", func(_ context.Context, tid string) (bool, error) {
		return tid == trashed.ID, nil
	}); !IsCode(err, "conflict") {
		t.Fatalf("thread permanent delete with live owned process = %v, want conflict", err)
	}
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		_, err := tx.ThreadAny(trashed.ID)
		return err
	}); err != nil {
		t.Fatalf("trashed thread was removed despite live owned process: %v", err)
	}
}

func TestPermanentDeleteTasksAndThreadRefuseExecutionMutationDuringCheck(t *testing.T) {
	db, service, th := setup(t)
	created := create(t, service, th)

	// Simulate a TOCTOU race: after pre-check reads the thread fingerprint and
	// before PermanentDeleteTasks enters its write tx, a new run+attempt settles
	// with untracked process uncertainty on the same thread.
	injectDuringCheck := func(ctx context.Context, threadID string) (bool, error) {
		if threadID == th.ID {
			if err := db.Write(ctx, func(tx *store.Tx) error {
				run := domexec.Run{
					ID: "toctou-run", WorkspaceID: th.WorkspaceID, ThreadID: th.ID,
					TaskID: created.Task.ID, Status: "failed", CreatedAt: domid.Now(), FinishedAt: domid.Now(),
				}
				if err := tx.InsertRun(run, "toctou-run-key", "toctou-run-hash"); err != nil {
					return err
				}
				return tx.SaveAttempt(domexec.Attempt{
					ID: "toctou-attempt", RunID: run.ID, StepID: "toctou-step", Number: 1,
					Status: "failed", Recovery: "process_uncertain", StartedAt: domid.Now(), FinishedAt: domid.Now(),
					Process: &domexec.ProcessRef{PID: 999994, PGID: 999994, Start: "Mon Jan  1 00:00:00 2001", UntrackedUncertain: true},
				})
			}); err != nil {
				return false, err
			}
		}
		return false, nil
	}
	if _, err := service.PermanentDeleteTasks(t.Context(), []string{created.Task.ID}, injectDuringCheck); !IsCode(err, "conflict") {
		t.Fatalf("PermanentDeleteTasks missed execution mutation during TOCTOU window: %v", err)
	}
	if _, err := service.Task(t.Context(), created.Task.ID); err != nil {
		t.Fatalf("task was deleted despite execution mutation during pre-check: %v", err)
	}

	// Same TOCTOU protection for PermanentDeleteThread.
	trashed := domconv.Thread{
		ID: "trashed-toctou-thread", WorkspaceID: th.WorkspaceID, Title: "回收站并发变化",
		CoordinatorID: "owner", AgentIDs: []string{"owner"}, Revision: 1,
		DeletedAt: domid.Now(), PurgeAt: domid.Now(), UpdatedAt: domid.Now(),
	}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		return tx.SaveThread(trashed)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.PermanentDeleteThread(t.Context(), trashed.ID, "1", func(ctx context.Context, tid string) (bool, error) {
		if tid == trashed.ID {
			if err := db.Write(ctx, func(tx *store.Tx) error {
				run := domexec.Run{
					ID: "toctou-thread-run", WorkspaceID: th.WorkspaceID, ThreadID: trashed.ID,
					Status: "failed", CreatedAt: domid.Now(), FinishedAt: domid.Now(),
				}
				if err := tx.InsertRun(run, "toctou-thread-key", "toctou-thread-hash"); err != nil {
					return err
				}
				return tx.SaveAttempt(domexec.Attempt{
					ID: "toctou-thread-attempt", RunID: run.ID, StepID: "s1", Number: 1,
					Status: "uncertain", Recovery: "process_uncertain", StartedAt: domid.Now(),
				})
			}); err != nil {
				return false, err
			}
		}
		return false, nil
	}); !IsCode(err, "conflict") {
		t.Fatalf("PermanentDeleteThread missed execution mutation during TOCTOU window: %v", err)
	}
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		_, err := tx.ThreadAny(trashed.ID)
		return err
	}); err != nil {
		t.Fatalf("trashed thread was deleted despite execution mutation during pre-check: %v", err)
	}
}
