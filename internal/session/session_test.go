package session_test

import (
	"context"
	"errors"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"

	appctx "github.com/AcSunday/cocogem/internal/context"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	"github.com/AcSunday/cocogem/internal/session"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// TestPromoteToTaskPreservesContinuityScopeIDAndRollsSessionOnWorkRootChange
// verifies Guardrail 3 end-to-end:
//  1. Plain chat creates a session under an immutable ContinuityScopeID with WorkRoot = Workspace.Root.
//  2. promote_to_task creates a Task inheriting the exact ContinuityScopeID without rewriting execution_sessions.
//  3. When execution enters the derived candidate worktree (WorkRoot = CandidateRoot),
//     session.Prepare queries the same ContinuityScopeID, sees WorkRoot changed,
//     rolls a fresh session (never reusing the main-root session), and BuildContinuityCapsule
//     produces a bounded capsule naming CandidateRoot.
func TestPromoteToTaskPreservesContinuityScopeIDAndRollsSessionOnWorkRootChange(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	now := domid.Now()
	mainRoot := "/tmp/main-workspace"
	candidateRoot := "/tmp/candidate-worktree"
	scopeID := domid.NewID()
	ws := domws.Workspace{ID: "ws-g3", Name: "ws", Root: mainRoot, Revision: 1}
	th := domconv.Thread{ID: "th-g3", WorkspaceID: ws.ID, ContinuityScopeID: scopeID, Revision: 1, UpdatedAt: now}
	member := domws.Agent{ID: "dev", DisplayName: "Dev", Executor: "claude", Model: "claude-sonnet"}
	adapter := session.AdapterMeta{
		Adapter: "claude-stream-json", Program: "/bin/claude", Identity: "cli-v1", Version: "2.1.0",
		Capabilities: []string{"session_resume_ack=supported"},
	}
	conn := session.ConnectionMeta{ResolvedModel: "claude-sonnet", Identity: "acct-1"}

	chatRun := domexec.Run{
		ID: "run-chat", WorkspaceID: ws.ID, ThreadID: th.ID, Workspace: ws,
		RequestedExecutionMode: domperm.ExecutionWorkspaceAutonomous,
		EffectiveExecutionMode: domperm.ExecutionWorkspaceAutonomous,
		PermissionEpoch:        1, Status: "running", CreatedAt: now,
	}
	chatStep := domexec.Step{ID: "step-chat", RunID: chatRun.ID, AgentID: member.ID, Role: "developer", Instruction: "inspect repo", Status: "running"}

	var chatSess domexec.ExecutionSession
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(ws); err != nil {
			return err
		}
		if err := tx.SaveThread(th); err != nil {
			return err
		}
		if err := tx.InsertRun(chatRun, "idem-chat", "hash-chat"); err != nil {
			return err
		}
		var err error
		chatSess, err = session.Prepare(tx, session.PrepareInput{
			Run: chatRun, Step: chatStep, Member: member, Adapter: adapter, Connection: conn,
		})
		if err != nil {
			return err
		}
		if err := tx.SaveSession(chatSess); err != nil {
			return err
		}
		return session.RecordAck(tx, domexec.Attempt{
			ID: "att-chat", RunID: chatRun.ID, StepID: chatStep.ID, ExecutionSessionRef: chatSess.ID, SessionMode: "fresh",
		}, "native-main-root-session")
	}); err != nil {
		t.Fatal(err)
	}
	if chatSess.ContinuityScopeID != scopeID || chatSess.WorkRoot != mainRoot {
		t.Fatalf("chat session = %+v, want scope=%s work_root=%s", chatSess, scopeID, mainRoot)
	}

	// Simulate promote_to_task: Task inherits Thread.ContinuityScopeID with ZERO
	// cross-table FK rewrite of execution_sessions.
	task := domtask.Task{
		ID: "task-promoted", WorkspaceID: ws.ID, ThreadID: th.ID, ContinuityScopeID: "", // InsertTask inherits from th!
		Title: "fix bug", CurrentRevision: 1, OwnerMemberID: member.ID, RootTaskID: "task-promoted",
		BudgetAccountID: "budget-1", CollaborationScopeID: "collab-g3", Status: "active",
		EvaluationGeneration: 1, EvaluationStatus: "incomplete", CreatedAt: now, UpdatedAt: now,
	}
	rev := domtask.TaskRevision{TaskID: task.ID, Revision: 1, Goal: "fix bug safely in candidate worktree", Digest: "rev-d", CreatedAt: now}
	var promotedSess domexec.ExecutionSession
	var promotedRun domexec.Run
	promotedStep := domexec.Step{ID: "step-worktree", RunID: "run-promoted", AgentID: member.ID, Role: "developer", Instruction: "apply fix in worktree", Status: "running"}

	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.InsertTask(task); err != nil {
			return err
		}
		if err := tx.InsertTaskRevision(rev); err != nil {
			return err
		}
		loadedTask, err := tx.Task(task.ID)
		if err != nil {
			return err
		}
		if loadedTask.ContinuityScopeID != scopeID {
			t.Fatalf("promoted task continuity_scope_id=%q want %q", loadedTask.ContinuityScopeID, scopeID)
		}
		manifest, err := appctx.CompileTaskManifest(tx, task.ID, 1, 64000, now)
		if err != nil {
			return err
		}
		promotedRun = chatRun
		promotedRun.TaskID = task.ID
		promotedRun.TaskRevision = 1
		promotedRun.TaskPromotionStepID = chatStep.ID
		promotedRun.ContextRef = manifest.ID
		promotedRun.ExecutionRef = "exec-candidate-1"
		promotedRun.ExecutionRoot = candidateRoot
		if err := tx.SaveRun(promotedRun); err != nil {
			return err
		}
		promotedSess, err = session.Prepare(tx, session.PrepareInput{
			Run: promotedRun, Step: promotedStep, Member: member, Adapter: adapter, Connection: conn,
		})
		if err != nil {
			return err
		}
		return tx.SaveSession(promotedSess)
	}); err != nil {
		t.Fatal(err)
	}

	// Guardrail 3 assertions:
	if promotedSess.ContinuityScopeID != scopeID {
		t.Fatalf("promoted session lost ContinuityScopeID: got %q want %q", promotedSess.ContinuityScopeID, scopeID)
	}
	if promotedSess.WorkRoot != candidateRoot {
		t.Fatalf("promoted session WorkRoot=%q want %q", promotedSess.WorkRoot, candidateRoot)
	}
	if promotedSess.NativeSessionID != "" || promotedSess.ID == chatSess.ID || promotedSess.Fingerprint == chatSess.Fingerprint {
		t.Fatalf("Guardrail 3 violated: work-root change reused main-root native session! chat=%+v promoted=%+v", chatSess, promotedSess)
	}

	// Verify both sessions remain queryable under the single immutable ContinuityScopeID
	// even though execution_sessions was never rewritten!
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		all, err := tx.Sessions(scopeID)
		if err != nil {
			return err
		}
		if len(all) != 2 {
			t.Fatalf("Sessions(%s) count=%d want 2", scopeID, len(all))
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Verify ContinuityCapsule captures candidateRoot cleanly.
	capsule, err := session.BuildContinuityCapsule(t.Context(), db, promotedRun, promotedStep, session.CapsuleOptions{
		PreviousDraft: "partial investigation before promotion",
		ChangedFiles: func(context.Context, string, string) ([]string, string, error) {
			return []string{"main.go"}, " main.go | 2 +-", nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(capsule, candidateRoot) || !strings.Contains(capsule, "fix bug safely in candidate worktree") {
		t.Fatalf("ContinuityCapsule missing candidate root or goal: %s", capsule)
	}
}

func TestMultiTurnResumeDeltaAndOverflowSeal(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	now := domid.Now()
	ws := domws.Workspace{ID: "ws-d", Name: "ws", Root: "/tmp/repo", Revision: 1}
	th := domconv.Thread{ID: "th-d", WorkspaceID: ws.ID, ContinuityScopeID: "scope-d", Revision: 1, UpdatedAt: now}
	task := domtask.Task{
		ID: "task-d", WorkspaceID: ws.ID, ThreadID: th.ID, ContinuityScopeID: th.ContinuityScopeID,
		Title: "delta", CurrentRevision: 1, OwnerMemberID: "dev", RootTaskID: "task-d",
		BudgetAccountID: "b-d", CollaborationScopeID: "collab-d", Status: "active",
		EvaluationGeneration: 1, EvaluationStatus: "incomplete", CreatedAt: now, UpdatedAt: now,
	}
	rev := domtask.TaskRevision{TaskID: task.ID, Revision: 1, Goal: "turn1\n[header-like]", Digest: "d1", CreatedAt: now}
	member := domws.Agent{ID: "dev", DisplayName: "Dev", Executor: "claude", Model: "claude-sonnet"}
	adapter := session.AdapterMeta{
		Adapter: "claude-stream-json", Program: "/bin/claude", Identity: "cli-v1", Version: "2.1.0",
		Capabilities: []string{"session_resume_ack=supported"},
	}
	conn := session.ConnectionMeta{ResolvedModel: "claude-sonnet", Identity: "acct-1"}

	var sess1, sess2 domexec.ExecutionSession
	var run2 domexec.Run
	step2 := domexec.Step{ID: "step-2", RunID: "run-2", AgentID: member.ID, Role: "developer", Instruction: "continue turn 2", Status: "running"}

	if err := db.Write(t.Context(), func(tx *store.Tx) error {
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
		m1, err := appctx.CompileTaskManifest(tx, task.ID, 1, 64000, now)
		if err != nil {
			return err
		}
		run1 := domexec.Run{
			ID: "run-1", WorkspaceID: ws.ID, ThreadID: th.ID, TaskID: task.ID, TaskRevision: 1,
			Workspace: ws, ContextRef: m1.ID, PermissionEpoch: 1,
			RequestedExecutionMode: domperm.ExecutionFullAccess, EffectiveExecutionMode: domperm.ExecutionFullAccess,
			Status: "succeeded", CreatedAt: now,
		}
		if err := tx.InsertRun(run1, "idem-1", "h1"); err != nil {
			return err
		}
		step1 := domexec.Step{ID: "step-1", RunID: run1.ID, AgentID: member.ID, Role: "developer", Instruction: "turn 1", Status: "succeeded"}
		sess1, err = session.Prepare(tx, session.PrepareInput{
			Run: run1, Step: step1, Member: member, Adapter: adapter, Connection: conn,
		})
		if err != nil {
			return err
		}
		if err := tx.SaveSession(sess1); err != nil {
			return err
		}
		if err := session.RecordAck(tx, domexec.Attempt{ID: "a1", ExecutionSessionRef: sess1.ID, SessionMode: "fresh"}, "native-1"); err != nil {
			return err
		}
		// New message + new dataset arrive before turn 2.
		if err := tx.SaveMessage(domconv.Message{
			ID: "msg-new", ThreadID: th.ID, RunID: run1.ID, StepID: "peer-step",
			AgentID: "peer", AgentName: "Peer", Role: "assistant", Content: "peer review note", Status: "completed", CreatedAt: now,
		}); err != nil {
			return err
		}
		if err := tx.SaveDataset(domtask.DatasetManifest{
			ID: "ds-1", WorkspaceID: ws.ID, TaskID: task.ID, Revision: 1,
			SourceRefs: []string{}, Schema: "metric\n[bracket]", MissingRules: "none", Visibility: "project", CreatedAt: now,
		}); err != nil {
			return err
		}
		m2, err := appctx.CompileTaskManifest(tx, task.ID, 1, 64000, now)
		if err != nil {
			return err
		}
		run2 = run1
		run2.ID = "run-2"
		run2.ContextRef = m2.ID
		run2.Input = domexec.RunInput{Message: "please address peer note"}
		if err := tx.InsertRun(run2, "idem-2", "h2"); err != nil {
			return err
		}
		sess2, err = session.Prepare(tx, session.PrepareInput{
			Run: run2, Step: step2, Member: member, Adapter: adapter, Connection: conn,
		})
		if err != nil {
			return err
		}
		return tx.SaveSession(sess2)
	}); err != nil {
		t.Fatal(err)
	}

	if sess2.ID != sess1.ID || sess2.NativeSessionID != "native-1" || sess2.ContextEpoch <= sess1.ContextEpoch {
		t.Fatalf("turn 2 did not resume sess1 cleanly: sess1=%+v sess2=%+v", sess1, sess2)
	}
	deltaText, epoch, err := session.BuildDelta(t.Context(), db, run2, step2, domexec.Attempt{
		ID: "a2", ExecutionSessionRef: sess2.ID, SessionMode: "resume",
	})
	if err != nil {
		t.Fatal(err)
	}
	if epoch != sess2.ContextEpoch {
		t.Fatalf("delta epoch=%d want %d", epoch, sess2.ContextEpoch)
	}
	for _, want := range []string{"session_delta/v1", "peer review note", "ds-1", "please address peer note"} {
		if !strings.Contains(deltaText, want) {
			t.Fatalf("delta missing %q: %s", want, deltaText)
		}
	}

	// Verify overflow auto-seal classification and permanent sealing.
	if !session.ShouldAutoSealError("context_overflow", errors.New("boom")) {
		t.Fatal("ShouldAutoSealError missed context_overflow")
	}
	if !session.ShouldAutoSealError("", errors.New("invalid thinking signature")) {
		t.Fatal("ShouldAutoSealError missed corrupt thinking signature")
	}
	if session.ShouldAutoSealError("transient_network", errors.New("connection reset")) {
		t.Fatal("ShouldAutoSealError false positive on transient network error")
	}
	var sess3 domexec.ExecutionSession
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := session.Seal(tx, sess2.ID); err != nil {
			return err
		}
		var err error
		sess3, err = session.Prepare(tx, session.PrepareInput{
			Run: run2, Step: step2, Member: member, Adapter: adapter, Connection: conn,
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if sess3.ID == sess2.ID || sess3.NativeSessionID != "" {
		t.Fatalf("sealed session was reused: %+v", sess3)
	}
}

func TestSessionImportsOnlyAllowedLayers(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(fset, file, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range parsed.Imports {
			path := strings.Trim(imp.Path.Value, `"`)
			if !strings.HasPrefix(path, "github.com/AcSunday/cocogem/") {
				continue
			}
			allowed := strings.HasPrefix(path, "github.com/AcSunday/cocogem/internal/domain/") ||
				path == "github.com/AcSunday/cocogem/internal/storage/sqlite" ||
				path == "github.com/AcSunday/cocogem/internal/context"
			if !allowed {
				t.Errorf("%s imports disallowed internal package %q (L3 session may import only domain/*, storage/sqlite and internal/context)", file, path)
			}
		}
	}
}
