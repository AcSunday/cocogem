package engine

import (
	"context"
	"errors"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/testutil"
	"path/filepath"
	"slices"
	"testing"
)

func firstStepID(t *testing.T, s *store.Store, runID string) string {
	t.Helper()
	var stepID string
	if err := s.Read(t.Context(), func(tx *store.Tx) error {
		steps, err := tx.Steps(runID)
		if err != nil || len(steps) == 0 {
			return errors.New("missing run step")
		}
		stepID = steps[0].ID
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return stepID
}

func markRunStatus(t *testing.T, s *store.Store, run domexec.Run, status, message string) {
	t.Helper()
	if err := s.Write(t.Context(), func(tx *store.Tx) error {
		current, err := tx.Run(run.ID)
		if err != nil {
			return err
		}
		current.Status = status
		current.Error = message
		current.FinishedAt = domid.Now()
		if status == "succeeded" {
			current.Delivery = &domconv.Delivery{MessageIDs: []string{}, ArtifactRefs: []domconv.ArtifactRef{}}
		}
		if err := tx.SaveRun(current); err != nil {
			return err
		}
		if status == "failed" || status == "canceled" {
			steps, err := tx.Steps(run.ID)
			if err != nil {
				return err
			}
			for _, step := range steps {
				if step.Status == "pending" {
					step.Status = status
					if err := tx.SaveStep(step); err != nil {
						return err
					}
				}
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestRetryFailedRunCreatesLinkedQueuedRun(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	source := seedRun(t, s)
	markRunStatus(t, s, source, "failed", "provider failure")
	stepID := firstStepID(t, s, source.ID)
	var before []domconv.Message
	if err := s.Read(t.Context(), func(tx *store.Tx) error {
		var err error
		before, err = tx.Messages(source.ThreadID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	e := Engine{Store: s, Runners: map[string]contract.Runner{"": testutil.Loop{Model: testutil.Model{}}}, AllowedModels: []string{"test"}, Limits: DefaultLimits()}
	retried, err := e.RetryStep(t.Context(), source.ID, stepID, "retry-failed-run-key-0001")
	if err != nil {
		t.Fatal(err)
	}
	if retried.ID == source.ID || retried.Status != "queued" || retried.ThreadID != source.ThreadID {
		t.Fatalf("retry was not a new queued run in the same conversation: %+v", retried)
	}
	if retried.Input.Message != source.Input.Message || !slices.Equal(retried.Input.Targets, source.Input.Targets) || retried.Input.RetryOfRunID != source.ID {
		t.Fatalf("retry did not preserve the accepted input: %+v", retried.Input)
	}
	if retried.Delivery == nil || len(retried.Delivery.MessageIDs) != 0 || len(retried.Delivery.ArtifactRefs) != 0 {
		t.Fatalf("retry did not start with an empty delivery: %+v", retried.Delivery)
	}
	if retried.ExecutionPolicy == nil || retried.ExecutionPolicy.FirstResponse != DefaultLimits().FirstResponse {
		t.Fatalf("retry did not freeze the current execution policy: %+v", retried.ExecutionPolicy)
	}
	if err := s.Read(t.Context(), func(tx *store.Tx) error {
		messages, err := tx.Messages(source.ThreadID)
		if err != nil {
			return err
		}
		if len(messages) != len(before) {
			t.Fatalf("retry duplicated a user message: %d -> %d", len(before), len(messages))
		}
		steps, err := tx.Steps(retried.ID)
		if err != nil {
			return err
		}
		if len(steps) == 0 {
			return errors.New("retry has no planned steps")
		}
		for _, step := range steps {
			if step.RunID != retried.ID || step.Status != "pending" {
				t.Fatalf("retry step is not a fresh pending step: %+v", step)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	again, err := e.RetryStep(t.Context(), source.ID, stepID, "retry-failed-run-key-0001")
	if err != nil {
		t.Fatal(err)
	}
	if again.ID != retried.ID {
		t.Fatalf("repeated retry created another run: %s != %s", again.ID, retried.ID)
	}
	e.Web = testutil.Web{}
	ctx, cancel := context.WithCancel(t.Context())
	if err := e.Start(ctx); err != nil {
		cancel()
		t.Fatal(err)
	}
	finished := awaitRun(t, s, retried.ID)
	cancel()
	e.Wait()
	if finished.Status != "succeeded" {
		t.Fatalf("retry did not execute: %s: %s", finished.Status, finished.Error)
	}
	if finished.Delivery == nil || len(finished.Delivery.MessageIDs) == 0 {
		t.Fatalf("retry succeeded without a delivery: %+v", finished.Delivery)
	}
}

func TestRetryRejectsSettledSuccessAndActiveConversation(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	succeeded := seedRun(t, s)
	markRunStatus(t, s, succeeded, "succeeded", "")
	e := Engine{Store: s, Runners: map[string]contract.Runner{"": testutil.Loop{Model: testutil.Model{}}}, AllowedModels: []string{"test"}}
	if _, err := e.RetryStep(t.Context(), succeeded.ID, firstStepID(t, s, succeeded.ID), "retry-succeeded-key-0001"); !errors.Is(err, domid.ErrConflict) {
		t.Fatalf("successful run retry error = %v, want conflict", err)
	}

	source := seedRun(t, s)
	markRunStatus(t, s, source, "failed", "protocol failure")
	active := source
	active.ID = domid.NewID()
	active.Input.Message = "a different active submission"
	active.Status = "queued"
	active.CreatedAt = domid.Now()
	if err := s.Write(t.Context(), func(tx *store.Tx) error { return tx.InsertRun(active, domid.NewID(), "active") }); err != nil {
		t.Fatal(err)
	}
	if _, err := e.RetryStep(t.Context(), source.ID, firstStepID(t, s, source.ID), "retry-active-key-0001"); !errors.Is(err, domid.ErrConflict) {
		t.Fatalf("active conversation retry error = %v, want conflict", err)
	}
}

// TestRetryFreezesTheAcceptedRecipients proves a retry reuses the run's accepted
// recipient set instead of re-resolving routing.
func TestRetryFreezesTheAcceptedRecipients(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	source := seedRun(t, s)
	if err := s.Write(t.Context(), func(tx *store.Tx) error {
		current, err := tx.Run(source.ID)
		if err != nil {
			return err
		}
		current.Input.Targets = []string{current.Agents[0].ID}
		current.Status, current.FinishedAt = "failed", domid.Now()
		if err := tx.SaveRun(current); err != nil {
			return err
		}
		steps, err := tx.Steps(source.ID)
		if err != nil {
			return err
		}
		steps[0].Status = "failed"
		return tx.SaveStep(steps[0])
	}); err != nil {
		t.Fatal(err)
	}
	e := Engine{Store: s, Runners: map[string]contract.Runner{"": testutil.Loop{Model: testutil.Model{}}}, AllowedModels: []string{"test"}}
	retried, err := e.RetryStep(t.Context(), source.ID, firstStepID(t, s, source.ID), "retry-recipients-key-0001")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(retried.Input.Targets, []string{source.Agents[0].ID}) {
		t.Fatalf("retry lost the accepted recipients: %+v", retried.Input.Targets)
	}
	if err := s.Read(t.Context(), func(tx *store.Tx) error {
		steps, err := tx.Steps(retried.ID)
		if err != nil {
			return err
		}
		if len(steps) != 1 || steps[0].AgentID != source.Agents[0].ID || steps[0].Role != "responder" {
			t.Fatalf("retry did not materialize one responder step: %+v", steps)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// TestRetryStepAllowsSkippedRootStepOnFailedAndCanceledRuns verifies Guardrail 1:
// queued cancellations and pre-start failures mark unstarted root steps as
// "skipped", and single-track RetryStep still retries them cleanly.
func TestRetryStepAllowsSkippedRootStepOnFailedAndCanceledRuns(t *testing.T) {
	for _, status := range []string{"canceled", "failed"} {
		t.Run(status, func(t *testing.T) {
			s, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			source := seedRun(t, s)
			e := Engine{Store: s, Runners: map[string]contract.Runner{"": testutil.Loop{Model: testutil.Model{}}}, AllowedModels: []string{"test"}, Web: testutil.Web{}, Limits: DefaultLimits()}
			if status == "canceled" {
				if _, err := e.Cancel(t.Context(), source.ID); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := s.Write(t.Context(), func(tx *store.Tx) error {
					current, err := tx.Run(source.ID)
					if err != nil {
						return err
					}
					current.Status, current.Error, current.FinishedAt = "failed", "pre-start error", domid.Now()
					if err := settlePending(tx, current.ID, "pre-start error"); err != nil {
						return err
					}
					return tx.SaveRun(current)
				}); err != nil {
					t.Fatal(err)
				}
			}
			stepID := firstStepID(t, s, source.ID)
			if err := s.Read(t.Context(), func(tx *store.Tx) error {
				steps, err := tx.Steps(source.ID)
				if err != nil || len(steps) == 0 || steps[0].Status != "skipped" {
					t.Fatalf("expected skipped root step, got %+v, %v", steps, err)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			retried, err := e.RetryStep(t.Context(), source.ID, stepID, "retry-skipped-root-"+status+"-0001")
			if err != nil {
				t.Fatalf("RetryStep rejected skipped root step on %s run: %v", status, err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			if err := e.Start(ctx); err != nil {
				cancel()
				t.Fatal(err)
			}
			finished := awaitRun(t, s, retried.ID)
			cancel()
			e.Wait()
			if finished.Status != "succeeded" {
				t.Fatalf("retried skipped root run = %+v", finished)
			}
		})
	}
}

// TestRetryStepRejectsSkippedDownstreamStepWithFailedDependency proves Guardrail 1
// does not bypass upstream dependency checks when a downstream step is skipped.
func TestRetryStepRejectsSkippedDownstreamStepWithFailedDependency(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	source := seedRun(t, s)
	rootID := firstStepID(t, s, source.ID)
	downstreamID := domid.NewID()
	if err := s.Write(t.Context(), func(tx *store.Tx) error {
		current, err := tx.Run(source.ID)
		if err != nil {
			return err
		}
		current.Status, current.Error, current.FinishedAt = "failed", "upstream failed", domid.Now()
		if err := tx.SaveRun(current); err != nil {
			return err
		}
		steps, err := tx.Steps(source.ID)
		if err != nil {
			return err
		}
		steps[0].Status, steps[0].Error = "failed", "upstream failed"
		if err := tx.SaveStep(steps[0]); err != nil {
			return err
		}
		return tx.SaveStep(domexec.Step{
			ID: downstreamID, RunID: source.ID, AgentID: source.Agents[0].ID, AgentName: source.Agents[0].DisplayName,
			Role: "reviewer", Instruction: "review", DependsOn: []string{rootID}, Status: "skipped",
		})
	}); err != nil {
		t.Fatal(err)
	}
	e := Engine{Store: s, Runners: map[string]contract.Runner{"": testutil.Loop{Model: testutil.Model{}}}, AllowedModels: []string{"test"}}
	if _, err := e.RetryStep(t.Context(), source.ID, downstreamID, "retry-skipped-downstream-0001"); err == nil {
		t.Fatal("expected skipped downstream step with failed dependency to be rejected")
	}
}
