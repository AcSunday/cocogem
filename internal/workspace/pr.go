package workspace

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// PR delivery actions, merge strategies, code-host providers and status values.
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

	PRStatusDraftReady = "draft_ready"
	PRStatusPushFailed = "push_failed"
	PRStatusPushed     = "pushed"
	PRStatusDraft      = "draft"
	PRStatusOpen       = "open"
	PRStatusMerged     = "merged"
	PRStatusClosed     = "closed"

	MaxCommitSubjectChars = 72
	MaxSummaryBulletChars = 120
	MinSummaryBullets     = 1
	MaxSummaryBullets     = 5
	MaxRiskBulletChars    = 120
	MaxRiskBullets        = 3
)

// PRDeliveryPolicy defines the default PR workflow behaviour for Git workspaces
// with a configured remote repository URL.
type PRDeliveryPolicy struct {
	AutoPushOnQAPass bool   `json:"auto_push_on_qa_pass"`
	PRDraft          bool   `json:"pr_draft"`
	OnAcceptAction   string `json:"on_accept_action"`
	MergeStrategy    string `json:"merge_strategy"`
}

// DefaultPRDeliveryPolicy returns the conservative product defaults for PR mode:
// ready local branch/draft awaiting one-click push, Draft PRs by default,
// mark-complete-only on acceptance, and squash merge strategy.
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

// NormalizePRDeliveryPolicy fills defaults for legacy or omitted PR delivery policies.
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

// StructuredDelivery is the model-authored, host-validated commit & PR summary
// submitted via the scoped submit_delivery tool.
type StructuredDelivery struct {
	CommitSubject  string   `json:"commit_subject"`
	SummaryBullets []string `json:"summary_bullets"`
	Risks          []string `json:"risks,omitempty"`
	SubmittedBy    string   `json:"submitted_by,omitempty"`
	StepID         string   `json:"step_id,omitempty"`
	SubmittedAt    string   `json:"submitted_at,omitempty"`
}

// ValidateStructuredDelivery enforces hard single-line, length, and count limits
// without silent truncation so the calling member can compress and retry cleanly.
func ValidateStructuredDelivery(d StructuredDelivery) error {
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

// TaskPRState tracks the task's lazy branch, commit, push, and cross-platform PR
// lifecycle directly on Task so TaskBoard and TaskDetail load it in one read.
type TaskPRState struct {
	Status          string       `json:"status"`
	Provider        string       `json:"provider,omitempty"`
	RepoURL         string       `json:"repo_url,omitempty"`
	BaseBranch      string       `json:"base_branch,omitempty"`
	BranchName      string       `json:"branch_name,omitempty"`
	HeadCommitSHA   string       `json:"head_commit_sha,omitempty"`
	PushedCommitSHA string       `json:"pushed_commit_sha,omitempty"`
	PRNumber        int          `json:"pr_number,omitempty"`
	PRURL           string       `json:"pr_url,omitempty"`
	CreateURL       string       `json:"create_url,omitempty"`
	LastError       string       `json:"last_error,omitempty"`
	CommitCount     int          `json:"commit_count,omitempty"`
	WorktreeCleaned bool         `json:"worktree_cleaned,omitempty"`
	BranchDeleted   bool         `json:"branch_deleted,omitempty"`
	Draft           *TaskPRDraft `json:"draft,omitempty"`
	UpdatedAt       string       `json:"updated_at,omitempty"`
}
