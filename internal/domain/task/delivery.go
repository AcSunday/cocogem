package task

// DeliveryTarget pins one part of an acceptance decision. No path, user
// credential or mutable provider default is needed to identify the work.
type DeliveryTarget struct {
	TaskID               string `json:"task_id"`
	TaskRevision         int    `json:"task_revision"`
	EvaluationGeneration int    `json:"evaluation_generation"`
	ExecutionID          string `json:"execution_id,omitempty"`
	Version              string `json:"version,omitempty"`
	Action               string `json:"action"`
	Status               string `json:"status"`
	HeadSHA              string `json:"head_sha,omitempty"`
	BaseSHA              string `json:"base_sha,omitempty"`
	PRNumber             int    `json:"pr_number,omitempty"`
	PRURL                string `json:"pr_url,omitempty"`
	BranchName           string `json:"branch_name,omitempty"`
	MergeStrategy        string `json:"merge_strategy,omitempty"`
	Commit               bool   `json:"commit,omitempty"`
	PRMerged             bool   `json:"pr_merged,omitempty"`
	WorktreeClean        bool   `json:"worktree_clean,omitempty"`
	BranchDeleted        bool   `json:"branch_deleted,omitempty"`
	AppliedFiles         int    `json:"applied_files,omitempty"`
	CommitSHA            string `json:"commit_sha,omitempty"`
	Error                string `json:"error,omitempty"`
}

const (
	DeliveryApply     = "apply"
	DeliveryPending   = "pending"
	DeliveryConfirmed = "confirmed"
	DeliveryFailed    = "failed"
	DeliveryHeld      = "held"
)

func (d *CompletionDelivery) Incomplete() bool {
	if d == nil {
		return false
	}
	if d.Pending || d.PRMergeError != "" || d.CommitError != "" {
		return true
	}
	for _, t := range d.Targets {
		if t.Status != DeliveryConfirmed {
			return true
		}
	}
	return false
}
