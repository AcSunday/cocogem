package workspace

import (
	"errors"
	"net/url"
	"slices"
	"strings"

	"github.com/AcSunday/cocogem/internal/domain/task"
)

// A grant is exact. A parent's path, an earlier manual decision or a
// repository using the same branch name never counts as a match.
type RepositoryGrant struct {
	RepoURL          string   `json:"repo_url"`
	BaseBranch       string   `json:"base_branch"`
	Categories       []string `json:"categories"`
	AutoPush         bool     `json:"auto_push"`
	AutoAccept       bool     `json:"auto_accept"`
	AutoMerge        bool     `json:"auto_merge"`
	WorkflowDigest   string   `json:"workflow_digest"`
	EffectsConfirmed bool     `json:"effects_confirmed"`
	Paused           bool     `json:"paused,omitempty"`
}

type DeliveryAutomationPolicy struct {
	Repositories  []RepositoryGrant `json:"repositories,omitempty"`
	AcceptReports bool              `json:"accept_reports"`
	Paused        bool              `json:"paused,omitempty"`
}

func (p *DeliveryAutomationPolicy) ReportsEnabled() bool {
	return p != nil && !p.Paused && p.AcceptReports
}

func (p *DeliveryAutomationPolicy) Grant(repo, base string, a *task.ChangeAssessment) (RepositoryGrant, bool) {
	if p != nil && !p.Paused && a != nil && a.Category != "" && a.Reason == "" {
		for _, r := range p.Repositories {
			if !r.Paused && r.RepoURL == repo && r.BaseBranch == base && r.WorkflowDigest == a.WorkflowDigest &&
				slices.Contains(r.Categories, a.Category) && r.validate() == nil {
				return r, true
			}
		}
	}
	return RepositoryGrant{}, false
}

func (r RepositoryGrant) validate() error {
	if !SafeDeliveryRemote(r.RepoURL) || strings.HasPrefix(strings.ToLower(r.RepoURL), "http:") ||
		r.BaseBranch == "" || strings.TrimSpace(r.BaseBranch) != r.BaseBranch || strings.HasPrefix(r.BaseBranch, "/") || strings.HasSuffix(r.BaseBranch, "/") || strings.Contains(r.BaseBranch, "//") || ValidateWorkspacePRConfig(r.RepoURL, r.BaseBranch, "", "", nil) != nil ||
		strings.ContainsAny(r.RepoURL, "*[]") || len(r.WorkflowDigest) != 64 ||
		strings.Trim(r.WorkflowDigest, "0123456789abcdef") != "" {
		return errors.New("需要准确的远端仓库、目标分支和交付流程版本")
	}
	if !r.EffectsConfirmed || !r.AutoAccept && !r.AutoPush || r.AutoMerge && (!r.AutoAccept || !r.AutoPush) {
		return errors.New("请确认推送和合并的影响，自动合并还需允许推送和验收")
	}
	if len(r.Categories) == 0 || len(r.Categories) > 5 {
		return errors.New("请选择允许自动交付的改动类型")
	}
	seen := map[string]bool{}
	for _, kind := range r.Categories {
		if kind == task.ScopeVerified && len(r.Categories) != 1 || seen[kind] || kind != task.ScopeVerified && kind != task.ScopeDocumentation && kind != task.ScopeRegressionTest && kind != task.ScopePresentation && kind != task.ScopeLocalFix {
			return errors.New("无法识别或重复的自动交付类型")
		}
		seen[kind] = true
	}
	return nil
}

func (p *DeliveryAutomationPolicy) Validate() error {
	if p == nil {
		return nil
	}
	if len(p.Repositories) > 256 {
		return errors.New("自动交付授权过多")
	}
	seen := map[[3]string]bool{}
	for _, r := range p.Repositories {
		if err := r.validate(); err != nil {
			return err
		}
		for _, category := range r.Categories {
			key := [3]string{r.RepoURL, r.BaseBranch, category}
			if seen[key] {
				return errors.New("同一仓库和目标分支的同类改动不能重复授权")
			}
			seen[key] = true
		}
	}
	return nil
}

// SafeDeliveryRemote excludes embedded credentials, multiple remotes and unsafe transport syntax.
func SafeDeliveryRemote(value string) bool {
	if len(value) > 2048 || strings.ContainsAny(value, " \t\r\n\x00?#\\") {
		return false
	}
	if strings.HasPrefix(value, "git@") {
		host, path, ok := strings.Cut(strings.TrimPrefix(value, "git@"), ":")
		return ok && host != "" && !strings.ContainsAny(host, "/@") && strings.Contains(path, "/") && !strings.ContainsAny(path, "@:")
	}
	endpoint, err := url.Parse(value)
	if err != nil || endpoint.Hostname() == "" || endpoint.Path == "" {
		return false
	}
	switch endpoint.Scheme {
	case "https", "http":
		return endpoint.User == nil
	case "ssh":
		return endpoint.User == nil || endpoint.User.String() == "git"
	}
	return false
}
