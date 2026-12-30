package exec

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Isolated runs confine temporary output to one fresh directory. Callers
// providing a combined checkout must also validate its repository versions.
func RunIsolatedTest(ctx context.Context, root string, in RunTestInput) (TestResult, error) {
	in.privateTemp, in.readOnly = true, true
	return RunTest(ctx, root, in)
}

func (r TestResult) Verified() bool {
	return r.Kind == TestKindTest && r.Passed && r.ExitCode == 0 && !r.TimedOut && !r.Truncated &&
		r.WorkspaceSHA256 != "" && !r.WorkspaceChanged && r.Receipt.Successful()
}

// Prefer exact project targets for supporting checks over a generic
// substitute (e.g. a compiler invocation is not a project's build). This
// inspects literal target names only. Never expand variables or run CI text.
func detectProjectCheck(root, target, kind string) (string, error) {
	if kind != TestKindTest {
		for _, name := range []string{"GNUmakefile", "makefile", "Makefile"} {
			body, err := readReport(filepath.Join(root, target), name, 1<<20)
			if err != nil {
				continue
			}
			for line := range strings.SplitSeq(string(body), "\n") {
				targets, rest, ok := strings.Cut(line, ":")
				if !ok || strings.HasPrefix(line, "\t") || strings.HasPrefix(rest, "=") || strings.ContainsAny(targets, "#$=?+!") {
					continue
				}
				for _, item := range strings.Fields(targets) {
					if item == kind {
						return ToolchainMake, nil
					}
				}
			}
			break
		}
	}
	return detectToolchain(root, target)
}

func hasUnitTests(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.Type().IsRegular() && strings.HasPrefix(e.Name(), "test") && strings.HasSuffix(e.Name(), ".py") {
			return true
		}
	}
	return false
}

// The runner itself imports the standard library before adding the project
// to sys.path. No dependency installation or user environment is needed.
const unitRunner = `import os,sys,unittest,xml.etree.ElementTree as ET
_report_path=os.environ.pop('COCOGEM_TEST_REPORT','')
tests=ET.Element('testsuite',name='unittest')
class Result(unittest.TextTestResult):
    def addSuccess(self,test):
        ET.SubElement(tests,'testcase',name=test.id())
        super().addSuccess(test)
    def addFailure(self,test,err):
        ET.SubElement(ET.SubElement(tests,'testcase',name=test.id()),'failure')
        super().addFailure(test,err)
    def addError(self,test,err):
        if hasattr(test,'id') and not test.__class__.__name__.startswith('_'):
            ET.SubElement(ET.SubElement(tests,'testcase',name=test.id()),'failure')
        super().addError(test,err)
    def addSubTest(self,test,subtest,err):
        if err is not None:
            ET.SubElement(ET.SubElement(tests,'testcase',name=subtest.id()),'failure')
        super().addSubTest(test,subtest,err)
sys.path.insert(0,os.getcwd())
suite=unittest.defaultTestLoader.discover('.')
result=unittest.TextTestRunner(resultclass=Result,verbosity=2).run(suite)
if _report_path and not result.unexpectedSuccesses and not any(t.__class__.__name__.startswith('_') for t,_ in result.errors):
    ET.ElementTree(tests).write(_report_path,encoding='utf-8')
sys.exit(0 if result.wasSuccessful() else 1)
`

func resolveCheckToolchain(tc, temp string) (toolchainSpec, error) {
	path, err := exec.LookPath("python3")
	if tc == ToolchainMake {
		path, err = exec.LookPath("make")
	}
	if err != nil || !filepath.IsAbs(path) {
		return toolchainSpec{}, errors.New("project test runner unavailable")
	}
	path = resolveExecutable(path)
	spec := toolchainSpec{Command: []string{path}, Env: commonTestEnv(temp)}
	dirs := []string{"/usr/local/bin", "/opt/homebrew/bin", "/usr/bin", "/bin"}
	if tc == ToolchainUnitTest {
		script := filepath.Join(temp, "run_suite.py")
		if err := os.WriteFile(script, []byte(unitRunner), 0600); err != nil {
			return toolchainSpec{}, err
		}
		spec.Command = append(spec.Command, "-I", "-B", "-S", script)
		spec.ReadRoots = pythonRuntimeRoots(path)
		spec.ExecRoots = pythonFrameworkExecutable(path)
	} else {
		if path == "/usr/bin/make" && isExecutableFile("/Library/Developer/CommandLineTools/usr/bin/make") {
			spec.Command[0] = "/Library/Developer/CommandLineTools/usr/bin/make"
		}
		for _, name := range []string{"python3", "node", "go", "cargo", "sh", "bash", "env", "test", "echo"} {
			if bin, err := exec.LookPath(name); err == nil && filepath.IsAbs(bin) {
				bin = resolveExecutable(bin)
				dirs = append([]string{filepath.Dir(bin)}, dirs...)
				spec.ExecRoots = append(spec.ExecRoots, bin)
				if name == "python3" {
					spec.ReadRoots = append(spec.ReadRoots, pythonRuntimeRoots(bin)...)
					spec.ExecRoots = append(spec.ExecRoots, pythonFrameworkExecutable(bin)...)
				} else if name == "go" {
					if spec.GoRoot == "" {
						spec.GoRoot = filepath.Dir(filepath.Dir(bin))
					}
					if spec.GoModCache == "" {
						if mc := resolveHostGoModCache(context.Background(), bin); mc != "" {
							spec.GoModCache = mc
						}
					}
				} else if name == "node" {
					if spec.NodePath == "" {
						spec.NodePath = bin
					}
					if spec.NPMRoot == "" {
						spec.NPMRoot = filepath.Dir(filepath.Dir(bin))
					}
				}
			}
		}
	}
	spec.Env = append(spec.Env, "PATH="+strings.Join(dirs, ":"), "PYTHONDONTWRITEBYTECODE=1", "PYTHONNOUSERSITE=1", "PYTEST_DISABLE_PLUGIN_AUTOLOAD=1", "CARGO_NET_OFFLINE=true", "GOPROXY=off", "GOSUMDB=off")
	return spec, nil
}

// Python framework builds exec a separate launcher inside their install.
// Allow exactly that executable, never a Python user's home directory.
func pythonFrameworkExecutable(bin string) []string {
	for _, root := range pythonRuntimeRoots(bin) {
		launcher := filepath.Join(root, "Resources/Python.app/Contents/MacOS/Python")
		if isExecutableFile(launcher) {
			return []string{launcher}
		}
	}
	return nil
}

func pythonRuntimeRoots(bin string) []string {
	root := filepath.Dir(filepath.Dir(bin))
	if strings.Contains(root, "/Python.framework/Versions/") || strings.HasPrefix(root, "/opt/homebrew/Cellar/python") {
		return []string{root}
	}
	return nil
}

func checkDefinitions(tc, target string) []string {
	var names []string
	switch tc {
	case ToolchainGo:
		names = []string{"go.mod", "go.sum", "go.work", "go.work.sum"}
	case ToolchainNPM, ToolchainPNPM, ToolchainYarn:
		names = []string{"package.json", "pnpm-lock.yaml", "yarn.lock", "package-lock.json", "vitest.config.ts", "vitest.config.js", "vitest.config.mts", "vitest.config.mjs", "vitest.config.cts", "vitest.config.cjs", "vitest.workspace.ts", "vitest.workspace.js", "vitest.workspace.json", "vite.config.ts", "vite.config.js", "vite.config.mts", "vite.config.mjs"}
	case ToolchainMake:
		names = []string{"Makefile", "makefile", "GNUmakefile"}
	case ToolchainCargo:
		names = []string{"Cargo.toml", "Cargo.lock", "build.rs"}
	case ToolchainPytest, ToolchainUnitTest:
		names = []string{"pytest.ini", ".pytest.ini", "pytest.toml", ".pytest.toml", "pyproject.toml", "tox.ini", "setup.cfg", "conftest.py"}
	}
	for i, name := range names {
		names[i] = filepath.Join(target, name)
	}
	return names
}

// TestPlanMatcher describes inputs consumed by a runner, not a risk level.
// An edited test can still be run for feedback, but cannot independently
// certify its own change. Other projects' tests in a monorepo stay independent.
func TestPlanMatcher(tc, target string) func(string) bool {
	target = strings.ToLower(filepath.ToSlash(filepath.Clean(target)))
	definitions := checkDefinitions(tc, target)
	// Parent runner configuration can affect discovery in a nested project.
	if filepath.IsLocal(target) {
		for parent := target; parent != "."; {
			parent = strings.ToLower(filepath.ToSlash(filepath.Dir(parent)))
			definitions = append(definitions, checkDefinitions(tc, parent)...)
		}
	}
	for i, file := range definitions {
		definitions[i] = strings.ToLower(filepath.ToSlash(filepath.Clean(file)))
	}
	return func(path string) bool {
		path = strings.ToLower(filepath.ToSlash(filepath.Clean(path)))
		for _, file := range definitions {
			if path == file || strings.HasPrefix(file, path+"/") {
				return true
			}
		}
		if target != "." && !strings.HasPrefix(path, target+"/") {
			return false
		}
		name := filepath.Base(path)
		switch tc {
		case ToolchainGo:
			if strings.HasSuffix(name, "_test.go") {
				return true
			}
		case ToolchainPytest, ToolchainUnitTest:
			// A package marker can change discovery or supply a load_tests hook.
			if name == "__init__.py" || name == "conftest.py" || strings.HasSuffix(name, "_test.py") || (strings.HasPrefix(name, "test") && strings.HasSuffix(name, ".py")) {
				return true
			}
		case ToolchainNPM, ToolchainYarn, ToolchainPNPM:
			if strings.HasPrefix(name, "test-") || strings.HasPrefix(name, "test_") || strings.HasPrefix(name, "test.") || strings.Contains(name, "-test.") || strings.Contains(name, "_test.") || strings.Contains(name, ".test.") || strings.Contains(name, ".spec.") || strings.HasPrefix(name, "vitest.config.") || strings.HasPrefix(name, "vitest.workspace.") || strings.HasPrefix(name, "vite.config.") {
				return true
			}
		}
		for _, part := range strings.Split(path, "/") {
			switch part {
			case "tests", "test", "__tests__", "spec", "scripts", "testdata":
				return true
			}
		}
		return false
	}
}
