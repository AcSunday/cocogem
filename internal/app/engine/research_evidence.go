package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash"
	"slices"
	"strings"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	toolweb "github.com/AcSunday/cocogem/internal/tool/web"
)

func reportTask(run domexec.Run) bool {
	return run.TaskID != "" && run.TaskRevision > 0 && run.ExecutionRef == "" && !run.WriteBranch &&
		run.EffectiveExecutionMode != domperm.ExecutionFullAccess
}

// Permission records only cover some effects. A task needs positive evidence
// from each completed attempt, including effects admitted without a prompt.
func reportHostAction(name string, input json.RawMessage) bool {
	switch hostToolAction(name, input) {
	case "read", "network":
		return true
	case "collaborate":
		return name == "handoff_task" || name == "submit_review_verdict" || name == "promote_to_task"
	case "publish_artifact":
		return name == "publish_artifact" || name == "analyze_csv"
	}
	return false
}

func reportNativeAction(name string) bool {
	switch strings.ToLower(name) {
	case "read", "glob", "grep", "websearch", "webfetch", "web_search", "view_image", "read_file", "list_files", "search_content":
		return true
	}
	return false
}

// Called only after the runner and all pending tool calls have finished.
func (x *stepRuntime) reportReadOnly(req contract.Request) bool {
	if x.nonReportAction.Load() || req.TrustedExecution || req.ExecutionMode == domperm.ExecutionFullAccess {
		return false
	}
	if x.agent.Executor == "" {
		return len(req.NativeTools) == 0
	}
	return req.ExecutionMode == domperm.ExecutionWorkspaceAutonomous && req.AuthorizeNative != nil &&
		slices.Contains([]string{"codex", "claude", "pi", "opencode", "agy"}, x.agent.Executor)
}

func reportScopeDigest(run domexec.Run, attempt domexec.Attempt) string {
	return domid.ContentDigestJSON([]any{run.TaskID, run.TaskRevision, run.ID, attempt.StepID, attempt.ID})
}

func reportScopeFact(run domexec.Run, attempt domexec.Attempt) domexec.Outcome {
	return domexec.Outcome{
		Kind: domexec.ToolScopeOutcome, State: "read_only", Link: "exact", StepID: attempt.StepID, AttemptID: attempt.ID,
		SubjectDigest: reportScopeDigest(run, attempt),
		Evidence:      &domexec.EvidenceRef{Kind: "host_tool_scope", WorkspaceID: run.WorkspaceID, ID: attempt.ID, VisibilityRef: attempt.StepID, CreatedAt: domid.Now()},
	}
}

// Session exposures can include older turns and partial pages. Only count
// contiguous bytes actually returned by the host in this review attempt.
type reportRead struct {
	attemptID   string
	next, total int
	content     hash.Hash
}

func reportRef(ref domconv.ArtifactRef) string {
	return fmt.Sprintf("artifact:%s@v%d", ref.ID, ref.Version)
}

func (x *stepRuntime) observeReportPage(attemptID, tool, wire string) {
	if !reportTask(x.run) || !isIndependentReview(x.step) {
		return
	}
	var page struct {
		ID, Kind, Content, Field string
		Version, Offset          int
		Committed                bool
		Total                    int    `json:"total_bytes"`
		More                     bool   `json:"has_more"`
		SourceID                 string `json:"source_id"`
		Truncated                bool   `json:"source_truncated"`
	}
	if json.Unmarshal([]byte(wire), &page) != nil || page.ID == "" || page.Content == "" || page.Truncated ||
		page.Offset < 0 || page.Total <= 0 || page.Offset > page.Total-len(page.Content) ||
		page.More != (page.Offset+len(page.Content) < page.Total) {
		return
	}
	var key string
	switch {
	case tool == "read_context" && page.Kind == "artifact" && page.Committed && page.Field == "artifact_json" && page.Version > 0:
		key = reportRef(domconv.ArtifactRef{ID: page.ID, Version: page.Version})
	case tool == "read_source" && page.ID == page.SourceID:
		key = "source:" + page.ID
	default:
		return
	}

	x.mu.Lock()
	defer x.mu.Unlock()
	if attemptID == "" || attemptID != x.attempt.ID || x.reportVerdicts != 0 {
		return
	}
	if x.reportReads == nil {
		x.reportReads = make(map[string]*reportRead)
	}
	read := x.reportReads[key]
	if read == nil || read.attemptID != x.attempt.ID {
		read = &reportRead{attemptID: x.attempt.ID, total: page.Total, content: sha256.New()}
		x.reportReads[key] = read
	}
	if page.Offset == read.next && read.total == page.Total {
		_, _ = read.content.Write([]byte(page.Content))
		read.next += len(page.Content)
	}
}

func (x *stepRuntime) completedReportReads(attemptID string) map[string]string {
	x.mu.Lock()
	defer x.mu.Unlock()
	var reads map[string]string
	for key, read := range x.reportReads {
		if read.attemptID == attemptID && read.next == read.total {
			if reads == nil {
				reads = make(map[string]string)
			}
			reads[key] = hex.EncodeToString(read.content.Sum(nil))
		}
	}
	return reads
}

type reportSubject struct {
	author  string
	refs    []string
	digests map[string]string
}

func (s reportSubject) digest(run domexec.Run) string {
	return domid.ContentDigestJSON([]any{run.TaskID, run.TaskRevision, run.EvaluationGeneration, s.author, s.digests})
}

func reviewedReportSubject(tx *store.Tx, run domexec.Run, ref domconv.ArtifactRef) (reportSubject, error) {
	a, err := tx.Artifact(ref.ID, ref.Version)
	if err != nil {
		return reportSubject{}, err
	}
	if a.ID != ref.ID || a.Version != ref.Version || a.ThreadID != run.ThreadID || a.Type != "research_report" || len(a.Files) != 0 || len(a.Findings) == 0 || len(a.SourceIDs) == 0 ||
		a.AudienceMeta().IsRestricted() || a.Feedback != "" && a.Feedback != "unreviewed" {
		return reportSubject{}, nil
	}
	origin, err := tx.Run(a.RunID)
	if err != nil || origin.TaskID != run.TaskID || origin.TaskRevision != run.TaskRevision || origin.EvaluationGeneration != run.EvaluationGeneration || origin.WorkspaceID != run.WorkspaceID || origin.ThreadID != run.ThreadID {
		return reportSubject{}, err
	}
	steps, err := tx.Steps(a.RunID)
	if err != nil {
		return reportSubject{}, err
	}
	subject := reportSubject{refs: []string{reportRef(ref)}, digests: map[string]string{reportRef(ref): artifactDigest(a)}}
	for _, step := range steps {
		if step.ID == a.StepID && step.Status == "succeeded" && !isIndependentReview(step) && !step.AudienceMeta().IsRestricted() {
			subject.author = step.AgentID
		}
	}
	if subject.author == "" {
		return reportSubject{}, nil
	}
	for _, finding := range a.Findings {
		// Inconclusive is a valid research result. It still has to point to
		// the complete originals that establish the limitation.
		if finding.Status == "disputed" || len(finding.SourceIDs) == 0 || slices.ContainsFunc(finding.SourceIDs, func(id string) bool { return !slices.Contains(a.SourceIDs, id) }) {
			return reportSubject{}, nil
		}
	}
	sources := make([]domconv.Source, 0, len(a.SourceIDs))
	for _, id := range a.SourceIDs {
		key := "source:" + id
		if _, seen := subject.digests[key]; seen {
			continue
		}
		source, err := tx.Source(id)
		if err != nil {
			return reportSubject{}, err
		}
		if source.WorkspaceID != run.WorkspaceID || source.ThreadID != run.ThreadID || source.AudienceMeta().IsRestricted() ||
			source.Truncated || source.TimedOut || source.ParseError != "" || evidenceStrength(source.Kind) != "original" ||
			source.Kind == "diff" || source.Kind == "test" || toolweb.IsSearchResultURL(source.URL) || strings.TrimSpace(source.Content) == "" {
			return reportSubject{}, nil
		}
		digest := contentDigest(source.Content)
		if source.ContentDigest != "" && source.ContentDigest != digest {
			return reportSubject{}, nil
		}
		subject.refs = append(subject.refs, key)
		subject.digests[key] = digest
		source.Content, source.OriginalContent = "", ""
		sources = append(sources, source)
	}
	if ValidateArtifact(a, "research_report", sources) != nil {
		return reportSubject{}, nil
	}
	return subject, nil
}

func bindReportReview(tx *store.Tx, run domexec.Run, step domexec.Step, reads map[string]string, fact *domexec.Outcome) error {
	for _, ref := range step.ContextRefs {
		id, version := splitArtifactRef(ref)
		target := domconv.ArtifactRef{ID: id, Version: version}
		if version <= 0 || ref != fmt.Sprintf("%s@%d", id, version) || reads[reportRef(target)] == "" {
			continue
		}
		subject, err := reviewedReportSubject(tx, run, target)
		if err != nil {
			return err
		}
		if subject.author == "" || subject.author == step.AgentID {
			continue
		}
		for key, digest := range subject.digests {
			if reads[key] != digest {
				return nil
			}
		}
		fact.SubjectRefs, fact.SubjectDigest = subject.refs, subject.digest(run)
		fact.AuthorID, fact.State, fact.Link, fact.Independence, fact.Reason = subject.author, "approved", "exact", "different_member", ""
		return nil
	}
	return nil
}

// verifiedReport accepts a completed delivery or a follow-up review of that
// exact delivery in the same task revision. The ordinary review tool remains
// usable even when a report cannot be verified automatically.
func verifiedReport(tx *store.Tx, run domexec.Run) (domconv.ArtifactRef, bool, error) {
	return reportEvidence(tx, run, false)
}

// A revised report needs a fresh check. Reuse the original reviewers and never clear their outstanding objections here.
func reportEvidence(tx *store.Tx, run domexec.Run, allowFirstCheck bool) (domconv.ArtifactRef, bool, error) {
	var none domconv.ArtifactRef
	if !reportTask(run) || run.Status != "succeeded" {
		return none, false, nil
	}
	task, err := tx.Task(run.TaskID)
	if err != nil || !matchesPREvaluation(run, task) || task.ThreadID != run.ThreadID || task.WorkspaceID != run.WorkspaceID || task.PR != nil {
		return none, false, err
	}
	effects, err := tx.Effects(run.TaskID)
	if err != nil || len(effects) != 0 {
		return none, false, err
	}
	runs, err := tx.TaskRuns(run.TaskID)
	if err != nil || len(runs) == 0 || runs[len(runs)-1].ID != run.ID || runs[len(runs)-1].TaskRevision != task.CurrentRevision {
		return none, false, err
	}
	run = runs[len(runs)-1]
	runs = slices.DeleteFunc(runs, func(r domexec.Run) bool {
		return r.TaskRevision != run.TaskRevision || r.EvaluationGeneration != run.EvaluationGeneration
	})
	ref, err := reportDelivery(tx, run, runs)
	if err != nil || ref.ID == "" {
		return none, false, err
	}
	subject, err := reviewedReportSubject(tx, run, ref)
	if err != nil || subject.author == "" {
		return none, false, err
	}
	steps, err := tx.TaskEvaluationSteps(run)
	if err != nil {
		return none, false, err
	}
	trace := reportTrace{steps: make(map[string]domexec.Step), reviews: make(map[string]domexec.Outcome)}
	for _, step := range steps {
		trace.steps[step.ID] = step
	}
	for _, r := range runs {
		if ok, err := trace.readRun(tx, r); err != nil || !ok {
			return none, false, err
		}
	}
	required := domexec.RequiredReviews(steps)
	if allowFirstCheck && !run.AutomaticContinuation && len(required) > 0 && len(run.Delivery.ArtifactRefs) == 1 {
		artifact, err := tx.Artifact(ref.ID, ref.Version)
		if err != nil {
			return none, false, err
		}
		if artifact.RunID == run.ID && subject.author == task.OwnerMemberID && revisedAfterReviews(steps, required, artifact.StepID, subject.author) {
			return ref, false, nil
		}
	}
	reviewedNow := false
	for _, step := range required {
		if !step.ReportedApproval() || step.AudienceMeta().IsRestricted() || step.AgentID == subject.author ||
			trace.steps[step.FromStepID].AgentID != step.FromAgentID || trace.steps[step.FromStepID].RunID != step.RunID ||
			!subject.matches(run, step, trace.reviews[step.ReviewEvidence.AttemptID]) {
			return none, false, nil
		}
		reviewedNow = reviewedNow || step.RunID == run.ID
	}
	if !reviewedNow {
		if allowFirstCheck && len(required) == 0 {
			return ref, false, nil
		}
		return none, false, nil
	}
	return ref, true, nil
}

func revisedAfterReviews(steps, required []domexec.Step, revisionID, author string) bool {
	index := slices.IndexFunc(steps, func(s domexec.Step) bool { return s.ID == revisionID && s.AgentID == author })
	if index <= 0 || len(required) == 0 {
		return false
	}
	for _, review := range required {
		if review.FromAgentID != author || review.AgentID == author || review.Status != "succeeded" ||
			review.ReviewEvidence == nil || review.AudienceMeta().IsRestricted() ||
			!slices.ContainsFunc(steps[:index], func(s domexec.Step) bool { return s.ID == review.ID }) {
			return false
		}
	}
	return true
}

func reportDelivery(tx *store.Tx, run domexec.Run, runs []domexec.Run) (domconv.ArtifactRef, error) {
	var none domconv.ArtifactRef
	revision := make(map[string]bool)
	var delivered domexec.Run
	for _, r := range runs {
		if !reportTask(r) || r.ThreadID != run.ThreadID || r.WorkspaceID != run.WorkspaceID || r.StructuredDelivery != nil ||
			r.Input.UserAudienceMeta().IsRestricted() || r.Status != "succeeded" || r.Delivery == nil {
			return none, nil
		}
		revision[r.ID] = true
		if len(r.Delivery.ArtifactRefs) > 0 {
			delivered = r
		}
	}
	if delivered.Delivery == nil || len(delivered.Delivery.ArtifactRefs) != 1 {
		return none, nil
	}
	ref := delivered.Delivery.ArtifactRefs[0]
	if ref.ID == "" || ref.Version <= 0 || delivered.ID != run.ID && !slices.Equal(run.Input.ArtifactRefs, []domconv.ArtifactRef{ref}) {
		return none, nil
	}
	metadata, err := tx.ArtifactsMetadata(run.ThreadID)
	if err != nil {
		return none, err
	}
	found := false
	for _, a := range metadata {
		if a.ID == ref.ID && a.Version > ref.Version || found && revision[a.RunID] {
			return none, nil
		}
		if a.ID == ref.ID && a.Version == ref.Version && a.RunID == delivered.ID {
			found = true
		}
	}
	if !found {
		return none, nil
	}
	sources, err := tx.SourceMetadata(run.ThreadID)
	if err != nil {
		return none, err
	}
	for _, s := range sources {
		if revision[s.RunID] && (s.Kind == "test" || s.Kind == "diff" || s.Kind == "command" || s.Kind == "file_output") {
			return none, nil
		}
	}
	return ref, nil
}

func (subject reportSubject) matches(run domexec.Run, step domexec.Step, f domexec.Outcome) bool {
	return (f.Kind == "review" || f.Kind == "qa") && f.AttemptID == step.ReviewEvidence.AttemptID &&
		f.StepID == step.ID && f.JudgeID == step.AgentID && f.AuthorID == subject.author &&
		f.Independence == "different_member" && f.Link == "exact" && f.State == "approved" && f.ReportedVerdict == "approved" &&
		f.Evidence != nil && f.Evidence.ID == f.AttemptID && f.Evidence.Kind == "review_verdict" && f.Evidence.WorkspaceID == run.WorkspaceID &&
		f.Evidence.VisibilityRef == step.ID && f.Evidence.CallID != "" && f.SubjectDigest == subject.digest(run) && slices.Equal(f.SubjectRefs, subject.refs)
}

type reportTrace struct {
	steps   map[string]domexec.Step
	reviews map[string]domexec.Outcome
}

// The ledger is append-only. Missing observations, failed attempts or receipts
// for a superseded attempt cannot be used as evidence of an internal-only run.
func (trace reportTrace) readRun(tx *store.Tx, run domexec.Run) (bool, error) {
	admissions, err := tx.AdmissionsByRun(run.ID)
	if err != nil || len(admissions) > 0 {
		return false, err
	}
	facts, err := tx.Outcomes(run.ID)
	if err != nil {
		return false, err
	}
	scopes := make(map[string]domexec.Outcome)
	for _, f := range facts {
		switch f.Kind {
		case domexec.ToolScopeOutcome:
			if _, duplicate := scopes[f.AttemptID]; duplicate {
				return false, nil
			}
			scopes[f.AttemptID] = f
		case "qa", "review":
			if _, duplicate := trace.reviews[f.AttemptID]; duplicate {
				return false, nil
			}
			trace.reviews[f.AttemptID] = f
		}
	}
	attempts, err := tx.Attempts(run.ID)
	if err != nil {
		return false, err
	}
	inputs, err := tx.AttemptInputs(run.ID)
	if err != nil || len(inputs) == 0 || len(inputs) != len(attempts) {
		return false, err
	}
	byID := make(map[string]domexec.AttemptInput)
	for _, input := range inputs {
		byID[input.AttemptID] = input
	}
	seen := make(map[string]bool)
	for _, attempt := range attempts {
		step := trace.steps[attempt.StepID]
		input := byID[attempt.ID]
		scope := scopes[attempt.ID]
		if step.RunID != run.ID || step.Status != "succeeded" || step.AgentID == "" || step.AgentID != input.MemberID || seen[step.ID] ||
			attempt.RunID != run.ID || attempt.Status != "succeeded" || attempt.Number <= 0 || attempt.Number != step.AttemptCount ||
			len(input.Dispatches) == 0 || scope.SubjectDigest != reportScopeDigest(run, attempt) ||
			scope.StepID != step.ID || scope.Link != "exact" || scope.State != "read_only" || scope.Evidence == nil ||
			scope.Evidence.Kind != "host_tool_scope" || scope.Evidence.ID != attempt.ID || scope.Evidence.WorkspaceID != run.WorkspaceID {
			return false, nil
		}
		// A promotion changes the run's task binding during the intake attempt.
		intake := step.ID == run.TaskPromotionStepID && input.TaskID == "" && input.TaskRevision == 0
		if !intake && (input.TaskID != run.TaskID || input.TaskRevision != run.TaskRevision) {
			return false, nil
		}
		for _, d := range input.Dispatches {
			if d.State != "submitted" || d.Result != "succeeded" || d.FinishedAt == "" {
				return false, nil
			}
		}
		if isIndependentReview(step) && (step.ReviewEvidence == nil || step.ReviewEvidence.AttemptID != attempt.ID) {
			return false, nil
		}
		seen[step.ID] = true
	}
	for _, step := range trace.steps {
		if step.RunID == run.ID && !seen[step.ID] && step.Status != "skipped" {
			return false, nil
		}
	}
	return true, nil
}
