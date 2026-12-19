package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/AcSunday/cocogem/internal/app/engine"
	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/worktree"

	// TaskList and the other list contracts remain stable as project views grow.
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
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
	roots := []string{}
	candidates := []domexec.WorkspaceExecution{}
	if err := s.store.Read(r.Context(), func(tx *store.Tx) error {
		seen := map[string]bool{}
		for _, taskID := range in.TaskIDs {
			task, err := tx.Task(taskID)
			if err != nil {
				continue
			}
			workspace, err := tx.Workspace(task.WorkspaceID)
			if err == nil && workspace.Root != "" && !seen[workspace.Root] {
				seen[workspace.Root] = true
				roots = append(roots, workspace.Root)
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
	var checkAlive func(context.Context, string) (bool, error)
	if s.engine != nil {
		checkAlive = s.engine.OwnedProcessAlive
	}
	value, err := s.tasks.PermanentDeleteTasks(r.Context(), in.TaskIDs, checkAlive)
	if err == nil && s.engine != nil {
		// A permanently deleted task must not leave a candidate directory or an
		// exchange area behind, even though its rows are already gone.
		if releaseErr := s.engine.ReleaseDeletedTaskExecutions(r.Context(), candidates, in.TaskIDs, roots); releaseErr != nil {
			slog.Error("release task executions failed", "tasks", in.TaskIDs, "error", releaseErr)
		}
	}
	respond(rw, r, value, err)
}

func acceptanceCommitMessage(view tasksvc.TaskView) string {
	subject := strings.TrimSpace(view.Task.Title)
	if subject == "" {
		subject = strings.TrimSpace(view.Revision.Goal)
	}
	if nl := strings.IndexAny(subject, "\r\n"); nl >= 0 {
		subject = strings.TrimSpace(subject[:nl])
	}
	if runes := []rune(subject); len(runes) > 72 {
		subject = strings.TrimSpace(string(runes[:72]))
	}
	if subject == "" {
		shortID := view.Task.ID
		if len(shortID) > 8 {
			shortID = shortID[:8]
		}
		subject = "Apply accepted task " + shortID
	}
	return subject + "\n\nCocogem-Task: " + view.Task.ID
}

func (s *Server) completeProjectTask(rw http.ResponseWriter, r *http.Request) {
	var in tasksvc.RecordCompletionInput
	if !decode(rw, r, &in) {
		return
	}
	taskID := r.PathValue("id")
	willAccept, view, err := s.tasks.ValidateCompletion(r.Context(), taskID, in)
	if err != nil {
		respond(rw, r, nil, err)
		return
	}
	var delivery *domtask.CompletionDelivery
	if willAccept && in.EvidenceProducer == "human_confirmed" && s.engine != nil {
		settings, settingsErr := s.tasks.Settings(r.Context())
		if settingsErr != nil {
			respond(rw, r, nil, settingsErr)
			return
		}
		var ws domws.Workspace
		if wsErr := s.store.Read(r.Context(), func(tx *store.Tx) error {
			var err error
			ws, err = tx.Workspace(view.Task.WorkspaceID)
			return err
		}); wsErr != nil {
			respond(rw, r, nil, wsErr)
			return
		}
		if ws.PRModeConfigured() {
			effectivePolicy, polErr := domws.ResolvePRDeliveryPolicy(settings.EffectivePRDeliveryPolicy(), ws.PRDeliveryOverride)
			if polErr != nil {
				effectivePolicy = domws.DefaultPRDeliveryPolicy()
			}
			action := effectivePolicy.OnAcceptAction
			if in.AcceptAction != "" {
				action = in.AcceptAction
			}
			prDelivery, prErr := s.engine.FinalizeAcceptedPR(r.Context(), taskID, action, effectivePolicy.MergeStrategy)
			if prErr != nil {
				slog.Warn("PR post-acceptance action returned error (acceptance preserved)", "task_id", taskID, "action", action, "error", prErr)
				if prDelivery == nil {
					prDelivery = &domtask.CompletionDelivery{Action: action, PRMergeError: prErr.Error()}
				}
			}
			delivery = prDelivery
		} else if view.Task.ThreadID != "" && settings.EffectiveAutoApplyOnAccept() {
			batch, applyErr := s.engine.ApplyThreadCandidates(r.Context(), view.Task.ThreadID)
			if applyErr != nil {
				if errors.Is(applyErr, worktree.ErrApplyConflict) {
					writeError(rw, r, 409, "candidate_conflict", "验收前自动应用变更失败：项目目录中的相关文件已被外部修改，请先处理冲突或导出分支后再验收："+applyErr.Error())
					return
				}
				if errors.Is(applyErr, domid.ErrConflict) {
					writeError(rw, r, 409, "candidate_locked", "验收前自动应用变更失败：当前仍有运行中的执行占用工作区，请等待结束后再验收："+applyErr.Error())
					return
				}
				respond(rw, r, nil, applyErr)
				return
			}
			if batch.TotalFiles > 0 {
				delivery = &domtask.CompletionDelivery{AppliedFiles: batch.TotalFiles}
				if settings.EffectiveAutoCommitOnAccept() {
					sha, commitErr := s.engine.CommitAppliedBatch(r.Context(), batch, acceptanceCommitMessage(view))
					if commitErr != nil {
						slog.Warn("auto-commit after task acceptance failed", "task_id", taskID, "error", commitErr)
						delivery.CommitError = commitErr.Error()
					} else if sha != "" {
						delivery.CommitSHA = sha
					}
				}
			}
		}
	}
	value, err := s.tasks.RecordCompletionWithDelivery(r.Context(), taskID, in, delivery)
	respond(rw, r, value, err)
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
		Title: in.Title,
		Body:  in.Body,
		Draft: in.Draft,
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

type QuestionAnswerInput struct {
	Answer    string `json:"answer"`
	AnswerRef string `json:"answer_ref"`
}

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
	value, err := s.tasks.AnswerQuestion(r.Context(), r.PathValue("id"), r.PathValue("questionID"), in.Answer, in.AnswerRef, expected)
	respond(rw, r, value, err)
}
