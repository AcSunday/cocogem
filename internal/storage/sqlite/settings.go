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

type rosterSeedMarker struct {
	Seeded bool `json:"seeded"`
}

// DefaultRosterSeeded reports whether the out-of-the-box global member roster has been initialized.
func (t *Tx) DefaultRosterSeeded() (bool, error) {
	marker, err := get[rosterSeedMarker](t, "SELECT body FROM settings WHERE id='default_roster'")
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return marker.Seeded, err
}

// MarkDefaultRosterSeeded records that the global member roster has been initialized.
func (t *Tx) MarkDefaultRosterSeeded() error {
	return t.exec("INSERT INTO settings(id,revision,body) VALUES('default_roster',1,'{\"seeded\":true}') ON CONFLICT(id) DO UPDATE SET revision=1,body=excluded.body")
}
