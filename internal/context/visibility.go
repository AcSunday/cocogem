package context

import (
	"errors"
	"slices"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// RetryAncestorRunIDs returns the set of prior runs belonging to the same
// retry lineage as run when run is a member-step retry.
func RetryAncestorRunIDs(tx *store.Tx, run domexec.Run) (map[string]bool, error) {
	retryAncestors := map[string]bool{}
	if run.RetryOfStepID == "" {
		return retryAncestors, nil
	}
	runs, err := tx.Runs(run.ThreadID)
	if err != nil {
		return nil, err
	}
	for id := run.Input.RetryOfRunID; id != "" && !retryAncestors[id]; {
		prior, err := tx.Run(id)
		if err != nil || prior.ThreadID != run.ThreadID {
			return nil, errors.New("member retry history is unavailable")
		}
		retryAncestors[id] = true
		id = prior.Input.RetryOfRunID
	}
	for changed := true; changed; {
		changed = false
		for _, related := range runs {
			if related.ID != run.ID && !retryAncestors[related.ID] && retryAncestors[related.Input.RetryOfRunID] {
				retryAncestors[related.ID], changed = true, true
			}
		}
	}
	return retryAncestors, nil
}

// SourceVisibleToStep enforces both run/task-chain scope AND per-step member
// audience and parallel sibling isolation.
func SourceVisibleToStep(tx *store.Tx, run domexec.Run, step domexec.Step, source domconv.Source) (bool, error) {
	retryAncestors, err := RetryAncestorRunIDs(tx, run)
	if err != nil {
		return false, err
	}
	return sourceVisibleToStep(tx, run, step, source, retryAncestors)
}

func sourceVisibleToStep(tx *store.Tx, run domexec.Run, step domexec.Step, source domconv.Source, retryAncestors map[string]bool) (bool, error) {
	if !source.VisibleToMember(step.AgentID) {
		return false, nil
	}
	visible, err := SourceVisibleToRun(tx, run, source)
	if err != nil || !visible {
		return false, err
	}
	if source.RunID == run.ID && source.CaptureStepID != "" && source.CaptureStepID != step.ID {
		if !slices.Contains(step.DependsOn, source.CaptureStepID) && !slices.Contains(step.ContextRefs, source.ID) {
			return false, nil
		}
	}
	if run.RetryOfStepID != "" && source.CaptureStepID != "" && source.CaptureStepID != step.ID && source.CaptureStepID != step.RetryOfStepID {
		if retryAncestors[source.RunID] && !slices.Contains(step.ContextRefs, source.ID) {
			return false, nil
		}
	}
	return true, nil
}

// FilterSourcesForStep filters sources to those visible to step using a single
// precomputed retry-lineage lookup on tx.
func FilterSourcesForStep(tx *store.Tx, run domexec.Run, step domexec.Step, sources []domconv.Source) ([]domconv.Source, error) {
	retryAncestors, err := RetryAncestorRunIDs(tx, run)
	if err != nil {
		return nil, err
	}
	visible := make([]domconv.Source, 0, len(sources))
	for _, source := range sources {
		ok, err := sourceVisibleToStep(tx, run, step, source, retryAncestors)
		if err != nil {
			return nil, err
		}
		if ok {
			visible = append(visible, source)
		}
	}
	return visible, nil
}
