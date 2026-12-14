package report

import (
	"bytes"
	"encoding/xml"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/restcli/restcli/v3/internal/httpexec"
	"github.com/restcli/restcli/v3/internal/parser"
	"github.com/restcli/restcli/v3/internal/runner"
	"github.com/restcli/restcli/v3/internal/script"
)

func handler(tests []script.Test, err *script.Error) *runner.ScriptRun {
	return &runner.ScriptRun{Result: &script.Result{Tests: tests, Err: err}}
}

func names(cs []Case) string {
	var out []string
	for _, c := range cs {
		s := c.Name
		if c.Failed {
			s += "!"
		}
		out = append(out, s)
	}
	return strings.Join(out, ",")
}

func TestCases(t *testing.T) {
	ok := &httpexec.Response{Status: 200, StatusText: "OK", Duration: 1500 * time.Millisecond}
	tests := []struct {
		name string
		req  *runner.RequestResult
		want string
	}{
		{"no handler", &runner.RequestResult{Response: ok}, "Response,Response Handler"},
		{"tests", &runner.RequestResult{Response: ok, ResponseScripts: []*runner.ScriptRun{
			handler([]script.Test{{Name: "a", Passed: true}, {Name: "b", Message: "AssertionError: x"}}, nil),
		}}, "Response,a,b!,Response Handler"},
		{"outside exception drops tests", &runner.RequestResult{Response: ok, ResponseScripts: []*runner.ScriptRun{
			handler([]script.Test{{Name: "a", Passed: true}}, &script.Error{Kind: script.ErrException, Message: "Error: boom"}),
		}}, "Response,Response Handler!"},
		{"duplicate names", &runner.RequestResult{Response: ok, ResponseScripts: []*runner.ScriptRun{
			handler([]script.Test{{Name: "same", Passed: true}, {Name: "other", Passed: true}, {Name: "same", Message: "x"}}, nil),
		}}, "Response,same!,other,Response Handler"},
		{"pre-request ok", &runner.RequestResult{Response: ok, PreScripts: []*runner.ScriptRun{handler(nil, nil)}},
			"Pre-request Handler,Response,Response Handler"},
		{"pre-request failed", &runner.RequestResult{PreScripts: []*runner.ScriptRun{{LoadErr: errors.New("missing")}}},
			"Pre-request Handler!"},
		{"transport error", &runner.RequestResult{TransportErr: errors.New("refused")}, "Response!"},
		{"resolve error", &runner.RequestResult{ResolveErr: errors.New("no file")}, "Response!"},
	}
	for _, tt := range tests {
		if got := names(Cases(tt.req)); got != tt.want {
			t.Errorf("%s: %s, want %s", tt.name, got, tt.want)
		}
	}
}

func TestNames(t *testing.T) {
	if got := Classname(&runner.RequestResult{Name: "get-user.v2 (x)/ü"}); got != "http.get-user_v2__x___" {
		t.Errorf("classname = %q", got)
	}
	if got := Classname(&runner.RequestResult{Index: 2}); got != "http._3" {
		t.Errorf("classname = %q", got)
	}
	if got := SuiteName("sub/d.e.http"); got != "d.e" {
		t.Errorf("suite = %q", got)
	}
	for d, want := range map[time.Duration]string{0: "0.0", 389 * time.Millisecond: "0.389", 2 * time.Second: "2.0"} {
		if got := seconds(d); got != want {
			t.Errorf("seconds(%v) = %q, want %q", d, got, want)
		}
	}
}

func sampleRun() *runner.Run {
	ok := &httpexec.Response{Status: 200, StatusText: "OK", Proto: "HTTP/1.1", Body: []byte(`{"a":1}`),
		Headers: []httpexec.Header{{Name: "Content-Type", Value: "application/json"}}}
	return &runner.Run{Files: []*runner.FileResult{
		{Path: "dir/a.http", Requests: []*runner.RequestResult{
			{Name: "first", Method: "GET", URL: "http://x/1", Response: ok, ResponseScripts: []*runner.ScriptRun{
				handler([]script.Test{{Name: "t1", Passed: true}, {Name: "t2", Message: "AssertionError: nope", File: "/w/a.http", Line: 6}}, nil),
			}},
			{Index: 1, Method: "GET", URL: "http://x/2", TransportErr: errors.New("refused"),
				Source: &parser.Request{Directives: parser.Directives{NoLog: true}}},
		}},
		{Path: "b.http", ParseErr: errors.New("b.http:3: bad")},
	}}
}

func TestJUnit(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteJUnit(&buf, sampleRun()); err != nil {
		t.Fatal(err)
	}
	var got JUnitSuites
	if err := xml.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Name != SuitesName || got.Tests != 6 || len(got.Suites) != 2 {
		t.Fatalf("%s", buf.String())
	}
	a := got.Suites[0]
	if a.Name != "a" || a.Tests != 5 || a.Failures != 2 {
		t.Errorf("suite a: %+v", a)
	}
	f := a.Cases[2].Failure
	if f == nil || f.Type != "Error" || f.Message != "AssertionError: nope\n  :anonymous (at /w/a.http:6)" {
		t.Errorf("t2 failure: %+v", f)
	}
	if a.Cases[4].Classname != "http._2" || a.Cases[4].Failure == nil {
		t.Errorf("transport case: %+v", a.Cases[4])
	}
	if b := got.Suites[1]; b.Name != "b" || b.Failures != 1 {
		t.Errorf("suite b: %+v", b)
	}
}

func TestConsole(t *testing.T) {
	run := sampleRun()
	var buf bytes.Buffer
	c := &Console{W: &buf, Level: LogVerbose}
	for _, f := range run.Files {
		c.OnEvent(runner.Event{Kind: runner.FileStart, File: f})
		for _, r := range f.Requests {
			c.OnEvent(runner.Event{Kind: runner.RequestDone, File: f, Request: r})
		}
	}
	c.OnEvent(runner.Event{Kind: runner.Warning, Message: "careful"})
	c.Summary(run)
	out := buf.String()
	for _, want := range []string{
		"Request 'first' GET http://x/1", "<= response =", `{"a":1}`, "200 OK", "✓ t1", "✗ t2",
		"AssertionError: nope", "Request '#2' GET http://x/2", "✗ Response", "refused",
		"Failed to parse b.http", "WARN: careful", "2 requests completed, 2 have failed tests", "RUN FAILED",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("console lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "\x1b[") {
		t.Error("colour codes with Color=false")
	}

	buf.Reset()
	c = &Console{W: &buf, Color: true}
	c.Summary(&runner.Run{})
	if !strings.Contains(buf.String(), "\x1b[32m") || !strings.Contains(buf.String(), "RUN SUCCESSFUL") {
		t.Errorf("coloured summary: %q", buf.String())
	}
}

func TestNoLogHidesDetails(t *testing.T) {
	ok := &httpexec.Response{Status: 200, StatusText: "OK", Proto: "HTTP/1.1", Body: []byte("secret")}
	var buf bytes.Buffer
	c := &Console{W: &buf, Level: LogVerbose}
	c.OnEvent(runner.Event{Kind: runner.RequestDone, Request: &runner.RequestResult{Response: ok,
		Source: &parser.Request{Directives: parser.Directives{NoLog: true}}}})
	if strings.Contains(buf.String(), "secret") || !strings.Contains(buf.String(), "200 OK") {
		t.Errorf("@no-log output: %q", buf.String())
	}
}

func TestParseLogLevel(t *testing.T) {
	for s, want := range map[string]LogLevel{"BASIC": LogBasic, "headers": LogHeaders, "Verbose": LogVerbose} {
		if got, err := ParseLogLevel(s); err != nil || got != want {
			t.Errorf("%s: %v %v", s, got, err)
		}
	}
	if _, err := ParseLogLevel("x"); err == nil {
		t.Error("want error")
	}
}
