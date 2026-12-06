package sqlite

import (
	"errors"

	"github.com/AcSunday/cocogem/internal/domain/permission"
	"github.com/AcSunday/cocogem/internal/domain/task"
	"github.com/AcSunday/cocogem/internal/domain/workspace"
)

// Settings reads the device-wide defaults; an unset store starts at the
// confirmed workspace-autonomous default with permission epoch 1.
func (t *Tx) Settings() (workspace.Settings, error) {
	value, err := get[workspace.Settings](t, "SELECT body FROM settings WHERE id='global'")
	if errors.Is(err, ErrNotFound) {
		return workspace.Settings{
			Revision:            1,
			RetentionDays:       workspace.DefaultRetentionDays,
			CollaborationBudget: task.DefaultBudgetPolicy(),
			RuntimePolicy:       workspace.DefaultRuntimePolicy(),
			ExecutionMode:       permission.DefaultExecutionMode,
			PermissionEpoch:     1,
		}, nil
	}
	if err != nil {
		return workspace.Settings{}, err
	}
	value.RetentionDays = workspace.EffectiveRetentionDays(value.RetentionDays)
	value.CollaborationBudget = task.NormalizeBudgetPolicy(value.CollaborationBudget)
	value = workspace.NormalizeExecutionMode(value)
	return value, nil
}

// SaveSettings replaces the single global defaults record.
func (t *Tx) SaveSettings(value workspace.Settings) error {
	return t.exec("INSERT INTO settings(id,revision,body) VALUES('global',?,?) ON CONFLICT(id) DO UPDATE SET revision=excluded.revision,body=excluded.body", value.Revision, body(value))
}
