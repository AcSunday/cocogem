package execution

import "strings"

type BlockingIssue struct {
	Category string `json:"category"`
	Location string `json:"location"`
	Evidence string `json:"evidence"`
}

type ReviewEvidence struct {
	AttemptID      string          `json:"attempt_id,omitempty"`
	AttemptNumber  int             `json:"attempt_number,omitempty"`
	ExecutionRef   string          `json:"execution_ref,omitempty"`
	TreeOID        string          `json:"tree_oid,omitempty"`
	BaseOID        string          `json:"base_oid,omitempty"`
	Summary        string          `json:"summary"`
	BlockingIssues []BlockingIssue `json:"blocking_issues,omitempty"`
}

func IsIndependentReviewRole(role string) bool {
	return role == "reviewer" || role == "critic" || role == "qa"
}

// RequiredReviews consumes steps in dispatch order across one task revision.
// A failed or incomplete recheck supersedes that reviewer's older approval.
func RequiredReviews(steps []Step) []Step {
	var required []Step
	byReviewer := make(map[string]int)
	for _, step := range steps {
		if !IsIndependentReviewRole(step.Role) {
			continue
		}
		if i, ok := byReviewer[step.AgentID]; ok {
			required[i] = step
		} else {
			byReviewer[step.AgentID] = len(required)
			required = append(required, step)
		}
	}
	return required
}

// ApprovedFor requires host evidence for the final attempt and candidate.
func (s Step) ApprovedFor(executionRef, treeOID, baseOID string) bool {
	e := s.ReviewEvidence
	return IsIndependentReviewRole(s.Role) && s.Status == "succeeded" && s.ReviewVerdict == "approved" &&
		s.AgentID != "" && s.FromAgentID != "" && s.AgentID != s.FromAgentID && s.FromStepID != "" &&
		e != nil && e.AttemptID != "" && e.AttemptNumber > 0 && e.AttemptNumber == s.AttemptCount &&
		strings.TrimSpace(e.Summary) != "" && len(e.BlockingIssues) == 0 &&
		executionRef != "" && executionRef == e.ExecutionRef &&
		treeOID != "" && treeOID == e.TreeOID && baseOID != "" && baseOID == e.BaseOID
}
