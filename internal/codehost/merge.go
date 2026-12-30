package codehost

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
)

type MergeReason string

const (
	MergeCIPending         MergeReason = "ci_pending"
	MergeCIFailed          MergeReason = "ci_failed"
	MergeReviewRequired    MergeReason = "review_required"
	MergeChangesRequested  MergeReason = "changes_requested"
	MergePolicyUnavailable MergeReason = "policy_unavailable"
)

type MergeInspection struct {
	ChangeRequest
	HeadSHA, BaseSHA       string
	HeadBranch, BaseBranch string
	AutoMergeReady         bool
	Reason                 MergeReason
}

type MergeInspector interface {
	Inspect(context.Context, MergeRequest) (MergeInspection, error)
}

var (
	fullOID  = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)
	repoPart = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)
)

// Bind each CLI request explicitly to the repository selected for this task.
func mergeRepository(raw string) (string, string, error) {
	invalid := errors.New("无法核实远端仓库地址，已保留分支")
	var path string
	host := ParseRepoHost(raw)
	if !repoPart.MatchString(host) {
		return "", "", invalid
	}
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "https" && u.Scheme != "ssh") || u.RawQuery != "" || u.Fragment != "" ||
			u.Port() != "" || u.RawPath != "" || u.Scheme == "https" && u.User != nil {
			return "", "", invalid
		}
		path = strings.TrimPrefix(u.Path, "/")
	} else {
		_, path, _ = strings.Cut(raw, ":")
	}
	path = strings.TrimSuffix(strings.TrimSuffix(path, "/"), ".git")
	parts := strings.Split(path, "/")
	if len(parts) < 2 {
		return "", "", invalid
	}
	for _, part := range parts {
		if !repoPart.MatchString(part) {
			return "", "", invalid
		}
	}
	return host, path, nil
}

// Inspect validates the live identity before using any check or merge result.
func Inspect(ctx context.Context, provider ChangeRequestProvider, req MergeRequest) (MergeInspection, error) {
	inspector, ok := provider.(MergeInspector)
	if !ok || (req.Automatic && provider.Kind() != KindGitHub) {
		return MergeInspection{}, errors.New("当前代码平台无法核实合并条件，请在平台上完成合并")
	}
	if req.Number == 0 {
		req.Number = ParsePRNumberFromURL(req.URL)
	}
	if req.Number <= 0 || req.HeadBranch == "" || req.BaseBranch == "" || req.HeadBranch == req.BaseBranch ||
		!fullOID.MatchString(req.ExpectedHeadSHA) || (req.Automatic || req.ExpectedBaseSHA != "") && !fullOID.MatchString(req.ExpectedBaseSHA) {
		return MergeInspection{}, errors.New("缺少可核实的分支或提交信息，已保留分支")
	}
	observed, err := inspector.Inspect(ctx, req)
	if err != nil {
		return MergeInspection{}, err
	}
	if observed.Number != req.Number || observed.URL == "" || req.URL != "" && observed.URL != req.URL ||
		observed.HeadBranch != req.HeadBranch || observed.BaseBranch != req.BaseBranch ||
		observed.HeadSHA != req.ExpectedHeadSHA || !fullOID.MatchString(observed.BaseSHA) ||
		observed.State != domtask.PRStatusMerged && req.ExpectedBaseSHA != "" && observed.BaseSHA != req.ExpectedBaseSHA {
		return MergeInspection{}, errors.New("远端分支或提交已变化，需要重新验证")
	}
	switch observed.State {
	case domtask.PRStatusOpen, domtask.PRStatusDraft, domtask.PRStatusClosed, domtask.PRStatusMerged:
		return observed, nil
	default:
		return MergeInspection{}, errors.New("无法确认远端合并请求的状态")
	}
}

// MergeExact never infers success from a CLI exit status. A lost response can
// be reconciled by inspecting the same PR, without replaying the mutation.
func MergeExact(ctx context.Context, provider ChangeRequestProvider, req MergeRequest) (ChangeRequest, error) {
	return MergeExactIf(ctx, provider, req, nil)
}

// MergeExactIf rechecks the caller's durable authorization after the slow
// provider inspection, immediately before the exact-head merge command.
func MergeExactIf(ctx context.Context, provider ChangeRequestProvider, req MergeRequest, authorized func() error) (ChangeRequest, error) {
	before, err := Inspect(ctx, provider, req)
	if err != nil {
		return ChangeRequest{}, err
	}
	if before.State == domtask.PRStatusMerged {
		return before.ChangeRequest, nil
	}
	if before.State != domtask.PRStatusOpen || before.Reason != "" || req.Automatic && !before.AutoMergeReady {
		return ChangeRequest{}, errors.New("远端合并条件尚未满足，已保留分支")
	}
	if req.Strategy == "" {
		req.Strategy = domws.PRMergeStrategySquash
	}
	if !domws.ValidPRMergeStrategy(req.Strategy) {
		return ChangeRequest{}, errors.New("无法确认合并方式")
	}
	if authorized != nil {
		if err := authorized(); err != nil {
			return ChangeRequest{}, err
		}
	}
	req.Number, req.URL = before.Number, before.URL
	if constrained, ok := provider.(interface {
		submitMerge(context.Context, MergeRequest) error
	}); ok {
		err = constrained.submitMerge(ctx, req)
	} else {
		_, err = provider.Merge(ctx, req)
	}
	after, checkErr := Inspect(ctx, provider, req)
	if checkErr == nil && after.State == domtask.PRStatusMerged {
		return after.ChangeRequest, nil
	}
	if err != nil {
		return ChangeRequest{}, fmt.Errorf("未能确认远端已合并，已保留分支：%w", err)
	}
	if checkErr != nil {
		return ChangeRequest{}, checkErr
	}
	return ChangeRequest{}, errors.New("远端尚未确认已合并，已保留分支")
}
