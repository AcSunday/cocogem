package eval

// Assignment captures the isolated execution and grade for one case in a batch.
type Assignment struct {
	CaseID         string  `json:"case_id"`
	CaseTitle      string  `json:"case_title"`
	Status         string  `json:"status"` // "pending" | "running" | "passed" | "failed" | "grader_error" | "environment_error" | "canceled" | "interrupted"
	Reason         string  `json:"reason,omitempty"`
	RunID          string  `json:"run_id,omitempty"`
	TaskID         string  `json:"task_id,omitempty"`
	Attempts       int     `json:"attempts"`
	ReworkCount    int     `json:"rework_count"`
	InputTokens    int64   `json:"input_tokens"`
	OutputTokens   int64   `json:"output_tokens"`
	TotalTokens    int64   `json:"total_tokens"`
	WallMS         int64   `json:"wall_ms"`
	GradingMS      int64   `json:"grading_ms"`
	Checks         []Check `json:"checks,omitempty"`
	OutputPreview  string  `json:"output_preview,omitempty"`
	DeliveryDigest string  `json:"delivery_digest,omitempty"`
}

// Batch is one isolated regression run of a pinned Suite digest.
type Batch struct {
	ID          string       `json:"id"`
	WorkspaceID string       `json:"workspace_id"`
	SuiteID     string       `json:"suite_id"`
	SuiteDigest string       `json:"suite_digest"`
	Generation  int          `json:"generation"`
	State       string       `json:"state"` // "queued" | "running" | "succeeded" | "failed" | "canceled" | "incomplete"
	ProfileID   string       `json:"profile_id"`
	Executor    string       `json:"executor"`
	Model       string       `json:"model"`
	Label       string       `json:"label,omitempty"`
	CompareTo   string       `json:"compare_to,omitempty"`
	Passed      int          `json:"passed"`
	Failed      int          `json:"failed"`
	Total       int          `json:"total"`
	TotalTokens int64        `json:"total_tokens"`
	TotalWallMS int64        `json:"total_wall_ms"`
	TotalRework int          `json:"total_rework"`
	Error       string       `json:"error,omitempty"`
	Assignments []Assignment `json:"assignments"`
	CreatedAt   string       `json:"created_at"`
	UpdatedAt   string       `json:"updated_at"`
	FinishedAt  string       `json:"finished_at,omitempty"`
}

// CaseComparison contrasts one case between baseline and candidate batches.
type CaseComparison struct {
	CaseID          string `json:"case_id"`
	CaseTitle       string `json:"case_title"`
	BaselineStatus  string `json:"baseline_status"`
	CandidateStatus string `json:"candidate_status"`
	Verdict         string `json:"verdict"` // "improved" | "regressed" | "unchanged"
	DeltaTokens     int64  `json:"delta_tokens"`
	DeltaWallMS     int64  `json:"delta_wall_ms"`
	DeltaRework     int    `json:"delta_rework"`
}

// BatchComparison compares two completed batches over the same suite digest.
type BatchComparison struct {
	WorkspaceID  string           `json:"workspace_id"`
	SuiteID      string           `json:"suite_id"`
	SuiteDigest  string           `json:"suite_digest"`
	BaselineID   string           `json:"baseline_id"`
	CandidateID  string           `json:"candidate_id"`
	DeltaPassed  int              `json:"delta_passed"`
	DeltaFailed  int              `json:"delta_failed"`
	DeltaTokens  int64            `json:"delta_tokens"`
	DeltaWallMS  int64            `json:"delta_wall_ms"`
	DeltaRework  int              `json:"delta_rework"`
	Improvements int              `json:"improvements"`
	Regressions  int              `json:"regressions"`
	PerCase      []CaseComparison `json:"per_case"`
}
