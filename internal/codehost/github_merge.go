package codehost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	domtask "github.com/AcSunday/cocogem/internal/domain/task"
)

const githubPull = `query($owner: String!, $repo: String!, $number: Int!) {
  repository(owner: $owner, name: $repo) {
    pullRequest(number: $number) {
      number url title state isDraft isCrossRepository headRefName baseRefName headRefOid baseRefOid
      mergeable mergeStateStatus reviewDecision
      baseRef { target { oid } %s }
      %s
    }
  }
}`

const githubProtection = `branchProtectionRule {
  requiresStatusChecks requiresStrictStatusChecks isAdminEnforced requiresApprovingReviews
  requiredStatusCheckContexts bypassPullRequestAllowances(first: 1) { totalCount }
}`

const githubChecks = `commits(last: 1) { nodes { commit {
  oid statusCheckRollup {
    state contexts(first: 100) {
      totalCount pageInfo { hasNextPage } nodes {
        __typename
        ... on CheckRun { name status conclusion isRequired(pullRequestNumber: $number) }
        ... on StatusContext { context state isRequired(pullRequestNumber: $number) }
      }
    }
  }
} } }`

type ghPull struct {
	Number                                           int
	URL, Title, State                                string
	IsDraft, IsCrossRepository                       *bool
	HeadRefName, BaseRefName, HeadRefOID, BaseRefOID string
	Mergeable, MergeStateStatus                      string
	ReviewDecision                                   json.RawMessage
	BaseRef                                          struct {
		Target               struct{ OID string }
		BranchProtectionRule struct {
			RequiresStatusChecks, RequiresStrictStatusChecks, IsAdminEnforced bool
			RequiresApprovingReviews                                          *bool
			RequiredStatusCheckContexts                                       []string
			BypassPullRequestAllowances                                       struct{ TotalCount *int }
		}
	}
	Commits struct {
		Nodes []struct {
			Commit struct {
				OID               string
				StatusCheckRollup ghRollup
			}
		}
	}
}

type ghRollup struct {
	State    string
	Contexts struct {
		TotalCount int
		PageInfo   struct{ HasNextPage *bool }
		Nodes      []struct {
			Type                                     string `json:"__typename"`
			Name, Status, Conclusion, Context, State string
			IsRequired                               *bool
		}
	}
}

func (p *GitHubProvider) Inspect(ctx context.Context, req MergeRequest) (MergeInspection, error) {
	host, repo, err := mergeRepository(req.RepoURL)
	if err != nil {
		return MergeInspection{}, err
	}
	owner, name, _ := strings.Cut(repo, "/")
	if strings.Contains(name, "/") {
		return MergeInspection{}, errors.New("无法核实 GitHub 仓库路径")
	}
	var rule, checks string
	if req.Automatic {
		rule, checks = githubProtection, githubChecks
	} else if req.CheckAcceptance {
		rule, checks = "branchProtectionRule { requiredStatusCheckContexts }", githubChecks
	}
	query := fmt.Sprintf(githubPull, rule, checks)
	out, err := p.runGH(ctx, req.WorkDir, "api", "graphql", "--hostname", host, "-f", "query="+query,
		"-f", "owner="+owner, "-f", "repo="+name, "-F", "number="+strconv.Itoa(req.Number))
	var response struct {
		Errors []json.RawMessage
		Data   struct{ Repository struct{ PullRequest ghPull } }
	}
	if err != nil || json.Unmarshal([]byte(out), &response) != nil || len(response.Errors) > 0 {
		return MergeInspection{}, errors.New("无法读取 GitHub 的提交、检查和分支保护状态")
	}
	pr := response.Data.Repository.PullRequest
	if pr.IsCrossRepository == nil || *pr.IsCrossRepository || pr.IsDraft == nil ||
		!strings.EqualFold(pr.URL, fmt.Sprintf("https://%s/%s/pull/%d", host, repo, req.Number)) ||
		(pr.State != "OPEN" && pr.State != "CLOSED" && pr.State != "MERGED") ||
		(pr.State == "OPEN" && pr.BaseRef.Target.OID != pr.BaseRefOID) {
		return MergeInspection{}, errors.New("GitHub 返回的仓库或分支不匹配，需要重新验证")
	}
	item := ghPRItem{Number: pr.Number, URL: pr.URL, State: pr.State, IsDraft: *pr.IsDraft, Title: pr.Title}
	result := MergeInspection{
		ChangeRequest: item.toChangeRequest(),
		HeadBranch:    pr.HeadRefName, BaseBranch: pr.BaseRefName,
		HeadSHA: pr.HeadRefOID, BaseSHA: pr.BaseRefOID,
	}
	if req.CheckAcceptance && !req.Automatic && (result.State == domtask.PRStatusOpen || result.State == domtask.PRStatusDraft) {
		// Accepting a pushed draft does not require permission to merge.
		// It does require checks on the exact published commit.
		result.Reason = pr.checkReason()
		if result.Reason == "" {
			switch string(pr.ReviewDecision) {
			case `"REVIEW_REQUIRED"`:
				result.Reason = MergeReviewRequired
			case `"CHANGES_REQUESTED"`:
				result.Reason = MergeChangesRequested
			case "null", `"APPROVED"`:
			default:
				result.Reason = MergePolicyUnavailable
			}
		}
	} else if result.State == domtask.PRStatusOpen {
		result.Reason = pr.reason(req.Automatic)
		result.AutoMergeReady = req.Automatic && result.Reason == ""
	} else if result.State != domtask.PRStatusMerged {
		result.Reason = MergePolicyUnavailable
	}
	return result, nil
}

func (pr ghPull) reason(automatic bool) MergeReason {
	switch string(pr.ReviewDecision) {
	case `"REVIEW_REQUIRED"`:
		return MergeReviewRequired
	case `"CHANGES_REQUESTED"`:
		return MergeChangesRequested
	case "null", `"APPROVED"`:
	default:
		return MergePolicyUnavailable
	}
	if automatic {
		rule := pr.BaseRef.BranchProtectionRule
		bypass := rule.BypassPullRequestAllowances.TotalCount
		if !rule.RequiresStatusChecks || !rule.RequiresStrictStatusChecks || !rule.IsAdminEnforced ||
			bypass == nil || *bypass != 0 || rule.RequiresApprovingReviews == nil || len(rule.RequiredStatusCheckContexts) == 0 {
			return MergePolicyUnavailable
		}
		if *rule.RequiresApprovingReviews && string(pr.ReviewDecision) != `"APPROVED"` {
			return MergeReviewRequired
		}
		if reason := pr.checkReason(); reason != "" {
			return reason
		}
	}
	if pr.Mergeable != "MERGEABLE" || pr.MergeStateStatus != "CLEAN" {
		return MergePolicyUnavailable
	}
	return ""
}

func (pr ghPull) checkReason() MergeReason {
	if len(pr.Commits.Nodes) != 1 || pr.Commits.Nodes[0].Commit.OID != pr.HeadRefOID {
		return MergePolicyUnavailable
	}
	return pr.Commits.Nodes[0].Commit.StatusCheckRollup.reason(pr.BaseRef.BranchProtectionRule.RequiredStatusCheckContexts)
}

func (checks ghRollup) reason(required []string) MergeReason {
	switch checks.State {
	case "EXPECTED", "PENDING":
		return MergeCIPending
	case "FAILURE", "ERROR":
		return MergeCIFailed
	case "SUCCESS":
	default:
		return MergePolicyUnavailable
	}
	contexts := checks.Contexts
	if contexts.PageInfo.HasNextPage == nil || *contexts.PageInfo.HasNextPage || contexts.TotalCount != len(contexts.Nodes) {
		return MergePolicyUnavailable
	}
	passed := make(map[string]bool)
	for _, check := range contexts.Nodes {
		if check.IsRequired == nil {
			return MergePolicyUnavailable
		}
		if !*check.IsRequired {
			continue
		}
		switch check.Type {
		case "CheckRun":
			if check.Status != "COMPLETED" {
				return MergeCIPending
			}
			if check.Conclusion != "SUCCESS" {
				return MergeCIFailed
			}
			passed[check.Name] = true
		case "StatusContext":
			switch check.State {
			case "PENDING", "EXPECTED":
				return MergeCIPending
			case "SUCCESS":
				passed[check.Context] = true
			default:
				return MergeCIFailed
			}
		default:
			return MergePolicyUnavailable
		}
	}
	for _, name := range required {
		if name == "" || !passed[name] {
			return MergePolicyUnavailable
		}
	}
	return ""
}

func (p *GitHubProvider) submitMerge(ctx context.Context, req MergeRequest) error {
	host, repo, err := mergeRepository(req.RepoURL)
	if err != nil {
		return err
	}
	// Use the immediate API. "gh pr merge" may enqueue a future merge.
	endpoint := fmt.Sprintf("repos/%s/pulls/%d/merge", repo, req.Number)
	_, err = p.runGH(ctx, req.WorkDir, "api", "--hostname", host, "--method", "PUT", endpoint,
		"-f", "sha="+req.ExpectedHeadSHA, "-f", "merge_method="+req.Strategy)
	if err != nil {
		return errors.New("GitHub 未确认合并，请检查分支和平台要求")
	}
	return nil
}
