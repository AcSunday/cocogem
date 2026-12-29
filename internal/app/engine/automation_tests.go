package engine

import (
	"slices"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// A nonzero exit alone could mean a compiler error or a missing dependency.
// The same cases must actually run and pass on the independently reviewed tree.
func reproduced(before, after domconv.Source) bool {
	a, b := before.TestReceipt, after.TestReceipt
	return before.Kind == "test" && !before.Truncated && !before.TimedOut && before.ExitCode > 0 &&
		before.SHA256 != "" && before.SHA256 != after.SHA256 && before.Title == after.Title && before.Path == after.Path &&
		a.Valid() && a.Failed > 0 && verifiedTestSource(after) && a.Protocol == b.Protocol &&
		a.SuiteDigest == b.SuiteDigest && a.Passed+a.Failed == b.Passed && a.Baseline == b.Baseline
}

// verifiedCheckSources returns exact host-captured sources from an independent
// approved attempt. Old text-only records remain readable, never reusable as
// authority for unattended delivery.
func verifiedCheckSources(tx *store.Tx, run domexec.Run, pr *domtask.TaskPRState, facts prReviewFacts, requireReproduction bool) ([]string, error) {
	if !facts.Approved || facts.Rejected || !facts.IndependentTestsPassed ||
		pr == nil || pr.Verification == nil || pr.BaseSHA == "" || pr.ExecutionID != run.ExecutionRef || run.ExecutionRef == "" ||
		pr.Verification.TreeOID == "" || requireReproduction && (pr.Assessment == nil || pr.Assessment.BaseTreeOID == "" || pr.Assessment.BaseTreeOID == pr.Verification.TreeOID) {
		return nil, nil
	}
	tests, err := tx.PRTestFacts(run)
	if err != nil {
		return nil, err
	}
	type invocation struct{ target, command string }
	failed := map[invocation]domconv.Source{}
	head := (prCandidateVersion{run.ExecutionRef, pr.Verification.TreeOID, pr.BaseSHA}).refs()
	var base []string
	if requireReproduction {
		base = (prCandidateVersion{run.ExecutionRef, pr.Assessment.BaseTreeOID, pr.BaseSHA}).refs()
	}
	var ids []string
	for _, test := range tests {
		o := test.Outcome
		key := invocation{test.Target, test.Command}
		baseProbe := requireReproduction && slices.Equal(base, o.SubjectRefs)
		if baseProbe {
			// A later successful or uncertain baseline rerun invalidates an
			// earlier failure. A flaky result is not proof of a repair.
			delete(failed, key)
		}
		baseFailure := baseProbe && o.State == "failed"
		approved := facts.independentAttempts[o.AttemptID] && o.Evidence != nil && facts.independentSources[o.Evidence.ID] && o.State == "passed" && slices.Equal(head, o.SubjectRefs)
		if !baseFailure && !approved {
			continue
		}
		if o.Link != "exact" || o.Evidence == nil || o.Evidence.ID == "" || o.Evidence.Kind != "test_source" ||
			o.Evidence.CallID == "" || o.SubjectDigest == "" || test.AttemptStatus != "succeeded" || test.Command == "" {
			continue
		}
		source, err := tx.Source(o.Evidence.ID)
		if err != nil {
			return nil, err
		}
		if source.WorkspaceID != run.WorkspaceID || source.ID != o.Evidence.ID || source.CaptureStepID != o.StepID ||
			source.Title != test.Command || source.Path != test.Target || source.SHA256 != o.SubjectDigest ||
			source.ContentDigest != o.Evidence.Digest || source.ContentDigest != contentDigest(source.Content) ||
			!source.TestReceipt.Valid() || source.TestReceipt.Baseline != pr.BaseSHA {
			continue
		}
		if baseFailure {
			failed[key] = source
			continue
		}
		if verifiedTestSource(source) && (!requireReproduction || reproduced(failed[key], source)) {
			ids = append(ids, source.ID)
		}
	}
	return ids, nil
}
