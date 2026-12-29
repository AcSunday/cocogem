package dto

import "github.com/AcSunday/cocogem/internal/domain/task"

// CandidateSummary is the task-board view of an unapplied candidate.
type CandidateSummary struct {
	ExecutionID string `json:"execution_id"`
	State       string `json:"state"`
	Path        string `json:"path,omitempty"`
	Reason      string `json:"reason,omitempty"`
}

type (
	TaskProgress       = task.TaskProgress
	TaskMilestone      = task.TaskMilestone
	TaskProgressAction = task.TaskProgressAction
	TaskResult         = task.TaskResult
	TaskIssue          = task.TaskIssue
	TaskChildProgress  = task.TaskChildProgress
	IssueEvidence      = task.IssueEvidence
)

// TaskView joins the current objective with its exact acceptance projection.
type TaskView struct {
	DeliveryVersion       string             `json:"delivery_version,omitempty"`
	Progress              *TaskProgress      `json:"progress,omitempty"`
	Task                  Task               `json:"task"`
	Revision              TaskRevision       `json:"revision"`
	Revisions             []TaskRevision     `json:"revisions,omitempty"`
	Budget                BudgetAccount      `json:"budget"`
	Completions           []CompletionRecord `json:"completions"`
	LastRunStatus         string             `json:"last_run_status,omitempty"`
	LastRunID             string             `json:"last_run_id,omitempty"`
	LastRunFailureKind    string             `json:"last_run_failure_kind,omitempty"`
	LastRunError          string             `json:"last_run_error,omitempty"`
	LastRunStartedAt      string             `json:"last_run_started_at,omitempty"`
	LastRunFinishedAt     string             `json:"last_run_finished_at,omitempty"`
	PendingPermissions    int                `json:"pending_permissions,omitempty"`
	OpenQuestions         int                `json:"open_questions,omitempty"`
	ActiveChildren        int                `json:"active_children_count,omitempty"`
	AttentionChildren     int                `json:"attention_children_count,omitempty"`
	CandidateVerification *CandidateSummary  `json:"candidate_verification,omitempty"`
	PRMode                bool               `json:"pr_mode,omitempty"`
	EffectivePRPolicy     *PRDeliveryPolicy  `json:"effective_pr_policy,omitempty"`
}

// Overview is the workspace-scoped project projection.
type Overview struct {
	Workspace      Workspace  `json:"workspace"`
	Tasks          []TaskView `json:"tasks"`
	NeedsAttention []Question `json:"needs_attention"`
}

// TaskBoardMember is a member's display identity on the global task board.
type TaskBoardMember struct {
	DisplayName string `json:"display_name"`
	Avatar      string `json:"avatar,omitempty"`
	Executor    string `json:"executor,omitempty"`
}

// TaskBoard is the global task surface across workspaces.
type TaskBoard struct {
	Tasks          []TaskView                 `json:"tasks"`
	Workspaces     map[string]string          `json:"workspaces"`
	NeedsAttention []Question                 `json:"needs_attention"`
	Members        map[string]string          `json:"members,omitempty"`
	MemberProfiles map[string]TaskBoardMember `json:"member_profiles,omitempty"`
}

// TaskDeliveries aggregates the runs, artifacts and messages delivered for a task.
type TaskDeliveries struct {
	TaskID    string     `json:"task_id"`
	Runs      []Run      `json:"runs"`
	Artifacts []Artifact `json:"artifacts"`
	Messages  []Message  `json:"messages"`
}

// UpdateTaskPRDraftInput updates a task's editable PR title, body and draft state.
type UpdateTaskPRDraftInput struct {
	ExpectedHead string `json:"expected_head,omitempty"`
	Title        string `json:"title"`
	Body         string `json:"body"`
	Draft        *bool  `json:"draft,omitempty"`
}

// SettingsPatch carries validated field updates for global Settings.
type SettingsPatch struct {
	DeliveryAutomation   *DeliveryAutomationPolicy `json:"delivery_automation,omitempty"`
	DefaultCoordinatorID *string                   `json:"default_coordinator_id,omitempty"`
	RetentionDays        *int                      `json:"retention_days,omitempty"`
	CollaborationBudget  *BudgetPolicy             `json:"collaboration_budget,omitempty"`
	RuntimePolicy        *RuntimePolicy            `json:"runtime_policy,omitempty"`
	ExecutionMode        *string                   `json:"execution_mode,omitempty"`
	AutoApplyOnAccept    *bool                     `json:"auto_apply_on_accept,omitempty"`
	AutoCommitOnAccept   *bool                     `json:"auto_commit_on_accept,omitempty"`
	PRDeliveryPolicy     *PRDeliveryPolicy         `json:"pr_delivery_policy,omitempty"`
	SkillIDs             *[]string                 `json:"skill_ids,omitempty"`
	RejectEpoch          bool                      `json:"-"`
}

// TaskDeletion reports the IDs removed by a batch task delete.
type TaskDeletion struct {
	Deleted   []string `json:"deleted"`
	Count     int      `json:"count"`
	ThreadIDs []string `json:"-"`
}

// CreateTaskInput is an accepted user/root or authorized owned-child objective.
type CreateTaskInput struct {
	RequestID       string                `json:"request_id,omitempty"`
	Title           string                `json:"title,omitempty"`
	WorkspaceID     string                `json:"workspace_id,omitempty"`
	ParentID        string                `json:"parent_id,omitempty"`
	ThreadID        string                `json:"thread_id,omitempty"`
	OwnerMemberID   string                `json:"owner_member_id,omitempty"`
	Goal            string                `json:"goal"`
	Scope           []string              `json:"scope,omitempty"`
	NonGoals        []string              `json:"non_goals,omitempty"`
	ConstraintRefs  []string              `json:"constraint_refs,omitempty"`
	Acceptance      []AcceptanceCriterion `json:"acceptance,omitempty"`
	InputRefs       []string              `json:"input_refs,omitempty"`
	AllowedActions  []string              `json:"allowed_actions,omitempty"`
	SourceMessageID string                `json:"source_message_id,omitempty"`
	AcceptedBy      string                `json:"accepted_by,omitempty"`
	Kind            string                `json:"kind,omitempty"`
	Priority        int                   `json:"priority,omitempty"`
}

// RecordCompletionInput submits a completion judgment for one task revision.
type RecordCompletionInput struct {
	DecisionActiveMS     int64             `json:"decision_active_ms,omitempty"`
	DeliveryVersion      string            `json:"delivery_version,omitempty"`
	EvaluationGeneration int               `json:"evaluation_generation"`
	InputSnapshotDigest  string            `json:"input_snapshot_digest"`
	SubjectDigest        string            `json:"subject_digest"`
	CandidateRefs        []string          `json:"candidate_refs"`
	Results              []CriterionResult `json:"results"`
	JudgeMemberID        string            `json:"judge_member_id"`
	EvidenceProducer     string            `json:"evidence_producer"`
	Unresolved           []string          `json:"unresolved"`
	AcceptAction         string            `json:"accept_action,omitempty"`
}

// SubmitInboxInput submits a persistent steering item to a task.
type SubmitInboxInput struct {
	SourceMessageID   string `json:"source_message_id"`
	ExpectedRevision  int    `json:"expected_revision"`
	Kind              string `json:"kind"`
	Body              string `json:"body"`
	ApplicationPolicy string `json:"application_policy"`
	IdempotencyKey    string `json:"idempotency_key"`
}

// TaskList wraps a workspace's task views.
type TaskList struct {
	Items []TaskView `json:"items"`
}

// TaskActionInput submits a control-plane task action (pause/resume/cancel).
type TaskActionInput struct {
	Action    string `json:"action"`
	RequestID string `json:"request_id"`
}

// TaskBudgetInput adjusts one task's root budget policy.
type TaskBudgetInput struct {
	Policy BudgetPolicy `json:"policy"`
}

// TaskDeleteInput names tasks to permanently delete.
type TaskDeleteInput struct {
	TaskIDs []string `json:"task_ids"`
}

// QuestionList wraps a task's questions.
type QuestionList struct {
	Items []Question `json:"items"`
}

// QuestionAnswerInput answers one open task question.
type QuestionAnswerInput struct {
	DecisionActiveMS int64  `json:"decision_active_ms,omitempty"`
	Answer           string `json:"answer"`
	AnswerRef        string `json:"answer_ref"`
}

// UsageTotals summarizes real token counts, cache hits, completeness and cost.
type UsageTotals struct {
	InputTokens         int64   `json:"input_tokens"`
	OutputTokens        int64   `json:"output_tokens"`
	CacheReadTokens     int64   `json:"cache_read_tokens"`
	CacheCreationTokens int64   `json:"cache_creation_tokens"`
	TotalTokens         int64   `json:"total_tokens"`
	ReportedCostUSD     float64 `json:"reported_cost_usd"`
	EstimatedCostUSD    float64 `json:"estimated_cost_usd,omitempty"`
	AttemptsTotal       int     `json:"attempts_total"`
	AttemptsKnown       int     `json:"attempts_known"`
	AttemptsUnknown     int     `json:"attempts_unknown"`
	AttemptsWithCost    int     `json:"attempts_with_cost"`
	AttemptsEstimated   int     `json:"attempts_estimated,omitempty"`
	AttemptsFailed      int     `json:"attempts_failed"`
}

// UsageBucket is one time-series bar (hourly for today, daily otherwise).
type UsageBucket struct {
	Key                 string  `json:"key"`
	Label               string  `json:"label"`
	InputTokens         int64   `json:"input_tokens"`
	OutputTokens        int64   `json:"output_tokens"`
	CacheReadTokens     int64   `json:"cache_read_tokens"`
	CacheCreationTokens int64   `json:"cache_creation_tokens"`
	TotalTokens         int64   `json:"total_tokens"`
	ReportedCostUSD     float64 `json:"reported_cost_usd"`
	EstimatedCostUSD    float64 `json:"estimated_cost_usd,omitempty"`
	Attempts            int     `json:"attempts"`
}

// UsageBreakdown aggregates consumption by model, executor, member or workspace.
type UsageBreakdown struct {
	Key                 string  `json:"key"`
	Label               string  `json:"label"`
	Secondary           string  `json:"secondary,omitempty"`
	InputTokens         int64   `json:"input_tokens"`
	OutputTokens        int64   `json:"output_tokens"`
	CacheReadTokens     int64   `json:"cache_read_tokens"`
	CacheCreationTokens int64   `json:"cache_creation_tokens"`
	TotalTokens         int64   `json:"total_tokens"`
	ReportedCostUSD     float64 `json:"reported_cost_usd"`
	EstimatedCostUSD    float64 `json:"estimated_cost_usd,omitempty"`
	Attempts            int     `json:"attempts"`
	AttemptsKnown       int     `json:"attempts_known"`
	AttemptsWithCost    int     `json:"attempts_with_cost"`
	AttemptsEstimated   int     `json:"attempts_estimated,omitempty"`
}

// UsageTarget identifies one high-consumption conversation or task.
type UsageTarget struct {
	WorkspaceID         string  `json:"workspace_id"`
	WorkspaceName       string  `json:"workspace_name"`
	ThreadID            string  `json:"thread_id"`
	TaskID              string  `json:"task_id,omitempty"`
	Title               string  `json:"title"`
	Deleted             bool    `json:"deleted,omitempty"`
	InputTokens         int64   `json:"input_tokens"`
	OutputTokens        int64   `json:"output_tokens"`
	CacheReadTokens     int64   `json:"cache_read_tokens"`
	CacheCreationTokens int64   `json:"cache_creation_tokens"`
	TotalTokens         int64   `json:"total_tokens"`
	ReportedCostUSD     float64 `json:"reported_cost_usd"`
	EstimatedCostUSD    float64 `json:"estimated_cost_usd,omitempty"`
	Attempts            int     `json:"attempts"`
	AttemptsWithCost    int     `json:"attempts_with_cost"`
	LastAt              string  `json:"last_at"`
}

// UsageEntry is one bounded recent attempt row for the audit table.
type UsageEntry struct {
	AttemptID           string  `json:"attempt_id"`
	RunID               string  `json:"run_id"`
	WorkspaceID         string  `json:"workspace_id"`
	WorkspaceName       string  `json:"workspace_name"`
	ThreadID            string  `json:"thread_id"`
	TaskID              string  `json:"task_id,omitempty"`
	Title               string  `json:"title"`
	Deleted             bool    `json:"deleted,omitempty"`
	AgentID             string  `json:"agent_id,omitempty"`
	AgentName           string  `json:"agent_name,omitempty"`
	Executor            string  `json:"executor,omitempty"`
	Model               string  `json:"model,omitempty"`
	Status              string  `json:"status"`
	UsageKnown          bool    `json:"usage_known"`
	UsageCompleteness   string  `json:"usage_completeness,omitempty"`
	InputTokens         int64   `json:"input_tokens"`
	OutputTokens        int64   `json:"output_tokens"`
	CacheReadTokens     int64   `json:"cache_read_tokens"`
	CacheCreationTokens int64   `json:"cache_creation_tokens"`
	TotalTokens         int64   `json:"total_tokens"`
	ReportedCostUSD     float64 `json:"reported_cost_usd,omitempty"`
	EstimatedCostUSD    float64 `json:"estimated_cost_usd,omitempty"`
	CostKnown           bool    `json:"cost_known,omitempty"`
	StartedAt           string  `json:"started_at"`
	FinishedAt          string  `json:"finished_at,omitempty"`
}

// UsageReport is the single-endpoint projection backing the Tokens usage view.
type UsageReport struct {
	TaskOutcomes   *task.GoalOutcomes  `json:"task_outcomes,omitempty"`
	ResourceQuotas []task.QuotaSummary `json:"resource_quotas,omitempty"`

	Range       string            `json:"range"`
	Granularity string            `json:"granularity"`
	Totals      UsageTotals       `json:"totals"`
	Series      []UsageBucket     `json:"series"`
	ByModel     []UsageBreakdown  `json:"by_model"`
	ByExecutor  []UsageBreakdown  `json:"by_executor"`
	ByAgent     []UsageBreakdown  `json:"by_agent"`
	ByWorkspace []UsageBreakdown  `json:"by_workspace"`
	TopTargets  []UsageTarget     `json:"top_targets"`
	Recent      []UsageEntry      `json:"recent"`
	Workspaces  map[string]string `json:"workspaces"`
	Members     map[string]string `json:"members"`
	Executors   []string          `json:"executors"`
}

type DeliveryFeedbackInput struct {
	CompletionID    string `json:"completion_id"`
	Outcome         string `json:"outcome"`
	Note            string `json:"note,omitempty"`
	ExpectedVersion int    `json:"expected_version"`
}
