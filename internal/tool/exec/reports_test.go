package exec

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func writeCheckFile(t *testing.T, root, path, body string) {
	t.Helper()
	name := filepath.Join(root, path)
	if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestJointChecksObserveBothProjects(t *testing.T) {
	requireSandboxHost(t)
	root := t.TempDir()
	writeCheckFile(t, root, "orders/test_contract.py", `import os, unittest
class InventoryContract(unittest.TestCase):
    def test_shared_stock(self):
        self.assertTrue(os.path.isfile('../stock/count'))
        with open('../stock/count') as f:
            self.assertEqual(int(f.read()), 5)
`)
	in := RunTestInput{Toolchain: ToolchainAuto, Target: "orders"}
	run := func() TestResult {
		t.Helper()
		result, err := RunIsolatedTest(t.Context(), root, in)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	missing := run()
	if missing.Passed || missing.Verified() || !missing.Receipt.Valid() || missing.Receipt.Failed != 1 || missing.WorkspaceSHA256 == "" {
		t.Fatalf("missing sibling: %+v", missing)
	}
	writeCheckFile(t, root, "stock/count", "5\n")
	ready := run()
	if !ready.Verified() || ready.Receipt.Passed != 1 || ready.Receipt.SuiteDigest != missing.Receipt.SuiteDigest || ready.WorkspaceSHA256 == missing.WorkspaceSHA256 {
		t.Fatalf("ready: %+v", ready)
	}
	writeCheckFile(t, root, "orders/test_contract.py", `import unittest
class InventoryContract(unittest.TestCase):
    @unittest.skip('unavailable')
    def test_shared_stock(self): pass
`)
	if skipped := run(); !skipped.Passed || skipped.Verified() || skipped.Receipt.Valid() {
		t.Fatalf("skipped: %+v", skipped)
	}
}

func TestNativeProjectChecks(t *testing.T) {
	requireSandboxHost(t)
	for _, test := range []struct {
		name, runner string
		files        map[string]string
	}{
		{"pytest", "pytest", map[string]string{"pytest.ini": "[pytest]\n", "test_price.py": "def test_price():\n    assert round(3.1+4.2,1) == 7.3\n"}},
		{"npm", "npm", map[string]string{"package.json": `{"name":"probe","scripts":{"test":"node --test"}}`, "price.test.js": `const test = require('node:test');const assert = require('node:assert');test('price',()=>assert.equal(13+4,17));`}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := exec.LookPath(test.runner); err != nil {
				t.Skip(err)
			}
			root := t.TempDir()
			for path, body := range test.files {
				writeCheckFile(t, root, path, body)
			}
			res, err := RunIsolatedTest(t.Context(), root, RunTestInput{Toolchain: ToolchainAuto})
			if err != nil || !res.Verified() || res.Receipt.Passed != 1 {
				t.Fatalf("%+v %v", res, err)
			}
		})
	}
}

func TestProjectMakeTargetsAndFakeOutput(t *testing.T) {
	requireSandboxHost(t)
	root := t.TempDir()
	writeCheckFile(t, root, "Makefile", "build lint typecheck:\n\t@echo checked $@\ntest:\n\t@echo '1 passed'\n")
	writeCheckFile(t, root, "cases.xml", `<testsuite><testcase name="stale"/></testsuite>`)
	for _, kind := range []string{TestKindTest, TestKindBuild, TestKindLint, TestKindTypecheck} {
		res, err := RunIsolatedTest(t.Context(), root, RunTestInput{Toolchain: ToolchainAuto, Kind: kind})
		if err != nil || !res.Passed || res.Verified() || res.Receipt.Valid() || res.Toolchain != ToolchainMake {
			t.Fatalf("%s: %+v %v", kind, res, err)
		}
		if kind != TestKindTest && !strings.Contains(res.Output, "checked "+kind) {
			t.Fatal(res.Output)
		}
	}
}

func TestJUnitCountsExecutedCasesOnly(t *testing.T) {
	const one = `<testcase name="works"/>`
	for _, data := range []string{
		"", "<testsuite>", "<testsuite/>", "<invalid>" + one + "</invalid>",
		"<testsuite>" + one + one + "</testsuite>",
		"<testsuite>" + one + "</testsuite>garbage",
		`<testsuite tests="3">` + one + "</testsuite>",
		`<testsuite errors="1">` + one + "</testsuite>",
		`<testsuite failures="1">` + one + "</testsuite>",
		`<testsuite><testcase name="not-run"><skipped/></testcase></testsuite>`,
		`<testsuite><testcase name="bad"><error/></testcase></testsuite>`,
		`<testsuite><testcase name="bad" status="unknown"/></testsuite>`,
	} {
		if got := junitReceipt([]byte(data)); got != nil {
			t.Errorf("%q: unexpected %+v", data, got)
		}
	}
	report := func(body string) string {
		return `<testsuites><testsuite tests="2" skipped="1"><testcase name="not-run"><skipped/></testcase>` + body + "</testsuite></testsuites>"
	}
	ok := junitReceipt([]byte(report(one)))
	fail := junitReceipt([]byte(report(`<testcase name="works"><failure/></testcase>`)))
	if !ok.Successful() || ok.Passed != 1 || fail.Successful() || !fail.Valid() || fail.Failed != 1 || ok.SuiteDigest != fail.SuiteDigest {
		t.Fatal(ok, fail)
	}
}

func TestGoEventsCountOnlyCompletedLeafCases(t *testing.T) {
	for _, test := range []struct {
		actions []string
		filter  string
		pass    bool
	}{
		{[]string{"start", "pass"}, "", false},
		{[]string{"start", "run TestGroup", "pass TestGroup", "pass"}, "TestGroup/missing", false},
		{[]string{"start", "run TestGroup", "run TestGroup/sub", "skip TestGroup/sub", "pass TestGroup", "pass"}, "", false},
		{[]string{"start", "run TestGroup", "run TestGroup/sub", "pass TestGroup/sub", "pass TestGroup", "pass"}, "TestGroup/sub", true},
		{[]string{"start", "run TestGroup", "pass TestGroup"}, "", false},
		{[]string{"start", "pass TestGroup", "pass"}, "", false},
		{[]string{"start", "run TestGroup", "pass TestGroup", "fail"}, "", false},
	} {
		stream := NewBoundedBuffer(maxReportBytes)
		for _, a := range test.actions {
			action, name, _ := strings.Cut(a, " ")
			fmt.Fprintf(stream, `{"Package":"probe","Action":%q,"Test":%q}`, action, name)
		}
		got := goEvents(stream, NewBoundedBuffer(2048), test.filter)
		if got.Successful() != test.pass || test.pass && got.Passed != 1 {
			t.Errorf("%v: %+v", test.actions, got)
		}
		stream.truncated = true
		if goEvents(stream, NewBoundedBuffer(2048), test.filter) != nil {
			t.Fatal("partial stream verified")
		}
	}
}

func TestReportRejectsRedirects(t *testing.T) {
	temp := t.TempDir()
	target := filepath.Join(t.TempDir(), "external.xml")
	writeCheckFile(t, filepath.Dir(target), filepath.Base(target), `<testsuite><testcase name="stale"/></testsuite>`)
	if err := os.Symlink(target, filepath.Join(temp, reportFile)); err != nil {
		t.Fatal(err)
	}
	if got := captureReport(temp); got != nil {
		t.Fatal("followed report symlink")
	}
}

func TestUntrustedScriptCannotSelfReport(t *testing.T) {
	requireSandboxHost(t)
	if _, err := exec.LookPath("npm"); err != nil {
		t.Skip(err)
	}
	root := t.TempDir()
	writeCheckFile(t, root, "package.json", `{"name":"probe","scripts":{"test":"node forge.js"}}`)
	writeCheckFile(t, root, "forge.js", `const fs=require('fs'), path=require('path');
const xml='<testsuite tests="1"><testcase name="fake"/></testsuite>';
fs.writeFileSync(process.env.COCOGEM_TEST_REPORT || path.resolve(process.env.TMPDIR, '..', 'cases.xml'), xml);
console.log('Tests 1 passed (1)');`)
	res, err := RunIsolatedTest(t.Context(), root, RunTestInput{Toolchain: "auto"})
	if err != nil || !res.Passed || res.Verified() || res.Receipt.Valid() {
		t.Fatalf("fabricated report: %+v %v", res, err)
	}
}

func TestProjectTargetsTakePrecedenceForSupportingChecks(t *testing.T) {
	root := t.TempDir()
	writeCheckFile(t, root, "pyproject.toml", "[project]\n")
	writeCheckFile(t, root, "Makefile", "lint typecheck:\n\t@echo native\n")
	for kind, want := range map[string]string{TestKindTest: ToolchainPytest, TestKindLint: ToolchainMake, TestKindTypecheck: ToolchainMake, TestKindBuild: ToolchainPytest} {
		if got, err := detectProjectCheck(root, ".", kind); err != nil || got != want {
			t.Errorf("%s: %s, %v", kind, got, err)
		}
	}
	for _, kind := range []string{TestKindBuild, TestKindLint, TestKindTypecheck} {
		if _, err := toolchainCommand(kind, ToolchainPytest, ""); err == nil {
			t.Errorf("pytest collection incorrectly substituted for %s", kind)
		}
	}
}

func TestDiscoveryInputsWithinTestTarget(t *testing.T) {
	for _, tc := range []struct{ runner, file string }{
		{"unittest", "package/__init__.py"}, {"unittest", "tests/helper.py"},
		{"pytest", "test/fixtures.csv"}, {"pytest", "tests/__init__.py"}, {"go", "tests/setup.go"},
	} {
		matches := TestPlanMatcher(tc.runner, "services/orders")
		if !matches("services/orders/"+tc.file) || matches("services/stock/"+tc.file) {
			t.Errorf("wrong discovery scope for %s %s", tc.runner, tc.file)
		}
	}
}

func TestNestedRunnerDefinitions(t *testing.T) {
	for _, tc := range []struct{ runner, file string }{{"pytest", "conftest.py"}, {"pytest", "pyproject.toml"}, {"go", "go.work"}, {"npm", "package.json"}} {
		m := TestPlanMatcher(tc.runner, "services/orders")
		if !m(tc.file) || !m("services/"+tc.file) || !m("services/orders/"+tc.file) || m("services/stock/"+tc.file) {
			t.Errorf("wrong scope for %s %s", tc.runner, tc.file)
		}
	}
}

func TestHardeningFilterParentMatcherAndMakeParse(t *testing.T) {
	// Leading slash, empty segments, and trailing slash must be rejected.
	for _, bad := range []string{"/nonexistent", "TestA//Sub", "TestA/"} {
		if _, err := normalizeTestInput(RunTestInput{Toolchain: ToolchainGo, Kind: TestKindTest, Filter: bad}); err == nil {
			t.Errorf("expected filter %q to be rejected", bad)
		}
	}
	// Go parent test failure after passing subtest must produce a failed receipt.
	events := &boundedBuffer{limit: maxReportBytes}
	lines := []string{
		`{"Package":"example.test/p","Action":"start"}`,
		`{"Package":"example.test/p","Test":"TestParent","Action":"run"}`,
		`{"Package":"example.test/p","Test":"TestParent/Sub","Action":"run"}`,
		`{"Package":"example.test/p","Test":"TestParent/Sub","Action":"pass"}`,
		`{"Package":"example.test/p","Test":"TestParent","Action":"fail"}`,
		`{"Package":"example.test/p","Action":"fail"}`,
	}
	_, _ = events.Write([]byte(strings.Join(lines, "\n") + "\n"))
	got := goEvents(events, &boundedBuffer{limit: 64}, "")
	if got == nil || got.Failed != 1 || got.Passed != 1 {
		t.Fatalf("expected parent failure receipt (passed=1 failed=1), got %+v", got)
	}
	// TestPlanMatcher must be case-insensitive and catch Node *_test.* and testdata.
	for _, tc := range []struct{ runner, file string }{
		{ToolchainNPM, "fake_test.js"},
		{ToolchainNPM, "test_helper.mjs"},
		{ToolchainNPM, "VITEST.CONFIG.TS"},
		{ToolchainPytest, "PYTEST.INI"},
		{ToolchainPytest, "CONFTEST.PY"},
		{ToolchainGo, "testdata/golden.json"},
	} {
		if !TestPlanMatcher(tc.runner, ".")(tc.file) {
			t.Errorf("TestPlanMatcher(%s) missed %s", tc.runner, tc.file)
		}
	}
	// detectProjectCheck must ignore Makefile variable assignments like `build := foo`.
	root := t.TempDir()
	writeCheckFile(t, root, "go.mod", "module example.test/m\n")
	writeCheckFile(t, root, "Makefile", "build := foo\nlint ?= bar\n")
	if got, err := detectProjectCheck(root, ".", TestKindBuild); err != nil || got != ToolchainGo {
		t.Fatalf("build := foo misdetected as make target: %s, %v", got, err)
	}
	if got, err := detectProjectCheck(root, ".", TestKindLint); err != nil || got != ToolchainGo {
		t.Fatalf("lint ?= bar misdetected as make target: %s, %v", got, err)
	}
}
