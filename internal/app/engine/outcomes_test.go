package engine

import (
	"github.com/AcSunday/cocogem/internal/domain/conversation"
	"github.com/AcSunday/cocogem/internal/domain/execution"
	"testing"
)

func TestUnverifiedAuthorPreservesReportedVerdict(t *testing.T) {
	step := execution.Step{AgentID: "judge", FromAgentID: "sender", Role: "qa"}
	fact := (reviewSubject{digest: "tree"}).observation(execution.Run{}, step, "a", "c", verdictInput{Verdict: "approved"})
	if fact.ReportedVerdict != "approved" || fact.State != "unknown" || fact.AuthorID != "" || fact.Kind != "qa" {
		t.Fatal(fact)
	}
}

func TestTestObservationRequiresPositiveEvidence(t *testing.T) {
	for _, tc := range []struct {
		title, output, want string
		truncated           bool
	}{
		{"npm test", "", "unknown", false},
		{"go test -count=1 ./...", "ok  pkg  0.001s [no tests to run]", "unknown", false},
		{"go test -count=1 ./...", "ok  pkg  0.001s", "unknown", false},
		{"cargo test", "running 0 tests", "unknown", false},
		{"cargo test", "test result: ok. 1 passed; 0 failed;", "passed", false},
		{"npm test", "echo '1 passed'", "unknown", false},
		{"go test -count=1 ./...", "--- PASS: TestSum (0.00s)", "passed", false},
		{"go test -count=1 ./...", "--- PASS: TestSum (0.00s)", "unknown", true},
	} {
		fact := testObservation(conversation.Source{SHA256: "tree", Title: tc.title, Content: tc.output, Truncated: tc.truncated}, "a", "c", "member")
		if fact.State != tc.want {
			t.Errorf("%q: got %s want %s", tc.output, fact.State, tc.want)
		}
	}
}
