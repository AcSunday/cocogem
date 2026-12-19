package engine

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/AcSunday/cocogem/internal/adapter"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/proc"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func TestProcessUncertainInterruptsAndResumeRequiresOwnership(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	run := seedCustomRun(t, s, []customStepSpec{{Agent: 0, Role: "responder", Instruction: "stream"}})
	var calls atomic.Int32
	runner := nativeRunnerFunc(func(context.Context, contract.Request, contract.Execute, contract.Observe) error {
		calls.Add(1)
		// Native streamProcess filters cancellation-derived stdio/wait noise at
		// its boundary; only typed uncertainty and the cancellation remain.
		return errors.Join(
			&adapter.Failure{Kind: adapter.FailureProcessUncertain, Reason: "owned process group cleanup could not be verified"},
			context.Canceled,
		)
	})
	e := Engine{Store: s, Runners: map[string]contract.Runner{"claude": runner}}
	cancel, wait := startEngine(t, &e)
	defer wait()
	defer cancel()
	got := awaitRun(t, s, run.ID)
	if got.Status != "interrupted" {
		t.Fatalf("pure process uncertainty did not preserve a checkpoint: %+v", got)
	}
	attempts := loadAttempts(t, s, run.ID)
	if len(attempts) != 1 {
		t.Fatalf("attempts=%+v", attempts)
	}
	attempt := attempts[0]
	if attempt.Status != "uncertain" || attempt.FailureKind != string(adapter.FailureProcessUncertain) || attempt.Recovery != recoveryProcessUncertain {
		t.Fatalf("process uncertainty was not recorded on the attempt: %+v", attempt)
	}
	if attempt.Process != nil {
		t.Fatalf("fixture unexpectedly recorded process ownership: %+v", attempt.Process)
	}
	// The machine path stopped and never replayed the unobserved effect.
	if calls.Load() != 1 {
		t.Fatalf("an uncertain group was redispatched automatically: %d calls", calls.Load())
	}
	// A human resume is the explicit unlock for this exact candidate state.
	if _, err := e.Resume(t.Context(), run.ID); err != nil {
		t.Fatalf("human resume was refused: %v", err)
	}
	stored := awaitRun(t, s, run.ID)
	if stored.Status == "interrupted" && strings.Contains(stored.Error, "recovery_uncertain_process") {
		t.Fatalf("human resume left the run blocked: %+v", stored)
	}
}

func TestProcessUncertainBesideConfirmedFailureStillFailsRun(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	run := seedCustomRun(t, s, []customStepSpec{{Agent: 0, Role: "responder", Instruction: "auth"}})
	process := &adapter.Failure{Kind: adapter.FailureProcessUncertain, Reason: "owned process group cleanup could not be verified"}
	auth := &adapter.Failure{Kind: adapter.FailureAuthentication, Reason: "provider rejected the request"}
	runner := nativeRunnerFunc(func(context.Context, contract.Request, contract.Execute, contract.Observe) error {
		return errors.Join(process, auth, context.Canceled)
	})
	e := Engine{Store: s, Runners: map[string]contract.Runner{"claude": runner}}
	cancel, wait := startEngine(t, &e)
	defer wait()
	defer cancel()
	got := awaitRun(t, s, run.ID)
	if got.Status != "failed" || got.FailureKind != string(adapter.FailureAuthentication) {
		t.Fatalf("independent authentication failure was masked: %+v", got)
	}
	steps, err := loadSteps(t, s, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if steps[0].FailureKind != string(adapter.FailureAuthentication) ||
		!strings.Contains(steps[0].Error, string(adapter.FailureProcessUncertain)) ||
		!strings.Contains(steps[0].Error, string(adapter.FailureAuthentication)) {
		t.Fatalf("step lost one of the joined failures: %+v", steps[0])
	}
	attempts := loadAttempts(t, s, run.ID)
	if attempts[0].Recovery != recoveryProcessUncertain || !strings.Contains(attempts[0].Error, string(adapter.FailureProcessUncertain)) {
		t.Fatalf("process uncertainty was not preserved on the attempt: %+v", attempts[0])
	}
}

func TestProcessUncertainRequestsCheckpointForSibling(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	run := seedCustomRun(t, s, []customStepSpec{{Agent: 0, Role: "A", Instruction: "uncertain"}, {Agent: 1, Role: "B", Instruction: "sibling"}})
	var releaseOnce sync.Once
	release := make(chan struct{})
	var calls atomic.Int32
	runner := nativeRunnerFunc(func(ctx context.Context, request contract.Request, _ contract.Execute, _ contract.Observe) error {
		calls.Add(1)
		if strings.Contains(request.System, "role=A ") {
			select {
			case <-release:
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(5 * time.Second):
				return errors.New("sibling never started")
			}
			return errors.Join(&adapter.Failure{Kind: adapter.FailureProcessUncertain, Reason: "group uncertain"}, context.Canceled)
		}
		releaseOnce.Do(func() { close(release) })
		<-ctx.Done()
		return ctx.Err()
	})
	e := Engine{Store: s, Runners: map[string]contract.Runner{"claude": runner}}
	cancel, wait := startEngine(t, &e)
	defer wait()
	defer cancel()
	got := awaitRun(t, s, run.ID)
	if got.Status != "interrupted" || calls.Load() != 2 {
		t.Fatalf("checkpoint did not converge both attempts: %+v calls=%d", got, calls.Load())
	}
	steps, err := loadSteps(t, s, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range steps {
		if step.Status != "interrupted" {
			t.Fatalf("sibling was not stopped by the checkpoint: %+v", step)
		}
	}
}

func TestPersistedDescendantsBlockDeleteResumeAndReconcileOnRestart(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("unix process tree test")
	}
	s, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	// Spawn a detached child standing in for an escaped PTY descendant whose
	// original root CLI process has already exited before server restart.
	child := exec.Command("sleep", "30")
	child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	childReaped := false
	t.Cleanup(func() {
		if !childReaped {
			if child.Process != nil {
				_ = child.Process.Kill()
			}
			_ = child.Wait()
		}
	})
	childID, err := proc.Inspect(child.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}

	run := seedCustomRun(t, s, []customStepSpec{{Agent: 0, Role: "responder", Instruction: "descendants"}})
	steps, err := loadSteps(t, s, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	staleProgress := "2026-12-19T04:43:16Z"
	attempt := domexec.Attempt{
		ID:           domid.NewID(),
		RunID:        run.ID,
		StepID:       steps[0].ID,
		Number:       1,
		Status:       "running",
		Executor:     "agy",
		Model:        "gemini-helium",
		StartedAt:    domid.Now(),
		LastProgress: staleProgress,
		LivenessWarning: &domexec.LivenessWarning{
			State:          "stalled",
			SilenceSeconds: 900,
			LastEventType:  "tool",
			ProcessAlive:   true,
			ObservedAt:     "2026-12-19T04:58:17Z",
		},
		// Root PID 999998 is not running, only the escaped descendant is alive.
		Process: &domexec.ProcessRef{
			PID:   999998,
			PGID:  999998,
			Start: "Mon Jan  1 00:00:00 2001",
		},
	}
	if err := s.Write(t.Context(), func(tx *store.Tx) error {
		return tx.SaveAttempt(attempt)
	}); err != nil {
		t.Fatal(err)
	}

	e := &Engine{Store: s}
	// Persist descendant via native_process_descendants and verify it neither
	// advances LastProgress nor clears LivenessWarning.
	rt := &stepRuntime{
		ctx:     t.Context(),
		engine:  e,
		run:     run,
		step:    steps[0],
		agent:   run.Agents[0],
		attempt: attempt,
	}
	if err := rt.observeEvent("native_process_descendants", map[string]any{
		"descendants": []map[string]any{{
			"pid":   childID.PID,
			"ppid":  childID.PPID,
			"pgid":  childID.PGID,
			"start": childID.Start,
		}},
	}); err != nil {
		t.Fatalf("observe native_process_descendants: %v", err)
	}
	attempts := loadAttempts(t, s, run.ID)
	if len(attempts) != 1 || attempts[0].Process == nil || len(attempts[0].Process.Descendants) != 1 {
		t.Fatalf("descendant was not persisted on attempt: %+v", attempts)
	}
	if attempts[0].LastProgress != staleProgress || attempts[0].LivenessWarning == nil {
		t.Fatalf("native_process_descendants falsely refreshed liveness: last=%q warn=%+v", attempts[0].LastProgress, attempts[0].LivenessWarning)
	}

	// Thread deletion guard must see the live escaped descendant.
	alive, err := e.OwnedProcessAlive(t.Context(), run.ThreadID)
	if err != nil || !alive {
		t.Fatalf("OwnedProcessAlive() = (%v, %v), want (true, nil)", alive, err)
	}
	// Resume verification must refuse while the escaped descendant is alive.
	if err := verifyResumeProcesses(attempts, false); !errors.Is(err, ErrRecoveryUncertain) {
		t.Fatalf("verifyResumeProcesses() = %v, want ErrRecoveryUncertain", err)
	}

	// Service restart reconciliation must find and terminate the escaped descendant.
	verdict := e.reconcileAttempt(attempts[0])
	if verdict.uncertain || verdict.status != "interrupted" || verdict.recovery != "owned_process_reclaimed" {
		t.Fatalf("reconcileAttempt() = %+v, want owned_process_reclaimed", verdict)
	}
	_ = child.Wait()
	childReaped = true
	if _, err := proc.Inspect(childID.PID); !errors.Is(err, proc.ErrNotRunning) {
		t.Fatalf("escaped descendant %d survived reconcileAttempt: %v", childID.PID, err)
	}

	// Reused root PID identity mismatch must refuse signaling and mark uncertain.
	liveOther := exec.Command("sleep", "20")
	liveOther.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := liveOther.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if liveOther.Process != nil {
			_ = liveOther.Process.Kill()
		}
		_ = liveOther.Wait()
	})
	reusedAttempt := attempt
	reusedAttempt.Process = &domexec.ProcessRef{
		PID:   liveOther.Process.Pid,
		PGID:  liveOther.Process.Pid,
		Start: "Mon Jan  1 00:00:00 2001",
	}
	reusedVerdict := e.reconcileAttempt(reusedAttempt)
	if !reusedVerdict.uncertain || reusedVerdict.status != "uncertain" {
		t.Fatalf("reconcileAttempt on reused PID = %+v, want uncertain", reusedVerdict)
	}
	if _, err := proc.Inspect(liveOther.Process.Pid); err != nil {
		t.Fatalf("unrelated process %d was signaled despite start mismatch: %v", liveOther.Process.Pid, err)
	}
}

func TestMergeProcessDescendantsPrioritizesLiveAndMarksTruncated(t *testing.T) {
	existing := make([]domexec.ProcessDescendant, 0, maxPersistedProcessDescendants)
	for i := 0; i < maxPersistedProcessDescendants; i++ {
		existing = append(existing, domexec.ProcessDescendant{
			PID:   10000 + i,
			PPID:  1,
			PGID:  10000 + i,
			Start: "Mon Jan  1 00:00:00 2001",
		})
	}
	liveDesc := domexec.ProcessDescendant{
		PID:   99001,
		PPID:  100,
		PGID:  99001,
		Start: "Sat Dec 19 14:00:00 2026",
	}
	merged, truncated := mergeProcessDescendants(existing, []domexec.ProcessDescendant{liveDesc})
	if !truncated {
		t.Fatal("expected truncated=true when unique descendants exceed cap")
	}
	if len(merged) != maxPersistedProcessDescendants {
		t.Fatalf("len(merged) = %d, want %d", len(merged), maxPersistedProcessDescendants)
	}
	if merged[0].PID != liveDesc.PID || merged[0].Start != liveDesc.Start {
		t.Fatalf("live incoming descendant was evicted instead of prioritized: first=%+v", merged[0])
	}
}

func TestVerifyResumeProcessesRefusesFailedAttemptWithUncertainLiveDescendant(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("unix process test")
	}
	child := exec.Command("sleep", "30")
	child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if child.Process != nil {
			_ = child.Process.Kill()
		}
		_ = child.Wait()
	})
	childID, err := proc.Inspect(child.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}

	// Failed attempt (confirmed auth error) carrying Recovery=process_uncertain
	// and a live escaped descendant must NOT be skipped by verifyResumeProcesses.
	attempts := []domexec.Attempt{{
		ID:          domid.NewID(),
		Status:      "failed",
		FailureKind: string(adapter.FailureAuthentication),
		Recovery:    recoveryProcessUncertain,
		Process: &domexec.ProcessRef{
			PID:   999997,
			PGID:  999997,
			Start: "Mon Jan  1 00:00:00 2001",
			Descendants: []domexec.ProcessDescendant{{
				PID:   childID.PID,
				PPID:  childID.PPID,
				PGID:  childID.PGID,
				Start: childID.Start,
			}},
		},
	}}
	if err := verifyResumeProcesses(attempts, false); !errors.Is(err, ErrRecoveryUncertain) {
		t.Fatalf("verifyResumeProcesses(failed+uncertain, false) = %v, want ErrRecoveryUncertain", err)
	}
	// Even with humanConfirmed=true and invalid root PGID, a verifiable live
	// descendant must still block resume/retry.
	attempts[0].Process.PGID = 0
	if err := verifyResumeProcesses(attempts, true); !errors.Is(err, ErrRecoveryUncertain) {
		t.Fatalf("verifyResumeProcesses(invalid root + live descendant, humanConfirmed=true) = %v, want ErrRecoveryUncertain", err)
	}
}

func TestRecoverRunDoesNotAutoRequeueAlreadyUncertainAttempt(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	// Seed a crash state between step settlement and run settlement:
	// Run=running, Step=interrupted, Attempt=uncertain (with exited root PID).
	run := seedCustomRun(t, s, []customStepSpec{{Agent: 0, Role: "responder", Instruction: "crash"}})
	steps, err := loadSteps(t, s, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Write(t.Context(), func(tx *store.Tx) error {
		run.Status = "running"
		if err := tx.SaveRun(run); err != nil {
			return err
		}
		steps[0].Status = "interrupted"
		if err := tx.SaveStep(steps[0]); err != nil {
			return err
		}
		return tx.SaveAttempt(domexec.Attempt{
			ID:          domid.NewID(),
			RunID:       run.ID,
			StepID:      steps[0].ID,
			Number:      1,
			Status:      "uncertain",
			FailureKind: string(adapter.FailureProcessUncertain),
			Recovery:    recoveryProcessUncertain,
			StartedAt:   domid.Now(),
			Process: &domexec.ProcessRef{
				PID:   999996,
				PGID:  999996,
				Start: "Mon Jan  1 00:00:00 2001",
			},
		})
	}); err != nil {
		t.Fatal(err)
	}

	e := &Engine{Store: s}
	if err := e.recoverRun(t.Context(), run.ID); err != nil {
		t.Fatalf("recoverRun() error = %v", err)
	}
	var gotRun domexec.Run
	var gotSteps []domexec.Step
	if err := s.Read(t.Context(), func(tx *store.Tx) error {
		var rerr error
		gotRun, rerr = tx.Run(run.ID)
		if rerr != nil {
			return rerr
		}
		gotSteps, rerr = tx.Steps(run.ID)
		return rerr
	}); err != nil {
		t.Fatal(err)
	}
	if gotRun.Status != "interrupted" || !strings.Contains(gotRun.Error, "recovery_uncertain_process") {
		t.Fatalf("recoverRun auto-requeued uncertain attempt: run=%+v", gotRun)
	}
	if len(gotSteps) != 1 || gotSteps[0].Status != "interrupted" {
		t.Fatalf("step should stay interrupted after uncertain crash recovery: %+v", gotSteps)
	}
}

func TestAutoSealResumeRefusesFailureProcessUncertain(t *testing.T) {
	joined := errors.Join(
		&adapter.Failure{Kind: adapter.FailureProcessUncertain, Reason: "escaped child survived"},
		&adapter.Failure{Kind: adapter.FailureContextOverflow, Reason: "context window exceeded"},
	)
	if shouldAutoSealResumeError(joined) {
		t.Fatal("shouldAutoSealResumeError returned true despite joined FailureProcessUncertain")
	}
	if !hasFailureKind(joined, adapter.FailureProcessUncertain) {
		t.Fatal("hasFailureKind missed FailureProcessUncertain in joined error")
	}
}

func TestConcurrentDescendantPersistenceAndProjectToolsRaceFree(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	run := seedCustomRun(t, db, []customStepSpec{{Agent: 0, Role: "responder", Instruction: "race check"}})
	created := attachSessionTask(t, db, &run)
	steps, err := loadSteps(t, db, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	step := steps[0]
	run.GrantActions = append(slices.Clone(run.GrantActions), "publish_artifact", "collaborate")

	raw := []byte("name,amount\nalpha,2\nbeta,6\n")
	digest := sha256.Sum256(raw)
	hash := hex.EncodeToString(digest[:])
	source := domconv.Source{
		ID: "race-csv-source", WorkspaceID: run.WorkspaceID, ThreadID: run.ThreadID, RunID: run.ID,
		Kind: "csv", OriginalContent: base64.StdEncoding.EncodeToString(raw), OriginalDigest: hash, SHA256: hash,
		ParseStatus: "parsed", ParserVersion: "csv-v1", SourceLocator: "row:N; column:M",
		CaptureStepID: step.ID, Visibility: "project", CapturedAt: domid.Now(),
	}
	session := domexec.ExecutionSession{
		ID: "race-csv-session", TaskID: created.Task.ID, MemberID: step.AgentID, Status: "fresh_only",
		VisibilityEpoch: 1, ExposedRefs: []string{}, CreatedAt: domid.Now(), UpdatedAt: domid.Now(),
	}
	emptyExposureDigest := sha256.Sum256([]byte(""))
	session.ExposureDigest = hex.EncodeToString(emptyExposureDigest[:])
	attempt := domexec.Attempt{
		ID: "race-attempt", RunID: run.ID, StepID: step.ID, Number: 1, Status: "running",
		ExecutionSessionRef: session.ID, StartedAt: domid.Now(),
		Process: &domexec.ProcessRef{PID: 999990, PGID: 999990, Start: "Sat Dec 19 12:00:00 2026"},
	}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveRun(run); err != nil {
			return err
		}
		if err := tx.SaveSource(source); err != nil {
			return err
		}
		if err := tx.SaveSession(session); err != nil {
			return err
		}
		return tx.SaveAttempt(attempt)
	}); err != nil {
		t.Fatal(err)
	}

	rt := &stepRuntime{
		ctx:     t.Context(),
		engine:  &Engine{Store: db, Fallback: nativeRunnerFunc(nil)},
		run:     run,
		step:    step,
		agent:   run.Agents[0],
		attempt: attempt,
	}

	stopObserver := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-stopObserver:
				return
			default:
			}
			_ = rt.observeEvent("native_process_descendants", map[string]any{
				"descendants": []map[string]any{{
					"pid":   20000 + (i % 32),
					"ppid":  999990,
					"pgid":  20000 + (i % 32),
					"start": "Sat Dec 19 12:00:01 2026",
				}},
			})
		}
	}()

	for i := 0; i < 6; i++ {
		if _, err := rt.executeTool(t.Context(), "analyze_csv", json.RawMessage(`{"source_id":"race-csv-source","column":"amount","request_id":"race-csv-req-`+strconv.Itoa(i)+`"}`)); err != nil {
			close(stopObserver)
			wg.Wait()
			t.Fatalf("analyze_csv iteration %d failed: %v", i, err)
		}
		if _, err := rt.executeTool(t.Context(), "delegate_task", json.RawMessage(`{"owner_member_id":"`+run.Agents[0].ID+`","goal":"subgoal `+strconv.Itoa(i)+`","request_id":"race-del-req-`+strconv.Itoa(i)+`"}`)); err != nil {
			close(stopObserver)
			wg.Wait()
			t.Fatalf("delegate_task iteration %d failed: %v", i, err)
		}
	}
	close(stopObserver)
	wg.Wait()
}

func TestSharedProcessUncertaintyAcrossTimeoutRestartRetryAndDelete(t *testing.T) {
	t.Run("timeout_preserves_process_uncertain_and_blocks_retry_and_delete", func(t *testing.T) {
		untrackedErr := errors.Join(
			contract.NewUntrackedProcessFailure("native CLI stdout remained open after cleanup"),
			context.DeadlineExceeded,
		)
		stepOut := classifyStepError(untrackedErr, context.DeadlineExceeded, false, false, false, true)
		if stepOut.step != "failed" || stepOut.attempt != "failed" || stepOut.kind != failureStepTimeout || stepOut.recovery != recoveryProcessUncertain {
			t.Fatalf("classifyStepError(stepExpired+uncertain) = %+v, want step_timeout + process_uncertain", stepOut)
		}
		runOut := classifyStepError(untrackedErr, context.DeadlineExceeded, false, false, true, false)
		if runOut.step != "failed" || runOut.attempt != "failed" || runOut.kind != failureRunTimeout || runOut.recovery != recoveryProcessUncertain {
			t.Fatalf("classifyStepError(runExpired+uncertain) = %+v, want run_timeout + process_uncertain", runOut)
		}
		// P1-6 regression: internal=true with process_uncertain listed FIRST
		// must still preserve the independent primary failure kind and record recovery.
		joinedInternal := errors.Join(
			&adapter.Failure{Kind: adapter.FailureProcessUncertain, Reason: "cleanup unverified"},
			&adapter.Failure{Kind: adapter.FailureAuthentication, Reason: "invalid api key"},
		)
		internalOut := classifyStepError(joinedInternal, nil, false, true, false, false)
		if internalOut.step != "failed" || internalOut.attempt != "failed" || internalOut.kind != string(adapter.FailureAuthentication) || internalOut.recovery != recoveryProcessUncertain {
			t.Fatalf("classifyStepError(internal+joined) = %+v, want authentication + process_uncertain", internalOut)
		}

		db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		run := seedCustomRun(t, db, []customStepSpec{{Agent: 0, Role: "responder", Instruction: "timeout"}})
		steps, err := loadSteps(t, db, run.ID)
		if err != nil {
			t.Fatal(err)
		}
		attempt := domexec.Attempt{
			ID:        domid.NewID(),
			RunID:     run.ID,
			StepID:    steps[0].ID,
			Number:    1,
			Status:    "running",
			StartedAt: domid.Now(),
			// Root PID is dead and Descendants is empty, simulating an untracked
			// escaped child holding stdout open after root exited.
			Process: &domexec.ProcessRef{
				PID:   999991,
				PGID:  999991,
				Start: "Mon Jan  1 00:00:00 2001",
			},
		}
		if err := db.Write(t.Context(), func(tx *store.Tx) error {
			return tx.SaveAttempt(attempt)
		}); err != nil {
			t.Fatal(err)
		}

		e := &Engine{Store: db, Fallback: nativeRunnerFunc(nil)}
		expiredCtx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
		defer cancel()
		settledStep, settledAttempt, saveErr := e.settleStep(t.Context(), stepSettlement{
			run:          run,
			step:         steps[0],
			agent:        run.Agents[0],
			attempt:      attempt,
			message:      domconv.Message{ID: domid.NewID(), ThreadID: run.ThreadID, RunID: run.ID, StepID: steps[0].ID, Role: "assistant", AgentID: run.Agents[0].ID, CreatedAt: domid.Now()},
			stepCtx:      expiredCtx,
			stepDeadline: time.Now().Add(-time.Second),
			cause:        untrackedErr,
		})
		if saveErr != nil {
			t.Fatalf("settleStep() error = %v", saveErr)
		}
		if settledStep.Status != "failed" || settledStep.FailureKind != failureStepTimeout {
			t.Fatalf("settledStep = %+v, want failed/step_timeout", settledStep)
		}
		if settledAttempt.Recovery != recoveryProcessUncertain || settledAttempt.Process == nil || !settledAttempt.Process.UntrackedUncertain {
			t.Fatalf("settledAttempt did not preserve UntrackedUncertain + process_uncertain: %+v", settledAttempt)
		}
		if err := db.Write(t.Context(), func(tx *store.Tx) error {
			run.Status = "failed"
			run.FailureKind = failureStepTimeout
			run.FinishedAt = domid.Now()
			return tx.SaveRun(run)
		}); err != nil {
			t.Fatal(err)
		}

		// Permanent delete guard must block even though root PID is dead and Descendants is empty.
		alive, err := e.OwnedProcessAlive(t.Context(), run.ThreadID)
		if err != nil || !alive {
			t.Fatalf("OwnedProcessAlive() = (%v, %v), want (true, nil) for UntrackedUncertain", alive, err)
		}
		// Member retry must refuse while untracked uncertainty is unresolved.
		if _, err := e.RetryStep(t.Context(), run.ID, steps[0].ID, "timeout-untracked-retry-001"); !errors.Is(err, ErrRecoveryUncertain) {
			t.Fatalf("RetryStep() = %v, want ErrRecoveryUncertain", err)
		}
		// Restart reconciliation must also flag uncertain.
		if verdict := e.reconcileAttempt(settledAttempt); !verdict.uncertain {
			t.Fatalf("reconcileAttempt() = %+v, want uncertain=true", verdict)
		}
	})

	t.Run("uncertain_attempt_with_nil_process_blocks_delete", func(t *testing.T) {
		db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		run := seedCustomRun(t, db, []customStepSpec{{Agent: 0, Role: "responder", Instruction: "nil process"}})
		steps, err := loadSteps(t, db, run.ID)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Write(t.Context(), func(tx *store.Tx) error {
			return tx.SaveAttempt(domexec.Attempt{
				ID:          domid.NewID(),
				RunID:       run.ID,
				StepID:      steps[0].ID,
				Number:      1,
				Status:      "uncertain",
				FailureKind: string(adapter.FailureProcessUncertain),
				Recovery:    recoveryProcessUncertain,
				StartedAt:   domid.Now(),
				Process:     nil,
			})
		}); err != nil {
			t.Fatal(err)
		}
		e := &Engine{Store: db}
		alive, err := e.OwnedProcessAlive(t.Context(), run.ThreadID)
		if err != nil || !alive {
			t.Fatalf("OwnedProcessAlive() with uncertain nil Process = (%v, %v), want (true, nil)", alive, err)
		}
	})

	t.Run("restart_with_failed_step_and_uncertain_attempt_settles_failed_and_allows_retry_after_reclaim", func(t *testing.T) {
		if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
			t.Skip("unix process test")
		}
		db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()

		child := exec.Command("sleep", "30")
		child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := child.Start(); err != nil {
			t.Fatal(err)
		}
		childReaped := false
		t.Cleanup(func() {
			if !childReaped {
				if child.Process != nil {
					_ = child.Process.Kill()
				}
				_ = child.Wait()
			}
		})
		childID, err := proc.Inspect(child.Process.Pid)
		if err != nil {
			t.Fatal(err)
		}

		// Seed exact P1-7 crash state: Run=running, Step=failed, Attempt=failed,
		// Recovery=process_uncertain, with a live tracked escaped descendant.
		run := seedCustomRun(t, db, []customStepSpec{{Agent: 0, Role: "responder", Instruction: "failed-crash"}})
		steps, err := loadSteps(t, db, run.ID)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Write(t.Context(), func(tx *store.Tx) error {
			run.Status = "running"
			if err := tx.SaveRun(run); err != nil {
				return err
			}
			steps[0].Status = "failed"
			steps[0].FailureKind = string(adapter.FailureAuthentication)
			steps[0].Error = "authentication: invalid key"
			if err := tx.SaveStep(steps[0]); err != nil {
				return err
			}
			return tx.SaveAttempt(domexec.Attempt{
				ID:          domid.NewID(),
				RunID:       run.ID,
				StepID:      steps[0].ID,
				Number:      1,
				Status:      "failed",
				FailureKind: string(adapter.FailureAuthentication),
				Recovery:    recoveryProcessUncertain,
				StartedAt:   domid.Now(),
				FinishedAt:  domid.Now(),
				Process: &domexec.ProcessRef{
					PID:   999992,
					PGID:  999992,
					Start: "Mon Jan  1 00:00:00 2001",
					Descendants: []domexec.ProcessDescendant{{
						PID:   childID.PID,
						PPID:  childID.PPID,
						PGID:  childID.PGID,
						Start: childID.Start,
					}},
				},
			})
		}); err != nil {
			t.Fatal(err)
		}

		e := &Engine{Store: db, Fallback: nativeRunnerFunc(nil)}
		if err := e.recoverRun(t.Context(), run.ID); err != nil {
			t.Fatalf("recoverRun() error = %v", err)
		}
		_ = child.Wait()
		childReaped = true
		if _, err := proc.Inspect(childID.PID); !errors.Is(err, proc.ErrNotRunning) {
			t.Fatalf("escaped descendant %d survived recoverRun: %v", childID.PID, err)
		}

		var gotRun domexec.Run
		if err := db.Read(t.Context(), func(tx *store.Tx) error {
			var rerr error
			gotRun, rerr = tx.Run(run.ID)
			return rerr
		}); err != nil {
			t.Fatal(err)
		}
		if gotRun.Status != "failed" || gotRun.FailureKind != string(adapter.FailureAuthentication) {
			t.Fatalf("recoverRun turned failed step into non-failed run (deadlocking RetryStep): %+v", gotRun)
		}
		// Process verification now succeeds, so targeted RetryStep must be allowed!
		retried, err := e.RetryStep(t.Context(), run.ID, steps[0].ID, "retry-after-restart-reclaim-001")
		if err != nil {
			t.Fatalf("RetryStep after recoverRun reclaimed process failed: %v", err)
		}
		if retried.Status != "queued" || retried.RetryOfStepID != steps[0].ID {
			t.Fatalf("unexpected retry run = %+v", retried)
		}
	})

	t.Run("restart_with_failed_step_and_untracked_uncertain_settles_failed_without_unlocking_retry", func(t *testing.T) {
		db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()

		run := seedCustomRun(t, db, []customStepSpec{{Agent: 0, Role: "responder", Instruction: "failed-untracked"}})
		steps, err := loadSteps(t, db, run.ID)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Write(t.Context(), func(tx *store.Tx) error {
			run.Status = "running"
			if err := tx.SaveRun(run); err != nil {
				return err
			}
			steps[0].Status = "failed"
			steps[0].FailureKind = failureStepTimeout
			steps[0].Error = "step_timeout"
			if err := tx.SaveStep(steps[0]); err != nil {
				return err
			}
			return tx.SaveAttempt(domexec.Attempt{
				ID:          domid.NewID(),
				RunID:       run.ID,
				StepID:      steps[0].ID,
				Number:      1,
				Status:      "failed",
				FailureKind: failureStepTimeout,
				Recovery:    recoveryProcessUncertain,
				StartedAt:   domid.Now(),
				FinishedAt:  domid.Now(),
				Process: &domexec.ProcessRef{
					PID:                999993,
					PGID:               999993,
					Start:              "Mon Jan  1 00:00:00 2001",
					UntrackedUncertain: true,
				},
			})
		}); err != nil {
			t.Fatal(err)
		}

		e := &Engine{Store: db, Fallback: nativeRunnerFunc(nil)}
		if err := e.recoverRun(t.Context(), run.ID); err != nil {
			t.Fatalf("recoverRun() error = %v", err)
		}
		var gotRun domexec.Run
		if err := db.Read(t.Context(), func(tx *store.Tx) error {
			var rerr error
			gotRun, rerr = tx.Run(run.ID)
			return rerr
		}); err != nil {
			t.Fatal(err)
		}
		if gotRun.Status != "failed" || gotRun.FailureKind != failureStepTimeout {
			t.Fatalf("recoverRun() settled run = %+v, want failed/step_timeout", gotRun)
		}
		if _, err := e.RetryStep(t.Context(), run.ID, steps[0].ID, "retry-untracked-blocked-001"); !errors.Is(err, ErrRecoveryUncertain) {
			t.Fatalf("RetryStep with UntrackedUncertain = %v, want ErrRecoveryUncertain", err)
		}
		if alive, err := e.OwnedProcessAlive(t.Context(), run.ThreadID); err != nil || !alive {
			t.Fatalf("OwnedProcessAlive with UntrackedUncertain = (%v, %v), want (true, nil)", alive, err)
		}
	})

	t.Run("restart_multi_step_failed_and_running_peer_allows_verified_peer_retry", func(t *testing.T) {
		if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
			t.Skip("unix process test")
		}
		db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()

		// Parallel two-step run crashed while Step 0 already settled failed+process_uncertain
		// and Step 1 (peer) was still running.
		run := seedCustomRun(t, db, []customStepSpec{
			{Agent: 0, Role: "responder", Instruction: "step-a"},
			{Agent: 1, Role: "responder", Instruction: "step-b"},
		})
		steps, err := loadSteps(t, db, run.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(steps) != 2 {
			t.Fatalf("want 2 steps, got %d", len(steps))
		}
		if err := db.Write(t.Context(), func(tx *store.Tx) error {
			run.Status = "running"
			if err := tx.SaveRun(run); err != nil {
				return err
			}
			steps[0].Status = "failed"
			steps[0].FailureKind = string(adapter.FailureAuthentication)
			steps[0].Error = "authentication: invalid key"
			if err := tx.SaveStep(steps[0]); err != nil {
				return err
			}
			steps[1].Status = "running"
			if err := tx.SaveStep(steps[1]); err != nil {
				return err
			}
			if err := tx.SaveAttempt(domexec.Attempt{
				ID:          domid.NewID(),
				RunID:       run.ID,
				StepID:      steps[0].ID,
				Number:      1,
				Status:      "failed",
				FailureKind: string(adapter.FailureAuthentication),
				Recovery:    recoveryProcessUncertain,
				StartedAt:   domid.Now(),
				FinishedAt:  domid.Now(),
				Process: &domexec.ProcessRef{
					PID:   999981,
					PGID:  999981,
					Start: "Mon Jan  1 00:00:00 2001",
				},
			}); err != nil {
				return err
			}
			// Peer step has an exited running attempt with unverified ownership
			// first, forcing blockedReason != "" during recoverRun.
			return tx.SaveAttempt(domexec.Attempt{
				ID:        "peer-attempt",
				RunID:     run.ID,
				StepID:    steps[1].ID,
				Number:    1,
				Status:    "running",
				StartedAt: domid.Now(),
				Process:   nil,
			})
		}); err != nil {
			t.Fatal(err)
		}

		e := &Engine{Store: db, Fallback: nativeRunnerFunc(nil)}
		if err := e.recoverRun(t.Context(), run.ID); err != nil {
			t.Fatalf("recoverRun() error = %v", err)
		}
		var gotRun domexec.Run
		var gotSteps []domexec.Step
		if err := db.Read(t.Context(), func(tx *store.Tx) error {
			var rerr error
			gotRun, rerr = tx.Run(run.ID)
			if rerr != nil {
				return rerr
			}
			gotSteps, rerr = tx.Steps(run.ID)
			return rerr
		}); err != nil {
			t.Fatal(err)
		}
		if gotRun.Status != "failed" || gotSteps[0].Status != "failed" || gotSteps[1].Status != "interrupted" {
			t.Fatalf("unexpected multi-step recovery state: run=%s steps=[%s,%s]", gotRun.Status, gotSteps[0].Status, gotSteps[1].Status)
		}
		// While peer attempt is still uncertain with nil Process, RetryStep on peer must refuse.
		if _, err := e.RetryStep(t.Context(), run.ID, steps[1].ID, "peer-retry-blocked-001"); !errors.Is(err, ErrRecoveryUncertain) {
			t.Fatalf("RetryStep on peer while uncertain = %v, want ErrRecoveryUncertain", err)
		}
		// Once peer attempt process ownership is verified dead, RetryStep on the
		// interrupted peer step MUST succeed (no deadlock!).
		if err := db.Write(t.Context(), func(tx *store.Tx) error {
			att, err := tx.Attempt("peer-attempt")
			if err != nil {
				return err
			}
			att.Process = &domexec.ProcessRef{PID: 999982, PGID: 999982, Start: "Mon Jan  1 00:00:00 2001"}
			return tx.SaveAttempt(att)
		}); err != nil {
			t.Fatal(err)
		}
		retriedPeer, err := e.RetryStep(t.Context(), run.ID, steps[1].ID, "peer-retry-allowed-001")
		if err != nil {
			t.Fatalf("RetryStep on interrupted peer after process verification failed: %v", err)
		}
		if retriedPeer.Status != "queued" || retriedPeer.RetryOfStepID != steps[1].ID {
			t.Fatalf("unexpected retried peer run = %+v", retriedPeer)
		}
	})
}
