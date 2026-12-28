package dto

import (
	domlearn "github.com/AcSunday/cocogem/internal/domain/learning"
	domskill "github.com/AcSunday/cocogem/internal/domain/skill"
)

// Learning & global skill wire DTOs reflected by cmd/contract into OpenAPI.
// Types whose domain struct name differs from the DTO name use defined types
// so reflect.Type.Name() emits the intended OpenAPI schema name.
type (
	LearningEntry          domlearn.Entry
	LearningFileDiagnostic domlearn.FileDiagnostic

	LearningStatus    = domlearn.LearningStatus
	LearningSettings  = domlearn.LearningSettings
	EmbeddingConfig   = domlearn.EmbeddingConfig
	ChatReceipt       = domlearn.ChatReceipt
	RecallAttribution = domlearn.RecallAttribution

	GlobalSkillItem      = domskill.GlobalSkillItem
	CustomGlobalSkill    = domskill.CustomGlobalSkill
	GlobalSkillsOverview = domskill.GlobalSkillsOverview
)

// LearningOverview wraps the unified 「越用越好」 view state.
type LearningOverview struct {
	Status     LearningStatus  `json:"status"`
	Recent     []LearningEntry `json:"recent"`
	Habits     []LearningEntry `json:"habits"`
	Facts      []LearningEntry `json:"facts"`
	Superseded []LearningEntry `json:"superseded"`
}

// CreateLearningEntryInput adds a manual habit or fact memory.
type CreateLearningEntryInput struct {
	Type        string   `json:"type"`
	Scope       string   `json:"scope"`
	WorkspaceID string   `json:"workspace_id,omitempty"`
	SkillID     string   `json:"skill_id,omitempty"`
	Title       string   `json:"title"`
	Body        string   `json:"body,omitempty"`
	Pinned      bool     `json:"pinned,omitempty"`
	Hints       []string `json:"hints,omitempty"`
}

// UpdateLearningEntryInput updates text, scope, pin flag, or active status.
type UpdateLearningEntryInput struct {
	Title       *string `json:"title,omitempty"`
	Body        *string `json:"body,omitempty"`
	Scope       *string `json:"scope,omitempty"`
	WorkspaceID *string `json:"workspace_id,omitempty"`
	SkillID     *string `json:"skill_id,omitempty"`
	Pinned      *bool   `json:"pinned,omitempty"`
	Reactivate  *bool   `json:"reactivate,omitempty"`
	ClearReview *bool   `json:"clear_review,omitempty"`
}

// RevokeLearningEntryInput optionally records why a rule was revoked/deleted.
type RevokeLearningEntryInput struct {
	Reason string `json:"reason,omitempty"`
}

// EmbeddingConfigPatch updates optional external HTTP embedding settings.
type EmbeddingConfigPatch struct {
	Enabled     *bool   `json:"enabled,omitempty"`
	Endpoint    *string `json:"endpoint,omitempty"`
	Model       *string `json:"model,omitempty"`
	APIKey      *string `json:"api_key,omitempty"`
	ClearAPIKey *bool   `json:"clear_api_key,omitempty"`
}

// LearningSettingsPatch updates device-wide learning preferences.
type LearningSettingsPatch struct {
	AutoLearningDisabled *bool                 `json:"auto_learning_disabled,omitempty"`
	LearnerAgentID       *string               `json:"learner_agent_id,omitempty"`
	DailyTokenLimit      *int                  `json:"daily_token_limit,omitempty"`
	Embedding            *EmbeddingConfigPatch `json:"embedding,omitempty"`
}

// EmbeddingTestInput probes an external HTTP /v1/embeddings endpoint.
type EmbeddingTestInput struct {
	Endpoint string `json:"endpoint"`
	Model    string `json:"model"`
	APIKey   string `json:"api_key,omitempty"`
}

// EmbeddingTestReply returns the probe outcome without leaking credentials.
type EmbeddingTestReply struct {
	OK        bool   `json:"ok"`
	Dim       int    `json:"dim,omitempty"`
	LatencyMS int64  `json:"latency_ms"`
	Error     string `json:"error,omitempty"`
}

// LearningRebuildReply summarizes an on-demand Markdown -> learning.sqlite rebuild.
type LearningRebuildReply struct {
	ParseErrors []LearningFileDiagnostic `json:"parse_errors"`
}

// ThreadLearningView exposes L1 immediate chat receipts and collapsible message citations.
type ThreadLearningView struct {
	Receipts  []ChatReceipt       `json:"receipts"`
	Citations []RecallAttribution `json:"citations"`
}

// SaveGlobalSkillInput creates or updates a built-in override or custom global skill.
type SaveGlobalSkillInput struct {
	Content string `json:"content"`
}

// OpenDirReply confirms the local skills folder was opened.
type OpenDirReply struct {
	Opened bool `json:"opened"`
}
