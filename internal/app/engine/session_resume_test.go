package engine

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/AcSunday/cocogem/internal/app/permissionsvc"
	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	"github.com/AcSunday/cocogem/internal/session"

	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func TestManagedSessionResumesWithExactDeltaAfterProcessRestart(t *testing.T) {
	databasePath := filepath.Join(t.TempDir(), "state.sqlite")
	db, err := store.Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	run := seedCustomRun(t, db, []customStepSpec{{Agent: 0, Role: "developer", Instruction: "implement the accepted objective"}})
	created := attachSessionTask(t, db, &run)
	service := tasksvc.New(db, nil)
	if _, err := setGlobalMode(t, db, service, domperm.ExecutionFullAccess); err != nil {
		t.Fatal(err)
	}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		current, err := tx.Run(run.ID)
		if err != nil {
			return err
		}
		if err := service.Perms().EnsureRunAuthorization(tx, &current, "full-access-choice"); err != nil {
			return err
		}
		manifest, err := service.PrepareContextInTx(tx, current.TaskID, current.TaskRevision, tasksvc.ContextHostInput(current))
		if err != nil {
			return err
		}
		current.ContextRef = manifest.ID
		if err := tx.SaveRun(current); err != nil {
			return err
		}
		run = current
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	const nativeID = "11111111-1111-4111-8111-111111111111"
	var mu sync.Mutex
	requests := []contract.Request{}
	runner := nativeRunnerFunc(func(_ context.Context, request contract.Request, _ contract.Execute, observe contract.Observe) error {
		mu.Lock()
		requests = append(requests, request)
		mu.Unlock()
		if request.SessionMode == "resume" && request.SessionID != nativeID {
			return observe("native_session", map[string]any{"session_id": "22222222-2222-4222-8222-222222222222", "mode": "resume"})
		}
		if err := observe("native_session", map[string]any{"session_id": nativeID, "mode": request.SessionMode}); err != nil {
			return err
		}
		return observe("text", map[string]any{"text": "managed work completed"})
	})
	checker := sessionChecker{
		adapter:    contract.AdapterInfo{ID: "claude", Supported: true, Installed: true, Version: "2.1.318", Identity: "claude-v1", Adapter: "claude-stream-json", Capabilities: []string{"stream_json", "managed_session", "session_resume_ack=supported"}},
		connection: contract.ConnectionInfo{ResolvedModel: "claude-actual", Identity: "claude-provider"},
	}
	firstEngine := Engine{Store: db, Runners: map[string]contract.Runner{"claude": runner}, Adapters: checker}
	firstCancel, firstWait := startEngine(t, &firstEngine)
	if got := awaitRun(t, db, run.ID); got.Status != "succeeded" {
		firstCancel()
		firstWait()
		t.Fatalf("first managed run = %+v", got)
	}
	firstCancel()
	firstWait()
	firstAttempt := loadAttempts(t, db, run.ID)[0]
	if firstAttempt.SessionMode != "fresh" || firstAttempt.SessionID != nativeID || firstAttempt.ExecutionSessionRef == "" {
		t.Fatalf("first managed attempt = %+v", firstAttempt)
	}
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		session, err := tx.Session(firstAttempt.ExecutionSessionRef)
		if err != nil {
			return err
		}
		if session.Acknowledgement != "fresh_acknowledged" || len(session.AcknowledgedExposedRefs) == 0 {
			t.Fatalf("initial input was not acknowledged: %+v", session)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopen both the durable work record and the server-owned CLI session root,
	// as a new server process would after a restart.
	db, err = store.Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service = tasksvc.New(db, nil)
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		return tx.SaveDataset(domtask.DatasetManifest{
			ID: "new-runtime-constraint", WorkspaceID: run.WorkspaceID, TaskID: run.TaskID, Revision: 1,
			SourceRefs: []string{}, Schema: "新增约束：续接必须保留现有幂等键", MissingRules: "none",
			Visibility: "project", CreatedAt: domid.Now(),
		})
	}); err != nil {
		t.Fatal(err)
	}
	second := run
	second.ID = "managed-resume-run"
	second.Status = "queued"
	second.CreatedAt = domid.Now()
	second.StartedAt, second.FinishedAt = "", ""
	second.Delivery = &domconv.Delivery{MessageIDs: []string{}, ArtifactRefs: []domconv.ArtifactRef{}}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := service.Perms().EnsureRunAuthorization(tx, &second, "resume-source"); err != nil {
			return err
		}
		manifest, err := service.PrepareContextInTx(tx, second.TaskID, second.TaskRevision, tasksvc.ContextHostInput(second))
		if err != nil {
			return err
		}
		second.ContextRef = manifest.ID
		second.InputDigest = tasksvc.ContextInputDigest(created, manifest, "resume-source", second.Input)
		if err := tx.InsertRun(second, "managed-resume-key", "managed-resume-hash"); err != nil {
			return err
		}
		return tx.SaveStep(domexec.Step{ID: "managed-resume-step", RunID: second.ID, AgentID: run.Agents[0].ID, AgentName: run.Agents[0].DisplayName, Role: "developer", Instruction: "continue with the new accepted constraint", Status: "pending"})
	}); err != nil {
		t.Fatal(err)
	}
	secondEngine := Engine{Store: db, Runners: map[string]contract.Runner{"claude": runner}, Adapters: checker}
	secondCancel, secondWait := startEngine(t, &secondEngine)
	defer secondWait()
	if got := awaitRun(t, db, second.ID); got.Status != "succeeded" {
		secondCancel()
		t.Fatalf("resumed managed run = %+v", got)
	}
	secondCancel()
	secondAttempt := loadAttempts(t, db, second.ID)[0]
	if secondAttempt.ExecutionSessionRef != firstAttempt.ExecutionSessionRef || secondAttempt.SessionMode != "resume" || secondAttempt.SessionID != nativeID {
		t.Fatalf("restart did not resume the exact execution session: first=%+v second=%+v", firstAttempt, secondAttempt)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(requests) != 2 {
		t.Fatalf("captured %d requests, want fresh and resume", len(requests))
	}
	freshText := requests[0].Messages[0].Content[0].Text
	resumeText := requests[1].Messages[0].Content[0].Text
	if strings.Contains(freshText, "session_delta/v1") || !strings.Contains(freshText, created.Revision.Goal) {
		t.Fatalf("fresh request did not carry the full work input: %s", freshText)
	}
	for _, wanted := range []string{"session_delta/v1", "新增约束：续接必须保留现有幂等键", "new-runtime-constraint", "continue with the new accepted constraint"} {
		if !strings.Contains(resumeText, wanted) {
			t.Fatalf("resume delta omitted %q: %s", wanted, resumeText)
		}
	}
	if requests[1].SessionKey == "" || requests[1].SessionKey != requests[0].SessionKey || requests[1].SessionContextEpoch <= requests[0].SessionContextEpoch {
		t.Fatalf("managed session key or context epoch regressed: first=%+v second=%+v", requests[0], requests[1])
	}
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		session, err := tx.Session(firstAttempt.ExecutionSessionRef)
		if err != nil {
			return err
		}
		if session.Acknowledgement != "resume_acknowledged" || session.ContextEpoch != requests[1].SessionContextEpoch {
			t.Fatalf("resume receipt was not persisted: %+v", session)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestManagedSessionReuseBoundaries(t *testing.T) {
	session := domexec.ExecutionSession{ID: "managed", TaskID: "task", MemberID: "member", Role: "developer", ExecutionBranch: "branch", Fingerprint: "fingerprint", VisibilityEpoch: 3, NativeSessionID: "native", Acknowledgement: "fresh_acknowledged", Status: "active"}
	if !sessionReuseEligible(session, session.Fingerprint, session.VisibilityEpoch) {
		t.Fatal("acknowledged session should be eligible at the same boundary")
	}
	for _, test := range []struct {
		name        string
		fingerprint string
		epoch       int
		mutate      func(*domexec.ExecutionSession)
	}{
		{name: "model or task fingerprint", fingerprint: "other", epoch: 3},
		{name: "visibility epoch", fingerprint: "fingerprint", epoch: 4},
		{name: "role", fingerprint: "fingerprint", epoch: 3, mutate: func(s *domexec.ExecutionSession) { s.Role = "reviewer" }},
		{name: "execution branch", fingerprint: "fingerprint", epoch: 3, mutate: func(s *domexec.ExecutionSession) { s.ExecutionBranch = "other" }},
		{name: "member", fingerprint: "fingerprint", epoch: 3, mutate: func(s *domexec.ExecutionSession) { s.MemberID = "other" }},
		{name: "unacknowledged", fingerprint: "fingerprint", epoch: 3, mutate: func(s *domexec.ExecutionSession) { s.Acknowledgement = "awaiting_runner_ack" }},
		{name: "revoked", fingerprint: "fingerprint", epoch: 3, mutate: func(s *domexec.ExecutionSession) { s.Status = "revoked" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			candidate := session
			if test.mutate != nil {
				test.mutate(&candidate)
			}
			eligible := candidate.MemberID == session.MemberID && candidate.Role == session.Role && candidate.ExecutionBranch == session.ExecutionBranch && sessionReuseEligible(candidate, test.fingerprint, test.epoch)
			if eligible {
				t.Fatalf("session crossed a managed reuse boundary: %+v", candidate)
			}
		})
	}
}

// setGlobalMode changes the one global permission policy used by a Run.
func setGlobalMode(t *testing.T, db *store.Store, service *tasksvc.Service, mode string) (domws.Settings, error) {
	t.Helper()
	var current domws.Settings
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		var err error
		current, err = tx.Settings()
		return err
	}); err != nil {
		return current, err
	}
	change, err := service.Perms().UpdateSettings(t.Context(), current.Revision, permissionsvc.SettingsPatch{ExecutionMode: &mode})
	return change.Settings, err
}

func TestManagedSessionMidTurnCapturedSourcePromotesOnlyOnSuccessAndPreservesDisclosure(t *testing.T) {
	databasePath := filepath.Join(t.TempDir(), "state.sqlite")
	db, err := store.Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	run1 := seedCustomRun(t, db, []customStepSpec{{Agent: 0, Role: "developer", Instruction: "read file on turn 1"}})
	created := attachSessionTask(t, db, &run1)
	service := tasksvc.New(db, nil)
	if _, err := setGlobalMode(t, db, service, domperm.ExecutionFullAccess); err != nil {
		t.Fatal(err)
	}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		current, err := tx.Run(run1.ID)
		if err != nil {
			return err
		}
		if err := service.Perms().EnsureRunAuthorization(tx, &current, "turn1-auth"); err != nil {
			return err
		}
		manifest, err := service.PrepareContextInTx(tx, current.TaskID, current.TaskRevision, tasksvc.ContextHostInput(current))
		if err != nil {
			return err
		}
		current.ContextRef = manifest.ID
		if err := tx.SaveRun(current); err != nil {
			return err
		}
		run1 = current
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	const (
		nativeID     = "33333333-3333-4333-8333-333333333333"
		turn1Content = "TURN1_MID_TURN_SOURCE_BODY_UNIQUE_MARKER"
		turn2Content = "TURN2_FAILED_CAPTURE_BODY_UNIQUE_MARKER"
	)
	var mu sync.Mutex
	requests := []contract.Request{}
	turn := 0
	runner := nativeRunnerFunc(func(_ context.Context, request contract.Request, _ contract.Execute, observe contract.Observe) error {
		mu.Lock()
		turn++
		currentTurn := turn
		requests = append(requests, request)
		mu.Unlock()
		if err := observe("native_session", map[string]any{"session_id": nativeID, "mode": request.SessionMode}); err != nil {
			return err
		}
		switch currentTurn {
		case 1:
			if err := observe("tool_finished", map[string]any{
				"origin":       "native",
				"tool_call_id": "call-turn1-read",
				"name":         "Read",
				"status":       "ok",
				"input":        map[string]any{"file_path": "turn1.txt"},
				"output":       turn1Content,
			}); err != nil {
				return err
			}
			return observe("text", map[string]any{"text": "turn 1 done"})
		case 2:
			if err := observe("tool_finished", map[string]any{
				"origin":       "native",
				"tool_call_id": "call-turn2-read",
				"name":         "Read",
				"status":       "ok",
				"input":        map[string]any{"file_path": "turn2.txt"},
				"output":       turn2Content,
			}); err != nil {
				return err
			}
			return errors.New("simulated transient turn 2 failure")
		default:
			return observe("text", map[string]any{"text": "turn 3 done"})
		}
	})
	checker := sessionChecker{
		adapter: contract.AdapterInfo{
			ID: "claude", Supported: true, Installed: true, Version: "2.1.318",
			Identity: "claude-v1", Adapter: "claude-stream-json",
			Capabilities: []string{"stream_json", "managed_session", "session_resume_ack=supported"},
		},
		connection: contract.ConnectionInfo{ResolvedModel: "claude-actual", Identity: "claude-provider"},
	}

	eng := Engine{Store: db, Runners: map[string]contract.Runner{"claude": runner}, Adapters: checker}
	cancel, wait := startEngine(t, &eng)
	defer func() {
		cancel()
		wait()
	}()

	if got := awaitRun(t, db, run1.ID); got.Status != "succeeded" {
		t.Fatalf("turn 1 run = %+v", got)
	}
	firstAttempt := loadAttempts(t, db, run1.ID)[0]

	var turn1Source domconv.Source
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		sources, err := tx.Sources(run1.ThreadID)
		if err != nil {
			return err
		}
		for _, src := range sources {
			if src.Content == turn1Content {
				turn1Source = src
				break
			}
		}
		if turn1Source.ID == "" {
			t.Fatalf("turn 1 captured source not found in thread sources (%d total)", len(sources))
		}
		sess, err := tx.Session(firstAttempt.ExecutionSessionRef)
		if err != nil {
			return err
		}
		turn1Ref := "source_id:" + turn1Source.ID + ":" + turn1Source.ContentDigest
		if !slices.Contains(sess.ExposedRefs, turn1Ref) {
			t.Errorf("turn 1 ExposedRefs missing %q: %v", turn1Ref, sess.ExposedRefs)
		}
		if !slices.Contains(sess.AcknowledgedExposedRefs, turn1Ref) {
			t.Errorf("turn 1 succeeded but AcknowledgedExposedRefs missing mid-turn ref %q: %v", turn1Ref, sess.AcknowledgedExposedRefs)
		}
		if sess.ExposureDigest != permissionsvc.ExposureRefsDigest(sess.ExposedRefs) {
			t.Errorf("turn 1 ExposureDigest mismatch: got %q want %q", sess.ExposureDigest, permissionsvc.ExposureRefsDigest(sess.ExposedRefs))
		}
		task, err := tx.Task(run1.TaskID)
		if err != nil {
			return err
		}
		vis, exp, err := permissionsvc.DerivedMessageDisclosure(tx, task, firstAttempt.ID, nil)
		if err != nil {
			t.Errorf("DerivedMessageDisclosure(turn 1) failed: %v", err)
		} else if vis != "task_chain" || exp == "" {
			t.Errorf("DerivedMessageDisclosure(turn 1) = (%q, %q), want (task_chain, non-empty)", vis, exp)
		}
		inhVis, inhExp, err := permissionsvc.InheritAttemptDisclosure(tx, run1, firstAttempt.ID, nil)
		if err != nil {
			t.Errorf("InheritAttemptDisclosure(turn 1) failed: %v", err)
		} else if inhVis != "task_chain" || inhExp == "" {
			t.Errorf("InheritAttemptDisclosure(turn 1) = (%q, %q), want (task_chain, non-empty)", inhVis, inhExp)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	queueNextRun := func(id, stepID, instruction string) domexec.Run {
		next := run1
		next.ID = id
		next.Status = "queued"
		next.CreatedAt = domid.Now()
		next.StartedAt, next.FinishedAt = "", ""
		next.Delivery = &domconv.Delivery{MessageIDs: []string{}, ArtifactRefs: []domconv.ArtifactRef{}}
		if err := db.Write(t.Context(), func(tx *store.Tx) error {
			if err := service.Perms().EnsureRunAuthorization(tx, &next, id+"-auth"); err != nil {
				return err
			}
			manifest, err := service.PrepareContextInTx(tx, next.TaskID, next.TaskRevision, tasksvc.ContextHostInput(next))
			if err != nil {
				return err
			}
			next.ContextRef = manifest.ID
			next.InputDigest = tasksvc.ContextInputDigest(created, manifest, id+"-auth", next.Input)
			if err := tx.InsertRun(next, id+"-key", id+"-hash"); err != nil {
				return err
			}
			return tx.SaveStep(domexec.Step{
				ID: stepID, RunID: next.ID,
				AgentID: run1.Agents[0].ID, AgentName: run1.Agents[0].DisplayName,
				Role: "developer", Instruction: instruction, Status: "pending",
			})
		}); err != nil {
			t.Fatal(err)
		}
		return next
	}

	run2 := queueNextRun("midturn-resume-run-2", "midturn-resume-step-2", "continue on turn 2")
	if got := awaitRun(t, db, run2.ID); got.Status != "failed" {
		t.Fatalf("turn 2 run = %+v, want failed", got)
	}
	secondAttempt := loadAttempts(t, db, run2.ID)[0]
	if secondAttempt.ExecutionSessionRef != firstAttempt.ExecutionSessionRef || secondAttempt.SessionMode != "resume" {
		t.Fatalf("turn 2 did not resume turn 1 session: first=%+v second=%+v", firstAttempt, secondAttempt)
	}

	mu.Lock()
	turn2Prompt := requests[1].Messages[0].Content[0].Text
	mu.Unlock()
	_, turn2RawJSON, ok := strings.Cut(turn2Prompt, "\n")
	if !ok {
		t.Fatalf("turn 2 prompt missing session_delta JSON: %q", turn2Prompt)
	}
	var turn2Delta session.DeltaPayload
	if err := json.Unmarshal([]byte(turn2RawJSON), &turn2Delta); err != nil {
		t.Fatalf("unmarshal turn 2 delta: %v", err)
	}
	if turn2Delta.Protocol != "session_delta/v1" {
		t.Fatalf("turn 2 protocol = %q, want session_delta/v1", turn2Delta.Protocol)
	}
	if strings.Contains(turn2Prompt, turn1Content) {
		t.Errorf("turn 2 session_delta/v1 inlined turn 1 captured source body %q", turn1Content)
	}
	for _, work := range turn2Delta.NewOrChangedWork {
		if work.Ref == turn1Source.ID {
			t.Errorf("turn 2 session_delta/v1 re-emitted turn 1 captured source %q: %+v", turn1Source.ID, work)
		}
	}

	var turn2Source domconv.Source
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		sources, err := tx.Sources(run1.ThreadID)
		if err != nil {
			return err
		}
		for _, src := range sources {
			if src.Content == turn2Content {
				turn2Source = src
				break
			}
		}
		if turn2Source.ID == "" {
			t.Fatalf("turn 2 captured source not found in thread sources")
		}
		sess, err := tx.Session(firstAttempt.ExecutionSessionRef)
		if err != nil {
			return err
		}
		turn2Ref := "source_id:" + turn2Source.ID + ":" + turn2Source.ContentDigest
		if !slices.Contains(sess.ExposedRefs, turn2Ref) {
			t.Errorf("failed turn 2 ExposedRefs missing %q: %v", turn2Ref, sess.ExposedRefs)
		}
		if slices.Contains(sess.AcknowledgedExposedRefs, turn2Ref) {
			t.Errorf("failed turn 2 must NOT promote %q into AcknowledgedExposedRefs: %v", turn2Ref, sess.AcknowledgedExposedRefs)
		}
		if sess.ExposureDigest != permissionsvc.ExposureRefsDigest(sess.ExposedRefs) {
			t.Errorf("post-turn-2 ExposureDigest mismatch: got %q want %q", sess.ExposureDigest, permissionsvc.ExposureRefsDigest(sess.ExposedRefs))
		}
		task, err := tx.Task(run1.TaskID)
		if err != nil {
			return err
		}
		if _, _, err := permissionsvc.DerivedMessageDisclosure(tx, task, secondAttempt.ID, nil); err != nil {
			t.Errorf("DerivedMessageDisclosure(turn 2) failed: %v", err)
		}
		if _, _, err := permissionsvc.InheritAttemptDisclosure(tx, run2, secondAttempt.ID, nil); err != nil {
			t.Errorf("InheritAttemptDisclosure(turn 2) failed: %v", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	run3 := queueNextRun("midturn-resume-run-3", "midturn-resume-step-3", "continue on turn 3")
	if got := awaitRun(t, db, run3.ID); got.Status != "succeeded" {
		t.Fatalf("turn 3 run = %+v, want succeeded", got)
	}
	mu.Lock()
	turn3Prompt := requests[2].Messages[0].Content[0].Text
	mu.Unlock()
	_, turn3RawJSON, ok := strings.Cut(turn3Prompt, "\n")
	if !ok {
		t.Fatalf("turn 3 prompt missing session_delta JSON: %q", turn3Prompt)
	}
	var turn3Delta session.DeltaPayload
	if err := json.Unmarshal([]byte(turn3RawJSON), &turn3Delta); err != nil {
		t.Fatalf("unmarshal turn 3 delta: %v", err)
	}
	if strings.Contains(turn3Prompt, turn2Content) {
		t.Errorf("turn 3 session_delta/v1 inlined turn 2 source body %q", turn2Content)
	}
	sawTurn2RefOnly := false
	for _, work := range turn3Delta.NewOrChangedWork {
		if work.Ref == turn1Source.ID {
			t.Errorf("turn 3 session_delta/v1 re-emitted turn 1 source %q", turn1Source.ID)
		}
		if work.Ref == turn2Source.ID {
			if work.Kind != "source" || work.Content != "" || work.Digest != turn2Source.ContentDigest {
				t.Errorf("turn 3 source entry for unacknowledged turn 2 capture = %+v, want ref-only with empty Content", work)
			}
			sawTurn2RefOnly = true
		}
	}
	if !sawTurn2RefOnly {
		t.Errorf("turn 3 session_delta/v1 missed unacknowledged turn 2 source ref %q: %+v", turn2Source.ID, turn3Delta.NewOrChangedWork)
	}
}
