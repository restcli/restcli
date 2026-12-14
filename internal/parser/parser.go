package parser

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// ParseFile reads and parses the .http file at path.
func ParseFile(path string) (*File, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(path, src)
}

// Parse parses src as the content of the .http file at path. path is made absolute;
// relative script and body file references resolve against its directory.
func Parse(path string, src []byte) (*File, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	text := strings.TrimPrefix(string(src), "\ufeff")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	p := &parser{
		file:  &File{Path: abs},
		dir:   filepath.Dir(abs),
		lines: strings.Split(text, "\n"),
	}
	if err := p.run(); err != nil {
		return nil, err
	}
	return p.file, nil
}

type parser struct {
	file  *File
	dir   string
	lines []string
}

// line is a body line with its 1-based line number.
type line struct {
	text string
	no   int
}

var (
	methodRe  = regexp.MustCompile(`^[A-Z]+$`)
	versionRe = regexp.MustCompile(`^HTTP/\d+(\.\d+)?$`)
	varRe     = regexp.MustCompile(`^@([A-Za-z_][A-Za-z0-9_.\-]*)\s*=\s*(.*)$`)
)

var knownMethods = map[string]bool{
	"GET": true, "HEAD": true, "POST": true, "PUT": true, "DELETE": true,
	"CONNECT": true, "PATCH": true, "OPTIONS": true, "TRACE": true,
}

func (p *parser) errf(idx int, format string, args ...any) error {
	return &Error{File: p.file.Path, Line: idx + 1, Msg: fmt.Sprintf(format, args...)}
}

func isSeparator(s string) bool { return strings.HasPrefix(s, "###") }

func isComment(t string) bool { return strings.HasPrefix(t, "#") || strings.HasPrefix(t, "//") }

func (p *parser) run() error {
	start, title := 0, ""
	for i := 0; i <= len(p.lines); i++ {
		if i < len(p.lines) && !isSeparator(p.lines[i]) {
			continue
		}
		if err := p.block(title, start, i); err != nil {
			return err
		}
		if i < len(p.lines) {
			title = strings.TrimSpace(strings.TrimLeft(p.lines[i], "#"))
			start = i + 1
		}
	}
	return nil
}

// block parses lines [i, end) following a separator (or the file start).
func (p *parser) block(title string, i, end int) error {
	req := &Request{Title: title}

	// Preamble: comments, directives, in-file variables, pre-request scripts.
	for ; i < end; i++ {
		t := strings.TrimSpace(p.lines[i])
		switch {
		case t == "":
			continue
		case isComment(t):
			p.directive(req, t)
			continue
		case varRe.MatchString(t):
			m := varRe.FindStringSubmatch(t)
			p.file.Variables = append(p.file.Variables, Variable{Name: m[1], Value: strings.TrimSpace(m[2]), Line: i + 1})
			continue
		case strings.HasPrefix(t, "<") && !strings.HasPrefix(t, "<>"):
			s, next, err := p.script(i, end)
			if err != nil {
				return err
			}
			req.PreScripts = append(req.PreScripts, s)
			i = next - 1
			continue
		}
		break
	}
	if i >= end {
		if len(req.PreScripts) > 0 {
			return p.errf(req.PreScripts[0].Line-1, "pre-request script without a request")
		}
		return nil
	}

	// Request line + continuation lines.
	req.Line = i + 1
	if err := p.requestLine(req, i, &i, end); err != nil {
		return err
	}

	// Headers.
	inBody := false
	for ; i < end; i++ {
		raw := p.lines[i]
		t := strings.TrimSpace(raw)
		if t == "" {
			i++
			inBody = true
			break
		}
		if isComment(t) {
			continue
		}
		if isHandlerLine(raw) {
			break
		}
		h, ok := parseHeader(t, i)
		if !ok {
			return p.errf(i, "invalid header line %q", t)
		}
		req.Headers = append(req.Headers, h)
	}

	// Body: until a response handler / response reference line.
	if inBody {
		var body []line
		for ; i < end && !isHandlerLine(p.lines[i]); i++ {
			body = append(body, line{p.lines[i], i + 1})
		}
		for len(body) > 0 && strings.TrimSpace(body[0].text) == "" {
			body = body[1:]
		}
		body = trimTrailingBlank(body)
		if len(body) > 0 {
			b, err := p.body(req, body)
			if err != nil {
				return err
			}
			req.Body = b
		}
	}

	// Response handlers, response references (`<> file`), output redirects (`>> file`).
	for ; i < end; i++ {
		raw := p.lines[i]
		t := strings.TrimSpace(raw)
		switch {
		case t == "" || isComment(t):
		case strings.HasPrefix(t, "<>") || strings.HasPrefix(t, ">>"):
			// Response reference / output redirect: not supported, ignored.
		case strings.HasPrefix(t, ">"):
			s, next, err := p.script(i, end)
			if err != nil {
				return err
			}
			req.ResponseScripts = append(req.ResponseScripts, s)
			i = next - 1
		default:
			return p.errf(i, "unexpected content after response handler: %q", t)
		}
	}

	if req.Name == "" {
		req.Name = req.Title
	}
	p.file.Requests = append(p.file.Requests, req)
	return nil
}

// isHandlerLine reports whether a line (at column 0) ends the body: `>` handler,
// `>>` redirect or `<>` response reference.
func isHandlerLine(raw string) bool {
	return strings.HasPrefix(raw, ">") || strings.HasPrefix(raw, "<>")
}

func (p *parser) directive(req *Request, t string) {
	t = strings.TrimSpace(strings.TrimLeft(strings.TrimPrefix(t, "//"), "#"))
	if !strings.HasPrefix(t, "@") {
		return
	}
	t = t[1:]
	key, val := t, ""
	if idx := strings.IndexAny(t, " \t="); idx >= 0 {
		key = t[:idx]
		val = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(t[idx:]), "="))
	}
	switch key {
	case "":
	case "name":
		req.Name = val
	case "no-redirect":
		req.Directives.NoRedirect = true
	case "no-cookie-jar":
		req.Directives.NoCookieJar = true
	case "no-log":
		req.Directives.NoLog = true
	default:
		if req.Directives.Other == nil {
			req.Directives.Other = map[string]string{}
		}
		req.Directives.Other[key] = val
	}
}

// requestLine parses the request line at i plus indented continuation lines; *next
// is set to the first line after them.
func (p *parser) requestLine(req *Request, i int, next *int, end int) error {
	t := strings.TrimSpace(p.lines[i])
	fields := strings.Fields(t)
	target := t
	req.Method = "GET"
	if len(fields) >= 2 && methodRe.MatchString(fields[0]) {
		req.Method = fields[0]
		target = strings.TrimSpace(t[len(fields[0]):])
	} else if len(fields) == 1 && knownMethods[fields[0]] {
		return p.errf(i, "missing URL after method %s", fields[0])
	}
	j := i + 1
	for ; j < end; j++ {
		raw := p.lines[j]
		c := strings.TrimSpace(raw)
		if raw == "" || (raw[0] != ' ' && raw[0] != '\t') || c == "" || !strings.ContainsAny(c[:1], "?&/") {
			break
		}
		target += c
	}
	*next = j
	if f := strings.Fields(target); len(f) >= 2 && versionRe.MatchString(f[len(f)-1]) {
		req.HTTPVersion = f[len(f)-1]
		target = strings.TrimSpace(target[:strings.LastIndex(target, f[len(f)-1])])
	}
	if target == "" {
		return p.errf(i, "missing URL")
	}
	req.URL = target
	return nil
}

func parseHeader(t string, idx int) (Header, bool) {
	k, v, ok := strings.Cut(t, ":")
	k = strings.TrimSpace(k)
	if !ok || k == "" || strings.ContainsAny(k, " \t") {
		return Header{}, false
	}
	return Header{Name: k, Value: strings.TrimSpace(v), Line: idx + 1}, true
}

// script parses a `<`/`>` script starting at line i (inline `{% %}` possibly spanning
// lines, or a file path). It returns the index of the first line after the script.
func (p *parser) script(i, end int) (Script, int, error) {
	t := strings.TrimSpace(p.lines[i])
	rest := strings.TrimSpace(t[1:])
	if !strings.HasPrefix(rest, "{%") {
		if rest == "" {
			return Script{}, 0, p.errf(i, "missing script path after %q", t[:1])
		}
		return Script{Path: p.resolve(rest), Line: i + 1}, i + 1, nil
	}
	// Inline: find `{%` in the raw line to keep the source verbatim.
	raw := p.lines[i]
	src := raw[strings.Index(raw, "{%")+2:]
	if k := strings.Index(src, "%}"); k >= 0 {
		return Script{Inline: src[:k], Line: i + 1}, i + 1, nil
	}
	var b strings.Builder
	b.WriteString(src)
	for j := i + 1; j < end; j++ {
		b.WriteByte('\n')
		if k := strings.Index(p.lines[j], "%}"); k >= 0 {
			b.WriteString(p.lines[j][:k])
			return Script{Inline: b.String(), Line: i + 1}, j + 1, nil
		}
		b.WriteString(p.lines[j])
	}
	return Script{}, 0, p.errf(i, "unclosed script block: missing %%}")
}

func (p *parser) resolve(path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(p.dir, path)
}

func trimTrailingBlank(ls []line) []line {
	for len(ls) > 0 && strings.TrimSpace(ls[len(ls)-1].text) == "" {
		ls = ls[:len(ls)-1]
	}
	return ls
}

// segments splits body lines into text runs and `< file` references.
func (p *parser) segments(ls []line) []Segment {
	var out []Segment
	var text []string
	textLine := 0
	flush := func() {
		if len(text) > 0 {
			out = append(out, Segment{Text: strings.Join(text, "\n"), Line: textLine})
			text = nil
		}
	}
	for _, l := range ls {
		if strings.HasPrefix(l.text, "<") && len(l.text) > 1 && (l.text[1] == ' ' || l.text[1] == '\t') {
			if path := strings.TrimSpace(l.text[1:]); path != "" {
				flush()
				out = append(out, Segment{File: p.resolve(path), Line: l.no})
				continue
			}
		}
		if len(text) == 0 {
			textLine = l.no
		}
		text = append(text, l.text)
	}
	flush()
	return out
}

func (p *parser) body(req *Request, ls []line) (*Body, error) {
	boundary := multipartBoundary(HeaderValues(req.Headers, "Content-Type"))
	if boundary == "" {
		return &Body{Segments: p.segments(ls)}, nil
	}
	mp := &Multipart{Boundary: boundary}
	delim, closing := "--"+boundary, "--"+boundary+"--"
	var cur *Part
	var content []line
	inHeaders := false
	finish := func() {
		if cur != nil {
			cur.Segments = p.segments(trimTrailingBlank(content))
			mp.Parts = append(mp.Parts, *cur)
		}
		cur, content = nil, nil
	}
	for _, l := range ls {
		t := strings.TrimRight(l.text, " \t")
		switch {
		case t == closing:
			finish()
			return &Body{Multipart: mp}, nil
		case t == delim:
			finish()
			cur = &Part{Line: l.no}
			inHeaders = true
		case cur == nil:
			// Preamble before the first boundary: ignored.
		case inHeaders:
			tt := strings.TrimSpace(t)
			if tt == "" {
				inHeaders = false
				continue
			}
			h, ok := parseHeader(tt, l.no-1)
			if !ok {
				return nil, &Error{File: p.file.Path, Line: l.no, Msg: fmt.Sprintf("invalid multipart header line %q", tt)}
			}
			cur.Headers = append(cur.Headers, h)
		default:
			content = append(content, l)
		}
	}
	finish()
	return &Body{Multipart: mp}, nil
}

// multipartBoundary returns the boundary of a multipart/* Content-Type, or "".
func multipartBoundary(contentTypes []string) string {
	for _, ct := range contentTypes {
		params := strings.Split(ct, ";")
		if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(params[0])), "multipart/") {
			continue
		}
		for _, prm := range params[1:] {
			k, v, ok := strings.Cut(prm, "=")
			if ok && strings.EqualFold(strings.TrimSpace(k), "boundary") {
				return strings.Trim(strings.TrimSpace(v), `"`)
			}
		}
	}
	return ""
}
