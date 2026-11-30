package workspace

import "testing"

func TestNormalizeBudgetPolicyUpgradesLegacyWithoutUnlimitedDrift(t *testing.T) {
	// A legacy v1 snapshot saved custom old fields without PolicyVersion or new fields.
	legacy := BudgetPolicy{
		AutoContinuations:  20,
		ParallelBranches:   4,
		WriterBranches:     2,
		FixRounds:          3,
		NoProgressFailures: 2,
	}
	got := NormalizeBudgetPolicy(legacy)
	if got.PolicyVersion != BudgetPolicyVersion {
		t.Fatalf("PolicyVersion = %d, want %d", got.PolicyVersion, BudgetPolicyVersion)
	}
	if got.ReworkRounds != DefaultBudgetPolicy().ReworkRounds || got.MaxHandoffs != DefaultBudgetPolicy().MaxHandoffs {
		t.Fatalf("new fields were not backfilled: %+v", got)
	}
	if got.AutoContinuations != 20 || got.ParallelBranches != 4 || got.WriterBranches != 2 || got.FixRounds != 3 || got.NoProgressFailures != 2 {
		t.Fatalf("existing v1 fields were altered: %+v", got)
	}

	// An explicit v2 policy preserves zero ("unlimited") values intact.
	unlimited := BudgetPolicy{
		PolicyVersion:      BudgetPolicyVersion,
		ReworkRounds:       0,
		MaxHandoffs:        0,
		AutoContinuations:  0,
		ParallelBranches:   6,
		WriterBranches:     3,
		FixRounds:          0,
		NoProgressFailures: 0,
	}
	if got := NormalizeBudgetPolicy(unlimited); got != unlimited {
		t.Fatalf("v2 unlimited policy was altered: %+v", got)
	}
	if err := ValidateBudgetPolicy(unlimited); err != nil {
		t.Fatalf("v2 unlimited policy rejected: %v", err)
	}
	account := BudgetAccount{Policy: unlimited, UsedContinuations: 500, ReservedRuns: 10}
	if !account.HasContinuationCapacity() {
		t.Fatal("unlimited account reported no continuation capacity")
	}
}

func TestValidateBudgetPolicyBounds(t *testing.T) {
	bad := []BudgetPolicy{
		{PolicyVersion: 2, ReworkRounds: -1, MaxHandoffs: 10, AutoContinuations: 10, ParallelBranches: 2, WriterBranches: 1, FixRounds: 1, NoProgressFailures: 1},
		{PolicyVersion: 2, ReworkRounds: 101, MaxHandoffs: 10, AutoContinuations: 10, ParallelBranches: 2, WriterBranches: 1, FixRounds: 1, NoProgressFailures: 1},
		{PolicyVersion: 2, ReworkRounds: 5, MaxHandoffs: 501, AutoContinuations: 10, ParallelBranches: 2, WriterBranches: 1, FixRounds: 1, NoProgressFailures: 1},
		{PolicyVersion: 2, ReworkRounds: 5, MaxHandoffs: 10, AutoContinuations: 10, ParallelBranches: 0, WriterBranches: 1, FixRounds: 1, NoProgressFailures: 1},
		{PolicyVersion: 2, ReworkRounds: 5, MaxHandoffs: 10, AutoContinuations: 10, ParallelBranches: 2, WriterBranches: 3, FixRounds: 1, NoProgressFailures: 1},
	}
	for i, tc := range bad {
		if err := ValidateBudgetPolicy(tc); err == nil {
			t.Fatalf("case %d accepted invalid policy: %+v", i, tc)
		}
	}
}

func TestValidateRuntimePolicyAndActionMapping(t *testing.T) {
	p := DefaultRuntimePolicy()
	if err := ValidateRuntimePolicy(p); err != nil {
		t.Fatalf("default runtime policy rejected: %v", err)
	}
	disabled := p
	disabled.TransientRetryLimit = 0
	disabled.FirstResponseTimeoutSeconds = 0
	disabled.StallTimeoutSeconds = 0
	disabled.RunTimeoutSeconds = 0
	disabled.StepTimeoutSeconds = 0
	disabled.StallAction = "stop"
	if err := ValidateRuntimePolicy(disabled); err != nil {
		t.Fatalf("disabled timeout/retry runtime policy rejected: %v", err)
	}
	for name, edit := range map[string]func(*RuntimePolicy){
		"parallel low":     func(r *RuntimePolicy) { r.MaxParallelRuns = 0 },
		"parallel high":    func(r *RuntimePolicy) { r.MaxParallelRuns = 33 },
		"retry high":       func(r *RuntimePolicy) { r.TransientRetryLimit = 21 },
		"first resp low":   func(r *RuntimePolicy) { r.FirstResponseTimeoutSeconds = 5 },
		"stall low":        func(r *RuntimePolicy) { r.StallTimeoutSeconds = 10 },
		"stall action bad": func(r *RuntimePolicy) { r.StallAction = "kill" },
		"run timeout low":  func(r *RuntimePolicy) { r.RunTimeoutSeconds = 30 },
		"step timeout low": func(r *RuntimePolicy) { r.StepTimeoutSeconds = 10 },
		"history msg high": func(r *RuntimePolicy) { r.HistoryMessages = 2001 },
		"history tok low":  func(r *RuntimePolicy) { r.HistoryTokens = 512 },
	} {
		t.Run(name, func(t *testing.T) {
			copy := p
			edit(&copy)
			if err := ValidateRuntimePolicy(copy); err == nil {
				t.Fatalf("invalid runtime policy accepted: %+v", copy)
			}
		})
	}
	if got := ActionForTool("list_history"); got != "read" {
		t.Fatalf("ActionForTool(list_history) = %q, want read", got)
	}
}

func TestDefaultPoliciesMatchFiveMemberTeamBaseline(t *testing.T) {
	budget := DefaultBudgetPolicy()
	if budget.ReworkRounds != 5 || budget.MaxHandoffs != 80 || budget.AutoContinuations != 150 ||
		budget.ParallelBranches != 8 || budget.WriterBranches != 4 || budget.FixRounds != 8 || budget.NoProgressFailures != 4 {
		t.Fatalf("unexpected DefaultBudgetPolicy: %+v", budget)
	}
	runtime := DefaultRuntimePolicy()
	if runtime.MaxParallelRuns != 8 || runtime.TransientRetryLimit != 5 {
		t.Fatalf("unexpected DefaultRuntimePolicy: %+v", runtime)
	}
}
