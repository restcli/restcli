package report

import (
	"encoding/xml"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/restcli/restcli/v3/internal/runner"
)

// JUnit report shape (verified against ijhttp 2026.3, see docs/ijhttp-notes.md):
//
//	<testsuites tests="N" name="IntelliJ IDEA HTTP Client">
//	  <testsuite tests="n" name="<file base name>" failures="f" errors="0" skip="0">
//	    <testcase classname="http.<request>" name="Response" time="0.389"/>
//	    <testcase classname="http.<request>" name="<test>" time="0.003">
//	      <failure type="Error" message="AssertionError: …"/>
//	    </testcase>
//	    <testcase classname="http.<request>" name="Response Handler" time="0.0"/>

// SuitesName is the testsuites name ijhttp writes.
const SuitesName = "IntelliJ IDEA HTTP Client"

// ReportFileName is the file ijhttp writes inside the --report directory.
const ReportFileName = "report.xml"

// DefaultReportDir is used for `--report` without a value.
const DefaultReportDir = "reports"

// JUnitSuites is the root element.
type JUnitSuites struct {
	XMLName xml.Name     `xml:"testsuites"`
	Tests   int          `xml:"tests,attr"`
	Name    string       `xml:"name,attr"`
	Suites  []JUnitSuite `xml:"testsuite"`
}

// JUnitSuite is one .http file.
type JUnitSuite struct {
	Tests    int         `xml:"tests,attr"`
	Name     string      `xml:"name,attr"`
	Failures int         `xml:"failures,attr"`
	Errors   int         `xml:"errors,attr"`
	Skip     int         `xml:"skip,attr"`
	Cases    []JUnitCase `xml:"testcase"`
}

// JUnitCase is one test case.
type JUnitCase struct {
	Classname string        `xml:"classname,attr"`
	Name      string        `xml:"name,attr"`
	Time      string        `xml:"time,attr"`
	Failure   *JUnitFailure `xml:"failure,omitempty"`
}

// JUnitFailure marks a failed case.
type JUnitFailure struct {
	Type    string `xml:"type,attr"`
	Message string `xml:"message,attr"`
}

// BuildJUnit converts a run into the ijhttp-shaped JUnit model.
func BuildJUnit(run *runner.Run) *JUnitSuites {
	root := &JUnitSuites{Name: SuitesName}
	for _, f := range run.Files {
		s := JUnitSuite{Name: SuiteName(f.Path)}
		add := func(c JUnitCase) {
			s.Cases = append(s.Cases, c)
			s.Tests++
			if c.Failure != nil {
				s.Failures++
			}
		}
		if f.ParseErr != nil {
			// restcli-only: ijhttp aborts on unparsable files.
			add(JUnitCase{Classname: "http." + sanitize(s.Name), Name: "Parse", Time: "0.0",
				Failure: &JUnitFailure{Type: "Error", Message: f.ParseErr.Error()}})
		}
		for _, r := range f.Requests {
			cls := Classname(r)
			for _, c := range Cases(r) {
				jc := JUnitCase{Classname: cls, Name: c.Name, Time: seconds(c.Duration)}
				if c.Failed {
					jc.Failure = &JUnitFailure{Type: "Error", Message: c.Message}
				}
				add(jc)
			}
		}
		if f.Err != nil {
			add(JUnitCase{Classname: "http." + sanitize(s.Name), Name: "Run", Time: "0.0",
				Failure: &JUnitFailure{Type: "Error", Message: f.Err.Error()}})
		}
		root.Suites = append(root.Suites, s)
		root.Tests += s.Tests
	}
	return root
}

// seconds formats like Java's Double.toString of seconds ("0.389", "0.0").
func seconds(d time.Duration) string {
	s := strconv.FormatFloat(float64(d.Milliseconds())/1000, 'f', -1, 64)
	for _, c := range s {
		if c == '.' {
			return s
		}
	}
	return s + ".0"
}

// WriteJUnit writes the JUnit XML of run to w.
func WriteJUnit(w io.Writer, run *runner.Run) error {
	if _, err := io.WriteString(w, xml.Header); err != nil {
		return err
	}
	enc := xml.NewEncoder(w)
	enc.Indent("", "  ")
	if err := enc.Encode(BuildJUnit(run)); err != nil {
		return err
	}
	_, err := io.WriteString(w, "\n")
	return err
}

// WriteJUnitFile writes dir/report.xml (creating dir) and returns its path.
func WriteJUnitFile(dir string, run *runner.Run) (string, error) {
	if dir == "" {
		dir = DefaultReportDir
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	p := filepath.Join(dir, ReportFileName)
	f, err := os.Create(p)
	if err != nil {
		return "", err
	}
	if err := WriteJUnit(f, run); err != nil {
		f.Close()
		return "", err
	}
	return p, f.Close()
}
