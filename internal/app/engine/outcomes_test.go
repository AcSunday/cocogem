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

const passingGoReport = "=== RUN   TestSum\n--- PASS: TestSum (0.00s)\nPASS\nok  \tpkg\t0.001s\n"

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
		{"go test -count=1 -v ./...", passingGoReport, "passed", false},
		{"go test -count=1 -v ./...", passingGoReport, "unknown", true},
		{"go test -count=1 -v ./...", "--- PASS: TestSum (0.00s)", "unknown", false},
	} {
		fact := testObservation(conversation.Source{SHA256: "tree", Title: tc.title, Content: tc.output, Truncated: tc.truncated}, "a", "c", "member")
		if fact.State != tc.want {
			t.Errorf("%q: got %s want %s", tc.output, fact.State, tc.want)
		}
	}
}

func TestGoReportRequiresAPassingLeafInANonemptyPackage(t *testing.T) {
	// Real -v output when TestGroup has only an unmatched subtest.
	const noMatch = "=== RUN   TestGroup\n--- PASS: TestGroup (0.00s)\ntesting: warning: no tests to run\nPASS\nok  \tqa\t0.436s [no tests to run]\n"
	const group = "=== RUN   TestGroup\n=== RUN   TestGroup/child\n--- PASS: TestGroup (0.00s)\n"
	const skipped = group + "    --- SKIP: TestGroup/child (0.00s)\nPASS\nok  \tqa\t0.432s\n"
	const ran = group + "    --- PASS: TestGroup/child (0.00s)\nPASS\nok  \tqa\t0.432s\n"
	for _, tc := range []struct {
		output string
		want   bool
	}{
		{noMatch, false}, {skipped, false}, {ran, true},
		{noMatch + skipped, false}, {noMatch + ran, true}, {skipped + passingGoReport, true},
	} {
		if got := positiveTestReport(conversation.Source{Title: "go test -count=1 -v -run TestGroup/child ./...", Content: tc.output}); got != tc.want {
			t.Errorf("report passed = %v, want %v for %q", got, tc.want, tc.output)
		}
	}
}
