package execution

import "github.com/AcSunday/cocogem/internal/domain/task"

// Trajectory is a projection of a single run. Its evidence is not an execution grant.
type Trajectory struct {
	RunID                string             `json:"run_id"`
	WorkspaceID          string             `json:"workspace_id"`
	ThreadID             string             `json:"thread_id"`
	Status               string             `json:"status"`
	InstructionID        string             `json:"instruction_id,omitempty"`
	TaskID               string             `json:"task_id,omitempty"`
	TaskRevision         int                `json:"task_revision,omitempty"`
	EvaluationGeneration int                `json:"evaluation_generation,omitempty"`
	Goal                 string             `json:"goal,omitempty"`
	ContinuedFromRun     string             `json:"continued_from_run_id,omitempty"`
	RetryOfStepID        string             `json:"retry_of_step_id,omitempty"`
	SkillSnapshot        string             `json:"skill_snapshot,omitempty"`
	SkillVersions        map[string]string  `json:"skill_versions,omitempty"`
	ChainRootRunID       string             `json:"chain_root_run_id,omitempty"`
	BundleDigest         string             `json:"bundle_digest,omitempty"`
	SkillReads           []SkillReadReceipt `json:"skill_reads,omitempty"`
	Steps                []TraceStep        `json:"steps"`
	Outcomes             []Outcome          `json:"outcomes"`
	Usage                TraceUsage         `json:"usage"`
}

type TraceStep struct {
	StepID        string         `json:"step_id"`
	MemberID      string         `json:"member_id"`
	MemberName    string         `json:"member_name"`
	Role          string         `json:"role"`
	Status        string         `json:"status"`
	FromStepID    string         `json:"from_step_id,omitempty"`
	FromAttemptID string         `json:"from_attempt_id,omitempty"`
	DependsOn     []string       `json:"depends_on,omitempty"`
	RetryOfStepID string         `json:"retry_of_step_id,omitempty"`
	Attempts      []TraceAttempt `json:"attempts"`
}

type TraceAttempt struct {
	AttemptID           string        `json:"attempt_id"`
	Number              int           `json:"number"`
	Status              string        `json:"status"`
	Reason              string        `json:"reason,omitempty"`
	FailureKind         string        `json:"failure_kind,omitempty"`
	Executor            string        `json:"executor,omitempty"`
	Model               string        `json:"model,omitempty"`
	ResolvedModel       string        `json:"resolved_model,omitempty"`
	Adapter             string        `json:"adapter,omitempty"`
	CLIVersion          string        `json:"cli_version,omitempty"`
	StartedAt           string        `json:"started_at,omitempty"`
	FinishedAt          string        `json:"finished_at,omitempty"`
	UsageKnown          bool          `json:"usage_known"`
	UsageCompleteness   string        `json:"usage_completeness,omitempty"`
	InputTokens         int64         `json:"input_tokens,omitempty"`
	OutputTokens        int64         `json:"output_tokens,omitempty"`
	CacheReadTokens     int64         `json:"cache_read_tokens,omitempty"`
	CacheCreationTokens int64         `json:"cache_creation_tokens,omitempty"`
	CostKnown           bool          `json:"cost_known"`
	CostCompleteness    string        `json:"cost_completeness,omitempty"`
	ReportedCostUSD     float64       `json:"reported_cost_usd,omitempty"`
	Input               *AttemptInput `json:"input,omitempty"`
}

type TraceUsage struct {
	Attempts           int     `json:"attempts"`
	UsageKnown         int     `json:"usage_known"`
	CostKnown          int     `json:"cost_known"`
	CostReported       int     `json:"cost_reported,omitempty"`
	Dispatches         int     `json:"dispatches,omitempty"`
	DispatchUsageKnown int     `json:"dispatch_usage_known,omitempty"`
	DispatchCostKnown  int     `json:"dispatch_cost_known,omitempty"`
	ReportedCostUSD    float64 `json:"reported_cost_usd"`
	WallMS             *int64  `json:"wall_ms,omitempty"`
	AttemptMS          *int64  `json:"attempt_ms,omitempty"`
}

type AttemptInput struct {
	AttemptID            string            `json:"attempt_id"`
	Version              int               `json:"version"`
	CreatedAt            string            `json:"created_at"`
	BuildRef             string            `json:"build_ref"`
	TaskID               string            `json:"task_id,omitempty"`
	TaskRevision         int               `json:"task_revision,omitempty"`
	EvaluationGeneration int               `json:"evaluation_generation,omitempty"`
	MemberID             string            `json:"member_id"`
	Role                 string            `json:"role"`
	PlanDigest           string            `json:"plan_digest,omitempty"`
	TemplateRef          string            `json:"template_ref"`
	PolicyDigest         string            `json:"policy_digest"`
	SkillSnapshot        string            `json:"skill_snapshot,omitempty"`
	ChainRootRunID       string            `json:"chain_root_run_id,omitempty"`
	BundleDigest         string            `json:"bundle_digest,omitempty"`
	MemorySetDigest      string            `json:"memory_set_digest"`
	Completeness         string            `json:"completeness"`
	Dispatches           []DispatchReceipt `json:"dispatches,omitempty"`
}

type DispatchReceipt struct {
	State               string            `json:"state"`
	RequestDigest       string            `json:"request_digest"`
	SessionMode         string            `json:"session_mode"`
	Tools               []string          `json:"tools"`
	NativeTools         []string          `json:"native_tools,omitempty"`
	RequiredTools       []string          `json:"required_tools,omitempty"`
	Budget              task.BudgetPolicy `json:"budget"`
	PolicyDigest        string            `json:"policy_digest"`
	SystemDigest        string            `json:"system_digest"`
	ObservedAt          string            `json:"observed_at"`
	FinishedAt          string            `json:"finished_at,omitempty"`
	Result              string            `json:"result,omitempty"`
	FailureKind         string            `json:"failure_kind,omitempty"`
	UsageCompleteness   string            `json:"usage_completeness,omitempty"`
	InputTokens         int64             `json:"input_tokens,omitempty"`
	OutputTokens        int64             `json:"output_tokens,omitempty"`
	CacheReadTokens     int64             `json:"cache_read_tokens,omitempty"`
	CacheCreationTokens int64             `json:"cache_creation_tokens,omitempty"`
	CostCompleteness    string            `json:"cost_completeness,omitempty"`
	ReportedCostUSD     float64           `json:"reported_cost_usd,omitempty"`
}

// AddUsage combines independent turns or dispatches. A missing report
// prevents complete coverage even when another report includes a zero cost.
func (d *DispatchReceipt) AddUsage(next DispatchReceipt) {
	d.UsageCompleteness = combinedCoverage(d.UsageCompleteness, next.UsageCompleteness)
	d.CostCompleteness = combinedCoverage(d.CostCompleteness, next.CostCompleteness)
	d.InputTokens += next.InputTokens
	d.OutputTokens += next.OutputTokens
	d.CacheReadTokens += next.CacheReadTokens
	d.CacheCreationTokens += next.CacheCreationTokens
	d.ReportedCostUSD += next.ReportedCostUSD
}

func combinedCoverage(current, next string) string {
	if next == "" {
		next = "unknown"
	}
	if current == "" || current == next {
		return next
	}
	return "partial"
}

// SkillReadReceipt records one served read_skill invocation with exact byte digest.
type SkillReadReceipt struct {
	SkillID       string `json:"skill_id"`
	Resource      string `json:"resource"`
	Version       string `json:"version"`
	ContentDigest string `json:"content_digest"`
	BundleDigest  string `json:"bundle_digest,omitempty"`
	StepID        string `json:"step_id,omitempty"`
	AttemptID     string `json:"attempt_id,omitempty"`
	CallID        string `json:"call_id,omitempty"`
	ObservedAt    string `json:"observed_at,omitempty"`
}

type Outcome struct {
	ReportedVerdict string       `json:"reported_verdict,omitempty"`
	Kind            string       `json:"kind"`
	State           string       `json:"state"`
	Link            string       `json:"link"`
	Reason          string       `json:"reason,omitempty"`
	StepID          string       `json:"step_id,omitempty"`
	AttemptID       string       `json:"attempt_id,omitempty"`
	SubjectDigest   string       `json:"subject_digest,omitempty"`
	SubjectRefs     []string     `json:"subject_refs,omitempty"`
	AuthorID        string       `json:"author_id,omitempty"`
	JudgeID         string       `json:"judge_id,omitempty"`
	Independence    string       `json:"independence,omitempty"`
	Requirement     string       `json:"requirement,omitempty"`
	Evidence        *EvidenceRef `json:"evidence,omitempty"`
}

type EvidenceRef struct {
	CallID        string `json:"call_id,omitempty"`
	Kind          string `json:"kind"`
	WorkspaceID   string `json:"workspace_id"`
	ID            string `json:"id"`
	Digest        string `json:"digest,omitempty"`
	Revision      int    `json:"revision,omitempty"`
	VisibilityRef string `json:"visibility_ref"`
	CreatedAt     string `json:"created_at"`
}
