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
	if host := ParseRepoHost(repoURL); host != "" && host != "github.com" {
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

func (p *GitHubProvider) FindOpen(ctx context.Context, workDir, repoURL, headBranch string) (*ChangeRequest, error) {
	if strings.TrimSpace(headBranch) == "" {
		return nil, nil
	}
	out, err := p.runGH(ctx, workDir, "pr", "list", "--head", headBranch, "--state", "open", "--json", "number,url,state,isDraft,title", "--limit", "1")
	if err != nil {
		return nil, err
	}
	var items []ghPRItem
	if err := json.Unmarshal([]byte(out), &items); err != nil {
		return nil, fmt.Errorf("parse gh pr list output: %w", err)
	}
	if len(items) == 0 {
		return nil, nil
	}
	cr := items[0].toChangeRequest()
	return &cr, nil
}

func (p *GitHubProvider) Create(ctx context.Context, req CreateRequest) (ChangeRequest, error) {
	if existing, err := p.FindOpen(ctx, req.WorkDir, req.RepoURL, req.HeadBranch); err == nil && existing != nil {
		updated, updErr := p.Update(ctx, UpdateRequest{
			WorkDir:    req.WorkDir,
			RepoURL:    req.RepoURL,
			BaseBranch: req.BaseBranch,
			HeadBranch: req.HeadBranch,
			Number:     existing.Number,
			URL:        existing.URL,
			Title:      req.Title,
			Body:       req.Body,
			Draft:      req.Draft,
			TaskID:     req.TaskID,
		})
		if updErr == nil {
			return updated, nil
		}
		return *existing, nil
	}
	args := []string{
		"pr", "create",
		"--base", req.BaseBranch,
		"--head", req.HeadBranch,
		"--title", req.Title,
		"--body", req.Body,
	}
	if req.Draft {
		args = append(args, "--draft")
	}
	out, err := p.runGH(ctx, req.WorkDir, args...)
	if err != nil {
		return ChangeRequest{}, err
	}
	prURL := ParseRemoteCreateURL(out)
	if prURL == "" {
		if matches := urlPattern.FindString(out); matches != "" {
			prURL = strings.TrimRight(matches, ".,;:)")
		}
	}
	prNum := ParsePRNumberFromURL(prURL)
	state := domtask.PRStatusOpen
	if req.Draft {
		state = domtask.PRStatusDraft
	}
	if prNum == 0 || prURL == "" {
		if found, findErr := p.FindOpen(ctx, req.WorkDir, req.RepoURL, req.HeadBranch); findErr == nil && found != nil {
			return *found, nil
		}
	}
	return ChangeRequest{
		Number: prNum,
		URL:    prURL,
		State:  state,
		Title:  req.Title,
	}, nil
}

func ghTarget(number int, prURL, headBranch string) string {
	if number > 0 {
		return strconv.Itoa(number)
	}
	if strings.TrimSpace(prURL) != "" {
		return strings.TrimSpace(prURL)
	}
	return strings.TrimSpace(headBranch)
}

func (p *GitHubProvider) Update(ctx context.Context, req UpdateRequest) (ChangeRequest, error) {
	target := ghTarget(req.Number, req.URL, req.HeadBranch)
	if target == "" {
		return ChangeRequest{}, errors.New("gh pr edit requires a PR number, URL or head branch")
	}
	args := []string{"pr", "edit", target}
	if strings.TrimSpace(req.Title) != "" {
		args = append(args, "--title", req.Title)
	}
	if req.Body != "" {
		args = append(args, "--body", req.Body)
	}
	if _, err := p.runGH(ctx, req.WorkDir, args...); err != nil {
		return ChangeRequest{}, err
	}
	if !req.Draft {
		// Best-effort mark ready if transitioning out of draft; ignored if already open.
		_, _ = p.runGH(ctx, req.WorkDir, "pr", "ready", target)
	}
	state := domtask.PRStatusOpen
	if req.Draft {
		state = domtask.PRStatusDraft
	}
	return ChangeRequest{
		Number: req.Number,
		URL:    req.URL,
		State:  state,
		Title:  req.Title,
	}, nil
}

func (p *GitHubProvider) Comment(ctx context.Context, req CommentRequest) error {
	target := ghTarget(req.Number, req.URL, req.HeadBranch)
	if target == "" || strings.TrimSpace(req.Body) == "" {
		return nil
	}
	_, err := p.runGH(ctx, req.WorkDir, "pr", "comment", target, "--body", req.Body)
	return err
}

func (p *GitHubProvider) Merge(ctx context.Context, req MergeRequest) (ChangeRequest, error) {
	target := ghTarget(req.Number, req.URL, req.HeadBranch)
	if target == "" {
		return ChangeRequest{}, errors.New("PR merge requires an existing PR number or URL")
	}
	strategyFlag := "--squash"
	switch req.Strategy {
	case domws.PRMergeStrategyMerge:
		strategyFlag = "--merge"
	case domws.PRMergeStrategyRebase:
		strategyFlag = "--rebase"
	}
	out, err := p.runGH(ctx, req.WorkDir, "pr", "merge", target, strategyFlag)
	if err != nil {
		lower := strings.ToLower(out + " " + err.Error())
		if strings.Contains(lower, "already merged") || strings.Contains(lower, "was already merged") {
			return ChangeRequest{Number: req.Number, URL: req.URL, State: domtask.PRStatusMerged}, nil
		}
		// Double-check live PR state: if merged manually in browser, treat as success.
		if viewOut, viewErr := p.runGH(ctx, req.WorkDir, "pr", "view", target, "--json", "number,url,state,isDraft,title"); viewErr == nil {
			var item ghPRItem
			if json.Unmarshal([]byte(viewOut), &item) == nil && strings.EqualFold(item.State, "MERGED") {
				return item.toChangeRequest(), nil
			}
		}
		return ChangeRequest{}, err
	}
	return ChangeRequest{Number: req.Number, URL: req.URL, State: domtask.PRStatusMerged}, nil
}
