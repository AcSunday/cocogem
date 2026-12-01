package workflow

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/AcSunday/cocogem/internal/execution"
	"github.com/AcSunday/cocogem/internal/store"
	"github.com/AcSunday/cocogem/internal/tools"
	w "github.com/AcSunday/cocogem/internal/workspace"
)

// prepareExecution performs filesystem work after the SQLite capacity admission.
// Legacy/unit engines without a Manager retain their direct-root behavior and
// are not evidence that production isolation was verified.
//
// The file exchange area is always the scope's IO directory, independent of the
// code candidate: uploaded attachments and collected deliverables can never
// pollute the code tree or its candidate diff.
func (e *Engine) prepareExecution(ctx context.Context, run w.Run) (w.Run, error) {
	if e.Executions == nil {
		return run, nil
	}
	if run.TaskID == "" && run.ThreadID == "" {
		return run, nil
	}
	scope := run.TaskID
	if scope == "" {
		scope = run.ThreadID
	}
	dir, err := e.Executions.IODirectory(scope)
	if err != nil {
		return run, err
	}
	prepared := run.TaskDirectory != ""
	run.TaskDirectory = dir
	baseline := run.OutputBaseline
	if !prepared {
		baseline = map[string]string{}
		entries, err := os.ReadDir(filepath.Join(dir, "outputs"))
		if err != nil {
			return run, err
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			digest, err := tools.OutputFingerprint(ctx, dir, filepath.Join("outputs", entry.Name()))
			if err != nil {
				return run, err
			}
			baseline[entry.Name()] = digest
		}
	}
	var sources []w.Source
	if err := e.Store.Read(ctx, func(tx *store.Tx) error { var err error; sources, err = tx.Sources(run.ThreadID); return err }); err != nil {
		return run, err
	}
	for _, source := range sources {
		if source.OriginalContent == "" || !slices.Contains(run.Input.SourceIDs, source.ID) {
			continue
		}
		data, err := base64.StdEncoding.DecodeString(source.OriginalContent)
		if err != nil {
			return run, fmt.Errorf("decode original input: %w", err)
		}
		name := source.ID + "-" + filepath.Base(source.Title)
		if !filepath.IsLocal(name) {
			return run, fmt.Errorf("invalid input filename")
		}
		inputDir := filepath.Join(dir, "inputs")
		if err := os.MkdirAll(inputDir, 0700); err != nil {
			return run, err
		}
		if info, err := os.Lstat(inputDir); err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return run, errors.New("task input directory is not a regular managed directory")
		}
		if _, err := os.Lstat(filepath.Join(inputDir, name)); err == nil {
			existing, err := tools.ReadBinary(ctx, inputDir, name, tools.MaxTaskFileBytes)
			if err != nil {
				return run, err
			}
			if contentDigest(string(existing)) != contentDigest(string(data)) {
				return run, errors.New("task input copy changed; original must be restored before continuation")
			}
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			return run, err
		}
		root, err := os.OpenRoot(inputDir)
		if err != nil {
			return run, err
		}
		file, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, 0400)
		if err == nil {
			_, err = file.Write(data)
			err = errors.Join(err, file.Close())
		}
		root.Close()
		if err != nil {
			return run, err
		}
	}
	if err := e.Store.Write(ctx, func(tx *store.Tx) error {
		current, err := tx.Run(run.ID)
		if err != nil {
			return err
		}
		current.TaskDirectory = dir
		current.OutputBaseline = baseline
		run = current
		return tx.SaveRun(current)
	}); err != nil {
		return run, err
	}
	if !run.WriteBranch {
		return run, nil
	}
	candidate, err := e.Executions.Prepare(ctx, run)
	if err != nil {
		if errors.Is(err, execution.ErrSourceTooLarge) || errors.Is(err, tools.ErrDigestTooLarge) {
			slog.Warn("candidate isolation skipped; source exceeds isolated copy limits",
				"run_id", run.ID, "workspace_root", run.Workspace.Root, "error", err)
			if writeErr := e.Store.Write(ctx, func(tx *store.Tx) error {
				current, readErr := tx.Run(run.ID)
				if readErr != nil {
					return readErr
				}
				if current.WriteBranch {
					current.WriteBranch = false
					// TaskRunStarted incremented ActiveWriters when this run
					// entered with WriteBranch=true; release that slot now so
					// TaskRunFinished (which sees WriteBranch=false) does not
					// permanently leak the writer quota.
					if current.BudgetStarted && current.BudgetAccountID != "" {
						account, accErr := tx.BudgetAccount(current.BudgetAccountID)
						if accErr != nil {
							return accErr
						}
						account.ActiveWriters = max(0, account.ActiveWriters-1)
						account.Revision++
						account.UpdatedAt = w.Now()
						if saveAccErr := tx.SaveBudgetAccount(account, account.Revision-1); saveAccErr != nil {
							return saveAccErr
						}
					}
				}
				run = current
				if saveErr := tx.SaveRun(current); saveErr != nil {
					return saveErr
				}
				return tx.AppendEvent(run.ID, "", run.CoordinatorID, "native_notice", map[string]any{
					"kind":    "candidate_isolation_skipped",
					"message": "bound workspace is not a git repository and exceeds isolated copy limits; continuing directly in the workspace root",
				})
			}); writeErr != nil {
				return run, writeErr
			}
			return run, nil
		}
		return run, err
	}
	run.ExecutionRef = candidate.ID
	run.ExecutionRoot = candidate.Path
	if err := e.Store.Write(ctx, func(tx *store.Tx) error {
		current, err := tx.Run(run.ID)
		if err != nil {
			return err
		}
		if current.Status != "running" {
			return w.ErrConflict
		}
		current.ExecutionRef = candidate.ID
		current.ExecutionRoot = candidate.Path
		run = current
		return tx.SaveRun(current)
	}); err != nil {
		if finishErr := e.Executions.Finish(context.WithoutCancel(ctx), candidate.ID); finishErr != nil {
			e.report(finishErr)
		}
		return run, err
	}
	return run, nil
}

// CandidateView is the API projection of one unapplied candidate: where it came
// from, what changed and whether the change is verified.
type CandidateView struct {
	Execution    w.WorkspaceExecution            `json:"execution"`
	Verification execution.CandidateVerification `json:"verification"`
}

// Candidates lists the unapplied candidate directories of one conversation.
func (e *Engine) Candidates(ctx context.Context, threadID string) ([]CandidateView, error) {
	out := []CandidateView{}
	if e.Executions == nil || threadID == "" {
		return out, nil
	}
	var executions []w.WorkspaceExecution
	var sources []w.Source
	if err := e.Store.Read(ctx, func(tx *store.Tx) error {
		var err error
		if executions, err = tx.ThreadExecutions(threadID); err != nil {
			return err
		}
		sources, err = tx.Sources(threadID)
		return err
	}); err != nil {
		return nil, err
	}
	for _, item := range executions {
		// Only an unapplied materialized author candidate is user-visible;
		// unmaterialized records (still deriving on disk), verification copies,
		// and discarded records stay out of the candidate bar.
		if item.Kind == "verify_dir" || (item.Status != "active" && item.Status != "completed" && item.Status != "uncertain") || (item.TreeDigest == "" && item.BaseTreeDigest == "") {
			continue
		}
		verdict, err := e.Executions.VerifyCandidate(ctx, item.ID, sources)
		if err != nil {
			verdict = execution.CandidateVerification{State: execution.CandidateUnverifiedMutation, Reason: err.Error()}
		}
		// Analyze the candidate's live cumulative diff (covering both host tools
		// and native CLI edits) so stale historical thread diffs never leak here.
		if liveDiff, diffErr := e.Executions.CandidateDiff(ctx, item.ID); diffErr == nil && liveDiff != "" {
			if hints := tools.AnalyzeDiffHygiene(liveDiff); len(hints) > 0 {
				verdict.HygieneHints = append(verdict.HygieneHints, tools.DiffHygieneSummary(hints))
			}
		}
		out = append(out, CandidateView{Execution: item, Verification: verdict})
	}
	return out, nil
}

// CandidateDiff returns the live unified diff of one unapplied candidate.
func (e *Engine) CandidateDiff(ctx context.Context, threadID, executionID string) (string, error) {
	if e.Executions == nil {
		return "", errors.New("execution isolation is unavailable")
	}
	item, err := e.candidateOfThread(ctx, threadID, executionID)
	if err != nil {
		return "", err
	}
	return e.Executions.CandidateDiff(ctx, item.ID)
}

// ExportCandidateBranch exports one unapplied candidate as a local Git branch
// in the bound repository without switching the user's current branch.
func (e *Engine) ExportCandidateBranch(ctx context.Context, threadID, executionID string) (string, error) {
	if e.Executions == nil {
		return "", errors.New("execution isolation is unavailable")
	}
	item, err := e.candidateOfThread(ctx, threadID, executionID)
	if err != nil {
		return "", err
	}
	return e.Executions.ExportBranch(ctx, item.ID)
}

// ApplyCandidate writes one candidate back to the bound project. It refuses to
// overwrite a file the user changed after the candidate was derived.
func (e *Engine) ApplyCandidate(ctx context.Context, threadID, executionID string) (w.WorkspaceExecution, error) {
	if e.Executions == nil {
		return w.WorkspaceExecution{}, errors.New("execution isolation is unavailable")
	}
	item, err := e.candidateOfThread(ctx, threadID, executionID)
	if err != nil {
		return w.WorkspaceExecution{}, err
	}
	return e.Executions.Apply(ctx, item.ID)
}

// AppliedCandidateBatch aggregates all candidate files applied for one thread
// during acceptance so a follow-up Git commit can stage only those exact paths.
type AppliedCandidateBatch struct {
	AppliedCount int
	FilesByRoot  map[string][]string
	RootOrder    []string
	TotalFiles   int
}

// ApplyThreadCandidates applies every unapplied author candidate belonging to
// threadID. If any candidate is locked or conflicts with external edits, an
// error is returned so the caller can abort acceptance before marking complete.
func (e *Engine) ApplyThreadCandidates(ctx context.Context, threadID string) (AppliedCandidateBatch, error) {
	batch := AppliedCandidateBatch{FilesByRoot: map[string][]string{}}
	if e.Executions == nil || threadID == "" {
		return batch, nil
	}
	var executions []w.WorkspaceExecution
	if err := e.Store.Read(ctx, func(tx *store.Tx) error {
		var err error
		executions, err = tx.ThreadExecutions(threadID)
		return err
	}); err != nil {
		return batch, err
	}
	seenByRoot := map[string]map[string]bool{}
	for _, item := range executions {
		if item.Kind == "verify_dir" || (item.Status != "active" && item.Status != "completed" && item.Status != "uncertain") || (item.TreeDigest == "" && item.BaseTreeDigest == "") {
			continue
		}
		res, err := e.Executions.ApplyWithDetails(ctx, item.ID)
		if err != nil {
			return batch, err
		}
		batch.AppliedCount++
		root := res.Execution.CanonicalRoot
		if root == "" {
			root = item.CanonicalRoot
		}
		if len(res.AppliedPaths) == 0 || root == "" {
			continue
		}
		if seenByRoot[root] == nil {
			seenByRoot[root] = map[string]bool{}
			batch.RootOrder = append(batch.RootOrder, root)
		}
		for _, p := range res.AppliedPaths {
			if seenByRoot[root][p] {
				continue
			}
			seenByRoot[root][p] = true
			batch.FilesByRoot[root] = append(batch.FilesByRoot[root], p)
			batch.TotalFiles++
		}
	}
	return batch, nil
}

// CommitAppliedBatch creates scoped Git commits for each Git repository root in
// batch, staging only the applied paths. Non-git directories are skipped cleanly.
func (e *Engine) CommitAppliedBatch(ctx context.Context, batch AppliedCandidateBatch, message string) (string, error) {
	if e.Executions == nil || batch.TotalFiles == 0 {
		return "", nil
	}
	shas := []string{}
	for _, root := range batch.RootOrder {
		paths := batch.FilesByRoot[root]
		if len(paths) == 0 {
			continue
		}
		sha, err := e.Executions.CommitAppliedPaths(ctx, root, paths, message)
		if err != nil {
			return strings.Join(shas, ", "), err
		}
		if sha != "" {
			shas = append(shas, sha)
		}
	}
	return strings.Join(shas, ", "), nil
}

// DiscardCandidate destroys one candidate without touching the bound project.
func (e *Engine) DiscardCandidate(ctx context.Context, threadID, executionID string) (w.WorkspaceExecution, error) {
	if e.Executions == nil {
		return w.WorkspaceExecution{}, errors.New("execution isolation is unavailable")
	}
	item, err := e.candidateOfThread(ctx, threadID, executionID)
	if err != nil {
		return w.WorkspaceExecution{}, err
	}
	return e.Executions.Discard(ctx, item.ID)
}

func (e *Engine) candidateOfThread(ctx context.Context, threadID, executionID string) (w.WorkspaceExecution, error) {
	var item w.WorkspaceExecution
	if err := e.Store.Read(ctx, func(tx *store.Tx) error {
		var err error
		item, err = tx.Execution(executionID)
		return err
	}); err != nil {
		return item, err
	}
	if item.ThreadID != threadID || item.Kind == "verify_dir" {
		return item, w.ErrConflict
	}
	return item, nil
}

// PruneExecutions reclaims orphaned candidate directories at startup.
func (e *Engine) PruneExecutions(ctx context.Context) error {
	if e.Executions == nil {
		return nil
	}
	return e.Executions.Prune(ctx)
}

// ReleaseThreadExecutions removes every candidate directory and IO area of one
// conversation and prunes the bound repository metadata. It is used by permanent
// deletion, retention purge and workspace deletion, never by a soft delete.
func (e *Engine) ReleaseThreadExecutions(ctx context.Context, threadID string, roots []string) error {
	if e.Executions == nil || threadID == "" {
		return nil
	}
	var items []w.WorkspaceExecution
	if err := e.Store.Read(ctx, func(tx *store.Tx) error {
		var err error
		items, err = tx.ThreadExecutions(threadID)
		return err
	}); err != nil {
		return err
	}
	var releaseErr error
	for _, item := range items {
		if _, err := e.Executions.Discard(ctx, item.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
			releaseErr = errors.Join(releaseErr, err)
		}
	}
	for _, root := range roots {
		if root == "" {
			continue
		}
		if err := e.Executions.PruneRoot(ctx, root); err != nil {
			releaseErr = errors.Join(releaseErr, err)
		}
	}
	if err := e.Executions.RemoveIO(threadID); err != nil {
		releaseErr = errors.Join(releaseErr, err)
	}
	return releaseErr
}

// ReleaseDeletedTaskExecutions reclaims the directories of tasks whose rows were
// just deleted. The caller captured the candidate records first, because after
// the aggregate deletion nothing in the database still names them.
func (e *Engine) ReleaseDeletedTaskExecutions(ctx context.Context, candidates []w.WorkspaceExecution, taskIDs, roots []string) error {
	if e.Executions == nil {
		return nil
	}
	var releaseErr error
	if err := e.Executions.RemoveDirectories(ctx, candidates); err != nil {
		releaseErr = errors.Join(releaseErr, err)
	}
	for _, taskID := range taskIDs {
		if taskID == "" {
			continue
		}
		if err := e.Executions.RemoveIO(taskID); err != nil {
			releaseErr = errors.Join(releaseErr, err)
		}
	}
	for _, root := range roots {
		if root == "" {
			continue
		}
		if err := e.Executions.PruneRoot(ctx, root); err != nil {
			releaseErr = errors.Join(releaseErr, err)
		}
	}
	return releaseErr
}
