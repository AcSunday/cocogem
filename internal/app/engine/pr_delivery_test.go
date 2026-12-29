package engine

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/AcSunday/cocogem/internal/codehost"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/worktree"
)

type stubPRProvider struct {
	mu          sync.Mutex
	autoReady   bool
	mergeReason codehost.MergeReason
	onInspect   func()
	remoteHead  string
	mergedHead  string
	kind        codehost.Kind
	createCalls []codehost.CreateRequest
	updateCalls []codehost.UpdateRequest
	commentReqs []codehost.CommentRequest
	mergeCalls  []codehost.MergeRequest
	createErr   error
	updateErr   error
	mergeErr    error
	nextNumber  int
}

func (p *stubPRProvider) Kind() codehost.Kind {
	if p.kind != "" {
		return p.kind
	}
	return codehost.KindGitHub
}
func (p *stubPRProvider) Detect(string) bool { return true }
func (p *stubPRProvider) CheckAuth(context.Context, string, string) (codehost.AuthStatus, error) {
	return codehost.AuthStatus{Authenticated: true}, nil
}
func (p *stubPRProvider) FindOpen(context.Context, string, string, string) (*codehost.ChangeRequest, error) {
	return nil, nil
}
func (p *stubPRProvider) Create(_ context.Context, req codehost.CreateRequest) (codehost.ChangeRequest, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.createCalls = append(p.createCalls, req)
	if p.createErr != nil {
		return codehost.ChangeRequest{}, p.createErr
	}
	num := p.nextNumber
	if num == 0 {
		num = 42
	}
	state := domtask.PRStatusOpen
	if req.Draft {
		state = domtask.PRStatusDraft
	}
	return codehost.ChangeRequest{
		Number: num,
		URL:    "https://github.com/org/repo/pull/" + itoa(num),
		State:  state,
		Title:  req.Title,
	}, nil
}
func (p *stubPRProvider) Update(_ context.Context, req codehost.UpdateRequest) (codehost.ChangeRequest, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.updateCalls = append(p.updateCalls, req)
	if p.updateErr != nil {
		return codehost.ChangeRequest{}, p.updateErr
	}
	state := domtask.PRStatusOpen
	if req.Draft {
		state = domtask.PRStatusDraft
	}
	return codehost.ChangeRequest{
		Number: req.Number,
		URL:    req.URL,
		State:  state,
		Title:  req.Title,
	}, nil
}
func (p *stubPRProvider) Comment(_ context.Context, req codehost.CommentRequest) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.commentReqs = append(p.commentReqs, req)
	return nil
}
func (p *stubPRProvider) Inspect(_ context.Context, req codehost.MergeRequest) (codehost.MergeInspection, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.onInspect != nil {
		p.onInspect()
	}
	head := req.ExpectedHeadSHA
	if p.remoteHead != "" {
		head = p.remoteHead
	}
	base := req.ExpectedBaseSHA
	if base == "" {
		base = strings.Repeat("b", 40)
	}
	state := domtask.PRStatusOpen
	if p.mergedHead == head {
		state = domtask.PRStatusMerged
	}
	return codehost.MergeInspection{
		AutoMergeReady: p.autoReady, Reason: p.mergeReason,
		ChangeRequest: codehost.ChangeRequest{Number: req.Number, URL: req.URL, State: state},
		HeadSHA:       head, BaseSHA: base, HeadBranch: req.HeadBranch, BaseBranch: req.BaseBranch,
	}, nil
}

func (p *stubPRProvider) Merge(_ context.Context, req codehost.MergeRequest) (codehost.ChangeRequest, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.mergeCalls = append(p.mergeCalls, req)
	if p.mergeErr != nil {
		return codehost.ChangeRequest{}, p.mergeErr
	}
	p.mergedHead = req.ExpectedHeadSHA
	return codehost.ChangeRequest{
		Number: req.Number,
		URL:    req.URL,
		State:  domtask.PRStatusMerged,
	}, nil
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits [20]byte
	i := len(digits)
	for n > 0 {
		i--
		digits[i] = byte('0' + n%10)
		n /= 10
	}
	return string(digits[i:])
}

func TestDeliveryToolMountingAndPromptZeroOverhead(t *testing.T) {
	prWS := domws.Workspace{ID: "ws-pr", Root: "/tmp/repo", RepoURL: "https://github.com/org/repo.git"}
	localWS := domws.Workspace{ID: "ws-local", Root: "/tmp/repo"}

	cases := []struct {
		name      string
		run       domexec.Run
		step      domexec.Step
		wantMount bool
	}{
		{
			name:      "PR-mode writable code task step mounts submit_delivery",
			run:       domexec.Run{TaskID: "task-1", WriteBranch: true, Workspace: prWS},
			step:      domexec.Step{Kind: "member", ReadOnly: false},
			wantMount: true,
		},
		{
			name:      "unpromoted single chat (TaskID empty) does NOT mount",
			run:       domexec.Run{TaskID: "", WriteBranch: true, Workspace: prWS},
			step:      domexec.Step{Kind: "member", ReadOnly: false},
			wantMount: false,
		},
		{
			name:      "pure local project (RepoURL empty) does NOT mount",
			run:       domexec.Run{TaskID: "task-1", WriteBranch: true, Workspace: localWS},
			step:      domexec.Step{Kind: "member", ReadOnly: false},
			wantMount: false,
		},
		{
			name:      "PlanOnly (!WriteBranch) does NOT mount",
			run:       domexec.Run{TaskID: "task-1", WriteBranch: false, Workspace: prWS},
			step:      domexec.Step{Kind: "member", ReadOnly: false},
			wantMount: false,
		},
		{
			name:      "ReadOnly step does NOT mount",
			run:       domexec.Run{TaskID: "task-1", WriteBranch: true, Workspace: prWS},
			step:      domexec.Step{Kind: "member", ReadOnly: true},
			wantMount: false,
		},
		{
			name:      "independent QA/review step does NOT mount",
			run:       domexec.Run{TaskID: "task-1", WriteBranch: true, Workspace: prWS},
			step:      domexec.Step{Kind: "member", Role: "qa", ReadOnly: false},
			wantMount: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tools := deliveryTools(tc.run, tc.step)
			mounted := len(tools) == 1 && tools[0].Name == "submit_delivery"
			if mounted != tc.wantMount {
				t.Fatalf("deliveryTools mounted = %v, want %v", mounted, tc.wantMount)
			}
			if mounted {
				raw, _ := json.Marshal(tools[0].Schema)
				if !strings.Contains(string(raw), `"additionalProperties":false`) {
					t.Errorf("submit_delivery schema must enforce additionalProperties:false, got %s", string(raw))
				}
			}
		})
	}
}

func TestSubmitDeliveryHardValidationNoTruncation(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	run := domexec.Run{
		ID:          "run-val",
		WorkspaceID: "ws-1",
		ThreadID:    "th-1",
		TaskID:      "task-val",
		Status:      "running",
		WriteBranch: true,
		Workspace:   domws.Workspace{ID: "ws-1", Name: "test", Root: "/tmp/repo", RepoURL: "https://github.com/org/repo.git", Revision: 1, CreatedAt: domid.Now()},
		CreatedAt:   domid.Now(),
	}
	if err := db.Write(context.Background(), func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(run.Workspace); err != nil {
			return err
		}
		if err := tx.SaveThread(domconv.Thread{ID: run.ThreadID, WorkspaceID: run.WorkspaceID, Revision: 1, UpdatedAt: domid.Now()}); err != nil {
			return err
		}
		return tx.InsertRun(run, "req-val", "hash-val")
	}); err != nil {
		t.Fatal(err)
	}
	e := &Engine{Store: db}
	step := domexec.Step{ID: "step-1", RunID: run.ID, AgentID: "agent-dev"}

	invoke := func(payload map[string]any) (bool, string) {
		raw, _ := json.Marshal(payload)
		_, err := e.submitDelivery(context.Background(), run, step, json.RawMessage(raw))
		if err != nil {
			return false, err.Error()
		}
		return true, ""
	}

	// 1. Missing commit_subject
	if ok, msg := invoke(map[string]any{
		"summary_bullets": []string{"Added feature"},
	}); ok || !strings.Contains(msg, "commit_subject is required") {
		t.Fatalf("missing subject: ok=%v msg=%q", ok, msg)
	}

	// 2. Subject with newline
	if ok, msg := invoke(map[string]any{
		"commit_subject":  "feat: line1\nline2",
		"summary_bullets": []string{"Added feature"},
	}); ok || !strings.Contains(msg, "single-line") {
		t.Fatalf("newline subject: ok=%v msg=%q", ok, msg)
	}

	// 3. Subject > 72 chars returns exact length (got 96), never truncates
	subject96 := "feat: " + strings.Repeat("a", 90)
	if ok, msg := invoke(map[string]any{
		"commit_subject":  subject96,
		"summary_bullets": []string{"Added feature"},
	}); ok || !strings.Contains(msg, "<= 72") || !strings.Contains(msg, "(got 96)") {
		t.Fatalf("overlong subject: ok=%v msg=%q", ok, msg)
	}

	// 4. Missing summary_bullets
	if ok, msg := invoke(map[string]any{
		"commit_subject":  "feat: concise subject",
		"summary_bullets": []string{},
	}); ok || !strings.Contains(msg, "summary_bullets") {
		t.Fatalf("empty bullets: ok=%v msg=%q", ok, msg)
	}

	// 5. > 5 summary_bullets returns exact count (got 6)
	if ok, msg := invoke(map[string]any{
		"commit_subject":  "feat: concise subject",
		"summary_bullets": []string{"a", "b", "c", "d", "e", "f"},
	}); ok || !strings.Contains(msg, "at most 5") || !strings.Contains(msg, "(got 6)") {
		t.Fatalf("too many bullets: ok=%v msg=%q", ok, msg)
	}

	// 6. Bullet > 120 chars returns exact length (got 135)
	if ok, msg := invoke(map[string]any{
		"commit_subject":  "feat: concise subject",
		"summary_bullets": []string{strings.Repeat("b", 135)},
	}); ok || !strings.Contains(msg, "<= 120") || !strings.Contains(msg, "(got 135)") {
		t.Fatalf("overlong bullet: ok=%v msg=%q", ok, msg)
	}

	// 7. > 3 risks returns exact count (got 4)
	if ok, msg := invoke(map[string]any{
		"commit_subject":  "feat: concise subject",
		"summary_bullets": []string{"Added clean PR workflow"},
		"risks":           []string{"r1", "r2", "r3", "r4"},
	}); ok || !strings.Contains(msg, "at most 3") || !strings.Contains(msg, "(got 4)") {
		t.Fatalf("too many risks: ok=%v msg=%q", ok, msg)
	}

	// 8. Valid structured delivery succeeds and persists on the run
	ok, msg := invoke(map[string]any{
		"commit_subject":  "feat(pr): add lazy task branch delivery",
		"summary_bullets": []string{"Derive clean detached worktree from origin/main", "Add submit_delivery hard validation"},
		"risks":           []string{"Requires local gh CLI login for GitHub auto-PR"},
	})
	if !ok || msg != "" {
		t.Fatalf("valid submit_delivery failed: ok=%v msg=%q", ok, msg)
	}
	var saved domexec.Run
	if err := db.Read(context.Background(), func(tx *store.Tx) error {
		var rErr error
		saved, rErr = tx.Run(run.ID)
		return rErr
	}); err != nil {
		t.Fatal(err)
	}
	if saved.StructuredDelivery == nil || saved.StructuredDelivery.CommitSubject != "feat(pr): add lazy task branch delivery" {
		t.Fatalf("persisted StructuredDelivery mismatch: %+v", saved.StructuredDelivery)
	}

	for _, tc := range []struct {
		limit string
		ok    bool
	}{{"pr_only", true}, {"policy", false}, {"manual", true}, {"", false}, {"pr_only", false}, {"manual", true}} {
		payload := map[string]any{"commit_subject": "fix(pr): update delivery", "summary_bullets": []string{"Update the candidate."}}
		if tc.limit != "" {
			r := verifiedRisk("change")
			r.Limit = tc.limit
			payload["risk"] = r
		}
		if ok, msg := invoke(payload); ok != tc.ok {
			t.Fatalf("replacement limit %q accepted=%t: %s", tc.limit, ok, msg)
		}
	}
}

func TestAssemblePRDraftFactsFallbackAndUserEditedPreservation(t *testing.T) {
	task := domtask.Task{ID: "task-12345678", Title: "实现 PR 交付闭环"}
	rev := domtask.TaskRevision{TaskID: task.ID, Revision: 1, Goal: "实现完整 PR 工作流"}
	delivery := &domexec.StructuredDelivery{
		CommitSubject:  "feat(pr): add structured PR delivery",
		SummaryBullets: []string{"Isolate PR worktree from dirty main dir", "Assemble zero-noise PR draft"},
		Risks:          []string{"Custom hook relies on local executable PATH"},
	}

	// 1. Structured assembly includes passing tests, final QA summary, folded details.
	draft := AssemblePRDraft(
		task, rev, delivery,
		[]string{"go test -race ./internal/execution/..."},
		"Verified concurrent worktrees and clean single commit.",
		" internal/execution/pr_worktree.go | 420 ++++++++++++++++++++\n 1 file changed, 420 insertions(+)",
		[]string{"internal/execution/pr_worktree.go"},
		nil,
		true,
		nil,
	)
	if draft.Title != "feat(pr): add structured PR delivery" || !draft.Draft || draft.FallbackUsed {
		t.Fatalf("unexpected draft metadata: %+v", draft)
	}
	for _, want := range []string{
		"## Summary",
		"- Isolate PR worktree from dirty main dir",
		"## Verification",
		"`go test -race ./internal/execution/...`",
		"Verified concurrent worktrees and clean single commit.",
		"## Risks & Focus",
		"<details>",
		"Cocogem-Task: task-12345678",
		"internal/execution/pr_worktree.go | 420",
	} {
		if !strings.Contains(draft.Body, want) {
			t.Errorf("PR draft body missing %q:\n%s", want, draft.Body)
		}
	}

	// 2. Fallback template when submit_delivery was never called: pure objective facts only.
	fallback := AssemblePRDraft(
		task, rev, nil,
		nil, "", " app.go | 5 +++++\n 1 file changed, 5 insertions(+)",
		[]string{"app.go"}, nil, false, nil,
	)
	if !fallback.FallbackUsed || !strings.Contains(fallback.Title, "实现 PR 交付闭环") || !strings.Contains(fallback.Body, "Cocogem-Task: task-12345678") {
		t.Fatalf("unexpected fallback draft: %+v", fallback)
	}

	// 3. User-edited draft title/body/draft flag are preserved across re-assembly.
	edited := &domtask.TaskPRDraft{
		Title:      "custom user title",
		Body:       "custom user body",
		Draft:      false,
		UserEdited: true,
	}
	preserved := AssemblePRDraft(task, rev, delivery, nil, "", "diffstat", nil, nil, true, edited)
	if preserved.Title != "custom user title" || preserved.Body != "custom user body" || preserved.Draft != false || !preserved.UserEdited {
		t.Fatalf("user-edited PR draft was overwritten: %+v", preserved)
	}
}

func runGitWorkflowTest(t *testing.T, dir string, args ...string) string {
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
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func TestPRWorkflowEndToEndFirstPRReworkReuseAndGracefulDegradation(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary unavailable")
	}
	base := t.TempDir()
	bareDir := filepath.Join(base, "origin.git")
	if err := os.MkdirAll(bareDir, 0o700); err != nil {
		t.Fatal(err)
	}
	runGitWorkflowTest(t, bareDir, "init", "--bare", "--initial-branch=main")
	repoRoot := filepath.Join(base, "repo")
	runGitWorkflowTest(t, base, "clone", bareDir, repoRoot)
	runGitWorkflowTest(t, repoRoot, "config", "user.name", "Cocogem Test")
	runGitWorkflowTest(t, repoRoot, "config", "user.email", "test@cocogem.local")
	if err := os.WriteFile(filepath.Join(repoRoot, "service.go"), []byte("package svc\n\nfunc Name() string { return \"v1\" }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGitWorkflowTest(t, repoRoot, "add", "service.go")
	runGitWorkflowTest(t, repoRoot, "commit", "-m", "chore: init")
	runGitWorkflowTest(t, repoRoot, "push", "-u", "origin", "main")
	runGitWorkflowTest(t, bareDir, "symbolic-ref", "HEAD", "refs/heads/main")
	runGitWorkflowTest(t, repoRoot, "remote", "set-head", "origin", "main")

	db, err := store.Open(filepath.Join(base, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	mgr := worktree.New(db, filepath.Join(base, "executions"), "owner-wf")
	provider := &stubPRProvider{kind: codehost.KindGitHub, nextNumber: 42}
	engine := &Engine{
		Store:      db,
		Executions: mgr,
		PRProviderFactory: func(ws domws.Workspace) codehost.ChangeRequestProvider {
			return provider
		},
	}

	ctx := context.Background()
	ws := domws.Workspace{
		ID:         "ws-wf",
		Name:       "Repo",
		Root:       repoRoot,
		RepoURL:    bareDir,
		BaseBranch: "main",
		PRProvider: domws.PRProviderGitHub,
		Revision:   1,
		CreatedAt:  domid.Now(),
	}
	th := domconv.Thread{ID: "th-wf", WorkspaceID: ws.ID, TaskID: "task-wf-1", Revision: 1, UpdatedAt: domid.Now()}
	task := domtask.Task{
		ID:                   "task-wf-1",
		WorkspaceID:          ws.ID,
		ThreadID:             th.ID,
		RootTaskID:           "task-wf-1",
		Title:                "升级服务版本号",
		BudgetAccountID:      "budget-wf-1",
		CollaborationScopeID: "scope-wf-1",
		CurrentRevision:      1,
		Status:               "active",
		CreatedAt:            domid.Now(),
		UpdatedAt:            domid.Now(),
	}
	rev := domtask.TaskRevision{TaskID: task.ID, Revision: 1, Goal: "升级服务版本号至 v2", Digest: "d1", CreatedAt: domid.Now()}
	if err := db.Write(ctx, func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(ws); err != nil {
			return err
		}
		if err := tx.SaveThread(th); err != nil {
			return err
		}
		if err := tx.InsertTask(task); err != nil {
			return err
		}
		if err := tx.InsertTaskRevision(rev); err != nil {
			return err
		}
		return tx.InsertBudgetAccount(domtask.BudgetAccount{ID: task.BudgetAccountID, RootTaskID: task.ID, Revision: 1, Policy: domtask.DefaultBudgetPolicy(), UpdatedAt: domid.Now()})
	}); err != nil {
		t.Fatal(err)
	}

	// --- Run 1: dev edits -> QA changes_requested (snapshot 1) -> rework -> QA approved (snapshot 2) -> finalizePRDelivery ---
	run1 := domexec.Run{
		ID:          "run-wf-1",
		WorkspaceID: ws.ID,
		ThreadID:    th.ID,
		TaskID:      task.ID,
		Status:      "running",
		WriteBranch: true,
		Workspace:   ws,
		CreatedAt:   domid.Now(),
	}
	cand1, err := mgr.Prepare(ctx, run1)
	if err != nil {
		t.Fatal(err)
	}
	run1.ExecutionRef, run1.ExecutionRoot, run1.TaskRevision = cand1.ID, cand1.Path, 1
	if err := db.Write(ctx, func(tx *store.Tx) error {
		return tx.InsertRun(run1, "req-r1", "hash-r1")
	}); err != nil {
		t.Fatal(err)
	}

	// Simulate dev round 1 & QA snapshot 1, then rework round 2 & QA snapshot 2.
	_ = os.WriteFile(filepath.Join(cand1.Path, "service.go"), []byte("package svc\n\nfunc Name() string { return \"v2-draft\" }\n"), 0o600)
	v1, err := mgr.RecordPRSnapshot(ctx, cand1.ID)
	if err != nil {
		t.Fatal(err)
	}
	if v1 == nil || v1.Path != cand1.Path {
		t.Fatalf("round 1 snapshot = %+v, want candidate path %q", v1, cand1.Path)
	}
	round1 := startPRReview(t, engine, run1, "qa")
	capturePRTest(t, round1, "go test ./broken", 1)
	finishPRReview(t, round1, "changes_requested", "NOISY_REJECT_ROUND_1_SHOULD_NOT_APPEAR")
	qaCtx1 := engine.buildQASnapshotContext(ctx, v1)
	if !strings.Contains(qaCtx1, "shared candidate worktree") {
		t.Fatalf("expected round 1 QA context to reference shared candidate worktree, got:\n%s", qaCtx1)
	}
	_ = os.WriteFile(filepath.Join(cand1.Path, "service.go"), []byte("package svc\n\nfunc Name() string { return \"v2\" }\n"), 0o600)
	v2, err := mgr.RecordPRSnapshot(ctx, cand1.ID)
	if err != nil {
		t.Fatal(err)
	}
	if v2 == nil || v2.Path != cand1.Path {
		t.Fatalf("round 2 snapshot = %+v, want candidate path %q", v2, cand1.Path)
	}
	round2 := startPRReview(t, engine, run1, "qa")
	capturePRTest(t, round2, "go test ./...", 0)
	finishPRReview(t, round2, "approved", "All unit tests pass and version updated cleanly.")
	qaCtx := engine.buildQASnapshotContext(ctx, v2)
	if !strings.Contains(qaCtx, "QA hidden snapshot round 2") || !strings.Contains(qaCtx, "Incremental diff") {
		t.Fatalf("expected round 2 incremental diff in QA context, got:\n%s", qaCtx)
	}

	// Dev calls submit_delivery with valid structured summary.
	if _, err := engine.submitDelivery(ctx, run1, domexec.Step{ID: "step-dev", RunID: run1.ID, AgentID: "dev"}, json.RawMessage(`{"commit_subject":"feat(svc): bump service version to v2","summary_bullets":["Update service Name() return value to v2"]}`)); err != nil {
		t.Fatalf("submitDelivery failed: %v", err)
	}

	// Finalize PR delivery (default auto_push_on_qa_pass = false).
	engine.finalizePRDelivery(ctx, run1)
	if err := db.Write(ctx, func(tx *store.Tx) error {
		r, err := tx.Run(run1.ID)
		if err != nil {
			return err
		}
		r.Status = "succeeded"
		return tx.SaveRun(r)
	}); err != nil {
		t.Fatal(err)
	}

	var afterRun1 domtask.Task
	_ = db.Read(ctx, func(tx *store.Tx) error {
		afterRun1, _ = tx.Task(task.ID)
		return nil
	})
	if afterRun1.PR == nil || afterRun1.PR.Status != domtask.PRStatusDraftReady || afterRun1.PR.CommitCount != 1 {
		t.Fatalf("expected draft_ready with 1 commit after Run 1, got: %+v", afterRun1.PR)
	}
	if len(provider.createCalls) != 0 {
		t.Fatalf("auto_push_on_qa_pass=false must not push automatically")
	}
	body1 := afterRun1.PR.Draft.Body
	if strings.Contains(body1, "NOISY_REJECT_ROUND_1_SHOULD_NOT_APPEAR") || strings.Contains(body1, "go test ./broken") {
		t.Fatalf("historical changes_requested or failed test leaked into PR body:\n%s", body1)
	}
	if !strings.Contains(body1, "go test ./...") || !strings.Contains(body1, "All unit tests pass and version updated cleanly.") {
		t.Fatalf("expected real test & final approved QA summary in PR body:\n%s", body1)
	}

	// User triggers one-click push -> creates Draft PR #42.
	prState1, err := engine.PushTaskPR(ctx, task.ID, &PushTaskPROptions{})
	if err != nil {
		t.Fatalf("first PushTaskPR failed: %v", err)
	}
	if prState1.PRNumber != 42 || prState1.Status != domtask.PRStatusDraft || prState1.PushedCommitSHA != prState1.HeadCommitSHA {
		t.Fatalf("unexpected pushed PR state: %+v", prState1)
	}
	if len(provider.createCalls) != 1 || !provider.createCalls[0].Draft {
		t.Fatalf("expected 1 Draft PR create call, got: %+v", provider.createCalls)
	}

	// --- Run 2: Post-PR rework appends 2nd commit, reuses EXACT same PR #42 + appends update comment ---
	run2 := domexec.Run{
		ID:            "run-wf-2",
		WorkspaceID:   ws.ID,
		ThreadID:      th.ID,
		TaskID:        task.ID,
		Status:        "running",
		WriteBranch:   true,
		Workspace:     ws,
		ExecutionRef:  cand1.ID,
		ExecutionRoot: cand1.Path,
		TaskRevision:  1,
		CreatedAt:     domid.Now(),
	}
	if err := db.Write(ctx, func(tx *store.Tx) error {
		return tx.InsertRun(run2, "req-r2", "hash-r2")
	}); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(cand1.Path, "service.go"), []byte("package svc\n\nfunc Name() string { return \"v2.1\" }\n"), 0o600)
	if _, err := engine.submitDelivery(ctx, run2, domexec.Step{ID: "step-dev-2", RunID: run2.ID, AgentID: "dev"}, json.RawMessage(`{"commit_subject":"fix(svc): refine version string to v2.1","summary_bullets":["Adjust version to v2.1 per PR review"]}`)); err != nil {
		t.Fatalf("submitDelivery round 2 failed: %v", err)
	}
	engine.finalizePRDelivery(ctx, run2)
	if err := db.Write(ctx, func(tx *store.Tx) error {
		r, _ := tx.Run(run2.ID)
		r.Status = "succeeded"
		return tx.SaveRun(r)
	}); err != nil {
		t.Fatal(err)
	}

	prState2, err := engine.PushTaskPR(ctx, task.ID, &PushTaskPROptions{})
	if err != nil {
		t.Fatalf("rework PushTaskPR failed: %v", err)
	}
	if prState2.PRNumber != 42 || prState2.CommitCount != 2 {
		t.Fatalf("rework must reuse PR #42 with 2 commits, got: %+v", prState2)
	}
	if len(provider.createCalls) != 1 {
		t.Fatalf("rework must NEVER create a duplicate PR; createCalls=%d", len(provider.createCalls))
	}
	if len(provider.updateCalls) != 1 || provider.updateCalls[0].Number != 42 {
		t.Fatalf("expected 1 Update call on PR #42, got: %+v", provider.updateCalls)
	}
	if len(provider.commentReqs) != 1 || provider.commentReqs[0].Number != 42 || !strings.Contains(provider.commentReqs[0].Body, "fix(svc): refine version string to v2.1") {
		t.Fatalf("expected short update comment on PR #42, got: %+v", provider.commentReqs)
	}

	// --- Scenario A2: After PR #42 is merged and task reopens at rev 2, finalizePRDelivery starts a fresh PR branch ---
	if err := mgr.Finish(ctx, cand1.ID); err != nil {
		t.Fatal(err)
	}
	provider.remoteHead = strings.Repeat("f", 40)
	refused, err := engine.FinalizeAcceptedPR(ctx, task.ID, domws.PROnAcceptMergePR, domws.PRMergeStrategySquash)
	if err != nil || refused.PRMerged || refused.PRMergeError == "" || len(provider.mergeCalls) != 0 {
		t.Fatalf("manual merge ignored remote drift: %+v, %v", refused, err)
	}
	if _, err := os.Stat(cand1.Path); err != nil {
		t.Fatalf("lost local worktree after remote drift: %v", err)
	}
	provider.remoteHead = prState2.PushedCommitSHA
	merged, err := engine.FinalizeAcceptedPR(ctx, task.ID, domws.PROnAcceptMergePR, domws.PRMergeStrategySquash)
	if err != nil || !merged.PRMerged || len(provider.mergeCalls) != 1 || provider.mergeCalls[0].ExpectedHeadSHA != prState2.PushedCommitSHA {
		t.Fatalf("FinalizeAcceptedPR merge failed: %+v, %v", merged, err)
	}
	if err := db.Write(ctx, func(tx *store.Tx) error {
		cur, err := tx.Task(task.ID)
		if err != nil {
			return err
		}
		cur.CurrentRevision = 2
		cur.Status = "active"
		if err := tx.InsertTaskRevision(domtask.TaskRevision{TaskID: task.ID, Revision: 2, Goal: "升级至 v3", Digest: "d2", CreatedAt: domid.Now()}); err != nil {
			return err
		}
		return tx.SaveTask(cur, 1)
	}); err != nil {
		t.Fatal(err)
	}
	run3 := domexec.Run{ID: "run-wf-3", WorkspaceID: ws.ID, ThreadID: th.ID, TaskID: task.ID, TaskRevision: 2, Status: "running", WriteBranch: true, Workspace: ws, CreatedAt: domid.Now()}
	cand3, err := mgr.Prepare(ctx, run3)
	if err != nil {
		t.Fatalf("Prepare after merge failed: %v", err)
	}
	run3.ExecutionRef, run3.ExecutionRoot = cand3.ID, cand3.Path
	if err := db.Write(ctx, func(tx *store.Tx) error { return tx.InsertRun(run3, "req-r3", "hash-r3") }); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(cand3.Path, "service.go"), []byte("package svc\n\nfunc Name() string { return \"v3\" }\n"), 0o600)
	engine.finalizePRDelivery(ctx, run3)
	var afterReopen domtask.Task
	_ = db.Read(ctx, func(tx *store.Tx) error {
		afterReopen, _ = tx.Task(task.ID)
		return nil
	})
	if afterReopen.PR == nil || afterReopen.PR.Status != domtask.PRStatusDraftReady || afterReopen.PR.PRNumber != 0 || afterReopen.PR.BranchName == prState2.BranchName {
		t.Fatalf("reopened task after merge must start fresh PR branch, got: %+v", afterReopen.PR)
	}

	// A historical workspace switch cannot publish. A requested push remains retryable.
	autoPush := true
	ws2 := ws
	ws2.ID = "ws-auto"
	ws2.PRDeliveryOverride = &domws.PRDeliveryPolicyOverride{AutoPushOnQAPass: &autoPush}
	th2 := domconv.Thread{ID: "th-auto", WorkspaceID: ws2.ID, TaskID: "task-auto-1", Revision: 1, UpdatedAt: domid.Now()}
	task2 := domtask.Task{
		ID: "task-auto-1", WorkspaceID: ws2.ID, ThreadID: th2.ID, RootTaskID: "task-auto-1",
		Title: "自动推送降级测试", BudgetAccountID: "budget-auto-1", CollaborationScopeID: "scope-auto-1",
		CurrentRevision: 1, Status: "active", CreatedAt: domid.Now(), UpdatedAt: domid.Now(),
	}
	if err := db.Write(ctx, func(tx *store.Tx) error {
		_ = tx.SaveWorkspace(ws2)
		_ = tx.SaveThread(th2)
		_ = tx.InsertTask(task2)
		_ = tx.InsertTaskRevision(domtask.TaskRevision{TaskID: task2.ID, Revision: 1, Goal: "test degradation", Digest: "da", CreatedAt: domid.Now()})
		return tx.InsertBudgetAccount(domtask.BudgetAccount{ID: task2.BudgetAccountID, RootTaskID: task2.ID, Revision: 1, Policy: domtask.DefaultBudgetPolicy(), UpdatedAt: domid.Now()})
	}); err != nil {
		t.Fatal(err)
	}
	runAuto := domexec.Run{ID: "run-auto-1", WorkspaceID: ws2.ID, ThreadID: th2.ID, TaskID: task2.ID, Status: "running", WriteBranch: true, Workspace: ws2, CreatedAt: domid.Now()}
	candAuto, err := mgr.Prepare(ctx, runAuto)
	if err != nil {
		t.Fatal(err)
	}
	runAuto.ExecutionRef, runAuto.ExecutionRoot, runAuto.TaskRevision = candAuto.ID, candAuto.Path, 1
	_ = db.Write(ctx, func(tx *store.Tx) error { return tx.InsertRun(runAuto, "req-auto", "hash-auto") })
	_ = os.WriteFile(filepath.Join(candAuto.Path, "auto.go"), []byte("package svc\n"), 0o600)

	qa := startPRReview(t, engine, runAuto, "qa")
	capturePRTest(t, qa, "go test ./...", 0)
	finishPRReview(t, qa, "approved", "Validated in the current worktree.")

	// Inject provider failure -> finalizePRDelivery must degrade gracefully!
	provider.createErr = errors.New("gh auth failed: token expired")
	provider.nextNumber = 99
	engine.finalizePRDelivery(ctx, runAuto)
	_ = db.Write(ctx, func(tx *store.Tx) error {
		r, _ := tx.Run(runAuto.ID)
		r.Status = "succeeded"
		return tx.SaveRun(r)
	})

	if got := readTaskPR(t, engine, runAuto); got == nil || got.Status != domtask.PRStatusDraftReady || got.PushedCommitSHA != "" {
		t.Fatalf("legacy workspace setting published without a scoped grant: %+v", got)
	}
	if _, err := engine.PushTaskPR(ctx, task2.ID, &PushTaskPROptions{}); err == nil {
		t.Fatal("expected provider failure")
	}
	var failedTask domtask.Task
	_ = db.Read(ctx, func(tx *store.Tx) error {
		failedTask, _ = tx.Task(task2.ID)
		return nil
	})
	if failedTask.PR == nil || failedTask.PR.Status != domtask.PRStatusPushFailed || !strings.Contains(failedTask.PR.LastError, "gh auth failed") {
		t.Fatalf("expected graceful push_failed state, got: %+v", failedTask.PR)
	}
	// Worktree and local branch MUST still exist after failure!
	if _, statErr := os.Stat(candAuto.Path); statErr != nil {
		t.Fatalf("worktree must be preserved on push failure: %v", statErr)
	}
	if ref := runGitWorkflowTest(t, repoRoot, "rev-parse", "--verify", "refs/heads/"+failedTask.PR.BranchName); ref == "" {
		t.Fatalf("local branch must be preserved on push failure")
	}

	// Retry succeeds once auth is restored!
	provider.createErr = nil
	retried, err := engine.PushTaskPR(ctx, task2.ID, &PushTaskPROptions{})
	if err != nil {
		t.Fatalf("retry PushTaskPR failed: %v", err)
	}
	if retried.Status != domtask.PRStatusDraft || retried.PRNumber != 99 || retried.LastError != "" {
		t.Fatalf("expected clean recovery on retry, got: %+v", retried)
	}
}

func TestPRDraftExcludesNonBlockingNotesAndReworkNoise(t *testing.T) {
	ctx := t.Context()
	e, run, _ := prEvidenceFixture(t)
	if err := e.Store.Write(ctx, func(tx *store.Tx) error {
		for i := 0; i < 520; i++ {
			if err := tx.AppendEvent(run.ID, "step-stream", "agent", "message_delta", map[string]any{"i": i}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	finishPRReview(t, startPRReview(t, e, run, "qa"), "changes_requested", "ROUND_1_REWORK_NOISE")
	finishPRReview(t, startPRReview(t, e, run, "qa"), "approved", "All checks passed cleanly.")
	tree, err := e.Executions.CandidateTreeOID(ctx, run.ExecutionRef)
	if err != nil {
		t.Fatal(err)
	}
	var facts prReviewFacts
	if err := e.Store.Read(ctx, func(tx *store.Tx) error {
		var err error
		facts, err = collectRunPRFacts(tx, run, tree)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if facts.Rejected || !facts.Approved {
		t.Fatalf("expected final approved review: %+v", facts)
	}
	draft := AssemblePRDraft(
		domtask.Task{ID: "task-pr-clean", Title: "Clean change"},
		domtask.TaskRevision{Goal: "Clean change"},
		&domexec.StructuredDelivery{CommitSubject: "feat(app): clean change", SummaryBullets: []string{"Add clean change"}},
		[]string{"go test ./..."},
		facts.Summary,
		"1 file changed",
		[]string{"svc.go"},
		nil,
		true,
		nil,
	)
	if draft.QAVerdict != "All checks passed cleanly." {
		t.Fatalf("unexpected QAVerdict: %q", draft.QAVerdict)
	}
	for _, leak := range []string{"ROUND_1_REWORK_NOISE", "same defect", "NON_BLOCKING_STYLE_NOTE"} {
		if strings.Contains(draft.Body, leak) || strings.Contains(draft.QAVerdict, leak) {
			t.Fatalf("PR draft leaked %q:\n%s", leak, draft.Body)
		}
	}
	if !strings.Contains(draft.Body, "All checks passed cleanly.") {
		t.Fatalf("PR draft missing final approved summary:\n%s", draft.Body)
	}
}
