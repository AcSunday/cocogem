// Package execution defines pure run, step, attempt, candidate execution,
// native execution session and structured delivery entities.
package execution

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/AcSunday/cocogem/internal/domain/conversation"
	"github.com/AcSunday/cocogem/internal/domain/task"
	"github.com/AcSunday/cocogem/internal/domain/workspace"
)

// Structured delivery bounds enforced without silent truncation.
const (
	MaxCommitSubjectChars = 72
	MaxSummaryBulletChars = 120
	MinSummaryBullets     = 1
	MaxSummaryBullets     = 5
	MaxRiskBulletChars    = 120
	MaxRiskBullets        = 3
)

// RunInput is a user's request, independent of a particular provider protocol.
type RunInput struct {
	Message       string                     `json:"message"`
	Targets       []string                   `json:"targets"`
	SourceURLs    []string                   `json:"source_urls"`
	SourceIDs     []string                   `json:"source_ids"`
	ArtifactRefs  []conversation.ArtifactRef `json:"artifact_refs"`
	ResearchScope string                     `json:"research_scope"`
	RetryOfRunID  string                     `json:"retry_of_run_id"`
	PlanOnly      bool                       `json:"plan_only,omitempty"`
	Audience      string                     `json:"audience,omitempty"`
	VisibleTo     []string                   `json:"visible_to,omitempty"`
}

// UserAudienceMeta returns the canonical audience metadata implied by this user
// turn input (private with normalized visible_to when Audience=="private",
// otherwise public).
func (in RunInput) UserAudienceMeta() conversation.AudienceMeta {
	if in.Audience == conversation.AudiencePrivate {
		return conversation.AudienceMeta{
			Audience:  conversation.AudiencePrivate,
			VisibleTo: conversation.NormalizeVisibleTo(in.VisibleTo...),
		}
	}
	return conversation.AudienceMeta{Audience: conversation.AudiencePublic}
}

// Routing records the accepted recipient decision independently of provider wire data.
type Routing struct {
	Decision      string   `json:"decision"`
	Targets       []string `json:"targets"`
	Explanation   string   `json:"explanation"`
	Clarification string   `json:"clarification"`
}

// ExecutionPolicy is the parsed policy frozen when a run is accepted.
type ExecutionPolicy struct {
	RunTimeout    time.Duration `json:"run_timeout_ns"`
	StepTimeout   time.Duration `json:"step_timeout_ns"`
	FirstResponse time.Duration `json:"first_response_ns"`
	Stall         time.Duration `json:"stall_ns"`
	StallAction   string        `json:"stall_action"`
}

// StructuredDelivery is the model-authored, host-validated commit & PR summary
// submitted via the scoped submit_delivery tool.
type StructuredDelivery struct {
	Risk           *DeliveryRisk `json:"risk,omitempty"`
	AssessedTree   string        `json:"assessed_tree,omitempty"`
	CommitSubject  string        `json:"commit_subject"`
	SummaryBullets []string      `json:"summary_bullets"`
	Risks          []string      `json:"risks,omitempty"`
	SubmittedBy    string        `json:"submitted_by,omitempty"`
	StepID         string        `json:"step_id,omitempty"`
	SubmittedAt    string        `json:"submitted_at,omitempty"`
}

// ValidateStructuredDelivery enforces hard single-line, length, and count limits
// without silent truncation so the calling member can compress and retry cleanly.
func ValidateStructuredDelivery(d StructuredDelivery) error {
	if err := d.Risk.Validate(); err != nil {
		return err
	}
	rawSubject := d.CommitSubject
	if strings.ContainsAny(rawSubject, "\r\n") {
		return errors.New("commit_subject must be single-line without newlines; rewrite as one line <= 72 chars and retry")
	}
	subject := strings.TrimSpace(rawSubject)
	if subject == "" {
		return errors.New("commit_subject is required (single-line <= 72 chars)")
	}
	if n := utf8.RuneCountInString(subject); n > MaxCommitSubjectChars {
		return fmt.Errorf("commit_subject must be single-line <= %d chars (got %d); shorten and retry", MaxCommitSubjectChars, n)
	}
	if len(d.SummaryBullets) < MinSummaryBullets {
		return fmt.Errorf("summary_bullets requires %d to %d concise bullets (got 0); add at least 1 net-change bullet and retry", MinSummaryBullets, MaxSummaryBullets)
	}
	if len(d.SummaryBullets) > MaxSummaryBullets {
		return fmt.Errorf("summary_bullets must have at most %d items (got %d); merge bullets and retry", MaxSummaryBullets, len(d.SummaryBullets))
	}
	for i, raw := range d.SummaryBullets {
		if strings.ContainsAny(raw, "\r\n") {
			return fmt.Errorf("summary_bullets[%d] must be single-line without newlines; rewrite and retry", i)
		}
		bullet := strings.TrimSpace(raw)
		if bullet == "" {
			return fmt.Errorf("summary_bullets[%d] must not be empty; remove or fill it and retry", i)
		}
		if n := utf8.RuneCountInString(bullet); n > MaxSummaryBulletChars {
			return fmt.Errorf("summary_bullets[%d] must be <= %d chars (got %d); shorten and retry", i, MaxSummaryBulletChars, n)
		}
	}
	if len(d.Risks) > MaxRiskBullets {
		return fmt.Errorf("risks must have at most %d items (got %d); keep only the highest-signal risks and retry", MaxRiskBullets, len(d.Risks))
	}
	for i, raw := range d.Risks {
		if strings.ContainsAny(raw, "\r\n") {
			return fmt.Errorf("risks[%d] must be single-line without newlines; rewrite and retry", i)
		}
		risk := strings.TrimSpace(raw)
		if risk == "" {
			return fmt.Errorf("risks[%d] must not be empty; remove or fill it and retry", i)
		}
		if n := utf8.RuneCountInString(risk); n > MaxRiskBulletChars {
			return fmt.Errorf("risks[%d] must be <= %d chars (got %d); shorten and retry", i, MaxRiskBulletChars, n)
		}
	}
	return nil
}

// Run snapshots one bounded execution and owns its single terminal status.
type Run struct {
	ID            string            `json:"id"`
	WorkspaceID   string            `json:"workspace_id"`
	ThreadID      string            `json:"thread_id"`
	Input         RunInput          `json:"input"`
	Routing       Routing           `json:"routing"`
	RetryOfStepID string            `json:"retry_of_step_id,omitempty"`
	Method        string            `json:"method,omitempty"`
	Agents        []workspace.Agent `json:"agents"`
	CoordinatorID string            `json:"coordinator_id,omitempty"`
	// SkillIDs is the resolved built-in selection frozen at admission. nil
	// means this Run predates the global Skills setting and falls back to the
	// workspace snapshot it carries. Must NOT carry omitempty so [] survives
	// SQLite round-trips without looking like a legacy nil Run.
	SkillIDs []string `json:"skill_ids"`
	// SkillVersions freezes the exact id -> version map admitted for this Run.
	// Must NOT carry omitempty so an empty map {} (all skills disabled) survives
	// SQLite and JSON round-trips instead of decoding back as nil.
	SkillVersions            map[string]string      `json:"skill_versions"`
	SkillSnapshot            string                 `json:"skill_snapshot,omitempty"`
	ChainRootRunID           string                 `json:"chain_root_run_id,omitempty"`
	SkillBundleDigest        string                 `json:"bundle_digest,omitempty"`
	Workspace                workspace.Workspace    `json:"workspace"`
	ExecutionPolicy          *ExecutionPolicy       `json:"execution_policy,omitempty"`
	CollaborationPolicy      *task.BudgetPolicy     `json:"collaboration_policy,omitempty"`
	RequestedExecutionMode   string                 `json:"requested_execution_mode,omitempty"`
	EffectiveExecutionMode   string                 `json:"effective_execution_mode,omitempty"`
	PermissionEpoch          int                    `json:"permission_epoch,omitempty"`
	EnforcedCapabilities     []string               `json:"enforced_capabilities,omitempty"`
	UnenforcedConstraints    []string               `json:"unenforced_constraints,omitempty"`
	TaskID                   string                 `json:"task_id,omitempty"`
	TaskIntake               bool                   `json:"task_intake,omitempty"`
	TaskPromotionStepID      string                 `json:"task_promotion_step_id,omitempty"`
	TaskPromotionDigest      string                 `json:"task_promotion_digest,omitempty"`
	TaskRevision             int                    `json:"task_revision,omitempty"`
	EvaluationGeneration     int                    `json:"evaluation_generation,omitempty"`
	PolicyVersion            int                    `json:"policy_version,omitempty"`
	BudgetAccountID          string                 `json:"budget_account_id,omitempty"`
	GrantSnapshot            string                 `json:"grant_snapshot_digest,omitempty"`
	GrantActions             []string               `json:"grant_actions,omitempty"`
	ContextRef               string                 `json:"context_manifest_id,omitempty"`
	ExecutionRef             string                 `json:"execution_ref,omitempty"`
	ExecutionRoot            string                 `json:"execution_root,omitempty"`
	TaskDirectory            string                 `json:"task_directory,omitempty"`
	OutputBaseline           map[string]string      `json:"output_baseline,omitempty"`
	InputDigest              string                 `json:"input_snapshot_digest,omitempty"`
	ContinuedFromRun         string                 `json:"continued_from_run_id,omitempty"`
	AutomaticContinuation    bool                   `json:"automatic_continuation,omitempty"`
	WriteBranch              bool                   `json:"write_branch,omitempty"`
	ChangeTarget             *task.ChangeTarget     `json:"change_target,omitempty"`
	ChangeStepID             string                 `json:"change_step_id,omitempty"`
	BudgetReserved           bool                   `json:"budget_reserved,omitempty"`
	BudgetStarted            bool                   `json:"budget_started,omitempty"`
	BudgetIssueID            string                 `json:"budget_issue_id,omitempty"`
	ProgressDigest           string                 `json:"progress_digest,omitempty"`
	ProgressObserved         bool                   `json:"progress_observed,omitempty"`
	ReservationReleaseReason string                 `json:"reservation_release_reason,omitempty"`
	Status                   string                 `json:"status"`
	FailureKind              string                 `json:"failure_kind,omitempty"`
	Error                    string                 `json:"error"`
	RecoveryCount            int                    `json:"recovery_count,omitempty"`
	RecoveredAt              string                 `json:"recovered_at,omitempty"`
	RecoveryNote             string                 `json:"recovery_note,omitempty"`
	CreatedAt                string                 `json:"created_at"`
	StartedAt                string                 `json:"started_at,omitempty"`
	DeadlineAt               string                 `json:"deadline_at,omitempty"`
	PolicyAdoptedAt          string                 `json:"policy_adopted_at,omitempty"`
	FinishedAt               string                 `json:"finished_at"`
	Delivery                 *conversation.Delivery `json:"delivery,omitempty"`
	StructuredDelivery       *StructuredDelivery    `json:"structured_delivery,omitempty"`
}

// InitialDelivery distinguishes a delegated first run (it also consumes an
// automatic budget slot) from the follow-up that already tried to verify it.
func (r Run) InitialDelivery() bool {
	return !r.AutomaticContinuation || r.ContinuedFromRun == ""
}

// EffectiveSkillIDs returns the built-in skill selection this Run must re-hash
// with. Modern Runs materialize SkillIDs at admission (non-nil); legacy Runs
// without SkillIDs fall back to their frozen Workspace snapshot.
func (r Run) EffectiveSkillIDs() []string {
	if r.SkillIDs != nil {
		return r.SkillIDs
	}
	return r.Workspace.SkillIDs
}

// ProjectRoot is the candidate execution tree when one was prepared; source
// authorization continues to use Workspace.Root, the canonical user binding.
func (r Run) ProjectRoot() string {
	if r.ExecutionRoot != "" {
		return r.ExecutionRoot
	}
	if r.Workspace.Root != "" {
		return r.Workspace.Root
	}
	return r.TaskDirectory
}

// Terminal is the authoritative run-status classifier.
func Terminal(s string) bool {
	return slices.Contains([]string{"succeeded", "failed", "canceled", "interrupted", "yielded"}, s)
}

// IsDeliveredArtifact reports whether this exact artifact version belongs to the
// run's committed delivery.
func IsDeliveredArtifact(run Run, artifact conversation.Artifact) bool {
	if artifact.RunID != run.ID {
		return false
	}
	if run.Delivery == nil {
		return Terminal(run.Status)
	}
	if run.Status != "succeeded" {
		return false
	}
	for _, ref := range run.Delivery.ArtifactRefs {
		if ref.ID == artifact.ID && ref.Version == artifact.Version {
			return true
		}
	}
	return false
}

// FinalArtifacts filters artifacts already scoped to one thread down to the
// exact versions delivered by this run.
func FinalArtifacts(run Run, artifacts []conversation.Artifact) []conversation.Artifact {
	final := make([]conversation.Artifact, 0, len(artifacts))
	for _, artifact := range artifacts {
		if IsDeliveredArtifact(run, artifact) {
			final = append(final, artifact)
		}
	}
	return final
}

// Step describes one member's work and the exact upstream results it can consume.
type Step struct {
	ResourceWait      *task.ResourceWait `json:"resource_wait,omitempty"`
	Reassignment      *task.Reassignment `json:"reassignment,omitempty"`
	RetryConnectionID string             `json:"retry_connection_id,omitempty"`
	ID                string             `json:"id"`
	RunID             string             `json:"run_id"`
	AgentID           string             `json:"agent_id"`
	AgentName         string             `json:"agent_name"`
	Role              string             `json:"role"`
	Instruction       string             `json:"instruction"`
	DependsOn         []string           `json:"depends_on"`
	Status            string             `json:"status"`
	FailureKind       string             `json:"failure_kind,omitempty"`
	Error             string             `json:"error"`
	Kind              string             `json:"kind,omitempty"`
	FromStepID        string             `json:"from_step_id,omitempty"`
	FromAgentID       string             `json:"from_agent_id,omitempty"`
	FromAttemptID     string             `json:"from_attempt_id,omitempty"`
	RetryOfStepID     string             `json:"retry_of_step_id,omitempty"`
	RequestID         string             `json:"request_id,omitempty"`
	ContextRefs       []string           `json:"context_refs,omitempty"`
	ContinuationID    string             `json:"continuation_id,omitempty"`
	Converged         bool               `json:"converged,omitempty"`
	ReadOnly          bool               `json:"read_only,omitempty"`
	ReviewVerdict     string             `json:"review_verdict,omitempty"`
	ReviewEvidence    *ReviewEvidence    `json:"review_evidence,omitempty"`
	Depth             int                `json:"depth,omitempty"`
	AttemptCount      int                `json:"attempt_count,omitempty"`
	StartedAt         string             `json:"started_at,omitempty"`
	DeadlineAt        string             `json:"deadline_at,omitempty"`
	Audience          string             `json:"audience,omitempty"`
	VisibleTo         []string           `json:"visible_to,omitempty"`
	BlindBatchID      string             `json:"blind_batch_id,omitempty"`
	UnsealedAt        string             `json:"unsealed_at,omitempty"`
}

// AudienceMeta returns the step's visibility boundary.
func (s Step) AudienceMeta() conversation.AudienceMeta {
	return conversation.AudienceMeta{
		Audience:     s.Audience,
		VisibleTo:    s.VisibleTo,
		BlindBatchID: s.BlindBatchID,
		UnsealedAt:   s.UnsealedAt,
	}
}

// VisibleToMember reports whether memberID may observe this step and its outputs.
func (s Step) VisibleToMember(memberID string) bool {
	return s.AudienceMeta().VisibleToMember(memberID)
}

// ApplyAudience copies audience visibility fields onto the step.
func (s *Step) ApplyAudience(meta conversation.AudienceMeta) {
	s.Audience = meta.Audience
	s.VisibleTo = slices.Clone(meta.VisibleTo)
	s.BlindBatchID = meta.BlindBatchID
	s.UnsealedAt = meta.UnsealedAt
}

// Attempt records one execution try for a logical step; retries never rewrite
// the previous attempt's evidence.
type Attempt struct {
	ID                  string                 `json:"id"`
	RunID               string                 `json:"run_id"`
	StepID              string                 `json:"step_id"`
	Number              int                    `json:"number"`
	Status              string                 `json:"status"`
	Reason              string                 `json:"reason,omitempty"`
	Executor            string                 `json:"executor,omitempty"`
	Model               string                 `json:"model,omitempty"`
	ResolvedModel       string                 `json:"resolved_model,omitempty"`
	ConnectionID        string                 `json:"connection_identity,omitempty"`
	Adapter             string                 `json:"adapter,omitempty"`
	CLIVersion          string                 `json:"cli_version,omitempty"`
	CLIProgram          string                 `json:"cli_program,omitempty"`
	CLIIdentity         string                 `json:"cli_identity,omitempty"`
	SessionID           string                 `json:"session_id,omitempty"`
	SessionMode         string                 `json:"session_mode,omitempty"`
	ExecutionSessionRef string                 `json:"execution_session_ref,omitempty"`
	SessionFingerprint  string                 `json:"session_fingerprint,omitempty"`
	Recovery            string                 `json:"recovery,omitempty"`
	RecoveredFrom       string                 `json:"recovered_from,omitempty"`
	FailureKind         string                 `json:"failure_kind,omitempty"`
	InputPlanDigest     string                 `json:"input_plan_digest,omitempty"`
	MemorySetDigest     string                 `json:"memory_set_digest,omitempty"`
	CheckpointStart     string                 `json:"checkpoint_start_digest,omitempty"`
	CheckpointDigest    string                 `json:"checkpoint_digest,omitempty"`
	DraftArtifact       *conversation.Artifact `json:"draft_artifact,omitempty"`
	SourceIDs           []string               `json:"source_ids,omitempty"`
	UsageKnown          bool                   `json:"usage_known,omitempty"`
	UsageCompleteness   string                 `json:"usage_completeness,omitempty"`
	InputTokens         int64                  `json:"input_tokens,omitempty"`
	OutputTokens        int64                  `json:"output_tokens,omitempty"`
	CacheReadTokens     int64                  `json:"cache_read_tokens,omitempty"`
	CacheCreationTokens int64                  `json:"cache_creation_tokens,omitempty"`
	ReportedCostUSD     float64                `json:"reported_cost_usd,omitempty"`
	CostKnown           bool                   `json:"cost_known,omitempty"`
	LivenessWarning     *LivenessWarning       `json:"liveness_warning,omitempty"`
	Process             *ProcessRef            `json:"process,omitempty"`
	StartedAt           string                 `json:"started_at"`
	LastProgress        string                 `json:"last_progress_at,omitempty"`
	FinishedAt          string                 `json:"finished_at,omitempty"`
	Error               string                 `json:"error,omitempty"`
}

// LivenessWarning is the last observed silence warning for one attempt.
type LivenessWarning struct {
	State          string `json:"state"`
	SilenceSeconds int    `json:"silence_seconds"`
	LastEventType  string `json:"last_event_type"`
	ProcessAlive   bool   `json:"process_alive"`
	ToolActive     bool   `json:"tool_active"`
	ActiveTool     string `json:"active_tool,omitempty"`
	LastProgressAt string `json:"last_progress_at,omitempty"`
	ObservedAt     string `json:"observed_at"`
}

// ProcessRef is the persisted ownership proof for a native child process.
type ProcessRef struct {
	PID        int    `json:"pid"`
	PGID       int    `json:"pgid,omitempty"`
	Start      string `json:"start,omitempty"`
	Executable string `json:"executable,omitempty"`
}

// RunClaim serializes recovery and dispatch between live server instances.
type RunClaim struct {
	RunID      string `json:"run_id"`
	OwnerID    string `json:"owner_id"`
	OwnerPID   int    `json:"owner_pid"`
	OwnerStart string `json:"owner_start"`
	ClaimedAt  string `json:"claimed_at"`
}

// WorkspaceExecution owns an isolated candidate directory and its durable lease.
type WorkspaceExecution struct {
	ID                string            `json:"id"`
	WorkspaceID       string            `json:"workspace_id"`
	ThreadID          string            `json:"thread_id"`
	TaskID            string            `json:"task_id,omitempty"`
	ContinuityScopeID string            `json:"continuity_scope_id,omitempty"`
	Kind              string            `json:"kind"`
	Path              string            `json:"path"`
	CanonicalRoot     string            `json:"canonical_root"`
	BaseRevision      string            `json:"base_revision"`
	BaseSnapshotOID   string            `json:"base_snapshot_oid,omitempty"`
	PRMode            bool              `json:"pr_mode,omitempty"`
	BaseBranch        string            `json:"base_branch,omitempty"`
	BranchName        string            `json:"branch_name,omitempty"`
	SnapshotOIDs      []string          `json:"snapshot_oids,omitempty"`
	LastCommittedOID  string            `json:"last_committed_oid,omitempty"`
	BaseTreeDigest    string            `json:"base_tree_digest,omitempty"`
	BaseFiles         map[string]string `json:"base_files,omitempty"`
	TreeDigest        string            `json:"tree_digest"`
	OwnerMemberID     string            `json:"owner_member_id"`
	LeaseOwner        string            `json:"lease_owner"`
	LeaseEpoch        int               `json:"lease_epoch"`
	LeaseExpiresAt    string            `json:"lease_expires_at"`
	Status            string            `json:"status"`
	Observation       string            `json:"observation_completeness"`
	CreatedAt         string            `json:"created_at"`
	UpdatedAt         string            `json:"updated_at"`
}

// ExecutionSession is disposable native context with explicit exposure and
// revocation metadata; WorkRecord remains the canonical recovery source.
type ExecutionSession struct {
	ID                      string   `json:"id"`
	ThreadID                string   `json:"thread_id"`
	TaskID                  string   `json:"task_id,omitempty"`
	ContinuityScopeID       string   `json:"continuity_scope_id,omitempty"`
	MemberID                string   `json:"member_id"`
	Role                    string   `json:"role"`
	WorkRoot                string   `json:"work_root,omitempty"`
	ExecutionBranch         string   `json:"execution_branch"`
	Fingerprint             string   `json:"fingerprint"`
	ContextEpoch            int      `json:"context_epoch"`
	VisibilityEpoch         int      `json:"visibility_epoch"`
	ExposedRefs             []string `json:"exposed_refs"`
	AcknowledgedExposedRefs []string `json:"acknowledged_exposed_refs,omitempty"`
	ExposureDigest          string   `json:"exposure_scope_digest"`
	NativeSessionID         string   `json:"native_session_id,omitempty"`
	Adapter                 string   `json:"adapter"`
	Acknowledgement         string   `json:"acknowledgement"`
	Status                  string   `json:"status"`
	CreatedAt               string   `json:"created_at"`
	UpdatedAt               string   `json:"updated_at"`
}
