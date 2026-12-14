package script

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/dop251/goja"
	jsparser "github.com/dop251/goja/parser"

	"github.com/restcli/restcli/v3/internal/env"
	"github.com/restcli/restcli/v3/internal/httpexec"
	"github.com/restcli/restcli/v3/internal/parser"
)

// DefaultTimeout is the per-script time limit.
const DefaultTimeout = 5 * time.Second

// Engine runs pre-request and response-handler scripts. Every call uses a fresh
// goja VM; only the Go-side stores (globals, request variables) carry state.
type Engine struct {
	// Timeout limits one script run, including draining the promise job queue.
	// Zero means DefaultTimeout; negative disables the limit.
	Timeout time.Duration
}

// New returns an Engine with the default timeout.
func New() *Engine { return &Engine{Timeout: DefaultTimeout} }

// Source is a script plus the location used for error messages.
type Source struct {
	Code string
	// File is the path reported in errors (the .http file for inline scripts,
	// the .js file for external ones).
	File string
	// Line is the 1-based line of File where the first line of Code sits.
	Line int
}

// FromScript turns a parsed script into a Source. Inline scripts keep their
// position in httpFile; external scripts are read from disk.
func FromScript(s parser.Script, httpFile string) (Source, error) {
	if s.IsFile() {
		b, err := os.ReadFile(s.Path)
		if err != nil {
			return Source{}, fmt.Errorf("read script %s: %w", s.Path, err)
		}
		return Source{Code: string(b), File: s.Path, Line: 1}, nil
	}
	return Source{Code: s.Inline, File: httpFile, Line: s.Line}, nil
}

// Test is the outcome of one `client.test`.
type Test struct {
	Name   string
	Passed bool
	// Message is the failure as ijhttp prints it: `AssertionError: msg`,
	// `Error: msg`, or String(thrown value). Empty when passed.
	Message string
	// File/Line locate the failure in the script source (0 if unknown).
	File string
	Line int
	// Logs are the `client.log` lines written while the test function ran.
	Logs []string
}

// ErrorKind classifies a script error.
type ErrorKind int

const (
	// ErrSyntax: the script does not compile.
	ErrSyntax ErrorKind = iota + 1
	// ErrException: an exception escaped the script (outside client.test),
	// including an unhandled promise rejection.
	ErrException
	// ErrTimeout: the script exceeded Engine.Timeout.
	ErrTimeout
)

func (k ErrorKind) String() string {
	switch k {
	case ErrSyntax:
		return "syntax"
	case ErrException:
		return "exception"
	case ErrTimeout:
		return "timeout"
	}
	return "unknown"
}

// Error is a script failure outside client.test.
type Error struct {
	Kind ErrorKind
	// Message is e.g. `SyntaxError: Unexpected token`, `Error: boom`,
	// `AssertionError: msg`, `script timed out after 5s`.
	Message string
	// File/Line locate the error (Line is a line of File, i.e. of the .http
	// file for inline scripts); 0 if unknown.
	File string
	Line int
	// Stack is the JS stack trace, if any.
	Stack string
}

func (e *Error) Error() string {
	if e.Line > 0 {
		return fmt.Sprintf("%s:%d: %s", e.File, e.Line, e.Message)
	}
	return e.Message
}

// Result is everything a script run produced.
type Result struct {
	// Tests in execution order (async tests appear when they ran).
	Tests []Test
	// Logs are all `client.log` lines of the script, in order (test logs
	// included).
	Logs []string
	// Err is set on syntax error, uncaught exception or timeout. Tests recorded
	// before the error are kept (ijhttp drops them from its report; see notes).
	Err *Error
	// NextRequest is the argument of the last `client.setNextRequest` call
	// (restcli extension); HasNextRequest reports whether it was called.
	NextRequest    string
	HasNextRequest bool
	// RequestVars are the `request.variables.set` values of a pre-request
	// script (also written to the store passed in), JSON-able.
	RequestVars map[string]any
}

// Failed reports whether the script errored or any test failed.
func (r *Result) Failed() bool {
	if r.Err != nil {
		return true
	}
	for _, t := range r.Tests {
		if !t.Passed {
			return true
		}
	}
	return false
}

// RunResponseHandler runs a `> {% %}` script with `client` and `response`.
func (e *Engine) RunResponseHandler(src Source, resp *httpexec.Response, globals *Store) *Result {
	return e.run(src, globals, func(s *session) {
		s.installClient(true)
		s.installResponse(resp)
	})
}

// RunPreRequest runs a `< {% %}` script with `client` and `request`
// (`request.variables` backed by vars, `request.environment` by environ).
func (e *Engine) RunPreRequest(src Source, vars *Store, environ env.Source, globals *Store) *Result {
	return e.run(src, globals, func(s *session) {
		s.installClient(false)
		s.installRequest(vars, environ)
	})
}

var errTimeout = errors.New("timeout")

func (e *Engine) run(src Source, globals *Store, install func(*session)) *Result {
	if globals == nil {
		globals = NewStore()
	}
	res := &Result{}
	vm := newVM()
	s := newSession(vm, src, res, globals)
	install(s)

	line := src.Line
	if line < 1 {
		line = 1
	}
	// Pad so goja's line numbers are lines of src.File.
	code := strings.Repeat("\n", line-1) + src.Code
	prg, err := compile(src.File, code)
	if err != nil {
		res.Err = syntaxError(err, src.File)
		return res
	}

	timeout := e.Timeout
	if timeout == 0 {
		timeout = DefaultTimeout
	}
	if timeout > 0 {
		timer := time.AfterFunc(timeout, func() { vm.Interrupt(errTimeout) })
		defer timer.Stop()
	}

	// RunProgram drains the promise job queue before returning.
	_, err = vm.RunProgram(prg)
	s.flushGlobals()
	switch {
	case err == nil:
		if v, ok := s.firstUnhandledRejection(); ok {
			res.Err = &Error{Kind: ErrException, Message: "Uncaught (in promise) " + valueString(v), File: src.File}
			s.locate(res.Err, v)
		}
	default:
		res.Err = s.classify(err, timeout)
	}
	return res
}

// compile parses with goja's parser directly (goja.Compile drops the
// position of parse errors) and compiles the AST.
func compile(name, code string) (*goja.Program, error) {
	ast, err := jsparser.ParseFile(nil, name, code, 0)
	if err != nil {
		return nil, err
	}
	return goja.CompileAST(ast, false)
}

func syntaxError(err error, file string) *Error {
	out := &Error{Kind: ErrSyntax, Message: err.Error(), File: file}
	var list jsparser.ErrorList
	var se *goja.CompilerSyntaxError
	if errors.As(err, &list) && len(list) > 0 {
		out.Message = "SyntaxError: " + list[0].Message
		out.Line = list[0].Position.Line
	} else if errors.As(err, &se) {
		out.Message = "SyntaxError: " + se.Message
		if se.File != nil {
			out.Line = se.File.Position(se.Offset).Line
		}
	}
	return out
}

func (s *session) classify(err error, timeout time.Duration) *Error {
	var ie *goja.InterruptedError
	if errors.As(err, &ie) {
		out := &Error{Kind: ErrTimeout, Message: fmt.Sprintf("script timed out after %s", timeout), File: s.src.File}
		s.locateStack(out, ie.Stack())
		return out
	}
	var ex *goja.Exception
	if errors.As(err, &ex) {
		out := &Error{Kind: ErrException, File: s.src.File, Stack: stackString(ex.Stack())}
		if ex.Value() != nil {
			out.Message = valueString(ex.Value())
		} else {
			out.Message = ex.Error()
		}
		s.locateStack(out, ex.Stack())
		return out
	}
	return &Error{Kind: ErrException, Message: err.Error(), File: s.src.File}
}

// locateStack sets out.Line from the first frame inside the script.
func (s *session) locateStack(out *Error, stack []goja.StackFrame) {
	if l := s.frameLine(stack); l > 0 {
		out.Line = l
	}
}

func (s *session) frameLine(stack []goja.StackFrame) int {
	for i := range stack {
		f := &stack[i]
		if f.SrcName() == s.src.File {
			if p := f.Position(); p.Line > 0 {
				return p.Line
			}
		}
	}
	return 0
}

// locate best-effort extracts a line from an Error object's stack property.
func (s *session) locate(out *Error, v goja.Value) {
	obj, ok := v.(*goja.Object)
	if !ok {
		return
	}
	st := obj.Get("stack")
	if st == nil || goja.IsUndefined(st) {
		return
	}
	out.Stack = st.String()
	prefix := s.src.File + ":"
	for _, ln := range strings.Split(out.Stack, "\n") {
		i := strings.Index(ln, prefix)
		if i < 0 {
			continue
		}
		var l int
		if _, err := fmt.Sscanf(ln[i+len(prefix):], "%d", &l); err == nil && l > 0 {
			out.Line = l
			return
		}
	}
}

func stackString(stack []goja.StackFrame) string {
	var sb strings.Builder
	for i := range stack {
		f := &stack[i]
		if f.SrcName() == "" && f.FuncName() == "" {
			continue
		}
		sb.WriteString("  at ")
		if n := f.FuncName(); n != "" {
			sb.WriteString(n)
			sb.WriteString(" ")
		}
		p := f.Position()
		fmt.Fprintf(&sb, "(%s:%d)\n", f.SrcName(), p.Line)
	}
	return sb.String()
}
