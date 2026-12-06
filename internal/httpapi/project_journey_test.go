package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	appengine "github.com/AcSunday/cocogem/internal/app/engine"
	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"

	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/testutil"
)

type projectJourneyModel struct {
	blockGoal      string
	started        chan struct{}
	release        chan struct{}
	once           sync.Once
	questionGoal   string
	questionAnswer string

	mu      sync.Mutex
	systems []string
}

func (m *projectJourneyModel) Complete(ctx context.Context, request contract.Request, emit func(string) error) (contract.Response, error) {
	inputText := request.System
	for _, message := range request.Messages {
		for _, block := range message.Content {
			if block.Type == "text" {
				inputText += "\n" + block.Text
			}
		}
	}
	m.mu.Lock()
	m.systems = append(m.systems, inputText)
	m.mu.Unlock()
	if m.blockGoal != "" && strings.Contains(inputText, m.blockGoal) {
		m.once.Do(func() { close(m.started) })
		select {
		case <-m.release:
		case <-ctx.Done():
			return contract.Response{}, ctx.Err()
		}
	}
	used := map[string]bool{}
	for _, message := range request.Messages {
		for _, block := range message.Content {
			if block.Type == "tool_use" {
				used[block.Name] = true
			}
		}
	}
	tool := func(name string, input any) (contract.Response, error) {
		raw, _ := json.Marshal(input)
		return contract.Response{StopReason: "tool_use", Blocks: []contract.Block{{Type: "tool_use", ID: "journey-" + name, Name: name, Input: raw}}}, nil
	}
	if m.questionGoal != "" && strings.Contains(inputText, m.questionGoal) && !strings.Contains(inputText, m.questionAnswer) {
		if !used["ask_question"] {
			return tool("ask_question", map[string]any{
				"blocking_scope": "task", "body": "请选择交付格式", "options": []string{"摘要", "完整报告"}, "recommended": "摘要",
			})
		}
		if err := emit("等待用户回答问题"); err != nil {
			return contract.Response{}, err
		}
		return contract.Response{StopReason: "end_turn", Blocks: []contract.Block{{Type: "text", Text: "等待用户回答问题"}}}, nil
	}
	for _, definition := range request.Tools {
		if definition.Name == "fetch_url" && !used["fetch_url"] {
			return tool("fetch_url", map[string]any{"url": testutil.Sources[0]})
		}
	}
	for _, definition := range request.Tools {
		if definition.Name == "publish_artifact" && !used["publish_artifact"] {
			return tool("publish_artifact", map[string]any{
				"type": "note", "title": "HTTP 验收产物", "body": "通过真实调度和宿主工具发布的成果。",
				"findings": []any{}, "source_ids": []string{}, "limitations": []string{"确定性模型，仅验证平台链路。"},
			})
		}
	}
	if err := emit("本轮执行已完成"); err != nil {
		return contract.Response{}, err
	}
	return contract.Response{StopReason: "end_turn", Blocks: []contract.Block{{Type: "text", Text: "本轮执行已完成"}}}, nil
}

func startProjectJourney(t *testing.T) (*deliveryAPI, *store.Store, *appengine.Engine) {
	t.Helper()
	root := t.TempDir()
	db, err := store.Open(filepath.Join(root, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	engine := &appengine.Engine{Store: db, AllowedModels: []string{"default"}, Runners: map[string]contract.Runner{"": testutil.Loop{Model: &projectJourneyModel{}}}, Web: testutil.Web{}}
	ctx, cancel := context.WithCancel(context.Background())
	if err := engine.Start(ctx); err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); engine.Wait() })
	return newDeliveryAPI(t, root, db, engine), db, engine
}

func createProjectJourneyThread(t *testing.T, api *deliveryAPI, workspaceID, title string) domconv.Thread {
	t.Helper()
	var members Page[domws.Agent]
	api.call("GET", "/api/v1/workspaces/"+workspaceID+"/agents", nil, nil, 200, &members)
	if len(members.Items) == 0 {
		t.Fatal("project journey has no member")
	}
	var thread domconv.Thread
	api.call("POST", "/api/v1/workspaces/"+workspaceID+"/threads", domconv.Thread{
		Title: title, AgentIDs: []string{members.Items[0].ID}, CoordinatorID: members.Items[0].ID}, nil, 200, &thread)
	// These journeys exercise durable control, not automatic intent detection.
	var task tasksvc.TaskView
	api.call("POST", "/api/v1/workspaces/"+workspaceID+"/tasks", tasksvc.CreateTaskInput{ThreadID: thread.ID, OwnerMemberID: thread.CoordinatorID, Goal: title}, nil, 200, &task)
	thread.TaskID = task.Task.ID
	return thread
}

func submitProjectJourneyRun(t *testing.T, api *deliveryAPI, thread domconv.Thread, goal, key string) domexec.Run {
	t.Helper()
	input := domexec.RunInput{Message: goal, Targets: thread.AgentIDs, ResearchScope: "given_sources", SourceURLs: testutil.Sources}
	var run domexec.Run
	api.call("POST", "/api/v1/threads/"+thread.ID+"/runs", input, map[string]string{"Idempotency-Key": key + "-project-journey"}, 202, &run)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var view RunView
		api.call("GET", "/api/v1/runs/"+run.ID, nil, nil, 200, &view)
		if view.Run.Status == "succeeded" {
			return view.Run
		}
		if domexec.Terminal(view.Run.Status) {
			t.Fatalf("journey run settled as %s: %s", view.Run.Status, view.Run.Error)
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("journey run did not finish: %s", run.ID)
	return domexec.Run{}
}

// adjustBudget applies one policy change against the current budget revision.
// A yielded run settles its account concurrently with the PATCH, so a 409 is the
// designed optimistic-concurrency answer and the caller simply reloads and
// retries with the revision it just read.
func adjustBudget(t *testing.T, api *deliveryAPI, threadID, taskID string, policy domtask.BudgetPolicy) {
	t.Helper()
	for attempt := 0; attempt < 20; attempt++ {
		current := projectJourneyTask(t, api, threadID)
		raw, status := api.callStatus("PATCH", "/api/v1/tasks/"+taskID+"/budget",
			TaskBudgetInput{Policy: policy}, map[string]string{"If-Match": fmt.Sprint(current.Budget.Revision)})
		switch status {
		case 200:
			return
		case 409:
			time.Sleep(10 * time.Millisecond)
		default:
			t.Fatalf("budget patch: status=%d body=%s", status, raw)
		}
	}
	t.Fatal("budget patch kept conflicting with a settling account")
}

func projectJourneyTask(t *testing.T, api *deliveryAPI, threadID string) tasksvc.TaskView {
	t.Helper()
	var thread ThreadView
	api.call("GET", "/api/v1/threads/"+threadID, nil, nil, 200, &thread)
	if thread.Thread.TaskID == "" {
		t.Fatal("run did not uplift the thread to a durable task")
	}
	var view tasksvc.TaskView
	api.call("GET", "/api/v1/tasks/"+thread.Thread.TaskID, nil, nil, 200, &view)
	return view
}

func projectJourneyArtifacts(t *testing.T, api *deliveryAPI, threadID string) ([]domconv.Artifact, []domconv.Source) {
	t.Helper()
	var artifacts Page[domconv.Artifact]
	api.call("GET", "/api/v1/threads/"+threadID+"/artifacts", nil, nil, 200, &artifacts)
	var thread ThreadView
	api.call("GET", "/api/v1/threads/"+threadID, nil, nil, 200, &thread)
	if len(artifacts.Items) == 0 || len(thread.Sources) == 0 {
		t.Fatalf("run produced no exact artifact/source: artifacts=%d sources=%d", len(artifacts.Items), len(thread.Sources))
	}
	return artifacts.Items, thread.Sources
}

func TestProjectSteeringAndCompletionHTTPJourney(t *testing.T) {
	api, db, _ := startProjectJourney(t)
	var workspace domws.Workspace
	api.call("POST", "/api/v1/workspaces", WorkspaceInput{Name: "项目操作验收"}, nil, 200, &workspace)
	firstThread := createProjectJourneyThread(t, api, workspace.ID, " Steering 与验收 ")
	otherThread := createProjectJourneyThread(t, api, workspace.ID, "跨任务证据")
	submitProjectJourneyRun(t, api, firstThread, "保存当前目标", "journey-initial")
	submitProjectJourneyRun(t, api, otherThread, "另一任务的成果", "journey-other")
	created := projectJourneyTask(t, api, firstThread.ID)
	other := projectJourneyTask(t, api, otherThread.ID)

	var steering domtask.InboxItem
	api.call("POST", "/api/v1/tasks/"+created.Task.ID+"/inbox", tasksvc.SubmitInboxInput{
		SourceMessageID: "steering-source", ExpectedRevision: 1, Body: "新增约束：只应用一次",
		ApplicationPolicy: "next_boundary", IdempotencyKey: "steering-once",
	}, nil, 200, &steering)
	submitProjectJourneyRun(t, api, firstThread, "修订后的执行任务", "journey-steered")
	steered := projectJourneyTask(t, api, firstThread.ID)
	if steered.Task.CurrentRevision != 2 || strings.Count(steered.Revision.Goal, "新增约束：只应用一次") != 1 {
		t.Fatalf("steering was not applied exactly once: %+v", steered)
	}
	readInbox := func() []domtask.InboxItem {
		t.Helper()
		var items []domtask.InboxItem
		if err := db.Read(t.Context(), func(tx *store.Tx) error {
			var err error
			items, err = tx.Inbox(created.Task.ID)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return items
	}
	inboxItems := readInbox()
	if len(inboxItems) != 1 || inboxItems[0].Status != "applied" || inboxItems[0].AppliedRevision != 2 {
		t.Fatalf("steering receipt = %+v", inboxItems)
	}

	api.call("POST", "/api/v1/tasks/"+created.Task.ID+"/inbox", tasksvc.SubmitInboxInput{
		SourceMessageID: "follow-source", ExpectedRevision: 2, Body: "独立后续任务",
		ApplicationPolicy: "follow_up", IdempotencyKey: "follow-independent",
	}, nil, 200, &steering)
	submitProjectJourneyRun(t, api, firstThread, "当前任务的新边界", "journey-follow-boundary")
	inboxItems = readInbox()
	if len(inboxItems) != 2 || inboxItems[1].FollowUpTaskID == "" || inboxItems[1].FollowUpTaskID == created.Task.ID {
		t.Fatalf("follow-up receipt = %+v", inboxItems)
	}
	var follow tasksvc.TaskView
	api.call("GET", "/api/v1/tasks/"+inboxItems[1].FollowUpTaskID, nil, nil, 200, &follow)
	if follow.Task.RootTaskID != follow.Task.ID || follow.Budget.ID == created.Budget.ID || follow.Revision.Goal != "独立后续任务" {
		t.Fatalf("follow-up is not independent: %+v", follow)
	}

	artifacts, sources := projectJourneyArtifacts(t, api, firstThread.ID)
	otherArtifacts, _ := projectJourneyArtifacts(t, api, otherThread.ID)
	current := projectJourneyTask(t, api, firstThread.ID)
	candidate := "artifact:" + artifacts[len(artifacts)-1].ID + "@v1"
	foreign := "artifact:" + otherArtifacts[0].ID + "@v1"
	completion := tasksvc.RecordCompletionInput{
		EvaluationGeneration: current.Task.EvaluationGeneration, InputSnapshotDigest: current.Revision.Digest,
		CandidateRefs: []string{foreign}, Results: []domtask.CriterionResult{{CriterionID: "outcome", Result: "passed", Evidence: []string{"source:" + sources[0].ID}}},
		JudgeMemberID: "user", EvidenceProducer: "human_confirmed",
	}
	api.call("POST", "/api/v1/tasks/"+created.Task.ID+"/completions", completion, nil, 400, nil)
	completion.CandidateRefs = []string{candidate}
	completion.SubjectDigest = "browser-forged-digest"
	completion.EvidenceProducer = "host_observed"
	api.call("POST", "/api/v1/tasks/"+created.Task.ID+"/completions", completion, nil, 400, nil)
	// New human acceptance no longer accepts a captured source as evidence; the
	// shared source infrastructure keeps working, but old source-bearing records
	// are the only place a source reference remains readable.
	completion.EvidenceProducer = "human_confirmed"
	api.call("POST", "/api/v1/tasks/"+created.Task.ID+"/completions", completion, nil, 400, nil)
	completion.Results[0].Evidence = []string{candidate}
	var record domtask.CompletionRecord
	api.call("POST", "/api/v1/tasks/"+created.Task.ID+"/completions", completion, nil, 200, &record)
	if record.SubjectDigest == "browser-forged-digest" || record.SubjectDigest == "" {
		t.Fatalf("completion accepted a browser subject digest: %+v", record)
	}
	completed := projectJourneyTask(t, api, firstThread.ID)
	if completed.Task.Status != "completed" || other.Task.ID == completed.Task.ID {
		t.Fatalf("exact human completion did not complete only its own task: %+v", completed.Task)
	}
}

func TestProjectBudgetPauseAndResumeHTTPJourney(t *testing.T) {
	api, db, engine := startProjectJourney(t)
	service := tasksvc.New(db, nil)
	var workspace domws.Workspace
	api.call("POST", "/api/v1/workspaces", WorkspaceInput{Name: "预算与暂停验收"}, nil, 200, &workspace)
	thread := createProjectJourneyThread(t, api, workspace.ID, "共享预算")
	submitProjectJourneyRun(t, api, thread, "建立根预算账户", "budget-initial")
	root := projectJourneyTask(t, api, thread.ID)
	adjustDecimal := func(policy domtask.BudgetPolicy) {
		t.Helper()
		adjustBudget(t, api, thread.ID, root.Task.ID, policy)
	}
	policy := root.Budget.Policy
	policy.AutoContinuations, policy.ParallelBranches, policy.WriterBranches = 2, 1, 1
	adjustDecimal(policy)

	journey := engine.Runners[""].(testutil.Loop).Model.(*projectJourneyModel)
	journey.blockGoal = "阻塞第一项预算执行"
	journey.started, journey.release = make(chan struct{}), make(chan struct{})
	delegate := func(goal, requestID string) tasksvc.DelegationView {
		t.Helper()
		out, err := service.DelegateTaskFromUser(t.Context(), tasksvc.DelegateTaskInput{
			ParentTaskID: root.Task.ID, OwnerMemberID: thread.AgentIDs[0], Goal: goal, RequestID: requestID,
		})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	first := delegate("阻塞第一项预算执行", "budget-first-delegation")
	select {
	case <-journey.started:
	case <-time.After(3 * time.Second):
		t.Fatal("first delegated run did not start")
	}
	second := delegate("等待预算的第二项", "budget-second-delegation")
	policy.AutoContinuations = 1
	adjustDecimal(policy)
	var secondView tasksvc.TaskView
	api.call("GET", "/api/v1/tasks/"+second.Task.Task.ID, nil, nil, 200, &secondView)
	if secondView.Task.Status != "waiting" || secondView.Task.WaitingReason != "budget" || second.Run.Status != "queued" {
		t.Fatalf("lowered budget did not preserve a waiting queued run: task=%+v run=%+v", secondView.Task, second.Run)
	}
	policy.AutoContinuations = 2
	adjustDecimal(policy)
	api.call("GET", "/api/v1/tasks/"+second.Task.Task.ID, nil, nil, 200, &secondView)
	if secondView.Task.Status != "ready" || secondView.Budget.UsedContinuations != 1 || secondView.Budget.ReservedRuns != 1 {
		t.Fatalf("budget expansion reset usage or failed to restore reservation: %+v", secondView.Budget)
	}
	api.call("POST", "/api/v1/tasks/"+root.Task.ID+"/actions", TaskActionInput{Action: "pause", RequestID: "budget-pause-root"}, nil, 200, nil)
	deadline := time.Now().Add(3 * time.Second)
	for {
		var firstRun RunView
		api.call("GET", "/api/v1/runs/"+first.Run.ID, nil, nil, 200, &firstRun)
		if firstRun.Run.Status == "canceled" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("pause did not stop the active delegated run: %+v", firstRun.Run)
		}
		time.Sleep(20 * time.Millisecond)
	}
	api.call("GET", "/api/v1/tasks/"+second.Task.Task.ID, nil, nil, 200, &secondView)
	var queued RunView
	api.call("GET", "/api/v1/runs/"+second.Run.ID, nil, nil, 200, &queued)
	if secondView.Task.Status != "paused" || queued.Run.Status != "queued" {
		t.Fatalf("pause canceled queued work instead of preserving it: task=%+v run=%+v", secondView.Task, queued.Run)
	}
	policy.AutoContinuations = 3
	adjustDecimal(policy)
	api.call("GET", "/api/v1/tasks/"+second.Task.Task.ID, nil, nil, 200, &secondView)
	if secondView.Task.Status != "paused" {
		t.Fatalf("budget expansion bypassed pause: %+v", secondView.Task)
	}
	api.call("POST", "/api/v1/tasks/"+root.Task.ID+"/actions", TaskActionInput{Action: "resume", RequestID: "budget-resume-root"}, nil, 200, nil)
	close(journey.release)
	deadline = time.Now().Add(5 * time.Second)
	for {
		api.call("GET", "/api/v1/runs/"+second.Run.ID, nil, nil, 200, &queued)
		if queued.Run.Status == "succeeded" {
			break
		}
		if domexec.Terminal(queued.Run.Status) || time.Now().After(deadline) {
			t.Fatalf("resumed queued run did not continue: %+v", queued.Run)
		}
		time.Sleep(20 * time.Millisecond)
	}
	final := projectJourneyTask(t, api, thread.ID)
	if final.Budget.UsedContinuations != 2 || final.Budget.ReservedRuns != 0 || final.Budget.Policy.AutoContinuations != 3 {
		t.Fatalf("pause/resume or budget changes reset the shared account: %+v", final.Budget)
	}
}

func TestProjectQuestionAnswerAndBudgetContinuationHTTPJourney(t *testing.T) {
	api, db, engine := startProjectJourney(t)
	service := tasksvc.New(db, nil)
	var workspace domws.Workspace
	api.call("POST", "/api/v1/workspaces", WorkspaceInput{Name: "问题续办验收"}, nil, 200, &workspace)
	thread := createProjectJourneyThread(t, api, workspace.ID, "回答问题后继续")
	journey := engine.Runners[""].(testutil.Loop).Model.(*projectJourneyModel)
	journey.questionGoal = "需要用户选择格式的任务"
	journey.questionAnswer = "用户答案标记：完整报告"
	input := domexec.RunInput{Message: journey.questionGoal, Targets: thread.AgentIDs, ResearchScope: "given_sources", SourceURLs: testutil.Sources}
	var initial domexec.Run
	api.call("POST", "/api/v1/threads/"+thread.ID+"/runs", input, map[string]string{"Idempotency-Key": "question-initial-run"}, 202, &initial)
	var created tasksvc.TaskView
	deadline := time.Now().Add(5 * time.Second)
	for {
		created = projectJourneyTask(t, api, thread.ID)
		if created.Task.Status == "waiting" && created.Task.WaitingReason == "question" {
			// The attention state is written atomically with the question, which
			// is intentionally before the run settles to yielded. Wait for the
			// durable yield too instead of treating the earlier state as final.
			var settled RunView
			api.call("GET", "/api/v1/runs/"+initial.ID, nil, nil, 200, &settled)
			if settled.Run.Status == "yielded" {
				break
			}
		}
		var current RunView
		api.call("GET", "/api/v1/runs/"+initial.ID, nil, nil, 200, &current)
		if current.Run.Status == "yielded" {
			// The task and run projections commit together, but the two HTTP
			// reads can straddle that transaction. Re-read the task rather than
			// treating a durable yield as a premature terminal state.
			continue
		}
		if domexec.Terminal(current.Run.Status) {
			var events EventPage
			api.call("GET", "/api/v1/runs/"+initial.ID+"/event-history", nil, nil, 200, &events)
			details := []string{}
			for _, event := range events.Items {
				if event.Type == "tool_finished" {
					details = append(details, string(event.Data))
				}
			}
			t.Fatalf("question run settled before waiting: status=%s tool_results=%s", current.Run.Status, details)
		}
		if time.Now().After(deadline) {
			t.Fatalf("question did not durably pause execution: %+v", created.Task)
		}
		time.Sleep(20 * time.Millisecond)
	}
	var yielded RunView
	api.call("GET", "/api/v1/runs/"+initial.ID, nil, nil, 200, &yielded)
	if yielded.Run.Status != "yielded" {
		t.Fatalf("question run did not yield: %+v", yielded.Run)
	}
	created = projectJourneyTask(t, api, thread.ID)
	var questions QuestionList
	api.call("GET", "/api/v1/tasks/"+created.Task.ID+"/questions", nil, nil, 200, &questions)
	if len(questions.Items) != 1 || questions.Items[0].Status != "open" || questions.Items[0].TaskRevision != 1 {
		t.Fatalf("question projection = %+v", questions.Items)
	}
	policy := created.Budget.Policy
	policy.AutoContinuations = 1
	adjustBudget(t, api, thread.ID, created.Task.ID, policy)
	// Consume the sole continuation through a real child Run before answering.
	// The subsequent answer must remain durable without bypassing this account.
	child, err := service.DelegateTaskFromUser(t.Context(), tasksvc.DelegateTaskInput{
		ParentTaskID: created.Task.ID, OwnerMemberID: thread.AgentIDs[0], Goal: "消耗共享续办额度", RequestID: "question-budget-consumer",
	})
	if err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(5 * time.Second)
	for {
		var childRun RunView
		api.call("GET", "/api/v1/runs/"+child.Run.ID, nil, nil, 200, &childRun)
		if childRun.Run.Status == "succeeded" {
			break
		}
		if domexec.Terminal(childRun.Run.Status) || time.Now().After(deadline) {
			t.Fatalf("budget consumer did not finish: %+v", childRun.Run)
		}
		time.Sleep(20 * time.Millisecond)
	}
	created = projectJourneyTask(t, api, thread.ID)
	if created.Budget.UsedContinuations != 1 || created.Budget.RemainingContinuations() != 0 {
		t.Fatalf("shared budget was not exhausted by real work: %+v", created.Budget)
	}
	var answered domtask.Question
	api.call("POST", "/api/v1/tasks/"+created.Task.ID+"/questions/"+questions.Items[0].ID+"/answers", QuestionAnswerInput{
		Answer: journey.questionAnswer, AnswerRef: "question-answer-receipt",
	}, map[string]string{"If-Match": "1"}, 200, &answered)
	if answered.Status != "resolved" {
		t.Fatalf("answer was not committed: %+v", answered)
	}
	created = projectJourneyTask(t, api, thread.ID)
	if created.Task.Status != "waiting" || created.Task.WaitingReason != "budget" {
		t.Fatalf("exhausted budget hid the answered question behind a false completion: %+v", created.Task)
	}
	var wakeups []domtask.Wakeup
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		var err error
		wakeups, err = tx.Wakeups(created.Task.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if len(wakeups) != 1 || wakeups[0].ContinuationRunID == "" {
		t.Fatalf("answer did not create its exact continuation: %+v", wakeups)
	}
	var continuation RunView
	api.call("GET", "/api/v1/runs/"+wakeups[0].ContinuationRunID, nil, nil, 200, &continuation)
	if continuation.Run.Status != "queued" || continuation.Run.BudgetReserved {
		t.Fatalf("budget-exhausted continuation = %+v", continuation.Run)
	}
	policy.AutoContinuations = 2
	adjustBudget(t, api, thread.ID, created.Task.ID, policy)
	deadline = time.Now().Add(5 * time.Second)
	for {
		api.call("GET", "/api/v1/runs/"+continuation.Run.ID, nil, nil, 200, &continuation)
		if continuation.Run.Status == "succeeded" {
			break
		}
		if domexec.Terminal(continuation.Run.Status) || time.Now().After(deadline) {
			t.Fatalf("answer continuation did not resume after budget expansion: %+v", continuation.Run)
		}
		time.Sleep(20 * time.Millisecond)
	}
	created = projectJourneyTask(t, api, thread.ID)
	if created.Budget.UsedContinuations != 2 || created.Task.Status == "waiting" {
		t.Fatalf("answer continuation did not consume the same account: %+v", created)
	}
	journey.mu.Lock()
	systems := append([]string(nil), journey.systems...)
	journey.mu.Unlock()
	if len(systems) < 3 || !strings.Contains(systems[len(systems)-1], journey.questionAnswer) || !strings.Contains(systems[len(systems)-1], answered.ID) {
		t.Fatalf("continuation context omitted the exact answer: %+v", systems)
	}
}

func TestProjectInterruptStaysPendingUntilNextBoundary(t *testing.T) {
	api, db, engine := startProjectJourney(t)
	var workspace domws.Workspace
	api.call("POST", "/api/v1/workspaces", WorkspaceInput{Name: "打断验收"}, nil, 200, &workspace)
	thread := createProjectJourneyThread(t, api, workspace.ID, "打断并补充")
	journey := engine.Runners[""].(testutil.Loop).Model.(*projectJourneyModel)
	journey.blockGoal = "需要打断的执行"
	journey.started, journey.release = make(chan struct{}), make(chan struct{})
	input := domexec.RunInput{Message: journey.blockGoal, Targets: thread.AgentIDs, ResearchScope: "given_sources", SourceURLs: testutil.Sources}
	var initial domexec.Run
	api.call("POST", "/api/v1/threads/"+thread.ID+"/runs", input, map[string]string{"Idempotency-Key": "interrupt-initial-run"}, 202, &initial)
	select {
	case <-journey.started:
	case <-time.After(3 * time.Second):
		t.Fatal("interruptible run did not start")
	}
	created := projectJourneyTask(t, api, thread.ID)
	var item domtask.InboxItem
	api.call("POST", "/api/v1/tasks/"+created.Task.ID+"/inbox", tasksvc.SubmitInboxInput{
		SourceMessageID: "interrupt-source", ExpectedRevision: 1, Body: "立即采用新的约束",
		ApplicationPolicy: "interrupt", IdempotencyKey: "interrupt-once",
	}, nil, 200, &item)
	api.call("POST", "/api/v1/runs/"+initial.ID+"/cancel", nil, nil, 200, nil)
	deadline := time.Now().Add(3 * time.Second)
	for {
		var current RunView
		api.call("GET", "/api/v1/runs/"+initial.ID, nil, nil, 200, &current)
		if domexec.Terminal(current.Run.Status) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("interrupt did not stop the current run: %+v", current.Run)
		}
		time.Sleep(20 * time.Millisecond)
	}
	readInbox := func() []domtask.InboxItem {
		t.Helper()
		var items []domtask.InboxItem
		if err := db.Read(t.Context(), func(tx *store.Tx) error {
			var err error
			items, err = tx.Inbox(created.Task.ID)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return items
	}
	inboxItems := readInbox()
	if len(inboxItems) != 1 || inboxItems[0].Status != "pending" {
		t.Fatalf("cancel was falsely reported as model comprehension: %+v", inboxItems)
	}
	submitProjectJourneyRun(t, api, thread, "打断后的新执行边界", "interrupt-next-boundary")
	created = projectJourneyTask(t, api, thread.ID)
	inboxItems = readInbox()
	if created.Task.CurrentRevision != 2 || !strings.Contains(created.Revision.Goal, "立即采用新的约束") ||
		inboxItems[0].Status != "applied" || inboxItems[0].AppliedRevision != 2 {
		t.Fatalf("interrupt was not applied exactly at the next boundary: task=%+v inbox=%+v", created, inboxItems)
	}
}

func TestProjectControlReplayAndUnchangedModeDoNotStopNewWork(t *testing.T) {
	api, _, engine := startProjectJourney(t)
	var workspace domws.Workspace
	api.call("POST", "/api/v1/workspaces", WorkspaceInput{Name: "控制幂等验收"}, nil, 200, &workspace)
	thread := createProjectJourneyThread(t, api, workspace.ID, "旧请求不得停止新工作")
	journey := engine.Runners[""].(testutil.Loop).Model.(*projectJourneyModel)
	journey.blockGoal = "持续阻塞的控制测试"
	start := func(key string) domexec.Run {
		t.Helper()
		journey.started, journey.release, journey.once = make(chan struct{}), make(chan struct{}), sync.Once{}
		input := domexec.RunInput{Message: journey.blockGoal, Targets: thread.AgentIDs, ResearchScope: "given_sources"}
		var run domexec.Run
		api.call("POST", "/api/v1/threads/"+thread.ID+"/runs", input, map[string]string{"Idempotency-Key": key}, 202, &run)
		select {
		case <-journey.started:
		case <-time.After(3 * time.Second):
			t.Fatal("control test run did not start")
		}
		return run
	}
	awaitStop := func(id string) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for {
			var view RunView
			api.call("GET", "/api/v1/runs/"+id, nil, nil, 200, &view)
			if domexec.Terminal(view.Run.Status) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("run did not stop: %+v", view.Run)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	first := start("control-replay-first")
	created := projectJourneyTask(t, api, thread.ID)
	action := TaskActionInput{Action: "pause", RequestID: "control-replay-pause"}
	api.call("POST", "/api/v1/tasks/"+created.Task.ID+"/actions", action, nil, 200, nil)
	awaitStop(first.ID)
	api.call("POST", "/api/v1/tasks/"+created.Task.ID+"/actions", TaskActionInput{Action: "resume", RequestID: "control-replay-resume"}, nil, 200, nil)
	second := start("control-replay-second")
	api.call("POST", "/api/v1/tasks/"+created.Task.ID+"/actions", action, nil, 200, nil)
	// Re-saving the current global mode must not stop new work.
	var currentSettings domws.Settings
	api.call("GET", "/api/v1/settings", nil, nil, 200, &currentSettings)
	api.call("PATCH", "/api/v1/settings", SettingsInput{ExecutionMode: ptr(currentSettings.ExecutionMode)}, map[string]string{"If-Match": fmt.Sprint(currentSettings.Revision)}, 200, nil)
	var current RunView
	api.call("GET", "/api/v1/runs/"+second.ID, nil, nil, 200, &current)
	if domexec.Terminal(current.Run.Status) || current.Run.Status == "canceling" {
		t.Fatalf("replayed pause or unchanged mode stopped new work: %+v", current.Run)
	}
	// A real tier change (not a replay of the current value) advances the epoch
	// and ends the blocked run; the two-tier policy has full access as the
	// other side of that boundary.
	api.call("PATCH", "/api/v1/settings", SettingsInput{ExecutionMode: ptr(domperm.ExecutionFullAccess)}, map[string]string{"If-Match": fmt.Sprint(currentSettings.Revision + 1)}, 200, nil)
	awaitStop(second.ID)
}
