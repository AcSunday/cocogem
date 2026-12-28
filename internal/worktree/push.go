package worktree

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"

	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
)

// PushRequest binds the transport to the work and destination the user saw.
// Previous is empty only for a new branch. A retry of an already published
// commit performs no second push (including no repeated push options).
type PushRequest struct {
	Root, RepoURL, Branch, Head, Previous string
	Options                               []string
	// Revalidate permission after the network preflight, immediately before git push.
	Authorize func() error
}

var errRemoteChanged = fmt.Errorf("%w: 仓库或交付分支已变化，已保留本地成果", domid.ErrConflict)

func (m *Manager) checkPRCheckout(ctx context.Context, item domexec.WorkspaceExecution) error {
	expected := item.LastCommittedOID
	if expected == "" {
		expected = item.BaseSnapshotOID
	}
	if expected == "" {
		expected = item.BaseRevision
	}
	head, err := m.git(ctx, item.Path, "--no-replace-objects", "rev-parse", "--verify", "HEAD")
	if err != nil || head != expected || !fullGitOID.MatchString(expected) {
		return errCandidateOwnership
	}
	// A reopened candidate can be detached, but never attached to a user's ref.
	ref, err := m.git(ctx, item.Path, "rev-parse", "--symbolic-full-name", "HEAD")
	if err != nil || ref != "HEAD" && (item.BranchName == "" || ref != "refs/heads/"+item.BranchName) {
		return errCandidateOwnership
	}
	return nil
}

// VerifyPRVersion requires the local branch, the working files and the
// durable execution to represent the same commit. No git status cache or
// filename heuristics can substitute for comparison of the trees.
func (m *Manager) VerifyPRVersion(ctx context.Context, item domexec.WorkspaceExecution, head string) error {
	if !item.PRMode || item.Kind != "git_worktree" || item.LastCommittedOID != head ||
		item.BranchName == "" || !fullGitOID.MatchString(head) {
		return errCandidateOwnership
	}
	if err := m.ValidateCandidate(ctx, item); err != nil {
		return err
	}
	if err := m.checkPRCheckout(ctx, item); err != nil {
		return err
	}
	branchTip, err := m.git(ctx, item.CanonicalRoot, "--no-replace-objects", "rev-parse", "--verify", "refs/heads/"+item.BranchName)
	if err != nil || branchTip != head {
		return errCandidateOwnership
	}
	sent, err := m.git(ctx, item.Path, "--no-replace-objects", "rev-parse", "--verify", head+"^{tree}")
	if err != nil {
		return errCandidateOwnership
	}
	current, err := m.snapshotWorktreeTree(ctx, item.Path)
	if err != nil || current != sent {
		return fmt.Errorf("%w: 交付后文件已变化，请重新核验", domid.ErrConflict)
	}
	return nil
}

// CheckPRDestination also protects historical tasks created with a configured
// repository. Never silently retarget a pull request after a remote edit.
func CheckPRDestination(ctx context.Context, root, repoURL string) error {
	if root == "" || repoURL == "" || (!filepath.IsAbs(repoURL) && !domws.SafeDeliveryRemote(repoURL)) {
		return errRemoteChanged
	}
	for _, args := range [][]string{{"remote", "get-url", "--all", "origin"}, {"remote", "get-url", "--push", "--all", "origin"}} {
		actual, err := runUserGitHermeticHooks(ctx, root, args...)
		if err != nil || actual != repoURL {
			return errRemoteChanged
		}
	}
	return nil
}

func remoteBranchHead(ctx context.Context, req PushRequest) (string, error) {
	if !strings.HasPrefix(req.Branch, "cocogem/task-") || !fullGitOID.MatchString(req.Head) {
		return "", errRemoteChanged
	}
	if err := CheckPRDestination(ctx, req.Root, req.RepoURL); err != nil {
		return "", err
	}
	ref := "refs/heads/" + req.Branch
	if _, err := runUserGitHermeticHooks(ctx, req.Root, "check-ref-format", ref); err != nil {
		return "", errRemoteChanged
	}
	// Do not mix SSH diagnostics from stderr into the list of remote refs.
	cmd := exec.CommandContext(ctx, "git", "-c", "core.hooksPath=/dev/null", "ls-remote", "--refs", "--", req.RepoURL, ref)
	cmd.Dir, cmd.Env = req.Root, userGitEnvironment()
	out, err := cmd.Output()
	if err != nil {
		return "", errors.New("无法核实远端分支，已保留本地成果")
	}
	if len(out) == 0 {
		return "", nil
	}
	tip, remote, ok := strings.Cut(strings.TrimSpace(string(out)), "\t")
	if !ok || remote != ref || !fullGitOID.MatchString(tip) {
		return "", errRemoteChanged
	}
	return tip, nil
}

func RemoteContainsDelivery(ctx context.Context, req PushRequest) bool {
	tip, err := remoteBranchHead(ctx, req)
	return err == nil && tip == req.Head
}

// PushBranch never reads the head from a mutable branch for transmission.
// Check a fast-forward locally, then require that exact old tip on the server.
// Never hold a repository lock over network I/O.
func (m *Manager) PushBranch(ctx context.Context, req PushRequest) (PushResult, error) {
	branch := "refs/heads/" + req.Branch
	local, err := m.git(ctx, req.Root, "--no-replace-objects", "rev-parse", "--verify", branch+"^{commit}")
	if err != nil || local != req.Head {
		return PushResult{}, errRemoteChanged
	}
	remote, err := remoteBranchHead(ctx, req)
	if err != nil {
		return PushResult{}, err
	}
	if remote == req.Head {
		return PushResult{HeadOID: req.Head}, nil
	}
	if remote != req.Previous {
		return PushResult{}, errRemoteChanged
	}
	if remote != "" {
		if _, err := m.git(ctx, req.Root, "--no-replace-objects", "merge-base", "--is-ancestor", remote, req.Head); err != nil {
			return PushResult{}, errRemoteChanged
		}
	}
	args := []string{"--no-replace-objects", "-c", "core.hooksPath=/dev/null", "-c", "push.followTags=false", "-c", "push.recurseSubmodules=no", "push", "--force-with-lease=" + branch + ":" + req.Previous}
	for _, opt := range req.Options {
		if strings.TrimSpace(opt) != "" {
			args = append(args, "-o", opt)
		}
	}
	args = append(args, "--", req.RepoURL, req.Head+":"+branch)
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir, cmd.Env = req.Root, userGitEnvironment()
	if req.Authorize != nil {
		if err := req.Authorize(); err != nil {
			return PushResult{}, err
		}
	}
	output, pushErr := cmd.CombinedOutput()
	result := PushResult{Output: strings.TrimSpace(string(output)), HeadOID: req.Head}
	if pushErr != nil {
		// Keep potentially credential-bearing network diagnostics out of Task.PR.
		return result, errors.New("未确认推送成功，请检查网络、远端版本或仓库写入权限")
	}
	_ = m.withRepoLock(req.Root, func() error {
		_, _ = m.git(ctx, req.Root, "config", "branch."+req.Branch+".remote", "origin")
		_, _ = m.git(ctx, req.Root, "config", "branch."+req.Branch+".merge", branch)
		return nil
	})
	return result, nil
}
