package codehost

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	"os/exec"
	"strconv"
	"strings"
)

// GenericGitProvider handles any Git remote (`git_only`) without platform CLIs:
// branches are pushed via standard `git push` and remote stderr URLs are parsed
// and persisted for one-click PR/MR creation in the UI.
type GenericGitProvider struct{}

func (p *GenericGitProvider) Kind() Kind         { return KindGitOnly }
func (p *GenericGitProvider) Detect(string) bool { return true }
func (p *GenericGitProvider) CheckAuth(context.Context, string, string) (AuthStatus, error) {
	return AuthStatus{Authenticated: true, Detail: "git_only push mode"}, nil
}
func (p *GenericGitProvider) FindOpen(context.Context, string, string, string) (*ChangeRequest, error) {
	return nil, nil
}
func (p *GenericGitProvider) Create(_ context.Context, req CreateRequest) (ChangeRequest, error) {
	createURL := ParseRemoteCreateURL(req.PushOutput)
	return ChangeRequest{
		CreateURL: createURL,
		State:     domtask.PRStatusPushed,
		Title:     req.Title,
	}, nil
}
func (p *GenericGitProvider) Update(_ context.Context, req UpdateRequest) (ChangeRequest, error) {
	createURL := ParseRemoteCreateURL(req.PushOutput)
	return ChangeRequest{
		Number:    req.Number,
		URL:       req.URL,
		CreateURL: createURL,
		State:     domtask.PRStatusPushed,
		Title:     req.Title,
	}, nil
}
func (p *GenericGitProvider) Comment(context.Context, CommentRequest) error { return nil }
func (p *GenericGitProvider) Merge(_ context.Context, req MergeRequest) (ChangeRequest, error) {
	if req.URL != "" {
		return ChangeRequest{}, fmt.Errorf("git_only mode does not call a remote merge API; merge manually at %s", req.URL)
	}
	return ChangeRequest{}, errors.New("git_only mode does not call a remote merge API; merge the pushed branch on your Git host")
}

// CustomHookProvider executes a project-configured external command hook for
// internal or third-party code hosts (Gitee, Gitea, Codeup, Gerrit, etc.).
// The hook receives `<action>` as $1, `COCOGEM_PR_*` env vars, and JSON on stdin.
type CustomHookProvider struct {
	Command string
}

func (p *CustomHookProvider) Kind() Kind         { return KindCustom }
func (p *CustomHookProvider) Detect(string) bool { return strings.TrimSpace(p.Command) != "" }

type hookPayload struct {
	Action        string `json:"action"`
	RepoURL       string `json:"repo_url,omitempty"`
	BaseBranch    string `json:"base_branch,omitempty"`
	HeadBranch    string `json:"head_branch,omitempty"`
	Number        int    `json:"pr_number,omitempty"`
	URL           string `json:"pr_url,omitempty"`
	Title         string `json:"title,omitempty"`
	Body          string `json:"body,omitempty"`
	Draft         bool   `json:"draft,omitempty"`
	Comment       string `json:"comment,omitempty"`
	MergeStrategy string `json:"merge_strategy,omitempty"`
	TaskID        string `json:"task_id,omitempty"`
}

type hookResponse struct {
	Number        int    `json:"number,omitempty"`
	URL           string `json:"url,omitempty"`
	CreateURL     string `json:"create_url,omitempty"`
	State         string `json:"state,omitempty"`
	Title         string `json:"title,omitempty"`
	Authenticated *bool  `json:"authenticated,omitempty"`
	Detail        string `json:"detail,omitempty"`
	AlreadyMerged bool   `json:"already_merged,omitempty"`
}

func (p *CustomHookProvider) runHook(ctx context.Context, workDir string, payload hookPayload) (hookResponse, string, error) {
	if strings.TrimSpace(p.Command) == "" {
		return hookResponse{}, "", errors.New("custom PR hook command is not configured")
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return hookResponse{}, "", err
	}
	script := strings.TrimSpace(p.Command)
	if !strings.Contains(script, "$1") && !strings.Contains(script, "$@") && !strings.ContainsAny(script, "|;&\n") {
		script += ` "$1"`
	}
	cmd := exec.CommandContext(ctx, "sh", "-c", script, "cocogem-pr-hook", payload.Action)
	if workDir != "" {
		cmd.Dir = workDir
	}
	env := append(providerEnv(),
		"COCOGEM_PR_ACTION="+payload.Action,
		"COCOGEM_REPO_URL="+payload.RepoURL,
		"COCOGEM_BASE_BRANCH="+payload.BaseBranch,
		"COCOGEM_HEAD_BRANCH="+payload.HeadBranch,
		"COCOGEM_PR_NUMBER="+strconv.Itoa(payload.Number),
		"COCOGEM_PR_URL="+payload.URL,
		"COCOGEM_PR_TITLE="+payload.Title,
		"COCOGEM_PR_DRAFT="+strconv.FormatBool(payload.Draft),
		"COCOGEM_MERGE_STRATEGY="+payload.MergeStrategy,
		"COCOGEM_TASK_ID="+payload.TaskID,
	)
	cmd.Env = env
	cmd.Stdin = bytes.NewReader(encoded)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		combined := strings.TrimSpace(strings.TrimSpace(stdout.String()) + "\n" + strings.TrimSpace(stderr.String()))
		return hookResponse{}, combined, fmt.Errorf("custom PR hook %s: %w: %s", payload.Action, err, combined)
	}
	rawOut := strings.TrimSpace(stdout.String())
	var resp hookResponse
	if rawOut != "" && json.Unmarshal([]byte(rawOut), &resp) == nil {
		return resp, rawOut, nil
	}
	// Allow simple scripts that just print the PR/MR URL to stdout.
	if foundURL := ParseRemoteCreateURL(rawOut); foundURL != "" {
		resp.URL = foundURL
		resp.Number = ParsePRNumberFromURL(foundURL)
	}
	return resp, rawOut, nil
}

func (p *CustomHookProvider) CheckAuth(ctx context.Context, workDir, repoURL string) (AuthStatus, error) {
	resp, raw, err := p.runHook(ctx, workDir, hookPayload{Action: "check_auth", RepoURL: repoURL})
	if err != nil {
		return AuthStatus{Authenticated: false, Detail: raw}, err
	}
	ok := true
	if resp.Authenticated != nil {
		ok = *resp.Authenticated
	}
	detail := resp.Detail
	if detail == "" {
		detail = raw
	}
	return AuthStatus{Authenticated: ok, Detail: detail}, nil
}

func (p *CustomHookProvider) FindOpen(ctx context.Context, workDir, repoURL, headBranch string) (*ChangeRequest, error) {
	resp, _, err := p.runHook(ctx, workDir, hookPayload{Action: "find_open", RepoURL: repoURL, HeadBranch: headBranch})
	if err != nil {
		return nil, err
	}
	if resp.Number == 0 && resp.URL == "" {
		return nil, nil
	}
	state := resp.State
	if state == "" {
		state = domtask.PRStatusOpen
	}
	return &ChangeRequest{Number: resp.Number, URL: resp.URL, CreateURL: resp.CreateURL, State: state, Title: resp.Title}, nil
}

func (p *CustomHookProvider) Create(ctx context.Context, req CreateRequest) (ChangeRequest, error) {
	resp, _, err := p.runHook(ctx, req.WorkDir, hookPayload{
		Action: "create", RepoURL: req.RepoURL, BaseBranch: req.BaseBranch, HeadBranch: req.HeadBranch,
		Title: req.Title, Body: req.Body, Draft: req.Draft, TaskID: req.TaskID,
	})
	if err != nil {
		return ChangeRequest{}, err
	}
	state := resp.State
	if state == "" {
		if req.Draft {
			state = domtask.PRStatusDraft
		} else {
			state = domtask.PRStatusOpen
		}
	}
	num := resp.Number
	if num == 0 {
		num = ParsePRNumberFromURL(resp.URL)
	}
	return ChangeRequest{Number: num, URL: resp.URL, CreateURL: resp.CreateURL, State: state, Title: req.Title}, nil
}

func (p *CustomHookProvider) Update(ctx context.Context, req UpdateRequest) (ChangeRequest, error) {
	resp, _, err := p.runHook(ctx, req.WorkDir, hookPayload{
		Action: "update", RepoURL: req.RepoURL, BaseBranch: req.BaseBranch, HeadBranch: req.HeadBranch,
		Number: req.Number, URL: req.URL, Title: req.Title, Body: req.Body, Draft: req.Draft, TaskID: req.TaskID,
	})
	if err != nil {
		return ChangeRequest{}, err
	}
	state := resp.State
	if state == "" {
		if req.Draft {
			state = domtask.PRStatusDraft
		} else {
			state = domtask.PRStatusOpen
		}
	}
	num := resp.Number
	if num == 0 {
		num = req.Number
	}
	url := resp.URL
	if url == "" {
		url = req.URL
	}
	return ChangeRequest{Number: num, URL: url, CreateURL: resp.CreateURL, State: state, Title: req.Title}, nil
}

func (p *CustomHookProvider) Comment(ctx context.Context, req CommentRequest) error {
	_, _, err := p.runHook(ctx, req.WorkDir, hookPayload{
		Action: "comment", RepoURL: req.RepoURL, HeadBranch: req.HeadBranch,
		Number: req.Number, URL: req.URL, Comment: req.Body, TaskID: req.TaskID,
	})
	return err
}

func (p *CustomHookProvider) Merge(ctx context.Context, req MergeRequest) (ChangeRequest, error) {
	resp, raw, err := p.runHook(ctx, req.WorkDir, hookPayload{
		Action: "merge", RepoURL: req.RepoURL, BaseBranch: req.BaseBranch, HeadBranch: req.HeadBranch,
		Number: req.Number, URL: req.URL, MergeStrategy: req.Strategy, TaskID: req.TaskID,
	})
	if err != nil {
		if strings.Contains(strings.ToLower(raw+" "+err.Error()), "already merged") {
			return ChangeRequest{Number: req.Number, URL: req.URL, State: domtask.PRStatusMerged}, nil
		}
		return ChangeRequest{}, err
	}
	num := resp.Number
	if num == 0 {
		num = req.Number
	}
	url := resp.URL
	if url == "" {
		url = req.URL
	}
	return ChangeRequest{Number: num, URL: url, State: domtask.PRStatusMerged}, nil
}
