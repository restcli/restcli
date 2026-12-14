package report

import (
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/restcli/restcli/v3/internal/runner"
)

// LogLevel is the ijhttp `--log-level`.
type LogLevel int

const (
	// LogBasic prints the request line, status and test results.
	LogBasic LogLevel = iota
	// LogHeaders also prints request and response headers.
	LogHeaders
	// LogVerbose also prints request and response bodies.
	LogVerbose
)

func (l LogLevel) String() string {
	switch l {
	case LogHeaders:
		return "HEADERS"
	case LogVerbose:
		return "VERBOSE"
	}
	return "BASIC"
}

// ParseLogLevel parses BASIC / HEADERS / VERBOSE (case-insensitive).
func ParseLogLevel(s string) (LogLevel, error) {
	switch strings.ToUpper(s) {
	case "BASIC":
		return LogBasic, nil
	case "HEADERS":
		return LogHeaders, nil
	case "VERBOSE":
		return LogVerbose, nil
	}
	return 0, fmt.Errorf("invalid log level %q (expected BASIC, HEADERS or VERBOSE)", s)
}

// ColorEnabled reports whether ANSI colours should be used on w: only for a
// terminal, and never when NO_COLOR is set or TERM=dumb.
func ColorEnabled(w io.Writer) bool {
	if os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return false
	}
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

// Console streams human-readable progress; feed it runner events via OnEvent
// and finish with Summary.
type Console struct {
	W     io.Writer
	Color bool
	Level LogLevel
}

const (
	ansiReset  = "\x1b[0m"
	ansiBold   = "\x1b[1m"
	ansiDim    = "\x1b[2m"
	ansiRed    = "\x1b[31m"
	ansiGreen  = "\x1b[32m"
	ansiYellow = "\x1b[33m"
)

func (c *Console) paint(code, s string) string {
	if !c.Color {
		return s
	}
	return code + s + ansiReset
}

func (c *Console) printf(format string, a ...any) { fmt.Fprintf(c.W, format, a...) }

// OnEvent renders one runner event.
func (c *Console) OnEvent(ev runner.Event) {
	switch ev.Kind {
	case runner.FileStart:
		if ev.File.ParseErr != nil {
			c.printf("%s\n", c.paint(ansiRed, fmt.Sprintf("✗ Failed to parse %s: %v", ev.File.Path, ev.File.ParseErr)))
		}
	case runner.RequestDone:
		c.request(ev.Request)
	case runner.FileDone:
		if ev.File.Err != nil {
			c.printf("%s\n", c.paint(ansiRed, fmt.Sprintf("✗ %s: %v", ev.File.Path, ev.File.Err)))
		}
	case runner.Warning:
		c.printf("%s\n", c.paint(ansiYellow, "WARN: "+ev.Message))
	}
}

func (c *Console) request(r *runner.RequestResult) {
	c.printf("%s\n", c.paint(ansiBold, fmt.Sprintf("Request '%s' %s %s", RequestName(r), r.Method, r.URL)))
	for _, s := range r.PreScripts {
		c.logs(s)
	}
	showDetails := c.Level > LogBasic && (r.Source == nil || !r.Source.Directives.NoLog)
	if showDetails && r.Request != nil {
		c.requestDetails(r)
	}
	if r.Response != nil {
		if showDetails {
			c.responseDetails(r)
		}
		resp := r.Response
		status := c.paint(ansiGreen, fmt.Sprintf("%d %s", resp.Status, resp.StatusText))
		if resp.Status >= 400 {
			status = c.paint(ansiYellow, fmt.Sprintf("%d %s", resp.Status, resp.StatusText))
		}
		c.printf("  %s %s\n", status, c.paint(ansiDim, fmt.Sprintf("(%d ms, %d bytes)", resp.Duration.Milliseconds(), len(resp.Body))))
	}
	for _, s := range r.ResponseScripts {
		c.logs(s)
	}
	for _, tc := range Cases(r) {
		switch {
		case tc.Failed:
			c.printf("  %s\n", c.paint(ansiRed, "✗ "+tc.Name))
			for _, ln := range strings.Split(tc.Message, "\n") {
				c.printf("      %s\n", c.paint(ansiRed, ln))
			}
		case !tc.Pseudo:
			c.printf("  %s\n", c.paint(ansiGreen, "✓ "+tc.Name))
		}
	}
}

func (c *Console) logs(s *runner.ScriptRun) {
	if s.Result == nil {
		return
	}
	for _, l := range s.Result.Logs {
		c.printf("  %s\n", c.paint(ansiDim, "│ "+l))
	}
}

func (c *Console) requestDetails(r *runner.RequestResult) {
	req := r.Request
	c.printf("%s\n", c.paint(ansiDim, "= request =>"))
	if c.Level >= LogVerbose {
		c.printf("%s %s\n", req.Method, req.URL)
	}
	for _, h := range req.Headers {
		c.printf("%s: %s\n", h.Name, h.Value)
	}
	if c.Level >= LogVerbose {
		switch {
		case req.Multipart != nil:
			c.printf("\n<multipart body, %d parts>\n", len(req.Multipart.Parts))
		case len(req.Body) > 0:
			c.printf("\n%s\n", bodyText(req.Body))
		}
	}
	c.printf("\n")
}

func (c *Console) responseDetails(r *runner.RequestResult) {
	resp := r.Response
	c.printf("%s\n", c.paint(ansiDim, "<= response ="))
	c.printf("%s %d %s\n", resp.Proto, resp.Status, resp.StatusText)
	for _, h := range resp.Headers {
		c.printf("%s: %s\n", h.Name, h.Value)
	}
	if c.Level >= LogVerbose && len(resp.Body) > 0 {
		c.printf("\n%s\n", bodyText(resp.Body))
	}
	c.printf("\n")
}

func bodyText(b []byte) string {
	if !utf8.Valid(b) {
		return fmt.Sprintf("<binary body, %d bytes>", len(b))
	}
	return strings.TrimRight(string(b), "\n")
}

// Summary prints ijhttp's closing lines.
func (c *Console) Summary(run *runner.Run) {
	total, failed := 0, 0
	for _, r := range run.Requests() {
		total++
		if !r.Passed() {
			failed++
		}
	}
	c.printf("\n%d requests completed, %d have failed tests\n", total, failed)
	for _, f := range run.Files {
		if f.ParseErr != nil {
			c.printf("%s\n", c.paint(ansiRed, fmt.Sprintf("%s could not be parsed", f.Path)))
		}
	}
	if run.Passed() {
		c.printf("%s\n", c.paint(ansiGreen+ansiBold, "RUN SUCCESSFUL"))
	} else {
		c.printf("%s\n", c.paint(ansiRed+ansiBold, "RUN FAILED"))
	}
}
