package engine

import (
	"regexp"
	"slices"
	"strings"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

var (
	ansiCodes      = regexp.MustCompile(`\x1b\[[0-9;]*m`)
	jsTestCommand  = regexp.MustCompile(`^(?:npm|pnpm|yarn|node [^\n]*?/(?:npm-cli\.js|pnpm\.cjs|yarn\.js)) run test(?: -- [A-Za-z0-9_./:-]+)?$`)
	jsFilePass     = regexp.MustCompile(`(?m)^\s*Test Files\s+[1-9][0-9]* passed \([1-9][0-9]*\)\s*$`)
	jsTestsPass    = regexp.MustCompile(`(?m)^\s*Tests\s+[1-9][0-9]* passed \([1-9][0-9]*\)\s*$`)
	jsTestRow      = regexp.MustCompile(`(?m)^\s*(?:✓|✔)\s+\S+\s+\([1-9][0-9]* tests?(?:\s*\|[^)]*)?\)`)
	jsSingleFailed = regexp.MustCompile(`(?m)^\s*Tests\s+1 failed \(1\)\s*$`)
	jsSinglePassed = regexp.MustCompile(`(?m)^\s*Tests\s+1 passed \(1\)\s*$`)
	goFail         = regexp.MustCompile(`(?m)^\s*--- FAIL: ((?:Test|Example|Fuzz)\S*) \([0-9.]+s\)$`)
)

func positiveJSReport(source domconv.Source) bool {
	if !jsTestCommand.MatchString(source.Title) {
		return false
	}
	report := ansiCodes.ReplaceAllString(source.Content, "")
	return jsFilePass.MatchString(report) && jsTestsPass.MatchString(report) && jsTestRow.MatchString(report)
}

func namedGoPass(report, name string) bool {
	if name == "" || !passingGoTest(report) {
		return false
	}
	started, passed := false, false
	for line := range strings.SplitSeq(report, "\n") {
		if line == "=== RUN   "+name {
			started = true
		}
		if match := goPass.FindStringSubmatch(line); started && match != nil && match[1] == name {
			passed = true
		}
		if strings.HasPrefix(line, "ok  \t") {
			if passed && !strings.Contains(line, "[no tests to run]") {
				return true
			}
			passed, started = false, false
		}
	}
	return false
}

// A failed command may be a timeout, missing dependencies or compilation
// failure. Only match a real failing test to the same test on the new tree.
func reproduced(before, after domconv.Source) bool {
	if before.Truncated || after.Truncated || before.TimedOut || after.TimedOut || before.ExitCode == 0 || after.ExitCode != 0 ||
		before.Title != after.Title || before.Path != after.Path {
		return false
	}
	switch {
	case strings.HasPrefix(before.Title, "go test "):
		for _, match := range goFail.FindAllStringSubmatch(before.Content, -1) {
			if strings.Contains(before.Content, "=== RUN   "+match[1]+"\n") && namedGoPass(after.Content, match[1]) {
				return true
			}
		}
	case jsTestCommand.MatchString(before.Title) && strings.Contains(before.Title, " -- "):
		return jsSingleFailed.MatchString(ansiCodes.ReplaceAllString(before.Content, "")) &&
			jsSinglePassed.MatchString(ansiCodes.ReplaceAllString(after.Content, "")) && positiveJSReport(after)
	}
	return false
}

func changeTestProof(tx *store.Tx, run domexec.Run, pr *domtask.TaskPRState, facts prReviewFacts) (bool, error) {
	if !facts.Approved || facts.Rejected || !facts.IndependentTestsPassed {
		return false, nil
	}
	a := pr.Assessment
	if a.Category == domtask.ScopeDocumentation {
		return true, nil
	}
	tests, err := tx.PRTestFacts(run)
	if err != nil {
		return false, err
	}
	type inv struct{ target, command string }
	failed := map[inv]string{}
	base := prCandidateVersion{run.ExecutionRef, a.BaseTreeOID, pr.BaseSHA}
	head := prCandidateVersion{run.ExecutionRef, pr.Verification.TreeOID, pr.BaseSHA}
	for _, test := range tests {
		o := test.Outcome
		if o.Link != "exact" || o.SubjectDigest == "" || o.Evidence == nil || o.Evidence.ID == "" {
			continue
		}
		key := inv{test.Target, test.Command}
		if o.State == "failed" && slices.Equal(base.refs(), o.SubjectRefs) {
			failed[key] = o.Evidence.ID
		}
		if !facts.independentAttempts[o.AttemptID] || o.State != "passed" || !slices.Equal(head.refs(), o.SubjectRefs) {
			continue
		}
		src, err := tx.Source(o.Evidence.ID)
		if err != nil {
			return false, err
		}
		if src.Truncated || src.SHA256 != o.SubjectDigest || src.ExitCode != 0 || src.TimedOut || !positiveTestReport(src) {
			continue
		}
		if a.Category == domtask.ScopeRegressionTest {
			if strings.HasPrefix(src.Title, "go test ") && namedGoPass(src.Content, a.AddedTest) {
				return true, nil
			}
			continue
		}
		if id := failed[key]; id != "" {
			prior, err := tx.Source(id)
			if err != nil {
				return false, err
			}
			if reproduced(prior, src) {
				return true, nil
			}
		}
	}
	return false, nil
}
