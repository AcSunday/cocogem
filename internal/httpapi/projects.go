package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/AcSunday/cocogem/internal/app/engine"
	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	"github.com/AcSunday/cocogem/internal/httpapi/dto"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/worktree"

	// TaskList and the other list contracts remain stable as project views grow.
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
)

type TaskList struct {
	Items []tasksvc.TaskView `json:"items"`
}

type TaskActionInput struct {
	Action    string `json:"action"`
	RequestID string `json:"request_id"`
}

type TaskBudgetInput struct {
	Policy domtask.BudgetPolicy `json:"policy"`
}

type TaskDeleteInput struct {
	TaskIDs []string `json:"task_ids"`
}

func (s *Server) projectTaskBoard(rw http.ResponseWriter, r *http.Request) {
	value, err := s.tasks.TaskBoard(r.Context())
	respond(rw, r, value, err)
}

func (s *Server) projectOverview(rw http.ResponseWriter, r *http.Request) {
	value, err := s.tasks.ProjectOverview(r.Context(), r.PathValue("id"))
	respond(rw, r, value, err)
}

func (s *Server) projectTasks(rw http.ResponseWriter, r *http.Request) {
	items, err := s.tasks.Tasks(r.Context(), r.PathValue("id"))
	respond(rw, r, TaskList{Items: items}, err)
}

func (s *Server) createProjectTask(rw http.ResponseWriter, r *http.Request) {
	var in tasksvc.CreateTaskInput
	if !decode(rw, r, &in) {
		return
	}
	in.WorkspaceID = r.PathValue("id")
	in.AcceptedBy = "user"
	if in.SourceMessageID == "" {
		in.SourceMessageID = in.RequestID
	}
	value, err := s.tasks.CreateUserTask(r.Context(), in)
	respond(rw, r, value, err)
}

func (s *Server) projectTask(rw http.ResponseWriter, r *http.Request) {
	value, err := s.tasks.Task(r.Context(), r.PathValue("id"))
	respond(rw, r, value, err)
}

func (s *Server) deleteProjectTasks(rw http.ResponseWriter, r *http.Request) {
	var in TaskDeleteInput
	if !decode(rw, r, &in) {
		return
	}
	// Capture the derived directories before the rows disappear: once the task
	// aggregate is deleted there is no longer a record naming its workfolder.
	candidates := []domexec.WorkspaceExecution{}
	if err := s.store.Read(r.Context(), func(tx *store.Tx) error {
		for _, taskID := range in.TaskIDs {
			task, err := tx.Task(taskID)
			if err != nil {
				continue
			}
			scopeID := task.ContinuityScopeID
			if scopeID == "" {
				scopeID = tx.ResolveContinuityScope(task.ThreadID, task.ID)
			}
			items, err := tx.ScopeExecutions(scopeID)
			if err != nil {
				return err
			}
			candidates = append(candidates, items...)
		}
		return nil
	}); err != nil {
		respond(rw, r, nil, err)
		return
	}
	value, err := s.tasks.PermanentDeleteTasks(r.Context(), in.TaskIDs)
	if err == nil && s.engine != nil {
		// A permanently deleted task must not leave a candidate directory or an
		// exchange area behind, even though its rows are already gone.
		if releaseErr := s.engine.ReleaseDeletedTaskExecutions(r.Context(), candidates, in.TaskIDs); releaseErr != nil {
			slog.Error("release task executions failed", "tasks", in.TaskIDs, "error", releaseErr)
		}
	}
	respond(rw, r, value, err)
}

func (s *Server) completeProjectTask(rw http.ResponseWriter, r *http.Request) {
	var in tasksvc.RecordCompletionInput
	if !decode(rw, r, &in) {
		return
	}
	taskID := r.PathValue("id")
	var value domtask.CompletionRecord
	var err error
	if s.engine != nil {
		value, err = s.engine.CompleteTask(r.Context(), taskID, in)
	} else {
		value, err = s.tasks.RecordCompletion(r.Context(), taskID, in)
	}
	if errors.Is(err, worktree.ErrApplyConflict) {
		writeError(rw, r, http.StatusConflict, "candidate_conflict", "文件已变化，已保留本地工作。请核对后再验收。")
		return
	}
	respond(rw, r, value, err)
}

func (s *Server) retryDelivery(rw http.ResponseWriter, r *http.Request) {
	var in RetryDeliveryInput
	if !decode(rw, r, &in) {
		return
	}
	if s.engine == nil {
		respond(rw, r, nil, &RequestError{Status: http.StatusServiceUnavailable, Code: "capability_unavailable", Message: "合并需要执行引擎"})
		return
	}
	record, err := s.engine.RetryDelivery(r.Context(), r.PathValue("id"), in.CompletionID, in.DeliveryVersion, in.Sequence)
	respond(rw, r, record, err)
}

func (s *Server) updateTaskPRDraft(rw http.ResponseWriter, r *http.Request) {
	expected, err := tasksvc.ParseRevision(r.Header.Get("If-Match"))
	if err != nil {
		respond(rw, r, nil, err)
		return
	}
	var in tasksvc.UpdateTaskPRDraftInput
	if !decode(rw, r, &in) {
		return
	}
	value, err := s.tasks.UpdateTaskPRDraft(r.Context(), r.PathValue("id"), expected, in)
	respond(rw, r, value, err)
}

func (s *Server) pushTaskPR(rw http.ResponseWriter, r *http.Request) {
	var in TaskPRPushInput
	if !decode(rw, r, &in) {
		return
	}
	if s.engine == nil {
		respond(rw, r, nil, &RequestError{Status: http.StatusServiceUnavailable, Code: "capability_unavailable", Message: "推送 PR 需要执行引擎"})
		return
	}
	state, err := s.engine.PushTaskPR(r.Context(), r.PathValue("id"), &engine.PushTaskPROptions{
		ExpectedHead: in.ExpectedHead,
		Title:        in.Title,
		Body:         in.Body,
		Draft:        in.Draft,
	})
	if err != nil {
		if errors.Is(err, domid.ErrConflict) || errors.Is(err, store.ErrNotFound) {
			respond(rw, r, nil, err)
			return
		}
		writeError(rw, r, http.StatusBadGateway, "pr_push_failed", err.Error())
		return
	}
	respond(rw, r, state, nil)
}

func (s *Server) projectTaskAction(rw http.ResponseWriter, r *http.Request) {
	var in TaskActionInput
	if !decode(rw, r, &in) {
		return
	}
	if in.Action == "start" {
		if _, err := s.startTaskRun(r.Context(), r.PathValue("id")); err != nil {
			respond(rw, r, nil, err)
			return
		}
		value, err := s.tasks.Task(r.Context(), r.PathValue("id"))
		respond(rw, r, value.Task, err)
		return
	}
	value, replayed, err := s.tasks.TaskActionWithReplay(r.Context(), r.PathValue("id"), in.Action, in.RequestID)
	if err == nil && !replayed && (in.Action == "pause" || in.Action == "cancel") && s.engine != nil {
		// Replay of an already committed action must not stop newer work. A new
		// pause/cancel always advances the root's control epoch.
		if in.Action == "pause" {
			err = s.engine.PauseTask(context.WithoutCancel(r.Context()), r.PathValue("id"))
		} else {
			err = s.engine.CancelTask(context.WithoutCancel(r.Context()), r.PathValue("id"))
		}
	}
	respond(rw, r, value, err)
}

func (s *Server) projectTaskBudget(rw http.ResponseWriter, r *http.Request) {
	view, err := s.tasks.Task(r.Context(), r.PathValue("id"))
	respond(rw, r, view.Budget, err)
}

func (s *Server) adjustProjectTaskBudget(rw http.ResponseWriter, r *http.Request) {
	expected, err := tasksvc.ParseRevision(r.Header.Get("If-Match"))
	if err != nil {
		respond(rw, r, nil, err)
		return
	}
	var in TaskBudgetInput
	if !decode(rw, r, &in) {
		return
	}
	value, err := s.tasks.AdjustBudget(r.Context(), r.PathValue("id"), expected, in.Policy)
	respond(rw, r, value, err)
}

func (s *Server) submitTaskInbox(rw http.ResponseWriter, r *http.Request) {
	var in tasksvc.SubmitInboxInput
	if !decode(rw, r, &in) {
		return
	}
	value, err := s.tasks.SubmitInbox(r.Context(), r.PathValue("id"), in)
	respond(rw, r, value, err)
}

type QuestionList struct {
	Items []domtask.Question `json:"items"`
}

type QuestionAnswerInput = dto.QuestionAnswerInput

func (s *Server) taskQuestions(rw http.ResponseWriter, r *http.Request) {
	items, err := s.tasks.Questions(r.Context(), r.PathValue("id"))
	respond(rw, r, QuestionList{Items: items}, err)
}

func (s *Server) answerTaskQuestion(rw http.ResponseWriter, r *http.Request) {
	expected, err := tasksvc.ParseRevision(r.Header.Get("If-Match"))
	if err != nil {
		respond(rw, r, nil, err)
		return
	}
	var in QuestionAnswerInput
	if !decode(rw, r, &in) {
		return
	}
	value, err := s.tasks.AnswerTimedQuestion(r.Context(), r.PathValue("id"), r.PathValue("questionID"), in.Answer, in.AnswerRef, expected, in.DecisionActiveMS)
	respond(rw, r, value, err)
}

func (s *Server) checkDelivery(rw http.ResponseWriter, r *http.Request) {
	var in dto.DeliveryFeedbackInput
	if !decode(rw, r, &in) {
		return
	}
	record, err := s.tasks.CheckDelivery(r.Context(), r.PathValue("id"), in.CompletionID, in.Outcome, in.Note, in.ExpectedVersion)
	respond(rw, r, record, err)
}
