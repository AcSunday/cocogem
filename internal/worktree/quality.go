package worktree

import (
	"context"
	"errors"
	"path/filepath"
	"regexp"

	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

var fullGitOID = regexp.MustCompile("^[a-f0-9]{40}([a-f0-9]{24})?$")

func (m *Manager) candidateGitDir(ctx context.Context, executionID string) (string, error) {
	var dir string
	err := m.store.Read(ctx, func(tx *store.Tx) error {
		candidate, err := tx.Execution(executionID)
		if err != nil {
			return err
		}
		if candidate.Kind != "git_worktree" || candidate.Path == "" {
			return errors.New("verification requires a Git worktree")
		}
		dir = candidate.Path
		return nil
	})
	if err != nil {
		return "", err
	}
	base, err := canonical(m.base)
	if err != nil {
		return "", err
	}
	path, err := canonical(dir)
	if err != nil || path != dir || filepath.Dir(path) != base {
		return "", errors.New("candidate is outside the managed worktree directory")
	}
	return path, nil
}

// CandidateTreeOID uses the same file selection as CommitPRCandidate.
func (m *Manager) CandidateTreeOID(ctx context.Context, executionID string) (string, error) {
	dir, err := m.candidateGitDir(ctx, executionID)
	if err != nil {
		return "", err
	}
	return m.snapshotWorktreeTree(ctx, dir)
}

func (m *Manager) CommitTreeOID(ctx context.Context, executionID, commitOID string) (string, error) {
	if !fullGitOID.MatchString(commitOID) {
		return "", errors.New("verification requires a full commit ID")
	}
	dir, err := m.candidateGitDir(ctx, executionID)
	if err != nil {
		return "", err
	}
	return m.git(ctx, dir, "--no-replace-objects", "rev-parse", "--verify", "--end-of-options", commitOID+"^{commit}^{tree}")
}
