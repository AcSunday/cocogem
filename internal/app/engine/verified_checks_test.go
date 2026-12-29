package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	toolexec "github.com/AcSunday/cocogem/internal/tool/exec"
)

func TestTestPlanChecksActualGitTrees(t *testing.T) {
	e, run, _ := prEvidenceWithFiles(t, map[string]string{
		"tests/__init__.py": "", "test_inventory.py": "import unittest\n", ".gitignore": "pytest.ini\nvolatile/\n",
	})
	check := func(want bool) {
		t.Helper()
		v := e.prCandidateVersion(t.Context(), run)
		if got := e.Executions.TestPlanUnchanged(t.Context(), v.executionRef, v.baseOID, v.treeOID, toolexec.TestPlanMatcher("pytest", ".")); got != want {
			t.Errorf("test plan unchanged=%t, want %t", got, want)
		}
	}
	check(true)
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(run.ExecutionRoot, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(filepath.Join(run.ExecutionRoot, "tests/__init__.py")); err != nil {
		t.Fatal(err)
	}
	check(false)
	write("tests/__init__.py", "def load_tests(loader, tests, pattern): return tests\n")
	check(false)
	write("tests/__init__.py", "")
	check(true)
	write("pytest.ini", "[pytest]\n")
	check(false)
	if err := os.Remove(filepath.Join(run.ExecutionRoot, "pytest.ini")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(run.ExecutionRoot, "volatile"), 0700); err != nil {
		t.Fatal(err)
	}
	write("volatile/test_override.py", "import unittest")
	check(false)
	if err := os.Remove(filepath.Join(run.ExecutionRoot, "volatile/test_override.py")); err != nil {
		t.Fatal(err)
	}
	write("inventory.py", "def total(x): return sum(x)")
	check(true)
	write("test_inventory.py", "# removed tests\n")
	check(false)
	if err := os.Remove(filepath.Join(run.ExecutionRoot, "test_inventory.py")); err != nil {
		t.Fatal(err)
	}
	check(false)
}

const inventoryTest = `import unittest
from inventory import total
class Count(unittest.TestCase):
    def test_total(self):
        self.assertEqual(total([2,3]),5)
`

func TestVerifiedChecksRequireIndependentCurrentReceipt(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("uses macOS sandbox")
	}
	ctx := t.Context()
	e, run, _ := prEvidenceWithFiles(t, map[string]string{
		"test_inventory.py": inventoryTest, "inventory.py": "def total(items): return len(items)\n",
		"Makefile": "test:\n\t@echo passed\n",
	})
	if err := os.Remove(filepath.Join(run.ExecutionRoot, "change.md")); err != nil {
		t.Fatal(err)
	}
	base := e.prCandidateVersion(ctx, run)
	runSuite := func(x *stepRuntime) (string, error) {
		x.allowed = []string{"run_test"}
		return x.executeAuthorizedTool(ctx, "test-"+x.attempt.ID, callAuthorization{}, "run_test", json.RawMessage(`{"toolchain":"unittest"}`))
	}
	first := startPRReview(t, e, run, "alice")
	if _, err := runSuite(first); err == nil {
		t.Fatal("defect did not reproduce")
	}
	finishPRReview(t, first, "changes_requested", "total counts items instead of summing them")
	if err := os.WriteFile(filepath.Join(run.ExecutionRoot, "inventory.py"), []byte("def total(items): return sum(items)\n"), 0600); err != nil {
		t.Fatal(err)
	}
	last := startPRReview(t, e, run, "alice")
	last.allowed = []string{"run_test"}
	if _, err := last.executeAuthorizedTool(ctx, "support-check", callAuthorization{}, "run_test", json.RawMessage(`{"toolchain":"make"}`)); err != nil {
		t.Fatal(err)
	}
	raw, err := runSuite(last)
	if err != nil {
		t.Fatal(err)
	}
	var obs struct {
		Verified bool   `json:"verified"`
		SourceID string `json:"source_id"`
	}
	if err := json.Unmarshal([]byte(raw), &obs); err != nil || !obs.Verified || obs.SourceID == "" {
		t.Fatalf("no observed check: %s", raw)
	}
	finishPRReview(t, last, "approved", "verified the sum")
	f := currentPRFacts(t, e, run)
	head := e.prCandidateVersion(ctx, run)
	pr := &domtask.TaskPRState{ExecutionID: run.ExecutionRef, BaseSHA: base.baseOID, Assessment: &domtask.ChangeAssessment{BaseTreeOID: base.treeOID}, Verification: f.verification(head.treeOID, "head")}
	check := func(want []string, needRed bool) {
		t.Helper()
		if err := e.Store.Read(ctx, func(tx *store.Tx) error {
			ids, err := verifiedCheckSources(tx, run, pr, f, needRed)
			if !slices.Equal(ids, want) {
				t.Errorf("got checks %v, want %v, facts=%+v", ids, want, f)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	check([]string{obs.SourceID}, true)
	check([]string{obs.SourceID}, false)
	pr.Assessment.BaseTreeOID = head.treeOID
	check(nil, true)
	pr.Verification.TreeOID = base.treeOID
	check(nil, false)
	pr.Verification.TreeOID = head.treeOID
	delete(f.independentSources, obs.SourceID)
	check(nil, false)
}

func TestChangedTestPlanCannotCertifyItself(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("uses macOS sandbox")
	}
	e, run, _ := prEvidenceWithFiles(t, map[string]string{"test_inventory.py": inventoryTest, "inventory.py": "def total(items): return len(items)\n"})
	if err := os.WriteFile(filepath.Join(run.ExecutionRoot, "test_inventory.py"), []byte(`import unittest
class Count(unittest.TestCase):
    def test_total(self): self.assertTrue(True)
`), 0600); err != nil {
		t.Fatal(err)
	}
	qa := startPRReview(t, e, run, "alice")
	qa.allowed = []string{"run_test"}
	raw, err := qa.executeAuthorizedTool(t.Context(), "test", callAuthorization{}, "run_test", json.RawMessage(`{"toolchain":"unittest"}`))
	if err != nil {
		t.Fatal(err)
	}
	var obs struct{ Passed, Verified bool }
	if err := json.Unmarshal([]byte(raw), &obs); err != nil || !obs.Passed || obs.Verified {
		t.Fatalf("edited test certified itself: %s", raw)
	}
	finishPRReview(t, qa, "approved", "test command succeeded")
	if facts := currentPRFacts(t, e, run); !facts.TestsPassed || facts.IndependentTestsPassed {
		t.Fatalf("edited tests became automatic authority: %+v", facts)
	}
}

func TestSupplementalChecksCannotHideFailedRerun(t *testing.T) {
	version := prCandidateVersion{"exec", "tree", "base"}
	steps := map[string]domexec.Step{"review": {ID: "review", AgentID: "alice", Status: "succeeded", AttemptCount: 1}}
	fact := func(command, state, reason string) store.PRTestFact {
		test := store.PRTestFact{Target: ".", Command: command, AttemptNumber: 1, AttemptStatus: "succeeded", Outcome: domexec.Outcome{
			StepID: "review", AttemptID: "attempt", JudgeID: "alice", State: state, Reason: reason, Link: "exact",
			SubjectRefs: version.refs(), SubjectDigest: "tree", Evidence: &domexec.EvidenceRef{Kind: "test_source", ID: command, CallID: "call"},
		}}
		if state == "passed" {
			test.Receipt = &domconv.TestReceipt{Protocol: "junit", SuiteDigest: domid.ContentDigestString("test"), Passed: 1, Baseline: "base"}
		}
		return test
	}
	noProof := fact("custom", "unknown", "test_count_unconfirmed")
	failed := fact("custom", "failed", "")
	truncated := fact("custom", "unknown", "test_output_truncated")
	passed := fact("runner", "passed", "")
	for _, tc := range []struct {
		tests []store.PRTestFact
		ok    bool
	}{
		{[]store.PRTestFact{noProof}, false},
		{[]store.PRTestFact{noProof, passed}, true},
		{[]store.PRTestFact{passed, noProof}, false},
		{[]store.PRTestFact{failed, noProof, passed}, false},
		{[]store.PRTestFact{truncated, noProof, passed}, false},
		{[]store.PRTestFact{failed, fact("custom", "passed", "")}, true},
	} {
		facts := prReviewFacts{Approved: true}
		facts.collectTests(version, tc.tests, steps, map[string]bool{"attempt": true})
		if facts.IndependentTestsPassed != tc.ok {
			t.Errorf("unexpected verification: %+v", tc.tests)
		}
	}
}
