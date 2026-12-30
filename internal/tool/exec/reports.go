package exec

import (
	"encoding/json"
	"encoding/xml"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	"github.com/AcSunday/cocogem/internal/domain/id"
)

// The report is captured separately from console output. A process that
// prints "passed", exits zero without executing a case, or leaves an older
// report in the repository has not verified behavior.
const (
	maxReportBytes = 8 << 20
	reportFile     = "cases.xml"
)

type cases struct {
	executed []string
	failed   int
}

func (c *cases) add(name string, failed bool) {
	c.executed = append(c.executed, name)
	if failed {
		c.failed++
	}
}

func (c *cases) receipt(protocol string) *domconv.TestReceipt {
	if len(c.executed) == 0 {
		return nil
	}
	slices.Sort(c.executed)
	if len(slices.Compact(c.executed)) != len(c.executed) {
		return nil
	}
	return &domconv.TestReceipt{Protocol: protocol, SuiteDigest: id.ContentDigestJSON(c.executed), Passed: len(c.executed) - c.failed, Failed: c.failed}
}

// A fresh, private report file is supplied to the runner, never accepted as
// a model-provided path. Do not follow a symlink after project code ran.
func readReport(dir, name string, limit int64) ([]byte, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > limit {
		return nil, os.ErrInvalid
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) != info.Size() {
		return nil, os.ErrInvalid
	}
	return data, nil
}

type xmlCase struct {
	Name    string    `xml:"name,attr"`
	Class   string    `xml:"classname,attr"`
	Skipped *struct{} `xml:"skipped"`
	Failure *struct{} `xml:"failure"`
	Error   *struct{} `xml:"error"`
	Status  string    `xml:"status,attr"`
}

type xmlSuite struct {
	XMLName  xml.Name
	Name     string     `xml:"name,attr"`
	Tests    *int       `xml:"tests,attr"`
	Failures *int       `xml:"failures,attr"`
	Errors   int        `xml:"errors,attr"`
	Skipped  *int       `xml:"skipped,attr"`
	Children []xmlSuite `xml:"testsuite"`
	Cases    []xmlCase  `xml:"testcase"`
}

func (s *xmlSuite) collect(suite string, c *cases) (int, bool) {
	if s.Errors != 0 {
		return 0, false
	}
	suite += s.Name + "\x00"
	start, failed, skipped := len(c.executed), c.failed, 0
	for _, ch := range s.Children {
		n, ok := ch.collect(suite, c)
		if !ok {
			return 0, false
		}
		skipped += n
	}
	for _, tc := range s.Cases {
		if strings.TrimSpace(tc.Name) == "" || tc.Error != nil {
			return 0, false
		}
		switch tc.Status {
		case "", "run", "passed", "notrun", "disabled", "skipped":
		default:
			return 0, false
		}
		if tc.Skipped != nil || tc.Status == "notrun" || tc.Status == "disabled" || tc.Status == "skipped" {
			if tc.Failure != nil {
				return 0, false
			}
			skipped++
			continue
		}
		c.add(suite+tc.Class+"\x00"+tc.Name, tc.Failure != nil)
	}
	return skipped, (s.Tests == nil || *s.Tests == len(c.executed)-start+skipped) &&
		(s.Failures == nil || *s.Failures == c.failed-failed) && (s.Skipped == nil || *s.Skipped == skipped)
}

func junitReceipt(data []byte) *domconv.TestReceipt {
	d := xml.NewDecoder(strings.NewReader(string(data)))
	var suite xmlSuite
	if d.Decode(&suite) != nil || suite.XMLName.Local != "testsuites" && suite.XMLName.Local != "testsuite" {
		return nil
	}
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		space, ok := tok.(xml.CharData)
		if err != nil || !ok || strings.TrimSpace(string(space)) != "" {
			return nil
		}
	}
	var c cases
	if _, ok := suite.collect("", &c); !ok {
		return nil
	}
	return c.receipt("junit")
}

func captureReport(temp string) *domconv.TestReceipt {
	data, err := readReport(temp, reportFile, maxReportBytes)
	if err != nil {
		return nil
	}
	return junitReceipt(data)
}

// Go's event protocol identifies package and case independently of text
// printed by the tests. Count leaves only, never a skipped group or a
// parent matched by a subtest filter whose requested child didn't run.
func goEvents(stream, display *boundedBuffer, filter string) *domconv.TestReceipt {
	data := stream.String()
	if stream.truncated {
		display.truncated = true
		return nil
	}
	type key struct{ pkg, name string }
	tests := map[key]string{}
	parents := map[key]bool{}
	packages := map[string]string{}
	dec := json.NewDecoder(strings.NewReader(data))
	for {
		var ev struct{ Package, Action, Test, Output string }
		err := dec.Decode(&ev)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil
		}
		if ev.Action == "output" || ev.Action == "build-output" {
			_, _ = io.WriteString(display, ev.Output)
			continue
		}
		k := key{ev.Package, ev.Test}
		if ev.Test == "" {
			switch ev.Action {
			case "start":
				if ev.Package == "" || packages[ev.Package] != "" {
					return nil
				}
				packages[ev.Package] = ev.Action
			case "pass", "fail", "skip":
				if packages[ev.Package] != "start" {
					return nil
				}
				packages[ev.Package] = ev.Action
			}
			continue
		}
		switch ev.Action {
		case "run":
			if tests[k] != "" || k.pkg == "" || packages[k.pkg] != "start" {
				return nil
			}
			tests[k] = "run"
			for p := k.name; strings.Contains(p, "/"); {
				p = p[:strings.LastIndexByte(p, '/')]
				parents[key{k.pkg, p}] = true
			}
		case "pass", "fail", "skip":
			if tests[k] != "run" || packages[k.pkg] != "start" {
				return nil
			}
			tests[k] = ev.Action
		}
	}
	var c cases
	failed := map[string]bool{}
	childFailed := map[key]bool{}
	for k, status := range tests {
		if status == "fail" {
			for p := k.name; strings.Contains(p, "/"); {
				p = p[:strings.LastIndexByte(p, '/')]
				childFailed[key{k.pkg, p}] = true
			}
		}
	}
	runFilter := filter
	if runFilter != "" && !strings.HasPrefix(runFilter, "Test") && !strings.HasPrefix(runFilter, "Example") && !strings.HasPrefix(runFilter, "Fuzz") && !strings.HasPrefix(runFilter, "Benchmark") {
		if strings.Contains(runFilter, "/") && !strings.ContainsAny(runFilter, "^$*[]()|+?") && filepath.IsLocal(strings.TrimPrefix(runFilter, "./")) {
			runFilter = ""
		}
	}
	for k, status := range tests {
		if status == "run" {
			return nil
		}
		if status == "skip" {
			continue
		}
		// Count parent failures when no child test failed (e.g. failure after t.Run or in t.Cleanup).
		if parents[k] && !(status == "fail" && !childFailed[k]) {
			continue
		}
		if runFilter != "" && strings.Contains(runFilter, "/") && strings.Count(k.name, "/") < strings.Count(runFilter, "/") {
			continue
		}
		if packages[k.pkg] != "pass" && packages[k.pkg] != "fail" {
			return nil
		}
		if status == "fail" {
			failed[k.pkg] = true
		}
		c.add(k.pkg+"\x00"+k.name, status == "fail")
	}
	for name, status := range packages {
		if status == "start" || (status == "fail") != failed[name] {
			return nil
		}
	}
	return c.receipt("go-json")
}

// Detect direct runners from the declared package script. Never execute
// fragments of it here or trust an opaque wrapper to supply a report.
func packageReporter(dir, temp string) []string {
	var pkg struct {
		Scripts map[string]string `json:"scripts"`
	}
	data, err := readReport(dir, "package.json", 1<<20)
	if err != nil || json.Unmarshal(data, &pkg) != nil {
		return nil
	}
	if pkg.Scripts["pretest"] != "" || pkg.Scripts["posttest"] != "" {
		return nil
	}
	report := filepath.Join(temp, reportFile)
	switch strings.Join(strings.Fields(pkg.Scripts["test"]), " ") {
	case "vitest run", "vitest":
		return []string{"--reporter=default", "--reporter=junit", "--outputFile.junit=" + report}
	case "node --test":
		return []string{"--test-reporter=junit", "--test-reporter-destination=" + report}
	}
	return nil
}
