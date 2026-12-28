package codehost

import (
	"context"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseRepoHostAndDetectKind(t *testing.T) {
	cases := []struct {
		url        string
		configured string
		wantHost   string
		wantKind   Kind
	}{
		{"https://github.com/org/repo.git", "auto", "github.com", KindGitHub},
		{"git@github.com:org/repo.git", "", "github.com", KindGitHub},
		{"https://github.corp.example/team/app", "auto", "github.corp.example", KindGitHub},
		{"git@gitlab.com:group/sub/repo.git", "auto", "gitlab.com", KindGitLab},
		{"https://gitlab.internal.net/team/repo.git", "", "gitlab.internal.net", KindGitLab},
		{"https://gitee.com/team/repo.git", "auto", "gitee.com", KindGitOnly},
		{"https://gitea.example.org/org/repo.git", "", "gitea.example.org", KindGitOnly},
		{"https://gitea.example.org/org/repo.git", "custom", "gitea.example.org", KindCustom},
		{"https://github.com/org/repo.git", "git_only", "github.com", KindGitOnly},
		{"https://code.internal/org/repo.git", "gitlab", "code.internal", KindGitLab},
	}
	for _, tc := range cases {
		if got := ParseRepoHost(tc.url); got != tc.wantHost {
			t.Errorf("ParseRepoHost(%q) = %q, want %q", tc.url, got, tc.wantHost)
		}
		if got := DetectKind(tc.url, tc.configured); got != tc.wantKind {
			t.Errorf("DetectKind(%q, %q) = %q, want %q", tc.url, tc.configured, got, tc.wantKind)
		}
	}
}

func TestParseRemoteCreateURLAndPRNumber(t *testing.T) {
	cases := []struct {
		name    string
		output  string
		wantURL string
		wantNum int
	}{
		{
			name: "github push stderr",
			output: `remote:
remote: Create a pull request for 'cocogem/task-abc12345' on GitHub by visiting:
remote:      https://github.com/org/repo/pull/new/cocogem/task-abc12345
remote:
To github.com:org/repo.git`,
			wantURL: "https://github.com/org/repo/pull/new/cocogem/task-abc12345",
			wantNum: 0,
		},
		{
			name: "gitlab push options MR created",
			output: `remote:
remote: View merge request for cocogem/task-abc12345:
remote:   https://gitlab.com/group/project/-/merge_requests/17
remote:`,
			wantURL: "https://gitlab.com/group/project/-/merge_requests/17",
			wantNum: 17,
		},
		{
			name: "gitee stderr",
			output: `remote: Powered by GITEE.COM
remote: Create a pull request for 'cocogem/task-1' on Gitee by visiting:
remote:   https://gitee.com/team/repo/pull/new/org:cocogem/task-1...org:main`,
			wantURL: "https://gitee.com/team/repo/pull/new/org:cocogem/task-1...org:main",
			wantNum: 0,
		},
		{
			name: "gitea stderr",
			output: `remote: Create a new pull request for 'cocogem/task-2':
remote:   https://git.corp.local/org/repo/compare/main...cocogem/task-2`,
			wantURL: "https://git.corp.local/org/repo/compare/main...cocogem/task-2",
			wantNum: 0,
		},
		{
			name:    "github pull URL",
			output:  "https://github.com/org/repo/pull/42\n",
			wantURL: "https://github.com/org/repo/pull/42",
			wantNum: 42,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotURL := ParseRemoteCreateURL(tc.output)
			if gotURL != tc.wantURL {
				t.Fatalf("ParseRemoteCreateURL = %q, want %q", gotURL, tc.wantURL)
			}
			if gotNum := ParsePRNumberFromURL(gotURL); gotNum != tc.wantNum {
				t.Fatalf("ParsePRNumberFromURL(%q) = %d, want %d", gotURL, gotNum, tc.wantNum)
			}
		})
	}
}

func writeStubScript(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\nset -eu\n"+content), 0o755); err != nil {
		t.Fatalf("write stub script %s: %v", name, err)
	}
	return path
}

func TestGitHubProviderWithStubCLI(t *testing.T) {
	logFile := filepath.Join(t.TempDir(), "gh.log")
	stateFile := filepath.Join(t.TempDir(), "state")
	stub := writeStubScript(t, "gh", `
echo "$*" >> "`+logFile+`"
cmd="${1:-}"
sub="${2:-}"
case "$cmd $sub" in
  "auth status")
    echo "Logged in to github.corp.example"
    exit 0
    ;;
  "pr list")
    if [ -f "`+stateFile+`" ]; then
      echo '[{"number":42,"url":"https://github.corp.example/org/repo/pull/42","state":"OPEN","isDraft":true,"title":"feat: init","baseRefName":"main","headRefName":"cocogem/task-abc12345","isCrossRepository":false}]'
    else
      echo '[]'
    fi
    exit 0
    ;;
  "pr create")
    touch "`+stateFile+`"
    echo "https://github.corp.example/org/repo/pull/42"
    exit 0
    ;;
  "pr edit"|"pr ready"|"pr comment")
    echo "ok"
    exit 0
    ;;
  *)
    echo "unexpected gh args: $*" >&2
    exit 2
    ;;
esac
`)
	p := &GitHubProvider{Binary: stub}
	ctx := context.Background()

	auth, err := p.CheckAuth(ctx, t.TempDir(), "https://github.corp.example/org/repo.git")
	if err != nil || !auth.Authenticated {
		t.Fatalf("CheckAuth failed: %+v, err=%v", auth, err)
	}

	// First Create: no open PR -> invokes `gh pr create --draft`.
	cr, err := p.Create(ctx, CreateRequest{
		WorkDir:    t.TempDir(),
		RepoURL:    "https://github.corp.example/org/repo.git",
		BaseBranch: "main",
		HeadBranch: "cocogem/task-abc12345",
		Title:      "feat: add PR workflow",
		Body:       "summary body",
		Draft:      true,
	})
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if cr.Number != 42 || cr.URL != "https://github.corp.example/org/repo/pull/42" || cr.State != domtask.PRStatusDraft {
		t.Fatalf("unexpected Create result: %+v", cr)
	}

	// Second Create on same branch: FindOpen finds #42 -> idempotently updates instead of duplicating.
	cr2, err := p.Create(ctx, CreateRequest{
		WorkDir:    t.TempDir(),
		RepoURL:    "https://github.corp.example/org/repo.git",
		BaseBranch: "main",
		HeadBranch: "cocogem/task-abc12345",
		Title:      "feat: refined PR title",
		Body:       "updated body",
		Draft:      false,
	})
	if err != nil {
		t.Fatalf("idempotent Create failed: %v", err)
	}
	if cr2.Number != 42 || cr2.State != domtask.PRStatusOpen {
		t.Fatalf("unexpected idempotent Create result: %+v", cr2)
	}

	if err := p.Comment(ctx, CommentRequest{
		WorkDir: t.TempDir(), RepoURL: "https://github.corp.example/org/repo.git", Number: 42, Body: "Updated with follow-up commit",
	}); err != nil {
		t.Fatalf("Comment failed: %v", err)
	}

	if _, err := p.Merge(ctx, MergeRequest{Number: 42, URL: cr.URL}); err == nil {
		t.Fatal("unpinned GitHub merge was accepted")
	}

	logBytes, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("read gh log: %v", err)
	}
	logged := string(logBytes)
	if !strings.Contains(logged, "auth status --hostname github.corp.example") {
		t.Errorf("expected GHE --hostname in auth status, got:\n%s", logged)
	}
	if strings.Count(logged, "pr create ") != 1 {
		t.Errorf("expected exactly 1 pr create call (idempotent reuse), got:\n%s", logged)
	}
	for _, line := range strings.Split(logged, "\n") {
		if strings.HasPrefix(line, "pr ") && !strings.Contains(line, "--repo github.corp.example/org/repo") {
			t.Errorf("using the checkout's default repo: %s", line)
		}
	}
	if strings.Contains(logged, "pr merge") {
		t.Errorf("unpinned merge attempted, got:\n%s", logged)
	}
	if !strings.Contains(logged, "pr comment 42 --body Updated with follow-up commit") {
		t.Errorf("expected pr comment call, got:\n%s", logged)
	}
}

func TestGitLabPushOptionsAndProvider(t *testing.T) {
	opts := GitLabPushOptionsForCreate(CreateRequest{
		BaseBranch: "main",
		HeadBranch: "cocogem/task-123",
		Title:      "feat: support gitlab\nextra line",
		Body:       "Line 1\nLine 2\r\nLine 3",
		Draft:      true,
	})
	joined := strings.Join(opts, "\n")
	for _, want := range []string{
		"merge_request.create",
		"merge_request.target=main",
		"merge_request.title=Draft: feat: support gitlab extra line",
		`merge_request.description=Line 1\nLine 2\nLine 3`,
		"merge_request.draft",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("GitLabPushOptionsForCreate missing %q in:\n%s", want, joined)
		}
	}
	for _, opt := range opts {
		if strings.ContainsAny(opt, "\r\n") {
			t.Errorf("push option must never contain raw newline: %q", opt)
		}
	}

	// Without glab installed, Create parses MR URL directly from git push stderr.
	noGLab := &GitLabProvider{Binary: filepath.Join(t.TempDir(), "nonexistent-glab")}
	ctx := context.Background()
	cr, err := noGLab.Create(ctx, CreateRequest{
		BaseBranch: "main",
		HeadBranch: "cocogem/task-123",
		Title:      "feat: support gitlab",
		Draft:      true,
		PushOutput: "remote: View merge request for cocogem/task-123:\nremote:   https://gitlab.com/org/repo/-/merge_requests/19\n",
	})
	if err != nil {
		t.Fatalf("GitLab Create from push output failed: %v", err)
	}
	if cr.Number != 19 || cr.URL != "https://gitlab.com/org/repo/-/merge_requests/19" || cr.State != domtask.PRStatusDraft {
		t.Fatalf("unexpected GitLab Create result: %+v", cr)
	}

	// Merge without glab returns a clear actionable error (never panics).
	if _, err := noGLab.Merge(ctx, MergeRequest{Number: 19, URL: cr.URL, Strategy: domws.PRMergeStrategySquash}); err == nil {
		t.Fatalf("expected error when merging GitLab MR without glab CLI")
	}

	// Installing glab alone never enables an unpinned merge.
	glabLog := filepath.Join(t.TempDir(), "glab.log")
	glabStub := writeStubScript(t, "glab", `
echo "$*" >> "`+glabLog+`"
echo "ok"
`)
	withGLab := &GitLabProvider{Binary: glabStub}
	if _, err := withGLab.Update(ctx, UpdateRequest{WorkDir: t.TempDir(), Number: 19, URL: cr.URL, Title: "updated", Body: "body", Draft: false}); err != nil {
		t.Fatalf("GitLab Update with glab failed: %v", err)
	}
	if err := withGLab.Comment(ctx, CommentRequest{WorkDir: t.TempDir(), Number: 19, Body: "rework pushed"}); err != nil {
		t.Fatalf("GitLab Comment with glab failed: %v", err)
	}
	if _, err := withGLab.Merge(ctx, MergeRequest{WorkDir: t.TempDir(), Number: 19, URL: cr.URL}); err == nil {
		t.Fatal("unpinned GitLab merge was accepted")
	}
	rawLog, _ := os.ReadFile(glabLog)
	if strings.Contains(string(rawLog), "mr merge") {
		t.Errorf("unpinned merge attempted, got:\n%s", rawLog)
	}
}

func TestGenericGitAndCustomHookProviders(t *testing.T) {
	ctx := context.Background()
	generic := &GenericGitProvider{}
	cr, err := generic.Create(ctx, CreateRequest{
		HeadBranch: "cocogem/task-999",
		Title:      "fix: something",
		PushOutput: "remote: Create PR: https://gitee.com/org/repo/pull/new/cocogem/task-999\n",
	})
	if err != nil {
		t.Fatalf("GenericGit Create failed: %v", err)
	}
	if cr.State != domtask.PRStatusPushed || cr.CreateURL != "https://gitee.com/org/repo/pull/new/cocogem/task-999" {
		t.Fatalf("unexpected GenericGit Create result: %+v", cr)
	}
	if _, err := generic.Merge(ctx, MergeRequest{URL: cr.CreateURL}); err == nil {
		t.Fatalf("expected GenericGit Merge to return clear manual-merge error")
	}

	// Custom external command hook verifying env vars, stdin JSON, and action outputs.
	seenFile := filepath.Join(t.TempDir(), "hook-seen.log")
	hookScript := writeStubScript(t, "pr-hook.sh", `
action="$1"
stdin_json="$(cat)"
printf '%s|%s|%s|%s\n' "$action" "$COCOGEM_PR_ACTION" "$COCOGEM_HEAD_BRANCH" "$stdin_json" >> "`+seenFile+`"
case "$action" in
  create)
    echo '{"number":77,"url":"https://code.internal/org/repo/pulls/77","state":"draft"}'
    ;;
  update)
    echo '{"number":77,"url":"https://code.internal/org/repo/pulls/77","state":"open"}'
    ;;
  comment)
    echo '{}'
    ;;
  merge)
    echo '{"number":77,"url":"https://code.internal/org/repo/pulls/77","state":"merged"}'
    ;;
  *)
    exit 1
    ;;
esac
`)
	custom := &CustomHookProvider{Command: hookScript}
	created, err := custom.Create(ctx, CreateRequest{
		WorkDir:    t.TempDir(),
		RepoURL:    "https://code.internal/org/repo.git",
		BaseBranch: "main",
		HeadBranch: "cocogem/task-custom1",
		Title:      "feat: custom host PR",
		Body:       "custom body",
		Draft:      true,
		TaskID:     "task-custom1",
	})
	if err != nil {
		t.Fatalf("CustomHook Create failed: %v", err)
	}
	if created.Number != 77 || created.URL != "https://code.internal/org/repo/pulls/77" || created.State != domtask.PRStatusDraft {
		t.Fatalf("unexpected CustomHook Create result: %+v", created)
	}
	updated, err := custom.Update(ctx, UpdateRequest{
		WorkDir: t.TempDir(), Number: 77, URL: created.URL, HeadBranch: "cocogem/task-custom1", Title: "updated", Draft: false,
	})
	if err != nil || updated.State != domtask.PRStatusOpen {
		t.Fatalf("CustomHook Update failed: %+v, err=%v", updated, err)
	}
	if err := custom.Comment(ctx, CommentRequest{
		WorkDir: t.TempDir(), Number: 77, HeadBranch: "cocogem/task-custom1", Body: "new commit pushed",
	}); err != nil {
		t.Fatalf("CustomHook Comment failed: %v", err)
	}
	if _, err := custom.Merge(ctx, MergeRequest{
		WorkDir: t.TempDir(), Number: 77, URL: created.URL, HeadBranch: "cocogem/task-custom1", Strategy: domws.PRMergeStrategySquash,
	}); err == nil {
		t.Fatal("unverifiable custom merge was accepted")
	}
	seen, _ := os.ReadFile(seenFile)
	if !strings.Contains(string(seen), `"task_id":"task-custom1"`) || strings.Contains(string(seen), "merge|merge|") {
		t.Errorf("expected hook payloads without an unverifiable merge, got:\n%s", string(seen))
	}
}

func TestGitHubNeverUpdatesUnverifiedPullRequests(t *testing.T) {
	const item = `{"number":42,"url":"https://github.com/org/repo/pull/42","state":"OPEN","isDraft":false,"baseRefName":"main","headRefName":"task","isCrossRepository":false}`
	for name, output := range map[string]string{
		"ambiguous":        "[" + item + "," + item + "]",
		"fork":             "[" + strings.Replace(item, `"isCrossRepository":false`, `"isCrossRepository":true`, 1) + "]",
		"different base":   "[" + strings.Replace(item, `"main"`, `"other"`, 1) + "]",
		"different head":   "[" + strings.Replace(item, `"task"`, `"other"`, 1) + "]",
		"wrong repository": "[" + strings.Replace(item, "org/repo", "other/repo", 1) + "]",
		"invalid response": "unavailable",
	} {
		t.Run(name, func(t *testing.T) {
			log := filepath.Join(t.TempDir(), "calls")
			p := &GitHubProvider{Binary: writeStubScript(t, "gh", `
echo "$*" >> "`+log+`"
echo '`+output+`'
`)}
			if _, err := p.Create(t.Context(), CreateRequest{RepoURL: "https://github.com/org/repo.git", BaseBranch: "main", HeadBranch: "task", Title: "hello"}); err == nil {
				t.Fatal("accepted an unverifiable existing pull request")
			}
			calls, err := os.ReadFile(log)
			if err != nil || strings.Count(string(calls), "pr ") != 1 || !strings.Contains(string(calls), "pr list") {
				t.Fatalf("unexpected write after failed lookup: %s, %v", calls, err)
			}
		})
	}
}
