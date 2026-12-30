package tasksvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	"github.com/AcSunday/cocogem/internal/skill"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"slices"
	"strings"
	"time"
)

func (s *Service) AskQuestion(ctx context.Context, taskID, blockingScope, body string, options []string, recommended string) (domtask.Question, error) {
	var question domtask.Question
	if strings.TrimSpace(body) == "" || !slices.Contains([]string{"task", "branch"}, blockingScope) {
		return question, errorf("invalid_request", "question requires a body and task or branch blocking scope")
	}
	if recommended != "" && !slices.Contains(options, recommended) {
		return question, errorf("invalid_request", "recommended answer must be one of the declared options")
	}
	err := s.store.Write(ctx, func(tx *store.Tx) error {
		task, err := tx.Task(taskID)
		if err != nil {
			return err
		}
		question = domtask.Question{
			ID: domid.NewID(), TaskID: taskID, TaskRevision: task.CurrentRevision,
			BlockingScope: blockingScope, Body: body, Options: nonNil(options), Recommended: recommended,
			Status: "open", CreatedAt: s.now(),
		}
		if err := tx.SaveQuestion(question); err != nil {
			return err
		}
		if task.Status == "paused" || task.Status == "canceled" || task.Status == "completed" {
			return nil
		}
		// A task-blocking question is an attention state on the task itself, in
		// the same transaction that records the question. The board, the capsule
		// and the detail page therefore cannot disagree about who is waiting.
		if blockingScope == "task" {
			task.Status = "waiting"
			task.WaitingReason = "question"
			task.UpdatedAt = s.now()
			if err := tx.SaveTask(task, task.CurrentRevision); err != nil {
				return err
			}
		}
		return recordQuestionNotification(tx, task, question)
	})
	return question, err
}

func (s *Service) AnswerQuestion(ctx context.Context, taskID, questionID, answer, answerRef string, expectedRevision int) (domtask.Question, error) {
	return s.AnswerTimedQuestion(ctx, taskID, questionID, answer, answerRef, expectedRevision, 0)
}

func (s *Service) AnswerTimedQuestion(ctx context.Context, taskID, questionID, answer, answerRef string, expectedRevision int, activeMS int64) (domtask.Question, error) {
	var question domtask.Question
	var outcomeErr error
	if answer == "" || answerRef == "" {
		return question, errorf("invalid_request", "answer and stable answer reference are required")
	}
	err := s.store.Write(ctx, func(tx *store.Tx) error {
		task, err := tx.Task(taskID)
		if err != nil {
			return err
		}
		question, err = tx.Question(questionID)
		if err != nil || question.TaskID != taskID {
			return errorf("not_found", "question was not found on this task")
		}
		if question.Status == "resolved" {
			if question.AnswerRef != answerRef || question.Answer != answer {
				return errorf("conflict", "question was already resolved with another answer")
			}
			return nil
		}
		if question.Status != "open" {
			return errorf("revision_conflict", "question is no longer open")
		}
		if question.TaskRevision != expectedRevision || task.CurrentRevision != question.TaskRevision {
			question.Status = "superseded"
			if err := tx.SaveQuestion(question); err != nil {
				return err
			}
			outcomeErr = errorf("revision_conflict", "answer targets an older question revision")
			return nil
		}
		question.Status = "resolved"
		question.DecisionActiveMS = domtask.ActiveDecisionSample(activeMS)
		question.Answer = answer
		question.AnswerRef = answerRef
		question.ResolvedAt = s.now()
		if err := tx.SaveQuestion(question); err != nil {
			return err
		}
		// Answering the last task-blocking question clears the attention state.
		// Other open questions still keep the task waiting.
		remaining, err := tx.OpenQuestionsForTask(task.ID)
		if err != nil {
			return err
		}
		if len(remaining) == 0 && task.Status == "waiting" && task.WaitingReason == "question" {
			task.Status = "ready"
			task.WaitingReason = ""
			task.UpdatedAt = s.now()
			if err := tx.SaveTask(task, task.CurrentRevision); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil && outcomeErr == nil && question.Status == "resolved" {
		// WakeTask is replay-safe: it retains the answer observation and either
		// creates the exact continuation or returns its existing run.
		_, err = s.WakeTask(ctx, "question", questionID, "question_answer:"+answerRef)
	}
	return question, errors.Join(err, outcomeErr)
}

func validWakePredicate(predicate string) bool {
	if predicate == "event" {
		return true
	}
	if deadline, ok := strings.CutPrefix(predicate, "at:"); ok {
		_, err := time.Parse(time.RFC3339, deadline)
		return err == nil
	}
	return false
}

func (s *Service) YieldRun(ctx context.Context, runID, predicate, cursor, source, eventID, satisfiedBy string) (domtask.Wakeup, domexec.Run, error) {
	var wakeup domtask.Wakeup
	var continuation domexec.Run
	err := s.store.Write(ctx, func(tx *store.Tx) error {
		waitingReason := "external"
		if source == "question" {
			waitingReason = "question"
		}
		var err error
		wakeup, err = s.yieldRunInTx(tx, runID, predicate, cursor, source, eventID, waitingReason, "waiting for durable predicate: "+predicate)
		if err != nil {
			return err
		}
		if satisfiedBy == "" && predicate == "event" {
			if observed, observeErr := tx.WakeEvent(source, eventID); observeErr == nil {
				satisfiedBy = observed.SatisfiedBy
			} else if !errors.Is(observeErr, store.ErrNotFound) {
				return observeErr
			}
		}
		if satisfiedBy != "" {
			continuation, err = s.queueWakeInTx(tx, &wakeup, satisfiedBy)
			return err
		}
		return nil
	})
	return wakeup, continuation, err
}

// YieldForSubtasks suspends a parent task run after it returns normally from a
// turn that created one or more delegated child tasks, and immediately queues
// the parent continuation if all delegated children already settled.
func (s *Service) YieldForSubtasks(ctx context.Context, runID string, childTaskIDs []string) (domtask.Wakeup, domexec.Run, error) {
	var wakeup domtask.Wakeup
	var continuation domexec.Run
	normalized := normalizeChildTaskIDs(childTaskIDs)
	if len(normalized) == 0 {
		return wakeup, continuation, errorf("invalid_request", "subtask yield requires at least one child task")
	}
	cursorBytes, err := json.Marshal(normalized)
	if err != nil {
		return wakeup, continuation, err
	}
	err = s.store.Write(ctx, func(tx *store.Tx) error {
		var yieldErr error
		wakeup, yieldErr = s.yieldRunInTx(tx, runID, "event", string(cursorBytes), "subtasks", runID, "subtasks", "waiting for delegated subtasks")
		if yieldErr != nil {
			return yieldErr
		}
		settled, checkErr := allSubtasksSettled(tx, normalized)
		if checkErr != nil {
			return checkErr
		}
		if settled {
			continuation, yieldErr = s.queueWakeInTx(tx, &wakeup, "subtasks_settled")
			return yieldErr
		}
		return nil
	})
	return wakeup, continuation, err
}

func (s *Service) yieldRunInTx(tx *store.Tx, runID, predicate, cursor, source, eventID, waitingReason, stepError string) (domtask.Wakeup, error) {
	var wakeup domtask.Wakeup
	run, err := tx.Run(runID)
	if err != nil {
		return wakeup, err
	}
	if run.Status != "running" || run.TaskID == "" || source == "" || eventID == "" || !validWakePredicate(predicate) {
		return wakeup, errorf("conflict", "only a running task run can yield with a structured event or RFC3339 deadline predicate")
	}
	task, err := tx.Task(run.TaskID)
	if err != nil {
		return wakeup, err
	}
	if task.CurrentRunID != run.ID || task.CurrentRevision != run.TaskRevision || task.Status == "paused" || task.Status == "canceled" {
		return wakeup, errorf("authority_revoked", "run no longer owns the current task execution")
	}
	steps, err := tx.Steps(run.ID)
	if err != nil {
		return wakeup, err
	}
	running := []domexec.Step{}
	for _, step := range steps {
		if step.Status == "running" {
			running = append(running, step)
		}
	}
	if len(running) != 1 {
		return wakeup, errorf("conflict", "yield requires exactly one active invocation and no concurrent branch")
	}
	now := s.now()
	currentStep := running[0]
	currentStep.Status = "yielded"
	currentStep.Error = stepError
	if err := tx.SaveStep(currentStep); err != nil {
		return wakeup, err
	}
	if err := tx.AppendEvent(run.ID, currentStep.ID, currentStep.AgentID, "step_finished", currentStep); err != nil {
		return wakeup, err
	}
	attempts, err := tx.StepAttempts(currentStep.ID)
	if err != nil {
		return wakeup, err
	}
	for _, attempt := range attempts {
		if attempt.Status != "running" {
			continue
		}
		attempt.Status = "yielded"
		attempt.Error = currentStep.Error
		attempt.FinishedAt = now
		if err := tx.SaveAttempt(attempt); err != nil {
			return wakeup, err
		}
		if err := tx.AppendEvent(run.ID, attempt.StepID, "", "attempt_finished", attempt); err != nil {
			return wakeup, err
		}
	}
	messages, err := tx.Messages(run.ThreadID)
	if err != nil {
		return wakeup, err
	}
	for _, message := range messages {
		if message.RunID == run.ID && message.Status == "processing" {
			message.Status = "yielded"
			if err := tx.SaveMessage(message); err != nil {
				return wakeup, err
			}
			if err := tx.AppendEvent(run.ID, message.StepID, message.AgentID, "message_finished", message); err != nil {
				return wakeup, err
			}
		}
	}
	task.WaitGeneration++
	wakeup = domtask.Wakeup{
		ID: domid.NewID(), TaskID: task.ID, TaskRevision: task.CurrentRevision, WaitGeneration: task.WaitGeneration,
		Predicate: predicate, ObservationCursor: cursor, WakeSource: source, EventID: eventID,
		YieldedRunID: run.ID, Status: "pending", CreatedAt: now, UpdatedAt: now,
	}
	if err := tx.SaveWakeup(wakeup); err != nil {
		return wakeup, err
	}
	run.Status = "yielded"
	run.FinishedAt = now
	if err := tx.SaveRun(run); err != nil {
		return wakeup, err
	}
	if err := tx.TaskRunFinished(run); err != nil {
		return wakeup, err
	}
	task.Status = "waiting"
	task.WaitingReason = waitingReason
	if source == "question" {
		if q, qErr := tx.Question(eventID); qErr == nil {
			if err := tx.AppendEvent(run.ID, currentStep.ID, currentStep.AgentID, "question_opened", q); err != nil {
				return wakeup, err
			}
		}
	}
	if err := tx.AppendEvent(run.ID, "", "", "run_finished", run); err != nil {
		return wakeup, err
	}
	task.CurrentRunID = ""
	task.UpdatedAt = now
	if err := tx.SaveTask(task, task.CurrentRevision); err != nil {
		return wakeup, err
	}
	return wakeup, nil
}

// OnChildTaskSettled evaluates any pending subtask convergence barrier on the
// child task's parent and wakes the parent once all delegated children settle.
func (s *Service) OnChildTaskSettled(ctx context.Context, childTaskID, satisfiedBy string) (domexec.Run, error) {
	var continuation domexec.Run
	if childTaskID == "" {
		return continuation, nil
	}
	err := s.store.Write(ctx, func(tx *store.Tx) error {
		var err error
		continuation, err = s.OnChildTaskSettledInTx(tx, childTaskID, satisfiedBy)
		return err
	})
	return continuation, err
}

// OnChildTaskSettledInTx wakes the parent atomically with the final child state.
func (s *Service) OnChildTaskSettledInTx(tx *store.Tx, childTaskID, satisfiedBy string) (domexec.Run, error) {
	var continuation domexec.Run
	child, err := tx.Task(childTaskID)
	if errors.Is(err, store.ErrNotFound) || err != nil || child.ParentID == "" {
		return continuation, err
	}
	wakeups, err := tx.Wakeups(child.ParentID)
	if err != nil {
		return continuation, err
	}
	for i := range wakeups {
		wakeup := wakeups[i]
		if wakeup.Status != "pending" || wakeup.WakeSource != "subtasks" {
			continue
		}
		var childTaskIDs []string
		if json.Unmarshal([]byte(wakeup.ObservationCursor), &childTaskIDs) != nil || !slices.Contains(childTaskIDs, childTaskID) {
			continue
		}
		settled, err := allSubtasksSettled(tx, childTaskIDs)
		if err != nil {
			return continuation, err
		}
		if !settled {
			continue
		}
		reason := "all_subtasks_settled"
		if satisfiedBy != "" {
			reason += ":" + satisfiedBy
		}
		run, err := s.queueWakeInTx(tx, &wakeup, reason)
		if err != nil {
			return continuation, err
		}
		if run.ID != "" {
			continuation = run
		}
	}
	return continuation, nil
}

func normalizeChildTaskIDs(ids []string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id != "" && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

func allSubtasksSettled(tx *store.Tx, childTaskIDs []string) (bool, error) {
	children, err := tx.TaskSettlements(childTaskIDs)
	if err != nil {
		return false, err
	}
	for _, child := range children {
		if !canWakeParent(child) {
			return false, nil
		}
	}
	return true, nil
}

func canWakeParent(child store.TaskSettlement) bool {
	if child.Status == "completed" || child.Status == "canceled" {
		return true
	}
	if child.Status != "ready" || child.Running != 0 || child.RunRevision != child.CurrentRevision || child.RunGeneration != child.EvaluationGeneration {
		return false
	}
	return child.RunStatus == "succeeded" || child.RunStatus == "failed" || child.RunStatus == "canceled"
}

func (s *Service) WakeTask(ctx context.Context, source, eventID, satisfiedBy string) (domexec.Run, error) {
	var continuation domexec.Run
	if source == "" || eventID == "" || satisfiedBy == "" {
		return continuation, errorf("invalid_request", "wake event requires source, event ID and observation")
	}
	err := s.store.Write(ctx, func(tx *store.Tx) error {
		if err := tx.SaveWakeEvent(domtask.WakeEvent{WakeSource: source, EventID: eventID, SatisfiedBy: satisfiedBy, ObservedAt: s.now()}); err != nil {
			return err
		}
		observed, err := tx.WakeEvent(source, eventID)
		if err != nil {
			return err
		}
		wakeup, err := tx.WakeupBySourceEvent(source, eventID)
		if errors.Is(err, store.ErrNotFound) {
			// The event is durable; a later YieldRun consumes it in the same
			// transaction that registers the predicate.
			return nil
		}
		if err != nil {
			return err
		}
		if wakeup.Status != "pending" {
			if wakeup.ContinuationRunID != "" {
				continuation, err = tx.Run(wakeup.ContinuationRunID)
			}
			return err
		}
		continuation, err = s.queueWakeInTx(tx, &wakeup, observed.SatisfiedBy)
		return err
	})
	return continuation, err
}

// WakeDue scans durable predicates after restart; no in-memory timer is source
// of truth. Arbitrary model-written expressions are never evaluated here.
func (s *Service) WakeDue(ctx context.Context, now string) ([]domexec.Run, error) {
	continuations := []domexec.Run{}
	pending, err := func() ([]domtask.Wakeup, error) {
		var values []domtask.Wakeup
		err := s.store.Read(ctx, func(tx *store.Tx) error {
			var err error
			values, err = tx.PendingWakeups()
			return err
		})
		return values, err
	}()
	if err != nil {
		return nil, err
	}
	var errs []error
	for _, wakeup := range pending {
		deadline, ok := strings.CutPrefix(wakeup.Predicate, "at:")
		if !ok {
			continue
		}
		at, err := time.Parse(time.RFC3339, deadline)
		current, currentErr := time.Parse(time.RFC3339, now)
		if err != nil || currentErr != nil || at.After(current) {
			continue
		}
		var continuation domexec.Run
		err = s.store.Write(ctx, func(tx *store.Tx) error {
			current, err := tx.Wakeup(wakeup.ID)
			if err != nil {
				return err
			}
			if current.Status != "pending" {
				if current.ContinuationRunID != "" {
					continuation, err = tx.Run(current.ContinuationRunID)
				}
				return err
			}
			continuation, err = s.queueWakeInTx(tx, &current, "deadline:"+now)
			return err
		})
		if err != nil {
			errs = append(errs, err)
		} else if continuation.ID != "" {
			continuations = append(continuations, continuation)
		}
	}
	return continuations, errors.Join(errs...)
}

func (s *Service) queueWakeInTx(tx *store.Tx, wakeup *domtask.Wakeup, satisfiedBy string) (domexec.Run, error) {
	var continuation domexec.Run
	task, err := tx.Task(wakeup.TaskID)
	if err != nil {
		return continuation, err
	}
	if task.CurrentRevision != wakeup.TaskRevision || task.WaitGeneration != wakeup.WaitGeneration {
		wakeup.Status = "superseded"
		wakeup.UpdatedAt = s.now()
		return continuation, tx.SaveWakeup(*wakeup)
	}
	if task.Status == "paused" || task.Status == "canceled" {
		wakeup.Status = "canceled"
		wakeup.UpdatedAt = s.now()
		return continuation, tx.SaveWakeup(*wakeup)
	}
	effects, err := tx.Effects(task.ID)
	if err != nil {
		return continuation, err
	}
	for _, effect := range effects {
		if slices.Contains([]string{"executing", "partial", "uncertain"}, effect.Status) {
			return continuation, errorf("effect_outcome_uncertain", "pending effect prevents wake continuation")
		}
	}
	previous, err := tx.Run(wakeup.YieldedRunID)
	if err != nil {
		return continuation, err
	}
	if previous.TaskID != task.ID || previous.Status != "yielded" {
		return continuation, errorf("conflict", "wakeup is not bound to its yielded task run")
	}
	return s.queueContinuation(tx, task, previous, continuationRequest{
		key: "wakeup:" + wakeup.ID, digest: Digest(*wakeup), wakeup: wakeup, satisfiedBy: satisfiedBy,
		instruction: "continue from the durable work record after predicate: " + wakeup.Predicate,
	})
}

type continuationRequest struct {
	key, digest, instruction, satisfiedBy string
	wakeup                                *domtask.Wakeup
	report                                *domconv.Artifact
	verifyPR                              bool
	jointReview                           bool
}

// QueueReportReview checks one already delivered version. The existing owner
// routes it to another member through the ordinary handoff kernel. The entire
// continuation is read-only, with the original provider and skill bundle.
func (s *Service) QueueReportReview(tx *store.Tx, task domtask.Task, previous domexec.Run, ref domconv.ArtifactRef) (domexec.Run, error) {
	var none domexec.Run
	if previous.Status != "succeeded" || previous.TaskID != task.ID || previous.TaskRevision != task.CurrentRevision ||
		previous.EvaluationGeneration != task.EvaluationGeneration || previous.WriteBranch || previous.ExecutionRef != "" ||
		previous.Input.PlanOnly || task.Status != "ready" || task.CurrentRunID != "" || task.Automation == nil ||
		task.Automation.RunID != previous.ID || task.Automation.Phase != domtask.AutomationReview {
		return none, domid.ErrConflict
	}
	a, err := tx.Artifact(ref.ID, ref.Version)
	if err != nil {
		return none, err
	}
	if a.Type != "research_report" || a.RunID != previous.ID || a.ThreadID != task.ThreadID || len(a.SourceIDs) == 0 || a.AudienceMeta().IsRestricted() {
		return none, domid.ErrConflict
	}
	steps, err := tx.TaskEvaluationSteps(previous)
	if err != nil {
		return none, err
	}
	author := ""
	for _, step := range steps {
		if step.ID == a.StepID {
			author = step.AgentID
		}
	}
	available := false
	for _, candidate := range previous.Agents {
		if !candidate.Disabled && candidate.ID != task.OwnerMemberID && candidate.ID != author && candidate.ID != "" {
			available = true
		}
	}
	if !available || author == "" {
		return none, domid.ErrConflict
	}
	var recheck []string
	for _, step := range domexec.RequiredReviews(steps) {
		if !slices.Contains(recheck, step.AgentID) {
			recheck = append(recheck, step.AgentID)
		}
	}
	req := continuationRequest{
		key: "report-review:" + previous.ID, digest: Digest(ref), report: &a,
		instruction: fmt.Sprintf("Use handoff_task to arrange independent review (reviewer, critic or qa, never the author %s). Pass context_refs=[\"%s@%d\"]. Have them read this exact report with read_context (field artifact_json) and all cited originals with read_source, including all pages. Check each result, including limitations, against the user's criteria and submit_review_verdict with internal_report risk. An evidence-backed limitation may be a valid result. Never upgrade uncertainty to a positive claim. Do not publish a new version or take any external action. Only report a concrete disagreement or the concise result.", author, ref.ID, ref.Version),
	}
	if len(recheck) > 0 {
		req.instruction += " This revision must be rechecked by the same reviewers: " + strings.Join(recheck, ", ") + ". Verify prior blockers and new regressions against the revised report."
	}
	return s.queueContinuation(tx, task, previous, req)
}

// QueueCombinationReview uses the same budget, roster and skill version as
// the parent. No child author's self-review can approve the combination.
func (s *Service) QueueCombinationReview(tx *store.Tx, t domtask.Task, previous domexec.Run) (domexec.Run, error) {
	if t.ParentID != "" || t.Automation == nil || t.Automation.RunID != previous.ID || t.Automation.Phase != domtask.AutomationReview || t.Automation.Category != domtask.ScopeCombination || previous.ExecutionRef != "" || previous.Input.PlanOnly || previous.Status != "succeeded" || previous.TaskID != t.ID || previous.TaskRevision != t.CurrentRevision || previous.EvaluationGeneration != t.EvaluationGeneration || t.Status != "ready" || t.CurrentRunID != "" {
		return domexec.Run{}, domid.ErrConflict
	}
	return s.queueContinuation(tx, t, previous, continuationRequest{
		key: "joint-review:" + previous.ID, digest: t.Automation.GrantDigest, jointReview: true,
		instruction: "Use handoff_task with mode=relay (omit child IDs from context_refs) to ask an independent non-author (reviewer, critic or qa) to examine all affected repositories and the original user limits. Have them call verify_combination in dependency order and submit_review_verdict with combination risk. Check compatibility, partial failure, rollback and all criteria. Never invent missing integration coverage or issue a push.",
	})
}

// QueuePRReview routes the exact existing worktree through the ordinary
// review kernel. Reuse a known member, the original budget and skill bundle.
// No reviewer or successful test can be invented by a dispatcher.
func (s *Service) QueuePRReview(tx *store.Tx, task domtask.Task, previous domexec.Run) (domexec.Run, error) {
	var none domexec.Run
	if previous.Status != "succeeded" || !previous.InitialDelivery() || previous.Input.PlanOnly || previous.TaskID != task.ID ||
		previous.TaskRevision != task.CurrentRevision || previous.EvaluationGeneration != task.EvaluationGeneration ||
		!previous.WriteBranch || previous.ExecutionRef == "" || previous.StructuredDelivery == nil || task.PR == nil || task.PR.ExecutionID != previous.ExecutionRef ||
		task.PR.RunID != previous.ID || task.Status != "ready" || task.CurrentRunID != "" || task.Automation == nil ||
		task.Automation.RunID != previous.ID || task.Automation.Phase != domtask.AutomationReview {
		return none, domid.ErrConflict
	}
	steps, err := tx.TaskEvaluationSteps(previous)
	if err != nil {
		return none, err
	}
	authors := map[string]bool{task.OwnerMemberID: true, previous.StructuredDelivery.SubmittedBy: true}
	for _, step := range steps {
		if step.Status == "succeeded" && !step.ReadOnly && !domexec.IsIndependentReviewRole(step.Role) {
			authors[step.AgentID] = true
		}
	}
	if !slices.ContainsFunc(previous.Agents, func(a domws.Agent) bool { return !a.Disabled && a.ID != "" && !authors[a.ID] }) {
		return none, domid.ErrConflict
	}
	return s.queueContinuation(tx, task, previous, continuationRequest{
		key: "code-review:" + previous.ID, digest: Digest(task.PR), verifyPR: true,
		instruction: fmt.Sprintf("Use handoff_task with mode=relay for independent verification (reviewer, critic or qa, never the author %s). Check this exact change against the original request, including user limits. Fill missing evidence with run_test and submit_review_verdict with risk and criterion IDs. For a defect reproduce on the base, then verify on the candidate. Report only a real issue or the concise result. Do not push, merge or replace the delivery.", previous.StructuredDelivery.SubmittedBy),
	})
}

func (s *Service) queueContinuation(tx *store.Tx, task domtask.Task, previous domexec.Run, req continuationRequest) (domexec.Run, error) {
	var continuation domexec.Run
	member := domws.Agent{}
	for _, candidate := range previous.Agents {
		if candidate.ID == task.OwnerMemberID {
			member = candidate
		}
	}
	if member.ID == "" {
		return continuation, errorf("recipient_unavailable", "continuation has no current coordinator")
	}
	now := s.now()
	continuation = previous
	continuation.ID = domid.NewID()
	continuation.Status = "queued"
	continuation.TaskRevision = task.CurrentRevision
	continuation.Input.RetryOfRunID = ""
	continuation.RetryOfStepID = ""
	if previous.Input.RetryOfRunID != "" || previous.RetryOfStepID != "" {
		continuation.BudgetIssueID = ""
	}
	continuation.Routing = domexec.Routing{
		Decision:    "discuss",
		Targets:     []string{member.ID},
		Explanation: "交给任务负责人继续推进",
	}
	continuation.Method = ""
	continuation.CreatedAt = now
	continuation.StartedAt = ""
	continuation.FinishedAt = ""
	continuation.DeadlineAt = ""
	continuation.PolicyAdoptedAt = ""
	continuation.Error = ""
	continuation.FailureKind = ""
	continuation.Delivery = &domconv.Delivery{MessageIDs: []string{}, ArtifactRefs: []domconv.ArtifactRef{}}
	continuation.StructuredDelivery = nil
	continuation.ContinuedFromRun = previous.ID
	continuation.ExecutionRef = ""
	continuation.ExecutionRoot = ""
	continuation.AutomaticContinuation = true
	continuation.BudgetReserved = false
	continuation.BudgetStarted = false
	continuation.ProgressDigest = ""
	continuation.ProgressObserved = false
	continuation.ReservationReleaseReason = ""
	continuation.RecoveryCount = 0
	continuation.RecoveredAt = ""
	continuation.RecoveryNote = ""
	if len(previous.Agents) > 1 {
		agents := slices.Clone(previous.Agents)
		if !slices.ContainsFunc(agents, func(a domws.Agent) bool { return a.ID == member.ID }) {
			agents = append(agents, member)
		}
		continuation.Agents = agents
	} else {
		continuation.Agents = []domws.Agent{member}
	}
	continuation.CoordinatorID = member.ID
	if req.report != nil || req.verifyPR || req.jointReview {
		if member.Disabled {
			return continuation, domid.ErrConflict
		}
		continuation.TaskIntake = false
		continuation.TaskPromotionStepID, continuation.TaskPromotionDigest = "", ""
		continuation.OutputBaseline = nil
		continuation.TaskDirectory, continuation.ChangeStepID = "", ""
	}
	if req.jointReview {
		continuation.Input = domexec.RunInput{Message: "独立验证多仓库组合兼容与交付顺序", Targets: []string{member.ID}}
	}
	if req.verifyPR {
		continuation.Input = domexec.RunInput{Message: "独立复测本次交付", Targets: []string{member.ID}}
		continuation.StructuredDelivery = previous.StructuredDelivery
	}
	if a := req.report; a != nil {
		continuation.Input = domexec.RunInput{
			Message: "独立核对报告结论和原始材料", Targets: []string{member.ID}, ResearchScope: "given_sources",
			ArtifactRefs: []domconv.ArtifactRef{{ID: a.ID, Version: a.Version}}, SourceIDs: slices.Clone(a.SourceIDs),
		}
	}
	var parentBindingFound bool
	if b, err := tx.RunSkillBinding(previous.ID); err == nil {
		if previous.SkillBundleDigest != "" && previous.SkillBundleDigest != b.BundleDigest {
			return continuation, fmt.Errorf("%w: yielded run bundle digest mismatch for %s", skill.ErrBundleCorrupted, previous.ID)
		}
		resolved, loadErr := tx.LoadSkillBundle(b.BundleDigest)
		if loadErr != nil {
			return continuation, fmt.Errorf("%w: %v", skill.ErrBundleCorrupted, loadErr)
		}
		if _, verifyErr := skill.NewBoundView(resolved); verifyErr != nil {
			return continuation, verifyErr
		}
		parentBindingFound = true
		continuation.ChainRootRunID = b.ChainRootRunID
		continuation.SkillBundleDigest = b.BundleDigest
	} else if errors.Is(err, store.ErrNotFound) && previous.SkillBundleDigest != "" {
		return continuation, fmt.Errorf("%w: missing run_skill_bindings row for %s", skill.ErrBundleCorrupted, previous.ID)
	} else if !errors.Is(err, store.ErrNotFound) {
		return continuation, err
	}
	if err := s.perms.EnsureRunAuthorization(tx, &continuation, req.key); err != nil {
		return continuation, err
	}
	manifest, err := s.PrepareContextInTx(tx, task.ID, task.CurrentRevision, ContextHostInput(continuation))
	if err != nil {
		return continuation, err
	}
	taskView, err := s.taskInTx(tx, task.ID)
	if err != nil {
		return continuation, err
	}
	continuation.ContextRef = manifest.ID
	continuation.InputDigest = ContextInputDigest(taskView, manifest, req.key, continuation.Input)
	budgetExhausted := false
	if err := tx.ReserveTaskRun(&continuation); errors.Is(err, domid.ErrBudgetExhausted) {
		// The answer remains authoritative. Keep an unreserved continuation queued
		// so expanding the existing account resumes it instead of losing the answer.
		budgetExhausted = true
	} else if err != nil {
		return continuation, err
	}
	if err := tx.InsertRun(continuation, req.key, req.digest); err != nil {
		return continuation, err
	}
	if parentBindingFound {
		if _, _, err := tx.InheritRunSkillBundle(previous.ID, continuation.ID); err != nil {
			return continuation, err
		}
	}
	if err := tx.SaveStep(domexec.Step{
		ID: domid.NewID(), RunID: continuation.ID, AgentID: member.ID, AgentName: member.DisplayName,
		Role: "responder", Instruction: req.instruction, ReadOnly: req.report != nil,
		Status: "pending",
	}); err != nil {
		return continuation, err
	}
	if wakeup := req.wakeup; wakeup != nil {
		wakeup.Status = "consumed"
		wakeup.SatisfiedBy = req.satisfiedBy
		wakeup.ContinuationRunID = continuation.ID
		wakeup.UpdatedAt = now
		if err := tx.SaveWakeup(*wakeup); err != nil {
			return continuation, err
		}
	} else {
		task.Automation.RunID = continuation.ID
		task.Automation.ReviewAttempted = true
		task.Automation.NextCheckAt = ""
	}
	if budgetExhausted {
		return continuation, s.WaitForTaskLimitInTx(tx, task, "budget")
	}
	task.Status = "ready"
	task.WaitingReason = ""
	task.UpdatedAt = now
	return continuation, tx.SaveTask(task, task.CurrentRevision)
}
