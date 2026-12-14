package main

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/restcli/restcli/v3/internal/report"
)

// buildBinary compiles the CLI once per test binary run.
func buildBinary(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("e2e: skipped in -short mode")
	}
	bin := filepath.Join(t.TempDir(), "restcli")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	cmd := exec.Command("go", "build", "-ldflags", "-X main.version=9.9.9", "-o", bin, ".")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}

func mockServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s, ok := strings.CutPrefix(r.URL.Path, "/status/"); ok {
			code, _ := strconv.Atoi(s)
			w.WriteHeader(code)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": 42, "token": r.Header.Get("X-Token"), "query": r.URL.RawQuery,
		})
	}))
	t.Cleanup(srv.Close)
	return srv
}

type caseKey struct{ class, name string }

func TestEndToEnd(t *testing.T) {
	bin := buildBinary(t)
	srv := mockServer(t)
	td, err := filepath.Abs(filepath.Join("..", "..", "testdata", "cli"))
	if err != nil {
		t.Fatal(err)
	}
	reportDir := filepath.Join(t.TempDir(), "out", "reports")

	// -e without -v/-p: env files are discovered next to the first file.
	cmd := exec.Command(bin, "-e", "dev", "-V", "host="+srv.URL, "--no-progress",
		filepath.Join(td, "e2e.http"), "--report", reportDir, filepath.Join(td, "second.http"))
	cmd.Env = append(os.Environ(), "NO_COLOR=1")
	out, err := cmd.CombinedOutput()
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 1 {
		t.Fatalf("exit = %v, want 1\n%s", err, out)
	}
	for _, want := range []string{
		"Request 'first' GET " + srv.URL + "/json",
		"Request 'named item' POST",
		"Request '#3' GET " + srv.URL + "/status/404",
		"✓ status ok", "✗ fails", "AssertionError: nope", "✗ Response Handler", "Error: outside boom",
		"4 requests completed, 2 have failed tests", "RUN FAILED",
	} {
		if !strings.Contains(string(out), want) {
			t.Errorf("output lacks %q\n%s", want, out)
		}
	}
	if strings.Contains(string(out), "\x1b[") {
		t.Errorf("colour codes with NO_COLOR set:\n%s", out)
	}

	raw, err := os.ReadFile(filepath.Join(reportDir, "report.xml"))
	if err != nil {
		t.Fatalf("report: %v\n%s", err, out)
	}
	var got report.JUnitSuites
	if err := xml.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Name != "IntelliJ IDEA HTTP Client" || got.Tests != 14 || len(got.Suites) != 2 {
		t.Fatalf("testsuites = %q tests=%d suites=%d\n%s", got.Name, got.Tests, len(got.Suites), raw)
	}
	type tc struct {
		key    caseKey
		failed bool
	}
	want := map[string][]tc{
		"e2e": {
			{caseKey{"http.first", "Response"}, false},
			{caseKey{"http.first", "status ok"}, false},
			{caseKey{"http.first", "token sent"}, false},
			{caseKey{"http.first", "fails"}, true},
			{caseKey{"http.first", "Response Handler"}, false},
			{caseKey{"http.named_item", "Response"}, false},
			{caseKey{"http.named_item", "Response Handler"}, true},
			{caseKey{"http._3", "Pre-request Handler"}, false},
			{caseKey{"http._3", "Response"}, false},
			{caseKey{"http._3", "got 404"}, false},
			{caseKey{"http._3", "Response Handler"}, false},
		},
		"second": {
			{caseKey{"http._1", "Response"}, false},
			{caseKey{"http._1", "global shared"}, false},
			{caseKey{"http._1", "Response Handler"}, false},
		},
	}
	for _, s := range got.Suites {
		w := want[s.Name]
		if len(s.Cases) != len(w) || s.Tests != len(w) {
			t.Errorf("suite %s: %d cases (tests=%d), want %d\n%s", s.Name, len(s.Cases), s.Tests, len(w), raw)
			continue
		}
		failures := 0
		for i, c := range s.Cases {
			if (caseKey{c.Classname, c.Name}) != w[i].key || (c.Failure != nil) != w[i].failed {
				t.Errorf("suite %s case %d = %s/%s failed=%v, want %+v", s.Name, i, c.Classname, c.Name, c.Failure != nil, w[i])
			}
			if c.Failure != nil {
				failures++
			}
		}
		if s.Failures != failures || s.Errors != 0 || s.Skip != 0 {
			t.Errorf("suite %s failures=%d errors=%d skip=%d, want %d/0/0", s.Name, s.Failures, s.Errors, s.Skip, failures)
		}
	}
}

func TestEndToEndPassAndUsage(t *testing.T) {
	bin := buildBinary(t)
	srv := mockServer(t)
	td := filepath.Join("..", "..", "testdata", "cli")

	out, err := exec.Command(bin, "-V", "host="+srv.URL, filepath.Join(td, "pass.http")).CombinedOutput()
	if err != nil {
		t.Fatalf("pass run: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "RUN SUCCESSFUL") {
		t.Errorf("output:\n%s", out)
	}

	out, err = exec.Command(bin, "--version").CombinedOutput()
	if err != nil || string(out) != "restcli 9.9.9\n" {
		t.Errorf("--version = %q, %v", out, err)
	}

	for _, args := range [][]string{{}, {"--bogus", "a.http"}, {"-L", "LOUD", "a.http"}} {
		err := exec.Command(bin, args...).Run()
		var ee *exec.ExitError
		if !errors.As(err, &ee) || ee.ExitCode() != 2 {
			t.Errorf("%v: exit = %v, want 2", args, err)
		}
	}
}

// TestEndToEndSetNextRequest drives client.setNextRequest (restcli-only, not in
// the ijhttp golden tests) through the CLI: jump forward, unknown name (warning,
// continue in order), self-loop and _END_.
func TestEndToEndSetNextRequest(t *testing.T) {
	bin := buildBinary(t)
	srv := mockServer(t)
	reportDir := filepath.Join(t.TempDir(), "rep")
	cmd := exec.Command(bin, "-V", "host="+srv.URL, "--report", reportDir,
		filepath.Join("..", "..", "testdata", "runner", "next.http"))
	cmd.Env = append(os.Environ(), "NO_COLOR=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("exit = %v, want 0\n%s", err, out)
	}
	for _, want := range []string{"unknown", "5 requests completed, 0 have failed tests", "RUN SUCCESSFUL"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("output lacks %q\n%s", want, out)
		}
	}
	if strings.Contains(string(out), "'B'") || strings.Contains(string(out), "'E'") {
		t.Errorf("B or E executed:\n%s", out)
	}
	raw, err := os.ReadFile(filepath.Join(reportDir, "report.xml"))
	if err != nil {
		t.Fatal(err)
	}
	var got report.JUnitSuites
	if err := xml.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, c := range got.Suites[0].Cases {
		if c.Name == "Response" {
			order = append(order, c.Classname)
		}
	}
	if strings.Join(order, ",") != "http.A,http.C,http.D,http.D,http.D" {
		t.Errorf("request order = %v\n%s", order, raw)
	}
}
