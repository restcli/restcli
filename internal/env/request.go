package env

import (
	"fmt"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/restcli/restcli/v3/internal/parser"
)

// Request is a request with every `{{var}}` resolved, ready for the HTTP executor.
// It carries no transport concerns.
type Request struct {
	Name        string
	Method      string
	URL         string
	HTTPVersion string
	Headers     []parser.Header
	// Body is the plain body (nil when the request has no plain body).
	Body []byte
	// Multipart is set instead of Body for multipart requests.
	Multipart  *Multipart
	Directives parser.Directives
	// Source is the parsed request this was resolved from.
	Source *parser.Request
}

// Multipart is a resolved multipart body.
type Multipart struct {
	// Boundary from the Content-Type header (resolved).
	Boundary string
	Parts    []Part
}

// Part is a resolved multipart part.
type Part struct {
	Headers []parser.Header
	Content []byte
	// FileName is the base name of the file if the part content came from a single
	// `< file` segment ("" otherwise).
	FileName string
}

// ReadFileFunc reads a body file; nil means os.ReadFile.
type ReadFileFunc func(path string) ([]byte, error)

// ResolveRequest substitutes variables in URL, headers, file paths, body text and
// body file contents (ijhttp substitutes `{{var}}` inside `< ./file` content too,
// for plain and multipart bodies). Body segments are concatenated without a
// separator, matching ijhttp. File content that is not valid UTF-8 is sent
// verbatim. Errors only come from reading body files.
func (r *Resolver) ResolveRequest(req *parser.Request, readFile ReadFileFunc) (*Request, error) {
	if readFile == nil {
		readFile = os.ReadFile
	}
	out := &Request{
		Name:        req.Name,
		Method:      req.Method,
		URL:         r.Substitute(req.URL),
		HTTPVersion: req.HTTPVersion,
		Headers:     r.headers(req.Headers),
		Directives:  req.Directives,
		Source:      req,
	}
	if req.Body == nil {
		return out, nil
	}
	if mp := req.Body.Multipart; mp != nil {
		m := &Multipart{Boundary: r.Substitute(mp.Boundary)}
		for _, p := range mp.Parts {
			content, err := r.segments(p.Segments, readFile)
			if err != nil {
				return nil, err
			}
			part := Part{Headers: r.headers(p.Headers), Content: content}
			if len(p.Segments) == 1 && p.Segments[0].IsFile() {
				part.FileName = baseName(r.Substitute(p.Segments[0].File))
			}
			m.Parts = append(m.Parts, part)
		}
		out.Multipart = m
		return out, nil
	}
	body, err := r.segments(req.Body.Segments, readFile)
	if err != nil {
		return nil, err
	}
	out.Body = body
	return out, nil
}

func (r *Resolver) headers(hs []parser.Header) []parser.Header {
	if hs == nil {
		return nil
	}
	out := make([]parser.Header, len(hs))
	for i, h := range hs {
		out[i] = parser.Header{Name: r.Substitute(h.Name), Value: r.Substitute(h.Value), Line: h.Line}
	}
	return out
}

func (r *Resolver) segments(segs []parser.Segment, readFile ReadFileFunc) ([]byte, error) {
	var b []byte
	for _, s := range segs {
		if !s.IsFile() {
			b = append(b, r.Substitute(s.Text)...)
			continue
		}
		path := r.Substitute(s.File)
		data, err := readFile(path)
		if err != nil {
			return nil, fmt.Errorf("line %d: read body file: %w", s.Line, err)
		}
		if utf8.Valid(data) && strings.Contains(string(data), "{{") {
			data = []byte(r.Substitute(string(data)))
		}
		b = append(b, data...)
	}
	return b, nil
}

func baseName(p string) string {
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		return p[i+1:]
	}
	return p
}
