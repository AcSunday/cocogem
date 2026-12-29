package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/AcSunday/cocogem/internal/codehost"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	toolexec "github.com/AcSunday/cocogem/internal/tool/exec"
	"github.com/AcSunday/cocogem/internal/tool/registry"
	"github.com/AcSunday/cocogem/internal/worktree"
)

func startPRReview(t *testing.T, e *Engine, run domexec.Run, reviewer string) *stepRuntime {
	t.Helper()
	return startPRReviewForAuthor(t, e, run, reviewer, "dev")
}

func startPRReviewForAuthor(t *testing.T, e *Engine, run domexec.Run, reviewer, authorID string) *stepRuntime {
	t.Helper()
	author := domexec.Step{ID: run.ID + "-" + authorID, RunID: run.ID, AgentID: authorID, Role: "engineer", Status: "succeeded"}
	step := domexec.Step{
		ID: domid.NewID(), RunID: run.ID, AgentID: reviewer, Role: "qa", FromStepID: author.ID,
		FromAgentID: author.AgentID, Status: "running", StartedAt: domid.Now(), AttemptCount: 1,
	}
	attempt := domexec.Attempt{ID: domid.NewID(), StepID: step.ID, RunID: run.ID, Number: 1, Status: "running", StartedAt: step.StartedAt}
	if err := e.Store.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveStep(author); err != nil {
			return err
		}
		if err := tx.SaveStep(step); err != nil {
			return err
		}
		return tx.SaveAttempt(attempt)
	}); err != nil {
		t.Fatal(err)
	}
	_, version := e.prepareReviewSnapshotContext(t.Context(), run, step)
	if version.treeOID == "" {
		t.Fatal("missing QA snapshot")
	}
	return &stepRuntime{
		ctx: t.Context(), engine: e, run: run, step: step, agent: domws.Agent{ID: reviewer}, attempt: attempt,
		review: reviewSubject{version: version, digest: "author-message", authorBound: true},
	}
}

func capturePRTest(t *testing.T, x *stepRuntime, command string, exitCode int) {
	t.Helper()
	version := x.engine.prCandidateVersion(t.Context(), x.run)
	receipt := &domconv.TestReceipt{Protocol: "junit", SuiteDigest: domid.ContentDigestString("suite"), Passed: 1, Baseline: version.baseOID}
	if exitCode != 0 {
		receipt.Passed, receipt.Failed = 0, 1
	}
	source := domconv.Source{
		TestReceipt: receipt,
		Kind:        "test", Title: command, Path: ".", CapturedAt: domid.Now(), ExitCode: exitCode,
		SHA256: "stable-workspace-digest", Content: passingGoReport,
	}
	if _, err := x.captureForCall(source, domid.NewID(), version); err != nil {
		t.Fatal(err)
	}
}

func finishPRReview(t *testing.T, x *stepRuntime, verdict, summary string, risk ...*domexec.DeliveryRisk) {
	t.Helper()
	if verdict != "" {
		input := verdictInput{Verdict: verdict, Summary: summary}
		if len(risk) > 0 {
			input.Risk = risk[0]
		}
		if verdict == "changes_requested" {
			input.BlockingIssues = []blockingIssue{{Category: "bug", Location: "service.go", Evidence: "same defect"}}
		} else {
			input.NonBlockingNotes = []string{"NON_BLOCKING_STYLE_NOTE"}
		}
		raw, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := x.submitReviewVerdict(t.Context(), domid.NewID(), raw); err != nil {
			t.Fatal(err)
		}
	}
	if err := x.engine.Store.Write(t.Context(), func(tx *store.Tx) error {
		steps, err := tx.Steps(x.run.ID)
		if err != nil {
			return err
		}
		for _, step := range steps {
			if step.ID != x.step.ID {
				continue
			}
			step.Status = "succeeded"
			if err := tx.SaveStep(step); err != nil {
				return err
			}
			attempt := x.attempt
			attempt.Status, attempt.FinishedAt = "succeeded", domid.Now()
			return tx.SaveAttempt(attempt)
		}
		return store.ErrNotFound
	}); err != nil {
		t.Fatal(err)
	}
}

func prEvidenceFixture(t *testing.T) (*Engine, domexec.Run, *stubPRProvider) {
	t.Helper()
	return prEvidenceWithFiles(t, nil)
}

func prEvidenceWithFiles(t *testing.T, files map[string]string) (*Engine, domexec.Run, *stubPRProvider) {
	t.Helper()
	remote, root := seedPRRemoteRepo(t)
	if len(files) > 0 {
		for name, body := range files {
			if err := os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
		}
		runGitWorkflowTest(t, root, "add", ".")
		runGitWorkflowTest(t, root, "commit", "-m", "test: seed project checks")
		runGitWorkflowTest(t, root, "push", "origin", "main")
	}
	db := openDeliveryStore(t)
	auto := true
	ws := domws.Workspace{
		ID: "ws", Name: "QA", Root: root, BaseBranch: "main", RepoURL: remote, Revision: 1, CreatedAt: domid.Now(),
		PRDeliveryOverride: &domws.PRDeliveryPolicyOverride{AutoPushOnQAPass: &auto},
	}
	task := domtask.Task{
		ID: "task-qa", RootTaskID: "task-qa", WorkspaceID: ws.ID, ThreadID: "thread", CurrentRevision: 1,
		Title: "Check retry", BudgetAccountID: "budget", CollaborationScopeID: "scope",
		Status: "active", CreatedAt: domid.Now(), UpdatedAt: domid.Now(),
	}
	run := domexec.Run{
		ID: "run", WorkspaceID: ws.ID, Workspace: ws, ThreadID: task.ThreadID, TaskID: task.ID,
		Status: "running", WriteBranch: true, TaskRevision: 1, CreatedAt: domid.Now(),
	}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(ws); err != nil {
			return err
		}
		if err := tx.SaveThread(domconv.Thread{ID: task.ThreadID, WorkspaceID: ws.ID, TaskID: task.ID, Revision: 1, UpdatedAt: domid.Now()}); err != nil {
			return err
		}
		if err := tx.InsertTask(task); err != nil {
			return err
		}
		if err := tx.InsertTaskRevision(domtask.TaskRevision{TaskID: task.ID, Revision: 1, Goal: task.Title, Digest: "revision", CreatedAt: domid.Now()}); err != nil {
			return err
		}
		return tx.InsertBudgetAccount(domtask.BudgetAccount{ID: task.BudgetAccountID, RootTaskID: task.ID, Revision: 1, Policy: domtask.DefaultBudgetPolicy(), UpdatedAt: domid.Now()})
	}); err != nil {
		t.Fatal(err)
	}
	provider := &stubPRProvider{}
	e := &Engine{Store: db, Executions: worktree.New(db, t.TempDir(), "qa"), PRProviderFactory: func(domws.Workspace) codehost.ChangeRequestProvider { return provider }}
	candidate, err := e.Executions.Prepare(t.Context(), run)
	if err != nil {
		t.Fatal(err)
	}
	run.ExecutionRef, run.ExecutionRoot = candidate.ID, candidate.Path
	if err := db.Write(t.Context(), func(tx *store.Tx) error { return tx.InsertRun(run, "first", "first") }); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(candidate.Path, "change.md"), []byte("version A\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return e, run, provider
}

func readTaskPR(t *testing.T, e *Engine, run domexec.Run) *domtask.TaskPRState {
	t.Helper()
	var task domtask.Task
	if err := e.Store.Read(t.Context(), func(tx *store.Tx) error {
		var err error
		task, err = tx.Task(run.TaskID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return task.PR
}

func TestPRRequiredReviewsAcrossReworkAndRetries(t *testing.T) {
	e, run, provider := prEvidenceFixture(t)
	ctx := t.Context()
	finishPRReview(t, startPRReview(t, e, run, "alice"), "changes_requested", "first rejection")
	finishPRReview(t, startPRReview(t, e, run, "bob"), "changes_requested", "duplicate issue")
	finishPRReview(t, startPRReview(t, e, run, "chris"), "approved", "version A only")
	e.finalizePRDelivery(ctx, run)
	if got := readTaskPR(t, e, run); got != nil || len(provider.createCalls) != 0 {
		t.Fatalf("third reviewer concealed duplicate rejections: %+v", got)
	}
	retry := run
	retry.ID, retry.CreatedAt, retry.Input.RetryOfRunID = "retry", domid.Now(), run.ID
	if err := e.Store.Write(ctx, func(tx *store.Tx) error {
		run.Status = "failed"
		if err := tx.SaveRun(run); err != nil {
			return err
		}
		return tx.InsertRun(retry, "retry", "retry")
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(run.ExecutionRoot, "change.md"), []byte("version B\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	first := startPRReview(t, e, retry, "alice")
	capturePRTest(t, first, "go test ./...", 0)
	finishPRReview(t, first, "approved", "alice verified B")
	e.finalizePRDelivery(ctx, retry)
	if got := readTaskPR(t, e, retry); got != nil || len(provider.createCalls) != 0 {
		t.Fatalf("retry forgot bob's unresolved rejection: %+v", got)
	}
	finishPRReview(t, startPRReview(t, e, retry, "bob"), "approved", "bob verified B")
	e.finalizePRDelivery(ctx, retry)
	stale := readTaskPR(t, e, retry)
	if stale == nil || stale.Draft == nil || stale.Draft.QAVerdict != "" || len(provider.createCalls) != 0 {
		t.Fatalf("version A approval carried over to B: %+v", stale)
	}
	finishPRReview(t, startPRReview(t, e, retry, "chris"), "approved", "chris verified B")
	e.finalizePRDelivery(ctx, retry)
	pr := readTaskPR(t, e, retry)
	if pr == nil || len(provider.createCalls) != 0 || pr.PushedCommitSHA != "" || pr.Verification == nil ||
		pr.Verification.VerifiedHeadSHA != pr.HeadCommitSHA || !pr.Verification.IndependentTestsPassed ||
		!slices.Equal(pr.Verification.ReviewerIDs, []string{"alice", "bob", "chris"}) {
		t.Fatalf("unanimous retest must verify the head without reviving legacy push authority: %+v", pr)
	}
	if summary := pr.Draft.QAVerdict; !strings.Contains(summary, "alice verified B") || !strings.Contains(summary, "bob verified B") ||
		!strings.Contains(summary, "chris verified B") || strings.Contains(pr.Draft.Body, "version A only") {
		t.Fatalf("draft summaries mixed versions: %q", summary)
	}
	finishPRReview(t, startPRReview(t, e, retry, "bob"), "changes_requested", "new regression")
	e.finalizePRDelivery(ctx, retry)
	if got := readTaskPR(t, e, retry); got.Verification != nil || len(provider.updateCalls) != 0 {
		t.Fatalf("rejected recheck left automatic delivery eligible: %+v", got)
	}
}

func TestAutomaticPushRequiresCurrentReviewAndTestProof(t *testing.T) {
	for _, name := range []string{"no reviewer", "missing verdict", "no test", "failed rerun", "changed during review", "changed after review", "stale tests"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, run, provider := prEvidenceFixture(t)
			change := func() {
				t.Helper()
				if err := os.WriteFile(filepath.Join(run.ExecutionRoot, "change.md"), []byte("changed\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if name != "no reviewer" {
				check := startPRReview(t, e, run, "alice")
				if name != "no test" {
					capturePRTest(t, check, "go test ./...", 0)
				}
				if name == "failed rerun" {
					capturePRTest(t, check, "go test ./...", 1)
				}
				if name == "changed during review" {
					change()
				}
				finishPRReview(t, check, "approved", "verified initial version")
				switch name {
				case "changed after review":
					change()
				case "missing verdict":
					finishPRReview(t, startPRReview(t, e, run, "bob"), "", "")
				case "stale tests":
					change()
					finishPRReview(t, startPRReview(t, e, run, "alice"), "approved", "reviewed new version")
				}
			}
			e.finalizePRDelivery(t.Context(), run)
			pr := readTaskPR(t, e, run)
			if pr == nil || pr.Status != domtask.PRStatusDraftReady || pr.PushedCommitSHA != "" || len(provider.createCalls) != 0 || pr.Verification.IndependentTestsPassed {
				t.Fatalf("expected local-only draft: %+v", pr)
			}
			if name == "failed rerun" || strings.HasPrefix(name, "changed") || name == "stale tests" {
				if len(pr.Draft.Tests) > 0 || strings.Contains(pr.Draft.Body, "go test") {
					t.Fatalf("stale test cited in draft: %+v", pr.Draft)
				}
			}
			if name == "missing verdict" || strings.HasPrefix(name, "changed") {
				if pr.Draft.QAVerdict != "" || pr.Verification.VerifiedHeadSHA != "" {
					t.Fatalf("partial approval cited: %+v", pr.Draft)
				}
			}
			branches := runGitWorkflowTest(t, run.Workspace.RepoURL, "branch", "--list", "cocogem/*")
			if branches != "" {
				t.Fatalf("pushed branches without evidence: %s", branches)
			}
		})
	}
}

func TestPRRetryKeepsReviewScopeAndReworkLimit(t *testing.T) {
	e, run, _ := prEvidenceFixture(t)
	first := startPRReview(t, e, run, "alice")
	finishPRReview(t, first, "changes_requested", "first rejection")
	retry := run
	retry.ID, retry.CreatedAt, retry.Input.RetryOfRunID = "retry", domid.Now(), run.ID
	retry.Agents = []domws.Agent{{ID: "dev"}, {ID: "alice"}}
	if err := e.Store.Write(t.Context(), func(tx *store.Tx) error {
		run.Status = "failed"
		if err := tx.SaveRun(run); err != nil {
			return err
		}
		return tx.InsertRun(retry, "retry", "retry")
	}); err != nil {
		t.Fatal(err)
	}
	second := startPRReview(t, e, retry, "alice")
	if err := e.Store.Read(t.Context(), func(tx *store.Tx) error {
		rounds, issues, summary := reviewConvergenceContext(tx, retry, second.step)
		if rounds != 1 || len(issues) != 1 || issues[0].Evidence != "same defect" || summary != "first rejection" {
			t.Errorf("retry lost the prior review scope: %d, %+v, %q", rounds, issues, summary)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	payload := json.RawMessage(`{"verdict":"changes_requested","summary":"still broken","blocking_issues":[{"category":"bug","location":"service.go","evidence":"same defect"}]}`)
	if _, err := second.submitReviewVerdict(t.Context(), domid.NewID(), payload); err != nil {
		t.Fatal(err)
	}
	_, err := e.submitHandoff(t.Context(), retry, second.step, collaborationJSON(t, handoffInput{
		RequestID: "another-fix", TargetAgentID: "dev", Task: "repair again", Role: "engineer", Mode: "relay",
	}))
	if err == nil || !strings.Contains(err.Error(), "rework limit reached (2/2") {
		t.Fatalf("retry bypassed the rework limit: %v", err)
	}
}

func TestPRReviewerWhoEditedNeedsAnotherMemberToVerify(t *testing.T) {
	e, run, provider := prEvidenceFixture(t)
	ctx := t.Context()
	writer := startPRReview(t, e, run, "alice")
	if err := os.WriteFile(filepath.Join(run.ExecutionRoot, "service_test.go"), []byte("package service\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.capture(domconv.Source{Kind: "diff", Title: "service_test.go", Path: "service_test.go", CapturedAt: domid.Now()}); err != nil {
		t.Fatal(err)
	}
	finishPRReview(t, writer, "changes_requested", "added regression test")
	recheck := startPRReview(t, e, run, "alice")
	capturePRTest(t, recheck, "go test ./...", 0)
	finishPRReview(t, recheck, "approved", "writer's own check")
	e.finalizePRDelivery(ctx, run)
	if pr := readTaskPR(t, e, run); pr == nil || len(provider.createCalls) != 0 || pr.Verification.IndependentTestsPassed || pr.Draft.QAVerdict != "" {
		t.Fatalf("writer counted as independent after a new attempt: %+v", pr)
	}
	finishPRReview(t, startPRReview(t, e, run, "bob"), "approved", "another opinion")
	e.finalizePRDelivery(ctx, run)
	if pr := readTaskPR(t, e, run); pr == nil || len(provider.createCalls) != 0 || pr.Verification.IndependentTestsPassed {
		t.Fatalf("verdict alone converted the writer's test: %+v", pr)
	}
	independent := startPRReview(t, e, run, "bob")
	capturePRTest(t, independent, "go test ./...", 0)
	finishPRReview(t, independent, "approved", "independent retest")
	e.finalizePRDelivery(ctx, run)
	if pr := readTaskPR(t, e, run); pr == nil || len(provider.createCalls) != 0 || !pr.Verification.IndependentTestsPassed || pr.Draft.QAVerdict != "independent retest" {
		t.Fatalf("independent retest failed to unblock the PR: %+v", pr)
	}
}

func currentPRFacts(t *testing.T, e *Engine, run domexec.Run) prReviewFacts {
	t.Helper()
	version := e.prCandidateVersion(t.Context(), run)
	var facts prReviewFacts
	if err := e.Store.Read(t.Context(), func(tx *store.Tx) error {
		var err error
		facts, err = collectRunPRFacts(tx, run, version.treeOID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return facts
}

func TestPRApprovalCannotClearAnotherAuthorsRejection(t *testing.T) {
	e, run, _ := prEvidenceFixture(t)
	finishPRReview(t, startPRReview(t, e, run, "alice"), "changes_requested", "first author needs a fix")
	other := startPRReviewForAuthor(t, e, run, "alice", "other")
	capturePRTest(t, other, "go test ./...", 0)
	finishPRReview(t, other, "approved", "second author looks good")
	if f := currentPRFacts(t, e, run); f.Approved || !f.Rejected || f.IndependentTestsPassed {
		t.Fatalf("an unrelated approval hid the first rejection: %+v", f)
	}
	finishPRReview(t, startPRReview(t, e, run, "alice"), "approved", "first author fixed it")
	if f := currentPRFacts(t, e, run); !f.Approved || f.Rejected || !f.IndependentTestsPassed || !slices.Equal(f.ReviewerIDs, []string{"alice"}) {
		t.Fatalf("both scopes were rechecked by one person: %+v", f)
	}
}

func TestPRConvergenceUsesLatestSubmittedRejection(t *testing.T) {
	e, run, _ := prEvidenceFixture(t)
	first := startPRReview(t, e, run, "alice")
	second := startPRReview(t, e, run, "alice")
	finishPRReview(t, second, "changes_requested", "earlier report")
	finishPRReview(t, first, "changes_requested", "latest report")
	recheck := startPRReview(t, e, run, "alice")
	if err := e.Store.Read(t.Context(), func(tx *store.Tx) error {
		rounds, issues, summary := reviewConvergenceContext(tx, run, recheck.step)
		if rounds != 2 || len(issues) != 1 || summary != "latest report" {
			t.Errorf("recheck has stale context: %d, %+v, %q", rounds, issues, summary)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestPRDeliveryCannotReuseChecksAfterUpstreamChange(t *testing.T) {
	e, run, provider := prEvidenceFixture(t)
	check := startPRReview(t, e, run, "alice")
	capturePRTest(t, check, "go test ./...", 0)
	finishPRReview(t, check, "approved", "checked original inputs")
	next := run
	next.ID, next.CreatedAt = "revalidation", domid.Now()
	next.EvaluationGeneration++
	if err := e.Store.Write(t.Context(), func(tx *store.Tx) error {
		task, err := tx.Task(run.TaskID)
		if err != nil {
			return err
		}
		task.EvaluationGeneration++
		task.EvaluationStatus = "needs_revalidation"
		return tx.SaveTask(task, task.CurrentRevision)
	}); err != nil {
		t.Fatal(err)
	}
	e.finalizePRDelivery(t.Context(), run)
	if got := readTaskPR(t, e, run); got != nil || len(provider.createCalls) != 0 {
		t.Errorf("invalidated run prepared a PR: %+v", got)
	}
	if err := e.Store.Write(t.Context(), func(tx *store.Tx) error {
		run.Status = "succeeded"
		if err := tx.SaveRun(run); err != nil {
			return err
		}
		return tx.InsertRun(next, next.ID, next.ID)
	}); err != nil {
		t.Fatal(err)
	}
	if f := currentPRFacts(t, e, next); f.Approved || f.TestsPassed || f.IndependentTestsPassed {
		t.Errorf("previous checks authorized new inputs: %+v", f)
	}
	fresh := startPRReview(t, e, next, "alice")
	capturePRTest(t, fresh, "go test ./...", 0)
	finishPRReview(t, fresh, "approved", "checked updated inputs")
	if f := currentPRFacts(t, e, next); !f.Approved || !f.IndependentTestsPassed {
		t.Errorf("fresh verification was lost: %+v", f)
	}
}

func TestPRCommandEditsNeedAnotherIndependentReviewer(t *testing.T) {
	for _, timing := range []string{"before verdict", "after verdict", "no verdict", "missing initial snapshot"} {
		t.Run(timing, func(t *testing.T) {
			checkPRCommandEdit(t, timing)
		})
	}
}

func checkPRCommandEdit(t *testing.T, timing string) {
	e, run, _ := prEvidenceFixture(t)
	command := func(x *stepRuntime, raw string) {
		t.Helper()
		_, err := toolexec.ExecuteCommand(t.Context(), json.RawMessage(raw), registry.Scope{
			WorkDir: run.ExecutionRoot, ExecutionMode: domperm.ExecutionFullAccess, Capture: x.capture,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	writer := startPRReview(t, e, run, "alice")
	if timing == "missing initial snapshot" {
		writer.review.version = prCandidateVersion{}
	}
	if timing == "after verdict" {
		if _, err := writer.submitReviewVerdict(t.Context(), domid.NewID(), json.RawMessage(`{"verdict":"approved","summary":"initial version"}`)); err != nil {
			t.Fatal(err)
		}
	}
	command(writer, `{"argv":["touch","reviewer-change.txt"]}`)
	if timing == "before verdict" || timing == "missing initial snapshot" {
		finishPRReview(t, writer, "changes_requested", "added a regression case")
	} else {
		finishPRReview(t, writer, "", "")
	}
	again := startPRReview(t, e, run, "alice")
	capturePRTest(t, again, "go test ./...", 0)
	finishPRReview(t, again, "approved", "rechecked the case")
	if f := currentPRFacts(t, e, run); f.Approved || f.IndependentTestsPassed {
		t.Errorf("reviewer verified own command edit: %+v", f)
	}
	other := startPRReview(t, e, run, "bob")
	command(other, `{"argv":["pwd"]}`)
	capturePRTest(t, other, "go test ./...", 0)
	finishPRReview(t, other, "approved", "independent check")
	if f := currentPRFacts(t, e, run); !f.IndependentTestsPassed || f.Summary != "independent check" {
		t.Errorf("a non-editing command should preserve independence: %+v", f)
	}
}
