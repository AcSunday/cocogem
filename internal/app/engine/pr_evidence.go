package engine

import (
	"context"
	"slices"
	"strings"

	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

type prCandidateVersion struct {
	executionRef string
	treeOID      string
	baseOID      string
}

func (v prCandidateVersion) refs() []string {
	if v.executionRef == "" || v.baseOID == "" || v.treeOID == "" {
		return nil
	}
	return []string{"execution:" + v.executionRef, "git-base:" + v.baseOID, "git-tree:" + v.treeOID}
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

type prReviewFacts struct {
	Approved               bool
	Rejected               bool
	Summary                string
	ReviewerIDs            []string
	PassingTests           []string
	TestsPassed            bool
	IndependentTestsPassed bool
	independentAttempts    map[string]bool
	independentSources     map[string]bool
}

func (f prReviewFacts) verification(tree, head string) *domtask.PRVerification {
	v := &domtask.PRVerification{
		TreeOID: tree, ReviewerIDs: f.ReviewerIDs,
		TestsPassed: f.TestsPassed, IndependentTestsPassed: f.IndependentTestsPassed,
	}
	if f.Approved {
		v.VerifiedHeadSHA = head
	}
	return v
}

func collectRunPRFacts(tx *store.Tx, run domexec.Run, treeOID string) (prReviewFacts, error) {
	candidate, err := tx.Execution(run.ExecutionRef)
	if err != nil {
		return prReviewFacts{}, err
	}
	steps, err := tx.TaskEvaluationSteps(run)
	if err != nil {
		return prReviewFacts{}, err
	}
	tests, err := tx.PRTestFacts(run)
	if err != nil {
		return prReviewFacts{}, err
	}

	nonIndependent, err := tx.NonIndependentPRMembers(run)
	if err != nil {
		return prReviewFacts{}, err
	}

	version := prCandidateVersion{executionRef: run.ExecutionRef, treeOID: treeOID, baseOID: candidate.BaseRevision}
	if run.TaskRevision <= 0 || candidate.TaskID != run.TaskID || candidate.WorkspaceID != run.WorkspaceID ||
		candidate.Path != run.ExecutionRoot || !candidate.PRMode {
		version = prCandidateVersion{}
	}
	return reviewFacts(version, steps, nonIndependent, tests, run.StructuredDelivery), nil
}

func reviewFacts(version prCandidateVersion, steps []domexec.Step, nonIndependent []string, tests []store.PRTestFact, delivery *domexec.StructuredDelivery) prReviewFacts {
	byStep := make(map[string]domexec.Step, len(steps))
	authors := make(map[string]bool)
	if delivery != nil {
		authors[delivery.SubmittedBy] = true
	}
	for _, step := range steps {
		byStep[step.ID] = step
		if step.Status == "succeeded" && !isIndependentReview(step) && !step.ReadOnly && step.Role != "coordinator" && step.Role != "task_intake" {
			authors[step.AgentID] = true
		}
	}

	required := domexec.RequiredReviews(steps)
	facts := prReviewFacts{Approved: len(required) > 0}
	var summaries []string
	approvedAttempts := make(map[string]bool)
	for _, step := range required {
		if !slices.Contains(facts.ReviewerIDs, step.AgentID) {
			facts.ReviewerIDs = append(facts.ReviewerIDs, step.AgentID)
		}
		if step.ReviewVerdict == "changes_requested" || step.ReviewEvidence != nil && len(step.ReviewEvidence.BlockingIssues) > 0 {
			facts.Rejected = true
		}
		upstream := byStep[step.FromStepID]
		if !step.ApprovedFor(version.executionRef, version.treeOID, version.baseOID) ||
			authors[step.AgentID] || upstream.AgentID != step.FromAgentID || upstream.Status != "succeeded" {
			facts.Approved = false
			continue
		}
		// A reviewer who added tests must still recheck the final version,
		// but a different member must independently verify it.
		if slices.Contains(nonIndependent, step.AgentID) {
			continue
		}
		approvedAttempts[step.ReviewEvidence.AttemptID] = true
		if !step.AudienceMeta().IsRestricted() {
			summaries = append(summaries, strings.TrimSpace(step.ReviewEvidence.Summary))
		}
	}
	facts.Approved = facts.Approved && len(approvedAttempts) > 0
	if facts.Approved {
		facts.Summary = strings.Join(summaries, " / ")
	}
	facts.independentAttempts = approvedAttempts
	facts.collectTests(version, tests, byStep, approvedAttempts)
	return facts
}

func (f *prReviewFacts) collectTests(version prCandidateVersion, tests []store.PRTestFact, steps map[string]domexec.Step, approvedAttempts map[string]bool) {
	type invocation struct{ target, command string }
	latest := make(map[invocation]int)
	for i, test := range tests {
		key := invocation{test.Target, test.Command}
		if prior, ok := latest[key]; ok && test.Outcome.Reason == "test_count_unconfirmed" {
			// An empty rerun must never erase a failed or incomplete one.
			previous := tests[prior].Outcome
			if previous.State == "failed" || previous.Reason == "test_output_truncated" {
				continue
			}
		}
		latest[key] = i
	}
	followup := make(map[string]bool)
	expected := version.refs()
	f.TestsPassed = len(expected) > 0 && len(tests) > 0
	unattendedOK := f.TestsPassed
	f.independentSources = make(map[string]bool)
	for i := len(tests) - 1; i >= 0; i-- {
		test := tests[i]
		key := invocation{test.Target, test.Command}
		if latest[key] != i {
			continue
		}
		o := test.Outcome
		step := steps[o.StepID]
		if len(expected) == 0 || key.command == "" || o.Link != "exact" || o.SubjectDigest == "" ||
			!slices.Equal(o.SubjectRefs, expected) || step.Status != "succeeded" || o.JudgeID != step.AgentID ||
			test.AttemptStatus != "succeeded" || test.AttemptNumber != step.AttemptCount {
			f.TestsPassed = false
			unattendedOK = false
			continue
		}
		// A successful command without case evidence can be supplemented
		// by a later independent check of the same target. For human acceptance
		// it does not fail TestsPassed, while unattended IndependentTestsPassed
		// still requires a subsequent verified run on that target.
		if o.State == "unknown" && o.Reason == "test_count_unconfirmed" && test.Receipt == nil {
			if !followup[test.Target] {
				unattendedOK = false
			}
			continue
		}
		if o.State != "passed" || !test.Receipt.Successful() {
			f.TestsPassed = false
			unattendedOK = false
			continue
		}
		// A locally passing edit to the runner can provide feedback but
		// cannot independently authorize an unattended push or merge.
		if approvedAttempts[o.AttemptID] && test.Receipt.Baseline == version.baseOID && o.Evidence != nil &&
			o.Evidence.Kind == "test_source" && o.Evidence.ID != "" && o.Evidence.CallID != "" {
			f.independentSources[o.Evidence.ID] = true
			followup[test.Target] = true
		}
		if !step.AudienceMeta().IsRestricted() {
			command := key.command
			if key.target != "" && key.target != "." {
				command += " (cwd " + key.target + ")"
			}
			f.PassingTests = append(f.PassingTests, command)
		}
	}
	slices.Sort(f.PassingTests)
	f.IndependentTestsPassed = f.Approved && unattendedOK && len(f.independentSources) > 0
}

func matchesPREvaluation(run domexec.Run, task domtask.Task) bool {
	return run.TaskID == task.ID && run.TaskRevision == task.CurrentRevision && run.EvaluationGeneration == task.EvaluationGeneration
}

func (e *Engine) refreshPRVerification(ctx context.Context, task domtask.Task, run domexec.Run, verification *domtask.PRVerification) {
	if task.PR == nil || task.PR.Verification == nil && verification == nil {
		return
	}
	if err := e.Store.Write(ctx, func(tx *store.Tx) error {
		latest, err := tx.Task(task.ID)
		if err != nil {
			return err
		}
		if !samePRTask(latest, task) || !matchesPREvaluation(run, latest) {
			return nil
		}
		if verification != nil {
			if latest.PR.ExecutionID != run.ExecutionRef {
				return errDeliveryChanged
			}
			// A recheck can verify the same pushed commit against new inputs.
			latest.PR.RunID, latest.PR.TaskRevision = run.ID, run.TaskRevision
		}
		latest.PR.Verification = verification
		return tx.SaveTask(latest, latest.CurrentRevision)
	}); err != nil {
		e.report(err)
	}
}
