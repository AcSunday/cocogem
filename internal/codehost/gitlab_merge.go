package codehost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
)

func (p *GitLabProvider) Inspect(ctx context.Context, req MergeRequest) (MergeInspection, error) {
	if req.Automatic {
		return MergeInspection{}, errors.New("当前不支持 GitLab 自动合并")
	}
	host, repo, err := mergeRepository(req.RepoURL)
	if err != nil {
		return MergeInspection{}, err
	}
	project := "projects/" + url.PathEscape(repo)
	remote := fmt.Sprintf("%s/merge_requests/%d", project, req.Number)
	out, err := p.runGLab(ctx, req.WorkDir, "api", "--hostname", host, remote)
	var mr struct {
		glabMRItem
		SHA           string                       `json:"sha"`
		SourceBranch  string                       `json:"source_branch"`
		TargetBranch  string                       `json:"target_branch"`
		SourceProject int                          `json:"source_project_id"`
		TargetProject int                          `json:"target_project_id"`
		MergeStatus   string                       `json:"detailed_merge_status"`
		Pipeline      struct{ SHA, Status string } `json:"head_pipeline"`
	}
	if err != nil || json.Unmarshal([]byte(out), &mr) != nil || mr.SourceProject <= 0 || mr.SourceProject != mr.TargetProject ||
		(mr.State != "opened" && mr.State != "closed" && mr.State != "merged") ||
		!strings.EqualFold(mr.WebURL, fmt.Sprintf("https://%s/%s/-/merge_requests/%d", host, repo, req.Number)) ||
		mr.TargetBranch != req.BaseBranch || mr.SourceBranch != req.HeadBranch {
		return MergeInspection{}, errors.New("无法确认 GitLab 合并请求的仓库或分支")
	}
	out, err = p.runGLab(ctx, req.WorkDir, "api", "--hostname", host, project+"/repository/branches/"+url.PathEscape(req.BaseBranch))
	var target struct{ Commit struct{ ID string } }
	if err != nil || json.Unmarshal([]byte(out), &target) != nil {
		return MergeInspection{}, errors.New("无法确认 GitLab 目标分支的最新提交")
	}
	result := MergeInspection{
		ChangeRequest: mr.toChangeRequest(),
		HeadSHA:       mr.SHA, BaseSHA: target.Commit.ID,
		HeadBranch: mr.SourceBranch, BaseBranch: mr.TargetBranch,
	}
	if mr.State == "opened" && mr.MergeStatus != "mergeable" {
		if !(req.CheckAcceptance && !req.Automatic && mr.MergeStatus == "draft_status") {
			result.Reason = MergePolicyUnavailable
		}
	}
	if req.CheckAcceptance && mr.State == "opened" {
		switch {
		case mr.Pipeline.SHA != mr.SHA:
			result.Reason = MergePolicyUnavailable
		case mr.Pipeline.Status == "failed" || mr.Pipeline.Status == "canceled":
			result.Reason = MergeCIFailed
		case mr.Pipeline.Status == "running" || mr.Pipeline.Status == "pending" || mr.Pipeline.Status == "created" || mr.Pipeline.Status == "waiting_for_resource" || mr.Pipeline.Status == "preparing" || mr.Pipeline.Status == "scheduled":
			result.Reason = MergeCIPending
		case mr.Pipeline.Status == "success":
			if !req.Automatic && mr.MergeStatus == "draft_status" {
				result.Reason = ""
			}
		default:
			result.Reason = MergePolicyUnavailable
		}
	}
	return result, nil
}

func (p *GitLabProvider) submitMerge(ctx context.Context, req MergeRequest) error {
	if req.Strategy == domws.PRMergeStrategyRebase {
		return errors.New("请在 GitLab 上确认变基后的提交再合并")
	}
	host, repo, err := mergeRepository(req.RepoURL)
	if err != nil {
		return err
	}
	endpoint := fmt.Sprintf("projects/%s/merge_requests/%d/merge", url.PathEscape(repo), req.Number)
	args := []string{"api", "--hostname", host, "--method", "PUT", endpoint, "-f", "sha=" + req.ExpectedHeadSHA}
	if req.Strategy == domws.PRMergeStrategySquash {
		args = append(args, "-F", "squash=true")
	}
	if _, err := p.runGLab(ctx, req.WorkDir, args...); err != nil {
		return errors.New("GitLab 未确认合并，请检查分支和平台要求")
	}
	return nil
}
