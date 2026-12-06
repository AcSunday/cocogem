package engine

import (
	"context"
	"errors"
	"github.com/AcSunday/cocogem/internal/adapter"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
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
