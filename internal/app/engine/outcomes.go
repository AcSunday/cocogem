package engine

import (
	"slices"

	"github.com/AcSunday/cocogem/internal/domain/conversation"
	"github.com/AcSunday/cocogem/internal/domain/execution"
	"github.com/AcSunday/cocogem/internal/domain/id"
)

type reviewSubject struct {
	digest      string
	refs        []string
	authorBound bool
	version     prCandidateVersion
}

func reviewedSubject(prep stepPreparation) reviewSubject {
	if !isIndependentReview(prep.step) {
		return reviewSubject{}
	}
	h := prep.handoff
	subject := reviewSubject{version: prep.reviewVersion}
	direct := map[string]string{}
	for _, message := range h.Messages {
		if message.StepID == prep.step.FromStepID && message.AgentID == prep.step.FromAgentID &&
			(prep.step.FromAttemptID == "" || message.AttemptID == prep.step.FromAttemptID) && h.Digests["message:"+message.ID] != "" {
			key := "message:" + message.ID
			direct[key] = h.Digests[key]
			subject.refs = append(subject.refs, key)
		}
	}
	if len(direct) > 0 {
		slices.Sort(subject.refs)
		subject.digest = id.ContentDigestJSON(direct)
		subject.authorBound = true
	}
	return subject
}

func (subject reviewSubject) observation(run execution.Run, step execution.Step, attemptID, callID string, in verdictInput) execution.Outcome {
	fact := execution.Outcome{
		Kind: "review", State: in.Verdict, ReportedVerdict: in.Verdict, Link: "exact", StepID: step.ID, AttemptID: attemptID, Requirement: "requested",
		SubjectDigest: subject.digest, SubjectRefs: subject.refs, AuthorID: step.FromAgentID, JudgeID: step.AgentID,
		Independence: "different_member", Evidence: &execution.EvidenceRef{Kind: "review_verdict", ID: attemptID, CallID: callID,
			WorkspaceID: run.WorkspaceID, VisibilityRef: step.ID, CreatedAt: id.Now(), Digest: id.ContentDigestJSON(in)},
	}
	if step.Role == "qa" {
		fact.Kind = "qa"
	}
	if step.FromAgentID == "" || step.FromAgentID == step.AgentID || subject.digest == "" || !subject.authorBound {
		fact.State, fact.Link, fact.Independence, fact.Reason = "unknown", "unlinked", "unknown", "author_or_subject_unverified"
		fact.AuthorID = ""
	}
	return fact
}

func verifiedTestSource(source conversation.Source) bool {
	return source.Kind == "test" && !source.Truncated && !source.TimedOut &&
		source.SHA256 != "" && source.ExitCode == 0 && source.TestReceipt.Successful()
}

func testObservation(source conversation.Source, attemptID, callID, agentID string) execution.Outcome {
	fact := execution.Outcome{Kind: "test", State: "passed", Link: "exact", SubjectDigest: source.SHA256,
		StepID: source.CaptureStepID, AttemptID: attemptID, JudgeID: agentID, Requirement: "unknown",
		Evidence: &execution.EvidenceRef{Kind: "test_source", ID: source.ID, CallID: callID, VisibilityRef: source.ID, WorkspaceID: source.WorkspaceID, CreatedAt: source.CapturedAt, Digest: source.ContentDigest},
	}
	switch {
	case source.ExitCode != 0 || source.TimedOut:
		fact.State = "failed"
	case source.SHA256 == "":
		fact.State = "unknown"
	case source.Truncated:
		fact.State, fact.Reason = "unknown", "test_output_truncated"
	case !verifiedTestSource(source):
		fact.State, fact.Reason = "unknown", "test_count_unconfirmed"
	}
	if source.SHA256 == "" {
		fact.Link = "unlinked"
	}
	return fact
}
