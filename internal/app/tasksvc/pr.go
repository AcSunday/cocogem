package tasksvc

import (
	"context"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"strings"
	"unicode/utf8"
)

// UpdateTaskPRDraftInput edits a task's PR draft title, body, and draft flag.
type UpdateTaskPRDraftInput struct {
	ExpectedHead string `json:"expected_head,omitempty"`
	Title        string `json:"title"`
	Body         string `json:"body"`
	Draft        *bool  `json:"draft,omitempty"`
}

// UpdateTaskPRDraft updates the user-editable PR draft on a task under task
// revision CAS without advancing the goal revision.
func (s *Service) UpdateTaskPRDraft(ctx context.Context, taskID string, expectedRevision int, in UpdateTaskPRDraftInput) (domtask.TaskPRState, error) {
	if strings.ContainsAny(in.Title, "\r\n") {
		return domtask.TaskPRState{}, errorf("invalid_request", "PR title must be single-line without newlines")
	}
	title := strings.TrimSpace(in.Title)
	if title == "" || utf8.RuneCountInString(title) > 200 {
		return domtask.TaskPRState{}, errorf("invalid_request", "PR title must contain 1 to 200 characters")
	}
	if len(in.Body) > 64<<10 {
		return domtask.TaskPRState{}, errorf("invalid_request", "PR body exceeds 64 KiB limit")
	}
	var result domtask.TaskPRState
	err := s.store.Write(ctx, func(tx *store.Tx) error {
		task, err := tx.Task(taskID)
		if err != nil {
			return err
		}
		if expectedRevision > 0 && task.CurrentRevision != expectedRevision {
			return errorf("revision_conflict", "task revision changed; reload before editing PR draft")
		}
		if task.PR == nil {
			return errorf("conflict", "task has no PR draft yet")
		}
		if (in.ExpectedHead != "" || task.ChangeTarget != nil) && in.ExpectedHead != task.PR.HeadCommitSHA {
			return errorf("revision_conflict", "PR version changed; reload before editing")
		}
		if task.PR.Status == domtask.PRStatusMerged {
			return errorf("conflict", "merged PR draft cannot be edited")
		}
		now := s.now()
		if task.PR.Draft == nil {
			task.PR.Draft = &domtask.TaskPRDraft{GeneratedAt: now}
		}
		task.PR.Draft.Title = title
		task.PR.Draft.Body = in.Body
		if in.Draft != nil {
			task.PR.Draft.Draft = *in.Draft
		}
		task.PR.Draft.UserEdited = true
		task.PR.Draft.UpdatedAt = now
		task.PR.UpdatedAt = now
		task.UpdatedAt = now
		if err := tx.SaveTask(task, task.CurrentRevision); err != nil {
			return err
		}
		result = *task.PR
		return nil
	})
	return result, err
}
