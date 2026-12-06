package permissionsvc

import (
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"slices"

	// ExecutionPolicy is the live, global permission source used for admission.
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
)

type ExecutionPolicy struct {
	Mode  string
	Epoch int
}

// CurrentPolicy reads the single global permission policy. A workspace body's
// legacy mode is never consulted.
func (s *Service) CurrentPolicy(tx *store.Tx) (ExecutionPolicy, error) {
	settings, err := tx.Settings()
	if err != nil {
		return ExecutionPolicy{}, err
	}
	policy := ExecutionPolicy{Mode: settings.ExecutionMode, Epoch: settings.PermissionEpoch}
	if !domperm.ValidExecutionMode(policy.Mode) {
		policy.Mode = domperm.DefaultExecutionMode
	}
	if policy.Epoch < 1 {
		policy.Epoch = 1
	}
	return policy, nil
}

// EnsureRunAuthorization freezes the task/mode action upper bound, the mode and
// the permission epoch the Run started with. Every dispatch and admission
// re-checks the live epoch, so a later change can only shrink this boundary.
func (s *Service) EnsureRunAuthorization(tx *store.Tx, run *domexec.Run, _ string) error {
	if run.TaskID == "" && !run.TaskIntake {
		return nil
	}
	policy, err := s.CurrentPolicy(tx)
	if err != nil {
		return err
	}
	var revision domtask.TaskRevision
	if run.TaskID != "" {
		task, err := tx.Task(run.TaskID)
		if err != nil {
			return err
		}
		revision, err = tx.TaskRevision(task.ID, run.TaskRevision)
		if err != nil {
			return err
		}
	} else if policy.Mode == domperm.ExecutionFullAccess && !run.Input.PlanOnly {
		revision.AllowedActions = TaskActions(policy.Mode, run.Input)
	} else {
		revision.AllowedActions = []string{"read", "network", "collaborate", "publish_artifact"}
	}
	run.RequestedExecutionMode = policy.Mode
	run.EffectiveExecutionMode = policy.Mode
	run.PermissionEpoch = policy.Epoch
	run.EnforcedCapabilities = []string{"host_grant_intersection", "scoped_mcp", "candidate_tree_lease"}
	run.UnenforcedConstraints = nil
	switch policy.Mode {
	case domperm.ExecutionWorkspaceAutonomous:
		// The project boundary is enforced by the host tools and by each
		// adapter's own sandbox/allowlist. Remaining unknowns are recorded
		// honestly instead of downgrading the mode silently.
		run.EnforcedCapabilities = []string{"host_grant_intersection", "scoped_mcp", "candidate_tree_lease", "project_root_normalized", "native_allowlist"}
		run.UnenforcedConstraints = domperm.NativeIsolationUnknowns()
	case domperm.ExecutionFullAccess:
		run.EnforcedCapabilities = []string{"host_grant_intersection", "scoped_mcp", "process_group_observation"}
		run.UnenforcedConstraints = domperm.NativeIsolationUnknowns()
	}
	// An unaddressed turn has no durable task yet. It still runs under the
	// same global mode: its ceiling is limited by the intake read-only actions
	// above, not by a hidden downgrade, so full access on this machine also
	// applies to a plain conversation.

	// The frozen ceiling is the task/role boundary, not the global mode. A mode
	// may admit less than the task allows; that difference becomes an execution-
	// time request instead of silently deleting the capability. Actions the mode
	// does not name but can request therefore stay in the ceiling.
	// Union, not concatenation: AuthorizedActions intersects distinct sets, so a
	// repeated entry would distort the count and drop every shared action.
	ceiling := []string{}
	for _, action := range append(domperm.ModeActions(run.EffectiveExecutionMode), domperm.RequestableActions(run.EffectiveExecutionMode)...) {
		if !slices.Contains(ceiling, action) {
			ceiling = append(ceiling, action)
		}
	}
	upper := domperm.AuthorizedActions(ceiling, revision.AllowedActions, revision.AllowedActions, revision.AllowedActions, revision.AllowedActions)
	run.GrantActions = upper
	memberIDs := make([]string, 0, len(run.Agents))
	for _, member := range run.Agents {
		memberIDs = append(memberIDs, member.ID)
	}
	slices.Sort(memberIDs)
	run.GrantSnapshot = Digest(struct {
		Mode     string   `json:"mode"`
		Epoch    int      `json:"epoch"`
		Actions  []string `json:"actions"`
		AgentIDs []string `json:"agent_ids"`
	}{
		Mode:     policy.Mode,
		Epoch:    policy.Epoch,
		Actions:  upper,
		AgentIDs: memberIDs,
	})
	return nil
}

// FilterAuthorizedTools rechecks the live membership and task control at every
// step dispatch. The frozen Run action list can only shrink; a mode change
// cannot expand an old Attempt.
func (s *Service) FilterAuthorizedTools(tx *store.Tx, run domexec.Run, memberID string, names []string) ([]string, error) {
	if run.GrantSnapshot == "" {
		return names, nil
	}
	if run.TaskID != "" {
		task, err := tx.Task(run.TaskID)
		if err != nil {
			return nil, err
		}
		if task.Status == "paused" || task.Status == "canceled" || task.CurrentRevision != run.TaskRevision {
			return nil, errorf("authority_revoked", "task control or revision no longer admits this step")
		}
	}
	if member, err := tx.WorkspaceAgent(run.WorkspaceID, memberID); err != nil || member.Disabled {
		return nil, errorf("authority_revoked", "member is no longer enabled in this workspace")
	}
	allowed := []string{}
	for _, name := range names {
		action := domperm.ActionForTool(name)
		if action != "" && slices.Contains(run.GrantActions, action) {
			allowed = append(allowed, name)
		}
	}
	return allowed, nil
}
