package codehost

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
)

const (
	headSHA  = "1234567890abcdef1234567890abcdef12345678"
	baseSHA  = "fedcba0987654321fedcba0987654321fedcba09"
	otherSHA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	ghGreen  = `{"data":{"repository":{"pullRequest":{
		"number":42,"url":"https://github.corp.example/org/repo/pull/42","state":"OPEN",
		"isDraft":false,"isCrossRepository":false,"headRefName":"task/qa","baseRefName":"main",
		"headRefOid":"` + headSHA + `","baseRefOid":"` + baseSHA + `",
		"mergeable":"MERGEABLE","mergeStateStatus":"CLEAN","reviewDecision":null,
		"baseRef":{"target":{"oid":"` + baseSHA + `"},"branchProtectionRule":{
			"requiresStatusChecks":true,"requiresStrictStatusChecks":true,"isAdminEnforced":true,
			"bypassPullRequestAllowances":{"totalCount":0},"requiresApprovingReviews":false,
			"requiredStatusCheckContexts":["unit","build"]
		}},
		"commits":{"nodes":[{"commit":{"oid":"` + headSHA + `","statusCheckRollup":{
			"state":"SUCCESS","contexts":{"totalCount":2,"pageInfo":{"hasNextPage":false},"nodes":[
				{"__typename":"CheckRun","name":"unit","status":"COMPLETED","conclusion":"SUCCESS","isRequired":true},
				{"__typename":"StatusContext","context":"build","state":"SUCCESS","isRequired":true}
			]}
		}}}]}
	}}}}`
)

func githubMergeRequest() MergeRequest {
	return MergeRequest{
		RepoURL:    "git@github.corp.example:org/repo.git",
		HeadBranch: "task/qa", BaseBranch: "main", Number: 42, URL: "https://github.corp.example/org/repo/pull/42",
		Strategy:  domws.PRMergeStrategySquash,
		Automatic: true, ExpectedHeadSHA: headSHA, ExpectedBaseSHA: baseSHA,
	}
}

func stubMergeCLI(t *testing.T, before, after string, fail bool) (string, func() string) {
	t.Helper()
	dir := t.TempDir()
	for filename, content := range map[string]string{"before": before, "after": after, "calls": ""} {
		if err := os.WriteFile(filepath.Join(dir, filename), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	exit := "0"
	if fail {
		exit = "1"
	}
	bin := writeStubScript(t, "host", `
cd "`+dir+`"
echo "$*" >> calls
case "$*" in
  *"--method PUT "*)
    cp after before
    echo 'Pull request was already merged'
    exit `+exit+`
    ;;
  *"/repository/branches/"*)
    echo '{"commit":{"id":"`+baseSHA+`"}}'
    ;;
  "api graphql "*|"api --hostname "*) cat before ;;
  *) exit 2 ;;
esac
`)
	return bin, func() string {
		content, err := os.ReadFile(filepath.Join(dir, "calls"))
		if err != nil {
			t.Fatal(err)
		}
		return string(content)
	}
}

func TestGitHubMergeRequiresExactHeadAndEnforcedChecks(t *testing.T) {
	for _, tc := range []struct {
		name, from, to string
		reason         MergeReason
	}{
		{"pending", `"state":"SUCCESS"`, `"state":"PENDING"`, MergeCIPending},
		{"failure", `"state":"SUCCESS"`, `"state":"FAILURE"`, MergeCIFailed},
		{"failed required legacy status", `"context":"build","state":"SUCCESS"`, `"context":"build","state":"ERROR"`, MergeCIFailed},
		{"skipped required check", `"conclusion":"SUCCESS"`, `"conclusion":"SKIPPED"`, MergeCIFailed},
		{"pending required check", `"status":"COMPLETED"`, `"status":"IN_PROGRESS"`, MergeCIPending},
		{"no required tests", `["unit","build"]`, `[]`, MergePolicyUnavailable},
		{"missing required test", `["unit","build"]`, `["unit","build","lint"]`, MergePolicyUnavailable},
		{"missing rollup", `"statusCheckRollup"`, `"missing"`, MergePolicyUnavailable},
		{"optional test", `"isRequired":true`, `"isRequired":false`, MergePolicyUnavailable},
		{"truncated", `"hasNextPage":false`, `"hasNextPage":true`, MergePolicyUnavailable},
		{"incomplete", `"totalCount":2`, `"totalCount":3`, MergePolicyUnavailable},
		{"stale results", `"oid":"` + headSHA, `"oid":"` + otherSHA, MergePolicyUnavailable},
		{"no status enforcement", `"requiresStatusChecks":true`, `"requiresStatusChecks":false`, MergePolicyUnavailable},
		{"base not enforced", `"requiresStrictStatusChecks":true`, `"requiresStrictStatusChecks":false`, MergePolicyUnavailable},
		{"admin bypass", `"isAdminEnforced":true`, `"isAdminEnforced":false`, MergePolicyUnavailable},
		{"allowed bypass", `"totalCount":0`, `"totalCount":1`, MergePolicyUnavailable},
		{"needs reviewer", `"reviewDecision":null`, `"reviewDecision":"REVIEW_REQUIRED"`, MergeReviewRequired},
		{"review veto", `"reviewDecision":null`, `"reviewDecision":"CHANGES_REQUESTED"`, MergeChangesRequested},
		{"approval required", `"requiresApprovingReviews":false`, `"requiresApprovingReviews":true`, MergeReviewRequired},
		{"blocked", `"mergeStateStatus":"CLEAN"`, `"mergeStateStatus":"BLOCKED"`, MergePolicyUnavailable},
		{"unmergeable", `"mergeable":"MERGEABLE"`, `"mergeable":"UNKNOWN"`, MergePolicyUnavailable},
		{"draft", `"isDraft":false`, `"isDraft":true`, MergePolicyUnavailable},
		{"closed", `"state":"OPEN"`, `"state":"CLOSED"`, MergePolicyUnavailable},
		{"fork", `"isCrossRepository":false`, `"isCrossRepository":true`, ""},
		{"head advanced", headSHA, otherSHA, ""},
		{"base advanced", baseSHA, otherSHA, ""},
		{"target changed", `"baseRefName":"main"`, `"baseRefName":"other"`, ""},
		{"head changed", `"task/qa"`, `"task/other"`, ""},
		{"wrong repository", "org/repo", "other/repo", ""},
		{"wrong PR", `"number":42`, `"number":43`, ""},
		{"unavailable policy", `"data":`, `"errors":[{"message":"denied"}],"data":`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := strings.Replace(ghGreen, tc.from, tc.to, 1)
			if before == ghGreen {
				t.Fatal("missing fixture variation")
			}
			bin, log := stubMergeCLI(t, before, ghGreen, false)
			provider := &GitHubProvider{Binary: bin}
			req := githubMergeRequest()
			state, err := Inspect(t.Context(), provider, req)
			if state.AutoMergeReady || state.Reason != tc.reason || (err != nil) != (tc.reason == "") {
				t.Fatalf("inspection %+v (%v), want refusal with reason %q", state, err, tc.reason)
			}
			if _, err := provider.Merge(t.Context(), req); err == nil || strings.Contains(log(), "--method PUT") {
				t.Fatalf("merge allowed despite %s: %v\n%s", tc.name, err, log())
			}
		})
	}
}

func TestGitHubMergePinsHeadAndConfirmsRemoteState(t *testing.T) {
	merged := strings.ReplaceAll(strings.Replace(ghGreen, `"state":"OPEN"`, `"state":"MERGED"`, 1), baseSHA, otherSHA)
	for _, tc := range []struct {
		name, after   string
		fail, success bool
	}{
		{"confirmed", merged, false, true},
		{"lost response", merged, true, true},
		{"text alone", ghGreen, true, false},
		{"accepted but not merged", ghGreen, false, false},
		{"other head merged", strings.ReplaceAll(merged, headSHA, otherSHA), false, false},
		{"confirmation unavailable", "{}", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin, log := stubMergeCLI(t, ghGreen, tc.after, tc.fail)
			req := githubMergeRequest()
			provider := &GitHubProvider{Binary: bin}
			before, err := Inspect(t.Context(), provider, req)
			if err != nil || !before.AutoMergeReady || before.HeadSHA != headSHA || before.BaseSHA != baseSHA {
				t.Fatalf("inspection %+v, %v", before, err)
			}
			result, err := MergeExact(t.Context(), provider, req)
			if (err == nil) != tc.success || (result.State == domtask.PRStatusMerged) != tc.success {
				t.Fatalf("unexpected merge result %+v, %v", result, err)
			}
			if tc.success {
				if _, err := provider.Merge(t.Context(), req); err != nil {
					t.Fatalf("idempotent merge: %v", err)
				}
			}
			calls := log()
			for _, want := range []string{"--hostname github.corp.example", "isRequired(pullRequestNumber: $number)", "requiresStrictStatusChecks", "-f owner=org -f repo=repo -F number=42", "--method PUT repos/org/repo/pulls/42/merge -f sha=" + headSHA + " -f merge_method=squash"} {
				if !strings.Contains(calls, want) {
					t.Fatalf("missing %q in %s", want, calls)
				}
			}
			if strings.Count(calls, "--method PUT") != 1 || strings.Contains(calls, "--admin") || strings.Contains(calls, "--auto") || strings.Contains(calls, "pr merge") {
				t.Fatalf("unsafe invocation: %s", calls)
			}
		})
	}
}

func TestManualMergeStillRequiresExactHead(t *testing.T) {
	for _, req := range []MergeRequest{
		{ExpectedHeadSHA: headSHA, RepoURL: "https://github.corp.example/org/repo.git", Automatic: true},
		{ExpectedHeadSHA: "", RepoURL: "https://github.corp.example/org/repo.git"},
		{ExpectedHeadSHA: headSHA[:7], RepoURL: "https://github.corp.example/org/repo.git"},
		{ExpectedHeadSHA: otherSHA, RepoURL: "https://github.corp.example/org/repo.git"},
		{ExpectedHeadSHA: headSHA, RepoURL: "git@github.corp.example:org/../repo.git"},
		{ExpectedHeadSHA: headSHA, RepoURL: "https://github.corp.example/other/repo.git"},
		{ExpectedHeadSHA: headSHA, RepoURL: "https://github.corp.example/org/repo.git", URL: "https://github.corp.example/another/repo/pull/42"},
	} {
		req.Number, req.HeadBranch, req.BaseBranch = 42, "task/qa", "main"
		bin, log := stubMergeCLI(t, ghGreen, ghGreen, false)
		if _, err := (&GitHubProvider{Binary: bin}).Merge(t.Context(), req); err == nil || strings.Contains(log(), "--method PUT") {
			t.Fatalf("unsafe request %+v, %v: %s", req, err, log())
		}
	}
}

func TestGitLabManualMergeRequiresExpectedSHA(t *testing.T) {
	before := `{"iid":19,"state":"opened","web_url":"https://gitlab.example/org/group/repo/-/merge_requests/19","sha":"` + headSHA + `","source_project_id":7,"target_project_id":7,"source_branch":"task/qa","target_branch":"main","detailed_merge_status":"mergeable"}`
	bin, log := stubMergeCLI(t, before, strings.Replace(before, "opened", "merged", 1), false)
	provider := &GitLabProvider{Binary: bin}
	req := githubMergeRequest()
	req.Number, req.URL, req.RepoURL = 19, "", "ssh://git@gitlab.example/org/group/repo.git"
	if _, err := provider.Merge(t.Context(), req); err == nil || log() != "" {
		t.Fatal("GitLab automatic merge was attempted")
	}
	req.Automatic = false
	req.ExpectedHeadSHA = otherSHA
	if _, err := provider.Merge(t.Context(), req); err == nil {
		t.Fatal("accepted wrong head")
	}
	req.ExpectedHeadSHA = headSHA
	result, err := provider.Merge(t.Context(), req)
	if err != nil || result.State != domtask.PRStatusMerged || strings.Count(log(), "--method PUT") != 1 ||
		!strings.Contains(log(), "--method PUT projects/org%2Fgroup%2Frepo/merge_requests/19/merge -f sha="+headSHA+" -F squash=true") {
		t.Fatalf("merge result %+v, %v: %s", result, err, log())
	}
}

func TestDraftAcceptanceInspectsExactChecksWithoutMerge(t *testing.T) {
	for _, variant := range []struct {
		change string
		reason MergeReason
	}{{"SUCCESS", ""}, {"FAILURE", MergeCIFailed}, {"PENDING", MergeCIPending}, {"", MergePolicyUnavailable}} {
		pr := strings.Replace(ghGreen, `"isDraft":false`, `"isDraft":true`, 1)
		pr = strings.Replace(pr, "SUCCESS", variant.change, 1)
		bin, log := stubMergeCLI(t, pr, ghGreen, false)
		req := githubMergeRequest()
		req.Automatic, req.CheckAcceptance = false, true
		got, err := Inspect(t.Context(), &GitHubProvider{Binary: bin}, req)
		if err != nil || got.Reason != variant.reason || got.AutoMergeReady || !strings.Contains(log(), "statusCheckRollup") || strings.Contains(log(), "--method PUT") {
			t.Fatalf("draft acceptance: %+v %v", got, err)
		}
	}
}
