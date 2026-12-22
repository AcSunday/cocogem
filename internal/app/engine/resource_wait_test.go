package engine

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	"github.com/AcSunday/cocogem/internal/app/usagesvc"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func TestTaskResourceWait(t *testing.T) {
	for _, tc := range []struct {
		name     string
		cause    error
		attempts int
		reason   string
	}{
		{"exhausted", contract.NativeFailure("insufficient_quota", ""), 1, "quota_exhausted"},
		{"rate limit", contract.NativeFailure("rate_limit", ""), 6, "quota"},
		{"offline", contract.NewFailure(contract.FailureNetwork, "disconnected"), 6, "network"},
		{"uncertain", errors.Join(contract.NewFailure(contract.FailureNetwork, "offline"), contract.NewFailure(contract.FailureProcessUncertain, "unknown")), 1, "network"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, _, run := seedDelegateParentFixture(t, 3)
			runner := nativeRunnerFunc(func(context.Context, contract.Request, contract.Execute, contract.Observe) error { return tc.cause })
			e := &Engine{Store: db, Fallback: runner, RetryBackoff: time.Millisecond}
			_, stop := startEngine(t, e)
			got := awaitRun(t, db, run.ID)
			stop()
			if got.Status != "failed" {
				t.Fatalf("run = %s, %s", got.Status, got.Error)
			}
			view, err := tasksvc.New(db, nil).Task(t.Context(), run.TaskID)
			if err != nil {
				t.Fatal(err)
			}
			if n := len(loadAttempts(t, db, run.ID)); n != tc.attempts {
				t.Errorf("attempts = %d, want %d", n, tc.attempts)
			}
			if view.Task.Status != "waiting" || view.Task.WaitingReason != tc.reason || view.Budget.ActiveBranches != 0 {
				t.Fatalf("status = %s, reason = %q, slots = %d", view.Task.Status, view.Task.WaitingReason, view.Budget.ActiveBranches)
			}
			wait := view.Task.ResourceWait
			if tc.name == "exhausted" {
				report, err := usagesvc.New(db).UsageReport(t.Context(), usagesvc.UsageQuery{WorkspaceID: run.WorkspaceID})
				if err != nil || len(report.ResourceQuotas) != 1 || report.ResourceQuotas[0].SubscriptionKnown || report.ResourceQuotas[0].Remaining != nil || report.Totals.AttemptsTotal != 1 {
					t.Fatalf("report = %+v %v", report, err)
				}
			}
			attempts := loadAttempts(t, db, run.ID)
			if wait == nil || wait.PriorAttemptRef != attempts[len(attempts)-1].ID || wait.BudgetRef != run.BudgetAccountID || wait.InputDigest != run.InputDigest || wait.ResetAt != "" || wait.ExtraPaidLimitUSD != 0 {
				t.Fatalf("wait = %+v", wait)
			}
			if tc.name == "uncertain" {
				if wait.RetryAllowed {
					t.Fatal("offered replay for an uncertain process")
				}
				if _, err := e.RetryStep(t.Context(), run.ID, wait.PendingStepRef, domid.NewID()); err == nil {
					t.Fatal("accepted uncertain retry")
				}
			} else if !wait.RetryAllowed {
				t.Fatal("safe retry was not offered")
			}
		})
	}
}

func seedResourceWait(t *testing.T, named bool) (*store.Store, domexec.Run, domexec.Step) {
	t.Helper()
	db, _, run := seedDelegateParentFixture(t, 3)
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		thread, err := tx.Thread(run.ThreadID)
		if err != nil {
			return err
		}
		for _, member := range run.Agents {
			thread.AgentIDs = append(thread.AgentIDs, member.ID)
		}
		thread.CoordinatorID = run.Agents[0].ID
		thread.Revision++
		if err := tx.SaveThread(thread); err != nil {
			return err
		}
		if named {
			run.Input.Message = "@custom-a run this"
			run.Routing = domexec.Routing{Decision: "assign", Targets: []string{run.Agents[0].ID}}
			return tx.SaveRun(run)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	e := &Engine{Store: db, Fallback: nativeRunnerFunc(func(context.Context, contract.Request, contract.Execute, contract.Observe) error {
		return contract.NativeFailure("insufficient_quota", "")
	})}
	_, stop := startEngine(t, e)
	got := awaitRun(t, db, run.ID)
	stop()
	steps, err := loadSteps(t, db, run.ID)
	if err != nil || len(steps) != 1 || steps[0].ResourceWait == nil {
		t.Fatalf("steps = %+v, %v", steps, err)
	}
	return db, got, steps[0]
}

func TestResourceWaitReassignmentAfterRestart(t *testing.T) {
	db, run, step := seedResourceWait(t, false)
	member := run.Agents[1]
	calls := 0
	e := &Engine{Store: db, Fallback: nativeRunnerFunc(func(_ context.Context, req contract.Request, _ contract.Execute, observe contract.Observe) error {
		calls++
		if req.SessionMode == "resume" {
			return errors.New("reused old session")
		}
		return observe("text", map[string]any{"text": "recovered"})
	})}
	_, stop := startEngine(t, e)
	defer stop()
	key := domid.NewID()
	retry, err := e.RetryStepAs(t.Context(), run.ID, step.ID, key, member.ID)
	if err != nil {
		t.Fatal(err)
	}
	if retry.BudgetAccountID != run.BudgetAccountID || retry.TaskRevision != run.TaskRevision || retry.GrantSnapshot != run.GrantSnapshot {
		t.Fatalf("lost authority or budget: %+v", retry)
	}
	if got := awaitRun(t, db, retry.ID); got.Status != "succeeded" {
		t.Fatalf("retried: %s %s", got.Status, got.Error)
	}
	steps, err := loadSteps(t, db, retry.ID)
	if err != nil || len(steps) != 1 || steps[0].AgentID != member.ID || steps[0].Reassignment == nil || steps[0].Reassignment.FromAgentID != step.AgentID || steps[0].ResourceWait != nil || steps[0].RetryOfStepID != step.ID {
		t.Fatalf("retry steps = %+v, %v", steps, err)
	}
	if repeated, err := e.RetryStepAs(t.Context(), run.ID, step.ID, key, member.ID); err != nil || repeated.ID != retry.ID {
		t.Fatalf("repeated = %s %v", repeated.ID, err)
	}
	if _, err := e.RetryStepAs(t.Context(), run.ID, step.ID, key, run.Agents[2].ID); !errors.Is(err, domid.ErrConflict) {
		t.Fatalf("different recipient: %v", err)
	}
	if calls != 1 {
		t.Fatalf("calls = %d", calls)
	}
	view, err := tasksvc.New(db, nil).Task(t.Context(), run.TaskID)
	if err != nil || view.Task.ResourceWait != nil || view.Task.Status == "waiting" {
		t.Fatalf("after retry = %+v %v", view.Task, err)
	}
}

func TestResourceWaitRejectsIneligibleReplacement(t *testing.T) {
	for _, rule := range []string{"named", "outside roster", "changed model", "changed permission epoch"} {
		t.Run(rule, func(t *testing.T) {
			db, run, step := seedResourceWait(t, rule == "named")
			e := &Engine{Store: db, Fallback: nativeRunnerFunc(func(context.Context, contract.Request, contract.Execute, contract.Observe) error { return nil })}
			target := run.Agents[1]
			switch rule {
			case "outside roster":
				target.ID = domid.NewID()
			case "changed model":
				target.Model = "a-paid-model"
				target.Revision++
				if err := db.Write(t.Context(), func(tx *store.Tx) error { return tx.SaveAgent(target) }); err != nil {
					t.Fatal(err)
				}
			case "changed permission epoch":
				if err := db.Write(t.Context(), func(tx *store.Tx) error {
					settings, err := tx.Settings()
					if err != nil {
						return err
					}
					settings.PermissionEpoch += 2
					return tx.SaveSettings(settings)
				}); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := e.RetryStepAs(t.Context(), run.ID, step.ID, domid.NewID(), target.ID); err == nil {
				t.Fatal("unexpected reassignment")
			}
			if rule == "named" && len(step.ResourceWait.ReplacementAgentIDs) != 0 {
				t.Fatal("offered a substitute for a named user")
			}
		})
	}
}

func TestResourceRetryDoesNotFollowChangedConnection(t *testing.T) {
	db, _, run := seedDelegateParentFixture(t, 3)
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		thread, err := tx.Thread(run.ThreadID)
		if err != nil {
			return err
		}
		thread.AgentIDs = []string{run.Agents[0].ID}
		thread.CoordinatorID = run.Agents[0].ID
		thread.Revision++
		return tx.SaveThread(thread)
	}); err != nil {
		t.Fatal(err)
	}
	checker := sessionChecker{adapter: contract.AdapterInfo{Supported: true, Installed: true}, connection: contract.ConnectionInfo{Identity: "original", ResolvedModel: "fixed"}}
	calls := 0
	runner := nativeRunnerFunc(func(context.Context, contract.Request, contract.Execute, contract.Observe) error {
		calls++
		return contract.NativeFailure("insufficient_quota", "")
	})
	e := &Engine{Store: db, Adapters: checker, Fallback: runner}
	_, stop := startEngine(t, e)
	awaitRun(t, db, run.ID)
	stop()
	id := firstStepID(t, db, run.ID)
	retry, err := e.RetryStep(t.Context(), run.ID, id, domid.NewID())
	if err != nil {
		t.Fatal(err)
	}
	checker.connection.Identity = "other"
	e = &Engine{Store: db, Adapters: checker, Fallback: runner}
	_, stop = startEngine(t, e)
	got := awaitRun(t, db, retry.ID)
	stop()
	if calls != 1 || got.FailureKind != "connection_blocked" {
		t.Fatalf("calls=%d, failure=%s", calls, got.FailureKind)
	}
}
