package task

const (
	ScopeDocumentation  = "documentation"
	ScopeRegressionTest = "regression_test"
	ScopeLocalFix       = "local_fix"
	ScopePresentation   = "presentation"
	ScopeReport         = "internal_report"
)

// ChangeAssessment describes a narrow class the host could verify. An
// unrecognized diff can still be delivered for ordinary human review.
type ChangeAssessment struct {
	BaseTreeOID    string `json:"base_tree_oid,omitempty"`
	AddedTest      string `json:"added_test,omitempty"`
	Category       string `json:"category,omitempty"`
	Reason         string `json:"reason,omitempty"`
	WorkflowDigest string `json:"workflow_digest,omitempty"`
}

const (
	AutomationInspect    = "checking"
	AutomationPublishing = "publishing"
	AutomationWaiting    = "waiting_checks"
	AutomationReview     = "verifying"
	AutomationManual     = "manual"
	AutomationDone       = "accepted"
)

// DeliveryAutomation records the current result, not a durable permission.
// Bind it to one successful run so a later edit cannot inherit approval.
type DeliveryAutomation struct {
	Phase       string `json:"phase"`
	Reason      string `json:"reason,omitempty"`
	RunID       string `json:"run_id"`
	Category    string `json:"category"`
	GrantDigest string `json:"grant_digest,omitempty"`
	NextCheckAt string `json:"next_check_at,omitempty"`
	Checks      int    `json:"checks,omitempty"`
}

func (a *DeliveryAutomation) Pending() bool {
	return a != nil && (a.Phase == AutomationInspect || a.Phase == AutomationPublishing || a.Phase == AutomationWaiting || a.Phase == AutomationReview)
}

// NeedsInspection identifies a stopped action, not a successful delivery
// waiting for approval. An active review, repair or CI wait stays quiet.
func (a *DeliveryAutomation) NeedsInspection(runID string) bool {
	if a == nil || a.RunID != runID || a.Phase != AutomationManual {
		return false
	}
	switch a.Reason {
	case "ci_failed", "publish_uncertain", "changed", "remote", "check_timeout", "review_unavailable":
		return true
	}
	return false
}
