// Package task defines pure durable task aggregates, revisions, budgets,
// completions, wakeups, questions, context manifests and PR state.
package task

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// PR lifecycle status constants on Task.
const (
	PRStatusDraftReady = "draft_ready"
	PRStatusPushFailed = "push_failed"
	PRStatusPushed     = "pushed"
	PRStatusDraft      = "draft"
	PRStatusOpen       = "open"
	PRStatusMerged     = "merged"
	PRStatusClosed     = "closed"
)

// BudgetPolicyVersion marks policies that understand explicit 0 = unlimited
// and carry rework_rounds / max_handoffs.
const BudgetPolicyVersion = 2

// BudgetPolicy is resolved when a root task is created. Later global setting
// changes never rewrite an existing task's ledger; per-task adjustments update
// the task's account and take effect live for intra-run collaboration checks.
type BudgetPolicy struct {
	PolicyVersion      int `json:"policy_version,omitempty"`
	ReworkRounds       int `json:"rework_rounds"`
	MaxHandoffs        int `json:"max_handoffs"`
	AutoContinuations  int `json:"auto_continuations"`
	ParallelBranches   int `json:"parallel_branches"`
	WriterBranches     int `json:"writer_branches"`
	FixRounds          int `json:"fix_rounds"`
	NoProgressFailures int `json:"no_progress_failures"`
}

// DefaultBudgetPolicy returns the confirmed product defaults for high-automation
// multi-agent collaboration.
func DefaultBudgetPolicy() BudgetPolicy {
	return BudgetPolicy{
		PolicyVersion:      BudgetPolicyVersion,
		ReworkRounds:       2,
		MaxHandoffs:        80,
		AutoContinuations:  150,
		ParallelBranches:   8,
		WriterBranches:     4,
		FixRounds:          8,
		NoProgressFailures: 4,
	}
}

// NormalizeBudgetPolicy upgrades legacy stored v1/unversioned budget snapshots
// on read without turning missing new fields into explicit unlimited (0).
func NormalizeBudgetPolicy(p BudgetPolicy) BudgetPolicy {
	if p.PolicyVersion >= BudgetPolicyVersion {
		return p
	}
	defaults := DefaultBudgetPolicy()
	if p.AutoContinuations == 0 && p.ParallelBranches == 0 && p.WriterBranches == 0 &&
		p.FixRounds == 0 && p.NoProgressFailures == 0 && p.ReworkRounds == 0 && p.MaxHandoffs == 0 {
		return defaults
	}
	if p.ReworkRounds == 0 {
		p.ReworkRounds = defaults.ReworkRounds
	}
	if p.MaxHandoffs == 0 {
		p.MaxHandoffs = defaults.MaxHandoffs
	}
	if p.AutoContinuations == 0 {
		p.AutoContinuations = defaults.AutoContinuations
	}
	if p.ParallelBranches == 0 {
		p.ParallelBranches = defaults.ParallelBranches
	}
	if p.WriterBranches == 0 {
		p.WriterBranches = min(defaults.WriterBranches, p.ParallelBranches)
	}
	if p.FixRounds == 0 {
		p.FixRounds = defaults.FixRounds
	}
	if p.NoProgressFailures == 0 {
		p.NoProgressFailures = defaults.NoProgressFailures
	}
	p.PolicyVersion = BudgetPolicyVersion
	return p
}

// ValidateBudgetPolicy applies technical bounds without silently truncating a
// user's requested values. Zero means unlimited for non-concurrency caps.
func ValidateBudgetPolicy(p BudgetPolicy) error {
	optionalUnlimited := []struct {
		name  string
		value int
		max   int
	}{
		{"rework_rounds", p.ReworkRounds, 100},
		{"max_handoffs", p.MaxHandoffs, 500},
		{"auto_continuations", p.AutoContinuations, 10000},
		{"fix_rounds", p.FixRounds, 1000},
		{"no_progress_failures", p.NoProgressFailures, 1000},
	}
	for _, item := range optionalUnlimited {
		if item.value < 0 || item.value > item.max {
			return fmt.Errorf("%s must be 0 (unlimited) or an integer from 1 to %d", item.name, item.max)
		}
	}
	requiredPositive := []struct {
		name  string
		value int
		max   int
	}{
		{"parallel_branches", p.ParallelBranches, 64},
		{"writer_branches", p.WriterBranches, 64},
	}
	for _, item := range requiredPositive {
		if item.value < 1 || item.value > item.max {
			return fmt.Errorf("%s must be an integer from 1 to %d", item.name, item.max)
		}
	}
	if p.WriterBranches > p.ParallelBranches {
		return errors.New("writer_branches must not exceed parallel_branches")
	}
	return nil
}

// BudgetSources records where each resolved value came from.
type BudgetSources struct {
	ReworkRounds       string `json:"rework_rounds,omitempty"`
	MaxHandoffs        string `json:"max_handoffs,omitempty"`
	AutoContinuations  string `json:"auto_continuations"`
	ParallelBranches   string `json:"parallel_branches"`
	WriterBranches     string `json:"writer_branches"`
	FixRounds          string `json:"fix_rounds"`
	NoProgressFailures string `json:"no_progress_failures"`
}

// BudgetAccount is the single cumulative ledger shared by a root task and all
// owned descendants, revisions, consultations, retries and resumed Runs.
type BudgetAccount struct {
	ID                 string         `json:"id"`
	RootTaskID         string         `json:"root_task_id"`
	Policy             BudgetPolicy   `json:"policy"`
	Sources            BudgetSources  `json:"sources"`
	Revision           int            `json:"revision"`
	UsedContinuations  int            `json:"used_continuations"`
	ReservedRuns       int            `json:"reserved_runs"`
	ActiveBranches     int            `json:"active_branches"`
	ActiveWriters      int            `json:"active_writers"`
	FixRoundsByIssue   map[string]int `json:"fix_rounds_by_issue"`
	NoProgressByBranch map[string]int `json:"no_progress_by_branch"`
	UpdatedAt          string         `json:"updated_at"`
}

// RemainingContinuations excludes both started work and durable reservations.
func (a BudgetAccount) RemainingContinuations() int {
	return a.Policy.AutoContinuations - a.UsedContinuations - a.ReservedRuns
}

// HasContinuationCapacity reports whether another automatic continuation may be
// reserved under this account's policy.
func (a BudgetAccount) HasContinuationCapacity() bool {
	return a.Policy.AutoContinuations == 0 || a.RemainingContinuations() > 0
}

// AcceptanceCriterion identifies a user outcome, not a number of finished steps.
type AcceptanceCriterion struct {
	CriterionID          string   `json:"criterion_id"`
	Statement            string   `json:"statement"`
	Required             bool     `json:"required"`
	Kind                 string   `json:"kind"`
	EvidenceRequirements []string `json:"evidence_requirements"`
	EvaluationPolicy     string   `json:"evaluation_policy"`
	ApplicableWhen       string   `json:"applicable_when,omitempty"`
}

// TaskRevision is immutable. A changed goal creates a new revision; changing a
// plan alone cannot remove criteria or expand the authorized action scope.
type TaskRevision struct {
	TaskID             string                `json:"task_id"`
	Revision           int                   `json:"revision"`
	Goal               string                `json:"goal"`
	Scope              []string              `json:"scope"`
	NonGoals           []string              `json:"non_goals"`
	ConstraintRefs     []string              `json:"constraint_refs"`
	Acceptance         []AcceptanceCriterion `json:"acceptance"`
	InputRefs          []string              `json:"input_refs"`
	AllowedActions     []string              `json:"allowed_actions"`
	SourceMessageID    string                `json:"source_message_id"`
	AcceptedBy         string                `json:"accepted_by"`
	AcceptanceEvidence string                `json:"acceptance_evidence"`
	CreatedAt          string                `json:"created_at"`
	Digest             string                `json:"digest"`
}

// TaskPRDraft persists the host-assembled, user-editable PR title, markdown body,
// and draft flag before or between pushes.
type TaskPRDraft struct {
	CommitSubject  string   `json:"commit_subject,omitempty"`
	Title          string   `json:"title"`
	Body           string   `json:"body"`
	Draft          bool     `json:"draft"`
	SummaryBullets []string `json:"summary_bullets,omitempty"`
	Risks          []string `json:"risks,omitempty"`
	Tests          []string `json:"tests,omitempty"`
	QAVerdict      string   `json:"qa_verdict,omitempty"`
	DiffStat       string   `json:"diff_stat,omitempty"`
	HygieneHints   []string `json:"hygiene_hints,omitempty"`
	UserEdited     bool     `json:"user_edited,omitempty"`
	FallbackUsed   bool     `json:"fallback_used,omitempty"`
	GeneratedAt    string   `json:"generated_at,omitempty"`
	UpdatedAt      string   `json:"updated_at,omitempty"`
}

type PRVerification struct {
	VerifiedHeadSHA        string   `json:"verified_head_sha,omitempty"`
	TreeOID                string   `json:"tree_oid"`
	ReviewerIDs            []string `json:"reviewer_ids,omitempty"`
	TestsPassed            bool     `json:"tests_passed"`
	IndependentTestsPassed bool     `json:"independent_tests_passed"`
}

// TaskPRState tracks the task's lazy branch, commit, push, and cross-platform PR
// lifecycle directly on Task so TaskBoard and TaskDetail load it in one read.
type TaskPRState struct {
	UserPushed      bool              `json:"user_pushed,omitempty"`
	Assessment      *ChangeAssessment `json:"assessment,omitempty"`
	ExecutionID     string            `json:"execution_id,omitempty"`
	RunID           string            `json:"run_id,omitempty"`
	TaskRevision    int               `json:"task_revision,omitempty"`
	BaseSHA         string            `json:"base_sha,omitempty"`
	Status          string            `json:"status"`
	Provider        string            `json:"provider,omitempty"`
	RepoURL         string            `json:"repo_url,omitempty"`
	BaseBranch      string            `json:"base_branch,omitempty"`
	BranchName      string            `json:"branch_name,omitempty"`
	HeadCommitSHA   string            `json:"head_commit_sha,omitempty"`
	PushedCommitSHA string            `json:"pushed_commit_sha,omitempty"`
	PRNumber        int               `json:"pr_number,omitempty"`
	PRURL           string            `json:"pr_url,omitempty"`
	CreateURL       string            `json:"create_url,omitempty"`
	LastError       string            `json:"last_error,omitempty"`
	CommitCount     int               `json:"commit_count,omitempty"`
	WorktreeCleaned bool              `json:"worktree_cleaned,omitempty"`
	BranchDeleted   bool              `json:"branch_deleted,omitempty"`
	Draft           *TaskPRDraft      `json:"draft,omitempty"`
	UpdatedAt       string            `json:"updated_at,omitempty"`

	Verification *PRVerification `json:"verification,omitempty"`
}

// ChangeTarget is selected by the host from a path in the current task.
// Its parent workspace remains the unchanged source authorization boundary.
type ChangeTarget struct {
	Root       string `json:"root"`
	Git        bool   `json:"git"`
	Identity   string `json:"identity"`
	RepoURL    string `json:"repo_url,omitempty"`
	BaseBranch string `json:"base_branch,omitempty"`
}

// Task is a durable identity whose current revision and evaluation projection
// may advance without rewriting historical work or completion records.
type Task struct {
	// Keep the denominator after a handoff clears the transient automation phase.
	AutoAcceptanceScheduled bool `json:"auto_acceptance_scheduled,omitempty"`

	Automation           *DeliveryAutomation `json:"automation,omitempty"`
	ResourceWait         *ResourceWait       `json:"resource_wait,omitempty"`
	ID                   string              `json:"id"`
	WorkspaceID          string              `json:"workspace_id"`
	ParentID             string              `json:"parent_id,omitempty"`
	ThreadID             string              `json:"thread_id"`
	ContinuityScopeID    string              `json:"continuity_scope_id,omitempty"`
	Title                string              `json:"title,omitempty"`
	CurrentRevision      int                 `json:"current_revision"`
	OwnerMemberID        string              `json:"owner_member_id"`
	OwnerRevision        int                 `json:"owner_revision"`
	RootTaskID           string              `json:"root_task_id"`
	RootControlEpoch     int                 `json:"root_control_epoch"`
	BudgetAccountID      string              `json:"budget_account_id"`
	CollaborationScopeID string              `json:"collaboration_scope_id"`
	Status               string              `json:"status"`
	Kind                 string              `json:"kind,omitempty"`
	WaitGeneration       int                 `json:"wait_generation,omitempty"`
	Priority             int                 `json:"priority"`
	WaitingReason        string              `json:"waiting_reason,omitempty"`
	CurrentRunID         string              `json:"current_run_id,omitempty"`
	EvaluationGeneration int                 `json:"evaluation_generation"`
	EvaluationStatus     string              `json:"evaluation_status"`
	PR                   *TaskPRState        `json:"pr,omitempty"`
	ChangeTarget         *ChangeTarget       `json:"change_target,omitempty"`
	CreatedAt            string              `json:"created_at"`
	UpdatedAt            string              `json:"updated_at"`
}

// CanTransitionTask is the control-plane state machine.
func CanTransitionTask(from, to string) bool {
	if from == to {
		return true
	}
	transitions := map[string][]string{
		"draft":     {"ready", "canceled"},
		"ready":     {"active", "waiting", "paused", "canceled"},
		"active":    {"ready", "waiting", "completed", "paused", "canceled"},
		"waiting":   {"ready", "paused", "canceled"},
		"paused":    {"ready", "canceled"},
		"completed": {"ready", "waiting"},
		"canceled":  {},
	}
	return slices.Contains(transitions[from], to)
}

// TaskDependency pins an exact result or follows the currently accepted one.
type TaskDependency struct {
	ID                   string `json:"id"`
	ProducerTaskID       string `json:"producer_task_id"`
	ConsumerTaskID       string `json:"consumer_task_id"`
	CompletionRef        string `json:"completion_ref,omitempty"`
	ArtifactRef          string `json:"artifact_ref,omitempty"`
	Mode                 string `json:"mode"`
	ValidUntil           string `json:"valid_until,omitempty"`
	Valid                bool   `json:"valid"`
	ConsumedTaskRevision int    `json:"consumed_task_revision"`
	ConsumedDigest       string `json:"consumed_digest"`
	CreatedAt            string `json:"created_at"`
}

// CriterionResult separates semantic judgment from current validity.
type CriterionResult struct {
	CriterionID string   `json:"criterion_id"`
	Result      string   `json:"result"`
	Evidence    []string `json:"evidence"`
	Limitations []string `json:"limitations"`
}

// CompletionDelivery records automatic candidate apply, scoped Git commit, or
// PR delivery outcomes triggered when a passing human acceptance completed the task.
type CompletionDelivery struct {
	FinishedAt    string           `json:"finished_at,omitempty"`
	UserRetried   bool             `json:"user_retried,omitempty"`
	Version       string           `json:"version,omitempty"`
	Automatic     bool             `json:"automatic,omitempty"`
	Targets       []DeliveryTarget `json:"targets,omitempty"`
	Sequence      int              `json:"sequence,omitempty"`
	Pending       bool             `json:"pending,omitempty"`
	AppliedFiles  int              `json:"applied_files,omitempty"`
	CommitSHA     string           `json:"commit_sha,omitempty"`
	CommitError   string           `json:"commit_error,omitempty"`
	Action        string           `json:"action,omitempty"`
	PRNumber      int              `json:"pr_number,omitempty"`
	PRURL         string           `json:"pr_url,omitempty"`
	PRMerged      bool             `json:"pr_merged,omitempty"`
	PRMergeError  string           `json:"pr_merge_error,omitempty"`
	BranchName    string           `json:"branch_name,omitempty"`
	WorktreeClean bool             `json:"worktree_clean,omitempty"`
	BranchDeleted bool             `json:"branch_deleted,omitempty"`
}

// CompletionRecord is bound to exact inputs and an evaluation generation.
type CompletionRecord struct {
	ViaParent            bool                `json:"via_parent,omitempty"`
	DecisionActiveMS     int64               `json:"decision_active_ms,omitempty"`
	FollowUp             *DeliveryFollowUp   `json:"follow_up,omitempty"`
	ID                   string              `json:"id"`
	TaskID               string              `json:"task_id"`
	TaskRevision         int                 `json:"task_revision"`
	EvaluationGeneration int                 `json:"evaluation_generation"`
	InputSnapshotDigest  string              `json:"input_snapshot_digest"`
	SubjectDigest        string              `json:"subject_digest"`
	CandidateRefs        []string            `json:"candidate_refs"`
	Results              []CriterionResult   `json:"results"`
	JudgeMemberID        string              `json:"judge_member_id"`
	EvidenceProducer     string              `json:"evidence_producer"`
	Validity             string              `json:"validity"`
	Unresolved           []string            `json:"unresolved"`
	CreatedAt            string              `json:"created_at"`
	AutoDelivery         *CompletionDelivery `json:"auto_delivery,omitempty"`
}

// Accepted reports whether every required criterion passed under the current
// revision/generation and no unresolved effect invalidates the judgment.
func (c CompletionRecord) Accepted(task Task, revision TaskRevision) bool {
	if len(c.Unresolved) != 0 || c.TaskID != task.ID || c.TaskRevision != task.CurrentRevision ||
		c.EvaluationGeneration != task.EvaluationGeneration || c.Validity != "current" ||
		c.InputSnapshotDigest != revision.Digest {
		return false
	}
	byID := map[string]CriterionResult{}
	for _, result := range c.Results {
		byID[result.CriterionID] = result
	}
	for _, criterion := range revision.Acceptance {
		if criterion.Required && byID[criterion.CriterionID].Result != "passed" {
			return false
		}
	}
	return true
}

// EffectRecord tracks only host-managed effects.
type EffectRecord struct {
	ID             string `json:"id"`
	TaskID         string `json:"task_id"`
	IdempotencyKey string `json:"idempotency_key"`
	RequestDigest  string `json:"request_digest"`
	GrantID        string `json:"grant_id"`
	GrantEpoch     int    `json:"grant_epoch"`
	Status         string `json:"status"`
	BeforeDigest   string `json:"before_digest,omitempty"`
	AfterDigest    string `json:"after_digest,omitempty"`
	RemoteID       string `json:"remote_id,omitempty"`
	Observation    string `json:"observation"`
	CreatedAt      string `json:"created_at"`
	UpdatedAt      string `json:"updated_at"`
}

// TaskActionReceipt makes pause, resume, start and cancellation replay-safe.
type TaskActionReceipt struct {
	TaskID        string `json:"task_id"`
	RequestID     string `json:"request_id"`
	Action        string `json:"action"`
	RequestDigest string `json:"request_digest"`
	Task          Task   `json:"task"`
	CreatedAt     string `json:"created_at"`
	UpdatedAt     string `json:"updated_at,omitempty"`
}

// InboxItem is an idempotent steering request applied at a declared boundary.
type InboxItem struct {
	ID                string `json:"id"`
	TaskID            string `json:"task_id"`
	SourceMessageID   string `json:"source_message_id"`
	ExpectedRevision  int    `json:"expected_revision"`
	Kind              string `json:"kind"`
	Body              string `json:"body"`
	ApplicationPolicy string `json:"application_policy"`
	Status            string `json:"status"`
	AppliedRevision   int    `json:"applied_revision,omitempty"`
	RunID             string `json:"run_id,omitempty"`
	FollowUpTaskID    string `json:"follow_up_task_id,omitempty"`
	IdempotencyKey    string `json:"idempotency_key"`
	RequestDigest     string `json:"request_digest"`
	CreatedAt         string `json:"created_at"`
	UpdatedAt         string `json:"updated_at"`
}

// Question binds a blocking choice to one exact task revision.
type Question struct {
	DecisionActiveMS int64 `json:"decision_active_ms,omitempty"`

	ID            string   `json:"id"`
	TaskID        string   `json:"task_id"`
	TaskRevision  int      `json:"task_revision"`
	BlockingScope string   `json:"blocking_scope"`
	Body          string   `json:"body"`
	Options       []string `json:"options"`
	Recommended   string   `json:"recommended,omitempty"`
	Status        string   `json:"status"`
	Answer        string   `json:"answer,omitempty"`
	AnswerRef     string   `json:"answer_ref,omitempty"`
	CreatedAt     string   `json:"created_at"`
	ResolvedAt    string   `json:"resolved_at,omitempty"`
}

// Wakeup is a durable predicate registration with compare-and-swap generation.
type Wakeup struct {
	ID                string `json:"id"`
	TaskID            string `json:"task_id"`
	TaskRevision      int    `json:"task_revision"`
	WaitGeneration    int    `json:"wait_generation"`
	Predicate         string `json:"predicate"`
	ObservationCursor string `json:"observation_cursor"`
	WakeSource        string `json:"wake_source"`
	EventID           string `json:"event_id"`
	Status            string `json:"status"`
	SatisfiedBy       string `json:"satisfied_by,omitempty"`
	YieldedRunID      string `json:"yielded_run_id"`
	ContinuationRunID string `json:"continuation_run_id,omitempty"`
	ContinuedFromRun  string `json:"continued_from_run_id,omitempty"`
	CreatedAt         string `json:"created_at"`
	UpdatedAt         string `json:"updated_at"`
}

// WakeEvent retains an observation that may arrive before its task registers a
// predicate.
type WakeEvent struct {
	WakeSource  string `json:"wake_source"`
	EventID     string `json:"event_id"`
	SatisfiedBy string `json:"satisfied_by"`
	ObservedAt  string `json:"observed_at"`
}

// HandoffSummary preserves conditions and counterevidence across members and CLIs.
type HandoffSummary struct {
	TaskRevision      int      `json:"task_revision"`
	ClaimOrResult     string   `json:"claim_or_result"`
	Applicability     string   `json:"applicability"`
	SupportingRefs    []string `json:"supporting_refs"`
	ContradictingRefs []string `json:"contradicting_refs"`
	Limitations       []string `json:"limitations"`
	Unresolved        []string `json:"unresolved"`
	OmittedTopics     []string `json:"omitted_topics"`
	SourceVersions    []string `json:"source_versions"`
	AuthorMemberID    string   `json:"author_member_id"`
	Visibility        string   `json:"visibility,omitempty"`
	ExposureDigest    string   `json:"exposure_scope_digest,omitempty"`
}

// ValidateHandoffSummary checks structure and citations, not semantic sufficiency.
func ValidateHandoffSummary(v HandoffSummary) error {
	if v.TaskRevision < 1 || strings.TrimSpace(v.ClaimOrResult) == "" || v.AuthorMemberID == "" {
		return errors.New("handoff summary requires task revision, result and author")
	}
	if len(v.SourceVersions) == 0 {
		return errors.New("handoff summary requires exact source versions")
	}
	return nil
}

// DatasetManifest separates observed time from when data became available.
type DatasetManifest struct {
	ID                string   `json:"id"`
	WorkspaceID       string   `json:"workspace_id"`
	TaskID            string   `json:"task_id"`
	ProducerAttemptID string   `json:"producer_attempt_id,omitempty"`
	Revision          int      `json:"revision"`
	SourceRefs        []string `json:"source_refs"`
	Schema            string   `json:"schema"`
	TimeRange         string   `json:"time_range"`
	AcquiredAt        string   `json:"acquired_at"`
	AvailableAt       string   `json:"available_at,omitempty"`
	ProcessingSteps   []string `json:"processing_steps"`
	MissingRules      string   `json:"missing_rules"`
	ContentDigest     string   `json:"content_digest"`
	Location          string   `json:"location"`
	Visibility        string   `json:"visibility,omitempty"`
	ExposureDigest    string   `json:"exposure_scope_digest,omitempty"`
	CreatedAt         string   `json:"created_at"`
}

// ContextEntry is an authorized candidate for selection.
type ContextEntry struct {
	Ref        string `json:"ref"`
	Kind       string `json:"kind"`
	Digest     string `json:"digest"`
	Visibility string `json:"visibility"`
	Required   bool   `json:"required"`
	Content    string `json:"content,omitempty"`
}

// EligibleScope is computed by the host before retrieval or prompt selection.
type EligibleScope struct {
	WorkspaceID          string         `json:"workspace_id"`
	TaskID               string         `json:"task_id"`
	TaskRevision         int            `json:"task_revision"`
	CollaborationScopeID string         `json:"collaboration_scope_id"`
	GrantEpoch           int            `json:"grant_epoch"`
	Entries              []ContextEntry `json:"entries"`
}

// ContextBudget separates host input from an uncertain native model window.
type ContextBudget struct {
	HostInput         int    `json:"host_input"`
	KnownModelWindow  int    `json:"known_model_window,omitempty"`
	WindowSource      string `json:"window_source"`
	NativeOverhead    int    `json:"native_overhead_estimate"`
	ToolGrowthReserve int    `json:"tool_growth_reserve"`
	OutputReserve     int    `json:"output_reserve"`
	SafetyMargin      int    `json:"safety_margin"`
}

// ContextItem records whether content was inlined or only authorized for exact retrieval.
type ContextItem struct {
	Ref        string `json:"ref"`
	Kind       string `json:"kind"`
	Digest     string `json:"digest"`
	Visibility string `json:"visibility,omitempty"`
	Mode       string `json:"mode"`
	Required   bool   `json:"required"`
	Reason     string `json:"reason"`
	Content    string `json:"content,omitempty"`
}

// ContextManifest is an immutable host-submission record, not a claim about model attention.
type ContextManifest struct {
	ID                string        `json:"id"`
	TaskID            string        `json:"task_id"`
	TaskRevision      int           `json:"task_revision"`
	AttemptID         string        `json:"attempt_id,omitempty"`
	PolicyVersion     int           `json:"policy_version"`
	Items             []ContextItem `json:"items"`
	Brief             string        `json:"brief"`
	ScopeDigest       string        `json:"scope_digest"`
	RenderedDigest    string        `json:"rendered_digest"`
	WorkDigest        string        `json:"work_digest"`
	ReuseKey          string        `json:"context_reuse_key"`
	HostInputBytes    int           `json:"host_input_bytes"`
	InlineItems       int           `json:"inline_items"`
	ReferenceItems    int           `json:"reference_items"`
	HostInputEstimate int           `json:"host_input_estimate"`
	ModelWindowKnown  bool          `json:"model_window_known"`
	NativeObservation string        `json:"native_observation"`
	CreatedAt         string        `json:"created_at"`
}

// ReadReceipt proves one exact host-provided page, not semantic understanding.
type ReadReceipt struct {
	ID         string `json:"id"`
	ManifestID string `json:"manifest_id"`
	Ref        string `json:"ref"`
	Digest     string `json:"digest"`
	Offset     int    `json:"offset"`
	Bytes      int    `json:"bytes"`
	Complete   bool   `json:"complete"`
	CreatedAt  string `json:"created_at"`
}
