package workflow

import (
	"context"

	appctx "github.com/AcSunday/cocogem/internal/context"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/project"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func prepareRetryContext(tx *store.Tx, run *domexec.Run) error {
	if run.TaskID == "" {
		if !run.TaskIntake {
			return nil
		}
		return project.New(nil).EnsureRunAuthorization(tx, run, "retry:"+run.ContinuedFromRun)
	}
	revision, err := tx.TaskRevision(run.TaskID, run.TaskRevision)
	if err != nil {
		return err
	}
	authorization := project.New(nil)
	if err := authorization.EnsureRunAuthorization(tx, run, revision.SourceMessageID); err != nil {
		return err
	}
	manifest, err := authorization.PrepareContextInTx(tx, run.TaskID, run.TaskRevision, project.ContextHostInput(*run))
	if err != nil {
		return err
	}
	run.ContextRef = manifest.ID
	run.InputDigest = project.ContextInputDigest(project.TaskView{Revision: revision}, manifest, revision.SourceMessageID, run.Input)
	return nil
}

func filterAuthorizedTools(tx *store.Tx, run domexec.Run, memberID string, names []string) ([]string, error) {
	return project.New(nil).FilterAuthorizedTools(tx, run, memberID, names)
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
