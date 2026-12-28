package engine

import (
	"context"

	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

type prCandidateVersion struct {
	executionRef string
	treeOID      string
	baseOID      string
}

func (e *Engine) canSnapshotPR(run domexec.Run) bool {
	return e.Executions != nil && run.WriteBranch && !run.Input.PlanOnly && run.TaskID != "" &&
		run.ExecutionRef != "" && run.Workspace.PRModeConfigured()
}

func (e *Engine) prCandidateVersion(ctx context.Context, run domexec.Run) prCandidateVersion {
	if !e.canSnapshotPR(run) {
		return prCandidateVersion{}
	}
	tree, err := e.Executions.CandidateTreeOID(ctx, run.ExecutionRef)
	if err != nil {
		return prCandidateVersion{}
	}
	return e.bindPRTree(ctx, run, tree)
}

func (e *Engine) bindPRTree(ctx context.Context, run domexec.Run, tree string) prCandidateVersion {
	var candidate domexec.WorkspaceExecution
	err := e.Store.Read(ctx, func(tx *store.Tx) error {
		var err error
		candidate, err = tx.Execution(run.ExecutionRef)
		return err
	})
	if err != nil || !candidate.PRMode || candidate.TaskID != run.TaskID || candidate.WorkspaceID != run.WorkspaceID ||
		run.ExecutionRoot != candidate.Path || candidate.BaseRevision == "" {
		return prCandidateVersion{}
	}
	return prCandidateVersion{executionRef: candidate.ID, treeOID: tree, baseOID: candidate.BaseRevision}
}
