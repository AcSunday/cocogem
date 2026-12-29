package task

// DeliveryFollowUp is an optional user check of one already delivered result.
// It is separate from the acceptance evidence and never grants any authority.
type DeliveryFollowUp struct {
	Version   int    `json:"version"`
	Reported  bool   `json:"reported,omitempty"`
	Outcome   string `json:"outcome"`
	CheckedAt string `json:"checked_at"`
}

// ActiveDecisionSample discards missing and implausible client telemetry. It
// must never influence the result of a decision or its replay.
func ActiveDecisionSample(ms int64) int64 {
	if ms <= 0 || ms > 24*60*60*1000 {
		return 0
	}
	return ms
}

// GoalOutcomes counts distinct started root goals, including unfinished ones.
// Child work contributes evidence and cost, never additional goals.
type GoalOutcomes struct {
	Started                 int     `json:"started"`
	Delivered               int     `json:"delivered"`
	Intervened              int     `json:"intervened"`
	Autonomous              int     `json:"autonomous"`
	AutoAcceptanceScheduled int     `json:"auto_acceptance_scheduled"`
	AutoAccepted            int     `json:"auto_accepted"`
	AutoMergeGoals          int     `json:"auto_merge_goals"`
	AutoMerged              int     `json:"auto_merged"`
	Reworked                int     `json:"reworked"`
	Checked                 int     `json:"checked"`
	Missed                  int     `json:"missed"`
	Decisions               int     `json:"decisions"`
	DecisionSamples         int     `json:"decision_samples"`
	DecisionActiveMS        int64   `json:"decision_active_ms"`
	DurationSamples         int     `json:"duration_samples"`
	MedianDurationMS        int64   `json:"median_duration_ms"`
	AttemptsTotal           int     `json:"attempts_total"`
	AttemptsKnown           int     `json:"attempts_known"`
	TotalTokens             int64   `json:"total_tokens"`
	AttemptsWithCost        int     `json:"attempts_with_cost"`
	ReportedCostUSD         float64 `json:"reported_cost_usd"`
	AttemptsEstimated       int     `json:"attempts_estimated"`
	EstimatedCostUSD        float64 `json:"estimated_cost_usd"`
}
