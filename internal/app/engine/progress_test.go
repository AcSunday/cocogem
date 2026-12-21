package engine

import (
	"context"
	"errors"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"path/filepath"
	"strings"
	"testing"
	"time"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"

	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func readAttempt(t *testing.T, ctx context.Context, s *store.Store, runID string) domexec.Attempt {
	t.Helper()
	var attempts []domexec.Attempt
	if err := s.Read(ctx, func(tx *store.Tx) error {
		var err error
		attempts, err = tx.Attempts(runID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if len(attempts) == 0 {
		t.Fatal("no attempt recorded")
	}
	return attempts[len(attempts)-1]
}

func TestLivenessWarningSnapshotAndActivityClear(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	run := seedCustomRun(t, s, []customStepSpec{{Agent: 0, Role: "responder", Instruction: "liveness"}})
	runner := nativeRunnerFunc(func(ctx context.Context, _ contract.Request, _ contract.Execute, observe contract.Observe) error {
		if err := observe("liveness_warning", map[string]any{"state": "stalled", "silence_seconds": 42, "last_event_type": "usage", "process_alive": true, "tool_active": false}); err != nil {
			return err
		}
		warning := readAttempt(t, ctx, s, run.ID)
		if warning.LivenessWarning == nil || warning.LivenessWarning.State != "stalled" || warning.LivenessWarning.SilenceSeconds != 42 || warning.LivenessWarning.LastEventType != "usage" || !warning.LivenessWarning.ProcessAlive || warning.LivenessWarning.ObservedAt == "" {
			return errors.New("liveness warning snapshot was not persisted")
		}
		if err := observe("usage", map[string]any{"known": false, "input_tokens": 0, "output_tokens": 0}); err != nil {
			return err
		}
		if got := readAttempt(t, ctx, s, run.ID); got.LivenessWarning == nil {
			return errors.New("generic usage cleared the liveness warning")
		}
		before := readAttempt(t, ctx, s, run.ID).LastProgress
		if err := observe("text", map[string]any{"text": "   "}); err != nil {
			return err
		}
		time.Sleep(150 * time.Millisecond)
		afterBlank := readAttempt(t, ctx, s, run.ID)
		if afterBlank.LastProgress != before || afterBlank.LivenessWarning == nil {
			return errors.New("blank text counted as activity or cleared the warning")
		}
		if err := observe("native_activity", map[string]any{"kind": "bogus"}); err == nil {
			return errors.New("an invalid native_activity kind was accepted")
		}
		if err := observe("native_activity", map[string]any{"kind": "reasoning"}); err != nil {
			return err
		}
		cleared := readAttempt(t, ctx, s, run.ID)
		if cleared.LivenessWarning != nil || cleared.LastProgress == before {
			return errors.New("explicit native activity did not clear the warning and refresh progress")
		}
		return observe("text", map[string]any{"text": "liveness check complete"})
	})
	e := Engine{Store: s, Runners: map[string]contract.Runner{"claude": runner}}
	cancel, wait := startEngine(t, &e)
	defer wait()
	got := awaitRun(t, s, run.ID)
	_ = cancel
	if got.Status != "succeeded" {
		t.Fatalf("liveness run failed: %+v", got)
	}
}

func TestNativeToolMutationTrackingAndAwaitingPermissionPreservesAdmission(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	run := seedCustomRun(t, s, []customStepSpec{{Agent: 0, Role: "responder", Instruction: "native-tool-check"}})

	var step domexec.Step
	if err := s.Read(t.Context(), func(tx *store.Tx) error {
		steps, err := tx.Steps(run.ID)
		if err != nil {
			return err
		}
		step = steps[0]
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	att := domexec.Attempt{ID: "att-test", RunID: run.ID, StepID: step.ID, Number: 1, Status: "running", StartedAt: time.Now().UTC().Format(time.RFC3339)}
	if err := s.Write(t.Context(), func(tx *store.Tx) error { return tx.SaveAttempt(att) }); err != nil {
		t.Fatal(err)
	}

	e := &Engine{Store: s}
	rt := &stepRuntime{
		ctx:              t.Context(),
		engine:           e,
		run:              run,
		step:             step,
		attempt:          att,
		nativeCaptured:   map[string]bool{},
		nativeAdmissions: map[string]string{"agy:call-1": "adm-1"},
	}

	// Agy's run_command must mark the step as mutated via ActionForNativeTool.
	if err := rt.observeEvent("tool_started", map[string]any{
		"tool_call_id": "agy:call-1", "name": "run_command", "origin": "native",
	}); err != nil {
		t.Fatal(err)
	}
	if !rt.mutated.Load() {
		t.Fatal("run_command native tool_started did not mark step as mutated")
	}

	// Intermediate awaiting_permission tool_finished must neither settle admission nor mark captured.
	if err := rt.observeEvent("tool_finished", map[string]any{
		"tool_call_id": "agy:call-1", "name": "run_command", "origin": "native", "status": "awaiting_permission",
	}); err != nil {
		t.Fatal(err)
	}
	rt.mu.Lock()
	_, stillPending := rt.nativeAdmissions["agy:call-1"]
	captured := rt.nativeCaptured["agy:call-1"]
	rt.mu.Unlock()
	if !stillPending {
		t.Fatal("awaiting_permission prematurely settled native admission")
	}
	if captured {
		t.Fatal("awaiting_permission prematurely marked native call as captured")
	}

	// LivenessWarning persists active_tool and last_progress_at.
	if err := rt.observeEvent("liveness_warning", map[string]any{
		"state": "stalled", "silence_seconds": 900, "last_event_type": "tool",
		"process_alive": true, "tool_active": true, "active_tool": "run_command",
		"last_progress_at": "2026-12-21T02:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	got := readAttempt(t, t.Context(), s, run.ID)
	if got.LivenessWarning == nil || !got.LivenessWarning.ToolActive || got.LivenessWarning.ActiveTool != "run_command" || got.LivenessWarning.LastProgressAt != "2026-12-21T02:00:00Z" {
		t.Fatalf("persisted LivenessWarning = %+v", got.LivenessWarning)
	}
}

func TestUsageTurnAccumulatesAndNativeAssigns(t *testing.T) {
	for _, tc := range []struct {
		name     string
		observe  func(contract.Observe) error
		input    int64
		output   int64
		known    bool
		complete string
	}{
		{
			name: "turn accumulation with a later unknown turn",
			observe: func(observe contract.Observe) error {
				for _, turn := range []map[string]any{
					{"known": true, "input_tokens": 10, "output_tokens": 5, "semantics": "turn"},
					{"known": true, "input_tokens": 3, "output_tokens": 2, "semantics": "turn"},
					{"known": false, "input_tokens": 0, "output_tokens": 0, "semantics": "turn"},
				} {
					if err := observe("usage", turn); err != nil {
						return err
					}
				}
				return nil
			},
			input: 13, output: 7, known: false, complete: "partial",
		},
		{
			name: "native cumulative assignment does not double count",
			observe: func(observe contract.Observe) error {
				for i := 0; i < 2; i++ {
					if err := observe("usage", map[string]any{"known": true, "input_tokens": 10, "output_tokens": 5}); err != nil {
						return err
					}
				}
				return nil
			},
			input: 10, output: 5, known: true, complete: "known",
		},
		{
			name: "native partial pair is retained",
			observe: func(observe contract.Observe) error {
				return observe("usage", map[string]any{"known": false, "input_tokens": 7, "output_tokens": 0})
			},
			input: 7, output: 0, known: false, complete: "partial",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			run := seedCustomRun(t, s, []customStepSpec{{Agent: 0, Role: "responder", Instruction: "usage"}})
			runner := nativeRunnerFunc(func(_ context.Context, _ contract.Request, _ contract.Execute, observe contract.Observe) error {
				if err := tc.observe(observe); err != nil {
					return err
				}
				return observe("text", map[string]any{"text": "usage recorded"})
			})
			e := Engine{Store: s, Runners: map[string]contract.Runner{"claude": runner}}
			cancel, wait := startEngine(t, &e)
			defer wait()
			got := awaitRun(t, s, run.ID)
			_ = cancel
			if got.Status != "succeeded" {
				t.Fatalf("usage run failed: %+v", got)
			}
			attempt := readAttempt(t, t.Context(), s, run.ID)
			if attempt.InputTokens != tc.input || attempt.OutputTokens != tc.output || attempt.UsageKnown != tc.known || attempt.UsageCompleteness != tc.complete {
				t.Fatalf("usage=%+v want input=%d output=%d known=%v completeness=%s", attempt, tc.input, tc.output, tc.known, tc.complete)
			}
		})
	}
}

func TestUsagePersistsThroughCanceledCleanup(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	run := seedCustomRun(t, s, []customStepSpec{{Agent: 0, Role: "responder", Instruction: "usage"}})
	started := make(chan struct{})
	runner := nativeRunnerFunc(func(ctx context.Context, _ contract.Request, _ contract.Execute, observe contract.Observe) error {
		close(started)
		<-ctx.Done()
		if err := observe("usage", map[string]any{"known": true, "input_tokens": 9, "output_tokens": 4}); err != nil {
			return err
		}
		return ctx.Err()
	})
	e := Engine{Store: s, Runners: map[string]contract.Runner{"claude": runner}}
	cancel, wait := startEngine(t, &e)
	defer wait()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("runner did not start")
	}
	if _, err := e.Cancel(t.Context(), run.ID); err != nil {
		t.Fatal(err)
	}
	got := awaitRun(t, s, run.ID)
	_ = cancel
	if got.Status != "canceled" {
		t.Fatalf("run was not canceled: %+v", got)
	}
	attempt := readAttempt(t, t.Context(), s, run.ID)
	if attempt.InputTokens != 9 || attempt.OutputTokens != 4 || !attempt.UsageKnown || attempt.UsageCompleteness != "known" {
		t.Fatalf("known usage was lost in canceled cleanup: %+v", attempt)
	}
}

func TestWhitespaceTextIsSavedWithoutActivity(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	run := seedCustomRun(t, s, []customStepSpec{{Agent: 0, Role: "responder", Instruction: "blank"}})
	runner := nativeRunnerFunc(func(ctx context.Context, _ contract.Request, _ contract.Execute, observe contract.Observe) error {
		before := readAttempt(t, ctx, s, run.ID).LastProgress
		if err := observe("text", map[string]any{"text": "  \n"}); err != nil {
			return err
		}
		time.Sleep(150 * time.Millisecond)
		if got := readAttempt(t, ctx, s, run.ID); got.LastProgress != before {
			return errors.New("whitespace-only text refreshed progress")
		}
		return nil
	})
	e := Engine{Store: s, Runners: map[string]contract.Runner{"claude": runner}}
	cancel, wait := startEngine(t, &e)
	defer wait()
	got := awaitRun(t, s, run.ID)
	_ = cancel
	// Whitespace-only output is persisted as-is but is not a visible delivery.
	if got.Status != "failed" || got.FailureKind != failureArtifactContract || !strings.Contains(got.Error, "no committed message or artifact") {
		t.Fatalf("blank text run did not fail the delivery contract: %+v", got)
	}
	previews, err := previewsOf(t, s, run.ThreadID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, message := range previews {
		if message.Content == "  \n" {
			found = true
		}
	}
	if !found {
		t.Fatal("whitespace-only text was not persisted exactly")
	}
}

func previewsOf(t *testing.T, s *store.Store, threadID string) ([]domconv.Message, error) {
	t.Helper()
	var previews []domconv.Message
	err := s.Read(t.Context(), func(tx *store.Tx) error {
		messages, err := tx.MessagesMetadata(threadID)
		if err != nil {
			return err
		}
		for _, message := range messages {
			preview, err := tx.MessagePreview(message.ID, 6000)
			if err != nil {
				return err
			}
			previews = append(previews, preview)
		}
		return nil
	})
	return previews, err
}
