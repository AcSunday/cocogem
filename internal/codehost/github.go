package codehost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"

	domtask "github.com/AcSunday/cocogem/internal/domain/task"
)

// GitHubProvider delegates PR lifecycle actions to the user's already-logged-in
// `gh` CLI (automatically supporting both github.com and GitHub Enterprise).
type GitHubProvider struct {
	// Binary overrides the `gh` executable name/path (used by unit tests).
	Binary string
}

func (p *GitHubProvider) bin() string {
	if strings.TrimSpace(p.Binary) != "" {
		return p.Binary
	}
	return "gh"
}

func (p *GitHubProvider) Kind() Kind { return KindGitHub }

func (p *GitHubProvider) Detect(repoURL string) bool {
	host := ParseRepoHost(repoURL)
	return host == "github.com" || strings.Contains(host, "github")
}

func (p *GitHubProvider) runGH(ctx context.Context, workDir string, args ...string) (string, error) {
	bin := p.bin()
	if _, err := exec.LookPath(bin); err != nil {
		return "", fmt.Errorf("gh CLI is not installed or not in PATH: %w", err)
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	if workDir != "" {
		cmd.Dir = workDir
	}
	cmd.Env = providerEnv()
	out, err := cmd.CombinedOutput()
	trimmed := strings.TrimSpace(string(out))
	if err != nil {
		return trimmed, fmt.Errorf("gh %s: %w: %s", strings.Join(args, " "), err, trimmed)
	}
	return trimmed, nil
}

func (p *GitHubProvider) CheckAuth(ctx context.Context, workDir, repoURL string) (AuthStatus, error) {
	args := []string{"auth", "status"}
	if host := ParseRepoHost(repoURL); host != "" {
		args = append(args, "--hostname", host)
	}
	out, err := p.runGH(ctx, workDir, args...)
	if err != nil {
		return AuthStatus{Authenticated: false, Detail: out}, err
	}
	return AuthStatus{Authenticated: true, Detail: out}, nil
}

type ghPRItem struct {
	Number  int    `json:"number"`
	URL     string `json:"url"`
	State   string `json:"state"`
	IsDraft bool   `json:"isDraft"`
	Title   string `json:"title"`
}

func (item ghPRItem) toChangeRequest() ChangeRequest {
	state := strings.ToLower(strings.TrimSpace(item.State))
	switch state {
	case "merged":
		state = domtask.PRStatusMerged
	case "closed":
		state = domtask.PRStatusClosed
	default:
		if item.IsDraft {
			state = domtask.PRStatusDraft
		} else {
			state = domtask.PRStatusOpen
		}
	}
	num := item.Number
	if num == 0 {
		num = ParsePRNumberFromURL(item.URL)
	}
	return ChangeRequest{
		Number: num,
		URL:    item.URL,
		State:  state,
		Title:  item.Title,
	}
}

func githubRepository(repoURL string) (string, error) {
	host, repo, err := mergeRepository(repoURL)
	if err != nil {
		return "", err
	}
	if strings.Count(repo, "/") != 1 {
		return "", errors.New("无法核实 GitHub 仓库路径")
	}
	return host + "/" + repo, nil
}

func githubPullURL(repo string, number int) string {
	return fmt.Sprintf("https://%s/pull/%d", repo, number)
}

func (p *GitHubProvider) FindOpen(ctx context.Context, workDir, repoURL, headBranch string) (*ChangeRequest, error) {
	repo, err := githubRepository(repoURL)
	if err != nil {
		return nil, err
	}
	return p.findOpen(ctx, workDir, repo, "", headBranch)
}

func (p *GitHubProvider) findOpen(ctx context.Context, workDir, repo, base, head string) (*ChangeRequest, error) {
	if strings.TrimSpace(head) == "" || strings.Contains(head, ":") {
		return nil, errors.New("无法核实 GitHub 来源分支")
	}
	out, err := p.runGH(ctx, workDir, "pr", "list", "--repo", repo, "--head", head, "--state", "open",
		"--json", "number,url,state,isDraft,title,headRefName,baseRefName,isCrossRepository", "--limit", "2")
	if err != nil {
		return nil, err
	}
	var items []struct {
		ghPRItem
		HeadRefName, BaseRefName string
		IsCrossRepository        *bool
	}
	if err := json.Unmarshal([]byte(out), &items); err != nil || items == nil {
		return nil, errors.New("无法确认 GitHub 上是否有已创建的 PR")
	}
	if len(items) == 0 {
		return nil, nil
	}
	item := items[0]
	if len(items) != 1 || item.Number <= 0 || item.State != "OPEN" ||
		!strings.EqualFold(item.URL, githubPullURL(repo, item.Number)) ||
		item.IsCrossRepository == nil || *item.IsCrossRepository ||
		item.HeadRefName != head || base != "" && item.BaseRefName != base {
		return nil, errors.New("无法确定对应的 GitHub PR，请检查远端仓库和分支")
	}
	cr := item.toChangeRequest()
	return &cr, nil
}

func (p *GitHubProvider) Create(ctx context.Context, req CreateRequest) (ChangeRequest, error) {
	repo, err := githubRepository(req.RepoURL)
	if err != nil {
		return ChangeRequest{}, err
	}
	existing, err := p.findOpen(ctx, req.WorkDir, repo, req.BaseBranch, req.HeadBranch)
	if err != nil {
		return ChangeRequest{}, err
	}
	if existing != nil {
		return p.updateOpen(ctx, req.WorkDir, repo, *existing, req.Title, req.Body, req.Draft)
	}
	args := []string{
		"pr", "create", "--repo", repo,
		"--base", req.BaseBranch, "--head", req.HeadBranch,
		"--title", req.Title, "--body", req.Body,
	}
	if req.Draft {
		args = append(args, "--draft")
	}
	out, err := p.runGH(ctx, req.WorkDir, args...)
	if err != nil {
		return ChangeRequest{}, err
	}
	prURL := ParseRemoteCreateURL(out)
	prNum := ParsePRNumberFromURL(prURL)
	if prNum == 0 || !strings.EqualFold(prURL, githubPullURL(repo, prNum)) {
		found, err := p.findOpen(ctx, req.WorkDir, repo, req.BaseBranch, req.HeadBranch)
		if err != nil || found == nil {
			return ChangeRequest{}, errors.New("GitHub 尚未确认在目标仓库创建 PR")
		}
		return *found, nil
	}
	state := domtask.PRStatusOpen
	if req.Draft {
		state = domtask.PRStatusDraft
	}
	return ChangeRequest{Number: prNum, URL: prURL, State: state, Title: req.Title}, nil
}

func (p *GitHubProvider) Update(ctx context.Context, req UpdateRequest) (ChangeRequest, error) {
	repo, err := githubRepository(req.RepoURL)
	if err != nil {
		return ChangeRequest{}, err
	}
	existing, err := p.findOpen(ctx, req.WorkDir, repo, req.BaseBranch, req.HeadBranch)
	if err != nil {
		return ChangeRequest{}, err
	}
	if existing == nil || req.Number != 0 && req.Number != existing.Number || req.URL != "" && req.URL != existing.URL {
		return ChangeRequest{}, errors.New("原 GitHub PR 已变化，未更新其他 PR")
	}
	return p.updateOpen(ctx, req.WorkDir, repo, *existing, req.Title, req.Body, req.Draft)
}

func (p *GitHubProvider) updateOpen(ctx context.Context, workDir, repo string, pr ChangeRequest, title, body string, draft bool) (ChangeRequest, error) {
	target := strconv.Itoa(pr.Number)
	args := []string{"pr", "edit", target, "--repo", repo}
	if strings.TrimSpace(title) != "" {
		args = append(args, "--title", title)
		pr.Title = title
	}
	if body != "" {
		args = append(args, "--body", body)
	}
	if _, err := p.runGH(ctx, workDir, args...); err != nil {
		return ChangeRequest{}, err
	}
	if draft != (pr.State == domtask.PRStatusDraft) {
		args := []string{"pr", "ready", target, "--repo", repo}
		pr.State = domtask.PRStatusOpen
		if draft {
			args = append(args, "--undo")
			pr.State = domtask.PRStatusDraft
		}
		if _, err := p.runGH(ctx, workDir, args...); err != nil {
			return ChangeRequest{}, err
		}
	}
	return pr, nil
}

func (p *GitHubProvider) Comment(ctx context.Context, req CommentRequest) error {
	if strings.TrimSpace(req.Body) == "" {
		return nil
	}
	repo, err := githubRepository(req.RepoURL)
	if err != nil {
		return err
	}
	if req.Number == 0 {
		req.Number = ParsePRNumberFromURL(req.URL)
	}
	if req.Number <= 0 || req.URL != "" && !strings.EqualFold(req.URL, githubPullURL(repo, req.Number)) {
		return errors.New("无法确认 GitHub PR，未发布评论")
	}
	_, err = p.runGH(ctx, req.WorkDir, "pr", "comment", strconv.Itoa(req.Number), "--body", req.Body, "--repo", repo)
	return err
}

func (p *GitHubProvider) Merge(ctx context.Context, req MergeRequest) (ChangeRequest, error) {
	return MergeExact(ctx, p, req)
}
