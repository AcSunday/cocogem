package engine

import (
	"testing"

	"github.com/AcSunday/cocogem/internal/domain/execution"
)

func TestDispatchUsageTreatsMissingCostSeparately(t *testing.T) {
	for _, tc := range []struct {
		name                         string
		reports                      []map[string]any
		usage, cost                  string
		input, output, read, created int64
		usd                          float64
	}{
		{
			name: "turns missing opposite reports",
			reports: []map[string]any{
				{"semantics": "turn", "known": true, "input_tokens": 2, "output_tokens": 3, "cache_read_tokens": 4, "cache_creation_tokens": 5},
				{"semantics": "turn", "cost_known": true, "reported_cost_usd": 0.125},
			},
			usage: "partial", cost: "partial", input: 2, output: 3, read: 4, created: 5, usd: 0.125,
		},
		{
			name:    "cumulative cost only",
			reports: []map[string]any{{"cost_known": true, "reported_cost_usd": 0.25}},
			usage:   "unknown", cost: "known", usd: 0.25,
		},
		{
			name:    "explicit zero and partial input",
			reports: []map[string]any{{"input_tokens": 8, "cost_known": true, "reported_cost_usd": 0.0}},
			usage:   "partial", cost: "known", input: 8,
		},
		{
			name:    "missing amount",
			reports: []map[string]any{{"known": true, "input_tokens": 2, "output_tokens": 1, "cost_known": true}},
			usage:   "known", cost: "unknown", input: 2, output: 1,
		},
		{
			name:    "nonnumeric amount",
			reports: []map[string]any{{"cost_known": true, "reported_cost_usd": "missing"}},
			usage:   "unknown", cost: "unknown",
		},
		{
			name: "failure with incomplete final frame",
			reports: []map[string]any{
				{"known": true, "input_tokens": 8, "output_tokens": 1, "cost_known": true, "reported_cost_usd": 0.5},
				{"output_tokens": 1},
			},
			usage: "known", cost: "known", input: 8, output: 1, usd: 0.5,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var d execution.DispatchReceipt
			for _, data := range tc.reports {
				recordDispatchUsage(&d, data)
			}
			if d.UsageCompleteness != tc.usage || d.CostCompleteness != tc.cost || d.InputTokens != tc.input || d.OutputTokens != tc.output || d.CacheReadTokens != tc.read || d.CacheCreationTokens != tc.created || d.ReportedCostUSD != tc.usd {
				t.Fatalf("dispatch report: %+v", d)
			}
		})
	}
}
