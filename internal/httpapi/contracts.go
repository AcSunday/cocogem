package httpapi

import (
	"github.com/AcSunday/cocogem/internal/app/permissionsvc"
	"github.com/AcSunday/cocogem/internal/httpapi/dto"
	"github.com/AcSunday/cocogem/internal/skill"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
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
	Skills         []skill.Info      `json:"skills,omitempty"`
}

// Public wire DTO aliases shared directly with internal/httpapi/dto.
type (
	ExecutorInfo       = dto.ExecutorInfo
	VerifyInput        = dto.VerifyInput
	VerifyReply        = dto.VerifyReply
	ThreadView         = dto.ThreadView
	RunView            = dto.RunView
	WorkspaceInput     = dto.WorkspaceInput
	TaskPRPushInput    = dto.TaskPRPushInput
	RetryDeliveryInput = dto.RetryDeliveryInput
	SettingsInput      = dto.SettingsInput
	ThreadUpdate       = dto.ThreadUpdate
	AuthStatus         = dto.AuthStatus
	PasswordInput      = dto.PasswordInput
	SessionReply       = dto.SessionReply
	FeedbackInput      = dto.FeedbackInput
	DeleteReply        = dto.DeleteReply
	TrashItem          = dto.TrashItem
	TrashList          = dto.TrashList

	// Page carries a stable list contract and the next opaque cursor.
	Page[T any] = dto.Page[T]

	// MessageContentPage and EventPage preserve store paging structs on the HTTP layer.
	MessageContentPage = store.MessageContentPage
	EventPage          = store.EventPage
)

// settingsInputPatch converts the wire body into the service-level field merge.
func settingsInputPatch(in SettingsInput) permissionsvc.SettingsPatch {
	if in.PermissionEpoch != nil {
		return permissionsvc.SettingsPatch{RejectEpoch: true}
	}
	return permissionsvc.SettingsPatch{
		DefaultCoordinatorID: in.DefaultCoordinatorID,
		RetentionDays:        in.RetentionDays,
		CollaborationBudget:  in.CollaborationBudget,
		RuntimePolicy:        in.RuntimePolicy,
		ExecutionMode:        in.ExecutionMode,
		AutoApplyOnAccept:    in.AutoApplyOnAccept,
		AutoCommitOnAccept:   in.AutoCommitOnAccept,
		PRDeliveryPolicy:     in.PRDeliveryPolicy,
		DeliveryAutomation:   in.DeliveryAutomation,
		SkillIDs:             in.SkillIDs,
	}
}
