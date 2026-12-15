package session_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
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
	}, nil)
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

func TestBuildDeltaSkipsAcknowledgedSourcesAndBoundsPayload(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	now := domid.Now()
	ws := domws.Workspace{ID: "ws-bd", Name: "ws", Root: "/tmp/repo", Revision: 1}
	th := domconv.Thread{ID: "th-bd", WorkspaceID: ws.ID, ContinuityScopeID: "scope-bd", Revision: 1, UpdatedAt: now}
	task := domtask.Task{
		ID: "task-bd", WorkspaceID: ws.ID, ThreadID: th.ID, ContinuityScopeID: th.ContinuityScopeID,
		Title: "delta bounds", CurrentRevision: 1, OwnerMemberID: "dev", RootTaskID: "task-bd",
		BudgetAccountID: "b-bd", CollaborationScopeID: "collab-bd", Status: "active",
		EvaluationGeneration: 1, EvaluationStatus: "incomplete", CreatedAt: now, UpdatedAt: now,
	}
	rev := domtask.TaskRevision{TaskID: task.ID, Revision: 1, Goal: "verify delta bounds", Digest: "rev-bd", CreatedAt: now}
	member := domws.Agent{ID: "dev", DisplayName: "Dev", Executor: "claude", Model: "claude-sonnet"}
	adapter := session.AdapterMeta{
		Adapter: "claude-stream-json", Program: "/bin/claude", Identity: "cli-v1", Version: "2.1.0",
		Capabilities: []string{"session_resume_ack=supported"},
	}
	conn := session.ConnectionMeta{ResolvedModel: "claude-sonnet", Identity: "acct-1"}

	exposedSource := domconv.Source{
		ID:            "0000-source-exposed",
		WorkspaceID:   ws.ID,
		ThreadID:      th.ID,
		RunID:         "run-bd-1",
		Kind:          "native_file",
		Title:         "already_seen.txt",
		Content:       "ALREADY_EXPOSED_SOURCE_SECRET_" + strings.Repeat("e", 2000),
		ContentDigest: domid.ContentDigestString("ALREADY_EXPOSED_SOURCE_SECRET_" + strings.Repeat("e", 2000)),
		Visibility:    "task_chain",
		CapturedAt:    now,
	}

	var run2 domexec.Run
	var sess2 domexec.ExecutionSession
	step2 := domexec.Step{ID: "step-bd-2", RunID: "run-bd-2", AgentID: member.ID, Role: "developer", Instruction: "turn 2", Status: "running"}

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
			ID: "run-bd-1", WorkspaceID: ws.ID, ThreadID: th.ID, TaskID: task.ID, TaskRevision: 1,
			Workspace: ws, ContextRef: m1.ID, PermissionEpoch: 1,
			RequestedExecutionMode: domperm.ExecutionFullAccess, EffectiveExecutionMode: domperm.ExecutionFullAccess,
			Status: "succeeded", CreatedAt: now,
		}
		if err := tx.InsertRun(run1, "idem-bd-1", "h-bd-1"); err != nil {
			return err
		}
		step1 := domexec.Step{ID: "step-bd-1", RunID: run1.ID, AgentID: member.ID, Role: "developer", Instruction: "turn 1", Status: "succeeded"}
		sess1, err := session.Prepare(tx, session.PrepareInput{
			Run: run1, Step: step1, Member: member, Adapter: adapter, Connection: conn,
		})
		if err != nil {
			return err
		}
		if err := tx.SaveSession(sess1); err != nil {
			return err
		}
		if err := session.RecordAck(tx, domexec.Attempt{ID: "att-bd-1", ExecutionSessionRef: sess1.ID, SessionMode: "fresh"}, "native-bd-1"); err != nil {
			return err
		}

		if err := tx.SaveSource(exposedSource); err != nil {
			return err
		}
		loaded, err := tx.Session(sess1.ID)
		if err != nil {
			return err
		}
		exposedRef := "source_id:" + exposedSource.ID + ":" + exposedSource.ContentDigest
		loaded.ExposedRefs = append(loaded.ExposedRefs, exposedRef)
		slices.Sort(loaded.ExposedRefs)
		loaded.ExposedRefs = slices.Compact(loaded.ExposedRefs)
		loaded.ExposureDigest = domid.ContentDigestString(strings.Join(loaded.ExposedRefs, "\n"))
		loaded.AcknowledgedExposedRefs = slices.Clone(loaded.ExposedRefs)
		if err := tx.SaveSession(loaded); err != nil {
			return err
		}

		for i := range 40 {
			body := fmt.Sprintf("NEW_SOURCE_BODY_%02d_%s", i, strings.Repeat("s", 1800))
			if err := tx.SaveSource(domconv.Source{
				ID:            fmt.Sprintf("0000-new-source-%02d", i),
				WorkspaceID:   ws.ID,
				ThreadID:      th.ID,
				RunID:         run1.ID,
				Kind:          "native_file",
				Title:         fmt.Sprintf("file-%02d.txt", i),
				Content:       body,
				ContentDigest: domid.ContentDigestString(body),
				Visibility:    "task_chain",
				CapturedAt:    now,
			}); err != nil {
				return err
			}
		}

		for i := 1; i <= 5; i++ {
			if err := tx.SaveDataset(domtask.DatasetManifest{
				ID: fmt.Sprintf("ds-large-%d", i), WorkspaceID: ws.ID, TaskID: task.ID, Revision: 1,
				SourceRefs: []string{}, Schema: fmt.Sprintf("LARGE_DATASET_SCHEMA_%d_%s", i, strings.Repeat("d", 5500)),
				MissingRules: "none", Visibility: "project", CreatedAt: now,
			}); err != nil {
				return err
			}
		}
		if err := tx.SaveDataset(domtask.DatasetManifest{
			ID: "ds-small", WorkspaceID: ws.ID, TaskID: task.ID, Revision: 1,
			SourceRefs: []string{}, Schema: "SMALL_DATASET_SCHEMA_INLINE",
			MissingRules: "none", Visibility: "project", CreatedAt: now,
		}); err != nil {
			return err
		}

		if err := tx.SaveQuestion(domtask.Question{
			ID:            "q-bd-1",
			TaskID:        task.ID,
			TaskRevision:  1,
			BlockingScope: "task",
			Body:          "WORK_UPDATE_REQUIRED_MARKER_" + strings.Repeat("w", 1500),
			Options:       []string{"proceed", "stop"},
			Status:        "open",
			CreatedAt:     now,
		}); err != nil {
			return err
		}

		m2, err := appctx.CompileTaskManifest(tx, task.ID, 1, 64000, now)
		if err != nil {
			return err
		}
		m2WithDups := m2
		m2WithDups.ID = domid.NewID()
		for _, item := range m2.Items {
			if item.Ref == "0000-new-source-00" || item.Ref == "dataset:ds-small@1" {
				m2WithDups.Items = append(m2WithDups.Items, item)
			}
		}
		if err := tx.SaveContextManifest(m2WithDups); err != nil {
			return err
		}
		run2 = run1
		run2.ID = "run-bd-2"
		run2.ContextRef = m2WithDups.ID
		run2.Input = domexec.RunInput{Message: "check turn 2 delta"}
		if err := tx.InsertRun(run2, "idem-bd-2", "h-bd-2"); err != nil {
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

	deltaText, _, err := session.BuildDelta(t.Context(), db, run2, step2, domexec.Attempt{
		ID: "att-bd-2", ExecutionSessionRef: sess2.ID, SessionMode: "resume",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, rawJSON, ok := strings.Cut(deltaText, "\n")
	if !ok {
		t.Fatalf("BuildDelta output missing JSON payload line: %q", deltaText)
	}
	var payload session.DeltaPayload
	if err := json.Unmarshal([]byte(rawJSON), &payload); err != nil {
		t.Fatalf("unmarshal delta payload: %v", err)
	}

	if strings.Contains(deltaText, "ALREADY_EXPOSED_SOURCE_SECRET_") {
		t.Errorf("delta inlined body of already-exposed source %s", exposedSource.ID)
	}
	if strings.Contains(deltaText, "NEW_SOURCE_BODY_") {
		t.Errorf("delta inlined body of Kind=source item; sources must be ref-only")
	}

	firstSourceIdx := -1
	lastNonSourceIdx := -1
	workIdx := -1
	firstDatasetIdx := -1
	sourceCount := 0
	totalNonSourceBytes := 0
	seenWork := map[string]int{}
	byRef := map[string]session.DeltaWork{}
	for idx, item := range payload.NewOrChangedWork {
		seenWork[item.Ref+":"+item.Digest]++
		byRef[item.Ref] = item
		if item.Ref == "work:task-bd@1" {
			workIdx = idx
		}
		if strings.HasPrefix(item.Ref, "dataset:") && firstDatasetIdx == -1 {
			firstDatasetIdx = idx
		}
		if item.Ref == exposedSource.ID {
			t.Errorf("already-exposed source %q was re-emitted in NewOrChangedWork (prefix mismatch)", exposedSource.ID)
		}
		if item.Kind == "source" {
			sourceCount++
			if firstSourceIdx == -1 {
				firstSourceIdx = idx
			}
			if item.Content != "" {
				t.Errorf("source delta item %q carried non-empty Content (%d bytes), want empty", item.Ref, len(item.Content))
			}
			if item.Digest == "" {
				t.Errorf("source delta item %q missing Digest", item.Ref)
			}
		} else {
			lastNonSourceIdx = idx
			totalNonSourceBytes += len(item.Content)
		}
	}
	for key, count := range seenWork {
		if count > 1 {
			t.Errorf("duplicate NewOrChangedWork item %q emitted %d times", key, count)
		}
	}
	if sourceCount != 32 {
		t.Errorf("source delta ref count = %d, want 32 (capped from 40 unseen sources)", sourceCount)
	}
	if firstSourceIdx != -1 && lastNonSourceIdx > firstSourceIdx {
		t.Errorf("non-source item at index %d appeared after source item at index %d; non-sources must precede sources", lastNonSourceIdx, firstSourceIdx)
	}
	workEntry, ok := byRef["work:task-bd@1"]
	if !ok {
		t.Errorf("required work item %q was dropped from NewOrChangedWork", "work:task-bd@1")
	} else {
		if workEntry.Digest == "" {
			t.Errorf("required work item %q missing Digest", "work:task-bd@1")
		}
		if workIdx == -1 || (firstDatasetIdx != -1 && workIdx > firstDatasetIdx) {
			t.Errorf("required work item work:task-bd@1 at index %d appeared after first dataset item at index %d", workIdx, firstDatasetIdx)
		}
		if !strings.Contains(workEntry.Content, "WORK_UPDATE_REQUIRED_MARKER_") {
			t.Errorf("required work item work:task-bd@1 Content = %d bytes (%q), want inline content containing WORK_UPDATE_REQUIRED_MARKER_", len(workEntry.Content), workEntry.Content)
		}
	}
	for _, wantRef := range []string{
		"dataset:ds-large-1@1", "dataset:ds-large-2@1", "dataset:ds-large-3@1",
		"dataset:ds-large-4@1", "dataset:ds-large-5@1", "dataset:ds-small@1",
	} {
		entry, ok := byRef[wantRef]
		if !ok {
			t.Errorf("non-source item %q was dropped from NewOrChangedWork", wantRef)
			continue
		}
		if entry.Digest == "" {
			t.Errorf("non-source item %q missing Digest", wantRef)
		}
	}
	if !strings.Contains(byRef["dataset:ds-large-1@1"].Content, "LARGE_DATASET_SCHEMA_1_") {
		t.Errorf("dataset:ds-large-1@1 content was not inlined: %q", byRef["dataset:ds-large-1@1"].Content)
	}
	if !strings.Contains(byRef["dataset:ds-small@1"].Content, "SMALL_DATASET_SCHEMA_INLINE") {
		t.Errorf("dataset:ds-small@1 content was not inlined: %q", byRef["dataset:ds-small@1"].Content)
	}
	if totalNonSourceBytes > 24000 {
		t.Errorf("total non-source Content bytes = %d, exceeds budget 24000", totalNonSourceBytes)
	}
	if byRef["dataset:ds-large-5@1"].Content != "" {
		t.Errorf("dataset:ds-large-5@1 Content = %d bytes, want 0 once 24000-byte budget is exhausted (pointer must stay)", len(byRef["dataset:ds-large-5@1"].Content))
	}
}

func TestAcknowledgeExposedRefs(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	now := domid.Now()
	ws := domws.Workspace{ID: "ws-ack", Name: "ws", Root: "/tmp/repo", Revision: 1}
	th := domconv.Thread{ID: "th-ack", WorkspaceID: ws.ID, ContinuityScopeID: "scope-ack", Revision: 1, UpdatedAt: now}
	initialRefs := []string{"task:t1@1:d1"}
	expandedRefs := []string{"source_id:src-mid:d2", "task:t1@1:d1"}
	expandedDigest := domid.ContentDigestString(strings.Join(expandedRefs, "\n"))

	makeSess := func(id, status, ack string, acked []string) domexec.ExecutionSession {
		return domexec.ExecutionSession{
			ID:                      id,
			ThreadID:                th.ID,
			ContinuityScopeID:       th.ContinuityScopeID,
			MemberID:                "dev",
			Role:                    "developer",
			WorkRoot:                ws.Root,
			Fingerprint:             "fp-" + id,
			ContextEpoch:            1,
			VisibilityEpoch:         1,
			ExposedRefs:             slices.Clone(expandedRefs),
			AcknowledgedExposedRefs: slices.Clone(acked),
			ExposureDigest:          expandedDigest,
			Adapter:                 "claude-stream-json",
			NativeSessionID:         "native-" + id,
			Status:                  status,
			Acknowledgement:         ack,
			CreatedAt:               now,
			UpdatedAt:               "2020-01-01T00:00:00Z",
		}
	}

	sessions := []domexec.ExecutionSession{
		makeSess("sess-fresh-ack", "active", "fresh_acknowledged", initialRefs),
		makeSess("sess-resume-ack", "active", "resume_acknowledged", initialRefs),
		makeSess("sess-already-synced", "active", "fresh_acknowledged", expandedRefs),
		makeSess("sess-awaiting", "active", "awaiting_runner_ack", nil),
		makeSess("sess-sealed", "sealed", "sealed", initialRefs),
		makeSess("sess-fresh-only", "fresh_only", "fresh_started_resume_unsupported", nil),
		makeSess("sess-revoked", "revoked", "fresh_acknowledged", initialRefs),
		makeSess("sess-quarantined", "quarantined", "fresh_acknowledged", initialRefs),
	}

	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(ws); err != nil {
			return err
		}
		if err := tx.SaveThread(th); err != nil {
			return err
		}
		for _, s := range sessions {
			if err := tx.SaveSession(s); err != nil {
				return err
			}
		}
		if err := session.AcknowledgeExposedRefs(tx, ""); err != nil {
			t.Errorf("AcknowledgeExposedRefs(empty) error = %v", err)
		}
		if err := session.AcknowledgeExposedRefs(tx, "missing-session"); err != nil {
			t.Errorf("AcknowledgeExposedRefs(missing) error = %v", err)
		}
		for _, s := range sessions {
			if err := session.AcknowledgeExposedRefs(tx, s.ID); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		for _, id := range []string{"sess-fresh-ack", "sess-resume-ack"} {
			got, err := tx.Session(id)
			if err != nil {
				return err
			}
			if !slices.Equal(got.AcknowledgedExposedRefs, expandedRefs) {
				t.Errorf("%s AcknowledgedExposedRefs = %v, want %v", id, got.AcknowledgedExposedRefs, expandedRefs)
			}
			if !slices.Equal(got.ExposedRefs, expandedRefs) {
				t.Errorf("%s ExposedRefs mutated = %v, want %v", id, got.ExposedRefs, expandedRefs)
			}
			if got.ExposureDigest != expandedDigest {
				t.Errorf("%s ExposureDigest mutated = %q, want %q", id, got.ExposureDigest, expandedDigest)
			}
			if got.UpdatedAt == "2020-01-01T00:00:00Z" {
				t.Errorf("%s UpdatedAt was not refreshed on promotion", id)
			}
		}

		synced, err := tx.Session("sess-already-synced")
		if err != nil {
			return err
		}
		if synced.UpdatedAt != "2020-01-01T00:00:00Z" {
			t.Errorf("sess-already-synced UpdatedAt = %q, want unchanged no-op without write", synced.UpdatedAt)
		}

		for _, tc := range []struct {
			id   string
			want []string
		}{
			{id: "sess-awaiting", want: nil},
			{id: "sess-sealed", want: initialRefs},
			{id: "sess-fresh-only", want: nil},
			{id: "sess-revoked", want: initialRefs},
			{id: "sess-quarantined", want: initialRefs},
		} {
			got, err := tx.Session(tc.id)
			if err != nil {
				return err
			}
			if !slices.Equal(got.AcknowledgedExposedRefs, tc.want) {
				t.Errorf("%s unexpectedly promoted AcknowledgedExposedRefs = %v, want %v", tc.id, got.AcknowledgedExposedRefs, tc.want)
			}
			if got.UpdatedAt != "2020-01-01T00:00:00Z" {
				t.Errorf("%s UpdatedAt = %q, want unchanged no-op", tc.id, got.UpdatedAt)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestSessionFingerprintInvalidatesOnSharedSkillSnapshotChangeForProjectOnlyRun(t *testing.T) {
	t.Parallel()
	db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	now := domid.Now()
	ws := domws.Workspace{ID: "ws-shared-fp", Name: "shared-fp", Revision: 1, CreatedAt: now}
	member := domws.Agent{ID: "agent-shared-fp", DisplayName: "Dev", Handle: "dev", Executor: "claude", Model: "default", Revision: 1}
	th := domconv.Thread{ID: "thread-shared-fp", WorkspaceID: ws.ID, Title: "th", AgentIDs: []string{member.ID}, CoordinatorID: member.ID, Revision: 1, UpdatedAt: now}
	adapter := session.AdapterMeta{
		Adapter: "claude-stream-json", Program: "claude", Identity: "claude-v1", Version: "1.0",
		Capabilities: []string{"session_resume_ack=supported"},
	}
	conn := session.ConnectionMeta{ResolvedModel: "claude-sonnet", Identity: "conn-1"}

	var sess1, sess1Reuse, sess2 domexec.ExecutionSession
	var legacy1, legacy2 domexec.ExecutionSession
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(ws); err != nil {
			return err
		}
		if err := tx.SaveAgent(member); err != nil {
			return err
		}
		if err := tx.SaveThread(th); err != nil {
			return err
		}

		// Modern Run 1: all built-ins disabled ([]), only project skill enabled.
		run1 := domexec.Run{
			ID: "run-proj-1", WorkspaceID: ws.ID, ThreadID: th.ID, Workspace: ws,
			SkillIDs: []string{}, SkillVersions: map[string]string{"proj-local": "proj-v1"},
			SkillSnapshot: "snap-shared-v1", PermissionEpoch: 1, Status: "running", CreatedAt: now,
		}
		step1 := domexec.Step{ID: "step-proj-1", RunID: run1.ID, AgentID: member.ID, Role: "engineer", Status: "running"}
		if err := tx.InsertRun(run1, "idem-proj-1", "h-proj-1"); err != nil {
			return err
		}
		if err := tx.SaveStep(step1); err != nil {
			return err
		}
		sess1, err = session.Prepare(tx, session.PrepareInput{
			Run: run1, Step: step1, Member: member, Adapter: adapter, Connection: conn,
			EnabledSkills: []string{"proj-local"},
		})
		if err != nil {
			return err
		}
		if err := tx.SaveSession(sess1); err != nil {
			return err
		}
		att1 := domexec.Attempt{ID: "att-proj-1", RunID: run1.ID, StepID: step1.ID, Number: 1, ExecutionSessionRef: sess1.ID, SessionFingerprint: sess1.Fingerprint, Status: "succeeded", StartedAt: now}
		if err := tx.SaveAttempt(att1); err != nil {
			return err
		}
		if err := session.RecordAck(tx, att1, "native-proj-sess-1"); err != nil {
			return err
		}
		run1.Status = "succeeded"
		if err := tx.SaveRun(run1); err != nil {
			return err
		}

		// Modern Run 1b: identical SkillSnapshot -> must reuse sess1.
		run1b := run1
		run1b.ID = "run-proj-1b"
		run1b.Status = "running"
		step1b := domexec.Step{ID: "step-proj-1b", RunID: run1b.ID, AgentID: member.ID, Role: "engineer", Status: "running"}
		if err := tx.InsertRun(run1b, "idem-proj-1b", "h-proj-1b"); err != nil {
			return err
		}
		sess1Reuse, err = session.Prepare(tx, session.PrepareInput{
			Run: run1b, Step: step1b, Member: member, Adapter: adapter, Connection: conn,
			EnabledSkills: []string{"proj-local"},
		})
		if err != nil {
			return err
		}
		run1b.Status = "succeeded"
		if err := tx.SaveRun(run1b); err != nil {
			return err
		}

		// Modern Run 2: same proj-local@proj-v1, but _shared changed -> new SkillSnapshot.
		run2 := run1
		run2.ID = "run-proj-2"
		run2.Status = "running"
		run2.SkillSnapshot = "snap-shared-v2"
		step2 := domexec.Step{ID: "step-proj-2", RunID: run2.ID, AgentID: member.ID, Role: "engineer", Status: "running"}
		if err := tx.InsertRun(run2, "idem-proj-2", "h-proj-2"); err != nil {
			return err
		}
		sess2, err = session.Prepare(tx, session.PrepareInput{
			Run: run2, Step: step2, Member: member, Adapter: adapter, Connection: conn,
			EnabledSkills: []string{"proj-local"},
		})
		if err != nil {
			return err
		}

		// Legacy Runs (SkillIDs == nil): SkillSnapshot is excluded from fingerprint so
		// historical sessions remain reusable across upgrade.
		thLegacy := domconv.Thread{ID: "thread-legacy-fp", WorkspaceID: ws.ID, Title: "legacy", AgentIDs: []string{member.ID}, CoordinatorID: member.ID, Revision: 1, UpdatedAt: now}
		if err := tx.SaveThread(thLegacy); err != nil {
			return err
		}
		legRun1 := domexec.Run{
			ID: "run-legacy-1", WorkspaceID: ws.ID, ThreadID: thLegacy.ID, Workspace: ws,
			SkillIDs: nil, SkillVersions: map[string]string{"proj-local": "proj-v1"},
			SkillSnapshot: "legacy-snap-a", PermissionEpoch: 1, Status: "running", CreatedAt: now,
		}
		legStep1 := domexec.Step{ID: "step-legacy-1", RunID: legRun1.ID, AgentID: member.ID, Role: "engineer", Status: "running"}
		if err := tx.InsertRun(legRun1, "idem-leg-1", "h-leg-1"); err != nil {
			return err
		}
		if err := tx.SaveStep(legStep1); err != nil {
			return err
		}
		legacy1, err = session.Prepare(tx, session.PrepareInput{
			Run: legRun1, Step: legStep1, Member: member, Adapter: adapter, Connection: conn,
			EnabledSkills: []string{"proj-local"},
		})
		if err != nil {
			return err
		}
		if err := tx.SaveSession(legacy1); err != nil {
			return err
		}
		legAtt1 := domexec.Attempt{ID: "att-leg-1", RunID: legRun1.ID, StepID: legStep1.ID, Number: 1, ExecutionSessionRef: legacy1.ID, SessionFingerprint: legacy1.Fingerprint, Status: "succeeded", StartedAt: now}
		if err := tx.SaveAttempt(legAtt1); err != nil {
			return err
		}
		if err := session.RecordAck(tx, legAtt1, "native-legacy-sess-1"); err != nil {
			return err
		}
		legRun1.Status = "succeeded"
		if err := tx.SaveRun(legRun1); err != nil {
			return err
		}
		legRun2 := legRun1
		legRun2.ID = "run-legacy-2"
		legRun2.Status = "running"
		legRun2.SkillSnapshot = "legacy-snap-b"
		legStep2 := domexec.Step{ID: "step-legacy-2", RunID: legRun2.ID, AgentID: member.ID, Role: "engineer", Status: "running"}
		if err := tx.InsertRun(legRun2, "idem-leg-2", "h-leg-2"); err != nil {
			return err
		}
		legacy2, err = session.Prepare(tx, session.PrepareInput{
			Run: legRun2, Step: legStep2, Member: member, Adapter: adapter, Connection: conn,
			EnabledSkills: []string{"proj-local"},
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}

	if sess1Reuse.ID != sess1.ID || sess1Reuse.NativeSessionID != "native-proj-sess-1" {
		t.Fatalf("expected identical modern SkillSnapshot to reuse sess1: got id=%s native=%q, want id=%s", sess1Reuse.ID, sess1Reuse.NativeSessionID, sess1.ID)
	}
	if sess2.Fingerprint == sess1.Fingerprint {
		t.Fatalf("expected modern SkillSnapshot change (_shared mutation) to change session fingerprint, both were %s", sess1.Fingerprint)
	}
	if sess2.ID == sess1.ID || sess2.NativeSessionID != "" {
		t.Fatalf("expected modern SkillSnapshot change to open a fresh session, got id=%s native=%q (old=%s)", sess2.ID, sess2.NativeSessionID, sess1.ID)
	}
	if legacy2.Fingerprint != legacy1.Fingerprint || legacy2.ID != legacy1.ID || legacy2.NativeSessionID != "native-legacy-sess-1" {
		t.Fatalf("expected legacy Run (SkillIDs==nil) to preserve fingerprint and reuse session: leg1=(%s,%s) leg2=(%s,%s,%q)", legacy1.ID, legacy1.Fingerprint, legacy2.ID, legacy2.Fingerprint, legacy2.NativeSessionID)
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
