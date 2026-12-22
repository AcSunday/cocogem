package tasksvc

import (
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	dommem "github.com/AcSunday/cocogem/internal/domain/memory"
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"path/filepath"
	"testing"
)

func setup(t *testing.T) (*store.Store, *Service, domconv.Thread) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ws := domws.Workspace{ID: "ws", Name: "项目", Revision: 1, CreatedAt: domid.Now()}
	th := domconv.Thread{ID: "th", WorkspaceID: ws.ID, Title: "任务", CoordinatorID: "owner", AgentIDs: []string{"owner"}, Revision: 1, UpdatedAt: domid.Now()}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(ws); err != nil {
			return err
		}
		return tx.SaveThread(th)
	}); err != nil {
		t.Fatal(err)
	}
	return db, New(db, nil), th
}

func create(t *testing.T, service *Service, th domconv.Thread) TaskView {
	t.Helper()
	view, err := service.CreateTask(t.Context(), CreateTaskInput{
		WorkspaceID: th.WorkspaceID, ThreadID: th.ID, OwnerMemberID: "owner",
		Goal: "实现并验证幂等创建", AllowedActions: []string{"read", "write", "run_test"},
		SourceMessageID: "message-1", AcceptedBy: "user",
	})
	if err != nil {
		t.Fatal(err)
	}
	return view
}

func TestTaskRevisionKeepsHistoryAndRejectsStaleCompletion(t *testing.T) {
	_, service, th := setup(t)
	created := create(t, service, th)
	if created.Budget.Policy != domtask.DefaultBudgetPolicy() {
		t.Fatalf("budget defaults = %+v", created.Budget.Policy)
	}
	revised, err := service.ReviseTask(t.Context(), created.Task.ID, 1, ReviseTaskInput{
		Goal: "实现幂等创建且不得新增 Redis", Scope: []string{"orders"},
		Acceptance: created.Revision.Acceptance, AllowedActions: created.Revision.AllowedActions,
		SourceMessageID: "message-20", AcceptedBy: "user",
	})
	if err != nil {
		t.Fatal(err)
	}
	if revised.Task.CurrentRevision != 2 || revised.Task.EvaluationGeneration != 2 {
		t.Fatalf("revision projection = %+v", revised.Task)
	}
	old, err := service.Task(t.Context(), created.Task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if old.Revision.Digest == created.Revision.Digest {
		t.Fatal("goal digest did not change")
	}
	_, err = service.RecordCompletion(t.Context(), created.Task.ID, RecordCompletionInput{
		EvaluationGeneration: 1, InputSnapshotDigest: created.Revision.Digest,
		Results:       []domtask.CriterionResult{{CriterionID: "outcome", Result: "passed"}},
		JudgeMemberID: "reviewer", EvidenceProducer: "host_observed",
	})
	if !IsCode(err, "evidence_stale") {
		t.Fatalf("stale completion error = %v", err)
	}
}

func TestTaskBoardSpansWorkspaces(t *testing.T) {
	db, service, th := setup(t)
	create(t, service, th)
	secondWS := domws.Workspace{ID: "ws-two", Name: "第二个项目", Revision: 1, CreatedAt: domid.Now()}
	secondThread := domconv.Thread{ID: "th-two", WorkspaceID: secondWS.ID, Title: "另一任务", CoordinatorID: "owner", AgentIDs: []string{"owner"}, Revision: 1, UpdatedAt: domid.Now()}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(secondWS); err != nil {
			return err
		}
		return tx.SaveThread(secondThread)
	}); err != nil {
		t.Fatal(err)
	}
	create(t, service, secondThread)
	board, err := service.TaskBoard(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(board.Tasks) != 2 || board.Workspaces["ws"] != "项目" || board.Workspaces["ws-two"] != "第二个项目" {
		t.Fatalf("global task board = %+v", board)
	}
}

func TestCompletionIsSeparateFromRunDelivery(t *testing.T) {
	_, service, th := setup(t)
	created := create(t, service, th)
	if created.Task.Status == "completed" {
		t.Fatal("task was completed by creation")
	}
	record, err := service.RecordHostCompletion(t.Context(), created.Task.ID, RecordCompletionInput{
		EvaluationGeneration: 1, InputSnapshotDigest: created.Revision.Digest,
		SubjectDigest: "tree-v1", CandidateRefs: []string{"candidate@1"},
		Results:       []domtask.CriterionResult{{CriterionID: "outcome", Result: "passed", Evidence: []string{"test@1"}}},
		JudgeMemberID: "reviewer", EvidenceProducer: "host_observed",
	})
	if err != nil {
		t.Fatal(err)
	}
	if record.Validity != "current" {
		t.Fatalf("record validity = %q", record.Validity)
	}
	view, err := service.Task(t.Context(), created.Task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if view.Task.Status != "completed" || view.Task.EvaluationStatus != "current" {
		t.Fatalf("completion projection = %+v", view.Task)
	}
}

func TestBudgetSharedAcrossRevisionAndModeChanges(t *testing.T) {
	_, service, th := setup(t)
	created := create(t, service, th)
	account, err := service.ReserveRun(t.Context(), created.Task.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	if account.ReservedRuns != 1 || account.RemainingContinuations() != domtask.DefaultBudgetPolicy().AutoContinuations-1 {
		t.Fatalf("reservation = %+v", account)
	}
	if _, err := setGlobalMode(t, service, domperm.ExecutionFullAccess); err != nil {
		t.Fatal(err)
	}
	lower := account.Policy
	lower.AutoContinuations = 1
	adjusted, err := service.AdjustBudget(t.Context(), created.Task.ID, account.Revision, lower)
	if err != nil {
		t.Fatal(err)
	}
	if adjusted.ReservedRuns != 1 || adjusted.RemainingContinuations() != 0 {
		t.Fatalf("budget adjustment erased reservation: %+v", adjusted)
	}
	_, err = service.ReserveRun(t.Context(), created.Task.ID, true)
	if !IsCode(err, "budget_exhausted") {
		t.Fatalf("exhaustion error = %v", err)
	}
	view, err := service.Task(t.Context(), created.Task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if view.Task.Status != "waiting" || view.Task.WaitingReason != "budget" {
		t.Fatalf("waiting projection = %+v", view.Task)
	}
}

func TestTaskActionsOnlyControlOwnedTree(t *testing.T) {
	db, service, th := setup(t)
	root := create(t, service, th)
	otherThread := domconv.Thread{ID: "other", WorkspaceID: th.WorkspaceID, Title: "独立", Revision: 1, UpdatedAt: domid.Now()}
	if err := db.Write(t.Context(), func(tx *store.Tx) error { return tx.SaveThread(otherThread) }); err != nil {
		t.Fatal(err)
	}
	independent := create(t, service, otherThread)
	if _, err := service.TaskAction(t.Context(), root.Task.ID, "cancel", "cancel-1"); err != nil {
		t.Fatal(err)
	}
	other, err := service.Task(t.Context(), independent.Task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if other.Task.Status != "ready" {
		t.Fatalf("independent task was canceled: %+v", other.Task)
	}
	_, err = service.ReserveRun(t.Context(), root.Task.ID, true)
	if !IsCode(err, "authority_revoked") {
		t.Fatalf("canceled root admitted work: %v", err)
	}
}

func TestTaskActionReceiptAndChildControlBoundary(t *testing.T) {
	db, service, th := setup(t)
	root := create(t, service, th)
	childThread := domconv.Thread{ID: "child-thread", WorkspaceID: th.WorkspaceID, Internal: true, Revision: 1, UpdatedAt: domid.Now()}
	if err := db.Write(t.Context(), func(tx *store.Tx) error { return tx.SaveThread(childThread) }); err != nil {
		t.Fatal(err)
	}
	child, err := service.CreateTask(t.Context(), CreateTaskInput{
		WorkspaceID: th.WorkspaceID, ParentID: root.Task.ID, ThreadID: childThread.ID,
		OwnerMemberID: "coder", Goal: "实现子任务", SourceMessageID: "delegation-1", AcceptedBy: "owner",
	})
	if err != nil {
		t.Fatal(err)
	}
	paused, err := service.TaskAction(t.Context(), child.Task.ID, "pause", "pause-child")
	if err != nil {
		t.Fatal(err)
	}
	replayed, err := service.TaskAction(t.Context(), child.Task.ID, "pause", "pause-child")
	if err != nil || replayed.RootControlEpoch != paused.RootControlEpoch {
		t.Fatalf("action replay advanced epoch: first=%+v replay=%+v err=%v", paused, replayed, err)
	}
	if _, err := service.TaskAction(t.Context(), child.Task.ID, "cancel", "pause-child"); !IsCode(err, "conflict") {
		t.Fatalf("reused action key error = %v", err)
	}
	parent, err := service.Task(t.Context(), root.Task.ID)
	if err != nil || parent.Task.Status != "ready" {
		t.Fatalf("child pause changed its parent: %+v err=%v", parent.Task, err)
	}
	if canceled, err := service.TaskAction(t.Context(), root.Task.ID, "cancel", "cancel-root"); err != nil || canceled.Status != "canceled" {
		t.Fatalf("root cancellation = %+v, %v", canceled, err)
	}
	descendant, err := service.Task(t.Context(), child.Task.ID)
	if err != nil || descendant.Task.Status != "canceled" {
		t.Fatalf("owned descendant was not canceled: %+v, %v", descendant.Task, err)
	}
}

func TestTaskViewExposesLatestRunFailureForTheTaskBoard(t *testing.T) {
	db, service, th := setup(t)
	created := create(t, service, th)
	run := domexec.Run{
		ID: "run", WorkspaceID: th.WorkspaceID, ThreadID: th.ID, TaskID: created.Task.ID,
		Status: "failed", FailureKind: "network", Error: "the CLI could not reach its endpoint",
		CreatedAt: domid.Now(), StartedAt: domid.Now(), FinishedAt: domid.Now(),
	}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		return tx.InsertRun(run, "task-run", "hash")
	}); err != nil {
		t.Fatal(err)
	}
	view, err := service.Task(t.Context(), created.Task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if view.LastRunID != run.ID || view.LastRunStatus != "failed" ||
		view.LastRunFailureKind != "network" || view.LastRunError != run.Error ||
		view.LastRunStartedAt != run.StartedAt || view.LastRunFinishedAt != run.FinishedAt {
		t.Fatalf("latest run projection = %+v", view)
	}
}

// TestCompletedTaskReactivatedByANewAdvancingMessage is the A23 regression: a
// follow-up on an accepted task advances a new revision instead of returning a
// conflict, and the previous acceptance record stays historical.
func TestCompletedTaskReactivatedByANewAdvancingMessage(t *testing.T) {
	db, service, th := setup(t)
	created := create(t, service, th)
	// Accept the first objective.
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		task := created.Task
		revision := created.Revision
		record := domtask.CompletionRecord{
			ID: "seed", TaskID: task.ID, TaskRevision: task.CurrentRevision,
			EvaluationGeneration: task.EvaluationGeneration,
			InputSnapshotDigest:  revision.Digest, SubjectDigest: "seed-subject",
			CandidateRefs: []string{"message:seed"}, Results: []domtask.CriterionResult{},
			JudgeMemberID: "owner", EvidenceProducer: "user", Validity: "current", CreatedAt: domid.Now(),
		}
		if err := tx.InsertCompletion(record); err != nil {
			return err
		}
		task.Status = "completed"
		task.EvaluationStatus = "current"
		task.UpdatedAt = domid.Now()
		return tx.SaveTask(task, task.CurrentRevision)
	}); err != nil {
		t.Fatal(err)
	}
	// The conversation now belongs to the accepted task.
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		var err error
		th, err = tx.Thread(th.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var view TaskView
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		var err error
		view, err = service.EnsureThreadTask(tx, th, domexec.RunInput{Message: "继续推进下一个目标"}, "followup-message", "followup-run")
		return err
	}); err != nil {
		t.Fatalf("follow-up on a completed task was rejected: %v", err)
	}
	if view.Task.Status != "ready" || view.Task.CurrentRevision != created.Task.CurrentRevision+1 {
		t.Fatalf("reactivation = %+v", view.Task)
	}
	if view.Task.EvaluationGeneration <= created.Task.EvaluationGeneration {
		t.Fatal("reactivation did not advance the evaluation generation")
	}
	// The earlier acceptance record stays readable as history.
	if len(view.Completions) == 0 || view.Completions[0].TaskRevision != created.Task.CurrentRevision {
		t.Fatalf("historical acceptance was lost: %+v", view.Completions)
	}
}

// TestTaskBoardUsesABoundedNumberOfQueries is the A22 regression: the global
// board, workspace task list and project overview all issue a constant number
// of SQL queries regardless of task count.
func TestTaskBoardUsesABoundedNumberOfQueries(t *testing.T) {
	db, service, th := setup(t)
	addTask := func() {
		parent := domid.NewID()
		if err := db.Write(t.Context(), func(tx *store.Tx) error {
			task := domtask.Task{ID: parent, WorkspaceID: th.WorkspaceID, ThreadID: th.ID, RootTaskID: parent, BudgetAccountID: domid.NewID(), CurrentRevision: 1, Status: "ready", CreatedAt: domid.Now(), UpdatedAt: domid.Now()}
			if err := tx.InsertTask(task); err != nil {
				return err
			}
			if err := tx.InsertBudgetAccount(domtask.BudgetAccount{ID: task.BudgetAccountID, RootTaskID: task.ID, Revision: 1, Policy: domtask.DefaultBudgetPolicy(), UpdatedAt: domid.Now()}); err != nil {
				return err
			}
			return tx.InsertTaskRevision(domtask.TaskRevision{TaskID: task.ID, Revision: 1, Goal: "goal", Digest: domid.NewID(), CreatedAt: domid.Now()})
		}); err != nil {
			t.Fatal(err)
		}
	}
	addTask()
	addTask()
	beforeSmall := db.QueryCount()
	smallBoard, err := service.TaskBoard(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	smallQueries := db.QueryCount() - beforeSmall

	for range 10 {
		addTask()
	}
	beforeLarge := db.QueryCount()
	largeBoard, err := service.TaskBoard(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	largeQueries := db.QueryCount() - beforeLarge
	if len(smallBoard.Tasks) < 2 || len(largeBoard.Tasks) < 12 {
		t.Fatalf("board returned %d / %d tasks", len(smallBoard.Tasks), len(largeBoard.Tasks))
	}
	if smallQueries == 0 || largeQueries != smallQueries {
		t.Fatalf("TaskBoard query count scaled with task count: small=%d large=%d", smallQueries, largeQueries)
	}

	beforeOverview := db.QueryCount()
	if _, err := service.ProjectOverview(t.Context(), th.WorkspaceID); err != nil {
		t.Fatal(err)
	}
	overviewQueries := db.QueryCount() - beforeOverview
	if overviewQueries > 15 {
		t.Fatalf("ProjectOverview executed %d queries for 12 tasks (expected bounded <= 15)", overviewQueries)
	}
}

func TestBindRunTaskReactivatesCompletedTask(t *testing.T) {
	db, service, th := setup(t)
	created := create(t, service, th)
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		task := created.Task
		task.Status = "completed"
		task.EvaluationStatus = "current"
		return tx.SaveTask(task, task.CurrentRevision)
	}); err != nil {
		t.Fatal(err)
	}
	var updated TaskView
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		currentThread, err := tx.Thread(th.ID)
		if err != nil {
			return err
		}
		updated, err = service.BindRunTask(tx, currentThread, domexec.RunInput{Message: "请追加一个接口测试"}, "msg-followup", "run-followup")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if updated.Task.Status != "ready" {
		t.Fatalf("completed task was not reactivated: status=%q", updated.Task.Status)
	}
	if updated.Task.CurrentRevision != created.Task.CurrentRevision+1 {
		t.Fatalf("completed task did not advance revision: got %d want %d", updated.Task.CurrentRevision, created.Task.CurrentRevision+1)
	}
	if updated.Task.EvaluationGeneration != created.Task.EvaluationGeneration+1 {
		t.Fatalf("completed task did not advance evaluation generation: got %d want %d", updated.Task.EvaluationGeneration, created.Task.EvaluationGeneration+1)
	}
}

// TestTaskBoardProjectsAttentionAndCandidatesWithoutPerTaskQueries covers the
// board's new batch projection: pending authorizations, open questions, active
// and attention-bearing children, plus one unapplied candidate summary.
func TestTaskBoardProjectsAttentionAndCandidatesWithoutPerTaskQueries(t *testing.T) {
	db, service, th := setup(t)
	root := create(t, service, th)
	childThread := domconv.Thread{ID: "child-thread", WorkspaceID: th.WorkspaceID, Title: "child", CoordinatorID: "owner", AgentIDs: []string{"owner"}, Revision: 1, UpdatedAt: domid.Now()}
	if err := db.Write(t.Context(), func(tx *store.Tx) error { return tx.SaveThread(childThread) }); err != nil {
		t.Fatal(err)
	}
	child, err := service.CreateTask(t.Context(), CreateTaskInput{
		WorkspaceID: th.WorkspaceID, ParentID: root.Task.ID, ThreadID: childThread.ID,
		OwnerMemberID: "owner", Goal: "child goal", AllowedActions: []string{"read"},
		SourceMessageID: "child-source", AcceptedBy: "user",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.AskQuestion(t.Context(), child.Task.ID, "task", "选择交付格式", []string{"摘要"}, "摘要"); err != nil {
		t.Fatal(err)
	}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		run := domexec.Run{ID: "pending-run", WorkspaceID: th.WorkspaceID, ThreadID: childThread.ID, TaskID: child.Task.ID, TaskRevision: child.Task.CurrentRevision, Status: "running", CreatedAt: domid.Now()}
		if err := tx.InsertRun(run, "pending-key", "pending-hash"); err != nil {
			return err
		}
		return tx.SavePermissionRequest(domperm.ToolPermissionRequest{
			ID: "pending-request", ThreadID: childThread.ID, WorkspaceID: th.WorkspaceID, RunID: run.ID,
			StepID: "step", AttemptID: "attempt", MemberID: "owner", ToolCallID: "call",
			Origin: domperm.OriginHost, Action: "write", ToolName: "write_file",
			NormalizedResourceScope: "/tmp/outside", ArgumentsDigest: "digest",
			PermissionEpoch: 1, Status: domperm.PermissionPending, Revision: 1, CreatedAt: domid.Now(),
		})
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		return tx.SaveExecution(domexec.WorkspaceExecution{
			ID: "candidate", WorkspaceID: th.WorkspaceID, ThreadID: childThread.ID, TaskID: child.Task.ID,
			Kind: "git_worktree", Path: "/tmp/candidate", CanonicalRoot: "/tmp/project",
			Status: "completed", LeaseOwner: "owner", LeaseEpoch: 1, CreatedAt: domid.Now(), UpdatedAt: domid.Now(),
		})
	}); err != nil {
		t.Fatal(err)
	}
	board, err := service.TaskBoard(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, view := range board.Tasks {
		switch view.Task.ID {
		case root.Task.ID:
			if view.ActiveChildren != 1 || view.AttentionChildren != 1 {
				t.Fatalf("root child projection = %+v", view)
			}
		case child.Task.ID:
			if view.OpenQuestions != 1 || view.PendingPermissions != 1 {
				t.Fatalf("child attention projection = %+v", view)
			}
			if view.CandidateVerification == nil || view.CandidateVerification.ExecutionID != "candidate" {
				t.Fatalf("candidate projection = %+v", view.CandidateVerification)
			}
		}
	}
	singleRoot, err := service.Task(t.Context(), root.Task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if singleRoot.ActiveChildren != 1 || singleRoot.AttentionChildren != 1 {
		t.Fatalf("single root Task() projection diverged from TaskBoard: %+v", singleRoot)
	}
	singleChild, err := service.Task(t.Context(), child.Task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if singleChild.OpenQuestions != 1 || singleChild.PendingPermissions != 1 || singleChild.CandidateVerification == nil || singleChild.CandidateVerification.ExecutionID != "candidate" {
		t.Fatalf("single child Task() projection diverged from TaskBoard: %+v", singleChild)
	}
}

// TestTaskBoardMemberProfilesCarryThreeFields verifies that batchWorkspaceMetadata
// populates both the legacy Members map and the richer MemberProfiles map, and
// that every profile entry carries the three display fields (DisplayName, Avatar,
// Executor). An agent registered via SaveAgent with all fields set must appear in
// member_profiles with those exact values.
func TestTaskBoardMemberProfilesCarryThreeFields(t *testing.T) {
	db, service, th := setup(t)
	// Register an agent with all display fields in a second workspace so the
	// board spans at least one workspace member.
	agent := domws.Agent{
		ID:          "agent-with-profile",
		Handle:      "agent-with-profile",
		DisplayName: "橘猫",
		Avatar:      "cat:orange",
		Executor:    "agy",
		Model:       "default",
		Revision:    1,
	}
	ws2 := domws.Workspace{ID: "ws-two", Name: "第二个项目", Revision: 1, CreatedAt: domid.Now()}
	th2 := domconv.Thread{ID: "th-two", WorkspaceID: ws2.ID, Title: "任务二", CoordinatorID: agent.ID, AgentIDs: []string{agent.ID}, Revision: 1, UpdatedAt: domid.Now()}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveAgent(agent); err != nil {
			return err
		}
		if err := tx.SaveWorkspace(ws2); err != nil {
			return err
		}
		return tx.SaveThread(th2)
	}); err != nil {
		t.Fatal(err)
	}
	create(t, service, th)
	create(t, service, th2)

	board, err := service.TaskBoard(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	// Legacy Members map must still carry a name entry for the agent.
	if name, ok := board.Members[agent.ID]; !ok || name != agent.DisplayName {
		t.Fatalf("Members[%q] = %q, want %q (ok=%v)", agent.ID, name, agent.DisplayName, ok)
	}

	// MemberProfiles must carry all three display fields.
	prof, ok := board.MemberProfiles[agent.ID]
	if !ok {
		t.Fatalf("MemberProfiles missing entry for %q; got %v", agent.ID, board.MemberProfiles)
	}
	if prof.DisplayName != agent.DisplayName {
		t.Errorf("MemberProfiles[%q].DisplayName = %q, want %q", agent.ID, prof.DisplayName, agent.DisplayName)
	}
	if prof.Avatar != agent.Avatar {
		t.Errorf("MemberProfiles[%q].Avatar = %q, want %q", agent.ID, prof.Avatar, agent.Avatar)
	}
	if prof.Executor != agent.Executor {
		t.Errorf("MemberProfiles[%q].Executor = %q, want %q", agent.ID, prof.Executor, agent.Executor)
	}
}

func TestHumanRejectionReflectionSummaryFallsBackToGoal(t *testing.T) {
	db, service, th := setup(t)
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		return tx.SetWorkspaceLearningSettings(th.WorkspaceID, dommem.LearningSettings{
			MemoryEnabled: true, ReflectionEnabled: true, ReflectionDailyBudget: 5,
		})
	}); err != nil {
		t.Fatal(err)
	}
	view := create(t, service, th)
	if view.Task.Title != "" {
		t.Fatalf("expected empty task title, got %q", view.Task.Title)
	}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.InsertRun(domexec.Run{
			ID: "run-refl", ThreadID: th.ID, WorkspaceID: th.WorkspaceID, TaskID: view.Task.ID,
			TaskRevision: view.Task.CurrentRevision, EvaluationGeneration: view.Task.EvaluationGeneration,
			Status: "succeeded", CreatedAt: domid.Now(),
			Delivery: &domconv.Delivery{MessageIDs: []string{"msg-1"}},
		}, "refl-test-key", "refl-test-hash"); err != nil {
			return err
		}
		return tx.SaveMessage(domconv.Message{
			ID: "msg-1", ThreadID: th.ID, RunID: "run-refl", AgentID: "owner",
			Role: "assistant", Content: "done", Status: "completed", CreatedAt: domid.Now(),
		})
	}); err != nil {
		t.Fatal(err)
	}
	critID := view.Revision.Acceptance[0].CriterionID
	if _, err := service.RecordCompletion(t.Context(), view.Task.ID, RecordCompletionInput{
		EvaluationGeneration: view.Task.EvaluationGeneration,
		InputSnapshotDigest:  view.Revision.Digest,
		CandidateRefs:        []string{"message:msg-1"},
		JudgeMemberID:        "user",
		EvidenceProducer:     "human_confirmed",
		Results: []domtask.CriterionResult{
			{CriterionID: critID, Result: "failed", Evidence: []string{"message:msg-1"}, Limitations: []string{"缺少边界检查"}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	var jobs []dommem.ReflectionJob
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		var err error
		jobs, err = tx.ListReflectionJobs(th.WorkspaceID, 10)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 1 {
		t.Fatalf("got %d reflection jobs, want 1", len(jobs))
	}
	want := "任务验收未通过：" + view.Revision.Goal
	if jobs[0].Payload.Summary != want {
		t.Fatalf("summary = %q, want %q", jobs[0].Payload.Summary, want)
	}
}
