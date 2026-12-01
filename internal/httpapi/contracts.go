package httpapi

import (
	"github.com/AcSunday/cocogem/internal/project"
	"github.com/AcSunday/cocogem/internal/skills"
	"github.com/AcSunday/cocogem/internal/store"
	w "github.com/AcSunday/cocogem/internal/workspace"
)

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
	Skills         []skills.Info     `json:"skills,omitempty"`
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
	// Identity binds a verification to the exact installed program, not just a version.
	Identity string `json:"-"`
}

// VerifyInput names the precise CLI, model and optional execution options to
// verify using a public prompt. Omitted options keep the CLI's own defaults.
type VerifyInput struct {
	Executor      string `json:"executor,omitempty"`
	Model         string `json:"model,omitempty"`
	ContextSize   int    `json:"context_size,omitempty"`
	ThinkingLevel string `json:"thinking_level,omitempty"`
}

// Page carries a stable list contract and the next opaque cursor.
type Page[T any] struct {
	Items      []T    `json:"items"`
	NextCursor string `json:"next_cursor"`
}

// ThreadView is a consistent conversation snapshot, with separately paged messages.
type ThreadView struct {
	Thread        w.Thread        `json:"thread"`
	Messages      Page[w.Message] `json:"messages"`
	Runs          []w.Run         `json:"runs"`
	Sources       []w.Source      `json:"sources"`
	OpenQuestions []w.Question    `json:"open_questions,omitempty"`
}

// MessageContentPage is one bounded slice of a message body.
type MessageContentPage = store.MessageContentPage

// EventPage is one bounded slice of a run's persisted event history.
type EventPage = store.EventPage

// RunView associates the plan, execution attempts and exact event cursor.
type RunView struct {
	Run      w.Run       `json:"run"`
	Steps    []w.Step    `json:"steps"`
	Attempts []w.Attempt `json:"attempts"`
	Cursor   int64       `json:"cursor"`
}

// ContextView separates startup input, managed captures and host-delivered pages.
type ContextView struct {
	Manifest w.ContextManifest `json:"manifest"`
	Appended []w.ContextItem   `json:"appended"`
	Receipts []w.ReadReceipt   `json:"receipts"`
}

// WorkspaceInput contains only user-editable fields.
type WorkspaceInput struct {
	Name               string                      `json:"name"`
	Description        string                      `json:"description"`
	Root               string                      `json:"root"`
	RepoURL            string                      `json:"repo_url,omitempty"`
	BaseBranch         string                      `json:"base_branch,omitempty"`
	PRProvider         string                      `json:"pr_provider,omitempty"`
	PRCustomCommand    string                      `json:"pr_custom_command,omitempty"`
	PRDeliveryOverride *w.PRDeliveryPolicyOverride `json:"pr_delivery_override,omitempty"`
	SkillIDs           []string                    `json:"skill_ids"`
}

// TaskPRPushInput optionally supplies inline draft edits while pushing a task's
// branch and creating or updating its PR/MR.
type TaskPRPushInput struct {
	Title string `json:"title,omitempty"`
	Body  string `json:"body,omitempty"`
	Draft *bool  `json:"draft,omitempty"`
}

// SettingsInput is the field-merge body of PATCH /api/v1/settings. An omitted
// field keeps its stored value, so the permission page never clears the
// collaboration defaults and saving collaboration never resets the permission.
// The path and If-Match remain authoritative for the revision.
type SettingsInput struct {
	DefaultCoordinatorID *string `json:"default_coordinator_id,omitempty"`
	// RetentionDays is optional; nil keeps the current value. An explicit
	// out-of-range value is rejected.
	RetentionDays *int `json:"retention_days,omitempty"`
	// CollaborationBudget is optional; nil preserves the current global default
	// and never mutates existing task accounts.
	CollaborationBudget *w.BudgetPolicy `json:"collaboration_budget,omitempty"`
	// RuntimePolicy is optional; nil preserves the stored runtime configuration.
	RuntimePolicy *w.RuntimePolicy `json:"runtime_policy,omitempty"`
	// ExecutionMode is the single global permission choice. Omitted keeps the
	// stored value; a real change advances the server-owned permission epoch.
	ExecutionMode *string `json:"execution_mode,omitempty"`
	// PermissionEpoch is server-owned. It is accepted only to reject a client
	// that tries to set it, never to overwrite the stored epoch.
	PermissionEpoch *int `json:"permission_epoch,omitempty"`
	// AutoApplyOnAccept controls whether passing human acceptance automatically
	// applies pending candidate code changes to the bound project.
	AutoApplyOnAccept *bool `json:"auto_apply_on_accept,omitempty"`
	// AutoCommitOnAccept controls whether auto-applied changes in a Git repo
	// are automatically committed with only the applied paths staged.
	AutoCommitOnAccept *bool `json:"auto_commit_on_accept,omitempty"`
	// PRDeliveryPolicy controls global defaults for remote-connected Git workspaces.
	PRDeliveryPolicy *w.PRDeliveryPolicy `json:"pr_delivery_policy,omitempty"`
}

// patch converts the wire body into the service-level field merge.
func (in SettingsInput) patch() project.SettingsPatch {
	if in.PermissionEpoch != nil {
		return project.SettingsPatch{RejectEpoch: true}
	}
	return project.SettingsPatch{
		DefaultCoordinatorID: in.DefaultCoordinatorID,
		RetentionDays:        in.RetentionDays,
		CollaborationBudget:  in.CollaborationBudget,
		RuntimePolicy:        in.RuntimePolicy,
		ExecutionMode:        in.ExecutionMode,
		AutoApplyOnAccept:    in.AutoApplyOnAccept,
		AutoCommitOnAccept:   in.AutoCommitOnAccept,
		PRDeliveryPolicy:     in.PRDeliveryPolicy,
	}
}

// ThreadUpdate edits the supplied fields; omitted settings keep their stored values.
type ThreadUpdate struct {
	Title         string    `json:"title"`
	AgentIDs      *[]string `json:"agent_ids,omitempty"`
	CoordinatorID *string   `json:"coordinator_id,omitempty"`

	// Legacy full-thread fields accept old clients; they are ignored because the
	// path and If-Match remain authoritative for identity and revision.
	ID          string `json:"id,omitempty"`
	WorkspaceID string `json:"workspace_id,omitempty"`
	Revision    int    `json:"revision,omitempty"`
	UpdatedAt   string `json:"updated_at,omitempty"`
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

// FeedbackInput edits only human feedback, never immutable report content.
type FeedbackInput struct {
	Feedback string `json:"feedback"`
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

// DeleteReply confirms which object was removed. A soft-deleted thread also
// reports when it will be purged.
type DeleteReply struct {
	ID      string `json:"id"`
	PurgeAt string `json:"purge_at,omitempty"`
}

// TrashItem is one recoverable conversation with its workspace label.
type TrashItem struct {
	Thread        w.Thread `json:"thread"`
	WorkspaceName string   `json:"workspace_name"`
}

// TrashList is the full bounded local trash projection.
type TrashList struct {
	Items []TrashItem `json:"items"`
}
