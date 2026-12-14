package golden

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/restcli/restcli/v3/golden/cases"
	"github.com/restcli/restcli/v3/golden/mock"
	"github.com/restcli/restcli/v3/golden/normalize"
)

// KnownDiff is golden/cases/<name>/known-diff.json: intentional differences
// between restcli and the recorded ijhttp snapshot (each with a reason; also
// documented in docs/ijhttp-notes.md).
type KnownDiff struct {
	Tests []TestDiff `json:"tests"`
}

// TestDiff relaxes the comparison of one testcase.
type TestDiff struct {
	Request string `json:"request"` // classname, e.g. "http.no_cookie_jar"
	Test    string `json:"test"`    // testcase name
	// Compare: "kind" compares only the error class of the failure message (the
	// text before the first ':'), "passed" compares only pass/fail, "ignore"
	// skips the testcase's result (it must still exist on both sides).
	Compare string `json:"compare"`
	Reason  string `json:"reason"`
}

func loadKnownDiff(dir string) (map[[2]string]TestDiff, error) {
	out := map[[2]string]TestDiff{}
	data, err := os.ReadFile(filepath.Join(dir, "known-diff.json"))
	if os.IsNotExist(err) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	var kd KnownDiff
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&kd); err != nil {
		return nil, fmt.Errorf("known-diff.json: %w", err)
	}
	for _, d := range kd.Tests {
		switch d.Compare {
		case "kind", "passed", "ignore":
		default:
			return nil, fmt.Errorf("known-diff.json: %s/%s: unknown compare %q", d.Request, d.Test, d.Compare)
		}
		if strings.TrimSpace(d.Reason) == "" {
			return nil, fmt.Errorf("known-diff.json: %s/%s: reason is required", d.Request, d.Test)
		}
		out[[2]string{d.Request, d.Test}] = d
	}
	return out, nil
}

func buildRestcli(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "restcli")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	cmd := exec.Command("go", "build", "-o", bin, "../cmd/restcli")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}

// TestGolden runs restcli on every case against the in-process mock server and
// compares the normalised result with golden/snapshots/<case>.{json,xml}
// (recorded from ijhttp by `make golden-record`).
func TestGolden(t *testing.T) {
	if testing.Short() {
		t.Skip("golden: skipped in -short mode")
	}
	addr := os.Getenv("GOLDEN_ADDR")
	if addr == "" {
		addr = "127.0.0.1:18080"
	}
	srv, err := mock.Start(addr)
	if err != nil {
		t.Fatalf("mock server on %s: %v (set GOLDEN_ADDR to use another address)", addr, err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	base := "http://" + addr

	bin := buildRestcli(t)
	list, err := cases.List("cases")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) == 0 {
		t.Fatal("no golden cases")
	}
	for _, c := range list {
		t.Run(c.Name, func(t *testing.T) {
			t.Parallel()
			runCase(t, bin, base, c)
		})
	}
}

func runCase(t *testing.T, bin, base string, c cases.Case) {
	wantJSON, err := os.ReadFile(filepath.Join("snapshots", c.Name+".json"))
	if err != nil {
		t.Fatalf("snapshot missing (run `make golden-record`): %v", err)
	}
	want, err := normalize.UnmarshalSnapshot(wantJSON)
	if err != nil {
		t.Fatal(err)
	}
	known, err := loadKnownDiff(c.Dir)
	if err != nil {
		t.Fatal(err)
	}

	for k := range known {
		if !hasTest(want, k[0], k[1]) {
			t.Errorf("known-diff.json: %s/%q not in the snapshot (stale entry?)", k[0], k[1])
		}
	}

	reportDir := filepath.Join(t.TempDir(), "report")
	args := append([]string{"--report=" + reportDir, "-V", "base=" + base}, c.Args...)
	cmd := exec.Command(bin, args...)
	cmd.Dir = c.Dir
	cmd.Env = append(os.Environ(), "NO_COLOR=1")
	out, err := cmd.CombinedOutput()
	code := 0
	var ee *exec.ExitError
	switch {
	case errors.As(err, &ee):
		code = ee.ExitCode()
	case err != nil:
		t.Fatalf("run restcli: %v\n%s", err, out)
	}
	junit, err := os.ReadFile(filepath.Join(reportDir, "report.xml"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	got, gotXML, err := normalize.Build(c.Name, junit, code, normalize.Options{
		Dirs: []string{c.Dir}, BaseURLs: []string{base},
	})
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	var diffs []string
	diffs = append(diffs, compareSnapshots(want, got, known)...)
	if wantXML, err := os.ReadFile(filepath.Join("snapshots", c.Name+".xml")); err == nil {
		diffs = append(diffs, compareJUnit(wantXML, gotXML, known)...)
	}
	if len(diffs) > 0 {
		gotPretty, _ := normalize.MarshalSnapshot(got)
		t.Errorf("%d difference(s) from ijhttp snapshot golden/snapshots/%s.json:\n  %s\n\nrestcli output:\n%s\nrestcli snapshot:\n%s",
			len(diffs), c.Name, strings.Join(diffs, "\n  "), out, gotPretty)
	}
}

func hasTest(s *normalize.Snapshot, request, test string) bool {
	for _, r := range s.Requests {
		for _, t := range r.Tests {
			if r.Name == request && t.Name == test {
				return true
			}
		}
	}
	return false
}

// errorKind is the error class of a failure message ("SyntaxError: …" → "SyntaxError").
func errorKind(msg string) string {
	k, _, _ := strings.Cut(msg, ":")
	return strings.TrimSpace(k)
}

// ignoredFailures counts failed testcases marked "ignore" in s.
func ignoredFailures(s *normalize.Snapshot, known map[[2]string]TestDiff) int {
	n := 0
	for _, r := range s.Requests {
		for _, t := range r.Tests {
			if kd, ok := known[[2]string{r.Name, t.Name}]; ok && kd.Compare == "ignore" && !t.Passed {
				n++
			}
		}
	}
	return n
}

func failures(s *normalize.Snapshot) int {
	n := 0
	for _, r := range s.Requests {
		for _, t := range r.Tests {
			if !t.Passed {
				n++
			}
		}
	}
	return n
}

func compareSnapshots(want, got *normalize.Snapshot, known map[[2]string]TestDiff) []string {
	var d []string
	wantExit := want.ExitCode
	if wi, gi := ignoredFailures(want, known), ignoredFailures(got, known); wi != gi && wantExit <= 1 {
		// An ignored testcase decides the exit code: recompute it as if ijhttp
		// had restcli's result for the ignored testcases.
		wantExit = 0
		if failures(want)-wi+gi > 0 {
			wantExit = 1
		}
	}
	if wantExit != got.ExitCode {
		d = append(d, fmt.Sprintf("exit code: ijhttp %d (adjusted for known diffs: %d), restcli %d", want.ExitCode, wantExit, got.ExitCode))
	}
	order := func(s *normalize.Snapshot) []string {
		var o []string
		for _, r := range s.Requests {
			o = append(o, r.File+"/"+r.Name)
		}
		return o
	}
	if wo, go_ := order(want), order(got); !reflect.DeepEqual(wo, go_) {
		d = append(d, fmt.Sprintf("request order:\n    ijhttp:  %v\n    restcli: %v", wo, go_))
	}
	n := min(len(want.Requests), len(got.Requests))
	for i := 0; i < n; i++ {
		wr, gr := want.Requests[i], got.Requests[i]
		if wr.Name != gr.Name {
			continue // already reported by the order check
		}
		d = append(d, compareTests(wr, gr, known)...)
	}
	d = append(d, compareGlobals(want.Globals, got.Globals)...)
	return d
}

func compareTests(wr, gr normalize.Request, known map[[2]string]TestDiff) []string {
	var d []string
	where := wr.File + "/" + wr.Name
	names := func(r normalize.Request) []string {
		var o []string
		for _, t := range r.Tests {
			if !strings.HasPrefix(t.Name, normalize.GlobalPrefix) {
				o = append(o, t.Name)
			}
		}
		return o
	}
	if wn, gn := names(wr), names(gr); !reflect.DeepEqual(wn, gn) {
		d = append(d, fmt.Sprintf("%s: testcases:\n    ijhttp:  %q\n    restcli: %q", where, wn, gn))
	}
	gotByName := map[string]normalize.Test{}
	for _, t := range gr.Tests {
		gotByName[t.Name] = t
	}
	for _, wt := range wr.Tests {
		if strings.HasPrefix(wt.Name, normalize.GlobalPrefix) {
			continue // compared as parsed JSON by compareGlobals
		}
		gt, ok := gotByName[wt.Name]
		if !ok {
			continue
		}
		kd, relaxed := known[[2]string{wr.Name, wt.Name}]
		if relaxed && kd.Compare == "ignore" {
			continue
		}
		if wt.Passed != gt.Passed {
			d = append(d, fmt.Sprintf("%s: %q: ijhttp passed=%v, restcli passed=%v (restcli message: %q)",
				where, wt.Name, wt.Passed, gt.Passed, gt.Message))
			continue
		}
		wm, gm := wt.Message, gt.Message
		if relaxed {
			switch kd.Compare {
			case "passed":
				continue
			case "kind":
				wm, gm = errorKind(wm), errorKind(gm)
			}
		}
		if wm != gm {
			d = append(d, fmt.Sprintf("%s: %q: message:\n    ijhttp:  %q\n    restcli: %q", where, wt.Name, wm, gm))
		}
	}
	return d
}

func compareGlobals(want, got map[string]string) []string {
	var d []string
	keys := map[string]bool{}
	for k := range want {
		keys[k] = true
	}
	for k := range got {
		keys[k] = true
	}
	var sorted []string
	for k := range keys {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)
	for _, k := range sorted {
		wv, wok := want[k]
		gv, gok := got[k]
		switch {
		case !wok:
			d = append(d, fmt.Sprintf("global %q: only in restcli (%s)", k, gv))
		case !gok:
			d = append(d, fmt.Sprintf("global %q: missing in restcli (ijhttp %s)", k, wv))
		case !jsonEqual(wv, gv):
			d = append(d, fmt.Sprintf("global %q:\n    ijhttp:  %s\n    restcli: %s", k, wv, gv))
		}
	}
	return d
}

func jsonEqual(a, b string) bool {
	if a == b {
		return true
	}
	var va, vb any
	if json.Unmarshal([]byte(a), &va) != nil || json.Unmarshal([]byte(b), &vb) != nil {
		return false
	}
	return reflect.DeepEqual(va, vb)
}

// compareJUnit compares the normalised JUnit structure: suites (name, counts)
// and per testcase classname, name and failure type. Names and messages are
// already covered by compareSnapshots.
func compareJUnit(wantXML, gotXML []byte, known map[[2]string]TestDiff) []string {
	if len(gotXML) == 0 {
		return []string{"JUnit: restcli wrote no report"}
	}
	w, err := normalize.ParseJUnit(wantXML)
	if err != nil {
		return []string{"JUnit snapshot: " + err.Error()}
	}
	g, err := normalize.ParseJUnit(gotXML)
	if err != nil {
		return []string{"JUnit restcli: " + err.Error()}
	}
	var d []string
	if w.Name != g.Name || w.Tests != g.Tests {
		d = append(d, fmt.Sprintf("JUnit <testsuites>: ijhttp name=%q tests=%d, restcli name=%q tests=%d", w.Name, w.Tests, g.Name, g.Tests))
	}
	if len(w.Suites) != len(g.Suites) {
		return append(d, fmt.Sprintf("JUnit: ijhttp %d suites, restcli %d", len(w.Suites), len(g.Suites)))
	}
	ignored := func(cs []normalize.Case) int {
		n := 0
		for _, c := range cs {
			if kd, ok := known[[2]string{c.Classname, c.Name}]; ok && kd.Compare == "ignore" && c.Failure != nil {
				n++
			}
		}
		return n
	}
	for i := range w.Suites {
		ws, gs := w.Suites[i], g.Suites[i]
		wantFailures := ws.Failures - ignored(ws.Cases) + ignored(gs.Cases)
		if ws.Name != gs.Name || ws.Tests != gs.Tests || ws.Errors != gs.Errors || ws.Skip != gs.Skip ||
			wantFailures != gs.Failures {
			d = append(d, fmt.Sprintf("JUnit <testsuite>: ijhttp name=%q tests=%d failures=%d errors=%d skip=%d, restcli name=%q tests=%d failures=%d errors=%d skip=%d",
				ws.Name, ws.Tests, ws.Failures, ws.Errors, ws.Skip, gs.Name, gs.Tests, gs.Failures, gs.Errors, gs.Skip))
		}
		if len(ws.Cases) != len(gs.Cases) {
			continue // reported by compareTests
		}
		for j := range ws.Cases {
			wc, gc := ws.Cases[j], gs.Cases[j]
			if strings.HasPrefix(wc.Name, normalize.GlobalPrefix) && strings.HasPrefix(gc.Name, normalize.GlobalPrefix) {
				continue // global values are compared as parsed JSON
			}
			wt, gt := "", ""
			if wc.Failure != nil {
				wt = wc.Failure.Type
			}
			if gc.Failure != nil {
				gt = gc.Failure.Type
			}
			if kd, ok := known[[2]string{wc.Classname, wc.Name}]; ok && kd.Compare == "ignore" {
				wt, gt = "", ""
			}
			if wc.Classname != gc.Classname || wc.Name != gc.Name || wt != gt {
				d = append(d, fmt.Sprintf("JUnit %s testcase %d: ijhttp %s/%q failure=%q, restcli %s/%q failure=%q",
					ws.Name, j, wc.Classname, wc.Name, wt, gc.Classname, gc.Name, gt))
			}
		}
	}
	return d
}
