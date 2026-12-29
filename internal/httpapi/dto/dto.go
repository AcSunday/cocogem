// Package dto defines the public HTTP wire request and response types.
// cmd/contract reflects exclusively this package to generate OpenAPI and TypeScript types.
package dto

import (
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
)

// Pure domain wire entities re-exported for OpenAPI schema generation.
type (
	Workspace                = domws.Workspace
	Agent                    = domws.Agent
	WorkspaceMember          = domws.WorkspaceMember
	Settings                 = domws.Settings
	RepositoryGrant          = domws.RepositoryGrant
	DeliveryAutomationPolicy = domws.DeliveryAutomationPolicy
	DeliveryAutomation       = domtask.DeliveryAutomation
	ChangeAssessment         = domtask.ChangeAssessment
	RuntimePolicy            = domws.RuntimePolicy
	PRDeliveryPolicy         = domws.PRDeliveryPolicy
	PRDeliveryPolicyOverride = domws.PRDeliveryPolicyOverride

	Thread       = domconv.Thread
	Notification = domconv.Notification
	Delivery     = domconv.Delivery
	Message      = domconv.Message
	Source       = domconv.Source
	SourceImport = domconv.SourceImport
	Artifact     = domconv.Artifact
	ArtifactRef  = domconv.ArtifactRef
	ArtifactFile = domconv.ArtifactFile
	Finding      = domconv.Finding
	Event        = domconv.Event

	NotificationTarget = domconv.NotificationTarget

	RunInput           = domexec.RunInput
	Trajectory         = domexec.Trajectory
	SkillReadReceipt   = domexec.SkillReadReceipt
	TraceStep          = domexec.TraceStep
	TraceAttempt       = domexec.TraceAttempt
	TraceUsage         = domexec.TraceUsage
	AttemptInput       = domexec.AttemptInput
	DispatchReceipt    = domexec.DispatchReceipt
	Outcome            = domexec.Outcome
	EvidenceRef        = domexec.EvidenceRef
	Run                = domexec.Run
	Routing            = domexec.Routing
	Step               = domexec.Step
	Attempt            = domexec.Attempt
	ProcessRef         = domexec.ProcessRef
	StructuredDelivery = domexec.StructuredDelivery
	WorkspaceExecution = domexec.WorkspaceExecution

	BudgetPolicy        = domtask.BudgetPolicy
	BudgetSources       = domtask.BudgetSources
	BudgetAccount       = domtask.BudgetAccount
	AcceptanceCriterion = domtask.AcceptanceCriterion
	TaskRevision        = domtask.TaskRevision
	Task                = domtask.Task
	TaskPRDraft         = domtask.TaskPRDraft
	TaskPRState         = domtask.TaskPRState
	CriterionResult     = domtask.CriterionResult
	DeliveryTarget      = domtask.DeliveryTarget
	CompletionDelivery  = domtask.CompletionDelivery
	CompletionRecord    = domtask.CompletionRecord
	InboxItem           = domtask.InboxItem
	Question            = domtask.Question

	ToolPermissionRequest   = domperm.ToolPermissionRequest
	ConversationGrant       = domperm.ConversationGrant
	ToolInvocationAdmission = domperm.ToolInvocationAdmission
)

// Info is the public wire projection of one discovered skill.
type Info struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Category    string `json:"category,omitempty"`
	Version     string `json:"version"`
	Project     bool   `json:"project,omitempty"`
}

// ModelOptions describes runtime-discovered thinking variants for one model.
type ModelOptions struct {
	ResolvedModel  string   `json:"resolved_model"`
	ThinkingLevels []string `json:"thinking_levels"`
}

// SystemInfo exposes capabilities and verification without server credentials.
type SystemInfo struct {
	Models         []string          `json:"models"`
	Roots          []string          `json:"roots"`
	ModelStatus    string            `json:"model_status"`
	SearchStatus   string            `json:"search_status"`
	SearchProvider string            `json:"search_provider,omitempty"`
	Verified       map[string]string `json:"verified"`
	CSRFToken      string            `json:"csrf_token"`
	Limits         map[string]int    `json:"limits"`
	Executors      []ExecutorInfo    `json:"executors,omitempty"`
	Skills         []Info            `json:"skills,omitempty"`
}

// ExecutorInfo distinguishes installation, adapter/isolation, and model connection.
type ExecutorInfo struct {
	ID           string   `json:"id"`
	Installed    bool     `json:"installed"`
	Version      string   `json:"version"`
	Supported    bool     `json:"supported"`
	Reason       string   `json:"reason"`
	Adapter      string   `json:"adapter"`
	Isolation    string   `json:"isolation"`
	Protocol     string   `json:"protocol"`
	Capabilities []string `json:"capabilities,omitempty"`
	CheckedAt    string   `json:"checked_at,omitempty"`
	Identity     string   `json:"-"`
}

// VerifyInput names the precise CLI, model and optional execution options to verify.
type VerifyInput struct {
	Executor      string `json:"executor,omitempty"`
	Model         string `json:"model,omitempty"`
	ContextSize   int    `json:"context_size,omitempty"`
	ThinkingLevel string `json:"thinking_level,omitempty"`
}

// VerifyReply records explicit provider verification time.
type VerifyReply struct {
	Executor      string         `json:"executor,omitempty"`
	Model         string         `json:"model"`
	ContextSize   int            `json:"context_size,omitempty"`
	ThinkingLevel string         `json:"thinking_level,omitempty"`
	VerifiedAt    string         `json:"verified_at"`
	Executors     []ExecutorInfo `json:"executors,omitempty"`
}

// Page carries a stable list contract and the next opaque cursor.
type Page[T any] struct {
	Items      []T    `json:"items"`
	NextCursor string `json:"next_cursor"`
}

// MessageContentPage is one bounded slice of a message body.
type MessageContentPage struct {
	MessageID        string  `json:"message_id"`
	ContentFormat    string  `json:"content_format"`
	Content          string  `json:"content"`
	ContentBytes     int     `json:"content_bytes"`
	ContentTruncated bool    `json:"content_truncated"`
	HasMore          bool    `json:"has_more"`
	NextCursor       string  `json:"next_cursor,omitempty"`
	Message          Message `json:"message,omitempty"`
}

// EventPage is one bounded slice of a run's persisted event history.
type EventPage struct {
	Items      []Event `json:"items"`
	NextCursor string  `json:"next_cursor"`
}

// ThreadView is a consistent conversation snapshot, with separately paged messages.
type ThreadView struct {
	Thread        Thread        `json:"thread"`
	Messages      Page[Message] `json:"messages"`
	Runs          []Run         `json:"runs"`
	Sources       []Source      `json:"sources"`
	OpenQuestions []Question    `json:"open_questions,omitempty"`
}

// RunView associates the plan, execution attempts and exact event cursor.
type RunView struct {
	Run      Run       `json:"run"`
	Steps    []Step    `json:"steps"`
	Attempts []Attempt `json:"attempts"`
	Cursor   int64     `json:"cursor"`
}

// RetryInput identifies the single step to retry.
type RetryInput struct {
	StepID             string `json:"step_id"`
	ReplacementAgentID string `json:"replacement_agent_id,omitempty"`
}

// WorkspaceInput contains only user-editable fields.
// skill_ids is intentionally absent: shared-skill control is global in Settings.
type WorkspaceInput struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Root        string `json:"root"`
}

type RetryDeliveryInput struct {
	CompletionID    string `json:"completion_id"`
	DeliveryVersion string `json:"delivery_version"`
	Sequence        int    `json:"sequence"`
}

// TaskPRPushInput optionally supplies inline draft edits while pushing a task's branch.
type TaskPRPushInput struct {
	ExpectedHead string `json:"expected_head,omitempty"`
	Title        string `json:"title,omitempty"`
	Body         string `json:"body,omitempty"`
	Draft        *bool  `json:"draft,omitempty"`
}

// SettingsInput is the field-merge body of PATCH /api/v1/settings.
// An omitted or explicit null skill_ids preserves the stored selection; []
// disables all built-in skills; submitting every built-in ID normalizes to null.
type SettingsInput struct {
	DeliveryAutomation   *DeliveryAutomationPolicy `json:"delivery_automation,omitempty"`
	DefaultCoordinatorID *string                   `json:"default_coordinator_id,omitempty"`
	RetentionDays        *int                      `json:"retention_days,omitempty"`
	CollaborationBudget  *BudgetPolicy             `json:"collaboration_budget,omitempty"`
	RuntimePolicy        *RuntimePolicy            `json:"runtime_policy,omitempty"`
	ExecutionMode        *string                   `json:"execution_mode,omitempty"`
	PermissionEpoch      *int                      `json:"permission_epoch,omitempty"`
	AutoApplyOnAccept    *bool                     `json:"auto_apply_on_accept,omitempty"`
	AutoCommitOnAccept   *bool                     `json:"auto_commit_on_accept,omitempty"`
	PRDeliveryPolicy     *PRDeliveryPolicy         `json:"pr_delivery_policy,omitempty"`
	SkillIDs             *[]string                 `json:"skill_ids,omitempty"`
}

// ThreadUpdate edits the supplied fields; omitted settings keep their stored values.
type ThreadUpdate struct {
	Title         string    `json:"title"`
	AgentIDs      *[]string `json:"agent_ids,omitempty"`
	CoordinatorID *string   `json:"coordinator_id,omitempty"`
	ID            string    `json:"id,omitempty"`
	WorkspaceID   string    `json:"workspace_id,omitempty"`
	Revision      int       `json:"revision,omitempty"`
	UpdatedAt     string    `json:"updated_at,omitempty"`
}

// AuthStatus exposes whether the local workspace password has been initialized.
type AuthStatus struct {
	Initialized bool `json:"initialized"`
}

// PasswordInput sets or verifies the local workspace password.
type PasswordInput struct {
	Password string `json:"password"`
}

// SessionReply returns the session CSRF token; the session secret stays HttpOnly.
type SessionReply struct {
	CSRFToken string `json:"csrf_token"`
}

// FeedbackInput edits only human feedback on an immutable artifact version.
type FeedbackInput struct {
	Feedback string `json:"feedback"`
}

// DeleteReply confirms which object was removed.
type DeleteReply struct {
	ID      string `json:"id"`
	PurgeAt string `json:"purge_at,omitempty"`
}

// TrashItem is one recoverable conversation with its workspace label.
type TrashItem struct {
	Thread        Thread `json:"thread"`
	WorkspaceName string `json:"workspace_name"`
}

// TrashList is the full bounded local trash projection.
type TrashList struct {
	Items []TrashItem `json:"items"`
}

// Directory is a selectable local folder.
type Directory struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// DirectoryListing contains immediate child folders and an allowed parent.
type DirectoryListing struct {
	Path      string      `json:"path"`
	Parent    string      `json:"parent"`
	Items     []Directory `json:"items"`
	Truncated bool        `json:"truncated"`
}

// BootstrapInput starts the first workspace/conversation atomically.
type BootstrapInput struct {
	WorkspaceID string `json:"workspace_id,omitempty"`
	Title       string `json:"title"`
}

// BootstrapReply returns the initialized workspace, thread and members.
type BootstrapReply struct {
	Workspace Workspace `json:"workspace"`
	Thread    Thread    `json:"thread"`
	Agents    []Agent   `json:"agents"`
}

// CandidateVerification describes settlement evidence for an unapplied candidate tree.
type CandidateVerification struct {
	State         string   `json:"state"`
	ChangedPaths  []string `json:"changed_paths,omitempty"`
	DiffSourceIDs []string `json:"diff_source_ids,omitempty"`
	TestSourceIDs []string `json:"test_source_ids,omitempty"`
	TreeDigest    string   `json:"tree_digest,omitempty"`
	Reason        string   `json:"reason,omitempty"`
	HygieneHints  []string `json:"hygiene_hints,omitempty"`
}

// CandidateView pairs one unapplied execution directory with its verification verdict.
type CandidateView struct {
	Execution    WorkspaceExecution    `json:"execution"`
	Verification CandidateVerification `json:"verification"`
}

// CandidateList wraps a thread's unapplied candidates.
type CandidateList struct {
	Items []CandidateView `json:"items"`
}

// CandidateDiffReply returns a unified diff for one candidate execution.
type CandidateDiffReply struct {
	ID   string `json:"id"`
	Diff string `json:"diff"`
}

// CandidateBranchReply returns the exported git branch name for one candidate.
type CandidateBranchReply struct {
	ID     string `json:"id"`
	Branch string `json:"branch"`
}

// ThreadFileView returns a bounded file/diff preview scoped to a thread.
type ThreadFileView struct {
	Kind           string `json:"kind"`
	Path           string `json:"path"`
	DisplayPath    string `json:"display_path"`
	RootKind       string `json:"root_kind"`
	MediaType      string `json:"media_type,omitempty"`
	RawURL         string `json:"raw_url,omitempty"`
	Content        string `json:"content"`
	StartLine      int    `json:"start_line"`
	EndLine        int    `json:"end_line"`
	TotalLines     int    `json:"total_lines"`
	HighlightStart int    `json:"highlight_start,omitempty"`
	HighlightEnd   int    `json:"highlight_end,omitempty"`
	Truncated      bool   `json:"truncated"`
	Diff           string `json:"diff,omitempty"`
	DiffSourceID   string `json:"diff_source_id,omitempty"`
	SourceID       string `json:"source_id,omitempty"`
}

// StudioSnapshot projects one workspace's live Studio view.
type StudioSnapshot struct {
	WorkspaceID        string                `json:"workspace_id"`
	WorkspaceName      string                `json:"workspace_name"`
	UpdatedAt          string                `json:"updated_at"`
	Threads            []StudioThread        `json:"threads"`
	Agents             []StudioAgentActivity `json:"agents"`
	Relays             []StudioRelay         `json:"relays"`
	PendingPermissions []StudioPermission    `json:"pending_permissions"`
	Artifacts          []StudioArtifact      `json:"artifacts"`
}

// StudioThread summarizes a workspace conversation for the Studio thread filter.
type StudioThread struct {
	ID                 string `json:"id"`
	Title              string `json:"title"`
	Status             string `json:"status"`
	TaskID             string `json:"task_id,omitempty"`
	ActiveRunID        string `json:"active_run_id,omitempty"`
	PendingPermissions int    `json:"pending_permissions"`
	UpdatedAt          string `json:"updated_at"`
}

// StudioAgentActivity projects one workspace member's live state into a Studio station.
type StudioAgentActivity struct {
	AgentID         string `json:"agent_id"`
	DisplayName     string `json:"display_name"`
	Handle          string `json:"handle"`
	Avatar          string `json:"avatar"`
	Executor        string `json:"executor"`
	Model           string `json:"model"`
	Enabled         bool   `json:"enabled"`
	State           string `json:"state"`
	Station         string `json:"station"`
	ThreadID        string `json:"thread_id,omitempty"`
	ThreadTitle     string `json:"thread_title,omitempty"`
	RunID           string `json:"run_id,omitempty"`
	StepID          string `json:"step_id,omitempty"`
	Role            string `json:"role,omitempty"`
	ActivitySummary string `json:"activity_summary,omitempty"`
	UpdatedAt       string `json:"updated_at,omitempty"`
}

// StudioRelay describes an active or recent peer-to-peer handoff between two members.
type StudioRelay struct {
	FromAgentID string `json:"from_agent_id"`
	ToAgentID   string `json:"to_agent_id"`
	ThreadID    string `json:"thread_id"`
	RunID       string `json:"run_id"`
	StepID      string `json:"step_id"`
	Role        string `json:"role"`
	Status      string `json:"status"`
}

// StudioPermission pairs a pending permission request with display metadata.
type StudioPermission struct {
	Request     ToolPermissionRequest `json:"request"`
	ThreadTitle string                `json:"thread_title"`
	AgentName   string                `json:"agent_name"`
}

// StudioArtifact summarizes an exact accepted workspace deliverable.
type StudioArtifact struct {
	ID          string `json:"id"`
	Version     int    `json:"version"`
	ThreadID    string `json:"thread_id"`
	ThreadTitle string `json:"thread_title"`
	RunID       string `json:"run_id"`
	Type        string `json:"type"`
	Title       string `json:"title"`
	CreatedAt   string `json:"created_at"`
}

// PermissionRequestList wraps thread permission requests.
type PermissionRequestList struct {
	Items []ToolPermissionRequest `json:"items"`
}

// ConversationGrantList wraps thread conversation grants.
type ConversationGrantList struct {
	Items []ConversationGrant `json:"items"`
}

// PermissionDecisionInput is the request body for settling a permission request.
type PermissionDecisionInput struct {
	DecisionActiveMS int64  `json:"decision_active_ms,omitempty"`
	Decision         string `json:"decision"`
	RequestID        string `json:"request_id"`
	GrantScope       string `json:"grant_scope,omitempty"`
}

// NotificationList returns recent global notifications and unread count.
type NotificationList struct {
	Items       []Notification `json:"items"`
	UnreadCount int            `json:"unread_count"`
}

// NotificationInput creates a persisted global notification entry.
type NotificationInput struct {
	Kind        string `json:"kind"`
	Title       string `json:"title"`
	Detail      string `json:"detail,omitempty"`
	Source      string `json:"source,omitempty"`
	WorkspaceID string `json:"workspace_id,omitempty"`
	ThreadID    string `json:"thread_id,omitempty"`
	TaskID      string `json:"task_id,omitempty"`
	ActionLabel string `json:"action_label,omitempty"`
}

// ThreadUnreadInput updates a thread's read/unread state without changing revision.
type ThreadUnreadInput struct {
	Unread bool `json:"unread"`
}

// UnreadCountReply confirms the remaining unread notification count.
type UnreadCountReply struct {
	UnreadCount int `json:"unread_count"`
}
