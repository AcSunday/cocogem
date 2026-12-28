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
	jsFilePass     = regexp.MustCompile(`(?m)^\s*Test Files\s+([1-9][0-9]*) passed \(([1-9][0-9]*)\)\s*$`)
	jsTestsPass    = regexp.MustCompile(`(?m)^\s*Tests\s+([1-9][0-9]*) passed \(([1-9][0-9]*)\)\s*$`)
	jsHeader       = regexp.MustCompile(`(?m)^\s*RUN\s+v[0-9]+\.[0-9]+\.[0-9]+\s+\S`)
	jsDuration     = regexp.MustCompile(`(?m)^\s*Duration\s+[0-9.]+m?s\s+\(`)
	jsFailedFile   = regexp.MustCompile(`(?m)^\s*Test Files\s+1 failed \(1\)\s*$`)
	jsFailure      = regexp.MustCompile(`(?m)^\s*FAIL\s+(\S+) > [^\r\n]+\r?\nAssertionError:`)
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
	allPassed := func(line *regexp.Regexp) bool {
		matches := line.FindAllStringSubmatch(report, 2)
		return len(matches) == 1 && matches[0][1] == matches[0][2]
	}
	// Vitest's compact reporter omits successful rows. A run banner, both
	// positive counts and a complete duration line are still emitted.
	return allPassed(jsFilePass) && allPassed(jsTestsPass) && (jsTestRow.MatchString(report) ||
		jsHeader.MatchString(report) && jsDuration.MatchString(report))
}

// A parent can "pass" when all subtests were skipped. Match one leaf and
// its package. Duplicate names across packages are not interchangeable.
func goCasePackage(report, name string, passed bool) string {
	if name == "" || strings.Count("\n"+report, "\n=== RUN   "+name+"\n") != 1 || strings.Contains(report, "=== RUN   "+name+"/") {
		return ""
	}
	started, matched := false, false
	for line := range strings.SplitSeq(report, "\n") {
		switch {
		case line == "=== RUN   "+name:
			started = true
		case strings.HasPrefix(line, "ok  \t") || strings.HasPrefix(line, "FAIL\t"):
			if started && matched && passed == strings.HasPrefix(line, "ok  \t") && !strings.Contains(line, "[no tests to run]") {
				fields := strings.Split(line, "\t")
				if len(fields) >= 3 {
					return fields[1]
				}
			}
			started, matched = false, false
		case started:
			pattern := goPass
			if !passed {
				pattern = goFail
			}
			if match := pattern.FindStringSubmatch(line); match != nil && match[1] == name {
				matched = true
			}
		}
	}
	return ""
}

func namedGoPass(report, name string) bool { return goCasePackage(report, name, true) != "" }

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
			if pkg := goCasePackage(before.Content, match[1], false); pkg != "" && pkg == goCasePackage(after.Content, match[1], true) {
				return true
			}
		}
	case jsTestCommand.MatchString(before.Title) && strings.Contains(before.Title, " -- "):
		_, filter, _ := strings.Cut(before.Title, " -- ")
		output := ansiCodes.ReplaceAllString(before.Content, "")
		failure := jsFailure.FindStringSubmatch(output)
		return failure != nil && failure[1] == strings.TrimPrefix(filter, "./") && jsFailedFile.MatchString(output) && jsSingleFailed.MatchString(output) &&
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
	failed := map[inv]domexec.Outcome{}
	base := prCandidateVersion{run.ExecutionRef, a.BaseTreeOID, pr.BaseSHA}
	head := prCandidateVersion{run.ExecutionRef, pr.Verification.TreeOID, pr.BaseSHA}
	for _, test := range tests {
		o := test.Outcome
		if o.Link != "exact" || o.SubjectDigest == "" || o.Evidence == nil || o.Evidence.ID == "" {
			continue
		}
		key := inv{test.Target, test.Command}
		if o.State == "failed" && slices.Equal(base.refs(), o.SubjectRefs) {
			failed[key] = o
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
		if failure, ok := failed[key]; ok {
			prior, err := tx.Source(failure.Evidence.ID)
			if err != nil {
				return false, err
			}
			if prior.SHA256 == failure.SubjectDigest && prior.ContentDigest == failure.Evidence.Digest && reproduced(prior, src) {
				return true, nil
			}
		}
	}
	return false, nil
}
