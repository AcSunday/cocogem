package worktree

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	toolfs "github.com/AcSunday/cocogem/internal/tool/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const defaultFetchWindow = 30 * time.Second

// GitRepoInfo describes the auto-detected Git metadata of a local directory.
type GitRepoInfo struct {
	IsGit      bool   `json:"is_git"`
	HasCommits bool   `json:"has_commits"`
	RepoURL    string `json:"repo_url,omitempty"`
	BaseBranch string `json:"base_branch,omitempty"`
	Provider   string `json:"provider,omitempty"`
}

// CommitPRResult records the outcome of lazily creating/updating the task's
// branch and committing net changes relative to the baseline or prior push.
type CommitPRResult struct {
	HasChanges   bool
	IsFollowUp   bool
	BranchName   string
	BaseBranch   string
	BaseOID      string
	CommitOID    string
	ShortSHA     string
	CommitCount  int
	DiffStat     string
	ChangedPaths []string
	HygieneHints []string
}

// PushResult captures the output and commit OID of a remote branch push.
type PushResult struct {
	Output  string
	HeadOID string
}

// TaskBranchName returns the deterministic branch name for a durable task.
func TaskBranchName(taskID string) string {
	trimmed := strings.TrimSpace(taskID)
	trimmed = strings.TrimPrefix(trimmed, "task-")
	trimmed = strings.TrimPrefix(trimmed, "task_")
	clean := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, trimmed)
	clean = strings.Trim(clean, "-_")
	if clean == "" {
		clean = "work"
	}
	if len(clean) > 12 {
		if len(clean) == 36 && clean[8] == '-' {
			clean = clean[:8]
		} else {
			sum := sha256.Sum256([]byte(taskID))
			clean = strings.TrimRight(clean[:8], "-_") + "-" + hex.EncodeToString(sum[:2])
		}
	}
	return "cocogem/task-" + clean
}

// repoMutex returns the lightweight per-repository mutex keyed by canonical root.
// Callers must hold it only around millisecond-level shared .git metadata
// operations (fetch, worktree add/remove/prune, ref/branch/config updates) and
// never around development, tests, builds, or network git push.
func (m *Manager) repoMutex(canonicalRoot string) *sync.Mutex {
	key := filepath.Clean(canonicalRoot)
	m.repoLocksMu.Lock()
	defer m.repoLocksMu.Unlock()
	if m.repoLocks == nil {
		m.repoLocks = map[string]*sync.Mutex{}
	}
	mu, ok := m.repoLocks[key]
	if !ok {
		mu = &sync.Mutex{}
		m.repoLocks[key] = mu
	}
	return mu
}

func (m *Manager) withRepoLock(canonicalRoot string, fn func() error) error {
	if canonicalRoot == "" {
		return fn()
	}
	mu := m.repoMutex(canonicalRoot)
	mu.Lock()
	defer mu.Unlock()
	return fn()
}

// fetchOriginThrottled fetches origin at most once per repository within the
// configured throttle window (default 30s) so parallel task starts share a
// single remote fetch and never collide on packed-refs.lock.
func (m *Manager) fetchOriginThrottled(ctx context.Context, canonicalRoot string) (fetched bool, err error) {
	window := m.fetchWindow
	if window <= 0 {
		window = defaultFetchWindow
	}
	key := filepath.Clean(canonicalRoot)
	err = m.withRepoLock(key, func() error {
		now := m.now()
		m.fetchMu.Lock()
		if m.lastFetch == nil {
			m.lastFetch = map[string]time.Time{}
		}
		last, ok := m.lastFetch[key]
		m.fetchMu.Unlock()
		if ok && now.Sub(last) < window {
			return nil
		}
		// Skip fetch cleanly if no origin remote is configured.
		if _, remoteErr := m.git(ctx, key, "remote", "get-url", "origin"); remoteErr != nil {
			return nil
		}
		fetchCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		if _, fetchErr := runUserGitHermeticHooks(fetchCtx, key, "-c", "gc.auto=0", "fetch", "--no-tags", "--quiet", "origin"); fetchErr != nil {
			return fetchErr
		}
		fetched = true
		m.fetchMu.Lock()
		m.lastFetch[key] = m.now()
		m.fetchMu.Unlock()
		return nil
	})
	return fetched, err
}

func runUserGitHermeticHooks(ctx context.Context, dir string, args ...string) (string, error) {
	full := append([]string{"-c", "core.hooksPath=/dev/null"}, args...)
	cmd := exec.CommandContext(ctx, "git", full...)
	cmd.Dir = dir
	cmd.Env = userGitEnvironment()
	output, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(output)))
	}
	return strings.TrimSpace(string(output)), nil
}

// InspectGitRepo detects whether root is a Git repository, its origin URL, and
// its default base branch (preferring origin/HEAD).
func InspectGitRepo(ctx context.Context, root string) GitRepoInfo {
	if strings.TrimSpace(root) == "" {
		return GitRepoInfo{}
	}
	resolved, err := canonical(root)
	if err != nil {
		return GitRepoInfo{}
	}
	run := func(args ...string) (string, error) {
		full := append([]string{"-c", "core.hooksPath=/dev/null"}, args...)
		cmd := exec.CommandContext(ctx, "git", full...)
		cmd.Dir = resolved
		cmd.Env = gitEnvironment()
		out, cmdErr := cmd.Output()
		if cmdErr != nil {
			return "", cmdErr
		}
		return strings.TrimSpace(string(out)), nil
	}
	inside, err := run("rev-parse", "--is-inside-work-tree")
	if err != nil || inside != "true" {
		return GitRepoInfo{}
	}
	info := GitRepoInfo{IsGit: true}
	if _, headErr := run("rev-parse", "--verify", "--quiet", "HEAD"); headErr == nil {
		info.HasCommits = true
	}
	if remote, remoteErr := run("remote", "get-url", "origin"); remoteErr == nil {
		info.RepoURL = remote
	}
	info.BaseBranch = detectBaseBranch(run)
	return info
}

func detectBaseBranch(run func(args ...string) (string, error)) string {
	if ref, err := run("symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); err == nil && ref != "" {
		return strings.TrimPrefix(ref, "origin/")
	}
	for _, candidate := range []string{"main", "master"} {
		if _, err := run("rev-parse", "--verify", "--quiet", "refs/remotes/origin/"+candidate+"^{commit}"); err == nil {
			return candidate
		}
	}
	if branch, err := run("symbolic-ref", "--quiet", "--short", "HEAD"); err == nil && branch != "" {
		return branch
	}
	for _, candidate := range []string{"main", "master"} {
		if _, err := run("rev-parse", "--verify", "--quiet", "refs/heads/"+candidate+"^{commit}"); err == nil {
			return candidate
		}
	}
	return "main"
}

func (m *Manager) resolveBaseBranch(ctx context.Context, root, configured string) string {
	if b := strings.TrimSpace(configured); b != "" {
		return b
	}
	return detectBaseBranch(func(args ...string) (string, error) {
		return m.git(ctx, root, args...)
	})
}

func (m *Manager) resolveCleanBaseOID(ctx context.Context, root, baseBranch string) (string, error) {
	candidates := []string{
		"refs/remotes/origin/" + baseBranch + "^{commit}",
		"refs/heads/" + baseBranch + "^{commit}",
		"HEAD^{commit}",
	}
	for _, ref := range candidates {
		if oid, err := m.git(ctx, root, "rev-parse", "--verify", "--quiet", ref); err == nil && oid != "" {
			return oid, nil
		}
	}
	return "", fmt.Errorf("resolve clean base revision for %q: no valid commit found", baseBranch)
}

func (m *Manager) resolveExistingBranchOID(ctx context.Context, root, branch string) string {
	if strings.TrimSpace(branch) == "" {
		return ""
	}
	for _, ref := range []string{
		"refs/heads/" + branch + "^{commit}",
		"refs/remotes/origin/" + branch + "^{commit}",
	} {
		if oid, err := m.git(ctx, root, "rev-parse", "--verify", "--quiet", ref); err == nil && oid != "" {
			return oid
		}
	}
	return ""
}

func (m *Manager) snapshotMutex(authorID string) *sync.Mutex {
	m.snapshotLocksMu.Lock()
	defer m.snapshotLocksMu.Unlock()
	if m.snapshotLocks == nil {
		m.snapshotLocks = map[string]*sync.Mutex{}
	}
	mu, ok := m.snapshotLocks[authorID]
	if !ok {
		mu = &sync.Mutex{}
		m.snapshotLocks[authorID] = mu
	}
	return mu
}

// PRSnapshot holds the hidden snapshot commit OIDs recorded against a PR-mode
// candidate worktree so follow-up review and QA steps can inspect incremental
// diffs between rounds.
type PRSnapshot struct {
	Path            string
	BaseSnapshotOID string
	SnapshotOIDs    []string
}

// RecordPRSnapshot captures an unreferenced hidden snapshot commit directly
// against a PR-mode candidate worktree and appends its OID to SnapshotOIDs so
// round-2+ QA and review steps receive incremental prevOID..currOID diffs
// without creating a separate worktree or modifying HEAD/index. Repeated calls
// on an unchanged tree return the existing snapshot slice without duplicating
// commits. Returns nil when the execution is not a PR-mode git worktree.
func (m *Manager) RecordPRSnapshot(ctx context.Context, authorID string) (*PRSnapshot, error) {
	mu := m.snapshotMutex(authorID)
	mu.Lock()
	defer mu.Unlock()

	var author domexec.WorkspaceExecution
	if err := m.store.Read(ctx, func(tx *store.Tx) error {
		var err error
		author, err = tx.Execution(authorID)
		return err
	}); err != nil {
		return nil, err
	}
	if author.Path == "" || author.Kind != "git_worktree" || !author.PRMode {
		return nil, nil
	}
	treeOID, err := m.snapshotWorktreeTree(ctx, author.Path)
	if err != nil {
		return nil, fmt.Errorf("snapshot candidate for QA: %w", err)
	}
	if len(author.SnapshotOIDs) > 0 {
		lastOID := author.SnapshotOIDs[len(author.SnapshotOIDs)-1]
		if prevTreeOID, treeErr := m.git(ctx, author.Path, "rev-parse", "--verify", "--quiet", lastOID+"^{tree}"); treeErr == nil && prevTreeOID == treeOID {
			baseOID := candidateBaseRef(author)
			if len(author.SnapshotOIDs) > 1 {
				baseOID = author.SnapshotOIDs[len(author.SnapshotOIDs)-2]
			}
			return &PRSnapshot{
				Path:            author.Path,
				BaseSnapshotOID: baseOID,
				SnapshotOIDs:    slices.Clone(author.SnapshotOIDs),
			}, nil
		}
	}
	parentOID := candidateBaseRef(author)
	if len(author.SnapshotOIDs) > 0 {
		parentOID = author.SnapshotOIDs[len(author.SnapshotOIDs)-1]
	}
	currOID, err := m.commitSnapshotTree(ctx, author.Path, treeOID, parentOID)
	if err != nil {
		return nil, fmt.Errorf("snapshot candidate for QA: %w", err)
	}
	var snapshots []string
	if err := m.store.Write(ctx, func(tx *store.Tx) error {
		latest, readErr := tx.Execution(author.ID)
		if readErr != nil {
			return readErr
		}
		latest.SnapshotOIDs = append(latest.SnapshotOIDs, currOID)
		latest.UpdatedAt = m.now().UTC().Format(time.RFC3339Nano)
		snapshots = slices.Clone(latest.SnapshotOIDs)
		return tx.SaveExecution(latest)
	}); err != nil {
		return nil, err
	}
	return &PRSnapshot{
		Path:            author.Path,
		BaseSnapshotOID: parentOID,
		SnapshotOIDs:    snapshots,
	}, nil
}

// SnapshotIncrementalDiff returns a bounded unified diff between two hidden QA
// snapshot commits (prevOID..currOID) for follow-up review rounds.
func (m *Manager) SnapshotIncrementalDiff(ctx context.Context, dir, prevOID, currOID string) (string, error) {
	if dir == "" || prevOID == "" || currOID == "" || prevOID == currOID {
		return "", nil
	}
	raw, err := m.gitBinary(ctx, dir, "diff", "--no-ext-diff", "--no-color", prevOID, currOID)
	if err != nil {
		return "", err
	}
	const maxDiff = 32 << 10
	if len(raw) > maxDiff {
		return string(raw[:maxDiff]) + "\n... (incremental diff truncated at 32 KiB)\n", nil
	}
	return string(raw), nil
}

// CandidateDiffStat returns the bounded `git diff --stat` between a candidate's
// base revision and its current working tree snapshot.
func (m *Manager) CandidateDiffStat(ctx context.Context, executionID string) (string, error) {
	var candidate domexec.WorkspaceExecution
	if err := m.store.Read(ctx, func(tx *store.Tx) error {
		var err error
		candidate, err = tx.Execution(executionID)
		return err
	}); err != nil {
		return "", err
	}
	if candidate.Kind != "git_worktree" || candidate.Path == "" {
		return "", nil
	}
	baseOID := candidate.BaseRevision
	if baseOID == "" {
		baseOID = candidateBaseRef(candidate)
	}
	treeOID, err := m.snapshotWorktreeTree(ctx, candidate.Path)
	if err != nil {
		return "", err
	}
	raw, err := m.gitBinary(ctx, candidate.Path, "diff", "--stat", "--no-ext-diff", "--no-color", baseOID, treeOID)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(raw)), nil
}

// CandidateDiffNumstat returns the raw `git diff --numstat --no-renames` output
// between a candidate's baseline and its current working tree snapshot.
func (m *Manager) CandidateDiffNumstat(ctx context.Context, executionID string) (string, error) {
	var candidate domexec.WorkspaceExecution
	if err := m.store.Read(ctx, func(tx *store.Tx) error {
		var err error
		candidate, err = tx.Execution(executionID)
		return err
	}); err != nil {
		return "", err
	}
	if candidate.Kind != "git_worktree" || candidate.Path == "" {
		return "", nil
	}
	baseRef := candidateBaseRef(candidate)
	treeOID, err := m.snapshotWorktreeTree(ctx, candidate.Path)
	if err != nil {
		return "", err
	}
	raw, err := m.gitBinary(ctx, candidate.Path, "-c", "core.quotepath=false", "diff", "--numstat", "--no-renames", "--no-ext-diff", baseRef, treeOID)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(raw)), nil
}

// CommitPRCandidate lazily creates cocogem/task-<shortID> (if not yet created)
// and writes either 1 clean commit from base_branch to the final tree (first
// formal commit before push) or appends a new independent commit on top of the
// pushed branch HEAD (rework after push). Zero net changes never create a branch.
func (m *Manager) CommitPRCandidate(ctx context.Context, executionID, taskID, commitMessage string, alreadyPushed bool) (CommitPRResult, error) {
	var candidate domexec.WorkspaceExecution
	if err := m.store.Read(ctx, func(tx *store.Tx) error {
		var err error
		candidate, err = tx.Execution(executionID)
		return err
	}); err != nil {
		return CommitPRResult{}, err
	}
	if candidate.Kind != "git_worktree" || candidate.Path == "" {
		return CommitPRResult{}, errors.New("PR commit requires a git worktree execution")
	}
	baseOID := candidate.BaseRevision
	if baseOID == "" {
		baseOID = candidateBaseRef(candidate)
	}
	treeOID, err := m.snapshotWorktreeTree(ctx, candidate.Path)
	if err != nil {
		return CommitPRResult{}, fmt.Errorf("snapshot worktree tree: %w", err)
	}
	parentOID := baseOID
	isFollowUp := false
	if alreadyPushed {
		if candidate.LastCommittedOID != "" {
			parentOID = candidate.LastCommittedOID
			isFollowUp = true
		} else if candidate.BranchName != "" {
			if oid := m.resolveExistingBranchOID(ctx, candidate.CanonicalRoot, candidate.BranchName); oid != "" {
				parentOID = oid
				isFollowUp = true
			}
		}
	}
	changedRaw, err := m.gitBinary(ctx, candidate.Path, "diff", "--name-only", "--no-ext-diff", "-z", parentOID, treeOID)
	if err != nil {
		return CommitPRResult{}, fmt.Errorf("check net changes: %w", err)
	}
	changedPaths := dedupe(splitNUL(changedRaw))
	if len(changedPaths) == 0 {
		return CommitPRResult{
			HasChanges: false,
			IsFollowUp: isFollowUp,
			BranchName: candidate.BranchName,
			BaseBranch: candidate.BaseBranch,
			BaseOID:    baseOID,
			CommitOID:  candidate.LastCommittedOID,
		}, nil
	}
	fullDiffBytes, _ := m.gitBinary(ctx, candidate.Path, "diff", "--no-ext-diff", "--no-color", baseOID, treeOID)
	var hygieneHints []string
	if len(fullDiffBytes) > 0 {
		if hints := toolfs.AnalyzeDiffHygiene(string(fullDiffBytes)); len(hints) > 0 {
			hygieneHints = append(hygieneHints, toolfs.DiffHygieneSummary(hints))
		}
	}
	diffStatBytes, _ := m.gitBinary(ctx, candidate.Path, "diff", "--stat", "--no-ext-diff", "--no-color", baseOID, treeOID)
	diffStat := strings.TrimSpace(string(diffStatBytes))

	if strings.TrimSpace(commitMessage) == "" {
		commitMessage = "chore: apply task changes\n\nCocogem-Task: " + taskID
	}
	commitOID, err := m.createCommitTreeObject(ctx, candidate.Path, candidate.CanonicalRoot, treeOID, parentOID, commitMessage)
	if err != nil {
		return CommitPRResult{}, err
	}
	branchName := candidate.BranchName
	if branchName == "" {
		branchName = TaskBranchName(taskID)
	}
	if err := m.withRepoLock(candidate.CanonicalRoot, func() error {
		if _, err := m.git(ctx, candidate.CanonicalRoot, "update-ref", "refs/heads/"+branchName, commitOID); err != nil {
			return fmt.Errorf("update branch %s: %w", branchName, err)
		}
		if _, err := m.git(ctx, candidate.Path, "symbolic-ref", "HEAD", "refs/heads/"+branchName); err != nil {
			return fmt.Errorf("attach worktree HEAD to %s: %w", branchName, err)
		}
		if _, err := m.git(ctx, candidate.Path, "reset", "--mixed", "--quiet", commitOID); err != nil {
			return fmt.Errorf("align worktree index: %w", err)
		}
		return nil
	}); err != nil {
		return CommitPRResult{}, err
	}
	commitCount := 1
	if countOut, countErr := m.git(ctx, candidate.Path, "rev-list", "--count", baseOID+".."+commitOID); countErr == nil {
		if parsed, parseErr := strconv.Atoi(strings.TrimSpace(countOut)); parseErr == nil && parsed > 0 {
			commitCount = parsed
		}
	}
	shortSHA := commitOID
	if len(shortSHA) > 7 {
		shortSHA = shortSHA[:7]
	}
	if err := m.store.Write(ctx, func(tx *store.Tx) error {
		latest, err := tx.Execution(executionID)
		if err != nil {
			return err
		}
		latest.BranchName = branchName
		latest.LastCommittedOID = commitOID
		latest.UpdatedAt = m.now().UTC().Format(time.RFC3339Nano)
		return tx.SaveExecution(latest)
	}); err != nil {
		return CommitPRResult{}, err
	}
	return CommitPRResult{
		HasChanges:   true,
		IsFollowUp:   isFollowUp,
		BranchName:   branchName,
		BaseBranch:   candidate.BaseBranch,
		BaseOID:      baseOID,
		CommitOID:    commitOID,
		ShortSHA:     shortSHA,
		CommitCount:  commitCount,
		DiffStat:     diffStat,
		ChangedPaths: changedPaths,
		HygieneHints: hygieneHints,
	}, nil
}

func (m *Manager) createCommitTreeObject(ctx context.Context, workDir, repoRoot, treeOID, parentOID, message string) (string, error) {
	args := []string{"-c", "core.hooksPath=/dev/null"}
	if name, _ := runUserGit(ctx, repoRoot, "config", "--get", "user.name"); strings.TrimSpace(name) == "" {
		args = append(args, "-c", "user.name=Cocogem")
	}
	if email, _ := runUserGit(ctx, repoRoot, "config", "--get", "user.email"); strings.TrimSpace(email) == "" {
		args = append(args, "-c", "user.email=cocogem@local")
	}
	args = append(args, "commit-tree", treeOID)
	if parentOID != "" {
		args = append(args, "-p", parentOID)
	}
	args = append(args, "-F", "-")
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = workDir
	cmd.Env = userGitEnvironment()
	cmd.Stdin = strings.NewReader(message)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git commit-tree: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

// PushBranch pushes a local task branch to origin without holding repoLock
// during network I/O, then sets upstream tracking under repoLock to prevent
// .git/config.lock collisions during concurrent pushes.
func (m *Manager) PushBranch(ctx context.Context, canonicalRoot, workDir, branchName string, pushOptions []string) (PushResult, error) {
	if canonicalRoot == "" || branchName == "" {
		return PushResult{}, errors.New("push requires repository root and branch name")
	}
	dir := workDir
	if dir == "" {
		dir = canonicalRoot
	} else if _, err := os.Stat(dir); err != nil {
		dir = canonicalRoot
	}
	headOID, err := m.git(ctx, canonicalRoot, "rev-parse", "--verify", "--quiet", "refs/heads/"+branchName+"^{commit}")
	if err != nil || headOID == "" {
		return PushResult{}, fmt.Errorf("local branch %s not found: %w", branchName, err)
	}
	args := []string{"-c", "core.hooksPath=/dev/null", "push"}
	for _, opt := range pushOptions {
		if strings.TrimSpace(opt) == "" {
			continue
		}
		args = append(args, "-o", opt)
	}
	// Omit -u during the concurrent network push to prevent .git/config.lock races.
	args = append(args, "origin", "refs/heads/"+branchName+":refs/heads/"+branchName)
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = userGitEnvironment()
	output, pushErr := cmd.CombinedOutput()
	trimmed := strings.TrimSpace(string(output))
	if pushErr != nil {
		return PushResult{Output: trimmed, HeadOID: headOID}, fmt.Errorf("git push %s: %w: %s", branchName, pushErr, trimmed)
	}
	// Record upstream tracking under the per-repo metadata lock (milliseconds).
	_ = m.withRepoLock(canonicalRoot, func() error {
		_, _ = m.git(ctx, canonicalRoot, "config", "branch."+branchName+".remote", "origin")
		_, _ = m.git(ctx, canonicalRoot, "config", "branch."+branchName+".merge", "refs/heads/"+branchName)
		return nil
	})
	return PushResult{Output: trimmed, HeadOID: headOID}, nil
}

// CleanupPRWorktree safely reclaims a task's PR worktree directory and
// optionally deletes its local temporary branch (only after PR merge).
// When requireClean is true (mark_complete_only), any uncommitted change inside
// the worktree prevents deletion so unpushed/unsaved work is never lost.
func (m *Manager) CleanupPRWorktree(ctx context.Context, executionID, canonicalRoot, branchName string, requireClean, deleteLocalBranch bool) (cleanedWorktree bool, deletedBranch bool, err error) {
	var candidate domexec.WorkspaceExecution
	if executionID != "" {
		if readErr := m.store.Read(ctx, func(tx *store.Tx) error {
			var getErr error
			candidate, getErr = tx.Execution(executionID)
			return getErr
		}); readErr == nil {
			if canonicalRoot == "" {
				canonicalRoot = candidate.CanonicalRoot
			}
			if branchName == "" {
				branchName = candidate.BranchName
			}
		}
	}
	if candidate.ID != "" && candidate.Path != "" {
		if _, statErr := os.Stat(candidate.Path); statErr == nil {
			if requireClean && candidate.Kind == "git_worktree" {
				statusOut, statusErr := m.git(ctx, candidate.Path, "status", "--porcelain")
				if statusErr != nil || strings.TrimSpace(statusOut) != "" {
					return false, false, nil
				}
			}
			if _, settleErr := m.settle(ctx, candidate, "delivered", true); settleErr != nil {
				return false, false, settleErr
			}
			cleanedWorktree = true
		} else if candidate.Status == "active" || candidate.Status == "completed" || candidate.Status == "uncertain" {
			if _, settleErr := m.settle(ctx, candidate, "delivered", false); settleErr != nil {
				return false, false, settleErr
			}
			cleanedWorktree = true
		}
	}
	if deleteLocalBranch && canonicalRoot != "" && branchName != "" {
		if delErr := m.withRepoLock(canonicalRoot, func() error {
			if _, verifyErr := m.git(ctx, canonicalRoot, "rev-parse", "--verify", "--quiet", "refs/heads/"+branchName); verifyErr != nil {
				// Branch is already absent.
				return nil
			}
			_, branchErr := m.git(ctx, canonicalRoot, "branch", "-D", branchName)
			return branchErr
		}); delErr != nil {
			return cleanedWorktree, false, delErr
		}
		deletedBranch = true
	}
	return cleanedWorktree, deletedBranch, nil
}
