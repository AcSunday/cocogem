package worktree

import (
	"context"
	"errors"
	"fmt"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	toolfs "github.com/AcSunday/cocogem/internal/tool/fs"
)

const (
	CandidateVerified = "verified"
	// CandidateUnverifiedMutation means the tree changed without a passing check
	// covering the change, so it must not be presented as verified work.
	CandidateUnverifiedMutation = "unverified_mutation"
	// CandidateUnchanged means the candidate still matches its derived snapshot.
	CandidateUnchanged = "unchanged"
)

// CandidateVerification is the settlement-time verdict for one candidate: the
// changed paths, their captured diff evidence and the last passing test.
type CandidateVerification struct {
	State string `json:"state"`
	// ChangedPaths are the workspace-relative paths that differ from the derived
	// snapshot.
	ChangedPaths []string `json:"changed_paths,omitempty"`
	// DiffSourceIDs cite the captured diff evidence per changed path.
	DiffSourceIDs []string `json:"diff_source_ids,omitempty"`
	// TestSourceIDs cite passing test evidence captured after the last write.
	TestSourceIDs []string `json:"test_source_ids,omitempty"`
	// TreeDigest is the exact candidate tree the verdict was computed against.
	TreeDigest string `json:"tree_digest,omitempty"`
	// Reason explains a non-verified verdict in plain words.
	Reason string `json:"reason,omitempty"`
	// HygieneHints are non-blocking observations about the candidate diff,
	// such as stacked fallback branches. They never change the verdict.
	HygieneHints []string `json:"hygiene_hints,omitempty"`
}

// VerifyCandidate computes the settlement verdict for one execution record. It
// never runs commands: it compares the derived snapshot with the current tree
// and checks whether captured evidence covers every change.
func (m *Manager) VerifyCandidate(ctx context.Context, id string, sources []domconv.Source) (CandidateVerification, error) {
	var candidate domexec.WorkspaceExecution
	if err := m.store.Read(ctx, func(tx *store.Tx) error {
		var err error
		candidate, err = tx.Execution(id)
		return err
	}); err != nil {
		return CandidateVerification{}, err
	}
	current, err := m.digestTree(candidate.Path)
	if errors.Is(err, toolfs.ErrDigestTooLarge) && candidate.Kind == "git_worktree" {
		if treeOID, treeErr := m.snapshotWorktreeTree(ctx, candidate.Path); treeErr == nil {
			current, err = "git-tree:"+treeOID, nil
		}
	}
	if err != nil {
		return CandidateVerification{}, fmt.Errorf("digest candidate tree: %w", err)
	}
	verdict := CandidateVerification{TreeDigest: current}
	if candidate.BaseTreeDigest != "" && current == candidate.BaseTreeDigest {
		verdict.State = CandidateUnchanged
		return verdict, nil
	}
	changed, err := m.changedPaths(ctx, candidate)
	if err != nil {
		return CandidateVerification{}, err
	}
	verdict.ChangedPaths = changed
	if len(changed) == 0 {
		verdict.State = CandidateUnchanged
		return verdict, nil
	}
	diffByPath := map[string]domconv.Source{}
	lastWrite := ""
	successfulTests := []domconv.Source{}
	for _, source := range sources {
		if source.RunID == "" {
			continue
		}
		switch source.Kind {
		case "diff":
			if source.Path == "" || source.SHA256 == "" {
				continue
			}
			if previous, ok := diffByPath[source.Path]; !ok || source.CapturedAt > previous.CapturedAt {
				diffByPath[source.Path] = source
			}
			if source.CapturedAt > lastWrite {
				lastWrite = source.CapturedAt
			}
		case "test":
			if source.ExitCode == 0 && !source.TimedOut && source.SHA256 == current {
				successfulTests = append(successfulTests, source)
			}
		}
	}
	for _, path := range changed {
		source, ok := diffByPath[path]
		if !ok {
			verdict.State = CandidateUnverifiedMutation
			verdict.Reason = "changed file has no captured diff evidence: " + path
			return verdict, nil
		}
		verdict.DiffSourceIDs = append(verdict.DiffSourceIDs, source.ID)
	}
	if len(successfulTests) == 0 {
		verdict.State = CandidateUnverifiedMutation
		verdict.Reason = "no passing test captured after the last write against this tree"
		return verdict, nil
	}
	for _, source := range successfulTests {
		if source.CapturedAt >= lastWrite {
			verdict.TestSourceIDs = append(verdict.TestSourceIDs, source.ID)
		}
	}
	if len(verdict.TestSourceIDs) == 0 {
		verdict.State = CandidateUnverifiedMutation
		verdict.Reason = "the passing test predates the last write"
		return verdict, nil
	}
	verdict.State = CandidateVerified
	return verdict, nil
}

// changedPaths lists the workspace-relative paths that differ from the derived
// snapshot, honoring the candidate kind (and surviving agent git commits).
func (m *Manager) changedPaths(ctx context.Context, candidate domexec.WorkspaceExecution) ([]string, error) {
	if candidate.Kind == "git_worktree" {
		return m.worktreeChangedPaths(ctx, candidate)
	}
	return m.copyChangedPaths(candidate)
}

func dedupe(values []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

// WorkspaceDigestOf exposes the tree digest of one candidate path.
func (m *Manager) WorkspaceDigestOf(path string) (string, error) {
	if path == "" {
		return "", errors.New("empty candidate path")
	}
	return m.digestTree(path)
}
