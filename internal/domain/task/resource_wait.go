package task

// ResourceWait is the failed step's receipt, also projected on the waiting task.
type ResourceWait struct {
	RunID               string   `json:"run_id"`
	AgentID             string   `json:"agent_id"`
	Reason              string   `json:"reason"`
	ObservedAt          string   `json:"observed_at"`
	ResumeCondition     string   `json:"resume_condition"`
	PendingStepRef      string   `json:"pending_step_ref"`
	PriorAttemptRef     string   `json:"prior_attempt_ref,omitempty"`
	BudgetRef           string   `json:"budget_ref,omitempty"`
	InputDigest         string   `json:"input_digest,omitempty"`
	EvidenceRefs        []string `json:"evidence_refs,omitempty"`
	RetryAllowed        bool     `json:"retry_allowed"`
	ReplacementAgentIDs []string `json:"replacement_agent_ids,omitempty"`
	Source              string   `json:"source"`
	Provider            string   `json:"provider,omitempty"`
	SubscriptionRef     string   `json:"subscription_ref,omitempty"`
	Remaining           *int     `json:"remaining,omitempty"`
	ResetAt             string   `json:"reset_at,omitempty"`
	ExtraPaidLimitUSD   int      `json:"extra_paid_limit_usd"`
}

// QuotaSummary aggregates waiting tasks by provider subscription without adding
// point-in-time balance observations across tasks.
type QuotaSummary struct {
	Provider          string `json:"provider,omitempty"`
	Source            string `json:"source"`
	ObservedAt        string `json:"observed_at"`
	WaitingTasks      int    `json:"waiting_tasks"`
	SubscriptionKnown bool   `json:"subscription_known"`
	Remaining         *int   `json:"remaining,omitempty"`
	ResetAt           string `json:"reset_at,omitempty"`
	ExtraPaidLimitUSD int    `json:"extra_paid_limit_usd"`
}

// Reassignment records one explicit user-authorized member replacement on a
// retry step.
type Reassignment struct {
	FromAgentID   string `json:"from_agent_id"`
	ToAgentID     string `json:"to_agent_id"`
	Authorization string `json:"authorization"`
}
