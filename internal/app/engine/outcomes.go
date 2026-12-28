package engine

import (
	"regexp"
	"slices"
	"strings"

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

var goPass = regexp.MustCompile(`^\s*--- PASS: ((Test|Example|Fuzz)\S*) \([0-9.]+s\)$`)
var cargoPass = regexp.MustCompile(`(?m)^test result: ok\. [1-9][0-9]* passed; 0 failed;`)
var pytestPass = regexp.MustCompile(`(?m)^=* *[1-9][0-9]* passed(, [0-9]+ \w+)* in [0-9.]+s *=*\s*$`)

// go test -v prints PASS for a parent whose subtests were all filtered or
// skipped. Require a passing leaf and its own package's nonempty result.
func passingGoTest(output string) bool {
	leaves := make(map[string]bool)
	var passed, empty bool
	for line := range strings.SplitSeq(output, "\n") {
		if name, ok := strings.CutPrefix(line, "=== RUN   "); ok {
			leaves[name] = true
			for i, c := range name {
				if c == '/' {
					delete(leaves, name[:i])
				}
			}
		} else if line == "testing: warning: no tests to run" {
			empty = true
		} else if strings.HasPrefix(line, "ok  \t") {
			if passed && !empty && !strings.Contains(line, "[no tests to run]") {
				return true
			}
			clear(leaves)
			passed, empty = false, false
		} else if match := goPass.FindStringSubmatch(line); match != nil && leaves[match[1]] {
			passed = true
		}
	}
	return false
}

func positiveTestReport(source conversation.Source) bool {
	if source.Truncated {
		return false
	}
	switch {
	case strings.HasPrefix(source.Title, "go test "):
		return passingGoTest(source.Content)
	case strings.HasPrefix(source.Title, "cargo test"):
		return cargoPass.MatchString(source.Content)
	case strings.HasPrefix(source.Title, "pytest"):
		return pytestPass.MatchString(source.Content)
	}
	return positiveJSReport(source)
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
	case !positiveTestReport(source):
		fact.State, fact.Reason = "unknown", "test_count_unconfirmed"
	}
	if source.SHA256 == "" {
		fact.Link = "unlinked"
	}
	return fact
}
