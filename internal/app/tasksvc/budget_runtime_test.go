package tasksvc

import (
	"github.com/AcSunday/cocogem/internal/app/permissionsvc"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"testing"
)

func TestSettingsWritePathPreservesExplicitZeroAndRuntimeDefaults(t *testing.T) {
	db, _, _ := setup(t)
	startupRuntime := domws.DefaultRuntimePolicy()
	startupRuntime.MaxParallelRuns = 9
	startupRuntime.RunTimeoutSeconds = 7200
	service := NewWithDefaults(db, startupRuntime)

	// Unsaved RuntimePolicy reflects startup/env defaults on read.
	initial, err := service.Settings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if initial.RuntimePolicy.MaxParallelRuns != 9 || initial.RuntimePolicy.RunTimeoutSeconds != 7200 || initial.RuntimePolicy.PolicyVersion != 0 {
		t.Fatalf("initial runtime policy = %+v", initial.RuntimePolicy)
	}

	// Client PATCH omitting policy_version with explicit 0 ("unlimited") must
	// persist as unlimited rather than being rewritten as a legacy v1 default.
	unlimited := domtask.BudgetPolicy{
		ReworkRounds:       0,
		MaxHandoffs:        0,
		AutoContinuations:  0,
		ParallelBranches:   4,
		WriterBranches:     2,
		FixRounds:          0,
		NoProgressFailures: 0,
	}
	changed, err := service.Perms().UpdateSettings(t.Context(), initial.Revision, permissionsvc.SettingsPatch{
		CollaborationBudget: &unlimited,
	})
	if err != nil {
		t.Fatal(err)
	}
	if changed.Settings.CollaborationBudget.PolicyVersion != domtask.BudgetPolicyVersion ||
		changed.Settings.CollaborationBudget.ReworkRounds != 0 ||
		changed.Settings.CollaborationBudget.AutoContinuations != 0 {
		t.Fatalf("explicit unlimited budget was overwritten: %+v", changed.Settings.CollaborationBudget)
	}
	// Saving collaboration must not stamp RuntimePolicy.PolicyVersion or overwrite env defaults.
	if changed.Settings.RuntimePolicy.MaxParallelRuns != 9 || changed.RuntimeMoved {
		t.Fatalf("unrelated runtime policy changed: %+v", changed)
	}

	// Explicit RuntimePolicy save becomes authoritative over startup env defaults.
	savedRuntime := domws.DefaultRuntimePolicy()
	savedRuntime.MaxParallelRuns = 12
	savedRuntime.TransientRetryLimit = 0
	savedRuntime.StallAction = "stop"
	changed2, err := service.Perms().UpdateSettings(t.Context(), changed.Settings.Revision, permissionsvc.SettingsPatch{
		RuntimePolicy: &savedRuntime,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !changed2.RuntimeMoved || changed2.Settings.RuntimePolicy.PolicyVersion != domws.RuntimePolicyVersion ||
		changed2.Settings.RuntimePolicy.MaxParallelRuns != 12 || changed2.Settings.RuntimePolicy.TransientRetryLimit != 0 {
		t.Fatalf("saved runtime policy = %+v", changed2.Settings.RuntimePolicy)
	}
	// Collaboration unlimited settings stay intact across field-merge PATCH.
	if changed2.Settings.CollaborationBudget.AutoContinuations != 0 {
		t.Fatalf("collaboration budget lost on runtime patch: %+v", changed2.Settings.CollaborationBudget)
	}
}

func TestAdjustBudgetUnlimitedLiftsWaitingReasonsAndLegacyReadNormalizes(t *testing.T) {
	db, service, th := setup(t)
	created := create(t, service, th)

	// Simulate a legacy v1 budget account stored in SQLite without PolicyVersion/new fields.
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		account, err := tx.BudgetAccount(created.Budget.ID)
		if err != nil {
			return err
		}
		account.Policy = domtask.BudgetPolicy{
			AutoContinuations:  1,
			ParallelBranches:   4,
			WriterBranches:     2,
			FixRounds:          1,
			NoProgressFailures: 1,
		}
		account.UsedContinuations = 1
		account.FixRoundsByIssue = map[string]int{"issue-1": 1}
		account.NoProgressByBranch = map[string]int{"issue-1": 1}
		account.Revision++
		if err := tx.SaveBudgetAccount(account, account.Revision-1); err != nil {
			return err
		}
		task, err := tx.Task(created.Task.ID)
		if err != nil {
			return err
		}
		task.Status = "waiting"
		task.WaitingReason = "fix_limit"
		return tx.SaveTask(task, task.CurrentRevision)
	}); err != nil {
		t.Fatal(err)
	}

	// Store read path upgrades v1 new fields without turning them into 0 (unlimited).
	view, err := service.Task(t.Context(), created.Task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if view.Budget.Policy.PolicyVersion != domtask.BudgetPolicyVersion ||
		view.Budget.Policy.ReworkRounds != domtask.DefaultBudgetPolicy().ReworkRounds ||
		view.Budget.Policy.MaxHandoffs != domtask.DefaultBudgetPolicy().MaxHandoffs ||
		view.Budget.Policy.AutoContinuations != 1 {
		t.Fatalf("legacy budget normalization failed: %+v", view.Budget.Policy)
	}

	// Adjusting budget to explicit unlimited (0) without PolicyVersion lifts waiting_reason
	// and permits new automatic continuation reservations.
	nextPolicy := view.Budget.Policy
	nextPolicy.PolicyVersion = 0
	nextPolicy.AutoContinuations = 0
	nextPolicy.FixRounds = 0
	nextPolicy.NoProgressFailures = 0
	adjusted, err := service.AdjustBudget(t.Context(), created.Task.ID, view.Budget.Revision, nextPolicy)
	if err != nil {
		t.Fatal(err)
	}
	if adjusted.Policy.AutoContinuations != 0 || adjusted.Policy.FixRounds != 0 || !adjusted.HasContinuationCapacity() {
		t.Fatalf("adjusted unlimited policy = %+v", adjusted)
	}
	reloaded, err := service.Task(t.Context(), created.Task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Task.Status != "ready" || reloaded.Task.WaitingReason != "" {
		t.Fatalf("task was not lifted from waiting: %+v", reloaded.Task)
	}
	if _, err := service.ReserveRun(t.Context(), created.Task.ID, true); err != nil {
		t.Fatalf("unlimited continuation reservation failed: %v", err)
	}
}
