package task

import "testing"

func TestNormalizeBudgetPolicyUpgradesLegacyWithoutUnlimitedDrift(t *testing.T) {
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

func TestDefaultBudgetMatchesFiveMemberTeamBaseline(t *testing.T) {
	budget := DefaultBudgetPolicy()
	if budget.ReworkRounds != 5 || budget.MaxHandoffs != 80 || budget.AutoContinuations != 150 ||
		budget.ParallelBranches != 8 || budget.WriterBranches != 4 || budget.FixRounds != 8 || budget.NoProgressFailures != 4 {
		t.Fatalf("unexpected DefaultBudgetPolicy: %+v", budget)
	}
}
