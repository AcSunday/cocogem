package tasksvc

import (
	"context"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// TaskDeliveries contains only versions named by successful deliveries, without thread sources.
type TaskDeliveries struct {
	TaskID    string             `json:"task_id"`
	Runs      []domexec.Run      `json:"runs"`
	Artifacts []domconv.Artifact `json:"artifacts"`
	Messages  []domconv.Message  `json:"messages"`
}

// Deliveries projects one task's runs and the exact delivered versions.
func (s *Service) Deliveries(ctx context.Context, taskID string) (TaskDeliveries, error) {
	out := TaskDeliveries{TaskID: taskID, Runs: []domexec.Run{}, Artifacts: []domconv.Artifact{}, Messages: []domconv.Message{}}
	err := s.store.Read(ctx, func(tx *store.Tx) error {
		task, err := tx.Task(taskID)
		if err != nil {
			return err
		}
		out, err = s.deliveriesInTx(tx, task)
		return err
	})
	return out, err
}

func (s *Service) deliveriesInTx(tx *store.Tx, task domtask.Task) (TaskDeliveries, error) {
	out := TaskDeliveries{TaskID: task.ID, Runs: []domexec.Run{}, Artifacts: []domconv.Artifact{}, Messages: []domconv.Message{}}
	runs, err := tx.TaskRuns(task.ID)
	if err != nil {
		return out, err
	}
	for _, run := range runs {
		if run.Status != "canceled" || run.ReservationReleaseReason != "review_withdrawn" {
			out.Runs = append(out.Runs, run)
		}
	}
	out.Artifacts, out.Messages, err = tx.TaskDeliveryEvidence(task)
	return out, err
}
