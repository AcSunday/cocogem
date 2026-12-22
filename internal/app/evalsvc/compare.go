package evalsvc

import (
	"errors"

	"github.com/AcSunday/cocogem/internal/domain/eval"
)

func isTerminalBatchState(state string) bool {
	return state == "succeeded" || state == "failed" || state == "incomplete"
}

// CompareBatches computes exact deltas between two completed batches pinned to the same suite digest.
func CompareBatches(baseline, candidate eval.Batch) (eval.BatchComparison, error) {
	if baseline.WorkspaceID == "" || baseline.WorkspaceID != candidate.WorkspaceID {
		return eval.BatchComparison{}, errors.New("只能对比同一项目下的回归批次")
	}
	if !isTerminalBatchState(baseline.State) || !isTerminalBatchState(candidate.State) {
		return eval.BatchComparison{}, errors.New("只能对比已完成的回归批次")
	}
	if baseline.SuiteID != candidate.SuiteID || baseline.SuiteDigest != candidate.SuiteDigest {
		return eval.BatchComparison{}, errors.New("只能对比相同套件快照（suite_digest）的回归批次")
	}
	baseByCase := make(map[string]eval.Assignment, len(baseline.Assignments))
	for _, a := range baseline.Assignments {
		baseByCase[a.CaseID] = a
	}
	out := eval.BatchComparison{
		WorkspaceID: baseline.WorkspaceID,
		SuiteID:     baseline.SuiteID,
		SuiteDigest: baseline.SuiteDigest,
		BaselineID:  baseline.ID,
		CandidateID: candidate.ID,
		DeltaPassed: candidate.Passed - baseline.Passed,
		DeltaFailed: candidate.Failed - baseline.Failed,
		DeltaTokens: candidate.TotalTokens - baseline.TotalTokens,
		DeltaWallMS: candidate.TotalWallMS - baseline.TotalWallMS,
		DeltaRework: candidate.TotalRework - baseline.TotalRework,
		PerCase:     make([]eval.CaseComparison, 0, len(candidate.Assignments)),
	}
	for _, cand := range candidate.Assignments {
		base := baseByCase[cand.CaseID]
		verdict := "unchanged"
		switch {
		case base.Status != "passed" && cand.Status == "passed":
			verdict = "improved"
			out.Improvements++
		case base.Status == "passed" && cand.Status != "passed":
			verdict = "regressed"
			out.Regressions++
		}
		out.PerCase = append(out.PerCase, eval.CaseComparison{
			CaseID:          cand.CaseID,
			CaseTitle:       cand.CaseTitle,
			BaselineStatus:  base.Status,
			CandidateStatus: cand.Status,
			Verdict:         verdict,
			DeltaTokens:     cand.TotalTokens - base.TotalTokens,
			DeltaWallMS:     cand.WallMS - base.WallMS,
			DeltaRework:     cand.ReworkCount - base.ReworkCount,
		})
	}
	return out, nil
}
