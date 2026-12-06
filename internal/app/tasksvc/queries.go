package tasksvc

import (
	"context"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func (s *Service) Questions(ctx context.Context, taskID string) ([]domtask.Question, error) {
	var items []domtask.Question
	err := s.store.Read(ctx, func(tx *store.Tx) error {
		var err error
		items, err = tx.Questions(taskID)
		return err
	})
	return items, err
}
