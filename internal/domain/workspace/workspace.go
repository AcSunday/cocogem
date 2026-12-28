// Package workspace defines pure workspace, member, runtime policy, PR delivery
// policy and global settings entities with zero IO or image-decoding imports.
package workspace

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/AcSunday/cocogem/internal/domain/permission"
	"github.com/AcSunday/cocogem/internal/domain/task"
)

// PR delivery actions, merge strategies and code-host providers.
const (
	PROnAcceptMarkCompleteOnly = "mark_complete_only"
	PROnAcceptMergePR          = "merge_pr"

	PRMergeStrategySquash = "squash"
	PRMergeStrategyMerge  = "merge"
	PRMergeStrategyRebase = "rebase"

	PRProviderAuto    = "auto"
	PRProviderGitHub  = "github"
	PRProviderGitLab  = "gitlab"
	PRProviderGitOnly = "git_only"
	PRProviderCustom  = "custom"
)

// Avatar limits shared by domain checks and HTTP image-decoding boundaries.
const (
	MaxAvatarBytes   = 512 << 10
	MaxAvatarSide    = 2048
	MaxAvatarPixels  = 4 << 20
	avatarMIMEPrefix = "data:image/"
)

// AvatarChoices are legacy built-in avatars retained so old profiles can be
// edited and cleared.
var AvatarChoices = []string{"🐱", "🦊", "🦉", "🐼", "🐰", "🐻", "🐧", "🐯"}

// CatAvatarPresets lists the ten built-in pixel cat member presets.
var CatAvatarPresets = []string{
	"cat:ragdoll",
	"cat:siamese",
	"cat:maine",
	"cat:orange",
	"cat:tabby",
	"cat:tuxedo",
	"cat:calico",
	"cat:british",
	"cat:silver",
	"cat:black",
}

// IsCatAvatar reports whether value is one of the built-in cat presets.
func IsCatAvatar(value string) bool {
	return slices.Contains(CatAvatarPresets, value)
}

// IsLegacyAvatarChoice reports whether value is a legacy built-in emoji choice.
func IsLegacyAvatarChoice(value string) bool {
	return slices.Contains(AvatarChoices, value)
}

// Workspace owns members, conversations and an optional allowed source directory.
type Workspace struct {
	ID                 string                    `json:"id"`
	Name               string                    `json:"name"`
	Description        string                    `json:"description"`
	Root               string                    `json:"root"`
	RepoURL            string                    `json:"repo_url,omitempty"`
	BaseBranch         string                    `json:"base_branch,omitempty"`
	PRProvider         string                    `json:"pr_provider,omitempty"`
	PRCustomCommand    string                    `json:"pr_custom_command,omitempty"`
	PRDeliveryOverride *PRDeliveryPolicyOverride `json:"pr_delivery_override,omitempty"`
	Revision           int                       `json:"revision"`
	CreatedAt          string                    `json:"created_at"`
	// SkillIDs is legacy data from before the global Skills setting. It is
	// never written by the API and never consulted for new Runs; it is kept
	// only so historical Run snapshots still decode and re-hash correctly.
	SkillIDs []string `json:"skill_ids"`
}

// ForChange returns a run-local snapshot. A legacy workspace's provider,
// command and overrides never grant a new task access to another repository.
func (ws Workspace) ForChange(target *task.ChangeTarget) Workspace {
	ws.RepoURL, ws.BaseBranch, ws.PRProvider, ws.PRCustomCommand = "", "", "", ""
	ws.PRDeliveryOverride = nil
	if target != nil {
		ws.RepoURL, ws.BaseBranch = target.RepoURL, target.BaseBranch
	}
	return ws
}

// DeliveryFor confines legacy delivery settings to tasks with an existing
// PR. The repository for a new edit comes exclusively from its resolved target.
func (ws Workspace) DeliveryFor(t task.Task) Workspace {
	if t.ChangeTarget == nil && t.PR != nil && t.PR.RepoURL != "" && t.PR.RepoURL == ws.RepoURL {
		return ws
	}
	return ws.ForChange(t.ChangeTarget)
}

// PRModeConfigured reports whether this run snapshot has a remote destination.
func (ws Workspace) PRModeConfigured() bool {
	return strings.TrimSpace(ws.Root) != "" && strings.TrimSpace(ws.RepoURL) != ""
}

// Context budget and thinking-level limits shared by CRUD, run snapshots and
// native invocation.
const MinContextTokens = 1024

// ThinkingLevels returns fixed effort choices; OpenCode discovers its model
// variants at runtime instead of assuming the same choices for every model.
func ThinkingLevels(executor string) []string {
	switch executor {
	case "claude", "agy":
		return []string{"low", "medium", "high", "xhigh", "max"}
	case "codex":
		return []string{"low", "medium", "high", "xhigh", "ultra", "max"}
	case "pi":
		return []string{"low", "medium", "high", "xhigh", "max"}
	default:
		return nil
	}
}

// ValidateExecutionOptions checks options before persistence and again before
// dispatch. An unsupported combination is an explicit error, never ignored.
func ValidateExecutionOptions(executor string, contextSize int, thinking string) error {
	if contextSize != 0 && contextSize < MinContextTokens {
		return fmt.Errorf("context_size must be 0 (CLI default) or at least %d estimated tokens", MinContextTokens)
	}
	if thinking == "" {
		return nil
	}
	if executor == "opencode" {
		if strings.TrimSpace(thinking) != thinking || len(thinking) > 100 || strings.ContainsAny(thinking, "#\r\n\x00") {
			return errors.New("invalid OpenCode thinking variant")
		}
		return nil
	}
	levels := ThinkingLevels(executor)
	if len(levels) == 0 {
		return errors.New("thinking_level is not supported for this executor; leave it empty to keep the CLI default")
	}
	if !slices.Contains(levels, thinking) {
		return fmt.Errorf("thinking_level must be one of %s", strings.Join(levels, ", "))
	}
	return nil
}

// Agent keeps identity independent of its presentation, model and current role.
type Agent struct {
	ID              string           `json:"id"`
	WorkspaceID     string           `json:"workspace_id"`
	DisplayName     string           `json:"display_name"`
	Handle          string           `json:"handle"`
	Aliases         []string         `json:"aliases"`
	RoleDescription string           `json:"role_description"`
	Capabilities    []string         `json:"capabilities,omitempty"`
	Avatar          string           `json:"avatar,omitempty"`
	Executor        string           `json:"executor,omitempty"`
	Model           string           `json:"model"`
	ContextSize     int              `json:"context_size,omitempty"`
	ThinkingLevel   string           `json:"thinking_level,omitempty"`
	Disabled        bool             `json:"disabled"`
	Revision        int              `json:"revision"`
	Membership      *WorkspaceMember `json:"membership,omitempty"`
}

// WorkspaceMember records workspace membership and enablement.
type WorkspaceMember struct {
	WorkspaceID string `json:"workspace_id"`
	AgentID     string `json:"agent_id"`
	Enabled     bool   `json:"enabled"`
	Revision    int    `json:"revision"`
}

// Trash retention bounds. Zero means the default of 7 days.
const (
	DefaultRetentionDays = 7
	MinRetentionDays     = 1
	MaxRetentionDays     = 3650
)

// EffectiveRetentionDays returns the configured period or the compatible default.
func EffectiveRetentionDays(days int) int {
	if days == 0 {
		return DefaultRetentionDays
	}
	return days
}

// ValidateRetentionDays rejects ambiguous or unbounded retention periods.
func ValidateRetentionDays(days int) error {
	if days < MinRetentionDays || days > MaxRetentionDays {
		return fmt.Errorf("retention_days must be between %d and %d", MinRetentionDays, MaxRetentionDays)
	}
	return nil
}

// MaxThreadMembers is the safety cap on members assigned to a single thread.
const MaxThreadMembers = 32

// RuntimePolicyVersion marks an explicitly persisted runtime configuration.
const RuntimePolicyVersion = 1

// RuntimePolicy holds device-wide scheduler, timeout and inline-history limits.
type RuntimePolicy struct {
	PolicyVersion               int    `json:"policy_version,omitempty"`
	MaxParallelRuns             int    `json:"max_parallel_runs"`
	TransientRetryLimit         int    `json:"transient_retry_limit"`
	FirstResponseTimeoutSeconds int    `json:"first_response_timeout_seconds"`
	StallTimeoutSeconds         int    `json:"stall_timeout_seconds"`
	StallAction                 string `json:"stall_action"`
	RunTimeoutSeconds           int    `json:"run_timeout_seconds"`
	StepTimeoutSeconds          int    `json:"step_timeout_seconds"`
	HistoryMessages             int    `json:"history_messages"`
	HistoryTokens               int    `json:"history_tokens"`
}

// DefaultRuntimePolicy returns the confirmed product defaults for local execution.
func DefaultRuntimePolicy() RuntimePolicy {
	return RuntimePolicy{
		MaxParallelRuns:             8,
		TransientRetryLimit:         5,
		FirstResponseTimeoutSeconds: 600,
		StallTimeoutSeconds:         900,
		StallAction:                 "warn",
		RunTimeoutSeconds:           0,
		StepTimeoutSeconds:          0,
		HistoryMessages:             256,
		HistoryTokens:               120000,
	}
}

// NormalizeRuntimePolicy resolves a stored runtime policy against startup defaults.
func NormalizeRuntimePolicy(stored, fallback RuntimePolicy) RuntimePolicy {
	if fallback.MaxParallelRuns == 0 && fallback.StallAction == "" && fallback.HistoryMessages == 0 && fallback.HistoryTokens == 0 {
		fallback = DefaultRuntimePolicy()
	}
	if stored.PolicyVersion < RuntimePolicyVersion {
		return fallback
	}
	if stored.StallAction == "" {
		stored.StallAction = fallback.StallAction
	}
	return stored
}

// ValidateRuntimePolicy checks explicit bounds without silently clamping values.
func ValidateRuntimePolicy(p RuntimePolicy) error {
	if p.MaxParallelRuns < 1 || p.MaxParallelRuns > 32 {
		return errors.New("max_parallel_runs must be an integer from 1 to 32")
	}
	if p.TransientRetryLimit < 0 || p.TransientRetryLimit > 20 {
		return errors.New("transient_retry_limit must be an integer from 0 to 20")
	}
	if p.FirstResponseTimeoutSeconds != 0 && (p.FirstResponseTimeoutSeconds < 10 || p.FirstResponseTimeoutSeconds > 86400) {
		return errors.New("first_response_timeout_seconds must be 0 (disabled) or from 10 to 86400")
	}
	if p.StallTimeoutSeconds != 0 && (p.StallTimeoutSeconds < 30 || p.StallTimeoutSeconds > 86400) {
		return errors.New("stall_timeout_seconds must be 0 (disabled) or from 30 to 86400")
	}
	if p.StallAction != "warn" && p.StallAction != "stop" {
		return errors.New("stall_action must be warn or stop")
	}
	if p.RunTimeoutSeconds != 0 && (p.RunTimeoutSeconds < 60 || p.RunTimeoutSeconds > 604800) {
		return errors.New("run_timeout_seconds must be 0 (unlimited) or from 60 to 604800")
	}
	if p.StepTimeoutSeconds != 0 && (p.StepTimeoutSeconds < 30 || p.StepTimeoutSeconds > 604800) {
		return errors.New("step_timeout_seconds must be 0 (unlimited) or from 30 to 604800")
	}
	if p.HistoryMessages < 1 || p.HistoryMessages > 2000 {
		return errors.New("history_messages must be an integer from 1 to 2000")
	}
	if p.HistoryTokens < 1024 || p.HistoryTokens > 2000000 {
		return errors.New("history_tokens must be an integer from 1024 to 2000000")
	}
	return nil
}

// PRDeliveryPolicy defines the default PR workflow behaviour for Git workspaces
// with a configured remote repository URL.
type PRDeliveryPolicy struct {
	AutoPushOnQAPass bool   `json:"auto_push_on_qa_pass"`
	PRDraft          bool   `json:"pr_draft"`
	OnAcceptAction   string `json:"on_accept_action"`
	MergeStrategy    string `json:"merge_strategy"`
}

// DefaultPRDeliveryPolicy returns the conservative product defaults for PR mode.
func DefaultPRDeliveryPolicy() PRDeliveryPolicy {
	return PRDeliveryPolicy{
		AutoPushOnQAPass: false,
		PRDraft:          true,
		OnAcceptAction:   PROnAcceptMarkCompleteOnly,
		MergeStrategy:    PRMergeStrategySquash,
	}
}

// ValidPROnAcceptAction reports whether action is a supported post-acceptance PR action.
func ValidPROnAcceptAction(action string) bool {
	return action == PROnAcceptMarkCompleteOnly || action == PROnAcceptMergePR
}

// ValidPRMergeStrategy reports whether strategy is a supported PR merge strategy.
func ValidPRMergeStrategy(strategy string) bool {
	return strategy == PRMergeStrategySquash || strategy == PRMergeStrategyMerge || strategy == PRMergeStrategyRebase
}

// ValidPRProvider reports whether provider is a supported project-level PR provider setting.
func ValidPRProvider(provider string) bool {
	return slices.Contains([]string{
		"", PRProviderAuto, PRProviderGitHub, PRProviderGitLab, PRProviderGitOnly, PRProviderCustom,
	}, provider)
}

// NormalizePRDeliveryPolicy fills defaults for omitted PR delivery policies.
func NormalizePRDeliveryPolicy(p *PRDeliveryPolicy) PRDeliveryPolicy {
	if p == nil {
		return DefaultPRDeliveryPolicy()
	}
	out := *p
	if !ValidPROnAcceptAction(out.OnAcceptAction) {
		out.OnAcceptAction = PROnAcceptMarkCompleteOnly
	}
	if !ValidPRMergeStrategy(out.MergeStrategy) {
		out.MergeStrategy = PRMergeStrategySquash
	}
	return out
}

// ValidatePRDeliveryPolicy rejects unknown enum values on write paths.
func ValidatePRDeliveryPolicy(p PRDeliveryPolicy) error {
	if !ValidPROnAcceptAction(p.OnAcceptAction) {
		return errors.New("on_accept_action must be mark_complete_only or merge_pr")
	}
	if !ValidPRMergeStrategy(p.MergeStrategy) {
		return errors.New("merge_strategy must be squash, merge or rebase")
	}
	return nil
}

// PRDeliveryPolicyOverride allows a workspace to override individual PR policy
// fields while inheriting any nil field from global Settings.
type PRDeliveryPolicyOverride struct {
	AutoPushOnQAPass *bool   `json:"auto_push_on_qa_pass,omitempty"`
	PRDraft          *bool   `json:"pr_draft,omitempty"`
	OnAcceptAction   *string `json:"on_accept_action,omitempty"`
	MergeStrategy    *string `json:"merge_strategy,omitempty"`
}

// ResolvePRDeliveryPolicy overlays non-nil workspace overrides onto the global
// default policy and validates the resulting configuration.
func ResolvePRDeliveryPolicy(global PRDeliveryPolicy, override *PRDeliveryPolicyOverride) (PRDeliveryPolicy, error) {
	resolved := NormalizePRDeliveryPolicy(&global)
	if override != nil {
		if override.AutoPushOnQAPass != nil {
			resolved.AutoPushOnQAPass = *override.AutoPushOnQAPass
		}
		if override.PRDraft != nil {
			resolved.PRDraft = *override.PRDraft
		}
		if override.OnAcceptAction != nil {
			resolved.OnAcceptAction = strings.TrimSpace(*override.OnAcceptAction)
		}
		if override.MergeStrategy != nil {
			resolved.MergeStrategy = strings.TrimSpace(*override.MergeStrategy)
		}
	}
	return resolved, ValidatePRDeliveryPolicy(resolved)
}

// ValidateWorkspacePRConfig validates project-level remote/PR settings.
func ValidateWorkspacePRConfig(repoURL, baseBranch, provider, customCommand string, override *PRDeliveryPolicyOverride) error {
	repoURL = strings.TrimSpace(repoURL)
	baseBranch = strings.TrimSpace(baseBranch)
	provider = strings.TrimSpace(provider)
	customCommand = strings.TrimSpace(customCommand)
	if len(repoURL) > 2048 || strings.ContainsAny(repoURL, "\r\n\x00") {
		return errors.New("repo_url is invalid")
	}
	if len(baseBranch) > 255 || strings.ContainsAny(baseBranch, " \t\r\n\x00~^:?*[\\") || strings.Contains(baseBranch, "..") || strings.HasPrefix(baseBranch, "-") {
		return errors.New("base_branch is invalid")
	}
	if !ValidPRProvider(provider) {
		return errors.New("pr_provider must be auto, github, gitlab, git_only or custom")
	}
	if len(customCommand) > 1000 || strings.ContainsAny(customCommand, "\r\n\x00") {
		return errors.New("pr_custom_command is invalid")
	}
	if provider == PRProviderCustom && repoURL != "" && customCommand == "" {
		return errors.New("pr_custom_command is required when pr_provider is custom")
	}
	if override != nil {
		if _, err := ResolvePRDeliveryPolicy(DefaultPRDeliveryPolicy(), override); err != nil {
			return err
		}
	}
	return nil
}

// Settings holds device-wide defaults: the default coordinator, retention,
// collaboration defaults, runtime limits and the single global execution
// permission policy shared by every workspace and by the Composer.
type Settings struct {
	DeliveryAutomation   *DeliveryAutomationPolicy `json:"delivery_automation,omitempty"`
	Revision             int                       `json:"revision"`
	DefaultCoordinatorID string                    `json:"default_coordinator_id"`
	RetentionDays        int                       `json:"retention_days,omitempty"`
	CollaborationBudget  task.BudgetPolicy         `json:"collaboration_budget,omitempty"`
	RuntimePolicy        RuntimePolicy             `json:"runtime_policy,omitempty"`
	ExecutionMode        string                    `json:"execution_mode,omitempty"`
	PermissionEpoch      int                       `json:"permission_epoch,omitempty"`
	AutoApplyOnAccept    *bool                     `json:"auto_apply_on_accept,omitempty"`
	AutoCommitOnAccept   *bool                     `json:"auto_commit_on_accept,omitempty"`
	PRDeliveryPolicy     *PRDeliveryPolicy         `json:"pr_delivery_policy,omitempty"`
	// SkillIDs is the global enablement of the built-in shared skill library.
	// nil enables every built-in skill (product default), an empty slice
	// disables all of them, and a non-nil list enables exactly those IDs.
	// It never contains a project/user skill ID or the "_shared" pseudoskill.
	// Must NOT carry omitempty so [] survives SQLite and JSON round-trips.
	SkillIDs []string `json:"skill_ids"`
}

// EffectiveAutoApplyOnAccept reports whether passing human acceptance should
// automatically apply pending code candidates to the bound project.
func (s Settings) EffectiveAutoApplyOnAccept() bool {
	if s.AutoApplyOnAccept == nil {
		return true
	}
	return *s.AutoApplyOnAccept
}

// EffectiveAutoCommitOnAccept reports whether auto-applied acceptance changes
// should also be committed in Git repositories.
func (s Settings) EffectiveAutoCommitOnAccept() bool {
	if !s.EffectiveAutoApplyOnAccept() {
		return false
	}
	if s.AutoCommitOnAccept == nil {
		return true
	}
	return *s.AutoCommitOnAccept
}

// EffectivePRDeliveryPolicy returns the normalized global PR delivery defaults.
func (s Settings) EffectivePRDeliveryPolicy() PRDeliveryPolicy {
	return NormalizePRDeliveryPolicy(s.PRDeliveryPolicy)
}

// NormalizeAcceptanceSettings populates default acceptance and PR delivery settings.
func NormalizeAcceptanceSettings(settings Settings) Settings {
	if settings.AutoApplyOnAccept == nil {
		v := true
		settings.AutoApplyOnAccept = &v
	}
	if settings.AutoCommitOnAccept == nil {
		v := true
		settings.AutoCommitOnAccept = &v
	}
	pr := NormalizePRDeliveryPolicy(settings.PRDeliveryPolicy)
	settings.PRDeliveryPolicy = &pr
	return settings
}

// NormalizeExecutionMode applies the confirmed default to a record with no stored mode.
func NormalizeExecutionMode(settings Settings) Settings {
	if !permission.ValidExecutionMode(settings.ExecutionMode) {
		settings.ExecutionMode = permission.DefaultExecutionMode
	}
	if settings.PermissionEpoch < 1 {
		settings.PermissionEpoch = 1
	}
	return settings
}

var handlePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{1,31}$`)

// validateAvatarFormat performs pure domain syntax and header verification
// without importing image/* decoders; full PNG/JPEG pixel decoding runs at the
// HTTP transport boundary.
func validateAvatarFormat(value string) error {
	if value == "" || IsCatAvatar(value) || IsLegacyAvatarChoice(value) {
		return nil
	}
	if !strings.HasPrefix(value, avatarMIMEPrefix) {
		return errors.New("avatar must be a local uploaded image data URI")
	}
	header, encoded, ok := strings.Cut(strings.TrimPrefix(value, avatarMIMEPrefix), ",")
	if !ok {
		return errors.New("avatar data URI is malformed")
	}
	mime, encoding, ok := strings.Cut(header, ";")
	if !ok || !strings.EqualFold(encoding, "base64") {
		return errors.New("avatar data URI must use base64")
	}
	mime = strings.ToLower(strings.TrimSpace(mime))
	if mime != "png" && mime != "jpeg" {
		return errors.New("avatar must be PNG or JPEG")
	}
	encoded = strings.TrimSpace(encoded)
	if encoded == "" || strings.ContainsAny(encoded, " \t\r\n") {
		return errors.New("avatar base64 is invalid")
	}
	if base64.StdEncoding.DecodedLen(len(encoded)) > MaxAvatarBytes+2 {
		return fmt.Errorf("avatar exceeds %d bytes", MaxAvatarBytes)
	}
	data, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || len(data) == 0 {
		return errors.New("avatar base64 is invalid")
	}
	if len(data) > MaxAvatarBytes {
		return fmt.Errorf("avatar exceeds %d bytes", MaxAvatarBytes)
	}
	pngSig := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	jpegSig := []byte{0xff, 0xd8, 0xff}
	if mime == "png" && !bytes.HasPrefix(data, pngSig) {
		return errors.New("avatar image data is invalid")
	}
	if mime == "jpeg" && !bytes.HasPrefix(data, jpegSig) {
		return errors.New("avatar image data is invalid")
	}
	return nil
}

// ValidHandle reports whether name can be a member's canonical handle.
func ValidHandle(name string) bool {
	return handlePattern.MatchString(name)
}

// ValidateAgent rejects ambiguous explicit names and unavailable model choices.
func ValidateAgent(a Agent, peers []Agent, models []string) error {
	if strings.TrimSpace(a.DisplayName) == "" || len([]rune(a.DisplayName)) > 60 {
		return errors.New("display_name must contain 1–60 characters")
	}
	if !ValidHandle(a.Handle) {
		return errors.New("handle must match [a-z][a-z0-9-]{1,31}")
	}
	if a.Executor != "" && !slices.Contains([]string{"claude", "codex", "agy", "pi", "opencode"}, a.Executor) {
		return errors.New("executor is not supported")
	}
	if a.Executor == "claude" || a.Executor == "codex" || a.Executor == "agy" || a.Executor == "pi" || a.Executor == "opencode" {
		if len(a.Model) > 150 || strings.TrimSpace(a.Model) == "" || strings.HasPrefix(a.Model, "-") || strings.ContainsAny(a.Model, "\r\n\x00") {
			return errors.New("CLI model must be default or a model identifier")
		}
	} else if !slices.Contains(models, a.Model) {
		return errors.New("model is not configured")
	}
	if len(a.Aliases) > 12 || len(a.RoleDescription) > 8000 || len(a.Capabilities) > 20 {
		return errors.New("agent configuration exceeds limits")
	}
	if err := validateAvatarFormat(a.Avatar); err != nil {
		return err
	}
	if err := ValidateExecutionOptions(a.Executor, a.ContextSize, a.ThinkingLevel); err != nil {
		return err
	}
	for _, capability := range a.Capabilities {
		if strings.TrimSpace(capability) != capability || capability == "" || len([]rune(capability)) > 100 {
			return errors.New("invalid capability")
		}
	}
	names := map[string]bool{a.Handle: true}
	for _, name := range a.Aliases {
		if strings.TrimSpace(name) != name || name == "" || len([]rune(name)) > 60 {
			return errors.New("invalid alias")
		}
		key := strings.ToLower(name)
		if names[key] {
			return errors.New("duplicate alias")
		}
		names[key] = true
	}
	for _, peer := range peers {
		if peer.ID == a.ID {
			continue
		}
		for _, name := range append([]string{peer.Handle}, peer.Aliases...) {
			if names[strings.ToLower(name)] {
				return errors.New("handle or alias is already assigned")
			}
		}
	}
	return nil
}

// ValidateSettings rejects an unavailable default coordinator.
func ValidateSettings(s Settings, agents []Agent) error {
	if err := s.DeliveryAutomation.Validate(); err != nil {
		return err
	}
	byID := map[string]Agent{}
	for _, a := range agents {
		byID[a.ID] = a
	}
	if id := s.DefaultCoordinatorID; id != "" {
		a, ok := byID[id]
		if !ok || a.Disabled {
			return errors.New("settings reference an unavailable member")
		}
	}
	return nil
}
