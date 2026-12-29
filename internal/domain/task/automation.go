package task

const (
	ScopeVerified    = "verified_change"
	ScopeCombination = "verified_combination"
	// Legacy grants remain readable and never match the wider verified scope.
	ScopeDocumentation  = "documentation"
	ScopeRegressionTest = "regression_test"
	ScopeLocalFix       = "local_fix"
	ScopePresentation   = "presentation"
	ScopeReport         = "internal_report"
)

// ChangeAssessment records immutable Git facts. Counts inform reviewers only.
type ChangeAssessment struct {
	BaseTreeOID    string `json:"base_tree_oid,omitempty"`
	Files          int    `json:"files,omitempty"`
	Commits        int    `json:"commits,omitempty"`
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
	ReviewAttempted bool     `json:"review_attempted,omitempty"`
	Order           []string `json:"order,omitempty"`
	Phase           string   `json:"phase"`
	Reason          string   `json:"reason,omitempty"`
	RunID           string   `json:"run_id"`
	Category        string   `json:"category"`
	GrantDigest     string   `json:"grant_digest,omitempty"`
	NextCheckAt     string   `json:"next_check_at,omitempty"`
	Checks          int      `json:"checks,omitempty"`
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
