package worktree

import (
	"context"
	"fmt"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func runGitCmd(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Cocogem Test",
		"GIT_AUTHOR_EMAIL=test@cocogem.local",
		"GIT_COMMITTER_NAME=Cocogem Test",
		"GIT_COMMITTER_EMAIL=test@cocogem.local",
		"GIT_TERMINAL_PROMPT=0",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s in %s failed: %v\n%s", strings.Join(args, " "), dir, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

type prGitFixture struct {
	db       *store.Store
	manager  *Manager
	bareDir  string
	repoRoot string
	ws       domws.Workspace
}

func newPRGitFixture(t *testing.T) *prGitFixture {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary unavailable")
	}
	base := t.TempDir()
	bareDir := filepath.Join(base, "origin.git")
	if err := os.MkdirAll(bareDir, 0o700); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, bareDir, "init", "--bare", "--initial-branch=main")

	repoRoot := filepath.Join(base, "work")
	runGitCmd(t, base, "clone", bareDir, repoRoot)
	runGitCmd(t, repoRoot, "config", "user.name", "Cocogem Test")
	runGitCmd(t, repoRoot, "config", "user.email", "test@cocogem.local")
	if err := os.WriteFile(filepath.Join(repoRoot, ".gitignore"), []byte("*.tmp\nignored_dir/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoRoot, "app.go"), []byte("package app\n\nfunc Version() string { return \"v1\" }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, repoRoot, "add", ".gitignore", "app.go")
	runGitCmd(t, repoRoot, "commit", "-m", "chore: initial commit")
	runGitCmd(t, repoRoot, "push", "-u", "origin", "main")
	runGitCmd(t, bareDir, "symbolic-ref", "HEAD", "refs/heads/main")
	runGitCmd(t, repoRoot, "remote", "set-head", "origin", "main")

	// Intentionally pollute main working tree with dirty tracked + untracked files
	// to prove PR mode never leaks user's uncommitted edits into task worktrees.
	if err := os.WriteFile(filepath.Join(repoRoot, "app.go"), []byte("package app\n\nfunc Version() string { return \"DIRTY_LOCAL_EDIT\" }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoRoot, "scratch_dirty.txt"), []byte("do-not-leak"), 0o600); err != nil {
		t.Fatal(err)
	}

	db, err := store.Open(filepath.Join(base, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	ws := domws.Workspace{
		ID:         "ws-pr",
		Name:       "PR Repo",
		Root:       repoRoot,
		RepoURL:    bareDir,
		BaseBranch: "main",
		PRProvider: domws.PRProviderGitOnly,
		Revision:   1,
		CreatedAt:  domid.Now(),
	}
	if err := db.Write(context.Background(), func(tx *store.Tx) error {
		return tx.SaveWorkspace(ws)
	}); err != nil {
		t.Fatal(err)
	}
	mgr := New(db, filepath.Join(base, "executions"), "owner-pr")
	return &prGitFixture{
		db:       db,
		manager:  mgr,
		bareDir:  bareDir,
		repoRoot: repoRoot,
		ws:       ws,
	}
}

func (f *prGitFixture) seedTaskRun(t *testing.T, taskID, runID string, pr *domtask.TaskPRState) domexec.Run {
	t.Helper()
	th := domconv.Thread{ID: "th-" + taskID, WorkspaceID: f.ws.ID, TaskID: taskID, Revision: 1, UpdatedAt: domid.Now()}
	task := domtask.Task{
		ID:                   taskID,
		WorkspaceID:          f.ws.ID,
		ThreadID:             th.ID,
		RootTaskID:           taskID,
		BudgetAccountID:      "budget-" + taskID,
		CollaborationScopeID: "scope-" + taskID,
		CurrentRevision:      1,
		Status:               "ready",
		PR:                   pr,
		CreatedAt:            domid.Now(),
		UpdatedAt:            domid.Now(),
	}
	rev := domtask.TaskRevision{TaskID: taskID, Revision: 1, Goal: "goal " + taskID, Digest: "d-" + taskID, CreatedAt: domid.Now()}
	budget := domtask.BudgetAccount{ID: task.BudgetAccountID, RootTaskID: taskID, Revision: 1, Policy: domtask.DefaultBudgetPolicy(), UpdatedAt: domid.Now()}
	if err := f.db.Write(context.Background(), func(tx *store.Tx) error {
		if err := tx.SaveThread(th); err != nil {
			return err
		}
		if err := tx.InsertTask(task); err != nil {
			return err
		}
		if err := tx.InsertTaskRevision(rev); err != nil {
			return err
		}
		return tx.InsertBudgetAccount(budget)
	}); err != nil {
		t.Fatal(err)
	}
	return domexec.Run{
		ID:          runID,
		WorkspaceID: f.ws.ID,
		ThreadID:    th.ID,
		TaskID:      taskID,
		Workspace:   f.ws,
		WriteBranch: true,
	}
}

func TestPRModeConcurrentDeriveCleanBaselineAndThrottledFetch(t *testing.T) {
	fx := newPRGitFixture(t)
	ctx := context.Background()

	target, err := ResolveChangeTarget(ctx, fx.repoRoot, ".")
	if err != nil || !target.Git || target.RepoURL != "" || target.BaseBranch != "main" {
		t.Fatalf("local repository target = %+v, %v", target, err)
	}

	// Throttled fetch runs once within the window and skips subsequent calls.
	fetched1, err := fx.manager.fetchOriginThrottled(ctx, fx.repoRoot)
	if err != nil || !fetched1 {
		t.Fatalf("first fetchOriginThrottled = (%v, %v), want (true, nil)", fetched1, err)
	}
	fetched2, err := fx.manager.fetchOriginThrottled(ctx, fx.repoRoot)
	if err != nil || fetched2 {
		t.Fatalf("second fetchOriginThrottled within window = (%v, %v), want (false, nil)", fetched2, err)
	}

	// Derive 4 concurrent PR task worktrees simultaneously under -race.
	const n = 4
	runs := make([]domexec.Run, n)
	for i := 0; i < n; i++ {
		runs[i] = fx.seedTaskRun(t, fmt.Sprintf("task-conc-%d", i), fmt.Sprintf("run-conc-%d", i), nil)
	}
	candidates := make([]domexec.WorkspaceExecution, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			candidates[idx], errs[idx] = fx.manager.Prepare(ctx, runs[idx])
		}(i)
	}
	wg.Wait()

	for i := 0; i < n; i++ {
		if errs[i] != nil {
			t.Fatalf("concurrent Prepare[%d] failed: %v", i, errs[i])
		}
		c := candidates[i]
		if !c.PRMode || c.Kind != "git_worktree" || c.BaseBranch != "main" {
			t.Fatalf("candidate[%d] unexpected metadata: %+v", i, c)
		}
		if c.BranchName != "" {
			t.Fatalf("lazy branch violated: candidate[%d] already has branch %q", i, c.BranchName)
		}
		// Clean baseline must NOT contain main working dir's dirty edits or untracked file.
		content, err := os.ReadFile(filepath.Join(c.Path, "app.go"))
		if err != nil {
			t.Fatalf("read app.go in candidate[%d]: %v", i, err)
		}
		if strings.Contains(string(content), "DIRTY_LOCAL_EDIT") || !strings.Contains(string(content), `"v1"`) {
			t.Fatalf("dirty tracked edit leaked into PR candidate[%d]: %s", i, string(content))
		}
		if _, err := os.Stat(filepath.Join(c.Path, "scratch_dirty.txt")); !os.IsNotExist(err) {
			t.Fatalf("dirty untracked file leaked into PR candidate[%d]", i)
		}
	}

	// Lazy branch invariant: zero cocogem/* branches exist after preparing 4 tasks.
	branches := runGitCmd(t, fx.repoRoot, "branch", "--list", "cocogem/*")
	if branches != "" {
		t.Fatalf("expected zero named branches before commit, got: %q", branches)
	}
}

func TestPRModeZeroChangeAndCanceledTasksLeaveZeroBranches(t *testing.T) {
	fx := newPRGitFixture(t)
	ctx := context.Background()

	run0 := fx.seedTaskRun(t, "task-zero-001", "run-zero-001", nil)
	cand0, err := fx.manager.Prepare(ctx, run0)
	if err != nil {
		t.Fatal(err)
	}
	// Modify and revert back to baseline -> zero net diff.
	p := filepath.Join(cand0.Path, "app.go")
	orig, _ := os.ReadFile(p)
	_ = os.WriteFile(p, []byte("temp"), 0o600)
	_ = os.WriteFile(p, orig, 0o600)

	res, err := fx.manager.CommitPRCandidate(ctx, cand0.ID, run0.TaskID, "chore: noop", false)
	if err != nil {
		t.Fatalf("CommitPRCandidate on zero changes failed: %v", err)
	}
	if res.HasChanges || res.BranchName != "" {
		t.Fatalf("expected HasChanges=false & empty branch, got: %+v", res)
	}

	// Canceled / discarded task also creates zero branches.
	runCancel := fx.seedTaskRun(t, "task-cancel-002", "run-cancel-002", nil)
	candCancel, err := fx.manager.Prepare(ctx, runCancel)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(candCancel.Path, "draft.txt"), []byte("abandoned"), 0o600)
	if _, err := fx.manager.Discard(ctx, candCancel.ID); err != nil {
		t.Fatalf("Discard canceled candidate failed: %v", err)
	}

	if branches := runGitCmd(t, fx.repoRoot, "branch", "--list", "cocogem/*"); branches != "" {
		t.Fatalf("zero-change and canceled tasks must leave zero branches, got: %q", branches)
	}
}

func TestPRModeHiddenSnapshotQAReworkLoopAndIncrementalDiff(t *testing.T) {
	fx := newPRGitFixture(t)
	ctx := context.Background()

	run := fx.seedTaskRun(t, "task-qa-001", "run-qa-001", nil)
	cand, err := fx.manager.Prepare(ctx, run)
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(cand.Path, "app.go"), []byte("package app\n\nfunc Version() string { return \"v2-r1\" }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	snap1, err := fx.manager.RecordPRSnapshot(ctx, cand.ID)
	if err != nil {
		t.Fatalf("RecordPRSnapshot round 1 failed: %v", err)
	}
	if snap1 == nil || snap1.Path != cand.Path || len(snap1.SnapshotOIDs) != 1 {
		t.Fatalf("expected 1 hidden snapshot OID against candidate worktree, got: %+v", snap1)
	}
	if matches, err := filepath.Glob(filepath.Join(fx.manager.base, "verify-*")); err != nil || len(matches) != 0 {
		t.Fatalf("RecordPRSnapshot must not create verify_dir copies, got %v (err=%v)", matches, err)
	}
	// Still ZERO named branches during internal QA rework!
	if branches := runGitCmd(t, fx.repoRoot, "branch", "--list", "cocogem/*"); branches != "" {
		t.Fatalf("internal QA snapshot must not create named branches, got: %q", branches)
	}

	// Round 2 rework edit -> QA hidden snapshot 2 + incremental diff round_1..round_2.
	if err := os.WriteFile(filepath.Join(cand.Path, "app.go"), []byte("package app\n\nfunc Version() string { return \"v2-r2-fixed\" }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	snap2, err := fx.manager.RecordPRSnapshot(ctx, cand.ID)
	if err != nil {
		t.Fatalf("RecordPRSnapshot round 2 failed: %v", err)
	}
	if snap2 == nil || snap2.Path != cand.Path || len(snap2.SnapshotOIDs) != 2 {
		t.Fatalf("expected 2 hidden snapshot OIDs on shared candidate, got: %+v", snap2)
	}
	incDiff, err := fx.manager.SnapshotIncrementalDiff(ctx, snap2.Path, snap2.SnapshotOIDs[0], snap2.SnapshotOIDs[1])
	if err != nil {
		t.Fatalf("SnapshotIncrementalDiff failed: %v", err)
	}
	if !strings.Contains(incDiff, "-func Version() string { return \"v2-r1\" }") ||
		!strings.Contains(incDiff, "+func Version() string { return \"v2-r2-fixed\" }") {
		t.Fatalf("incremental diff did not isolate round 2 delta:\n%s", incDiff)
	}
	if matches, err := filepath.Glob(filepath.Join(fx.manager.base, "verify-*")); err != nil || len(matches) != 0 {
		t.Fatalf("round 2 RecordPRSnapshot must not create verify_dir copies, got %v (err=%v)", matches, err)
	}
	if branches := runGitCmd(t, fx.repoRoot, "branch", "--list", "cocogem/*"); branches != "" {
		t.Fatalf("round 2 QA snapshot must still leave zero named branches, got: %q", branches)
	}
}

func TestRecordPRSnapshotIdempotentAndConcurrentSafe(t *testing.T) {
	fx := newPRGitFixture(t)
	ctx := context.Background()

	run := fx.seedTaskRun(t, "task-qa-idem", "run-qa-idem", nil)
	cand, err := fx.manager.Prepare(ctx, run)
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(cand.Path, "app.go"), []byte("package app\n\nfunc Version() string { return \"v2-r1\" }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	snap1, err := fx.manager.RecordPRSnapshot(ctx, cand.ID)
	if err != nil {
		t.Fatalf("first RecordPRSnapshot failed: %v", err)
	}
	if snap1 == nil || len(snap1.SnapshotOIDs) != 1 {
		t.Fatalf("expected 1 snapshot OID, got %+v", snap1)
	}
	snap1Again, err := fx.manager.RecordPRSnapshot(ctx, cand.ID)
	if err != nil {
		t.Fatalf("repeat RecordPRSnapshot failed: %v", err)
	}
	if snap1Again == nil || len(snap1Again.SnapshotOIDs) != 1 ||
		snap1Again.SnapshotOIDs[0] != snap1.SnapshotOIDs[0] ||
		snap1Again.BaseSnapshotOID != snap1.BaseSnapshotOID {
		t.Fatalf("repeat RecordPRSnapshot was not idempotent: first=%+v repeat=%+v", snap1, snap1Again)
	}

	if err := os.WriteFile(filepath.Join(cand.Path, "app.go"), []byte("package app\n\nfunc Version() string { return \"v2-r2\" }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	const workers = 8
	results := make([]*PRSnapshot, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = fx.manager.RecordPRSnapshot(ctx, cand.ID)
		}(i)
	}
	wg.Wait()

	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("concurrent RecordPRSnapshot[%d] failed: %v", i, errs[i])
		}
		if results[i] == nil || len(results[i].SnapshotOIDs) != 2 {
			t.Fatalf("concurrent RecordPRSnapshot[%d] = %+v, want 2 OIDs", i, results[i])
		}
		if results[i].SnapshotOIDs[0] != snap1.SnapshotOIDs[0] ||
			results[i].SnapshotOIDs[1] != results[0].SnapshotOIDs[1] ||
			results[i].BaseSnapshotOID != snap1.SnapshotOIDs[0] {
			t.Fatalf("concurrent RecordPRSnapshot[%d] diverged: got=%+v want0=%+v", i, results[i], results[0])
		}
	}

	var persisted domexec.WorkspaceExecution
	if err := fx.db.Read(ctx, func(tx *store.Tx) error {
		var readErr error
		persisted, readErr = tx.Execution(cand.ID)
		return readErr
	}); err != nil {
		t.Fatal(err)
	}
	if len(persisted.SnapshotOIDs) != 2 {
		t.Fatalf("persisted SnapshotOIDs = %v, want exactly 2", persisted.SnapshotOIDs)
	}
	incDiff, err := fx.manager.SnapshotIncrementalDiff(ctx, cand.Path, persisted.SnapshotOIDs[0], persisted.SnapshotOIDs[1])
	if err != nil {
		t.Fatalf("SnapshotIncrementalDiff failed: %v", err)
	}
	if !strings.Contains(incDiff, "-func Version() string { return \"v2-r1\" }") ||
		!strings.Contains(incDiff, "+func Version() string { return \"v2-r2\" }") {
		t.Fatalf("incremental diff missed round 2 change:\n%s", incDiff)
	}
}

func TestPRModeLazyCommitReworkFollowUpConcurrentPushAndSafeCleanup(t *testing.T) {
	fx := newPRGitFixture(t)
	ctx := context.Background()

	// Concurrent commit + push across 4 tasks without .git/config.lock or packed-refs.lock races.
	const n = 4
	runs := make([]domexec.Run, n)
	cands := make([]domexec.WorkspaceExecution, n)
	for i := 0; i < n; i++ {
		runs[i] = fx.seedTaskRun(t, fmt.Sprintf("task-push-%02d", i), fmt.Sprintf("run-push-%02d", i), nil)
		c, err := fx.manager.Prepare(ctx, runs[i])
		if err != nil {
			t.Fatal(err)
		}
		cands[i] = c
		if err := os.WriteFile(filepath.Join(c.Path, fmt.Sprintf("feature_%d.go", i)), []byte(fmt.Sprintf("package app\n\nconst F%d = %d\n", i, i)), 0o600); err != nil {
			t.Fatal(err)
		}
		// Ignored file must NOT be committed, yet stay intact on disk.
		if err := os.WriteFile(filepath.Join(c.Path, "local.tmp"), []byte("ignored"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	commitResults := make([]CommitPRResult, n)
	pushErrs := make([]error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			res, err := fx.manager.CommitPRCandidate(ctx, cands[idx].ID, runs[idx].TaskID, fmt.Sprintf("feat: add feature %d\n\nCocogem-Task: %s", idx, runs[idx].TaskID), false)
			if err != nil {
				pushErrs[idx] = err
				return
			}
			commitResults[idx] = res
			_, err = fx.manager.PushBranch(ctx, PushRequest{Root: fx.repoRoot, RepoURL: fx.bareDir, Branch: res.BranchName, Head: res.CommitOID})
			pushErrs[idx] = err
		}(i)
	}
	wg.Wait()

	for i := 0; i < n; i++ {
		if pushErrs[i] != nil {
			t.Fatalf("concurrent commit/push[%d] failed: %v", i, pushErrs[i])
		}
		res := commitResults[i]
		if !res.HasChanges || res.CommitCount != 1 || res.IsFollowUp {
			t.Fatalf("commitResults[%d] unexpected: %+v", i, res)
		}
		// Verify gitignore respected and working tree clean.
		status := runGitCmd(t, cands[i].Path, "status", "--porcelain")
		if status != "" {
			t.Fatalf("worktree[%d] not clean after lazy commit: %q", i, status)
		}
		committedFiles := runGitCmd(t, cands[i].Path, "show", "--name-only", "--format=", res.CommitOID)
		if strings.Contains(committedFiles, "local.tmp") {
			t.Fatalf("gitignored file was committed in task %d: %s", i, committedFiles)
		}
		// Verify branch exists on bare remote!
		remoteRef := runGitCmd(t, fx.bareDir, "rev-parse", "--verify", "refs/heads/"+res.BranchName)
		if remoteRef != res.CommitOID {
			t.Fatalf("remote branch %s = %s, want %s", res.BranchName, remoteRef, res.CommitOID)
		}
	}

	// Post-PR rework on task 0 appends a 2nd independent commit (does NOT squash/rewrite).
	if err := os.WriteFile(filepath.Join(cands[0].Path, "feature_0.go"), []byte("package app\n\nconst F0 = 42\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	res2, err := fx.manager.CommitPRCandidate(ctx, cands[0].ID, runs[0].TaskID, "fix: address PR review feedback", true)
	if err != nil {
		t.Fatalf("follow-up CommitPRCandidate failed: %v", err)
	}
	if !res2.HasChanges || !res2.IsFollowUp || res2.CommitCount != 2 {
		t.Fatalf("expected 2nd follow-up commit, got: %+v", res2)
	}
	parent := runGitCmd(t, cands[0].Path, "rev-parse", res2.CommitOID+"^")
	if parent != commitResults[0].CommitOID {
		t.Fatalf("follow-up commit parent = %s, want first commit %s", parent, commitResults[0].CommitOID)
	}

	if _, err := fx.manager.PushBranch(ctx, PushRequest{Root: fx.repoRoot, RepoURL: fx.bareDir, Branch: res2.BranchName, Head: res2.CommitOID, Previous: commitResults[0].CommitOID}); err != nil {
		t.Fatal(err)
	}
	proof := DeliveredCandidate{ExecutionID: cands[0].ID, TaskID: runs[0].TaskID, Root: fx.repoRoot, Branch: res2.BranchName, Head: res2.CommitOID}
	if ok, _, err := fx.manager.CleanupDeliveredPR(ctx, proof); err == nil || ok {
		t.Fatal("active tree removed")
	}
	if err := fx.manager.Finish(ctx, cands[0].ID); err != nil {
		t.Fatal(err)
	}
	if ok, _, err := fx.manager.CleanupDeliveredPR(ctx, proof); err != nil || ok {
		t.Fatalf("ignored private file lost: %t %v", ok, err)
	}
	if err := os.Remove(filepath.Join(cands[0].Path, "local.tmp")); err != nil {
		t.Fatal(err)
	}
	// Even a confirmed merge must keep uncommitted changes.
	if err := os.WriteFile(filepath.Join(cands[0].Path, "uncommitted.txt"), []byte("dirty"), 0o600); err != nil {
		t.Fatal(err)
	}
	proof.Merged = true
	cleanedDirty, _, err := fx.manager.CleanupDeliveredPR(ctx, proof)
	if err != nil {
		t.Fatalf("CleanupDeliveredPR on dirty tree returned error: %v", err)
	}
	if cleanedDirty {
		t.Fatalf("CleanupDeliveredPR must NOT remove dirty worktree")
	}
	_ = os.Remove(filepath.Join(cands[0].Path, "uncommitted.txt"))

	// mark_complete_only cleanup: removes clean worktree, PRESERVES local branch.
	proof.Merged = false
	cleanedMark, deletedMark, err := fx.manager.CleanupDeliveredPR(ctx, proof)
	if err != nil || !cleanedMark || deletedMark {
		t.Fatalf("mark_complete_only cleanup = (%v, %v, %v), want (true, false, nil)", cleanedMark, deletedMark, err)
	}
	if _, err := os.Stat(cands[0].Path); !os.IsNotExist(err) {
		t.Fatalf("worktree directory should have been removed: %s", cands[0].Path)
	}
	if ref := runGitCmd(t, fx.repoRoot, "rev-parse", "--verify", "refs/heads/"+res2.BranchName); ref != res2.CommitOID {
		t.Fatalf("mark_complete_only must preserve local branch %s, got %q", res2.BranchName, ref)
	}

	// Reopening task 0 after cleanup checks out existing unmerged branch with both commits intact!
	if err := fx.db.Write(ctx, func(tx *store.Tx) error {
		task, err := tx.Task(runs[0].TaskID)
		if err != nil {
			return err
		}
		task.PR = &domtask.TaskPRState{
			Status:          domtask.PRStatusOpen,
			BranchName:      res2.BranchName,
			BaseBranch:      "main",
			HeadCommitSHA:   res2.CommitOID,
			PushedCommitSHA: res2.CommitOID,
		}
		return tx.SaveTask(task, task.CurrentRevision)
	}); err != nil {
		t.Fatal(err)
	}
	reopenRun := runs[0]
	reopenRun.ID = "run-reopen-00"
	reopened, err := fx.manager.Prepare(ctx, reopenRun)
	if err != nil {
		t.Fatalf("Prepare after cleanup failed: %v", err)
	}
	reopenedContent, err := os.ReadFile(filepath.Join(reopened.Path, "feature_0.go"))
	if err != nil || !strings.Contains(string(reopenedContent), "F0 = 42") {
		t.Fatalf("reopened worktree did not preserve branch commits: %q, err=%v", string(reopenedContent), err)
	}

	// merge_pr cleanup: removes worktree AND deletes local branch!
	if err := fx.manager.Finish(ctx, reopened.ID); err != nil {
		t.Fatal(err)
	}
	proof.ExecutionID, proof.Merged = reopened.ID, true
	cleanedMerge, deletedMerge, err := fx.manager.CleanupDeliveredPR(ctx, proof)
	if err != nil || !cleanedMerge || !deletedMerge {
		t.Fatalf("merge_pr cleanup = (%v, %v, %v), want (true, true, nil)", cleanedMerge, deletedMerge, err)
	}
	if out := runGitCmd(t, fx.repoRoot, "branch", "--list", res2.BranchName); out != "" {
		t.Fatalf("merge_pr cleanup should delete local branch %s, still found %q", res2.BranchName, out)
	}

	// Ensure fetch window expiry triggers a fresh fetch.
	fx.manager.fetchWindow = 10 * time.Millisecond
	time.Sleep(15 * time.Millisecond)
	fetchedAgain, err := fx.manager.fetchOriginThrottled(ctx, fx.repoRoot)
	if err != nil || !fetchedAgain {
		t.Fatalf("expected fresh fetch after window expiry, got (%v, %v)", fetchedAgain, err)
	}
}
