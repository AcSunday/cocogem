package tasksvc

import (
	"errors"

	appctx "github.com/AcSunday/cocogem/internal/context"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// PrepareContextInTx compiles and persists the startup context manifest for one
// accepted task revision via the L3 context compiler.
func (s *Service) PrepareContextInTx(tx *store.Tx, taskID string, taskRevision, hostInput int) (domtask.ContextManifest, error) {
	manifest, err := appctx.CompileTaskManifest(tx, taskID, taskRevision, hostInput, s.now())
	if err != nil {
		var ctxErr *appctx.Error
		if errors.As(err, &ctxErr) {
			return domtask.ContextManifest{}, &Error{Code: ctxErr.Code, Message: ctxErr.Message}
		}
		return domtask.ContextManifest{}, err
	}
	return manifest, nil
}

// ContextHostInput chooses the strictest declared member budget for a Run-wide
// startup manifest.
func ContextHostInput(run domexec.Run) int {
	return appctx.HostInputBudget(run.Agents)
}

// ContextInputDigest binds both the accepted task and rendered scope to a Run.
func ContextInputDigest(view TaskView, manifest domtask.ContextManifest, messageID string, in domexec.RunInput) string {
	return appctx.InputDigest(view.Revision, manifest, messageID, in)
}
