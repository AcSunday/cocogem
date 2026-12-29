package execution

import (
	"strings"
	"time"
)

// ToolScopeOutcome is an internal receipt used to verify report eligibility.
const ToolScopeOutcome = "tool_scope"

const ReviewCandidateUnverified = "review_candidate_unverified"

type BlockingIssue struct {
	Category string `json:"category"`
	Location string `json:"location"`
	Evidence string `json:"evidence"`
}

type ReviewEvidence struct {
	FocusDigest    string            `json:"focus_digest,omitempty"`
	Risk           *DeliveryRisk     `json:"risk,omitempty"`
	Combination    *CombinationCheck `json:"combination,omitempty"`
	AttemptID      string            `json:"attempt_id,omitempty"`
	AttemptNumber  int               `json:"attempt_number,omitempty"`
	RecordedAt     string            `json:"recorded_at,omitempty"`
	ExecutionRef   string            `json:"execution_ref,omitempty"`
	TreeOID        string            `json:"tree_oid,omitempty"`
	BaseOID        string            `json:"base_oid,omitempty"`
	Summary        string            `json:"summary"`
	BlockingIssues []BlockingIssue   `json:"blocking_issues,omitempty"`
}

func IsIndependentReviewRole(role string) bool {
	return role == "reviewer" || role == "critic" || role == "qa"
}

// ReviewScope keeps each reviewer accountable for the author they checked.
// A rework handoff may change the upstream step, but not the pair.
type ReviewScope struct {
	ReviewerID, AuthorID string
}

func (s Step) ReviewScope() ReviewScope {
	return ReviewScope{ReviewerID: s.AgentID, AuthorID: s.FromAgentID}
}

// RequiredReviews consumes steps in dispatch order across one task revision.
// A failed or incomplete recheck supersedes that reviewer's older approval.
func RequiredReviews(steps []Step) []Step {
	var required []Step
	byScope := make(map[ReviewScope]int)
	for _, step := range steps {
		if !IsIndependentReviewRole(step.Role) {
			continue
		}
		scope := step.ReviewScope()
		if i, ok := byScope[scope]; ok {
			if previous := required[i]; previous.ReviewVerdict == "changes_requested" && !step.SupersedesRejection(previous) {
				continue
			}
			required[i] = step
		} else {
			byScope[scope] = len(required)
			required = append(required, step)
		}
	}
	return required
}

// SupersedesRejection compares verdict times because parallel reviewers can
// finish in a different order than their steps were dispatched.
func (next Step) SupersedesRejection(previous Step) bool {
	if next.ReviewScope() != previous.ReviewScope() {
		return false
	}
	rejected := next.ReviewVerdict == "changes_requested"
	if !rejected && (next.Status != "succeeded" || next.ReviewVerdict != "approved" || next.ReviewEvidence == nil) {
		return false
	}
	if previous.ReviewEvidence == nil || previous.ReviewEvidence.RecordedAt == "" {
		return true
	}
	// Keep the last rejection by actual submission time. Only an approval
	// that started after that rejection may clear it.
	at := next.StartedAt
	if rejected {
		if next.ReviewEvidence == nil {
			return false
		}
		at = next.ReviewEvidence.RecordedAt
	}
	blocked, err := time.Parse(time.RFC3339Nano, previous.ReviewEvidence.RecordedAt)
	later, laterErr := time.Parse(time.RFC3339Nano, at)
	return err == nil && laterErr == nil && later.After(blocked)
}

func (s Step) ReportedApproval() bool {
	e := s.ReviewEvidence
	return IsIndependentReviewRole(s.Role) && s.Status == "succeeded" && s.ReviewVerdict == "approved" &&
		s.AgentID != "" && s.FromAgentID != "" && s.AgentID != s.FromAgentID && s.FromStepID != "" &&
		e != nil && e.AttemptID != "" && e.AttemptNumber > 0 && e.AttemptNumber == s.AttemptCount &&
		strings.TrimSpace(e.Summary) != "" && len(e.BlockingIssues) == 0
}

// ApprovedFor requires host evidence for the final attempt and candidate.
func (s Step) ApprovedFor(executionRef, treeOID, baseOID string) bool {
	e := s.ReviewEvidence
	return s.ReportedApproval() && executionRef != "" && executionRef == e.ExecutionRef &&
		treeOID != "" && treeOID == e.TreeOID && baseOID != "" && baseOID == e.BaseOID
}
