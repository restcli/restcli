package parser

import (
	"fmt"
	"strings"
)

// File is a parsed .http file.
type File struct {
	// Path is the absolute path of the .http file.
	Path string
	// Variables are in-file variables (`@name = value` lines), in declaration order.
	// Values are raw (unsubstituted).
	Variables []Variable
	// Requests in file order.
	Requests []*Request
}

// Variable is an in-file `@name = value` declaration.
type Variable struct {
	Name  string
	Value string
	Line  int
}

// Request is one request block of a .http file. All strings are raw: `{{var}}`
// placeholders are kept verbatim for substitution in a later stage.
type Request struct {
	// Name is the `# @name` value if present, otherwise Title.
	Name string
	// Title is the text after `###` on the separator line (may be empty).
	Title string
	// Method is upper-case; "GET" when omitted on the request line.
	Method string
	// URL is the raw request target, continuation lines joined.
	URL string
	// HTTPVersion is "" (unspecified), or e.g. "HTTP/1.1", "HTTP/2".
	HTTPVersion string
	Headers     []Header
	// Body is nil when the request has no body.
	Body *Body
	// PreScripts are `< {% %}` / `< ./file.js` scripts placed before the request line,
	// in file order.
	PreScripts []Script
	// ResponseScripts are `> {% %}` / `> ./file.js` handlers, in file order.
	ResponseScripts []Script
	Directives      Directives
	// Line is the 1-based line number of the request line.
	Line int
}

// Header is a single header line. Headers keep file order and may repeat.
type Header struct {
	Name  string
	Value string
	Line  int
}

// HeaderValues returns all values of the named header (case-insensitive), in order.
func HeaderValues(headers []Header, name string) []string {
	var out []string
	for _, h := range headers {
		if strings.EqualFold(h.Name, name) {
			out = append(out, h.Value)
		}
	}
	return out
}

// Directives are per-request `# @...` tags.
type Directives struct {
	NoRedirect  bool
	NoCookieJar bool
	NoLog       bool
	// Other holds unrecognised tags (`# @timeout 5` → "timeout": "5"); value may be "".
	Other map[string]string
}

// Body is a request body. Exactly one of Segments / Multipart is set.
type Body struct {
	// Segments of a plain body, in order. The body is the segments joined with "\n"
	// (file segments contribute the file's content).
	Segments []Segment
	// Multipart is set when Content-Type is multipart/* with a boundary.
	Multipart *Multipart
}

// Segment is a piece of a body: inline text or a `< file` reference.
type Segment struct {
	// Text is inline body text (lines joined with "\n", no trailing newline).
	Text string
	// File is the absolute path of a `< ./file` reference ("" for text). The path
	// is raw apart from resolution: it may still contain `{{var}}`.
	File string
	Line int
}

// IsFile reports whether the segment is a file reference.
func (s Segment) IsFile() bool { return s.File != "" }

// Multipart is a multipart body.
type Multipart struct {
	// Boundary is the raw boundary parameter from Content-Type.
	Boundary string
	Parts    []Part
}

// Part is one multipart part.
type Part struct {
	Headers []Header
	// Segments of the part content, same semantics as Body.Segments.
	Segments []Segment
	Line     int
}

// Script is an inline (`{% ... %}`) or external (`./file.js`) script.
type Script struct {
	// Inline is the source between `{%` and `%}`, verbatim.
	Inline string
	// Path is the absolute path of an external script ("" for inline).
	Path string
	// Line is the 1-based line where the script starts (the `{%` line, or the
	// `> ./file.js` line). Line N of Inline is file line Line+N-1.
	Line int
}

// IsFile reports whether the script is an external file reference.
func (s Script) IsFile() bool { return s.Path != "" }

// Error is a parse error with location.
type Error struct {
	File string
	Line int
	Msg  string
}

func (e *Error) Error() string { return fmt.Sprintf("%s:%d: %s", e.File, e.Line, e.Msg) }
