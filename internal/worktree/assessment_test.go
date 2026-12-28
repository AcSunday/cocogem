package worktree

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AcSunday/cocogem/internal/domain/task"
)

const testFile = "package app\n\nimport \"testing\"\n\nfunc TestOld(t *testing.T) { t.Log(\"old\") }\n"
const extraTest = "\nfunc TestLabel(t *testing.T) {\n\tif got := formatLabel(\"Hello\"); got != \"Hello!\" {\n\t\tt.Errorf(\"got %s\", got)\n\t}\n}\n"
const displayFile = "package app\n\nfunc formatLabel(title string) string {\n\treturn title + \"!\"\n}\n"

func TestNarrowDiffClassification(t *testing.T) {
	css := ".title {\n  white-space: nowrap;\n}\n"
	sub := func(body, old, value string) string { return strings.ReplaceAll(body, old, value) }
	for _, tc := range []struct{ name, old, next, want string }{
		{"README.md", "Start your journy.\n", "Start your journey.\n", task.ScopeDocumentation},
		{"docs/tips.md", "返回任清单", "返回任务清单", task.ScopeDocumentation},
		{"docs/tips.md", "Read the intrdouction.", "Read the introduction.", task.ScopeDocumentation},
		{"README.md", "Returns are available within 30 days.", "Returns are available within 7 days.", ""},
		{"README.md", "The timer runs for 2s.", "The timer runs for 3s.", ""},
		{"docs/terms.md", "Returns are available.", "Returns are unavailable.", ""},
		{"docs/tips.md", "允许访问", "不允许访问", ""},
		{"README.md", "Fresh water", "New content", ""},
		{"docs/terms.md", "The key is not valid", "The key is now valid", ""},
		{"README.md", "Read each page", "Read each page and follow the instructions", ""},
		{"docs/security.md", "Long", "Short", ""},
		{"docs/foo.md", "Plain text", "Run [me](https://foo.org)", ""},
		{"docs/foo.md", "Plain text", "<script>", ""},
		{"docs/foo.md", "Plain text", "Change the refund cutoff", ""},
		{"docs/foo.md", "Old", "```", ""},
		{"docs/foo.md", "---\ntitle: Old\n---", "---\ntitle: New\n---", ""},
		{"docs/foo.md", "```\nOld\n```", "```\nNew\n```", ""},
		{"docs/foo.md", "Old", strings.Repeat("X", 1500), ""},
		{"docs/foo.md", "old\n", "", ""},
		{"ui/chip.module.css", css, sub(css, "nowrap", "normal"), task.ScopePresentation},
		{"web/src/item.module.css", css, sub(css, "}", "  overflow-wrap: anywhere;\n}"), task.ScopePresentation},
		{"web/src/button.css", css, sub(css, "nowrap", "normal"), ""},
		{"ui/billing.module.css", css, sub(css, "nowrap", "normal"), ""},
		{"ui/chip.module.css", css, sub(css, "nowrap", "hidden"), ""},
		{"ui/chip.module.css", css, sub(css, "}", "  opacity: 0;\n}"), ""},
		{"ui/chip.module.css", sub(css, "title", "confirm"), sub(sub(css, "title", "confirm"), "nowrap", "normal"), ""},
		{"ui/list.go", displayFile, sub(displayFile, "!", "."), task.ScopeLocalFix},
		{"ui/list.go", displayFile, sub(displayFile, "title + ", ""), ""},
		{"ui/list.go", displayFile, sub(displayFile, "!", " not available"), ""},
		{"ui/list.go", displayFile, sub(displayFile, "!", " 90%"), ""},
		{"ui/list.go", displayFile, sub(displayFile, "!", "<i>"), ""},
		{"ui/list.go", displayFile, sub(displayFile, "!", "\\u200e"), ""},
		{"ui/list.go", displayFile, sub(displayFile, "!", "\\x3cimg"), ""},
		{"ui/list.go", displayFile, sub(displayFile, "!", "fee"), ""},
		{"ui/list.go", displayFile, sub(displayFile, "title +", "title + title +"), ""},
		{"ui/list.go", "package ui\nfunc displayRow(n int) bool {return n>0}", "package ui\nfunc displayRow(n int) bool {return n<0}", ""},
		{"ui/list.go", "package ui\nfunc formatRow(n int) int {return n+1}", "package ui\nfunc formatRow(n int) int {return n-1}", ""},
		{"ui/list.go", "package ui\nfunc labelEntry(a,b string) string {return a + b}", "package ui\nfunc labelEntry(a,b string) string {return b + a}", ""},
		{"internal/ui/list.go", displayFile, sub(displayFile, "title +", "prefix +"), ""},
		{"ui/list.go", displayFile, sub(displayFile, "title +", "save() +"), ""},
		{"ui/list.go", displayFile, sub(displayFile, "formatLabel", "FormatLabel"), ""},
		{"ui/list.go", displayFile, sub(displayFile, "!", "amount refund"), ""},
		{"service/list.go", displayFile, sub(displayFile, "!", "."), ""},
		{"internal/payment.go", "return price", "return 0", ""},
		{".github/workflows/test.yml", "old", "new", ""},
		{"app_test.go", testFile, sub(testFile, "Log", "Skip"), ""},
	} {
		if got := classifiedEdit(tc.name, tc.old, tc.next); got != tc.want {
			t.Errorf("%s %q: got %q want %q", tc.name, tc.next, got, tc.want)
		}
	}
}

func TestAppendedTestCannotRunUnrelatedEffects(t *testing.T) {
	if got := safeExtraTest(testFile, testFile+extraTest, displayFile); got != "TestLabel" {
		t.Fatalf("valid test = %q", got)
	}
	for _, tc := range [][2]string{
		{"TestLabel", "TestMain"},
		{"got := ", "t.Skip(); got := "},
		{"formatLabel", "apply"},
		{"formatLabel", "os.Remove"},
		{"t.Errorf", "t.Skipf"},
		{"got !=", "other !="},
		{"\"Hello\"", "write()"},
		{"\"Hello!\"", "getEnv()"},
		{"\", got)", "\", write())"},
		{"func TestLabel", "func init(){}\nfunc TestLabel"},
		{"func TestLabel", "//go:build linux\nfunc TestLabel"},
	} {
		if got := safeExtraTest(testFile, testFile+strings.ReplaceAll(extraTest, tc[0], tc[1]), displayFile); got != "" {
			t.Errorf("unsafe change %+v allowed as %s", tc, got)
		}
	}
	if safeExtraTest(testFile, testFile+extraTest, strings.ReplaceAll(displayFile, "title +", "global +")) != "" {
		t.Fatal("unknown global read")
	}
}

func TestAssessFrozenGitChange(t *testing.T) {
	root := t.TempDir()
	runGitCmd(t, root, "init", "--initial-branch=main")
	write := func(name, body string) {
		file := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		runGitCmd(t, root, "add", name)
	}
	commit := func() string {
		runGitCmd(t, root, "commit", "-m", "docs(app): update text")
		return runGitCmd(t, root, "rev-parse", "HEAD")
	}
	m := &Manager{}
	ctx := context.Background()
	judge := func(a, b string) task.ChangeAssessment { return m.AssessChange(ctx, root, a, b) }
	write("README.md", "Hello wrld\n")
	write("display.go", displayFile)
	write("display_test.go", testFile)
	write(".github/workflows/checks.yml", "old")
	base := commit()
	write("README.md", "Hello world\n")
	head := commit()
	first := judge(base, head)
	if first.Category != task.ScopeDocumentation || len(first.WorkflowDigest) != 64 || first.BaseTreeOID != runGitCmd(t, root, "rev-parse", base+"^{tree}") {
		t.Fatalf("first %+v", first)
	}
	write(".github/workflows/checks.yml", "deployment enabled")
	workflow := commit()
	if judge(head, workflow).Category != "" {
		t.Fatal("CI diff permitted")
	}
	write("display_test.go", testFile+extraTest)
	test := commit()
	second := judge(workflow, test)
	if second.Category != task.ScopeRegressionTest || second.AddedTest != "TestLabel" || second.WorkflowDigest == first.WorkflowDigest {
		t.Fatalf("second %+v", second)
	}
	if judge(base, test).Category != "" {
		t.Fatal("multiple commits accepted")
	}
	write("README.md", "New phrase\n")
	write("display.go", strings.ReplaceAll(displayFile, "!", "."))
	multi := commit()
	if judge(test, multi).Category != "" {
		t.Fatal("multi-file change accepted")
	}
	runGitCmd(t, root, "update-index", "--chmod=+x", "README.md")
	mode := commit()
	if judge(multi, mode).Category != "" {
		t.Fatal("mode change accepted")
	}
	if judge("HEAD", mode).Category != "" {
		t.Fatal("unfrozen reference permitted")
	}
}
