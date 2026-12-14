package runner

import (
	"time"

	"github.com/restcli/restcli/v3/internal/env"
	"github.com/restcli/restcli/v3/internal/httpexec"
	"github.com/restcli/restcli/v3/internal/parser"
	"github.com/restcli/restcli/v3/internal/script"
)

// Run is the outcome of one run over all .http files. It keeps raw data only;
// the reporter (M6) decides how to render it (console, ijhttp-shaped JUnit).
type Run struct {
	Files []*FileResult
	// Globals is a snapshot of client.global after the last request.
	Globals  map[string]any
	Start    time.Time
	Duration time.Duration
}

// Passed reports whether every file parsed and every request passed.
func (r *Run) Passed() bool {
	for _, f := range r.Files {
		if !f.Passed() {
			return false
		}
	}
	return true
}

// ExitCode follows ijhttp: 0 when everything passed, 1 when any test, handler,
// request or file failed.
func (r *Run) ExitCode() int {
	if r.Passed() {
		return 0
	}
	return 1
}

// Requests returns every executed request of every file, in execution order.
func (r *Run) Requests() []*RequestResult {
	var out []*RequestResult
	for _, f := range r.Files {
		out = append(out, f.Requests...)
	}
	return out
}

// FileResult is the outcome of one .http file.
type FileResult struct {
	// Path is the path as given to the runner; File is the parsed file (nil when
	// ParseErr is set).
	Path string
	File *parser.File
	// ParseErr is set when the file could not be read or parsed; no request of
	// the file ran.
	ParseErr error
	// Requests in execution order. With setNextRequest a request may appear more
	// than once or not at all.
	Requests []*RequestResult
	// Err is a file-level failure that stopped execution early (step limit
	// exceeded, context cancelled). Requests run before it are kept.
	Err error
	// Warnings are non-fatal notes (e.g. setNextRequest to an unknown name).
	Warnings []string
	Start    time.Time
	Duration time.Duration
}

// Passed reports whether the file parsed, was not aborted and all requests passed.
func (f *FileResult) Passed() bool {
	if f.ParseErr != nil || f.Err != nil {
		return false
	}
	for _, r := range f.Requests {
		if !r.Passed() {
			return false
		}
	}
	return true
}

// RequestResult is the outcome of one executed request.
type RequestResult struct {
	// Index is the position of the request in its file (0-based).
	Index int
	// Name is the parsed request name (`# @name` or `### title`; may be "").
	Name string
	// Method and URL are the resolved values when resolution succeeded,
	// otherwise the raw parsed ones.
	Method string
	URL    string
	Line   int
	// Source is the parsed request.
	Source *parser.Request

	// PreScripts are the `< {% %}` runs, in order. Execution stops at the
	// first failing one.
	PreScripts []*ScriptRun
	// RequestVars snapshots request.variables after the pre-request scripts.
	RequestVars map[string]any

	// Request is the resolved request (nil when a pre-request script or
	// resolution failed).
	Request *env.Request
	// ResolveErr is set when variable resolution failed (e.g. body file missing).
	ResolveErr error

	// Response is nil when the request was not sent or the transport failed.
	Response *httpexec.Response
	// TransportErr is set when sending failed (invalid URL, timeout, TLS ...).
	// Response handlers are skipped in that case.
	TransportErr error

	// ResponseScripts are the `> {% %}` runs, in order.
	ResponseScripts []*ScriptRun

	// NextRequest is the effective client.setNextRequest target (last call of
	// the last handler that called it); HasNextRequest whether any did.
	NextRequest    string
	HasNextRequest bool

	Start    time.Time
	Duration time.Duration
}

// Sent reports whether an HTTP response was received.
func (r *RequestResult) Sent() bool { return r.Response != nil }

// PreRequestFailed reports whether a pre-request script failed to load or errored.
func (r *RequestResult) PreRequestFailed() bool { return anyFailed(r.PreScripts, false) }

// ResponseHandlerFailed reports whether a response handler failed to load or
// errored outside client.test (tests are not considered).
func (r *RequestResult) ResponseHandlerFailed() bool { return anyFailed(r.ResponseScripts, false) }

// Tests returns all client.test results of the response handlers, in order.
func (r *RequestResult) Tests() []script.Test {
	var out []script.Test
	for _, s := range r.ResponseScripts {
		if s.Result != nil {
			out = append(out, s.Result.Tests...)
		}
	}
	return out
}

// Passed reports whether the request ran without any error and all tests passed.
func (r *RequestResult) Passed() bool {
	if r.ResolveErr != nil || r.TransportErr != nil || r.Response == nil {
		return false
	}
	return !anyFailed(r.PreScripts, true) && !anyFailed(r.ResponseScripts, true)
}

// ScriptRun is one pre-request or response-handler script execution.
type ScriptRun struct {
	// Script is the parsed script; Source the loaded code (zero if LoadErr).
	Script parser.Script
	Source script.Source
	// LoadErr is set when an external script file could not be read; the
	// script did not run.
	LoadErr error
	// Result is nil when LoadErr is set.
	Result *script.Result
}

// Failed reports a load error, a script error, or (when withTests) a failed test.
func (s *ScriptRun) Failed(withTests bool) bool {
	if s.LoadErr != nil {
		return true
	}
	if s.Result == nil {
		return false
	}
	if s.Result.Err != nil {
		return true
	}
	return withTests && s.Result.Failed()
}

func anyFailed(runs []*ScriptRun, withTests bool) bool {
	for _, s := range runs {
		if s.Failed(withTests) {
			return true
		}
	}
	return false
}
