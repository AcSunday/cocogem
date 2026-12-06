package tasksvc

import (
	"context"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// Tasks returns durable work without expanding message or source bodies.
func (s *Service) Tasks(ctx context.Context, workspaceID string) ([]TaskView, error) {
	views := []TaskView{}
	err := s.store.Read(ctx, func(tx *store.Tx) error {
		if _, err := tx.Workspace(workspaceID); err != nil {
			return err
		}
		var err error
		views, _, err = batchTaskViewsForWorkspace(tx, workspaceID)
		return err
	})
	return views, err
}

// Revisions returns immutable accepted goals, newest first.
func (s *Service) Revisions(ctx context.Context, taskID string) ([]domtask.TaskRevision, error) {
	var revisions []domtask.TaskRevision
	err := s.store.Read(ctx, func(tx *store.Tx) error {
		if _, err := tx.Task(taskID); err != nil {
			return err
		}
		var err error
		revisions, err = tx.TaskRevisions(taskID)
		return err
	})
	return revisions, err
}

// Dependencies returns only edges whose consumer belongs to the requested task's workspace.
func (s *Service) Dependencies(ctx context.Context, taskID string) ([]domtask.TaskDependency, error) {
	dependencies := []domtask.TaskDependency{}
	err := s.store.Read(ctx, func(tx *store.Tx) error {
		task, err := tx.Task(taskID)
		if err != nil {
			return err
		}
		all, err := tx.Dependencies(task.WorkspaceID)
		if err != nil {
			return err
		}
		for _, dependency := range all {
			if dependency.ConsumerTaskID == taskID || dependency.ProducerTaskID == taskID {
				dependencies = append(dependencies, dependency)
			}
		}
		return nil
	})
	return dependencies, err
}
