// Package execution owns candidate worktrees and durable scope leases. It never
// runs project commands and never claims that a directory lease is an OS sandbox.
package worktree

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/security/pathscope"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	toolexec "github.com/AcSunday/cocogem/internal/tool/exec"
	toolfs "github.com/AcSunday/cocogem/internal/tool/fs"

	// gitEnvironment keeps every worktree command hermetic: no system or global
	// user config (e.g. diff.noprefix), no credential prompt, and no hooks can run.
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
)

const leaseTTL = 2 * time.Minute

func gitEnvironment() []string {
	return []string{
		"PATH=" + os.Getenv("PATH"),
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_TERMINAL_PROMPT=0",
	}
}

// Manager serializes lease ownership in SQLite, never with a process-local map.
// repoLocks only serializes millisecond-level shared .git metadata mutations
// per canonical repository root (never development, tests, builds, or push).
type Manager struct {
	store             *store.Store
	base              string
	owner             string
	now               func() time.Time
	digestTree        func(string) (string, error)
	heartbeatInterval time.Duration

	repoLocksMu     sync.Mutex
	repoLocks       map[string]*sync.Mutex
	snapshotLocksMu sync.Mutex
	snapshotLocks   map[string]*sync.Mutex
	fetchMu         sync.Mutex
	lastFetch       map[string]time.Time
	fetchWindow     time.Duration
}

func New(db *store.Store, base, owner string) *Manager {
	if owner == "" {
		owner = domid.NewID()
	}
	return &Manager{
		store: db,
		// All derived worktrees live under one private directory so a user's
		// project and its parent are never polluted.
		base: filepath.Join(base, "worktrees"), owner: owner, now: time.Now,
		digestTree: toolfs.WorkspaceDigest, heartbeatInterval: leaseTTL / 3,
		repoLocks: map[string]*sync.Mutex{}, snapshotLocks: map[string]*sync.Mutex{},
		lastFetch: map[string]time.Time{}, fetchWindow: defaultFetchWindow,
	}
}

// Base is the private directory holding every derived execution directory.
func (m *Manager) Base() string { return m.base }

// IODirectory returns the per-scope file exchange area
// ($COCOGEM_DATA_DIR/io/<thread|task>/{inputs,outputs}).
func (m *Manager) IODirectory(scopeID string) (string, error) {
	return m.IO("io", scopeID)
}

func (m *Manager) IO(kind, id string) (string, error) {
	if id == "" || !filepath.IsLocal(id) || filepath.Base(id) != id {
		return "", errors.New("invalid scope identity")
	}
	dir := filepath.Join(filepath.Dir(m.base), kind, id)
	for _, child := range []string{"inputs", "outputs"} {
		if err := os.MkdirAll(filepath.Join(dir, child), 0700); err != nil {
			return "", err
		}
	}
	resolved, err := canonical(dir)
	if err != nil {
		return "", err
	}
	return resolved, nil
}

func canonical(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	return filepath.Abs(resolved)
}

func (m *Manager) git(ctx context.Context, dir string, args ...string) (string, error) {
	full := append([]string{"-c", "core.hooksPath=/dev/null", "-c", "protocol.file.allow=always"}, args...)
	cmd := exec.CommandContext(ctx, "git", full...)
	cmd.Dir = dir
	cmd.Env = gitEnvironment()
	output, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(output)))
	}
	return strings.TrimSpace(string(output)), nil
}

// isGitWorktree reports whether root is a git repository with a usable commit.
// A freshly initialized repository without any commit has an unborn HEAD and
// falls back to a bounded file copy.
func isGitWorktree(ctx context.Context, root string) bool {
	if _, err := os.Lstat(filepath.Join(root, ".git")); err != nil {
		return false
	}
	cmd := exec.CommandContext(ctx, "git", "-c", "core.hooksPath=/dev/null", "rev-parse", "--verify", "--quiet", "HEAD")
	cmd.Dir = root
	cmd.Env = gitEnvironment()
	return cmd.Run() == nil
}

// Prepare returns the live candidate for this scope and root, or derives a new
// one. A scope keeps one unapplied candidate across turns; applying or
// discarding it settles the record so the next write derives a fresh worktree.
func (m *Manager) Prepare(ctx context.Context, run domexec.Run) (domexec.WorkspaceExecution, error) {
	if run.Workspace.Root == "" {
		return domexec.WorkspaceExecution{}, errors.New("execution requires a bound source root")
	}
	scope := run.TaskID
	if scope == "" {
		scope = run.ThreadID
	}
	if scope == "" {
		return domexec.WorkspaceExecution{}, errors.New("execution requires a task or conversation")
	}
	source := run.Workspace.Root
	if run.ChangeTarget != nil {
		if err := ValidateChangeTarget(ctx, source, run.ChangeTarget); err != nil {
			return domexec.WorkspaceExecution{}, err
		}
		source = run.ChangeTarget.Root
		run.Workspace = run.Workspace.ForChange(run.ChangeTarget)
	}
	root, err := canonical(source)
	if err != nil {
		return domexec.WorkspaceExecution{}, err
	}
	if err := os.MkdirAll(m.base, 0700); err != nil {
		return domexec.WorkspaceExecution{}, err
	}
	base, err := canonical(m.base)
	if err != nil {
		return domexec.WorkspaceExecution{}, err
	}
	if info, err := os.Lstat(base); err != nil || !info.IsDir() {
		return domexec.WorkspaceExecution{}, errors.New("execution base is not a private directory")
	}
	now := m.now().UTC()
	var candidate domexec.WorkspaceExecution
	var existingPR *domtask.TaskPRState
	var closedBranch string
	err = m.store.Write(ctx, func(tx *store.Tx) error {
		continuityScope := tx.ResolveContinuityScope(run.ThreadID, run.TaskID)
		if continuityScope == "" {
			continuityScope = scope
		}
		candidate = domexec.WorkspaceExecution{
			ID: domid.NewID(), WorkspaceID: run.WorkspaceID, ThreadID: run.ThreadID, TaskID: run.TaskID,
			ContinuityScopeID: continuityScope,
			CanonicalRoot:     root, Path: filepath.Join(base, continuityScope+"-"+run.ID),
			OwnerMemberID: run.CoordinatorID, LeaseOwner: m.owner, LeaseEpoch: 1,
			LeaseExpiresAt: now.Add(leaseTTL).Format(time.RFC3339Nano), Status: "active",
			Observation: "candidate_tree_only; external_effects=unknown",
			CreatedAt:   now.Format(time.RFC3339Nano), UpdatedAt: now.Format(time.RFC3339Nano),
		}
		if run.TaskID != "" {
			if task, taskErr := tx.Task(run.TaskID); taskErr == nil && task.PR != nil && task.PR.BranchName != "" {
				if task.PR.Status == domtask.PRStatusMerged || task.PR.Status == domtask.PRStatusClosed {
					closedBranch = task.PR.BranchName
				} else {
					if task.PR.RepoURL != "" && task.PR.RepoURL != run.Workspace.RepoURL || task.PR.HeadCommitSHA == "" {
						return errCandidateOwnership
					}
					existingPR = task.PR
				}
			}
		}
		existing, err := tx.Executions(run.WorkspaceID)
		if err != nil {
			return err
		}
		for _, item := range existing {
			// A completed candidate is still unapplied work: the next turn keeps
			// evolving it. Only applied/discarded/delivered records end continuity.
			if (item.Status != "active" && item.Status != "completed") || item.CanonicalRoot != root || !sameScope(item, continuityScope) {
				continue
			}
			if run.ChangeTarget != nil && (item.PRMode != run.Workspace.PRModeConfigured() || run.ChangeTarget.Git != (item.Kind == "git_worktree")) {
				return fmt.Errorf("%w: earlier candidate has a different delivery destination", domid.ErrConflict)
			}
			if closedBranch != "" && item.BranchName == closedBranch {
				return fmt.Errorf("%w: an earlier closed PR has retained local work", domid.ErrConflict)
			}
			if existingPR != nil && (existingPR.BranchName != item.BranchName || existingPR.HeadCommitSHA != item.LastCommittedOID) {
				return errCandidateOwnership
			}
			if item.Status == "completed" {
				candidate = item
				candidate.Status = "active"
				// The lease owner is regenerated on every server start, so a
				// finished candidate is taken over by the current manager.
				candidate.LeaseOwner = m.owner
				candidate.LeaseEpoch = item.LeaseEpoch + 1
				candidate.LeaseExpiresAt = now.Add(leaseTTL).Format(time.RFC3339Nano)
				candidate.UpdatedAt = now.Format(time.RFC3339Nano)
				return tx.TakeOverCompletedExecution(candidate, item.LeaseEpoch)
			}
			expires, parseErr := time.Parse(time.RFC3339Nano, item.LeaseExpiresAt)
			if item.LeaseOwner != m.owner || parseErr != nil || !expires.After(now) {
				return fmt.Errorf("%w: prior execution owner has not been verified stopped; quarantine is required", domid.ErrConflict)
			}
			candidate = item
			candidate.LeaseEpoch = item.LeaseEpoch + 1
			candidate.LeaseExpiresAt = now.Add(leaseTTL).Format(time.RFC3339Nano)
			candidate.UpdatedAt = now.Format(time.RFC3339Nano)
			return tx.SaveExecutionEpoch(candidate, item.LeaseEpoch)
		}
		return tx.AcquireExecution(candidate)
	})
	if err != nil {
		return candidate, err
	}
	if candidate.TreeDigest != "" {
		if err := m.ValidateCandidate(ctx, candidate); err != nil {
			candidate.Status = "quarantined"
			_ = m.store.Write(context.WithoutCancel(ctx), func(tx *store.Tx) error { return tx.SaveExecutionEpoch(candidate, candidate.LeaseEpoch) })
			return candidate, err
		}
		if candidate.Kind == "git_worktree" {
			m.cloneIgnoredDeps(ctx, root, candidate.Path)
		}
		return candidate, nil
	}
	if err := m.materialize(ctx, root, run, existingPR, &candidate); err != nil {
		_ = m.store.Write(context.WithoutCancel(ctx), func(tx *store.Tx) error {
			candidate.Status = "failed"
			candidate.UpdatedAt = m.now().UTC().Format(time.RFC3339Nano)
			return tx.SaveExecutionEpoch(candidate, candidate.LeaseEpoch)
		})
		return candidate, err
	}
	return candidate, nil
}

// sameScope reports whether one execution record belongs to the given
// immutable continuity scope.
func sameScope(item domexec.WorkspaceExecution, continuityScope string) bool {
	if item.ContinuityScopeID != "" {
		return item.ContinuityScopeID == continuityScope
	}
	if item.TaskID != "" {
		return item.TaskID == continuityScope
	}
	return item.ThreadID == continuityScope
}

// materialize derives the candidate directory from the current source tree.
func (m *Manager) materialize(ctx context.Context, root string, run domexec.Run, existingPR *domtask.TaskPRState, candidate *domexec.WorkspaceExecution) error {
	if _, err := os.Stat(candidate.Path); !os.IsNotExist(err) {
		return errors.New("candidate path already exists")
	}
	isGit := isGitWorktree(ctx, root)
	if run.ChangeTarget != nil && isGit != run.ChangeTarget.Git {
		return errChangeRepo
	}
	if isGit {
		if err := m.materializeWorktree(ctx, root, run.Workspace, existingPR, candidate); err != nil {
			return err
		}
	} else if err := m.materializeCopy(ctx, root, candidate); err != nil {
		return err
	}
	resolved, err := canonical(candidate.Path)
	if err != nil {
		_ = m.removeDirectory(context.WithoutCancel(ctx), *candidate)
		return err
	}
	candidate.Path = resolved
	digest, err := m.digestTree(candidate.Path)
	if errors.Is(err, toolfs.ErrDigestTooLarge) && candidate.Kind == "git_worktree" {
		if candidate.BaseTreeDigest != "" {
			digest, err = candidate.BaseTreeDigest, nil
		} else if treeOID, treeErr := m.snapshotWorktreeTree(ctx, candidate.Path); treeErr == nil {
			digest, err = "git-tree:"+treeOID, nil
		}
	}
	if err != nil {
		_ = m.removeDirectory(context.WithoutCancel(ctx), *candidate)
		return err
	}
	candidate.TreeDigest = digest
	candidate.UpdatedAt = m.now().UTC().Format(time.RFC3339Nano)
	return m.store.Write(ctx, func(tx *store.Tx) error { return tx.SaveExecutionEpoch(*candidate, candidate.LeaseEpoch) })
}

// materializeWorktree uses `git worktree add --detach`, which shares the source
// object pool and is therefore milliseconds even for a large repository.
//
// In local mode (no remote repo_url configured), it synchronizes the user's
// uncommitted tracked and untracked changes so the candidate sees the live tree.
// In PR mode (remote repo_url configured), it fetches origin (throttled per repo),
// derives cleanly from origin/<base_branch>
// without syncing local dirty files, and stays detached until net changes commit.
func (m *Manager) materializeWorktree(ctx context.Context, root string, ws domws.Workspace, existingPR *domtask.TaskPRState, candidate *domexec.WorkspaceExecution) error {
	candidate.Kind = "git_worktree"
	if err := os.MkdirAll(filepath.Dir(candidate.Path), 0700); err != nil {
		return err
	}
	prMode := ws.PRModeConfigured()
	if prMode {
		candidate.PRMode = true
		// Best-effort throttled fetch: offline or unreachable remotes degrade
		// to a known remote-tracking ref. Local HEAD is never a remote base.
		_, _ = m.fetchOriginThrottled(ctx, root)
		baseBranch := m.resolveBaseBranch(ctx, root, ws.BaseBranch)
		baseOID, err := m.remoteBase(ctx, root, baseBranch)
		if err != nil {
			return fmt.Errorf("read clean base commit: %w", err)
		}
		checkoutOID := baseOID
		if existingPR != nil {
			if existingPR.BaseBranch != "" && existingPR.BaseBranch != baseBranch {
				return errCandidateOwnership
			}
			if branchOID := m.resolveExistingBranchOID(ctx, root, existingPR.BranchName); branchOID == existingPR.HeadCommitSHA && fullGitOID.MatchString(branchOID) {
				checkoutOID = branchOID
				candidate.BranchName = existingPR.BranchName
				candidate.LastCommittedOID = branchOID
				if mb, mbErr := m.git(ctx, root, "merge-base", baseOID, branchOID); mbErr == nil && mb != "" {
					baseOID = mb
				} else {
					return errCandidateOwnership
				}
			} else {
				return errCandidateOwnership
			}
		}
		candidate.BaseBranch = baseBranch
		candidate.BaseRevision = baseOID
		candidate.BaseSnapshotOID = checkoutOID
		if err := m.withRepoLock(root, func() error {
			_, addErr := m.git(ctx, root, "worktree", "add", "--detach", "--quiet", "--", candidate.Path, checkoutOID)
			return addErr
		}); err != nil {
			return fmt.Errorf("derive PR candidate worktree: %w", err)
		}
		digest, err := m.digestTree(candidate.Path)
		if errors.Is(err, toolfs.ErrDigestTooLarge) {
			if treeOID, treeErr := m.snapshotWorktreeTree(ctx, candidate.Path); treeErr == nil {
				digest, err = "git-tree:"+treeOID, nil
			}
		}
		if err != nil {
			_ = m.withRepoLock(root, func() error {
				_, _ = m.git(ctx, root, "worktree", "remove", "--force", "--", candidate.Path)
				return nil
			})
			return err
		}
		candidate.BaseTreeDigest = digest
		m.cloneIgnoredDeps(ctx, root, candidate.Path)
		return nil
	}
	base, err := m.git(ctx, root, "rev-parse", "HEAD")
	if err != nil {
		return fmt.Errorf("read base commit: %w", err)
	}
	candidate.BaseRevision = base
	if err := m.withRepoLock(root, func() error {
		_, addErr := m.git(ctx, root, "worktree", "add", "--detach", "--quiet", "--", candidate.Path, base)
		return addErr
	}); err != nil {
		return fmt.Errorf("derive candidate worktree: %w", err)
	}
	if err := m.syncDirtyWorkspace(ctx, root, candidate.Path); err != nil {
		// A failed synchronization must not leave a half-populated candidate.
		_ = m.withRepoLock(root, func() error {
			_, _ = m.git(ctx, root, "worktree", "remove", "--force", "--", candidate.Path)
			return nil
		})
		return err
	}
	snapshotOID, err := m.snapshotWorktreeCommit(ctx, candidate.Path, base)
	if err != nil {
		_ = m.withRepoLock(root, func() error {
			_, _ = m.git(ctx, root, "worktree", "remove", "--force", "--", candidate.Path)
			return nil
		})
		return fmt.Errorf("snapshot candidate baseline: %w", err)
	}
	candidate.BaseSnapshotOID = snapshotOID
	digest, err := m.digestTree(candidate.Path)
	if errors.Is(err, toolfs.ErrDigestTooLarge) {
		if treeOID, treeErr := m.snapshotWorktreeTree(ctx, candidate.Path); treeErr == nil {
			digest, err = "git-tree:"+treeOID, nil
		}
	}
	if err != nil {
		_ = m.withRepoLock(root, func() error {
			_, _ = m.git(ctx, root, "worktree", "remove", "--force", "--", candidate.Path)
			return nil
		})
		return err
	}
	candidate.BaseTreeDigest = digest
	// Best-effort private dependency copies after the baseline snapshot.
	m.cloneIgnoredDeps(ctx, root, candidate.Path)
	return nil
}

func (m *Manager) cloneIgnoredDeps(ctx context.Context, srcRoot, dstRoot string) {
	if srcRoot == "" || dstRoot == "" {
		return
	}
	files, err := m.gitBinary(ctx, dstRoot, "ls-files", "-z")
	if err != nil {
		return
	}
	for _, rel := range toolexec.LocalDependencyDirs(splitNUL(files)) {
		if !filepath.IsLocal(rel) || pathscope.SensitivePath(rel) {
			continue
		}
		src, dst := filepath.Join(srcRoot, rel), filepath.Join(dstRoot, rel)
		if _, err := os.Lstat(dst); !os.IsNotExist(err) {
			continue
		}
		if real, err := canonical(src); err != nil || real != src {
			continue
		}
		if real, err := canonical(filepath.Dir(dst)); err != nil || real != filepath.Dir(dst) {
			continue
		}
		if _, err := m.git(ctx, dstRoot, "check-ignore", "--quiet", "--", rel+"/"); err != nil {
			continue
		}
		if !copyableDependency(ctx, src) {
			continue
		}
		stage := dst + ".cocogem-clone-tmp"
		_ = os.RemoveAll(stage)
		var cmd *exec.Cmd
		if runtime.GOOS == "darwin" {
			cmd = exec.CommandContext(ctx, "/bin/cp", "-cR", src, stage)
			if err := cmd.Run(); err != nil {
				_ = os.RemoveAll(stage)
				cmd = exec.CommandContext(ctx, "/bin/cp", "-pR", src, stage)
				if err := cmd.Run(); err != nil {
					_ = os.RemoveAll(stage)
					continue
				}
			}
		} else {
			cmd = exec.CommandContext(ctx, "cp", "-a", "--reflink=auto", src, stage)
			if err := cmd.Run(); err != nil {
				_ = os.RemoveAll(stage)
				continue
			}
		}
		if err := os.Rename(stage, dst); err != nil {
			_ = os.RemoveAll(stage)
		}
	}
}

// Never import a nested repository, a protected path or a link to an
// external location from the user's original checkout.
func copyableDependency(ctx context.Context, root string) bool {
	if info, err := os.Lstat(root); err != nil || !info.IsDir() {
		return false
	}
	return filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if pathscope.SensitiveComponent(d.Name()) {
			return errCandidateOwnership
		}
		if d.Type()&os.ModeSymlink != 0 {
			target, err := os.Readlink(path)
			if err != nil || filepath.IsAbs(target) || !pathscope.ScopeContains(root, filepath.Join(filepath.Dir(path), target)) {
				return errCandidateOwnership
			}
		} else if !d.IsDir() && !d.Type().IsRegular() {
			return errCandidateOwnership
		}
		return nil
	}) == nil
}

// snapshotWorktreeTree captures the exact current working tree (tracked +
// non-ignored untracked files) as a deterministic git tree OID using a
// temporary GIT_INDEX_FILE, without mutating HEAD or the worktree's own index.
func (m *Manager) snapshotWorktreeTree(ctx context.Context, dir string) (string, error) {
	tmpDir, err := os.MkdirTemp("", "cocogem-git-index-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmpDir)
	indexPath := filepath.Join(tmpDir, "index")
	runWithIndex := func(args ...string) (string, error) {
		full := append([]string{"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", "core.untrackedCache=false", "-c", "user.name=Cocogem", "-c", "user.email=cocogem@local.invalid"}, args...)
		cmd := exec.CommandContext(ctx, "git", full...)
		cmd.Dir = dir
		cmd.Env = append(gitEnvironment(), "GIT_INDEX_FILE="+indexPath)
		out, err := cmd.CombinedOutput()
		if err != nil {
			return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
		}
		return strings.TrimSpace(string(out)), nil
	}
	// An empty index lets .gitignore hide edits to files already in HEAD.
	if _, err := runWithIndex("--no-replace-objects", "read-tree", "HEAD"); err != nil {
		return "", err
	}
	if _, err := runWithIndex("add", "-A"); err != nil {
		return "", err
	}
	return runWithIndex("write-tree")
}

// snapshotWorktreeCommit captures the exact current working tree (tracked +
// non-ignored untracked files) as an unreferenced git commit using a temporary
// GIT_INDEX_FILE, without mutating HEAD or the worktree's own index.
func (m *Manager) snapshotWorktreeCommit(ctx context.Context, dir, parentOID string) (string, error) {
	treeOID, err := m.snapshotWorktreeTree(ctx, dir)
	if err != nil {
		return "", err
	}
	return m.commitSnapshotTree(ctx, dir, treeOID, parentOID)
}

func (m *Manager) commitSnapshotTree(ctx context.Context, dir, treeOID, parentOID string) (string, error) {
	commitArgs := []string{"-c", "user.name=Cocogem", "-c", "user.email=cocogem@local.invalid", "commit-tree", treeOID, "-m", "cocogem candidate snapshot"}
	if parentOID != "" {
		commitArgs = []string{"-c", "user.name=Cocogem", "-c", "user.email=cocogem@local.invalid", "commit-tree", treeOID, "-p", parentOID, "-m", "cocogem candidate snapshot"}
	}
	return m.git(ctx, dir, commitArgs...)
}

// syncDirtyWorkspace replays the user's uncommitted tracked changes and copies
// their non-ignored, non-sensitive untracked files into the candidate.
func (m *Manager) syncDirtyWorkspace(ctx context.Context, root, target string) error {
	diff, err := m.gitBinary(ctx, root, "diff", "--binary", "--no-color", "--no-ext-diff", "HEAD")
	if err != nil {
		return fmt.Errorf("read uncommitted changes: %w", err)
	}
	if len(diff) > 0 {
		cmd := exec.CommandContext(ctx, "git", "-c", "core.hooksPath=/dev/null", "apply", "--whitespace=nowarn", "--binary", "-")
		cmd.Dir = target
		cmd.Env = gitEnvironment()
		cmd.Stdin = strings.NewReader(string(diff))
		if output, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("apply uncommitted changes: %w: %s", err, strings.TrimSpace(string(output)))
		}
	}
	untracked, err := m.gitBinary(ctx, root, "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return fmt.Errorf("list untracked files: %w", err)
	}
	files, size := 0, int64(0)
	for _, name := range strings.Split(string(untracked), "\x00") {
		if name == "" {
			continue
		}
		if !filepath.IsLocal(name) || pathscope.DeniedPath(name) {
			continue
		}
		info, err := os.Lstat(filepath.Join(root, name))
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		files++
		size += info.Size()
		if files > 20000 || size > 512<<20 || info.Size() > 32<<20 {
			return fmt.Errorf("%w: untracked source files exceed isolated copy limits", ErrSourceTooLarge)
		}
		if err := copyRegularFile(filepath.Join(root, name), filepath.Join(target, name), info); err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) gitBinary(ctx context.Context, dir string, args ...string) ([]byte, error) {
	full := append([]string{"-c", "core.hooksPath=/dev/null"}, args...)
	cmd := exec.CommandContext(ctx, "git", full...)
	cmd.Dir = dir
	cmd.Env = gitEnvironment()
	return cmd.Output()
}

// materializeCopy is the bounded fallback for a non-git directory or an unborn
// HEAD repository; it snapshots regular files only.
func (m *Manager) materializeCopy(ctx context.Context, root string, candidate *domexec.WorkspaceExecution) error {
	candidate.Kind = "file_copy"
	before, err := m.digestTree(root)
	if err != nil {
		return fmt.Errorf("digest source before copy: %w", err)
	}
	if err := copyTree(ctx, root, candidate.Path); err != nil {
		_ = os.RemoveAll(candidate.Path)
		return err
	}
	after, err := m.digestTree(root)
	if err != nil {
		_ = os.RemoveAll(candidate.Path)
		return fmt.Errorf("digest source after copy: %w", err)
	}
	if before != after {
		_ = os.RemoveAll(candidate.Path)
		return errors.New("source tree changed during isolated copy")
	}
	candidate.BaseTreeDigest = before
	candidate.BaseFiles, err = digestFiles(candidate.Path)
	if err != nil {
		_ = os.RemoveAll(candidate.Path)
		return err
	}
	return nil
}

// Renew advances the lease epoch so late owners cannot renew or write back.
func (m *Manager) Renew(ctx context.Context, id string, expectedEpoch int) (domexec.WorkspaceExecution, error) {
	var renewed domexec.WorkspaceExecution
	err := m.store.Write(ctx, func(tx *store.Tx) error {
		candidate, err := tx.Execution(id)
		if err != nil {
			return err
		}
		if candidate.Status != "active" || candidate.LeaseOwner != m.owner || candidate.LeaseEpoch != expectedEpoch {
			return domid.ErrConflict
		}
		now := m.now().UTC()
		expires, err := time.Parse(time.RFC3339Nano, candidate.LeaseExpiresAt)
		if err != nil || !expires.After(now) {
			return fmt.Errorf("%w: expired execution lease requires quarantine", domid.ErrConflict)
		}
		candidate.LeaseEpoch++
		candidate.LeaseExpiresAt = now.Add(leaseTTL).Format(time.RFC3339Nano)
		candidate.UpdatedAt = now.Format(time.RFC3339Nano)
		if err := tx.SaveExecutionEpoch(candidate, expectedEpoch); err != nil {
			return err
		}
		renewed = candidate
		return nil
	})
	return renewed, err
}

// Heartbeat renews one observed epoch until the returned stop function is called.
func (m *Manager) Heartbeat(ctx context.Context, id string, report func(error)) (func(), error) {
	var epoch int
	if err := m.store.Read(ctx, func(tx *store.Tx) error {
		candidate, err := tx.Execution(id)
		if err != nil {
			return err
		}
		if candidate.Status != "active" || candidate.LeaseOwner != m.owner {
			return domid.ErrConflict
		}
		epoch = candidate.LeaseEpoch
		return nil
	}); err != nil {
		return nil, err
	}
	heartbeatCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	interval := m.heartbeatInterval
	if interval <= 0 {
		interval = leaseTTL / 3
	}
	go func() {
		defer close(done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-heartbeatCtx.Done():
				return
			case <-ticker.C:
				renewed, err := m.Renew(heartbeatCtx, id, epoch)
				if err != nil {
					if heartbeatCtx.Err() == nil {
						if report != nil {
							report(err)
						}
						if errors.Is(err, domid.ErrConflict) {
							return
						}
					}
					continue
				}
				epoch = renewed.LeaseEpoch
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			cancel()
			<-done
		})
	}, nil
}

// Finish records before/after candidate tree evidence and releases the lease.
// The candidate directory is kept so the next turn continues the same work.
func (m *Manager) Finish(ctx context.Context, id string) error {
	if id == "" {
		return nil
	}
	var candidate domexec.WorkspaceExecution
	if err := m.store.Read(ctx, func(tx *store.Tx) error {
		current, err := tx.Execution(id)
		if err != nil {
			return err
		}
		if current.Status != "active" {
			return nil
		}
		if current.LeaseOwner != m.owner {
			return domid.ErrConflict
		}
		candidate = current
		return nil
	}); err != nil {
		return err
	}
	if candidate.ID == "" {
		return nil
	}
	if candidate.Kind == "git_worktree" {
		if err := m.ValidateCandidate(ctx, candidate); err != nil {
			candidate.Status = "uncertain"
			candidate.UpdatedAt = m.now().UTC().Format(time.RFC3339Nano)
			saveErr := m.store.Write(context.WithoutCancel(ctx), func(tx *store.Tx) error {
				return tx.SaveExecutionEpoch(candidate, candidate.LeaseEpoch)
			})
			return errors.Join(fmt.Errorf("validate candidate worktree: %w", err), saveErr)
		}
	}
	after, digestErr := m.digestTree(candidate.Path)
	if errors.Is(digestErr, toolfs.ErrDigestTooLarge) && candidate.Kind == "git_worktree" {
		if treeOID, treeErr := m.snapshotWorktreeTree(ctx, candidate.Path); treeErr == nil {
			after, digestErr = "git-tree:"+treeOID, nil
		}
	}
	if digestErr != nil {
		candidate.Status = "uncertain"
		candidate.UpdatedAt = m.now().UTC().Format(time.RFC3339Nano)
		saveErr := m.store.Write(context.WithoutCancel(ctx), func(tx *store.Tx) error {
			return tx.SaveExecutionEpoch(candidate, candidate.LeaseEpoch)
		})
		return errors.Join(fmt.Errorf("digest candidate tree: %w", digestErr), saveErr)
	}
	before := candidate.TreeDigest
	candidate.TreeDigest = after
	candidate.Status = "completed"
	candidate.UpdatedAt = m.now().UTC().Format(time.RFC3339Nano)
	if candidate.TaskID != "" {
		return m.store.Write(ctx, func(tx *store.Tx) error {
			if err := tx.SaveExecutionEpoch(candidate, candidate.LeaseEpoch); err != nil {
				return err
			}
			effect := domtask.EffectRecord{ID: domid.NewID(), TaskID: candidate.TaskID, IdempotencyKey: "execution:" + candidate.ID,
				RequestDigest: digest(before), Status: "applied", BeforeDigest: before, AfterDigest: after,
				Observation: "candidate tree reconciled; integration and external side effects are not observed", CreatedAt: candidate.CreatedAt, UpdatedAt: candidate.UpdatedAt}
			if previous, err := tx.EffectByKey(candidate.TaskID, effect.IdempotencyKey); err == nil {
				// The record covers the candidate's whole change from its baseline.
				// A later turn extends it only when it starts exactly where the
				// previous one ended; any other start means the tree changed outside
				// a run, which stays a conflict.
				if previous.AfterDigest == before {
					previous.AfterDigest = after
					previous.Status = "applied"
					previous.UpdatedAt = candidate.UpdatedAt
					return tx.SaveEffect(previous)
				}
				if previous.RequestDigest != effect.RequestDigest {
					return domid.ErrConflict
				}
				return nil
			} else if !errors.Is(err, store.ErrNotFound) {
				return err
			}
			return tx.SaveEffect(effect)
		})
	}
	return m.store.Write(ctx, func(tx *store.Tx) error { return tx.SaveExecutionEpoch(candidate, candidate.LeaseEpoch) })
}

// ErrSourceTooLarge reports that a non-git source directory (or untracked set)
// exceeds the bounded file-copy limits for candidate isolation.
var ErrSourceTooLarge = errors.New("source exceeds isolated copy limits")

// ErrApplyConflict reports that the bound project changed after the candidate
// was derived, so writing it back would overwrite an external edit.
var ErrApplyConflict = errors.New("execution: the project changed after this candidate was derived")

// ApplyResult carries the settled execution record together with the workspace-
// relative file paths written or removed during Apply.
type ApplyResult struct {
	Execution    domexec.WorkspaceExecution
	AppliedPaths []string
}

// Apply writes the candidate back to the bound project. It refuses to overwrite
// a file the user changed since the candidate was derived, then removes the
// worktree so the next write derives a clean candidate from the live tree.
func (m *Manager) Apply(ctx context.Context, id string) (domexec.WorkspaceExecution, error) {
	result, err := m.ApplyWithDetails(ctx, id)
	return result.Execution, err
}

// ApplyWithDetails performs Apply and also returns the exact workspace-relative
// paths applied to the bound project directory.
func (m *Manager) ApplyWithDetails(ctx context.Context, id string) (ApplyResult, error) {
	var candidate domexec.WorkspaceExecution
	var running bool
	if err := m.store.Read(ctx, func(tx *store.Tx) error {
		var err error
		candidate, err = tx.Execution(id)
		if err != nil {
			return err
		}
		running, err = candidateInUse(tx, candidate.ID)
		return err
	}); err != nil {
		return ApplyResult{Execution: candidate}, err
	}
	if running {
		return ApplyResult{Execution: candidate}, fmt.Errorf("%w: candidate is locked while a run is active", domid.ErrConflict)
	}
	if candidate.Status != "completed" && candidate.Status != "active" && candidate.Status != "uncertain" {
		return ApplyResult{Execution: candidate}, fmt.Errorf("%w: candidate is not applicable", domid.ErrConflict)
	}
	if candidate.PRMode {
		return ApplyResult{Execution: candidate}, fmt.Errorf("%w: a remote candidate must be delivered through its PR", domid.ErrConflict)
	}
	if err := m.validateLocalTarget(ctx, candidate); err != nil {
		return ApplyResult{Execution: candidate}, err
	}
	if candidate.Kind == "git_worktree" {
		return m.applyWorktree(ctx, candidate, false)
	}
	return m.applyCopy(ctx, candidate, false)
}

// candidateBaseRef returns the authoritative baseline commit for diffing and
// conflict checks, preferring BaseSnapshotOID over BaseRevision and HEAD.
func candidateBaseRef(candidate domexec.WorkspaceExecution) string {
	if candidate.BaseSnapshotOID != "" {
		return candidate.BaseSnapshotOID
	}
	if candidate.BaseRevision != "" {
		return candidate.BaseRevision
	}
	return "HEAD"
}

// worktreeChangedPaths returns all workspace-relative paths modified, added, or
// deleted between the candidate's baseline snapshot and its current working tree
// (surviving any git commits made inside the candidate worktree).
func (m *Manager) worktreeChangedPaths(ctx context.Context, candidate domexec.WorkspaceExecution) ([]string, error) {
	baseRef := candidateBaseRef(candidate)
	currentOID, err := m.snapshotWorktreeCommit(ctx, candidate.Path, baseRef)
	if err != nil {
		return nil, fmt.Errorf("snapshot candidate tree: %w", err)
	}
	changed, err := m.gitBinary(ctx, candidate.Path, "diff", "--no-renames", "--name-only", "--no-ext-diff", "-z", baseRef, currentOID)
	if err != nil {
		return nil, fmt.Errorf("list candidate changes: %w", err)
	}
	return dedupe(splitNUL(changed)), nil
}

// CandidateDiff returns a bounded unified diff of the candidate against its
// derived baseline so users can review changes before clicking Apply.
func (m *Manager) CandidateDiff(ctx context.Context, id string) (string, error) {
	var candidate domexec.WorkspaceExecution
	if err := m.store.Read(ctx, func(tx *store.Tx) error {
		var err error
		candidate, err = tx.Execution(id)
		return err
	}); err != nil {
		return "", err
	}
	if candidate.Path == "" {
		return "", nil
	}
	if candidate.Kind == "git_worktree" {
		if err := m.ValidateCandidate(ctx, candidate); err != nil {
			return "", fmt.Errorf("validate candidate diff: %w", err)
		}
		baseRef := candidateBaseRef(candidate)
		currentOID, err := m.snapshotWorktreeCommit(ctx, candidate.Path, baseRef)
		if err != nil {
			return "", fmt.Errorf("snapshot candidate diff: %w", err)
		}
		raw, err := m.gitBinary(ctx, candidate.Path, "diff", "--no-ext-diff", "--no-color", baseRef, currentOID)
		if err != nil {
			return "", fmt.Errorf("read candidate diff: %w", err)
		}
		const maxDiff = 256 << 10
		if len(raw) > maxDiff {
			return string(raw[:maxDiff]) + "\n... (diff truncated at 256 KiB)\n", nil
		}
		return string(raw), nil
	}
	changed, err := m.copyChangedPaths(candidate)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	for _, name := range changed {
		out.WriteString("diff --git a/" + name + " b/" + name + "\n")
		candPath := filepath.Join(candidate.Path, name)
		if _, err := os.Lstat(candPath); os.IsNotExist(err) {
			out.WriteString("deleted file: " + name + "\n")
		} else if _, existed := candidate.BaseFiles[name]; !existed {
			out.WriteString("new file: " + name + "\n")
		} else {
			out.WriteString("modified file: " + name + "\n")
		}
	}
	return out.String(), nil
}

// ExportBranch creates a local Git branch (`cocogem/cand-<shortID>`) in the
// source repository pointing at the candidate's exact snapshot without switching
// the user's current branch or touching their working tree. This provides a
// safe escape hatch whenever Apply reports a 409 conflict.
func (m *Manager) ExportBranch(ctx context.Context, id string) (string, error) {
	var candidate domexec.WorkspaceExecution
	if err := m.store.Read(ctx, func(tx *store.Tx) error {
		var err error
		candidate, err = tx.Execution(id)
		return err
	}); err != nil {
		return "", err
	}
	if candidate.Kind != "git_worktree" {
		return "", fmt.Errorf("%w: exporting a git branch requires a git worktree candidate", domid.ErrConflict)
	}
	if candidate.Status != "completed" && candidate.Status != "active" && candidate.Status != "uncertain" {
		return "", fmt.Errorf("%w: candidate is no longer active", domid.ErrConflict)
	}
	baseRef := candidateBaseRef(candidate)
	commitOID, err := m.snapshotWorktreeCommit(ctx, candidate.Path, baseRef)
	if err != nil {
		return "", fmt.Errorf("snapshot candidate for export: %w", err)
	}
	shortID := candidate.ID
	if len(shortID) > 8 {
		shortID = shortID[:8]
	}
	branch := "cocogem/cand-" + shortID
	if err := m.withRepoLock(candidate.CanonicalRoot, func() error {
		_, err := m.git(ctx, candidate.CanonicalRoot, "branch", "-f", branch, commitOID)
		return err
	}); err != nil {
		return "", fmt.Errorf("create local branch %s: %w", branch, err)
	}
	return branch, nil
}

func (m *Manager) applyWorktree(ctx context.Context, candidate domexec.WorkspaceExecution, preview bool) (ApplyResult, error) {
	if extra, err := m.ignoredRemainder(ctx, candidate, ""); err != nil || len(extra) > 0 {
		return ApplyResult{Execution: candidate}, fmt.Errorf("%w: 工作树里还有未纳入交付的本地文件", ErrApplyConflict)
	}
	// Reject an occupied or replaced tree before reserving acceptance, and
	// again before applying. Local writes cannot be retried like PR merges.
	head, err := m.git(ctx, candidate.Path, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil || m.checkRegistration(ctx, candidate, head) != nil || externalUse(ctx, candidate.Path) {
		return ApplyResult{Execution: candidate}, fmt.Errorf("%w: 工作树仍在使用或已发生变化", ErrApplyConflict)
	}
	names, err := m.worktreeChangedPaths(ctx, candidate)
	if err != nil {
		return ApplyResult{Execution: candidate}, err
	}
	baseRef := candidateBaseRef(candidate)
	conflicts := []string{}
	applied := make([]string, 0, len(names))
	for _, name := range names {
		if !safeLocalTarget(candidate, name) {
			return ApplyResult{Execution: candidate}, errCandidateOwnership
		}
		applied = append(applied, name)
		if !m.worktreeTargetUnchanged(ctx, candidate, baseRef, name) {
			conflicts = append(conflicts, name)
		}
	}
	if len(conflicts) > 0 {
		return ApplyResult{Execution: candidate}, fmt.Errorf("%w: %s", ErrApplyConflict, strings.Join(conflicts, ", "))
	}
	if preview {
		return ApplyResult{Execution: candidate, AppliedPaths: applied}, nil
	}
	if err := m.copyCandidateFilesAtomic(candidate, applied); err != nil {
		return ApplyResult{Execution: candidate}, err
	}
	settled, err := m.settle(ctx, candidate, "applied", true)
	if errors.Is(err, domid.ErrExecutionBusy) {
		slog.Warn("applied candidate files; deferred worktree removal because directory is busy", "execution_id", candidate.ID, "error", err)
		settled, err = m.settle(ctx, candidate, "applied", false)
	}
	return ApplyResult{Execution: settled, AppliedPaths: applied}, err
}

// worktreeTargetUnchanged checks whether the live file at CanonicalRoot/<name>
// still matches the candidate's derived baseline (BaseSnapshotOID). Unrelated
// files edited in CanonicalRoot (or applied by another parallel child task) are
// never compared, while external edits AND external deletions of affected files
// are accurately detected as conflicts.
func (m *Manager) worktreeTargetUnchanged(ctx context.Context, candidate domexec.WorkspaceExecution, baseRef, name string) bool {
	slashed := filepath.ToSlash(name)
	lsOut, lsErr := m.gitBinary(ctx, candidate.Path, "--no-replace-objects", "ls-tree", "-z", baseRef, "--", slashed)
	if lsErr != nil {
		return false
	}
	existedInBase := len(lsOut) > 0
	var baseBytes []byte
	if existedInBase {
		var baseErr error
		baseBytes, baseErr = m.gitBinary(ctx, candidate.Path, "--no-replace-objects", "show", baseRef+":"+slashed)
		if baseErr != nil {
			return false
		}
	}

	targetPath := filepath.Join(candidate.CanonicalRoot, name)
	projectBytes, readErr := os.ReadFile(targetPath)
	if os.IsNotExist(readErr) {
		// Safe only if the file did not exist in the baseline either (candidate
		// created a brand-new file). If it existed in baseline, the user deleted
		// it externally — flag as conflict instead of silently resurrecting.
		return !existedInBase
	}
	if readErr != nil {
		return false
	}
	if !existedInBase {
		// Candidate created a new file, and a file now exists at that path in the
		// project: safe only if the bytes already match the candidate.
		candBytes, candErr := os.ReadFile(filepath.Join(candidate.Path, name))
		return candErr == nil && string(projectBytes) == string(candBytes)
	}
	return string(projectBytes) == string(baseBytes)
}

// copyCandidateFilesAtomic validates all paths first and stages writes via
// temporary files + os.Rename so a mid-loop validation/I/O error does not leave
// the user's repository half-mutated.
func (m *Manager) copyCandidateFilesAtomic(candidate domexec.WorkspaceExecution, names []string) error {
	type plannedWrite struct {
		source string
		target string
		mode   os.FileMode
		remove bool
	}
	plan := make([]plannedWrite, 0, len(names))
	for _, name := range names {
		if !safeLocalTarget(candidate, name) {
			return errCandidateOwnership
		}
		source := filepath.Join(candidate.Path, name)
		target := filepath.Join(candidate.CanonicalRoot, name)
		info, err := os.Lstat(source)
		if os.IsNotExist(err) {
			plan = append(plan, plannedWrite{target: target, remove: true})
			continue
		}
		if err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("candidate file %s is not a regular file", name)
		}
		plan = append(plan, plannedWrite{source: source, target: target, mode: info.Mode().Perm() & 0777})
	}
	// Stage all file contents into temporary sibling files before renaming.
	type stagedFile struct {
		tmp    string
		target string
	}
	staged := make([]stagedFile, 0, len(plan))
	cleanupStaged := func() {
		for _, s := range staged {
			_ = os.Remove(s.tmp)
		}
	}
	for _, item := range plan {
		if item.remove {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(item.target), 0700); err != nil {
			cleanupStaged()
			return err
		}
		tmpFile, err := os.CreateTemp(filepath.Dir(item.target), ".cocogem-apply-*")
		if err != nil {
			cleanupStaged()
			return err
		}
		tmpName := tmpFile.Name()
		input, err := os.Open(item.source)
		if err != nil {
			tmpFile.Close()
			_ = os.Remove(tmpName)
			cleanupStaged()
			return err
		}
		_, copyErr := io.Copy(tmpFile, input)
		chmodErr := tmpFile.Chmod(item.mode)
		closeErr := errors.Join(input.Close(), tmpFile.Close())
		if err := errors.Join(copyErr, chmodErr, closeErr); err != nil {
			_ = os.Remove(tmpName)
			cleanupStaged()
			return err
		}
		staged = append(staged, stagedFile{tmp: tmpName, target: item.target})
	}
	// Back up existing targets before renaming so a mid-loop failure rolls back
	// cleanly without leaving the user's repository half-mutated.
	type backupFile struct {
		backup  string
		target  string
		existed bool
	}
	backups := make([]backupFile, 0, len(plan))
	cleanupBackups := func() {
		for _, b := range backups {
			if b.backup != "" {
				_ = os.Remove(b.backup)
			}
		}
	}
	rollback := func() {
		for i := len(backups) - 1; i >= 0; i-- {
			b := backups[i]
			if b.existed && b.backup != "" {
				_ = os.Rename(b.backup, b.target)
			} else {
				_ = os.Remove(b.target)
			}
		}
	}
	backupTarget := func(target string) error {
		info, err := os.Lstat(target)
		if os.IsNotExist(err) {
			backups = append(backups, backupFile{target: target, existed: false})
			return nil
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("target %s is not a regular file", target)
		}
		bak, err := os.CreateTemp(filepath.Dir(target), ".cocogem-bak-*")
		if err != nil {
			return err
		}
		bakName := bak.Name()
		orig, err := os.Open(target)
		if err != nil {
			bak.Close()
			_ = os.Remove(bakName)
			return err
		}
		_, copyErr := io.Copy(bak, orig)
		chmodErr := bak.Chmod(info.Mode().Perm() & 0777)
		closeErr := errors.Join(orig.Close(), bak.Close())
		if err := errors.Join(copyErr, chmodErr, closeErr); err != nil {
			_ = os.Remove(bakName)
			return err
		}
		backups = append(backups, backupFile{backup: bakName, target: target, existed: true})
		return nil
	}
	for _, s := range staged {
		if err := backupTarget(s.target); err != nil {
			rollback()
			cleanupBackups()
			cleanupStaged()
			return err
		}
		if err := os.Rename(s.tmp, s.target); err != nil {
			rollback()
			cleanupBackups()
			cleanupStaged()
			return err
		}
	}
	for _, item := range plan {
		if item.remove {
			if err := backupTarget(item.target); err != nil {
				rollback()
				cleanupBackups()
				return err
			}
			if err := os.Remove(item.target); err != nil && !os.IsNotExist(err) {
				rollback()
				cleanupBackups()
				return err
			}
		}
	}
	cleanupBackups()
	return nil
}

// copyChangedPaths lists files added, modified, or deleted in a file_copy
// candidate relative to candidate.BaseFiles (ignoring unrelated user edits in
// CanonicalRoot).
func (m *Manager) copyChangedPaths(candidate domexec.WorkspaceExecution) ([]string, error) {
	current, err := digestFiles(candidate.Path)
	if err != nil {
		return nil, err
	}
	changed := []string{}
	for name, digest := range current {
		if base, ok := candidate.BaseFiles[name]; !ok || base != digest {
			changed = append(changed, name)
		}
	}
	for name := range candidate.BaseFiles {
		if _, ok := current[name]; !ok {
			changed = append(changed, name)
		}
	}
	return dedupe(changed), nil
}

// applyCopy writes a bounded file-copy candidate back to a non-git directory.
func (m *Manager) applyCopy(ctx context.Context, candidate domexec.WorkspaceExecution, preview bool) (ApplyResult, error) {
	changed, err := m.copyChangedPaths(candidate)
	if err != nil {
		return ApplyResult{Execution: candidate}, err
	}
	conflicts := []string{}
	applied := make([]string, 0, len(changed))
	for _, name := range changed {
		if !safeLocalTarget(candidate, name) {
			return ApplyResult{Execution: candidate}, errCandidateOwnership
		}
		applied = append(applied, name)
		base, tracked := candidate.BaseFiles[name]
		current, readErr := fileDigest(filepath.Join(candidate.CanonicalRoot, name))
		if readErr != nil {
			return ApplyResult{Execution: candidate}, readErr
		}
		candidateDigest, candidateErr := fileDigest(filepath.Join(candidate.Path, name))
		if candidateErr != nil {
			return ApplyResult{Execution: candidate}, candidateErr
		}
		switch {
		case current == candidateDigest:
			// Already in the candidate's state; nothing to overwrite.
		case tracked && base == current:
			// Unchanged since the candidate was derived.
		case !tracked && current == "":
			// A new file that does not exist in the project yet.
		default:
			conflicts = append(conflicts, name)
		}
	}
	if len(conflicts) > 0 {
		return ApplyResult{Execution: candidate}, fmt.Errorf("%w: %s", ErrApplyConflict, strings.Join(conflicts, ", "))
	}
	if preview {
		return ApplyResult{Execution: candidate, AppliedPaths: applied}, nil
	}
	if err := m.copyCandidateFilesAtomic(candidate, applied); err != nil {
		return ApplyResult{Execution: candidate}, err
	}
	settled, err := m.settle(ctx, candidate, "applied", true)
	if errors.Is(err, domid.ErrExecutionBusy) {
		slog.Warn("applied candidate files; deferred worktree removal because directory is busy", "execution_id", candidate.ID, "error", err)
		settled, err = m.settle(ctx, candidate, "applied", false)
	}
	return ApplyResult{Execution: settled, AppliedPaths: applied}, err
}

// userGitEnvironment preserves the user's HOME and git identity configuration
// while disabling interactive credential/editor prompts for non-interactive
// commits initiated by task acceptance.
func userGitEnvironment() []string {
	env := []string{
		"PATH=" + os.Getenv("PATH"),
		"GIT_TERMINAL_PROMPT=0",
	}
	for _, key := range []string{"HOME", "USER", "XDG_CONFIG_HOME", "GNUPGHOME", "SSH_AUTH_SOCK"} {
		if value := os.Getenv(key); value != "" {
			env = append(env, key+"="+value)
		}
	}
	return env
}

func runUserGit(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = userGitEnvironment()
	output, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(output)))
	}
	return strings.TrimSpace(string(output)), nil
}

func runUserGitBytes(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = userGitEnvironment()
	output, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(output)))
	}
	return output, nil
}

// CommitAppliedPaths creates a Git commit containing ONLY the exact applied
// paths when root is inside a Git working tree, leaving unrelated staged,
// unstaged, and untracked files untouched. Returns ("", nil) when root is not
// a Git repository or none of the applied paths differ from HEAD.
func (m *Manager) CommitAppliedPaths(ctx context.Context, root string, paths []string, message string) (string, error) {
	if root == "" || len(paths) == 0 {
		return "", nil
	}
	inside, err := runUserGit(ctx, root, "rev-parse", "--is-inside-work-tree")
	if err != nil || inside != "true" {
		return "", nil
	}
	topLevel, err := runUserGit(ctx, root, "rev-parse", "--show-toplevel")
	if err != nil || topLevel == "" {
		return "", nil
	}
	if canonTop, canonErr := canonical(topLevel); canonErr == nil {
		topLevel = canonTop
	}
	canonRoot := root
	if r, canonErr := canonical(root); canonErr == nil {
		canonRoot = r
	}
	cleanPaths := make([]string, 0, len(paths))
	for _, p := range dedupe(paths) {
		if !filepath.IsLocal(p) {
			continue
		}
		relToTop, relErr := filepath.Rel(topLevel, filepath.Join(canonRoot, p))
		if relErr != nil || !filepath.IsLocal(relToTop) {
			continue
		}
		cleanPaths = append(cleanPaths, filepath.ToSlash(relToTop))
	}
	if len(cleanPaths) == 0 {
		return "", nil
	}
	// Query git status from the repository top-level scoped strictly to cleanPaths.
	statusArgs := append([]string{"--literal-pathspecs", "status", "--porcelain=v1", "-z", "--no-renames", "--untracked-files=all", "--"}, cleanPaths...)
	rawStatus, err := runUserGitBytes(ctx, topLevel, statusArgs...)
	if err != nil {
		return "", err
	}
	if len(rawStatus) == 0 {
		return "", nil
	}
	commitPaths := []string{}
	untracked := []string{}
	seen := map[string]bool{}
	entries := splitNUL(rawStatus)
	for i := 0; i < len(entries); i++ {
		entry := entries[i]
		if len(entry) < 4 {
			continue
		}
		xy := entry[:2]
		rel := entry[3:]
		if xy[0] == 'R' || xy[0] == 'C' || xy[1] == 'R' || xy[1] == 'C' {
			// Skip the trailing source path token if a rename/copy ever appears.
			i++
		}
		if rel == "" || seen[rel] || !filepath.IsLocal(filepath.FromSlash(rel)) {
			continue
		}
		seen[rel] = true
		commitPaths = append(commitPaths, rel)
		if xy == "??" {
			untracked = append(untracked, rel)
		}
	}
	if len(commitPaths) == 0 {
		return "", nil
	}
	// Resolve commit author identity from the user's git config, falling back
	// only when neither repo nor global config provides name/email.
	identityArgs := []string{"--literal-pathspecs", "-c", "core.hooksPath=/dev/null"}
	if name, _ := runUserGit(ctx, topLevel, "config", "--get", "user.name"); name == "" {
		identityArgs = append(identityArgs, "-c", "user.name=Cocogem")
	}
	if email, _ := runUserGit(ctx, topLevel, "config", "--get", "user.email"); email == "" {
		identityArgs = append(identityArgs, "-c", "user.email=cocogem@local")
	}
	if strings.TrimSpace(message) == "" {
		message = "Apply accepted Cocogem task changes"
	}
	// Check whether HEAD already exists (normal repo) or is unborn (fresh git init).
	_, headErr := runUserGit(ctx, topLevel, "rev-parse", "--verify", "--quiet", "HEAD")
	if headErr == nil {
		if len(untracked) > 0 {
			addArgs := append([]string{"--literal-pathspecs", "add", "-N", "--"}, untracked...)
			if _, err := runUserGit(ctx, topLevel, addArgs...); err != nil {
				return "", err
			}
		}
		commitArgs := append([]string{}, identityArgs...)
		commitArgs = append(commitArgs, "commit", "--only", "-m", message, "--")
		commitArgs = append(commitArgs, commitPaths...)
		if _, err := runUserGit(ctx, topLevel, commitArgs...); err != nil {
			if len(untracked) > 0 {
				resetArgs := append([]string{"--literal-pathspecs", "reset", "--"}, untracked...)
				_, _ = runUserGit(ctx, topLevel, resetArgs...)
			}
			return "", err
		}
	} else {
		// Unborn HEAD: commit only when no unrelated files are already staged.
		stagedOut, _ := runUserGit(ctx, topLevel, "diff", "--cached", "--name-only")
		if stagedOut != "" {
			return "", errors.New("repository has unborn HEAD with unrelated staged files; please commit manually")
		}
		addArgs := append([]string{"--literal-pathspecs", "add", "--"}, commitPaths...)
		if _, err := runUserGit(ctx, topLevel, addArgs...); err != nil {
			return "", err
		}
		commitArgs := append([]string{}, identityArgs...)
		commitArgs = append(commitArgs, "commit", "-m", message, "--")
		commitArgs = append(commitArgs, commitPaths...)
		if _, err := runUserGit(ctx, topLevel, commitArgs...); err != nil {
			resetArgs := append([]string{"--literal-pathspecs", "reset", "--"}, commitPaths...)
			_, _ = runUserGit(ctx, topLevel, resetArgs...)
			return "", err
		}
	}
	sha, err := runUserGit(ctx, topLevel, "rev-parse", "--short", "HEAD")
	if err != nil {
		return "", err
	}
	return sha, nil
}

// Discard removes the candidate without touching the bound project. Like Apply
// it is refused while an active run still uses the candidate, so a user cannot
// delete a worktree that a native process is writing to. Host reclamation on
// permanent delete, purge and workspace deletion does not go through here.
func (m *Manager) Discard(ctx context.Context, id string) (domexec.WorkspaceExecution, error) {
	var candidate domexec.WorkspaceExecution
	var running bool
	if err := m.store.Read(ctx, func(tx *store.Tx) error {
		var err error
		candidate, err = tx.Execution(id)
		if err != nil {
			return err
		}
		running, err = candidateInUse(tx, candidate.ID)
		return err
	}); err != nil {
		return candidate, err
	}
	if running {
		return candidate, fmt.Errorf("%w: candidate is locked while a run is active", domid.ErrConflict)
	}
	if candidate.Status == "quarantined" {
		return candidate, domid.ErrExecutionBusy
	}
	return m.settle(ctx, candidate, "discarded", true)
}

// candidateInUse reports whether a queued, running or canceling run still owns
// the candidate. Apply and Discard share this single lock.
func candidateInUse(tx *store.Tx, id string) (bool, error) {
	active, err := tx.Active()
	if err != nil {
		return false, err
	}
	for _, run := range active {
		if run.ExecutionRef == id {
			return true, nil
		}
	}
	return false, nil
}

// settle marks the record terminal and reclaims the derived directory.
func (m *Manager) settle(ctx context.Context, candidate domexec.WorkspaceExecution, status string, remove bool) (domexec.WorkspaceExecution, error) {
	if remove {
		if err := m.removeDirectory(ctx, candidate); err != nil {
			return candidate, err
		}
	}
	candidate.Status = status
	candidate.LeaseExpiresAt = m.now().UTC().Format(time.RFC3339Nano)
	candidate.UpdatedAt = m.now().UTC().Format(time.RFC3339Nano)
	if err := m.store.Write(ctx, func(tx *store.Tx) error { return tx.SaveExecution(candidate) }); err != nil {
		return candidate, err
	}
	return candidate, nil
}

// removeDirectory is used only after an explicit discard, application,
// deletion or failed preparation. PR acceptance never force-removes a tree.
func (m *Manager) removeDirectory(ctx context.Context, candidate domexec.WorkspaceExecution) error {
	if candidate.Path == "" {
		return nil
	}
	if err := m.ValidateCandidate(ctx, candidate); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if candidate.Kind == "git_worktree" {
		if externalUse(ctx, candidate.Path) {
			return domid.ErrExecutionBusy
		}
		return m.withRepoLock(candidate.CanonicalRoot, func() error {
			if err := m.ValidateCandidate(ctx, candidate); err != nil {
				return err
			}
			if _, err := m.git(ctx, candidate.CanonicalRoot, "worktree", "remove", "--force", "--", candidate.Path); err != nil {
				return err
			}
			return m.verifyRemoved(ctx, candidate)
		})
	}
	return os.RemoveAll(candidate.Path)
}

// Prune reclaims only empty, unclaimed slots. After a crash an unknown
// non-empty directory may hold the only copy of a change. Never prune another
// worktree's metadata or consult an arbitrary workspace root at startup.
func (m *Manager) Prune(ctx context.Context) error {
	base, err := canonical(m.base)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(base)
	if err != nil {
		return err
	}
	return m.store.Read(ctx, func(tx *store.Tx) error {
		active, err := tx.ActiveExecutions()
		if err != nil {
			return err
		}
		known := make(map[string]bool, len(active))
		for _, item := range active {
			known[filepath.Clean(item.Path)] = true
		}
		for _, entry := range entries {
			path := filepath.Join(base, entry.Name())
			if !entry.IsDir() || known[path] {
				continue
			}
			// os.Remove refuses non-empty directories, including worktrees.
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) && !errors.Is(err, syscall.ENOTEMPTY) {
				return err
			}
		}
		return nil
	})
}

func splitNUL(value []byte) []string {
	out := []string{}
	for _, item := range strings.Split(string(value), "\x00") {
		if item != "" {
			out = append(out, item)
		}
	}
	return out
}

func digest(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func copyRegularFile(source, target string, info os.FileInfo) error {
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		return err
	}
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	output, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, info.Mode().Perm()&0777)
	if err != nil {
		input.Close()
		return err
	}
	_, copyErr := io.Copy(output, input)
	closeErr := errors.Join(input.Close(), output.Close())
	return errors.Join(copyErr, closeErr)
}

func copyTree(ctx context.Context, source, target string) error {
	files, size := 0, int64(0)
	return filepath.WalkDir(source, func(path string, item fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		if relative == "." {
			return os.Mkdir(target, 0700)
		}
		if pathscope.DeniedPath(relative) {
			if item.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if item.Type()&os.ModeSymlink != 0 {
			return nil
		}
		destination := filepath.Join(target, relative)
		if item.IsDir() {
			return os.Mkdir(destination, 0700)
		}
		info, err := item.Info()
		if err != nil || !info.Mode().IsRegular() {
			return err
		}
		files++
		size += info.Size()
		if files > 20000 || size > 512<<20 || info.Size() > 32<<20 {
			return ErrSourceTooLarge
		}
		return copyRegularFile(path, destination, info)
	})
}

// digestFiles records each regular file's content digest so an apply can prove
// the bound project copy was not edited after the snapshot was derived.
func digestFiles(root string) (map[string]string, error) {
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, item fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if item.IsDir() {
			return nil
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		info, err := item.Info()
		if err != nil || !info.Mode().IsRegular() {
			return err
		}
		value, err := fileDigest(path)
		if err != nil {
			return err
		}
		out[relative] = value
		return nil
	})
	return out, err
}

// fileDigest hashes one file's exact bytes; a missing file is the empty digest.
func fileDigest(path string) (string, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return digest(string(data)), nil
}

// RemoveIO deletes one scope's file exchange area.
func (m *Manager) RemoveIO(scopeID string) error {
	if scopeID == "" || !filepath.IsLocal(scopeID) || filepath.Base(scopeID) != scopeID {
		return errors.New("invalid scope identity")
	}
	return os.RemoveAll(filepath.Join(filepath.Dir(m.base), "io", scopeID))
}

// RemoveDirectories reclaims derived directories whose durable records are
// about to be or were just deleted, plus any orphan left under the private base.
func (m *Manager) RemoveDirectories(ctx context.Context, candidates []domexec.WorkspaceExecution) error {
	var releaseErr error
	for _, candidate := range candidates {
		if err := m.removeDirectory(ctx, candidate); err != nil {
			releaseErr = errors.Join(releaseErr, err)
		}
	}
	return releaseErr
}
