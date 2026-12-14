package runner

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/restcli/restcli/v3/internal/env"
)

type server struct {
	*httptest.Server
	mu   sync.Mutex
	hits []string
}

func newServer(t *testing.T) *server {
	s := &server{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.hits = append(s.hits, r.URL.RawQuery)
		s.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/json":
			_, _ = w.Write([]byte(`{"id":42,"token":"abc"}`))
		default:
			_, _ = w.Write([]byte(`{"path":"` + r.URL.Path + `","query":"` + r.URL.RawQuery + `"}`))
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func td(names ...string) []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = filepath.Join("..", "..", "testdata", "runner", n)
	}
	return out
}

func runFiles(t *testing.T, names ...string) (*Run, []Event, *server) {
	t.Helper()
	srv := newServer(t)
	var events []Event
	r := New(Options{
		Env:     &env.Env{Public: map[string]string{"host": srv.URL}},
		OnEvent: func(e Event) { events = append(events, e) },
	})
	defer r.Close()
	return r.Run(context.Background(), td(names...)), events, srv
}

func names(reqs []*RequestResult) string {
	var s []string
	for _, r := range reqs {
		s = append(s, r.Name)
	}
	return strings.Join(s, ",")
}

func TestGlobalsSharedAcrossFiles(t *testing.T) {
	run, _, _ := runFiles(t, "globals1.http", "globals2.http")
	if !run.Passed() || run.ExitCode() != 0 {
		for _, rq := range run.Requests() {
			t.Logf("%s: %+v transport=%v", rq.Name, rq.Tests(), rq.TransportErr)
		}
		t.Fatalf("run failed")
	}
	if run.Globals["token"] != "abc" {
		t.Errorf("globals = %v", run.Globals)
	}
	if got := names(run.Requests()); got != "set-token,use-token" {
		t.Errorf("order = %s", got)
	}
}

func TestPreRequestVars(t *testing.T) {
	run, _, _ := runFiles(t, "prerequest.http")
	rq := run.Requests()[0]
	if !rq.Passed() {
		t.Fatalf("not passed: %+v %+v", rq.Tests(), rq.PreScripts[0].Result.Err)
	}
	if rq.RequestVars["q"] != "fromPre" || run.Globals["pre"] != true {
		t.Errorf("vars=%v globals=%v", rq.RequestVars, run.Globals)
	}
	if !strings.HasSuffix(rq.URL, "/echo?q=fromPre") {
		t.Errorf("resolved URL = %s", rq.URL)
	}
}

func TestSetNextRequest(t *testing.T) {
	run, events, srv := runFiles(t, "next.http")
	f := run.Files[0]
	if got := names(f.Requests); got != "A,C,D,D,D" {
		t.Fatalf("order = %s", got)
	}
	if got := strings.Join(srv.hits, ","); got != "r=A,r=C,r=D,r=D,r=D" {
		t.Errorf("hits = %s", got)
	}
	if len(f.Warnings) != 1 || !strings.Contains(f.Warnings[0], `"unknown"`) {
		t.Errorf("warnings = %v", f.Warnings)
	}
	var warn int
	for _, e := range events {
		if e.Kind == Warning {
			warn++
		}
	}
	if warn != 1 {
		t.Errorf("warning events = %d", warn)
	}
	if !run.Passed() {
		t.Errorf("unknown setNextRequest must not fail the run")
	}
	if last := f.Requests[4]; !last.HasNextRequest || last.NextRequest != EndRequestName {
		t.Errorf("last next = %q", last.NextRequest)
	}
}

func TestSetNextRequestLoopLimit(t *testing.T) {
	srv := newServer(t)
	r := New(Options{Env: &env.Env{Public: map[string]string{"host": srv.URL}}, MaxSteps: 2})
	defer r.Close()
	f := r.RunFile(context.Background(), td("next.http")[0])
	if f.Err == nil || len(f.Requests) != 2 || f.Passed() {
		t.Errorf("err=%v n=%d", f.Err, len(f.Requests))
	}
}

func TestErrorsContinue(t *testing.T) {
	run, _, srv := runFiles(t, "errors.http", "pass.http")
	if run.ExitCode() != 1 {
		t.Errorf("exit = %d", run.ExitCode())
	}
	reqs := run.Requests()
	if got := names(reqs); got != "throws,pre-syntax,transport,missing-script,failing-test,ok,ok" {
		t.Fatalf("order = %s", got)
	}
	by := map[string]*RequestResult{}
	for _, r := range reqs[:6] {
		by[r.Name] = r
	}

	th := by["throws"]
	if th.Passed() || !th.ResponseHandlerFailed() || th.ResponseScripts[0].Result.Err.Message != "Error: outside boom" {
		t.Errorf("throws: %+v", th.ResponseScripts[0].Result.Err)
	}
	if len(th.Tests()) != 1 || !th.Tests()[0].Passed {
		t.Errorf("throws keeps raw tests: %+v", th.Tests())
	}

	ps := by["pre-syntax"]
	if !ps.PreRequestFailed() || ps.Request != nil || ps.Response != nil || ps.Passed() {
		t.Errorf("pre-syntax: %+v", ps)
	}
	for _, h := range srv.hits {
		if h == "r=pre-syntax" {
			t.Errorf("request with failed pre-script was sent")
		}
	}

	tr := by["transport"]
	if tr.TransportErr == nil || len(tr.ResponseScripts) != 0 || tr.Passed() {
		t.Errorf("transport: err=%v scripts=%d", tr.TransportErr, len(tr.ResponseScripts))
	}

	ms := by["missing-script"]
	if ms.ResponseScripts[0].LoadErr == nil || ms.Passed() || !ms.Sent() {
		t.Errorf("missing-script: %+v", ms.ResponseScripts[0])
	}

	ft := by["failing-test"]
	if ft.Passed() || ft.ResponseHandlerFailed() || ft.Tests()[0].Message != "AssertionError: nope" {
		t.Errorf("failing-test: %+v", ft.Tests())
	}

	if !by["ok"].Passed() || !reqs[6].Passed() || !run.Files[1].Passed() {
		t.Errorf("later requests must run and pass")
	}
}

func TestExitCodeAllPassed(t *testing.T) {
	run, _, _ := runFiles(t, "pass.http")
	if run.ExitCode() != 0 {
		t.Errorf("exit = %d", run.ExitCode())
	}
}

func TestParseErrorAndMissingFile(t *testing.T) {
	run, _, _ := runFiles(t, "nope.http", "pass.http")
	if run.Files[0].ParseErr == nil || run.ExitCode() != 1 {
		t.Errorf("missing file must fail the run")
	}
	if !run.Files[1].Passed() {
		t.Errorf("later file must still run")
	}
}

func TestEvents(t *testing.T) {
	_, events, _ := runFiles(t, "globals1.http", "pass.http")
	var kinds []EventKind
	for _, e := range events {
		kinds = append(kinds, e.Kind)
	}
	want := []EventKind{FileStart, RequestStart, RequestDone, FileDone, FileStart, RequestStart, RequestDone, FileDone}
	if len(kinds) != len(want) {
		t.Fatalf("kinds = %v", kinds)
	}
	for i := range want {
		if kinds[i] != want[i] {
			t.Fatalf("kinds = %v", kinds)
		}
	}
	if done := events[2].Request; done.Response == nil || done.Duration <= 0 {
		t.Errorf("RequestDone carries response: %+v", done)
	}
}
