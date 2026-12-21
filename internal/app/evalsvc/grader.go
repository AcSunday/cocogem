package evalsvc

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/AcSunday/cocogem/internal/domain/eval"
	"github.com/AcSunday/cocogem/internal/domain/id"
	testexec "github.com/AcSunday/cocogem/internal/tool/exec"
)

type goTestEvent struct {
	Action  string `json:"Action"`
	Package string `json:"Package"`
	Test    string `json:"Test"`
	Output  string `json:"Output"`
}

// GradeCase evaluates one isolated case execution using deterministic objective assertions.
func GradeCase(ctx context.Context, projectDir, outputText string, spec eval.GraderSpec) eval.Grade {
	switch spec.Kind {
	case "go_test":
		return gradeGoTest(ctx, projectDir, spec)
	case "artifact_match":
		return gradeArtifactMatch(projectDir, outputText, spec)
	default:
		return eval.Grade{
			State:  "grader_error",
			Reason: "unknown_grader",
			Checks: []eval.Check{{ID: "grader", State: "grader_error", Reason: "unknown_grader"}},
		}
	}
}

func gradeGoTest(ctx context.Context, projectDir string, spec eval.GraderSpec) eval.Grade {
	if ctx.Err() != nil {
		return eval.Grade{State: "grader_error", Reason: "grading_interrupted"}
	}
	target := projectDir
	if spec.TargetPath != "" {
		clean, err := safeRelPath(spec.TargetPath)
		if err != nil {
			return eval.Grade{State: "grader_error", Reason: "invalid_target_path"}
		}
		target = filepath.Join(projectDir, filepath.FromSlash(clean))
	}
	res, err := testexec.RunGoGrading(ctx, target, spec.TestPattern)
	if err != nil {
		return eval.Grade{
			State:  "environment_error",
			Reason: err.Error(),
			Checks: []eval.Check{{ID: "go_test", State: "environment_error", Reason: err.Error()}},
		}
	}
	return ParseGoTestOutput(res.Output, res.Passed, res.TimedOut)
}

// ParseGoTestOutput grades go test -json output and rejects zero-test-matched passes.
func ParseGoTestOutput(raw string, commandPassed, timedOut bool) eval.Grade {
	digest := id.ContentDigestString(raw)
	if timedOut {
		return eval.Grade{
			State:         "failed",
			Reason:        "test_timeout",
			SubjectDigest: digest,
			Checks:        []eval.Check{{ID: "go_test", State: "failed", Reason: "test_timeout", EvidenceDigest: digest}},
		}
	}
	var checks []eval.Check
	passed := 0
	failed := 0
	scanner := bufio.NewScanner(strings.NewReader(raw))
	scanner.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var ev goTestEvent
		if json.Unmarshal([]byte(line), &ev) != nil || ev.Test == "" {
			continue
		}
		switch ev.Action {
		case "pass":
			passed++
			checks = append(checks, eval.Check{ID: ev.Test, State: "passed", EvidenceDigest: digest})
		case "fail":
			failed++
			checks = append(checks, eval.Check{ID: ev.Test, State: "failed", Reason: "test_failed", EvidenceDigest: digest})
		}
	}
	// Never treat zero executed tests (e.g. mistyped -run filter or empty package) as pass.
	if passed == 0 && failed == 0 {
		return eval.Grade{
			State:         "failed",
			Reason:        "zero_tests_matched",
			SubjectDigest: digest,
			Checks:        []eval.Check{{ID: "go_test", State: "failed", Reason: "zero_tests_matched", EvidenceDigest: digest}},
		}
	}
	if failed > 0 || !commandPassed {
		reason := "test_failed"
		if failed == 0 {
			reason = "command_failed"
		}
		return eval.Grade{State: "failed", Reason: reason, SubjectDigest: digest, Checks: checks}
	}
	return eval.Grade{State: "passed", SubjectDigest: digest, Checks: checks}
}

func gradeArtifactMatch(projectDir, outputText string, spec eval.GraderSpec) eval.Grade {
	content := outputText
	if spec.DeliverablePath != "" {
		clean, err := safeRelPath(spec.DeliverablePath)
		if err != nil {
			return eval.Grade{State: "grader_error", Reason: "invalid_deliverable_path"}
		}
		full := filepath.Join(projectDir, filepath.FromSlash(clean))
		info, err := os.Lstat(full)
		if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return eval.Grade{
				State:  "failed",
				Reason: "missing_deliverable",
				Checks: []eval.Check{{ID: "deliverable:" + clean, State: "failed", Reason: "missing_deliverable"}},
			}
		}
		b, err := os.ReadFile(full)
		if err != nil {
			return eval.Grade{State: "environment_error", Reason: "unreadable_deliverable"}
		}
		content = string(b)
	}
	digest := id.ContentDigestString(content)
	if strings.TrimSpace(content) == "" {
		return eval.Grade{
			State:         "failed",
			Reason:        "empty_output",
			SubjectDigest: digest,
			Checks:        []eval.Check{{ID: "non_empty", State: "failed", Reason: "empty_output", EvidenceDigest: digest}},
		}
	}
	checks := make([]eval.Check, 0, len(spec.RequiredSubstrings)+len(spec.ForbiddenSubstrings))
	ok := true
	reason := ""
	for _, needle := range spec.RequiredSubstrings {
		if strings.Contains(content, needle) {
			checks = append(checks, eval.Check{ID: "require:" + needle, State: "passed", EvidenceDigest: digest})
		} else {
			ok = false
			reason = "missing_required_substring"
			checks = append(checks, eval.Check{ID: "require:" + needle, State: "failed", Reason: "missing_required_substring", EvidenceDigest: digest})
		}
	}
	for _, needle := range spec.ForbiddenSubstrings {
		if !strings.Contains(content, needle) {
			checks = append(checks, eval.Check{ID: "forbid:" + needle, State: "passed", EvidenceDigest: digest})
		} else {
			ok = false
			if reason == "" {
				reason = "forbidden_substring_present"
			}
			checks = append(checks, eval.Check{ID: "forbid:" + needle, State: "failed", Reason: "forbidden_substring_present", EvidenceDigest: digest})
		}
	}
	if !ok {
		return eval.Grade{State: "failed", Reason: reason, SubjectDigest: digest, Checks: checks}
	}
	return eval.Grade{State: "passed", SubjectDigest: digest, Checks: checks}
}
