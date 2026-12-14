package report

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/restcli/restcli/v3/internal/runner"
	"github.com/restcli/restcli/v3/internal/script"
)

// Pseudo test-case names ijhttp adds for every request.
const (
	CasePreRequest      = "Pre-request Handler"
	CaseResponse        = "Response"
	CaseResponseHandler = "Response Handler"
)

// Case is one reported test case of a request, shaped like ijhttp's JUnit
// report: optional "Pre-request Handler", "Response", the client.test results,
// then "Response Handler".
type Case struct {
	Name     string
	Failed   bool
	Message  string
	Duration time.Duration
	// Pseudo is true for the ijhttp pseudo cases (handlers / response).
	Pseudo bool
}

// RequestName is the display name of a request: its name, or `#<n>` (1-based
// position in the file) like ijhttp.
func RequestName(r *runner.RequestResult) string {
	if r.Name != "" {
		return r.Name
	}
	return fmt.Sprintf("#%d", r.Index+1)
}

// Classname is the JUnit classname ijhttp uses: `http.` + the request name with
// every character outside [A-Za-z0-9_-] replaced by `_`.
func Classname(r *runner.RequestResult) string { return "http." + sanitize(RequestName(r)) }

func sanitize(s string) string {
	var sb strings.Builder
	for _, c := range s {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '_', c == '-':
			sb.WriteRune(c)
		default:
			sb.WriteByte('_')
		}
	}
	return sb.String()
}

// SuiteName is the JUnit testsuite name of a file: base name without the last
// extension (`sub/a.b.http` → `a.b`).
func SuiteName(path string) string {
	b := filepath.Base(path)
	return strings.TrimSuffix(b, filepath.Ext(b))
}

// Cases returns the reported cases of a request, applying ijhttp's rules:
//   - "Pre-request Handler" only when the request has pre-request scripts
//     (restcli: a failed one means the request was not sent, nothing follows);
//   - "Response" fails on resolve/transport errors (nothing follows);
//   - client.test results, de-duplicated by name (first position, failed if
//     any run failed);
//   - an error outside client.test drops that handler's tests and fails
//     "Response Handler", which is always present once a response arrived.
func Cases(r *runner.RequestResult) []Case {
	var out []Case
	if len(r.PreScripts) > 0 {
		c := Case{Name: CasePreRequest, Pseudo: true}
		for _, s := range r.PreScripts {
			if msg, failed := scriptFailure(s); failed {
				c.Failed, c.Message = true, msg
				break
			}
		}
		out = append(out, c)
		if c.Failed {
			return out
		}
	}

	resp := Case{Name: CaseResponse, Pseudo: true}
	switch {
	case r.ResolveErr != nil:
		resp.Failed, resp.Message = true, r.ResolveErr.Error()
	case r.TransportErr != nil:
		resp.Failed, resp.Message = true, r.TransportErr.Error()
	case r.Response == nil:
		resp.Failed, resp.Message = true, "no response"
	default:
		resp.Duration = r.Response.Duration
	}
	out = append(out, resp)
	if resp.Failed {
		return out
	}

	handler := Case{Name: CaseResponseHandler, Pseudo: true}
	seen := map[string]int{}
	for _, s := range r.ResponseScripts {
		if msg, failed := scriptFailure(s); failed {
			if !handler.Failed {
				handler.Failed, handler.Message = true, msg
			}
			continue // ijhttp drops the tests of a handler that threw
		}
		if s.Result == nil {
			continue
		}
		for _, t := range s.Result.Tests {
			c := Case{Name: t.Name, Failed: !t.Passed, Message: testMessage(t)}
			if i, ok := seen[t.Name]; ok {
				if c.Failed && !out[i].Failed {
					out[i] = c
				}
				continue
			}
			seen[t.Name] = len(out)
			out = append(out, c)
		}
	}
	return append(out, handler)
}

// scriptFailure reports a load error or an error outside client.test.
func scriptFailure(s *runner.ScriptRun) (string, bool) {
	if s.LoadErr != nil {
		return s.LoadErr.Error(), true
	}
	if s.Result == nil || s.Result.Err == nil {
		return "", false
	}
	e := s.Result.Err
	msg := e.Message
	if e.Line > 0 && e.Kind != script.ErrSyntax {
		msg += fmt.Sprintf("\n  :module:eval (at %s:%d)", absPath(e.File), e.Line)
	} else if e.Line > 0 {
		msg += fmt.Sprintf("\n  (at %s:%d)", absPath(e.File), e.Line)
	}
	return msg, true
}

func testMessage(t script.Test) string {
	if t.Passed {
		return ""
	}
	if t.Line > 0 {
		return fmt.Sprintf("%s\n  :anonymous (at %s:%d)", t.Message, absPath(t.File), t.Line)
	}
	return t.Message
}

func absPath(p string) string {
	if p == "" {
		return p
	}
	if a, err := filepath.Abs(p); err == nil {
		return a
	}
	return p
}
