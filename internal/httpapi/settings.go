package httpapi

import (
	"context"
	"errors"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"net/http"
)

func (s *Server) settings(rw http.ResponseWriter, r *http.Request) {
	value, err := s.perms.Settings(r.Context())
	respond(rw, r, value, err)
}

// updateSettings applies a field-merge PATCH through the project service so the
// settings CAS, the permission epoch change, request expiry and conversation
// grant revocation commit in one transaction. Saving collaboration never
// overwrites the permission, and saving the permission never clears the
// collaboration defaults or retention period.
func (s *Server) updateSettings(rw http.ResponseWriter, r *http.Request) {
	var in SettingsInput
	if !decode(rw, r, &in) {
		return
	}
	var current domws.Settings
	if err := s.store.Read(r.Context(), func(tx *store.Tx) error {
		var err error
		current, err = tx.Settings()
		return err
	}); err != nil {
		respond(rw, r, nil, err)
		return
	}
	if err := revision(r, current.Revision); err != nil {
		respond(rw, r, nil, err)
		return
	}
	change, err := s.perms.UpdateSettings(r.Context(), current.Revision, settingsInputPatch(in))
	if err != nil {
		respond(rw, r, nil, err)
		return
	}
	if in.RetentionDays != nil {
		if err := s.perms.RescheduleTrash(r.Context(), change.Settings.RetentionDays); err != nil {
			respond(rw, r, nil, err)
			return
		}
	}
	if change.RuntimeMoved && s.engine != nil {
		s.engine.ApplyRuntimePolicy(change.Settings.RuntimePolicy)
	}
	if change.PermissionMoved && s.engine != nil {
		// A real permission boundary change stops in-flight executions that
		// cannot be narrowed inside their own process. Re-saving the current
		// mode never cancels newer work. The settings change is already
		// committed, so a failed or uncertain stop is reported instead of being
		// hidden behind a normal 200.
		var workspaces []domws.Workspace
		if err := s.store.Read(r.Context(), func(tx *store.Tx) error {
			var err error
			workspaces, err = tx.Workspaces()
			return err
		}); err != nil {
			writeError(rw, r, 409, "revocation_uncertain", "权限已保存，但无法读取受影响项目以停止在途执行；请核实运行中的任务")
			return
		}
		var stopErr error
		for _, workspace := range workspaces {
			stopErr = errors.Join(stopErr, s.engine.CancelWorkspace(context.WithoutCancel(r.Context()), workspace.ID))
		}
		if stopErr != nil {
			writeError(rw, r, 409, "revocation_uncertain", "权限已保存；部分在途执行未能确认安全停止，请核实")
			return
		}
	}
	respond(rw, r, change.Settings, nil)
}
