package workflow

import (
	"context"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"slices"
)

// mayPublish reports whether this step may submit a formal artifact. A run
// allows its roots and the final continuation of each root chain; delegated
// tasks and earlier continuations are rejected before a draft can be created.
// A root's artifact is kept as an attempt draft if the root later delegates.
func (e *Engine) mayPublish(ctx context.Context, run domexec.Run, step domexec.Step) (bool, error) {
	current := run
	in := current.Input
	if step.ID == current.TaskPromotionStepID {
		return false, nil
	}
	if step.Kind == "" || step.Kind == kindRetryRoot {
		return true, nil
	}
	if step.Kind != "continuation" && step.Kind != "relay" {
		return false, nil
	}
	var steps []domexec.Step
	if err := e.Store.Read(ctx, func(tx *store.Tx) error {
		var err error
		steps, err = tx.Steps(run.ID)
		return err
	}); err != nil {
		return false, err
	}
	// Only the root chain's final continuation may publish; an inner
	// continuation belongs to a delegated task and stays a draft.
	return slices.ContainsFunc(finalSteps(in, steps), func(final domexec.Step) bool {
		return final.ID == step.ID
	}), nil
}
