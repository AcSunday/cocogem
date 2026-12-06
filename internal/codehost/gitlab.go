package codehost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	"os/exec"
	"strconv"
	"strings"
)

// GitLabProvider prioritizes zero-dependency `git push -o merge_request.*`
// push options for MR creation and updates, and optionally leverages a locally
// installed `glab` CLI for listing, editing, commenting, and merging MRs.
type GitLabProvider struct {
	// Binary overrides the `glab` executable name/path (used by unit tests).
	Binary string
}

func (p *GitLabProvider) bin() string {
	if strings.TrimSpace(p.Binary) != "" {
		return p.Binary
	}
	return "glab"
}

func (p *GitLabProvider) hasGLab() bool {
	_, err := exec.LookPath(p.bin())
	return err == nil
}

func (p *GitLabProvider) Kind() Kind { return KindGitLab }

func (p *GitLabProvider) Detect(repoURL string) bool {
	host := ParseRepoHost(repoURL)
	return host == "gitlab.com" || strings.Contains(host, "gitlab")
}

// sanitizePushOptionValue escapes newlines because Git rejects literal CR/LF
// in `-o` push option values, while GitLab expands `\n` in MR descriptions.
func sanitizePushOptionValue(value string, maxBytes int) string {
	clean := strings.ReplaceAll(value, "\r\n", "\n")
	clean = strings.ReplaceAll(clean, "\r", "\n")
	clean = strings.TrimSpace(clean)
	if maxBytes > 0 && len(clean) > maxBytes {
		clean = clean[:maxBytes]
	}
	return strings.ReplaceAll(clean, "\n", `\n`)
}

// PushOptionsForCreate constructs the exact GitLab `git push -o` arguments for
// creating a Merge Request on push without requiring any extra CLI or token.
func GitLabPushOptionsForCreate(req CreateRequest) []string {
	opts := []string{"merge_request.create"}
	if base := strings.TrimSpace(req.BaseBranch); base != "" {
		opts = append(opts, "merge_request.target="+base)
	}
	if title := strings.TrimSpace(req.Title); title != "" {
		title = strings.ReplaceAll(strings.ReplaceAll(title, "\r", " "), "\n", " ")
		if req.Draft && !strings.HasPrefix(strings.ToLower(title), "draft:") {
			title = "Draft: " + title
		}
		opts = append(opts, "merge_request.title="+title)
	}
	if desc := sanitizePushOptionValue(req.Body, 4096); desc != "" {
		opts = append(opts, "merge_request.description="+desc)
	}
	if req.Draft {
		opts = append(opts, "merge_request.draft")
	}
	return opts
}

// GitLabPushOptionsForUpdate constructs GitLab push options that refresh an
// existing MR's title/description on push when glab is absent.
func GitLabPushOptionsForUpdate(req UpdateRequest) []string {
	opts := []string{}
	if title := strings.TrimSpace(req.Title); title != "" {
		title = strings.ReplaceAll(strings.ReplaceAll(title, "\r", " "), "\n", " ")
		if req.Draft && !strings.HasPrefix(strings.ToLower(title), "draft:") {
			title = "Draft: " + title
		}
		opts = append(opts, "merge_request.title="+title)
	}
	if desc := sanitizePushOptionValue(req.Body, 4096); desc != "" {
		opts = append(opts, "merge_request.description="+desc)
	}
	return opts
}

func (p *GitLabProvider) runGLab(ctx context.Context, workDir string, args ...string) (string, error) {
	bin := p.bin()
	if _, err := exec.LookPath(bin); err != nil {
		return "", fmt.Errorf("glab CLI is not installed or not in PATH: %w", err)
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	if workDir != "" {
		cmd.Dir = workDir
	}
	cmd.Env = providerEnv()
	out, err := cmd.CombinedOutput()
	trimmed := strings.TrimSpace(string(out))
	if err != nil {
		return trimmed, fmt.Errorf("glab %s: %w: %s", strings.Join(args, " "), err, trimmed)
	}
	return trimmed, nil
}

func (p *GitLabProvider) CheckAuth(ctx context.Context, workDir, repoURL string) (AuthStatus, error) {
	if !p.hasGLab() {
		return AuthStatus{Authenticated: true, Detail: "using git push options (glab CLI not installed)"}, nil
	}
	out, err := p.runGLab(ctx, workDir, "auth", "status")
	if err != nil {
		return AuthStatus{Authenticated: false, Detail: out}, err
	}
	return AuthStatus{Authenticated: true, Detail: out}, nil
}

type glabMRItem struct {
	IID    int    `json:"iid"`
	WebURL string `json:"web_url"`
	State  string `json:"state"`
	Draft  bool   `json:"draft"`
	Title  string `json:"title"`
}

func (item glabMRItem) toChangeRequest() ChangeRequest {
	state := strings.ToLower(strings.TrimSpace(item.State))
	switch state {
	case "merged":
		state = domtask.PRStatusMerged
	case "closed":
		state = domtask.PRStatusClosed
	default:
		if item.Draft || strings.HasPrefix(strings.ToLower(item.Title), "draft:") {
			state = domtask.PRStatusDraft
		} else {
			state = domtask.PRStatusOpen
		}
	}
	return ChangeRequest{
		Number: item.IID,
		URL:    item.WebURL,
		State:  state,
		Title:  item.Title,
	}
}

func (p *GitLabProvider) FindOpen(ctx context.Context, workDir, repoURL, headBranch string) (*ChangeRequest, error) {
	if !p.hasGLab() || strings.TrimSpace(headBranch) == "" {
		return nil, nil
	}
	out, err := p.runGLab(ctx, workDir, "mr", "list", "--source-branch", headBranch, "--output", "json")
	if err != nil {
		return nil, err
	}
	var items []glabMRItem
	if err := json.Unmarshal([]byte(out), &items); err != nil {
		return nil, nil
	}
	if len(items) == 0 {
		return nil, nil
	}
	cr := items[0].toChangeRequest()
	return &cr, nil
}

// Create interprets MR URL/number returned by `git push -o merge_request.create`,
// falling back to `glab mr list`/`glab mr create` only when push output did not
// yield an MR URL.
func (p *GitLabProvider) Create(ctx context.Context, req CreateRequest) (ChangeRequest, error) {
	state := domtask.PRStatusOpen
	if req.Draft {
		state = domtask.PRStatusDraft
	}
	if parsedURL := ParseRemoteCreateURL(req.PushOutput); parsedURL != "" {
		if num := ParsePRNumberFromURL(parsedURL); num > 0 {
			return ChangeRequest{Number: num, URL: parsedURL, State: state, Title: req.Title}, nil
		}
		// Remote returned a manual create URL instead of an existing MR link.
		if !p.hasGLab() {
			return ChangeRequest{CreateURL: parsedURL, State: domtask.PRStatusPushed, Title: req.Title}, nil
		}
	}
	if existing, err := p.FindOpen(ctx, req.WorkDir, req.RepoURL, req.HeadBranch); err == nil && existing != nil {
		return *existing, nil
	}
	if !p.hasGLab() {
		return ChangeRequest{State: domtask.PRStatusPushed, Title: req.Title}, nil
	}
	args := []string{
		"mr", "create",
		"--source-branch", req.HeadBranch,
		"--target-branch", req.BaseBranch,
		"--title", req.Title,
		"--description", req.Body,
		"--yes",
	}
	if req.Draft {
		args = append(args, "--draft")
	}
	out, err := p.runGLab(ctx, req.WorkDir, args...)
	if err != nil {
		return ChangeRequest{}, err
	}
	mrURL := ParseRemoteCreateURL(out)
	return ChangeRequest{
		Number: ParsePRNumberFromURL(mrURL),
		URL:    mrURL,
		State:  state,
		Title:  req.Title,
	}, nil
}

func (p *GitLabProvider) Update(ctx context.Context, req UpdateRequest) (ChangeRequest, error) {
	state := domtask.PRStatusOpen
	if req.Draft {
		state = domtask.PRStatusDraft
	}
	if !p.hasGLab() {
		// git push already updated the branch commits (and push options if supported).
		url := req.URL
		num := req.Number
		if parsed := ParseRemoteCreateURL(req.PushOutput); parsed != "" && url == "" {
			if n := ParsePRNumberFromURL(parsed); n > 0 {
				url, num = parsed, n
			}
		}
		if url == "" && num == 0 {
			state = domtask.PRStatusPushed
		}
		return ChangeRequest{Number: num, URL: url, State: state, Title: req.Title}, nil
	}
	target := ""
	if req.Number > 0 {
		target = strconv.Itoa(req.Number)
	} else {
		target = req.HeadBranch
	}
	args := []string{"mr", "update", target}
	if strings.TrimSpace(req.Title) != "" {
		args = append(args, "--title", req.Title)
	}
	if req.Body != "" {
		args = append(args, "--description", req.Body)
	}
	if req.Draft {
		args = append(args, "--draft")
	} else {
		args = append(args, "--ready")
	}
	if _, err := p.runGLab(ctx, req.WorkDir, args...); err != nil {
		return ChangeRequest{}, err
	}
	return ChangeRequest{Number: req.Number, URL: req.URL, State: state, Title: req.Title}, nil
}

func (p *GitLabProvider) Comment(ctx context.Context, req CommentRequest) error {
	if !p.hasGLab() || strings.TrimSpace(req.Body) == "" {
		return nil
	}
	target := req.HeadBranch
	if req.Number > 0 {
		target = strconv.Itoa(req.Number)
	}
	if target == "" {
		return nil
	}
	_, err := p.runGLab(ctx, req.WorkDir, "mr", "note", target, "-m", req.Body)
	return err
}

func (p *GitLabProvider) Merge(ctx context.Context, req MergeRequest) (ChangeRequest, error) {
	if !p.hasGLab() {
		if req.URL != "" {
			return ChangeRequest{}, fmt.Errorf("glab CLI is not installed; please merge MR in GitLab: %s", req.URL)
		}
		return ChangeRequest{}, errors.New("glab CLI is not installed; please merge MR manually in GitLab")
	}
	target := req.HeadBranch
	if req.Number > 0 {
		target = strconv.Itoa(req.Number)
	}
	if target == "" {
		return ChangeRequest{}, errors.New("MR merge requires an existing MR number or branch")
	}
	args := []string{"mr", "merge", target, "--yes"}
	switch req.Strategy {
	case domws.PRMergeStrategySquash:
		args = append(args, "--squash")
	case domws.PRMergeStrategyRebase:
		args = append(args, "--rebase")
	}
	out, err := p.runGLab(ctx, req.WorkDir, args...)
	if err != nil {
		lower := strings.ToLower(out + " " + err.Error())
		if strings.Contains(lower, "already merged") || strings.Contains(lower, "already been merged") {
			return ChangeRequest{Number: req.Number, URL: req.URL, State: domtask.PRStatusMerged}, nil
		}
		return ChangeRequest{}, err
	}
	return ChangeRequest{Number: req.Number, URL: req.URL, State: domtask.PRStatusMerged}, nil
}
