package tasksvc

import (
	"slices"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// BindRunTask freezes the current objective without treating every follow-up
// question as a replacement goal. Explicit revisions and pending inbox items
// keep their existing versioned application path.
func (s *Service) BindRunTask(tx *store.Tx, th domconv.Thread, in domexec.RunInput, messageID, runID string) (TaskView, error) {
	if th.TaskID == "" {
		return s.EnsureThreadTask(tx, th, in, messageID, runID)
	}
	view, err := s.taskInTx(tx, th.TaskID)
	if err != nil {
		return TaskView{}, err
	}
	// A follow-up message on a completed task always reactivates it into a new
	// revision and evaluation generation rather than staying stuck as completed.
	if view.Task.Status == "completed" {
		return s.EnsureThreadTask(tx, th, in, messageID, runID)
	}
	if !slices.Contains(view.Revision.AllowedActions, "write") {
		return s.EnsureThreadTask(tx, th, in, messageID, runID)
	}
	items, err := tx.Inbox(th.TaskID)
	if err != nil {
		return TaskView{}, err
	}
	for _, item := range items {
		if item.Status == "pending" {
			return s.EnsureThreadTask(tx, th, in, messageID, runID)
		}
	}
	return view, nil
}
