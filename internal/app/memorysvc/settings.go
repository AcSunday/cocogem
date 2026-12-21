package memorysvc

import (
	"context"
	"errors"

	"github.com/AcSunday/cocogem/internal/domain/memory"
	"github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func (s *Service) WorkspaceSettings(ctx context.Context, workspaceID string) (memory.LearningSettings, error) {
	var out memory.LearningSettings
	err := s.db.Read(ctx, func(tx *sqlite.Tx) error {
		if _, err := tx.Workspace(workspaceID); err != nil {
			return err
		}
		var err error
		out, err = tx.WorkspaceLearningSettings(workspaceID)
		return err
	})
	return out, err
}

func (s *Service) UpdateWorkspaceSettings(ctx context.Context, workspaceID string, in memory.LearningSettings) (memory.LearningSettings, error) {
	if in.ReflectionDailyBudget < 0 || in.ReflectionDailyBudget > memory.MaxReflectionDailyBudget {
		return memory.LearningSettings{}, errors.New("每日反思上限必须在 0 到 100 之间")
	}
	err := s.db.Write(ctx, func(tx *sqlite.Tx) error {
		return tx.SetWorkspaceLearningSettings(workspaceID, in)
	})
	if err != nil {
		return memory.LearningSettings{}, err
	}
	return in, nil
}
