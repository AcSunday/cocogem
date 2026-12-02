package project

import (
	"context"

	"github.com/AcSunday/cocogem/internal/store"
	w "github.com/AcSunday/cocogem/internal/workspace"
)

func (s *Service) Questions(ctx context.Context, taskID string) ([]w.Question, error) {
	var items []w.Question
	err := s.store.Read(ctx, func(tx *store.Tx) error {
		var err error
		items, err = tx.Questions(taskID)
		return err
	})
	return items, err
}
