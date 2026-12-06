package engine

import (
	"context"

	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	appctx "github.com/AcSunday/cocogem/internal/context"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func (e *Engine) prepareRetryContext(tx *store.Tx, run *domexec.Run) error {
	if run.TaskID == "" {
		if !run.TaskIntake {
			return nil
		}
		return e.perms().EnsureRunAuthorization(tx, run, "retry:"+run.ContinuedFromRun)
	}
	revision, err := tx.TaskRevision(run.TaskID, run.TaskRevision)
	if err != nil {
		return err
	}
	if err := e.perms().EnsureRunAuthorization(tx, run, revision.SourceMessageID); err != nil {
		return err
	}
	manifest, err := e.tasks().PrepareContextInTx(tx, run.TaskID, run.TaskRevision, tasksvc.ContextHostInput(*run))
	if err != nil {
		return err
	}
	run.ContextRef = manifest.ID
	run.InputDigest = tasksvc.ContextInputDigest(tasksvc.TaskView{Revision: revision}, manifest, revision.SourceMessageID, run.Input)
	return nil
}

func (e *Engine) filterAuthorizedTools(tx *store.Tx, run domexec.Run, memberID string, names []string) ([]string, error) {
	return e.perms().FilterAuthorizedTools(tx, run, memberID, names)
}

func (e *Engine) runContextBrief(ctx context.Context, run domexec.Run) (string, error) {
	if run.ContextRef == "" {
		return "", nil
	}
	var brief string
	err := e.Store.Read(ctx, func(tx *store.Tx) error {
		manifest, err := tx.ContextManifest(run.ContextRef)
		if err != nil {
			return err
		}
		if manifest.TaskID != run.TaskID || manifest.TaskRevision != run.TaskRevision {
			return domid.ErrConflict
		}
		brief = manifest.Brief
		return nil
	})
	return brief, err
}

func (e *Engine) readSourcePage(ctx context.Context, run domexec.Run, source domconv.Source, cursor string, maxBytes int) (domid.TextPage, error) {
	return appctx.ReadSourcePage(ctx, e.Store, run, source, cursor, maxBytes)
}
