package httpapi

import (
	"errors"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"net/http"
)

func (s *Server) threads(rw http.ResponseWriter, r *http.Request) {
	var threads []domconv.Thread
	err := s.store.Read(r.Context(), func(tx *store.Tx) error {
		if _, err := tx.Workspace(r.PathValue("id")); err != nil {
			return err
		}
		var err error
		threads, err = tx.Threads(r.PathValue("id"))
		return err
	})
	if err != nil {
		respond(rw, r, nil, err)
		return
	}
	page, err := paginate(r, threads)
	respond(rw, r, page, err)
}

func (s *Server) createThread(rw http.ResponseWriter, r *http.Request) {
	var th domconv.Thread
	if !decode(rw, r, &th) {
		return
	}
	created, err := s.tasks.CreateThread(r.Context(), r.PathValue("id"), th)
	respond(rw, r, created, err)
}

func (s *Server) updateThread(rw http.ResponseWriter, r *http.Request) {
	var in ThreadUpdate
	if !decode(rw, r, &in) {
		return
	}
	th, err := s.tasks.UpdateThread(r.Context(), r.PathValue("id"), r.Header.Get("If-Match"), in.Title, in.AgentIDs, in.CoordinatorID)
	respond(rw, r, th, err)
}

// backfillMessageModels exposes the requested model for legacy messages that
// predate per-message attempt snapshots. The run roster is frozen, so this
// never guesses a retry attempt and never claims the model was resolved.
func backfillMessageModels(messages []domconv.Message, runs []domexec.Run) {
	type rosterEntry struct {
		count int
		model string
	}
	rosters := make(map[string]map[string]rosterEntry, len(runs))
	for _, run := range runs {
		roster := make(map[string]rosterEntry, len(run.Agents))
		for _, agent := range run.Agents {
			entry := roster[agent.ID]
			entry.count++
			entry.model = agent.Model
			roster[agent.ID] = entry
		}
		rosters[run.ID] = roster
	}
	for i := range messages {
		message := &messages[i]
		if message.Role == "user" || message.Model != "" || message.ResolvedModel != "" {
			continue
		}
		if entry := rosters[message.RunID][message.AgentID]; entry.count == 1 {
			message.Model = entry.model
		}
	}
}

func (s *Server) thread(rw http.ResponseWriter, r *http.Request) {
	limit, err := queryLimit(r, store.DefaultMessagePage, store.MaxMessagePage)
	if err != nil {
		respond(rw, r, nil, err)
		return
	}
	var view ThreadView
	err = s.store.Read(r.Context(), func(tx *store.Tx) error {
		var err error
		view.Thread, err = tx.Thread(r.PathValue("id"))
		if err != nil {
			return err
		}
		page, err := tx.PagedMessages(view.Thread.ID, r.URL.Query().Get("cursor"), limit)
		if err != nil {
			return err
		}
		view.Messages = Page[domconv.Message]{Items: page.Items, NextCursor: page.NextCursor}
		view.Runs, err = tx.Runs(view.Thread.ID)
		if err != nil {
			return err
		}
		backfillMessageModels(view.Messages.Items, view.Runs)
		view.Sources, err = tx.SourceMetadata(view.Thread.ID)
		if err != nil {
			return err
		}
		view.OpenQuestions, err = collectThreadOpenQuestions(tx, view.Thread)
		return err
	})
	if errors.Is(err, store.ErrInvalidCursor) {
		writeError(rw, r, 400, "invalid_cursor", "分页 cursor 无效")
		return
	}
	respond(rw, r, view, err)
}

func collectThreadOpenQuestions(tx *store.Tx, th domconv.Thread) ([]domtask.Question, error) {
	tasks, err := tx.Tasks(th.WorkspaceID)
	if err != nil {
		return nil, err
	}
	targetTaskIDs := []string{}
	seenTask := map[string]bool{}
	addTask := func(id string) {
		if id == "" || seenTask[id] {
			return
		}
		seenTask[id] = true
		targetTaskIDs = append(targetTaskIDs, id)
	}
	addTask(th.TaskID)
	for _, task := range tasks {
		if task.ThreadID == th.ID || (th.TaskID != "" && (task.RootTaskID == th.TaskID || task.ParentID == th.TaskID || task.ID == th.TaskID)) {
			addTask(task.ID)
		}
	}
	if len(targetTaskIDs) == 0 {
		return nil, nil
	}
	seenQ := map[string]bool{}
	out := []domtask.Question{}
	for _, taskID := range targetTaskIDs {
		questions, err := tx.OpenQuestionsForTask(taskID)
		if err != nil {
			return nil, err
		}
		for _, q := range questions {
			if seenQ[q.ID] {
				continue
			}
			seenQ[q.ID] = true
			out = append(out, q)
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}
