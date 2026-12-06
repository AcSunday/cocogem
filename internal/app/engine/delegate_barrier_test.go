package engine

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"

	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/testutil"
)

func seedDelegateParentFixture(t *testing.T, parallelBranches int) (*store.Store, tasksvc.TaskView, domexec.Run) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	run := seedCustomRun(t, db, []customStepSpec{{Agent: 0, Role: "coordinator", Instruction: "orchestrate subtasks"}})
	created := attachSessionTask(t, db, &run)
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		account, err := tx.BudgetAccount(created.Budget.ID)
		if err != nil {
			return err
		}
		account.Policy.AutoContinuations = 6
		account.Policy.ParallelBranches = parallelBranches
		account.Revision++
		if err := tx.SaveBudgetAccount(account, account.Revision-1); err != nil {
			return err
		}
		current, err := tx.Run(run.ID)
		if err != nil {
			return err
		}
		current.CoordinatorID = run.Agents[0].ID
		current.AutomaticContinuation = false
		return tx.SaveRun(current)
	}); err != nil {
		t.Fatal(err)
	}
	return db, created, run
}

func reqPromptText(req contract.Request) string {
	var b strings.Builder
	b.WriteString(req.System)
	for _, msg := range req.Messages {
		for _, block := range msg.Content {
			if block.Type == "text" {
				b.WriteByte('\n')
				b.WriteString(block.Text)
			}
		}
	}
	return b.String()
}

func hasRequestTool(req contract.Request, name string) bool {
	for _, tool := range req.Tools {
		if tool.Name == name {
			return true
		}
	}
	return false
}

func waitForCondition(t *testing.T, timeout time.Duration, check func() (bool, error)) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		ok, err := check()
		if err != nil {
			t.Fatal(err)
		}
		if ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("condition timed out after %s", timeout)
		}
		time.Sleep(15 * time.Millisecond)
	}
}

// TestDelegateTaskMultiChildBarrier verifies Guardrail 2: a parent coordinator
// can call delegate_task multiple times in one turn, auto-yields only after
// normal CLI return with WaitingReason="subtasks", does not wake when only one
// child settles, and wakes with its full roster once all children settle.
func TestDelegateTaskMultiChildBarrier(t *testing.T) {
	db, parentTask, parentRun := seedDelegateParentFixture(t, 4)

	child1Gate := make(chan struct{})
	child2Gate := make(chan struct{})
	child1Started := make(chan struct{})
	child2Started := make(chan struct{})
	var mu sync.Mutex
	parentContinued := false
	var child1ID, child2ID string

	runner := nativeRunnerFunc(func(ctx context.Context, req contract.Request, execute contract.Execute, observe contract.Observe) error {
		text := reqPromptText(req)
		switch {
		case strings.Contains(text, "continue from the durable work record"):
			if !hasRequestTool(req, "handoff_task") {
				return errors.New("woken parent continuation lost multi-member handoff_task access")
			}
			mu.Lock()
			parentContinued = true
			mu.Unlock()
			return observe("text", map[string]any{"text": "parent synthesized child results"})

		case strings.Contains(text, "orchestrate subtasks"):
			if hasRequestTool(req, "yield_run") || hasRequestTool(req, "save_claim") || hasRequestTool(req, "save_memory") || hasRequestTool(req, "send_task_message") || hasRequestTool(req, "save_dataset") {
				return errors.New("retired M3 tool exposed in parent turn")
			}
			if !hasRequestTool(req, "delegate_task") || !hasRequestTool(req, "handoff_task") {
				return errors.New("expected delegate_task and handoff_task on multi-agent parent")
			}
			for _, spec := range []struct {
				member string
				goal   string
				reqID  string
				dest   *string
			}{
				{member: parentRun.Agents[1].ID, goal: "child-one-work", reqID: "del-req-1", dest: &child1ID},
				{member: parentRun.Agents[2].ID, goal: "child-two-work", reqID: "del-req-2", dest: &child2ID},
			} {
				raw, _ := json.Marshal(map[string]any{
					"owner_member_id": spec.member,
					"goal":            spec.goal,
					"request_id":      spec.reqID,
				})
				out, err := execute(ctx, "delegate_task", raw)
				if err != nil {
					return err
				}
				var view tasksvc.DelegationView
				if err := json.Unmarshal([]byte(out), &view); err != nil {
					return err
				}
				mu.Lock()
				*spec.dest = view.Task.Task.ID
				mu.Unlock()
			}
			return observe("text", map[string]any{"text": "delegated both child tasks"})

		case strings.Contains(text, "child-one-work"):
			close(child1Started)
			select {
			case <-child1Gate:
			case <-ctx.Done():
				return ctx.Err()
			}
			return observe("text", map[string]any{"text": "child 1 finished"})

		case strings.Contains(text, "child-two-work"):
			close(child2Started)
			select {
			case <-child2Gate:
			case <-ctx.Done():
				return ctx.Err()
			}
			return errors.New("child 2 failed deterministically")

		default:
			return errors.New("unexpected prompt in TestDelegateTaskMultiChildBarrier")
		}
	})

	engine := Engine{Store: db, Runners: map[string]contract.Runner{"claude": runner}, Web: testutil.Web{}}
	cancel, wait := startEngine(t, &engine)
	defer func() { cancel(); wait() }()

	settledParent := awaitRun(t, db, parentRun.ID)
	if settledParent.Status != "yielded" {
		t.Fatalf("parent run status = %q (%s), want yielded", settledParent.Status, settledParent.Error)
	}
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		task, err := tx.Task(parentTask.Task.ID)
		if err != nil {
			return err
		}
		if task.Status != "waiting" || task.WaitingReason != "subtasks" {
			t.Fatalf("parent task after yield = %+v", task)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	<-child1Started
	<-child2Started
	// Settle child1 only — parent MUST stay waiting with zero continuation runs.
	close(child1Gate)
	waitForCondition(t, 5*time.Second, func() (bool, error) {
		var done bool
		err := db.Read(t.Context(), func(tx *store.Tx) error {
			runs, err := tx.TaskRuns(child1ID)
			if err != nil {
				return err
			}
			done = len(runs) == 1 && runs[0].Status == "succeeded"
			return nil
		})
		return done, err
	})
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		task, err := tx.Task(parentTask.Task.ID)
		if err != nil {
			return err
		}
		if task.Status != "waiting" || task.WaitingReason != "subtasks" {
			t.Fatalf("parent woke prematurely after partial child settlement: %+v", task)
		}
		runs, err := tx.TaskRuns(parentTask.Task.ID)
		if err != nil || len(runs) != 1 {
			t.Fatalf("unexpected parent runs after partial child settlement: %+v, %v", runs, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Settle child2 (even with failed run) — parent MUST now wake and complete.
	close(child2Gate)
	var continuationID string
	waitForCondition(t, 5*time.Second, func() (bool, error) {
		err := db.Read(t.Context(), func(tx *store.Tx) error {
			runs, err := tx.TaskRuns(parentTask.Task.ID)
			if err != nil {
				return err
			}
			if len(runs) == 2 {
				continuationID = runs[1].ID
			}
			return nil
		})
		return continuationID != "", err
	})
	cont := awaitRun(t, db, continuationID)
	if cont.Status != "succeeded" || cont.ContinuedFromRun != parentRun.ID || len(cont.Agents) != len(parentRun.Agents) {
		t.Fatalf("parent continuation = %+v (agents=%d, want %d)", cont, len(cont.Agents), len(parentRun.Agents))
	}
	mu.Lock()
	defer mu.Unlock()
	if !parentContinued {
		t.Fatal("parent continuation did not run")
	}
}

// TestDelegateTaskPreReturnChildCompletion verifies that if a child settles
// BEFORE the parent CLI turn finishes, YieldForSubtasks detects all children
// settled in the same transaction and immediately queues the continuation.
func TestDelegateTaskPreReturnChildCompletion(t *testing.T) {
	db, parentTask, parentRun := seedDelegateParentFixture(t, 4)

	childDone := make(chan struct{})

	runner := nativeRunnerFunc(func(ctx context.Context, req contract.Request, execute contract.Execute, observe contract.Observe) error {
		text := reqPromptText(req)
		switch {
		case strings.Contains(text, "continue from the durable work record"):
			return observe("text", map[string]any{"text": "parent immediate continuation done"})
		case strings.Contains(text, "orchestrate subtasks"):
			raw, _ := json.Marshal(map[string]any{
				"owner_member_id": parentRun.Agents[1].ID,
				"goal":            "fast-child",
				"request_id":      "pre-return-req",
			})
			if _, err := execute(ctx, "delegate_task", raw); err != nil {
				return err
			}
			// Wait until the fast child finishes BEFORE returning from the parent turn.
			select {
			case <-childDone:
			case <-time.After(5 * time.Second):
				return errors.New("fast child did not finish before parent return")
			}
			return observe("text", map[string]any{"text": "parent returning after child finished"})
		case strings.Contains(text, "fast-child"):
			defer close(childDone)
			return observe("text", map[string]any{"text": "fast child done"})
		default:
			return errors.New("unexpected prompt")
		}
	})

	engine := Engine{Store: db, Runners: map[string]contract.Runner{"claude": runner}, Web: testutil.Web{}}
	cancel, wait := startEngine(t, &engine)
	defer func() { cancel(); wait() }()

	var contID string
	waitForCondition(t, 5*time.Second, func() (bool, error) {
		err := db.Read(t.Context(), func(tx *store.Tx) error {
			runs, err := tx.TaskRuns(parentTask.Task.ID)
			if err != nil {
				return err
			}
			if len(runs) == 2 {
				contID = runs[1].ID
			}
			return nil
		})
		return contID != "", err
	})
	cont := awaitRun(t, db, contID)
	if cont.Status != "succeeded" || cont.ContinuedFromRun != parentRun.ID {
		t.Fatalf("pre-return continuation = %+v", cont)
	}
}

// TestDelegateTaskAskQuestionOverride verifies that ask_question takes precedence
// over delegatedTaskIDs when both occur in the same turn.
func TestDelegateTaskAskQuestionOverride(t *testing.T) {
	db, parentTask, parentRun := seedDelegateParentFixture(t, 4)

	runner := nativeRunnerFunc(func(ctx context.Context, req contract.Request, execute contract.Execute, observe contract.Observe) error {
		text := reqPromptText(req)
		if strings.Contains(text, "orchestrate subtasks") {
			rawDel, _ := json.Marshal(map[string]any{
				"owner_member_id": parentRun.Agents[1].ID,
				"goal":            "child-before-question",
				"request_id":      "q-override-del",
			})
			if _, err := execute(ctx, "delegate_task", rawDel); err != nil {
				return err
			}
			rawQ, _ := json.Marshal(map[string]any{
				"blocking_scope": "task",
				"body":           "clarify target",
			})
			if _, err := execute(ctx, "ask_question", rawQ); err != nil {
				return err
			}
			return observe("text", map[string]any{"text": "waiting for user question"})
		}
		return observe("text", map[string]any{"text": "child finished"})
	})

	engine := Engine{Store: db, Runners: map[string]contract.Runner{"claude": runner}, Web: testutil.Web{}}
	cancel, wait := startEngine(t, &engine)
	defer func() { cancel(); wait() }()

	settled := awaitRun(t, db, parentRun.ID)
	if settled.Status != "yielded" {
		t.Fatalf("parent run = %+v", settled)
	}
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		task, err := tx.Task(parentTask.Task.ID)
		if err != nil {
			return err
		}
		if task.Status != "waiting" || task.WaitingReason != "question" {
			t.Fatalf("expected WaitingReason=question to override subtasks, got %+v", task)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// TestDelegateTaskChildWaitingOnQuestionDoesNotWakeParent verifies that a child
// suspended on ask_question does not satisfy the parent's subtask barrier until
// the child's question is answered and its continuation settles.
func TestDelegateTaskChildWaitingOnQuestionDoesNotWakeParent(t *testing.T) {
	db, parentTask, parentRun := seedDelegateParentFixture(t, 4)
	var mu sync.Mutex
	var childID string
	childQuestionOpened := make(chan struct{})

	runner := nativeRunnerFunc(func(ctx context.Context, req contract.Request, execute contract.Execute, observe contract.Observe) error {
		text := reqPromptText(req)
		switch {
		case strings.Contains(text, "continue from the durable work record") && !strings.Contains(text, "child-with-question"):
			return observe("text", map[string]any{"text": "parent resumed after child answered"})
		case strings.Contains(text, "orchestrate subtasks"):
			raw, _ := json.Marshal(map[string]any{
				"owner_member_id": parentRun.Agents[1].ID,
				"goal":            "child-with-question",
				"request_id":      "child-q-req",
			})
			out, err := execute(ctx, "delegate_task", raw)
			if err != nil {
				return err
			}
			var view tasksvc.DelegationView
			if err := json.Unmarshal([]byte(out), &view); err != nil {
				return err
			}
			mu.Lock()
			childID = view.Task.Task.ID
			mu.Unlock()
			return observe("text", map[string]any{"text": "delegated child"})
		case strings.Contains(text, "child-with-question") && !strings.Contains(text, "continue from the durable work record"):
			rawQ, _ := json.Marshal(map[string]any{
				"blocking_scope": "task",
				"body":           "child needs input",
			})
			if _, err := execute(ctx, "ask_question", rawQ); err != nil {
				return err
			}
			close(childQuestionOpened)
			return observe("text", map[string]any{"text": "child asked question"})
		case strings.Contains(text, "child-with-question"):
			return observe("text", map[string]any{"text": "child completed after answer"})
		default:
			return errors.New("unexpected prompt in child question test")
		}
	})

	engine := Engine{Store: db, Runners: map[string]contract.Runner{"claude": runner}, Web: testutil.Web{}}
	cancel, wait := startEngine(t, &engine)
	defer func() { cancel(); wait() }()

	if got := awaitRun(t, db, parentRun.ID); got.Status != "yielded" {
		t.Fatalf("parent run = %+v", got)
	}
	<-childQuestionOpened
	waitForCondition(t, 5*time.Second, func() (bool, error) {
		var ready bool
		err := db.Read(t.Context(), func(tx *store.Tx) error {
			child, err := tx.Task(childID)
			if err != nil {
				return err
			}
			ready = child.Status == "waiting" && child.WaitingReason == "question" && child.CurrentRunID == ""
			return nil
		})
		return ready, err
	})
	var questionID string
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		parent, err := tx.Task(parentTask.Task.ID)
		if err != nil {
			return err
		}
		if parent.Status != "waiting" || parent.WaitingReason != "subtasks" {
			t.Fatalf("parent woke while child was waiting on question: %+v", parent)
		}
		runs, err := tx.TaskRuns(parentTask.Task.ID)
		if err != nil || len(runs) != 1 {
			t.Fatalf("parent queued continuation while child waiting on question: %+v", runs)
		}
		qs, err := tx.Questions(childID)
		if err != nil || len(qs) != 1 {
			t.Fatalf("child questions = %+v, %v", qs, err)
		}
		questionID = qs[0].ID
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := tasksvc.New(db, nil).AnswerQuestion(t.Context(), childID, questionID, "answer-value", "answer-ref-1", 1); err != nil {
		t.Fatal(err)
	}
	var parentContID string
	waitForCondition(t, 5*time.Second, func() (bool, error) {
		err := db.Read(t.Context(), func(tx *store.Tx) error {
			runs, err := tx.TaskRuns(parentTask.Task.ID)
			if err != nil {
				return err
			}
			if len(runs) == 2 {
				parentContID = runs[1].ID
			}
			return nil
		})
		return parentContID != "", err
	})
	if got := awaitRun(t, db, parentContID); got.Status != "succeeded" {
		t.Fatalf("parent continuation = %+v", got)
	}
}

// TestDelegateTaskParentCLIErrorFailsInsteadOfYielding verifies that if the
// parent CLI errors after calling delegate_task, the parent settles as failed
// rather than auto-yielding.
func TestDelegateTaskParentCLIErrorFailsInsteadOfYielding(t *testing.T) {
	db, parentTask, parentRun := seedDelegateParentFixture(t, 4)

	runner := nativeRunnerFunc(func(ctx context.Context, req contract.Request, execute contract.Execute, observe contract.Observe) error {
		text := reqPromptText(req)
		if strings.Contains(text, "orchestrate subtasks") {
			raw, _ := json.Marshal(map[string]any{
				"owner_member_id": parentRun.Agents[1].ID,
				"goal":            "child-before-crash",
				"request_id":      "err-del-req",
			})
			if _, err := execute(ctx, "delegate_task", raw); err != nil {
				return err
			}
			return errors.New("cli crashed after delegate_task")
		}
		return observe("text", map[string]any{"text": "child ok"})
	})

	engine := Engine{Store: db, Runners: map[string]contract.Runner{"claude": runner}, Web: testutil.Web{}}
	cancel, wait := startEngine(t, &engine)
	defer func() { cancel(); wait() }()

	settled := awaitRun(t, db, parentRun.ID)
	if settled.Status != "failed" {
		t.Fatalf("expected parent run status=failed on CLI error, got %+v", settled)
	}
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		task, err := tx.Task(parentTask.Task.ID)
		if err != nil {
			return err
		}
		if task.Status == "waiting" {
			t.Fatalf("failed parent turn should not enter waiting: %+v", task)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// TestDelegateTaskMultiWaveAfterRetryStepDoesNotHitFixLimit verifies that a
// wakeup continuation queued from a RetryStep run clears RetryOfRunID,
// RetryOfStepID, and stale Retry routing so multi-wave delegate_task calls do
// not falsely charge FixRoundsByIssue or inject retry prompts.
func TestDelegateTaskMultiWaveAfterRetryStepDoesNotHitFixLimit(t *testing.T) {
	db, parentTask, r0 := seedDelegateParentFixture(t, 4)
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		th, err := tx.Thread(r0.ThreadID)
		if err != nil {
			return err
		}
		th.CoordinatorID = r0.Agents[0].ID
		th.AgentIDs = []string{r0.Agents[0].ID, r0.Agents[1].ID, r0.Agents[2].ID}
		th.Revision++
		if err := tx.SaveThread(th); err != nil {
			return err
		}
		currentR0, err := tx.Run(r0.ID)
		if err != nil {
			return err
		}
		currentR0.Input.Targets = []string{r0.Agents[0].ID}
		if err := tx.SaveRun(currentR0); err != nil {
			return err
		}
		account, err := tx.BudgetAccount(parentTask.Budget.ID)
		if err != nil {
			return err
		}
		account.Policy.FixRounds = 1
		account.Policy.AutoContinuations = 6
		account.Revision++
		return tx.SaveBudgetAccount(account, account.Revision-1)
	}); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	wave := 0
	var r2SawRetryPrompt bool
	var r2MissingCollabTools bool

	runner := nativeRunnerFunc(func(ctx context.Context, req contract.Request, execute contract.Execute, observe contract.Observe) error {
		text := reqPromptText(req)
		switch {
		case strings.Contains(text, "wave-one-child"):
			return observe("text", map[string]any{"text": "wave 1 child finished"})
		case strings.Contains(text, "wave-two-child"):
			return observe("text", map[string]any{"text": "wave 2 child finished"})
		case strings.Contains(text, "continue from the durable work record"):
			mu.Lock()
			wave++
			currentWave := wave
			if currentWave == 1 {
				r2SawRetryPrompt = strings.Contains(text, "This is a user-requested retry of one failed member step")
				r2MissingCollabTools = !hasRequestTool(req, "handoff_task") || !hasRequestTool(req, "delegate_task")
			}
			mu.Unlock()
			if currentWave == 1 {
				raw, _ := json.Marshal(map[string]any{
					"owner_member_id": r0.Agents[2].ID,
					"goal":            "wave-two-child",
					"request_id":      "retry-wave-2-req",
				})
				if _, err := execute(ctx, "delegate_task", raw); err != nil {
					return err
				}
				return observe("text", map[string]any{"text": "wave 2 delegated"})
			}
			return observe("text", map[string]any{"text": "all retry waves completed"})
		case strings.Contains(text, "This is a user-requested retry of one failed member step"):
			raw, _ := json.Marshal(map[string]any{
				"owner_member_id": r0.Agents[1].ID,
				"goal":            "wave-one-child",
				"request_id":      "retry-wave-1-req",
			})
			if _, err := execute(ctx, "delegate_task", raw); err != nil {
				return err
			}
			return observe("text", map[string]any{"text": "wave 1 delegated"})
		case strings.Contains(text, "orchestrate subtasks"):
			return errors.New("initial run failed deterministically")
		default:
			return errors.New("unexpected prompt in multi-wave retry test")
		}
	})

	engine := Engine{Store: db, Runners: map[string]contract.Runner{"claude": runner}, Web: testutil.Web{}}
	cancel, wait := startEngine(t, &engine)
	defer func() { cancel(); wait() }()

	settledR0 := awaitRun(t, db, r0.ID)
	if settledR0.Status != "failed" {
		t.Fatalf("expected R0 to fail, got %+v", settledR0)
	}
	r0Steps, err := loadSteps(t, db, r0.ID)
	if err != nil || len(r0Steps) == 0 {
		t.Fatalf("loadSteps(R0) = %+v, %v", r0Steps, err)
	}
	r1, err := engine.RetryStep(t.Context(), r0.ID, r0Steps[0].ID, "retry-key-multiwave-0001")
	if err != nil {
		t.Fatalf("RetryStep(R0) error = %v", err)
	}
	if r1.Input.RetryOfRunID != r0.ID || r1.RetryOfStepID != r0Steps[0].ID || r1.Routing.Decision != "assign" {
		t.Fatalf("unexpected R1 retry linkage/routing = %+v", r1)
	}

	var r2ID, r3ID string
	waitForCondition(t, 8*time.Second, func() (bool, error) {
		err := db.Read(t.Context(), func(tx *store.Tx) error {
			runs, err := tx.TaskRuns(parentTask.Task.ID)
			if err != nil {
				return err
			}
			if len(runs) >= 3 {
				r2ID = runs[2].ID
			}
			if len(runs) >= 4 {
				r3ID = runs[3].ID
			}
			return nil
		})
		return r2ID != "" && r3ID != "", err
	})
	r3 := awaitRun(t, db, r3ID)
	if r3.Status != "succeeded" {
		t.Fatalf("expected R3 to succeed, got %+v", r3)
	}

	mu.Lock()
	sawRetryPrompt := r2SawRetryPrompt
	missingCollabTools := r2MissingCollabTools
	mu.Unlock()
	if sawRetryPrompt {
		t.Fatal("R2 wakeup continuation falsely received RetryStep prompt injection")
	}
	if missingCollabTools {
		t.Fatal("R2 wakeup continuation lost coordinator collaboration tools")
	}

	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		r2, err := tx.Run(r2ID)
		if err != nil {
			return err
		}
		if r2.Input.RetryOfRunID != "" || r2.RetryOfStepID != "" {
			t.Fatalf("R2 retained stale retry fields: RetryOfRunID=%q RetryOfStepID=%q", r2.Input.RetryOfRunID, r2.RetryOfStepID)
		}
		if r2.Routing.Decision != "discuss" {
			t.Fatalf("R2 routing decision = %q, want discuss", r2.Routing.Decision)
		}
		if r3.Input.RetryOfRunID != "" || r3.RetryOfStepID != "" {
			t.Fatalf("R3 retained stale retry fields: RetryOfRunID=%q RetryOfStepID=%q", r3.Input.RetryOfRunID, r3.RetryOfStepID)
		}
		task, err := tx.Task(parentTask.Task.ID)
		if err != nil {
			return err
		}
		if task.WaitingReason == "fix_limit" || task.Status != "ready" {
			t.Fatalf("task stalled or unexpected state after multi-wave wakeup: %+v", task)
		}
		account, err := tx.BudgetAccount(parentTask.Budget.ID)
		if err != nil {
			return err
		}
		if account.FixRoundsByIssue[r0.ID] != 0 {
			t.Fatalf("FixRoundsByIssue[%q] = %d, want 0", r0.ID, account.FixRoundsByIssue[r0.ID])
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// TestAskQuestionWakeupAfterRetryStepClearsRetryFields verifies that answering
// an ask_question raised during a RetryStep run produces a clean wakeup
// continuation without RetryOfRunID, RetryOfStepID, or fix_limit charges.
func TestAskQuestionWakeupAfterRetryStepClearsRetryFields(t *testing.T) {
	db, parentTask, r0 := seedDelegateParentFixture(t, 4)
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		account, err := tx.BudgetAccount(parentTask.Budget.ID)
		if err != nil {
			return err
		}
		account.Policy.FixRounds = 1
		account.Policy.AutoContinuations = 6
		account.Revision++
		return tx.SaveBudgetAccount(account, account.Revision-1)
	}); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var r2SawRetryPrompt bool
	questionOpened := make(chan struct{})

	runner := nativeRunnerFunc(func(ctx context.Context, req contract.Request, execute contract.Execute, observe contract.Observe) error {
		text := reqPromptText(req)
		switch {
		case strings.Contains(text, "continue from the durable work record"):
			mu.Lock()
			r2SawRetryPrompt = strings.Contains(text, "This is a user-requested retry of one failed member step")
			mu.Unlock()
			return observe("text", map[string]any{"text": "resumed cleanly after question answer"})
		case strings.Contains(text, "This is a user-requested retry of one failed member step"):
			rawQ, _ := json.Marshal(map[string]any{
				"blocking_scope": "task",
				"body":           "confirm target after retry",
			})
			if _, err := execute(ctx, "ask_question", rawQ); err != nil {
				return err
			}
			close(questionOpened)
			return observe("text", map[string]any{"text": "waiting for confirmation"})
		case strings.Contains(text, "orchestrate subtasks"):
			return errors.New("r0 failed before retry")
		default:
			return errors.New("unexpected prompt in ask_question retry wakeup test")
		}
	})

	engine := Engine{Store: db, Runners: map[string]contract.Runner{"claude": runner}, Web: testutil.Web{}}
	cancel, wait := startEngine(t, &engine)
	defer func() { cancel(); wait() }()

	if settled := awaitRun(t, db, r0.ID); settled.Status != "failed" {
		t.Fatalf("expected R0 to fail, got %+v", settled)
	}
	r0Steps, err := loadSteps(t, db, r0.ID)
	if err != nil || len(r0Steps) == 0 {
		t.Fatalf("loadSteps(R0) = %+v, %v", r0Steps, err)
	}
	r1, err := engine.RetryStep(t.Context(), r0.ID, r0Steps[0].ID, "retry-key-question-0001")
	if err != nil {
		t.Fatalf("RetryStep(R0) error = %v", err)
	}

	<-questionOpened
	if settled := awaitRun(t, db, r1.ID); settled.Status != "yielded" {
		t.Fatalf("expected R1 to yield on ask_question, got %+v", settled)
	}
	var questionID string
	waitForCondition(t, 5*time.Second, func() (bool, error) {
		var ok bool
		err := db.Read(t.Context(), func(tx *store.Tx) error {
			task, err := tx.Task(parentTask.Task.ID)
			if err != nil {
				return err
			}
			qs, err := tx.Questions(parentTask.Task.ID)
			if err != nil {
				return err
			}
			if task.Status == "waiting" && task.WaitingReason == "question" && len(qs) == 1 {
				questionID = qs[0].ID
				ok = true
			}
			return nil
		})
		return ok, err
	})
	if _, err := tasksvc.New(db, nil).AnswerQuestion(t.Context(), parentTask.Task.ID, questionID, "proceed", "ans-retry-q-1", 1); err != nil {
		t.Fatalf("AnswerQuestion error = %v", err)
	}

	var r2ID string
	waitForCondition(t, 5*time.Second, func() (bool, error) {
		err := db.Read(t.Context(), func(tx *store.Tx) error {
			runs, err := tx.TaskRuns(parentTask.Task.ID)
			if err != nil {
				return err
			}
			if len(runs) == 3 {
				r2ID = runs[2].ID
			}
			return nil
		})
		return r2ID != "", err
	})
	r2 := awaitRun(t, db, r2ID)
	if r2.Status != "succeeded" {
		t.Fatalf("expected R2 to succeed, got %+v", r2)
	}
	mu.Lock()
	sawRetryPrompt := r2SawRetryPrompt
	mu.Unlock()
	if sawRetryPrompt {
		t.Fatal("R2 wakeup continuation after ask_question falsely received RetryStep prompt injection")
	}
	if r2.Input.RetryOfRunID != "" || r2.RetryOfStepID != "" {
		t.Fatalf("R2 retained stale retry fields: RetryOfRunID=%q RetryOfStepID=%q", r2.Input.RetryOfRunID, r2.RetryOfStepID)
	}
	if r2.Routing.Decision != "discuss" {
		t.Fatalf("R2 routing decision = %q, want discuss", r2.Routing.Decision)
	}
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		task, err := tx.Task(parentTask.Task.ID)
		if err != nil {
			return err
		}
		if task.WaitingReason == "fix_limit" || task.Status != "ready" {
			t.Fatalf("unexpected task state after question wakeup: %+v", task)
		}
		account, err := tx.BudgetAccount(parentTask.Budget.ID)
		if err != nil {
			return err
		}
		if account.FixRoundsByIssue[r0.ID] != 0 {
			t.Fatalf("FixRoundsByIssue[%q] = %d, want 0", r0.ID, account.FixRoundsByIssue[r0.ID])
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// TestDelegateTaskChildSettledDuringRecoveryWakesParent verifies that if a
// delegated child task run settles during crash/restart recovery, recoverRun
// triggers OnChildTaskSettled so the yielded parent wakes cleanly.
func TestDelegateTaskChildSettledDuringRecoveryWakesParent(t *testing.T) {
	db, parentTask, parentRun := seedDelegateParentFixture(t, 4)

	svc := tasksvc.New(db, nil)
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		current, err := tx.Run(parentRun.ID)
		if err != nil {
			return err
		}
		if err := svc.Perms().EnsureRunAuthorization(tx, &current, "recovery-parent-auth"); err != nil {
			return err
		}
		if err := tx.TaskRunStarted(&current); err != nil {
			return err
		}
		current.Status = "running"
		if err := tx.SaveRun(current); err != nil {
			return err
		}
		steps, err := tx.Steps(parentRun.ID)
		if err != nil || len(steps) == 0 {
			return errors.New("missing parent step")
		}
		steps[0].Status = "running"
		return tx.SaveStep(steps[0])
	}); err != nil {
		t.Fatal(err)
	}

	del, err := svc.DelegateTaskFromUser(t.Context(), tasksvc.DelegateTaskInput{
		ParentTaskID:  parentTask.Task.ID,
		OwnerMemberID: parentRun.Agents[1].ID,
		Goal:          "recover-settled-child",
		RequestID:     "recover-child-req",
	})
	if err != nil {
		t.Fatalf("DelegateTask error = %v", err)
	}
	if _, _, err := svc.YieldForSubtasks(t.Context(), parentRun.ID, []string{del.Task.Task.ID}); err != nil {
		t.Fatalf("YieldForSubtasks error = %v", err)
	}

	// Simulate a server crash after the child's sole step already settled as
	// failed, while the child run itself is still marked running.
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		childRun, err := tx.Run(del.Run.ID)
		if err != nil {
			return err
		}
		if err := tx.TaskRunStarted(&childRun); err != nil {
			return err
		}
		childRun.Status = "running"
		if err := tx.SaveRun(childRun); err != nil {
			return err
		}
		steps, err := tx.Steps(childRun.ID)
		if err != nil || len(steps) == 0 {
			return errors.New("missing child step")
		}
		steps[0].Status = "failed"
		steps[0].Error = "child crashed before run settlement"
		return tx.SaveStep(steps[0])
	}); err != nil {
		t.Fatal(err)
	}

	runner := nativeRunnerFunc(func(ctx context.Context, req contract.Request, _ contract.Execute, observe contract.Observe) error {
		if strings.Contains(reqPromptText(req), "continue from the durable work record") {
			return observe("text", map[string]any{"text": "parent woke after child settled during recovery"})
		}
		return errors.New("unexpected prompt during recovery wakeup test")
	})
	engine := Engine{Store: db, Runners: map[string]contract.Runner{"claude": runner}, Web: testutil.Web{}}
	cancel, wait := startEngine(t, &engine)
	defer func() { cancel(); wait() }()

	settledChild := awaitRun(t, db, del.Run.ID)
	if settledChild.Status != "failed" {
		t.Fatalf("expected child run to settle failed during recovery, got %+v", settledChild)
	}
	var parentContID string
	waitForCondition(t, 5*time.Second, func() (bool, error) {
		err := db.Read(t.Context(), func(tx *store.Tx) error {
			runs, err := tx.TaskRuns(parentTask.Task.ID)
			if err != nil {
				return err
			}
			if len(runs) == 2 {
				parentContID = runs[1].ID
			}
			return nil
		})
		return parentContID != "", err
	})
	cont := awaitRun(t, db, parentContID)
	if cont.Status != "succeeded" || cont.ContinuedFromRun != parentRun.ID {
		t.Fatalf("parent continuation after recovery = %+v", cont)
	}
}
