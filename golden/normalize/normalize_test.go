package normalize

import (
	"strings"
	"testing"
)

const ijhttpXML = `<?xml version="1.0" encoding="UTF-8"?>
<testsuites tests="5" name="IntelliJ IDEA HTTP Client">
  <testsuite tests="5" name="a" failures="1" errors="0" skip="0">
    <testcase classname="http.first" name="Response" time="0.389"/>
    <testcase classname="http.first" name="t" time="0.003">
      <failure type="Error" message="AssertionError: id 123e4567-e89b-12d3-a456-426614174000 at http://host.docker.internal:18080/get&#10;  :anonymous (at /workdir/a.http:5)"/>
    </testcase>
    <testcase classname="http.first" name="Response Handler" time="0.0"/>
    <testcase classname="http.first" name="Response" time="0.1"/>
    <testcase classname="http.first" name="global:k=&quot;v&quot;" time="0.0"/>
  </testsuite>
</testsuites>`

const restcliXML = `<?xml version="1.0" encoding="UTF-8"?>
<testsuites tests="5" name="IntelliJ IDEA HTTP Client">
  <testsuite tests="5" name="a" failures="1" errors="0" skip="0">
    <testcase classname="http.first" name="Response" time="0.012"></testcase>
    <testcase classname="http.first" name="t" time="0.0">
      <failure type="Error" message="AssertionError: id 00000000-0000-4000-8000-000000000000 at http://127.0.0.1:18080/get&#xA;  :anonymous (at /Users/x/golden/cases/c/a.http:5)"></failure>
    </testcase>
    <testcase classname="http.first" name="Response Handler" time="0.0"></testcase>
    <testcase classname="http.first" name="Response" time="0.0"></testcase>
    <testcase classname="http.first" name="global:k=&quot;v&quot;" time="0.0"></testcase>
  </testsuite>
</testsuites>`

func TestBuildEquivalent(t *testing.T) {
	a, ax, err := Build("c", []byte(ijhttpXML), 1, Options{Dirs: []string{"/workdir"}, BaseURLs: []string{"http://host.docker.internal:18080"}})
	if err != nil {
		t.Fatal(err)
	}
	b, bx, err := Build("c", []byte(restcliXML), 1, Options{Dirs: []string{"/Users/x/golden/cases/c"}, BaseURLs: []string{"http://127.0.0.1:18080/"}})
	if err != nil {
		t.Fatal(err)
	}
	if string(ax) != string(bx) {
		t.Fatalf("xml differs:\n%s\n---\n%s", ax, bx)
	}
	aj, _ := MarshalSnapshot(a)
	bj, _ := MarshalSnapshot(b)
	if string(aj) != string(bj) {
		t.Fatalf("snapshot differs:\n%s\n---\n%s", aj, bj)
	}
	if len(a.Requests) != 2 || len(a.Requests[0].Tests) != 3 {
		t.Fatalf("requests: %+v", a.Requests)
	}
	if got := a.Requests[0].Tests[1].Message; got != "AssertionError: id <UUID> at <BASE>/get" {
		t.Fatalf("message %q", got)
	}
	if a.Globals["k"] != `"v"` {
		t.Fatalf("globals %v", a.Globals)
	}
	if strings.Contains(string(ax), "time=") {
		t.Fatal("time attribute kept")
	}
	back, err := UnmarshalSnapshot(aj)
	if err != nil || back.Case != "c" || back.ExitCode != 1 {
		t.Fatalf("round trip: %v %+v", err, back)
	}
}

func TestText(t *testing.T) {
	for in, want := range map[string]string{
		"at 2026-12-14T04:05:08.496305959Z":       "at <ISO>",
		"ts=1765684800 n=42":                      "ts=<TS> n=42",
		"connect localhost:1234 refused":          "connect <HOST> refused",
		"/workdir/x.http:3":                       "<DIR>/x.http:3",
		"ID 123E4567-E89B-12D3-A456-426614174000": "ID <UUID>",
	} {
		if got := Text(in, Options{Dirs: []string{"/workdir/"}}); got != want {
			t.Errorf("Text(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPreRequestSplits(t *testing.T) {
	x := `<testsuites><testsuite name="f">
<testcase classname="http.r" name="Response"/><testcase classname="http.r" name="Response Handler"/>
<testcase classname="http.r" name="Pre-request Handler"/><testcase classname="http.r" name="Response"/>
<testcase classname="http.r" name="Response Handler"/></testsuite></testsuites>`
	s, _, err := Build("c", []byte(x), 0, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Requests) != 2 || len(s.Requests[1].Tests) != 3 {
		t.Fatalf("%+v", s.Requests)
	}
}

func TestEmptyReport(t *testing.T) {
	s, x, err := Build("c", nil, 1, Options{})
	if err != nil || x != nil || len(s.Requests) != 0 || s.ExitCode != 1 {
		t.Fatalf("%v %s %+v", err, x, s)
	}
}
