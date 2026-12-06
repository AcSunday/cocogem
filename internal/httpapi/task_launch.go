package httpapi

import (
	"context"
	"errors"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"net/http"
	"slices"
	"strings"
)

func (s *Server) startProjectTask(rw http.ResponseWriter, r *http.Request) {
	run, err := s.startTaskRun(r.Context(), r.PathValue("id"))
	if err != nil {
		respond(rw, r, nil, err)
		return
	}
	writeJSON(rw, http.StatusAccepted, run)
}

// Launch is once per task. Opening or retrying this endpoint returns the same
// execution, including a failed/uncertain one, instead of replaying its effects.
func (s *Server) startTaskRun(ctx context.Context, taskID string) (domexec.Run, error) {
	executors := s.refreshExecutors(ctx)
	var run domexec.Run
	err := s.store.Write(ctx, func(tx *store.Tx) error {
		task, err := tx.Task(taskID)
		if err != nil {
			return err
		}
		if previous, err := tx.LatestTaskRun(task.ID); err == nil {
			run = previous
			return nil
		} else if !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if task.Status != "ready" && task.Status != "draft" {
			return &RequestError{409, "task_not_ready", "请先恢复任务，再开始执行"}
		}
		if !s.modelConfigured(executors) {
			return &RequestError{503, "model_unavailable", "没有可用的本机 CLI，请检查现有连接配置"}
		}
		agents, err := tx.Agents(task.WorkspaceID)
		if err != nil {
			return err
		}
		settings, err := tx.Settings()
		if err != nil {
			return err
		}
		var th domconv.Thread
		if task.ThreadID == "" {
			revision, err := tx.TaskRevision(task.ID, task.CurrentRevision)
			if err != nil {
				return err
			}
			title := task.Title
			if title == "" {
				title = strings.SplitN(revision.Goal, "\n", 2)[0]
				title = string([]rune(title)[:min(100, len([]rune(title)))])
			}
			th = domconv.Thread{ID: domid.NewID(), WorkspaceID: task.WorkspaceID, TaskID: task.ID, ContinuityScopeID: task.ContinuityScopeID, Title: title, CoordinatorID: task.OwnerMemberID, Revision: 1, UpdatedAt: domid.Now(), Internal: task.ParentID != ""}
			applyThreadDefaults(&th, agents, settings)
			if !slices.Contains(th.AgentIDs, th.CoordinatorID) {
				th.AgentIDs = append([]string{th.CoordinatorID}, th.AgentIDs...)
			}
			if err := validateThread(th, agents); err != nil {
				return err
			}
			if err := tx.SaveThread(th); err != nil {
				return err
			}
			task.ThreadID, task.UpdatedAt = th.ID, domid.Now()
			if task.Status == "draft" {
				task.Status = "ready"
			}
			if err := tx.SaveTask(task, task.CurrentRevision); err != nil {
				return err
			}
		} else {
			th, err = tx.Thread(task.ThreadID)
			if err != nil {
				return err
			}
			if th.TaskID != task.ID {
				return domid.ErrConflict
			}
		}
		revision, err := tx.TaskRevision(task.ID, task.CurrentRevision)
		if err != nil {
			return err
		}
		in := domexec.RunInput{Message: revision.Goal, Targets: []string{th.CoordinatorID}, ResearchScope: "auto"}
		route := domexec.Routing{Decision: "discuss", Targets: []string{th.CoordinatorID}, Explanation: "交给任务负责人推进"}
		run, err = s.queueRunInTx(tx, th, in, route, "task-launch-"+task.ID, digest(in))
		return err
	})
	return run, err
}
