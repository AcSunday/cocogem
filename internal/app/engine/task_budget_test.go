package engine

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"

	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/testutil"
)

func seedTaskRun(t *testing.T) (*store.Store, tasksvc.TaskView, domexec.Run) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ws := domws.Workspace{ID: "budget-ws", Name: "预算", Revision: 1}
	th := domconv.Thread{ID: "budget-thread", WorkspaceID: ws.ID, Revision: 1, UpdatedAt: domid.Now()}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(ws); err != nil {
			return err
		}
		return tx.SaveThread(th)
	}); err != nil {
		t.Fatal(err)
	}
	created, err := tasksvc.New(db, nil).CreateTask(t.Context(), tasksvc.CreateTaskInput{
		WorkspaceID: ws.ID, ThreadID: th.ID, Goal: "持续推进任务", SourceMessageID: "message", AcceptedBy: "user",
	})
	if err != nil {
		t.Fatal(err)
	}
	run := domexec.Run{
		ID: "budget-run", WorkspaceID: ws.ID, Workspace: ws, ThreadID: th.ID,
		TaskID: created.Task.ID, TaskRevision: 1, Status: "queued", CreatedAt: domid.Now(),
		Input: domexec.RunInput{Message: "继续"}, AutomaticContinuation: true,
		Delivery: &domconv.Delivery{MessageIDs: []string{}, ArtifactRefs: []domconv.ArtifactRef{}},
	}
	return db, created, run
}

func TestTaskBudgetSettlesStartFinishAndQueuedCancellation(t *testing.T) {
	db, created, run := seedTaskRun(t)
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.ReserveTaskRun(&run); err != nil {
			return err
		}
		return tx.InsertRun(run, "budget-key", "budget-hash")
	}); err != nil {
		t.Fatal(err)
	}
	engine := Engine{Store: db, Runners: map[string]contract.Runner{"": testutil.Loop{Model: testutil.Model{}}}, Limits: DefaultLimits()}
	admission, err := engine.admitRun(t.Context(), run)
	if err != nil {
		t.Fatal(err)
	}
	if !admission.run.BudgetStarted || admission.run.TaskID != created.Task.ID {
		t.Fatalf("admission lost task budget identity: %+v", admission.run)
	}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		current, err := tx.Run(run.ID)
		if err != nil {
			return err
		}
		current.Status = "succeeded"
		current.FinishedAt = domid.Now()
		if err := tx.SaveRun(current); err != nil {
			return err
		}
		return tx.TaskRunFinished(current)
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		account, err := tx.BudgetAccount(created.Budget.ID)
		if err != nil {
			return err
		}
		if account.UsedContinuations != 1 || account.ReservedRuns != 0 || account.ActiveBranches != 0 {
			t.Fatalf("settled account = %+v", account)
		}
		task, err := tx.Task(created.Task.ID)
		if err != nil {
			return err
		}
		if task.Status != "ready" || task.EvaluationStatus != "incomplete" || task.CurrentRunID != "" {
			t.Fatalf("Run success completed or retained task execution: %+v", task)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	queued := run
	queued.ID = "queued-cancel"
	queued.Status = "queued"
	queued.BudgetStarted = false
	queued.BudgetReserved = false
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.ReserveTaskRun(&queued); err != nil {
			return err
		}
		return tx.InsertRun(queued, "queued-cancel-key", "queued-cancel-hash")
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Cancel(t.Context(), queued.ID); err != nil {
		t.Fatal(err)
	}
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		account, err := tx.BudgetAccount(created.Budget.ID)
		if err != nil {
			return err
		}
		if account.UsedContinuations != 1 || account.ReservedRuns != 0 {
			t.Fatalf("queued cancellation refunded started work or retained reservation: %+v", account)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestTaskBudgetAdmissionRetriesReservation(t *testing.T) {
	db, created, run := seedTaskRun(t)
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		run.BudgetAccountID = created.Budget.ID
		return tx.InsertRun(run, "unreserved-key", "unreserved-hash")
	}); err != nil {
		t.Fatal(err)
	}
	engine := Engine{Store: db, Runners: map[string]contract.Runner{"": testutil.Loop{Model: testutil.Model{}}}, Limits: DefaultLimits()}
	admission, err := engine.admitRun(t.Context(), run)
	if err != nil || !admission.run.BudgetReserved || !admission.run.BudgetStarted {
		t.Fatalf("automatic admission did not reserve and start: %+v, %v", admission.run, err)
	}
}

func TestTaskBudgetExhaustionKeepsQueuedRunForAdjustment(t *testing.T) {
	db, created, run := seedTaskRun(t)
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		account, err := tx.BudgetAccount(created.Budget.ID)
		if err != nil {
			return err
		}
		account.Policy.AutoContinuations = 1
		account.UsedContinuations = 1
		account.Revision++
		if err := tx.SaveBudgetAccount(account, account.Revision-1); err != nil {
			return err
		}
		run.BudgetAccountID = created.Budget.ID
		return tx.InsertRun(run, "waiting-budget-key", "waiting-budget-hash")
	}); err != nil {
		t.Fatal(err)
	}
	engine := Engine{Store: db, Runners: map[string]contract.Runner{"": testutil.Loop{Model: testutil.Model{}}}, Limits: DefaultLimits()}
	if _, err := engine.admitRun(t.Context(), run); !errors.Is(err, domid.ErrBudgetExhausted) {
		t.Fatalf("exhausted admission = %v", err)
	}
	view, err := tasksvc.New(db, nil).Task(t.Context(), created.Task.ID)
	if err != nil || view.Task.Status != "waiting" || view.Task.WaitingReason != "budget" {
		t.Fatalf("waiting task = %+v, %v", view.Task, err)
	}
	policy := view.Budget.Policy
	policy.AutoContinuations = 2
	if _, err := tasksvc.New(db, nil).AdjustBudget(t.Context(), created.Task.ID, view.Budget.Revision, policy); err != nil {
		t.Fatal(err)
	}
	admission, err := engine.admitRun(t.Context(), run)
	if err != nil || admission.run.ID != run.ID || !admission.run.BudgetStarted {
		t.Fatalf("adjusted queued run was not admitted: %+v, %v", admission.run, err)
	}
}
