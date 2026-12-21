package memorysvc

import (
	"context"

	"github.com/AcSunday/cocogem/internal/domain/memory"
	"github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func (s *Service) WorkspaceSettings(ctx context.Context, workspaceID string) (memory.LearningSettings, error) {
	var out memory.LearningSettings
	err := s.db.Read(ctx, func(tx *sqlite.Tx) error {
		if _, err := tx.Workspace(workspaceID); err != nil {
			return err
		}
		enabled, err := tx.WorkspaceMemoryEnabled(workspaceID)
		if err != nil {
			return err
		}
		out.MemoryEnabled = enabled
		return nil
	})
	return out, err
}

func (s *Service) UpdateWorkspaceSettings(ctx context.Context, workspaceID string, in memory.LearningSettings) (memory.LearningSettings, error) {
	err := s.db.Write(ctx, func(tx *sqlite.Tx) error {
		return tx.SetWorkspaceMemoryEnabled(workspaceID, in.MemoryEnabled)
	})
	if err != nil {
		return memory.LearningSettings{}, err
	}
	return in, nil
}
