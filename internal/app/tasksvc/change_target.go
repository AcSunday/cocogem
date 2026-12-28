package tasksvc

import (
	"errors"

	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// BindChangeTarget admits one owner per repository per objective. The
// transaction covers both concurrent delegations and late path selection.
func BindChangeTarget(tx *store.Tx, task *domtask.Task, target *domtask.ChangeTarget) error {
	if target == nil || target.Root == "" || target.Identity == "" {
		return domid.ErrConflict
	}
	if task.ChangeTarget != nil && *task.ChangeTarget != *target {
		return errors.New("此任务已有不同的修改目标，请为另一个仓库单独委派子任务")
	}
	if task.PR != nil && task.PR.RepoURL != "" && task.PR.RepoURL != target.RepoURL {
		return errors.New("目标仓库与现有 PR 不一致，已保留原交付")
	}
	family, err := tx.TaskFamily(task.RootTaskID)
	if err != nil {
		return err
	}
	for _, other := range family {
		if other.ID == task.ID || other.Status == "canceled" || other.ChangeTarget == nil {
			continue
		}
		if other.ChangeTarget.Identity == target.Identity || target.RepoURL != "" && target.RepoURL == other.ChangeTarget.RepoURL {
			return errors.New("该目标已有成员负责这个仓库，请在原任务中接续或交接")
		}
	}
	task.ChangeTarget = target
	task.UpdatedAt = domid.Now()
	return tx.SaveTask(*task, task.CurrentRevision)
}
