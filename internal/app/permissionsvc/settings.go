package permissionsvc

import (
	"context"
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"time"

	// SettingsPatch is the field-merge body of PATCH /api/v1/settings. A nil field
	// keeps the stored value, so saving the permission page cannot clear the
	// collaboration defaults and saving collaboration cannot reset the permission.
	// PermissionEpoch is intentionally absent: it is server-owned.
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
)

type SettingsPatch struct {
	DeliveryAutomation   *domws.DeliveryAutomationPolicy `json:"delivery_automation,omitempty"`
	DefaultCoordinatorID *string                         `json:"default_coordinator_id,omitempty"`
	RetentionDays        *int                            `json:"retention_days,omitempty"`
	CollaborationBudget  *domtask.BudgetPolicy           `json:"collaboration_budget,omitempty"`
	RuntimePolicy        *domws.RuntimePolicy            `json:"runtime_policy,omitempty"`
	ExecutionMode        *string                         `json:"execution_mode,omitempty"`
	AutoApplyOnAccept    *bool                           `json:"auto_apply_on_accept,omitempty"`
	AutoCommitOnAccept   *bool                           `json:"auto_commit_on_accept,omitempty"`
	PRDeliveryPolicy     *domws.PRDeliveryPolicy         `json:"pr_delivery_policy,omitempty"`
	SkillIDs             *[]string                       `json:"skill_ids,omitempty"`
	// RejectEpoch marks a body that tried to set the server-owned epoch.
	RejectEpoch bool `json:"-"`
}

// SettingsChange reports which parts of the one global record changed.
type SettingsChange struct {
	Settings        domws.Settings
	PermissionMoved bool
	RuntimeMoved    bool
	// SkillsMoved is informational only; changing global skills never
	// advances PermissionEpoch or cancels in-flight Runs.
	SkillsMoved bool
}

// UpdateSettings applies a field-merge patch under the settings CAS revision.
// A permission boundary change increments the epoch and expires earlier pending
// requests and conversation grants in the same transaction. It never rewrites a
// workspace, an existing root budget account or any historical run snapshot.
func (s *Service) UpdateSettings(ctx context.Context, expected int, patch SettingsPatch) (SettingsChange, error) {
	var change SettingsChange
	err := s.store.Write(ctx, func(tx *store.Tx) error {
		current, err := tx.Settings()
		if err != nil {
			return err
		}
		if current.Revision != expected {
			return errorf("revision_conflict", "settings changed; reload before saving")
		}
		if patch.RejectEpoch {
			return errorf("invalid_request", "permission_epoch is server-owned and cannot be set by a client")
		}
		next := current
		if patch.DefaultCoordinatorID != nil {
			next.DefaultCoordinatorID = *patch.DefaultCoordinatorID
		}
		if patch.RetentionDays != nil {
			if err := domws.ValidateRetentionDays(*patch.RetentionDays); err != nil {
				return err
			}
			next.RetentionDays = *patch.RetentionDays
		}
		if patch.CollaborationBudget != nil {
			budget := *patch.CollaborationBudget
			// Write paths always interpret client input under v2 semantics so
			// explicit 0 ("unlimited") is never overwritten as a missing v1 field.
			budget.PolicyVersion = domtask.BudgetPolicyVersion
			if err := domtask.ValidateBudgetPolicy(budget); err != nil {
				return err
			}
			next.CollaborationBudget = budget
		}
		if patch.RuntimePolicy != nil {
			runtime := *patch.RuntimePolicy
			runtime.PolicyVersion = domws.RuntimePolicyVersion
			if err := domws.ValidateRuntimePolicy(runtime); err != nil {
				return err
			}
			next.RuntimePolicy = runtime
			change.RuntimeMoved = true
		}
		next = domws.NormalizeExecutionMode(next)
		next = domws.NormalizeAcceptanceSettings(next)
		if patch.AutoApplyOnAccept != nil {
			v := *patch.AutoApplyOnAccept
			next.AutoApplyOnAccept = &v
		}
		if patch.AutoCommitOnAccept != nil {
			v := *patch.AutoCommitOnAccept
			next.AutoCommitOnAccept = &v
		}
		if patch.DeliveryAutomation != nil {
			if err := patch.DeliveryAutomation.Validate(); err != nil {
				return errorf("invalid_request", "%s", err.Error())
			}
			next.DeliveryAutomation = patch.DeliveryAutomation
		}
		if patch.PRDeliveryPolicy != nil {
			prPolicy := *patch.PRDeliveryPolicy
			if err := domws.ValidatePRDeliveryPolicy(prPolicy); err != nil {
				return errorf("invalid_request", "%s", err.Error())
			}
			next.PRDeliveryPolicy = &prPolicy
		}
		if patch.SkillIDs != nil {
			if s.Skills == nil {
				return errorf("invalid_request", "skill registry is unavailable")
			}
			resolved, err := s.Skills.Resolve(*patch.SkillIDs)
			if err != nil {
				return errorf("invalid_request", "%s", err.Error())
			}
			if len(resolved) == len(s.Skills.List()) {
				next.SkillIDs = nil
			} else {
				next.SkillIDs = resolved
			}
			change.SkillsMoved = true
		}
		if patch.ExecutionMode != nil {
			if !domperm.ValidExecutionMode(*patch.ExecutionMode) {
				return errorf("invalid_request", "execution_mode must be workspace_autonomous or full_access")
			}
			if *patch.ExecutionMode != current.ExecutionMode {
				next.ExecutionMode = *patch.ExecutionMode
				next.PermissionEpoch = current.PermissionEpoch + 1
				change.PermissionMoved = true
			}
		}
		next.CollaborationBudget = domtask.NormalizeBudgetPolicy(next.CollaborationBudget)
		next.RetentionDays = domws.EffectiveRetentionDays(next.RetentionDays)
		agents, err := tx.GlobalAgents()
		if err != nil {
			return err
		}
		if err := domws.ValidateSettings(next, agents); err != nil {
			return err
		}
		next.Revision = current.Revision + 1
		if err := tx.SaveSettings(next); err != nil {
			return err
		}
		if change.PermissionMoved {
			now := s.now()
			if err := tx.ExpirePendingRequests(now, next.PermissionEpoch); err != nil {
				return err
			}
			if err := tx.ExpireConversationGrants(now, next.PermissionEpoch); err != nil {
				return err
			}
		}
		change.Settings = s.NormalizeSettings(next)
		return nil
	})
	if err == nil && change.PermissionMoved {
		s.Notify()
	}
	return change, err
}

// RescheduleTrash applies a new retention period to conversations already in
// the trash so their displayed purge time matches the setting.
func (s *Service) RescheduleTrash(ctx context.Context, retention int) error {
	return s.store.Write(ctx, func(tx *store.Tx) error { return rescheduleTrash(tx, retention) })
}

// RescheduleTrashInTx is the transaction-scoped form used when the caller
// already owns the write transaction.
func RescheduleTrashInTx(tx *store.Tx, retention int) error { return rescheduleTrash(tx, retention) }

func rescheduleTrash(tx *store.Tx, retention int) error {
	threads, err := tx.DeletedThreads()
	if err != nil {
		return err
	}
	for _, thread := range threads {
		deleted, err := time.Parse(time.RFC3339Nano, thread.DeletedAt)
		if err != nil {
			continue
		}
		purgeAt := deleted.AddDate(0, 0, domws.EffectiveRetentionDays(retention)).Format(time.RFC3339Nano)
		if thread.PurgeAt == purgeAt {
			continue
		}
		thread.PurgeAt = purgeAt
		if err := tx.SaveThread(thread); err != nil {
			return err
		}
	}
	return nil
}

// Test helper contract: a test may change the single global permission policy
// through the same service entry as HTTP, never through a workspace route.
