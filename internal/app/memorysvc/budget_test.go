package memorysvc

import (
	"github.com/AcSunday/cocogem/internal/domain/memory"
	"testing"
)

func TestSearchBudgetSpansAttemptsAndCountsNewRevisions(t *testing.T) {
	a := memory.QueryReceipt{Mode: "search", AttemptID: "a", Key: "one", Digest: "q1", Hits: []string{"m@1"}, Tokens: 400}
	b := memory.QueryReceipt{Mode: "search", AttemptID: "b", Key: "two", Digest: "q2", Hits: []string{"m@1"}, Tokens: 700}
	c := memory.QueryReceipt{Mode: "search", AttemptID: "b", Key: "three", Digest: "q3", Tokens: 100}
	for _, tt := range []struct {
		rows               []memory.QueryReceipt
		mode, digest, stop string
		left               int
	}{
		{[]memory.QueryReceipt{a, b}, "search", "q1", "duplicate", 900},
		{[]memory.QueryReceipt{a, b, c}, "search", "q4", "no_new_hits", 800},
		{[]memory.QueryReceipt{a, b, c}, "read", "read", "no_new_hits", 800},
		{[]memory.QueryReceipt{{Mode: "auto", Tokens: 600}, {Mode: "read", Tokens: 1400}}, "search", "q", "tokens", 0},
		{[]memory.QueryReceipt{{Mode: "read", ElapsedMS: 3000}}, "search", "q", "timeout", 2000},
		{[]memory.QueryReceipt{{Mode: "read"}, {Mode: "read"}, {Mode: "read"}}, "read", "r4", "read_limit", 2000},
		{[]memory.QueryReceipt{{Mode: "search", Hits: []string{"m@1"}}, {Mode: "search", Hits: []string{"m@2"}}, {Mode: "search", Hits: []string{"m@3"}}}, "search", "q", "search_limit", 2000},
	} {
		budget := retrievalBudget(tt.rows, tt.mode, tt.digest)
		if budget.stop != tt.stop || budget.tokens != tt.left {
			t.Errorf("%s %s: got %+v", tt.mode, tt.digest, budget)
		}
	}
}
