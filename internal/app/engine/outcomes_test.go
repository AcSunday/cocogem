package engine

import (
	"testing"

	"github.com/AcSunday/cocogem/internal/domain/conversation"
	"github.com/AcSunday/cocogem/internal/domain/execution"
	"github.com/AcSunday/cocogem/internal/domain/id"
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
	valid := conversation.TestReceipt{Protocol: "junit", Passed: 1, SuiteDigest: id.ContentDigestString("suite")}
	for _, tc := range []struct {
		label, want string
		mutate      func(*conversation.Source)
	}{
		{"case passed", "passed", func(*conversation.Source) {}},
		{"console only", "unknown", func(s *conversation.Source) { s.TestReceipt = nil }},
		{"no case", "unknown", func(s *conversation.Source) { s.TestReceipt.Passed = 0 }},
		{"invalid digest", "unknown", func(s *conversation.Source) { s.TestReceipt.SuiteDigest = "forged" }},
		{"failed case with exit zero", "unknown", func(s *conversation.Source) { s.TestReceipt.Failed = 1 }},
		{"nonzero", "failed", func(s *conversation.Source) { s.ExitCode = 1 }},
		{"timeout", "failed", func(s *conversation.Source) { s.TimedOut = true }},
		{"truncated", "unknown", func(s *conversation.Source) { s.Truncated = true }},
		{"source changed", "unknown", func(s *conversation.Source) { s.SHA256 = "" }},
		{"lint", "unknown", func(s *conversation.Source) { s.Kind = "check" }},
	} {
		receipt := valid
		src := conversation.Source{Kind: "test", SHA256: "tree", Title: "go test -v ./...", Content: passingGoReport, TestReceipt: &receipt}
		tc.mutate(&src)
		if got := testObservation(src, "a", "c", "member"); got.State != tc.want {
			t.Errorf("%s: %+v", tc.label, got)
		}
	}
}

func TestReproductionRequiresSameExecutedCases(t *testing.T) {
	prior := conversation.TestReceipt{Protocol: "junit", Failed: 1, SuiteDigest: id.ContentDigestString("suite"), Baseline: "base"}
	current := prior
	current.Failed, current.Passed = 0, 1
	after := conversation.Source{Kind: "test", Title: "make test", Path: "orders", SHA256: "after", TestReceipt: &current}
	before := after
	before.TestReceipt, before.SHA256, before.ExitCode = &prior, "before", 1
	if !reproduced(before, after) {
		t.Fatal("a failing case passed on the reviewed version")
	}
	for _, mutate := range []func(*conversation.Source){
		func(s *conversation.Source) { s.TestReceipt = nil },
		func(s *conversation.Source) { s.TestReceipt.SuiteDigest = id.ContentDigestString("different") },
		func(s *conversation.Source) { s.TestReceipt.Baseline = "changed" },
		func(s *conversation.Source) { s.Path = "inventory" },
		func(s *conversation.Source) { s.Truncated = true },
		func(s *conversation.Source) { s.TimedOut = true },
		func(s *conversation.Source) { s.SHA256 = after.SHA256 },
		func(s *conversation.Source) { s.ExitCode = 0 },
	} {
		s, r := before, prior
		s.TestReceipt = &r
		mutate(&s)
		if reproduced(s, after) {
			t.Errorf("unrelated failure: %+v", s)
		}
	}
}
