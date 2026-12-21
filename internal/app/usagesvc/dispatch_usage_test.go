package usagesvc

import (
	"testing"

	"github.com/AcSunday/cocogem/internal/domain/execution"
)

func TestDispatchUsagePartialCoverage(t *testing.T) {
	input := &execution.AttemptInput{Dispatches: []execution.DispatchReceipt{
		{State: "unknown"},
		{State: "submitted", Result: "succeeded", UsageCompleteness: "known", InputTokens: 7, CostCompleteness: "known", ReportedCostUSD: 0.125},
	}}
	raw := execution.Attempt{UsageKnown: true, InputTokens: 7, CostKnown: true, ReportedCostUSD: 0.125}
	total := attemptUsage(raw, input)
	if total.CostCompleteness != "partial" || total.UsageCompleteness != "partial" || total.InputTokens != 7 || total.ReportedCostUSD != 0.125 {
		t.Fatalf("unconfirmed first invocation was lost: %+v", total)
	}
	summary := traceUsage(execution.Run{}, []execution.TraceStep{{Attempts: []execution.TraceAttempt{
		{Input: input, CostCompleteness: total.CostCompleteness, ReportedCostUSD: total.ReportedCostUSD},
	}}})
	if summary.Attempts != 1 || summary.Dispatches != 2 || summary.UsageKnown != 0 || summary.CostKnown != 0 || summary.DispatchUsageKnown != 1 || summary.DispatchCostKnown != 1 || summary.CostReported != 1 || summary.ReportedCostUSD != 0.125 {
		t.Errorf("summary: %+v", summary)
	}
}

func TestDispatchUsageRetainsHistoricalAmounts(t *testing.T) {
	raw := execution.Attempt{UsageKnown: true, InputTokens: 7, CostKnown: true, ReportedCostUSD: 0.125}
	if old := attemptUsage(raw, nil); old.CostCompleteness != "known" || old.ReportedCostUSD != 0.125 || old.InputTokens != 7 {
		t.Errorf("missing old attempt: %+v", old)
	}
	legacy := &execution.AttemptInput{Dispatches: []execution.DispatchReceipt{{State: "unknown"}, {State: "submitted"}}}
	if old := attemptUsage(raw, legacy); old.UsageCompleteness != "partial" || old.CostCompleteness != "partial" || old.ReportedCostUSD != 0.125 || old.InputTokens != 7 {
		t.Errorf("legacy multi-dispatch coverage: %+v", old)
	}
}

func TestDispatchUsageDoesNotRecoverExplicitlyUnknownReports(t *testing.T) {
	raw := execution.Attempt{UsageKnown: true, CostKnown: true}
	input := &execution.AttemptInput{Dispatches: []execution.DispatchReceipt{{UsageCompleteness: "unknown", CostCompleteness: "unknown"}}}
	if usage := attemptUsage(raw, input); usage.CostCompleteness != "unknown" || usage.UsageCompleteness != "unknown" {
		t.Fatalf("missing report turned into a zero amount: %+v", usage)
	}
}
