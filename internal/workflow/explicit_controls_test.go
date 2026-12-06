package workflow

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AcSunday/cocogem/internal/agent"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	"github.com/AcSunday/cocogem/internal/model"
	"github.com/AcSunday/cocogem/internal/project"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/testutil"
)

func TestReworkLimitLiveTaskBudgetAdjustmentAndUnlimited(t *testing.T) {
	t.Parallel()
	e, run, _ := collaborationFixture(t)
	svc := project.New(e.Store)
	created, err := svc.CreateTask(t.Context(), project.CreateTaskInput{
		WorkspaceID: run.WorkspaceID,
		ThreadID:    run.ThreadID,
		Goal:        "live rework budget adjustment",
		AcceptedBy:  "user",
	})
	if err != nil {
		t.Fatal(err)
	}
	// Tighten task rework limit to 1 round initially.
	tight := created.Budget.Policy
	tight.ReworkRounds = 1
	adjusted, err := svc.AdjustBudget(t.Context(), created.Task.ID, created.Budget.Revision, tight)
	if err != nil {
		t.Fatal(err)
	}

	author := run.Agents[1]
	reviewer := run.Agents[2]
	reviewerStep := domexec.Step{
		ID:          domid.NewID(),
		RunID:       run.ID,
		AgentID:     reviewer.ID,
		AgentName:   reviewer.DisplayName,
		Role:        "reviewer",
		Kind:        "relay",
		FromStepID:  domid.NewID(),
		FromAgentID: author.ID,
		Status:      "running",
	}
	collaborationWrite(t, e.Store, func(tx *store.Tx) error {
		run.TaskID = created.Task.ID
		run.BudgetAccountID = created.Budget.ID
		if err := tx.SaveRun(run); err != nil {
			return err
		}
		// One previous changes_requested round already recorded.
		if err := tx.SaveStep(domexec.Step{
			ID:            domid.NewID(),
			RunID:         run.ID,
			AgentID:       reviewer.ID,
			AgentName:     reviewer.DisplayName,
			Role:          "reviewer",
			Kind:          "relay",
			FromAgentID:   author.ID,
			Status:        "succeeded",
			ReviewVerdict: "changes_requested",
		}); err != nil {
			return err
		}
		return tx.SaveStep(reviewerStep)
	})

	// Tool description dynamically reflects the live limit (1 round).
	tools, policy := e.verdictTools(t.Context(), run, reviewerStep)
	if len(tools) != 1 || policy.ReworkRounds != 1 || !strings.Contains(tools[0].Description, "After 1 changes_requested") {
		t.Fatalf("dynamic verdict tool = %+v, policy=%+v", tools, policy)
	}

	// Relay rework is blocked at 1/1 and persists a structured collaboration_limit_reached event.
	relayPayload := collaborationJSON(t, handoffInput{
		RequestID:     "relay-rework-2",
		TargetAgentID: author.ID,
		Task:          "请继续修复",
		Role:          "engineer",
		Mode:          "relay",
	})
	if _, err := e.submitHandoff(t.Context(), run, reviewerStep, relayPayload); err == nil || !strings.Contains(err.Error(), "1/1") {
		t.Fatalf("expected 1/1 rework limit rejection, got %v", err)
	}
	events := collaborationEvents(t, e.Store, run.ID)
	sawLimitEvent := false
	for _, ev := range events {
		if ev.Type == "collaboration_limit_reached" {
			var payload map[string]any
			if err := json.Unmarshal(ev.Data, &payload); err != nil {
				t.Fatal(err)
			}
			if payload["limit_kind"] == "rework_rounds" && payload["limit"] == float64(1) && payload["task_id"] == created.Task.ID {
				sawLimitEvent = true
			}
		}
	}
	if !sawLimitEvent {
		t.Fatalf("missing structured collaboration_limit_reached event: %+v", events)
	}

	// Mid-run live adjustment to unlimited (0) immediately unblocks the SAME running run!
	unlimited := adjusted.Policy
	unlimited.ReworkRounds = 0
	if _, err := svc.AdjustBudget(t.Context(), created.Task.ID, adjusted.Revision, unlimited); err != nil {
		t.Fatal(err)
	}
	toolsAfter, policyAfter := e.verdictTools(t.Context(), run, reviewerStep)
	if len(toolsAfter) != 1 || policyAfter.ReworkRounds != 0 || !strings.Contains(toolsAfter[0].Description, "No hard rework round limit") {
		t.Fatalf("unlimited verdict tool not updated live: %+v, policy=%+v", toolsAfter, policyAfter)
	}
	if _, err := e.submitHandoff(t.Context(), run, reviewerStep, relayPayload); err != nil {
		t.Fatalf("live unlimited budget adjustment did not unblock active run: %v", err)
	}
}

func TestRuntimePolicyHotReloadsParallelRunsAndTransientRetries(t *testing.T) {
	t.Parallel()
	db, run1, step1 := retryTestRun(t)

	// Verify transient_retry_limit = 0 disables retries immediately.
	var calls atomic.Int32
	zeroEngine := Engine{
		Store: db,
		Runners: map[string]agent.Runner{"claude": nativeRunnerFunc(func(context.Context, model.Request, agent.Execute, agent.Observe) error {
			calls.Add(1)
			return transientFailure()
		})},
		RetryBackoff: time.Millisecond,
	}
	rp := domws.DefaultRuntimePolicy()
	rp.TransientRetryLimit = 0
	zeroEngine.ApplyRuntimePolicy(rp)
	_ = runStep(t, &zeroEngine, run1, step1)
	if got := calls.Load(); got != 1 {
		t.Fatalf("transient_retry_limit=0 still retried: calls=%d, want 1", got)
	}

	// Verify hot-raising max_parallel_runs from 1 -> 2 immediately dispatches a
	// queued second conversation without restarting the worker.
	db2 := openDeliveryStore(t)
	r1 := seedRun(t, db2)
	r2 := seedRun(t, db2)
	collaborationWrite(t, db2, func(tx *store.Tx) error {
		for _, r := range []*domexec.Run{&r1, &r2} {
			for i := range r.Agents {
				r.Agents[i].Executor = "claude"
			}
			if err := tx.SaveRun(*r); err != nil {
				return err
			}
		}
		return nil
	})
	started := make(chan string, 2)
	release := make(chan struct{})
	gateRunner := nativeRunnerFunc(func(ctx context.Context, req model.Request, _ agent.Execute, observe agent.Observe) error {
		started <- req.System
		<-release
		return observe("text", map[string]any{"text": "done"})
	})
	e := Engine{
		Store:    db2,
		Runners:  map[string]agent.Runner{"claude": gateRunner},
		Fallback: gateRunner,
		Web:      testutil.Web{},
	}
	p := domws.DefaultRuntimePolicy()
	p.MaxParallelRuns = 1
	e.ApplyRuntimePolicy(p)
	cancel, wait := startEngine(t, &e)
	defer func() {
		close(release)
		cancel()
		wait()
	}()

	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("first run did not start")
	}
	select {
	case <-started:
		t.Fatal("second run started despite max_parallel_runs=1")
	case <-time.After(120 * time.Millisecond):
	}

	// Hot-update concurrency to 2; runtimeWake immediately dispatches r2.
	p.MaxParallelRuns = 2
	e.ApplyRuntimePolicy(p)
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("second run was not dispatched after hot-raising max_parallel_runs")
	}
	_, _ = r1, r2
}

func TestArchivedHistoryListAndLazyReadScope(t *testing.T) {
	t.Parallel()
	db := openDeliveryStore(t)
	run := seedRun(t, db)
	agentA := run.Agents[0]

	var oldUserID, oldReplyID, oldArtifactID, promoMsgID, recentUserID, recentReplyID string
	collaborationWrite(t, db, func(tx *store.Tx) error {
		// Prior succeeded run #1 (will slide out of tiny inline history window).
		oldRunID := domid.NewID()
		oldPromoStepID := domid.NewID()
		oldReplyStepID := domid.NewID()
		oldUserID = domid.NewID()
		oldReplyID = domid.NewID()
		promoMsgID = domid.NewID()
		oldArtifactID = domid.NewID()

		oldRun := domexec.Run{
			ID:                  oldRunID,
			WorkspaceID:         run.WorkspaceID,
			Workspace:           run.Workspace,
			ThreadID:            run.ThreadID,
			Status:              "succeeded",
			TaskPromotionStepID: oldPromoStepID,
			CreatedAt:           "2026-01-01T00:00:00Z",
			FinishedAt:          "2026-01-01T00:01:00Z",
			Delivery: &domconv.Delivery{
				MessageIDs:   []string{oldReplyID},
				ArtifactRefs: []domconv.ArtifactRef{{ID: oldArtifactID, Version: 1}},
			},
		}
		if err := tx.InsertRun(oldRun, "old-run-key", "old-hash"); err != nil {
			return err
		}
		if err := tx.SaveMessage(domconv.Message{ID: oldUserID, ThreadID: run.ThreadID, RunID: oldRunID, Role: "user", Content: "调查早期性能瓶颈 ALPHA_TOKEN", Status: "completed", CreatedAt: "2026-01-01T00:00:01Z"}); err != nil {
			return err
		}
		if err := tx.SaveMessage(domconv.Message{ID: promoMsgID, ThreadID: run.ThreadID, RunID: oldRunID, StepID: oldPromoStepID, AgentID: agentA.ID, AgentName: agentA.DisplayName, Role: "assistant", Content: "内部推广指令不应暴露", Status: "completed", CreatedAt: "2026-01-01T00:00:02Z"}); err != nil {
			return err
		}
		if err := tx.SaveMessage(domconv.Message{ID: oldReplyID, ThreadID: run.ThreadID, RunID: oldRunID, StepID: oldReplyStepID, AgentID: agentA.ID, AgentName: agentA.DisplayName, Role: "assistant", Content: "早期结论：ALPHA_TOKEN 根因在锁竞争。", Status: "completed", CreatedAt: "2026-01-01T00:00:03Z"}); err != nil {
			return err
		}
		if err := tx.SaveArtifact(domconv.Artifact{
			ID: oldArtifactID, Version: 1, Revision: 1, ThreadID: run.ThreadID, RunID: oldRunID, StepID: oldReplyStepID,
			Type: "note", Title: "早期性能报告", Body: "完整归档正文：ALPHA_ARTIFACT_DETAIL", CreatedAt: "2026-01-01T00:00:04Z",
		}); err != nil {
			return err
		}

		// Prior succeeded run #2 (stays in tiny inline history window).
		recentRunID := domid.NewID()
		recentUserID = domid.NewID()
		recentReplyID = domid.NewID()
		recentRun := domexec.Run{
			ID:          recentRunID,
			WorkspaceID: run.WorkspaceID,
			Workspace:   run.Workspace,
			ThreadID:    run.ThreadID,
			Status:      "succeeded",
			CreatedAt:   "2026-01-02T00:00:00Z",
			FinishedAt:  "2026-01-02T00:01:00Z",
			Delivery:    &domconv.Delivery{MessageIDs: []string{recentReplyID}},
		}
		if err := tx.InsertRun(recentRun, "recent-run-key", "recent-hash"); err != nil {
			return err
		}
		if err := tx.SaveMessage(domconv.Message{ID: recentUserID, ThreadID: run.ThreadID, RunID: recentRunID, Role: "user", Content: "最近的问题", Status: "completed", CreatedAt: "2026-01-02T00:00:01Z"}); err != nil {
			return err
		}
		return tx.SaveMessage(domconv.Message{ID: recentReplyID, ThreadID: run.ThreadID, RunID: recentRunID, StepID: domid.NewID(), AgentID: agentA.ID, AgentName: agentA.DisplayName, Role: "assistant", Content: "最近的回答", Status: "completed", CreatedAt: "2026-01-02T00:00:02Z"})
	})

	e := &Engine{Store: db, AllowedModels: []string{"default", agentA.Model}, Web: testutil.Web{}}
	rp := domws.DefaultRuntimePolicy()
	rp.HistoryMessages = 2 // Only recent run fits inline; old run slides out!
	rp.HistoryTokens = 10000
	e.ApplyRuntimePolicy(rp)

	var steps []domexec.Step
	var previews []domconv.Message
	var scope *readScope
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		var err error
		steps, err = tx.Steps(run.ID)
		if err != nil {
			return err
		}
		previews, err = tx.MessagePreviews(run.ThreadID, 8000)
		if err != nil {
			return err
		}
		selected, omittedMsgs, omittedRounds := recentHistoryWithStats(previews, run.ID, 2, 10000)
		if omittedMsgs == 0 || omittedRounds == 0 {
			return fmt.Errorf("expected omitted history stats, got msgs=%d rounds=%d", omittedMsgs, omittedRounds)
		}
		ids := make([]string, 0, len(selected))
		for _, m := range selected {
			ids = append(ids, m.ID)
		}
		scope, err = buildReadScope(tx, run, steps[0], ids, nil)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	// Old messages and artifact must NOT have been eagerly hashed into hot scope,
	// and promotion directive step must stay completely excluded.
	if _, hot := scope.Messages[oldReplyID]; hot {
		t.Fatal("slid-out message should live in lazy archive, not eager hot scope")
	}
	if _, archived := scope.ArchiveMessages[oldReplyID]; !archived {
		t.Fatal("slid-out message missing from frozen archive")
	}
	if scope.ArchiveMessages[oldReplyID].Digest != "" {
		t.Fatal("archived message digest should be computed lazily, not eagerly in buildReadScope")
	}
	if _, leaked := scope.ArchiveMessages[promoMsgID]; leaked {
		t.Fatal("historical task promotion directive leaked into archive")
	}

	// list_history finds archived message + artifact_refs by query.
	listed, err := e.listHistory(t.Context(), run, steps[0], scope, json.RawMessage(`{"query":"ALPHA_TOKEN","limit":10}`))
	if err != nil {
		t.Fatalf("list_history failed: %v", err)
	}
	if !strings.Contains(listed, oldReplyID) || !strings.Contains(listed, oldArtifactID+"@1") || strings.Contains(listed, promoMsgID) {
		t.Fatalf("unexpected list_history output: %s", listed)
	}

	// read_context lazily computes digest and reads archived message and artifact!
	readMsg, err := e.readContext(t.Context(), run, steps[0], scope, collaborationJSON(t, map[string]any{"kind": "message", "id": oldReplyID}))
	if err != nil || !strings.Contains(readMsg, "锁竞争") {
		t.Fatalf("read_context archived message failed: %q, %v", readMsg, err)
	}
	if scope.ArchiveMessages[oldReplyID].Digest == "" {
		t.Fatal("lazy digest was not cached after first read_context")
	}
	readArt, err := e.readContext(t.Context(), run, steps[0], scope, collaborationJSON(t, map[string]any{"kind": "artifact", "id": oldArtifactID, "version": 1}))
	if err != nil || !strings.Contains(readArt, "ALPHA_ARTIFACT_DETAIL") {
		t.Fatalf("read_context archived artifact failed: %q, %v", readArt, err)
	}
	// Historical promotion directive remains strictly unreadable.
	if _, err := e.readContext(t.Context(), run, steps[0], scope, collaborationJSON(t, map[string]any{"kind": "message", "id": promoMsgID})); err == nil {
		t.Fatal("historical promotion directive was readable via read_context")
	}
	_, _ = oldUserID, recentUserID
}

func TestQARoleUsesIndependentVerifyIsolationAndVerdict(t *testing.T) {
	t.Parallel()
	e, run, _ := collaborationFixture(t)
	coord := run.Agents[0]
	author := run.Agents[1]
	qaMember := run.Agents[2]

	authorStep := domexec.Step{
		ID:          domid.NewID(),
		RunID:       run.ID,
		AgentID:     author.ID,
		AgentName:   author.DisplayName,
		Role:        "engineer",
		Kind:        "handoff",
		FromAgentID: coord.ID,
		Status:      "running",
	}
	priorAuthoredStep := domexec.Step{
		ID:          domid.NewID(),
		RunID:       run.ID,
		AgentID:     author.ID,
		AgentName:   author.DisplayName,
		Role:        "engineer",
		Kind:        "handoff",
		FromAgentID: coord.ID,
		Status:      "succeeded",
	}
	coordStep := domexec.Step{
		ID:        domid.NewID(),
		RunID:     run.ID,
		AgentID:   coord.ID,
		AgentName: coord.DisplayName,
		Role:      "coordinator",
		Kind:      "initial",
		Status:    "running",
	}
	collaborationWrite(t, e.Store, func(tx *store.Tx) error {
		if err := tx.SaveStep(priorAuthoredStep); err != nil {
			return err
		}
		if err := tx.SaveStep(authorStep); err != nil {
			return err
		}
		return tx.SaveStep(coordStep)
	})

	// Independent isolation helper covers qa identically to reviewer/critic.
	if !isIndependentReview(domexec.Step{Role: "qa"}) {
		t.Fatal("expected qa role to use independent verify_dir isolation")
	}

	// Author cannot be assigned as QA on work they authored in the same run.
	selfQA := collaborationJSON(t, handoffInput{
		RequestID:     "relay-self-qa",
		TargetAgentID: author.ID,
		Task:          "请自行验收刚才改的功能",
		Role:          "qa",
		Mode:          "relay",
	})
	if _, err := e.submitHandoff(t.Context(), run, coordStep, selfQA); err == nil || !strings.Contains(err.Error(), "independent review") {
		t.Fatalf("expected self-QA rejection, got %v", err)
	}

	// Author can relay to a separate member in role="qa".
	relayQA := collaborationJSON(t, handoffInput{
		RequestID:     "relay-to-qa",
		TargetAgentID: qaMember.ID,
		Task:          "从真实用户入口黑盒验收并核对视觉证据",
		Role:          "qa",
		Mode:          "relay",
	})
	rawResp, err := e.submitHandoff(t.Context(), run, authorStep, relayQA)
	if err != nil {
		t.Fatalf("submitHandoff(role=qa) failed: %v", err)
	}
	var accepted struct {
		TaskID string `json:"task_id"`
	}
	if err := json.Unmarshal([]byte(rawResp), &accepted); err != nil || accepted.TaskID == "" {
		t.Fatalf("unexpected handoff response: %s (%v)", rawResp, err)
	}

	// QA step gets submit_review_verdict and respects rework_rounds when relaying back.
	qaStep := domexec.Step{
		ID:          accepted.TaskID,
		RunID:       run.ID,
		AgentID:     qaMember.ID,
		AgentName:   qaMember.DisplayName,
		Role:        "qa",
		Kind:        "relay",
		FromStepID:  authorStep.ID,
		FromAgentID: author.ID,
		Status:      "running",
	}
	tight := domtask.DefaultBudgetPolicy()
	tight.ReworkRounds = 1
	run.CollaborationPolicy = &tight
	collaborationWrite(t, e.Store, func(tx *store.Tx) error {
		if err := tx.SaveRun(run); err != nil {
			return err
		}
		if err := tx.SaveStep(qaStep); err != nil {
			return err
		}
		return tx.SaveStep(domexec.Step{
			ID:            domid.NewID(),
			RunID:         run.ID,
			AgentID:       qaMember.ID,
			AgentName:     qaMember.DisplayName,
			Role:          "qa",
			Kind:          "relay",
			FromAgentID:   author.ID,
			Status:        "succeeded",
			ReviewVerdict: "changes_requested",
		})
	})

	tools, _ := e.verdictTools(t.Context(), run, qaStep)
	if len(tools) != 1 || tools[0].Name != "submit_review_verdict" {
		t.Fatalf("qa verdict tools = %+v, want submit_review_verdict", tools)
	}
	reworkBack := collaborationJSON(t, handoffInput{
		RequestID:     "qa-rework-2",
		TargetAgentID: author.ID,
		Task:          "空状态页面仍有截断，请修复",
		Role:          "engineer",
		Mode:          "relay",
	})
	if _, err := e.submitHandoff(t.Context(), run, qaStep, reworkBack); err == nil || !strings.Contains(err.Error(), "1/1") {
		t.Fatalf("expected qa rework limit rejection (1/1), got %v", err)
	}
}
