// Package codehost implements a minimal 2+1 cross-platform Change Request (PR/MR)
// abstraction without heavyweight platform SDKs or stored plaintext tokens:
//   - GitHub (including GitHub Enterprise) via the local `gh` CLI
//   - GitLab via `git push -o merge_request.*` push options + optional `glab` CLI
//   - GenericGit (`git_only` stderr URL parsing) and Custom external command hook
package codehost

import (
	"context"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// Kind identifies the effective change-request provider implementation.
type Kind string

const (
	KindGitHub  Kind = Kind(domws.PRProviderGitHub)
	KindGitLab  Kind = Kind(domws.PRProviderGitLab)
	KindGitOnly Kind = Kind(domws.PRProviderGitOnly)
	KindCustom  Kind = Kind(domws.PRProviderCustom)
)

// ChangeRequest is the normalized remote PR/MR state returned by providers.
type ChangeRequest struct {
	Number    int    `json:"number,omitempty"`
	URL       string `json:"url,omitempty"`
	CreateURL string `json:"create_url,omitempty"`
	State     string `json:"state,omitempty"`
	Title     string `json:"title,omitempty"`
}

// AuthStatus reports whether local CLI/Git authentication looks ready.
type AuthStatus struct {
	Authenticated bool   `json:"authenticated"`
	Detail        string `json:"detail,omitempty"`
}

// CreateRequest carries the inputs for creating (or idempotently reusing) a PR/MR.
type CreateRequest struct {
	WorkDir    string `json:"work_dir,omitempty"`
	RepoURL    string `json:"repo_url"`
	BaseBranch string `json:"base_branch"`
	HeadBranch string `json:"head_branch"`
	Title      string `json:"title"`
	Body       string `json:"body"`
	Draft      bool   `json:"draft"`
	TaskID     string `json:"task_id,omitempty"`
	// PushOutput optionally holds the stderr/stdout from `git push` so GitLab
	// push-options and GenericGit providers can parse remote URLs directly.
	PushOutput string `json:"push_output,omitempty"`
}

// UpdateRequest updates metadata (title, body, draft state) on an existing PR/MR.
type UpdateRequest struct {
	WorkDir    string `json:"work_dir,omitempty"`
	RepoURL    string `json:"repo_url"`
	BaseBranch string `json:"base_branch"`
	HeadBranch string `json:"head_branch"`
	Number     int    `json:"pr_number,omitempty"`
	URL        string `json:"pr_url,omitempty"`
	Title      string `json:"title"`
	Body       string `json:"body"`
	Draft      bool   `json:"draft"`
	TaskID     string `json:"task_id,omitempty"`
	PushOutput string `json:"push_output,omitempty"`
}

// CommentRequest appends a short update comment to an existing PR/MR.
type CommentRequest struct {
	WorkDir    string `json:"work_dir,omitempty"`
	RepoURL    string `json:"repo_url"`
	HeadBranch string `json:"head_branch"`
	Number     int    `json:"pr_number,omitempty"`
	URL        string `json:"pr_url,omitempty"`
	Body       string `json:"body"`
	TaskID     string `json:"task_id,omitempty"`
}

// MergeRequest merges an existing PR/MR with the configured merge strategy.
type MergeRequest struct {
	WorkDir         string `json:"work_dir,omitempty"`
	RepoURL         string `json:"repo_url"`
	BaseBranch      string `json:"base_branch"`
	HeadBranch      string `json:"head_branch"`
	Number          int    `json:"pr_number,omitempty"`
	URL             string `json:"pr_url,omitempty"`
	Strategy        string `json:"merge_strategy"`
	ExpectedHeadSHA string `json:"expected_head_sha"`
	ExpectedBaseSHA string `json:"expected_base_sha,omitempty"`
	Automatic       bool   `json:"automatic,omitempty"`
	CheckAcceptance bool   `json:"-"`
	TaskID          string `json:"task_id,omitempty"`
}

// ChangeRequestProvider abstracts PR/MR lifecycle operations across platforms.
type ChangeRequestProvider interface {
	Kind() Kind
	Detect(repoURL string) bool
	CheckAuth(ctx context.Context, workDir, repoURL string) (AuthStatus, error)
	FindOpen(ctx context.Context, workDir, repoURL, headBranch string) (*ChangeRequest, error)
	Create(ctx context.Context, req CreateRequest) (ChangeRequest, error)
	Update(ctx context.Context, req UpdateRequest) (ChangeRequest, error)
	Comment(ctx context.Context, req CommentRequest) error
	Merge(ctx context.Context, req MergeRequest) (ChangeRequest, error)
}

// ParseRepoHost extracts the lowercase hostname from HTTPS, SSH, or SCP-style
// Git remote URLs (e.g. git@github.com:org/repo.git -> github.com).
func ParseRepoHost(repoURL string) string {
	raw := strings.TrimSpace(repoURL)
	if raw == "" {
		return ""
	}
	if strings.Contains(raw, "://") {
		if parsed, err := url.Parse(raw); err == nil {
			return strings.ToLower(parsed.Hostname())
		}
		return ""
	}
	// SCP-style git@host:path/to/repo.git
	if at := strings.Index(raw, "@"); at >= 0 {
		rest := raw[at+1:]
		if colon := strings.Index(rest, ":"); colon > 0 {
			return strings.ToLower(strings.TrimSpace(rest[:colon]))
		}
	}
	return ""
}

// DetectKind resolves the effective provider kind from an explicit workspace
// override or by inspecting the remote repository URL hostname.
func DetectKind(repoURL, configured string) Kind {
	switch strings.TrimSpace(strings.ToLower(configured)) {
	case domws.PRProviderGitHub:
		return KindGitHub
	case domws.PRProviderGitLab:
		return KindGitLab
	case domws.PRProviderGitOnly:
		return KindGitOnly
	case domws.PRProviderCustom:
		return KindCustom
	}
	gh := &GitHubProvider{}
	if gh.Detect(repoURL) {
		return KindGitHub
	}
	gl := &GitLabProvider{}
	if gl.Detect(repoURL) {
		return KindGitLab
	}
	return KindGitOnly
}

// Resolve constructs the concrete ChangeRequestProvider for a workspace.
func Resolve(repoURL, configured, customCommand string) ChangeRequestProvider {
	switch DetectKind(repoURL, configured) {
	case KindGitHub:
		return &GitHubProvider{}
	case KindGitLab:
		return &GitLabProvider{}
	case KindCustom:
		return &CustomHookProvider{Command: strings.TrimSpace(customCommand)}
	default:
		return &GenericGitProvider{}
	}
}

var (
	urlPattern      = regexp.MustCompile(`https?://[^\s<>'")\]]+`)
	prNumberPattern = regexp.MustCompile(`/(?:pull|pulls|merge_requests|pull-requests)/(\d+)(?:[/?#]|$)`)
)

// ParseRemoteCreateURL extracts the first remote PR/MR creation or view URL
// printed by Git servers (GitHub, GitLab, Gitea, Gitee, Codeup, Bitbucket).
func ParseRemoteCreateURL(output string) string {
	if strings.TrimSpace(output) == "" {
		return ""
	}
	var fallback string
	for _, line := range strings.Split(output, "\n") {
		matches := urlPattern.FindAllString(line, -1)
		for _, match := range matches {
			cleaned := strings.TrimRight(match, ".,;:)")
			lower := strings.ToLower(cleaned)
			if strings.Contains(lower, "/pull") ||
				strings.Contains(lower, "/merge_request") ||
				strings.Contains(lower, "/compare") ||
				strings.Contains(lower, "/change") {
				return cleaned
			}
			if fallback == "" && strings.Contains(strings.ToLower(line), "remote:") {
				fallback = cleaned
			}
		}
	}
	return fallback
}

// ParsePRNumberFromURL extracts a numeric PR/MR ID from standard host URLs.
func ParsePRNumberFromURL(rawURL string) int {
	m := prNumberPattern.FindStringSubmatch(rawURL)
	if len(m) < 2 {
		return 0
	}
	n, err := strconv.Atoi(m[1])
	if err != nil || n < 1 {
		return 0
	}
	return n
}

// providerEnv returns a non-interactive environment reusing the user's existing
// local CLI auth and proxy settings without ever storing plaintext tokens.
func providerEnv() []string {
	env := []string{
		"PATH=" + os.Getenv("PATH"),
		"GIT_TERMINAL_PROMPT=0",
		"GH_PROMPT_DISABLED=1",
		"NO_COLOR=1",
	}
	for _, key := range []string{
		"HOME", "USER", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "SSH_AUTH_SOCK",
		"GH_HOST", "GH_CONFIG_DIR", "GH_TOKEN", "GITHUB_TOKEN", "GH_ENTERPRISE_TOKEN",
		"GLAB_CONFIG_DIR", "GITLAB_HOST", "GITLAB_TOKEN",
		"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy",
	} {
		if val := os.Getenv(key); val != "" {
			env = append(env, key+"="+val)
		}
	}
	return env
}
