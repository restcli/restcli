// Package normalize turns an HTTP-client run (JUnit report + exit code) into a
// stable, comparable golden snapshot. It is shared by `make golden-record`
// (ijhttp in Docker) and the restcli comparison tests so that both sides are
// normalised identically.
//
// Normalisation: testcase times are dropped, failure messages are cut to their
// first line (no stack traces), XML is re-encoded canonically (so `<x/>` vs
// `<x></x>` and `&#10;` vs `&#xA;` do not matter), and volatile text (case
// directory, base URL, host:port, UUIDs, ISO timestamps, Unix timestamps) is
// replaced by placeholders.
package normalize

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"regexp"
	"strings"
)

// GlobalPrefix marks a test whose name carries a final client.global value:
// `global:<key>=<JSON value>`. Golden cases end with a request whose handler
// emits one such test per global key (ijhttp does not print client.log).
const GlobalPrefix = "global:"

// Options lists the run-specific strings to replace.
type Options struct {
	// Dirs are case-directory prefixes (e.g. "/workdir" in Docker, the absolute
	// local path for restcli); replaced by "<DIR>".
	Dirs []string
	// BaseURLs are mock server base URLs; replaced by "<BASE>".
	BaseURLs []string
}

// Snapshot is the semantic result of running one golden case.
type Snapshot struct {
	Case     string            `json:"case"`
	ExitCode int               `json:"exitCode"`
	Requests []Request         `json:"requests"`
	Globals  map[string]string `json:"globals"`
}

// Request is one executed request: consecutive testcases of one file sharing a
// classname, split at each request's first pseudo case.
type Request struct {
	File  string `json:"file"`
	Name  string `json:"name"`
	Tests []Test `json:"tests"`
}

// Test is one testcase (pseudo cases such as "Response" included).
type Test struct {
	Name    string `json:"name"`
	Passed  bool   `json:"passed"`
	Message string `json:"message,omitempty"`
}

// Suites is the JUnit root (timings are parsed but dropped on normalisation).
type Suites struct {
	XMLName xml.Name `xml:"testsuites"`
	Tests   int      `xml:"tests,attr"`
	Name    string   `xml:"name,attr"`
	Suites  []Suite  `xml:"testsuite"`
}

// Suite is one .http file.
type Suite struct {
	Tests    int    `xml:"tests,attr"`
	Name     string `xml:"name,attr"`
	Failures int    `xml:"failures,attr"`
	Errors   int    `xml:"errors,attr"`
	Skip     int    `xml:"skip,attr"`
	Cases    []Case `xml:"testcase"`
}

// Case is one testcase.
type Case struct {
	Classname string   `xml:"classname,attr"`
	Name      string   `xml:"name,attr"`
	Time      string   `xml:"time,attr,omitempty"`
	Failure   *Failure `xml:"failure,omitempty"`
}

// Failure marks a failed testcase.
type Failure struct {
	Type    string `xml:"type,attr"`
	Message string `xml:"message,attr"`
}

var (
	reUUID    = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)
	reISO     = regexp.MustCompile(`\b\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:?\d{2})?`)
	reUnixTS  = regexp.MustCompile(`\b1[6-9]\d{8}(\d{3})?\b`)
	reHost    = regexp.MustCompile(`(?i)\b(localhost|127\.0\.0\.1|0\.0\.0\.0|host\.docker\.internal|\[::1\])(:\d+)?`)
	reSpaceWS = regexp.MustCompile(`[ \t]+$`)
)

// Text replaces volatile substrings of s.
func Text(s string, o Options) string {
	for _, b := range o.BaseURLs {
		if b != "" {
			s = strings.ReplaceAll(s, strings.TrimRight(b, "/"), "<BASE>")
		}
	}
	for _, d := range o.Dirs {
		if d != "" {
			s = strings.ReplaceAll(s, strings.TrimRight(d, "/"), "<DIR>")
		}
	}
	s = reUUID.ReplaceAllString(s, "<UUID>")
	s = reISO.ReplaceAllString(s, "<ISO>")
	s = reUnixTS.ReplaceAllString(s, "<TS>")
	s = reHost.ReplaceAllString(s, "<HOST>")
	return s
}

// FirstLine returns the first line of a (multi-line) failure message.
func FirstLine(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(reSpaceWS.ReplaceAllString(s, ""))
}

// ParseJUnit decodes a JUnit report (ijhttp or restcli).
func ParseJUnit(data []byte) (*Suites, error) {
	var s Suites
	if err := xml.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("parse junit: %w", err)
	}
	return &s, nil
}

// NormalizeJUnit drops timings, cuts failure messages to their first line and
// replaces volatile text in names and messages (in place).
func NormalizeJUnit(s *Suites, o Options) {
	for i := range s.Suites {
		su := &s.Suites[i]
		su.Name = Text(su.Name, o)
		for j := range su.Cases {
			c := &su.Cases[j]
			c.Time = ""
			c.Classname = Text(c.Classname, o)
			c.Name = Text(c.Name, o)
			if c.Failure != nil {
				c.Failure.Message = Text(FirstLine(c.Failure.Message), o)
			}
		}
	}
}

// MarshalJUnit encodes s canonically (indented, `<x></x>` form, trailing newline).
func MarshalJUnit(s *Suites) ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteString(xml.Header)
	enc := xml.NewEncoder(&buf)
	enc.Indent("", "  ")
	if err := enc.Encode(s); err != nil {
		return nil, err
	}
	buf.WriteByte('\n')
	return buf.Bytes(), nil
}

// pseudo cases that open a request in the report.
func opensRequest(name, prev string) bool {
	switch name {
	case "Pre-request Handler":
		return true
	case "Response":
		return prev != "Pre-request Handler"
	}
	return false
}

// FromJUnit builds the semantic snapshot from an already normalised report.
func FromJUnit(caseName string, s *Suites, exitCode int) *Snapshot {
	snap := &Snapshot{Case: caseName, ExitCode: exitCode, Requests: []Request{}, Globals: map[string]string{}}
	for _, su := range s.Suites {
		var cur *Request
		prev := ""
		for _, c := range su.Cases {
			if cur == nil || cur.Name != c.Classname || opensRequest(c.Name, prev) {
				snap.Requests = append(snap.Requests, Request{File: su.Name, Name: c.Classname})
				cur = &snap.Requests[len(snap.Requests)-1]
			}
			t := Test{Name: c.Name, Passed: c.Failure == nil}
			if c.Failure != nil {
				t.Message = c.Failure.Message
			}
			cur.Tests = append(cur.Tests, t)
			if k, v, ok := strings.Cut(strings.TrimPrefix(c.Name, GlobalPrefix), "="); ok && strings.HasPrefix(c.Name, GlobalPrefix) {
				snap.Globals[k] = v
			}
			prev = c.Name
		}
	}
	return snap
}

// Build parses and normalises a JUnit report and returns the snapshot plus the
// normalised JUnit XML. A nil/empty report (client crashed before writing it)
// yields a snapshot without requests and empty XML.
func Build(caseName string, junit []byte, exitCode int, o Options) (*Snapshot, []byte, error) {
	if len(bytes.TrimSpace(junit)) == 0 {
		return FromJUnit(caseName, &Suites{}, exitCode), nil, nil
	}
	s, err := ParseJUnit(junit)
	if err != nil {
		return nil, nil, err
	}
	NormalizeJUnit(s, o)
	x, err := MarshalJUnit(s)
	if err != nil {
		return nil, nil, err
	}
	return FromJUnit(caseName, s, exitCode), x, nil
}

// MarshalSnapshot encodes a snapshot as indented JSON with a trailing newline.
func MarshalSnapshot(s *Snapshot) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(s); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// UnmarshalSnapshot decodes a snapshot file.
func UnmarshalSnapshot(data []byte) (*Snapshot, error) {
	var s Snapshot
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, err
	}
	if s.Globals == nil {
		s.Globals = map[string]string{}
	}
	return &s, nil
}
