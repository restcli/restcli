package httpexec

import (
	"compress/flate"
	"compress/gzip"
	"io"
	"mime"
	"net/http"
	"sort"
	"strings"
	"time"
)

// Header is one response header field.
type Header struct {
	Name  string
	Value string
}

// Response is a fully read HTTP response.
type Response struct {
	// Status is the numeric status code; StatusText the reason phrase.
	Status     int
	StatusText string
	// Proto is e.g. "HTTP/1.1" or "HTTP/2.0".
	Proto string
	// URL is the final URL (after redirects).
	URL string
	// Headers are ordered by canonical name (net/http does not keep wire order);
	// repeated fields keep their received order.
	Headers []Header
	// Body is the raw (decompressed) body.
	Body []byte
	// MimeType is the lower-case media type of Content-Type ("" if absent);
	// Charset its charset parameter ("" if absent).
	MimeType string
	Charset  string
	// Duration covers sending the request (incl. redirects) and reading the body.
	Duration time.Duration
}

// HeaderValues returns all values of the named header (case-insensitive).
func (r *Response) HeaderValues(name string) []string {
	var out []string
	for _, h := range r.Headers {
		if strings.EqualFold(h.Name, name) {
			out = append(out, h.Value)
		}
	}
	return out
}

// HeaderValue returns the first value of the named header, or "".
func (r *Response) HeaderValue(name string) string {
	for _, h := range r.Headers {
		if strings.EqualFold(h.Name, name) {
			return h.Value
		}
	}
	return ""
}

func newResponse(resp *http.Response, body []byte, d time.Duration) *Response {
	r := &Response{
		Status:   resp.StatusCode,
		Proto:    resp.Proto,
		Body:     body,
		Duration: d,
	}
	if _, after, ok := strings.Cut(resp.Status, " "); ok {
		r.StatusText = after
	} else {
		r.StatusText = http.StatusText(resp.StatusCode)
	}
	if resp.Request != nil && resp.Request.URL != nil {
		r.URL = resp.Request.URL.String()
	}
	names := make([]string, 0, len(resp.Header))
	for k := range resp.Header {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		for _, v := range resp.Header[k] {
			r.Headers = append(r.Headers, Header{Name: k, Value: v})
		}
	}
	r.MimeType, r.Charset = ParseContentType(r.HeaderValue("Content-Type"))
	return r
}

// ParseContentType splits a Content-Type value into lower-case mime type and
// charset. Malformed parameters are tolerated.
func ParseContentType(v string) (mimeType, charset string) {
	if strings.TrimSpace(v) == "" {
		return "", ""
	}
	mt, params, err := mime.ParseMediaType(v)
	if err == nil {
		return mt, params["charset"]
	}
	mt, rest, _ := strings.Cut(v, ";")
	mimeType = strings.ToLower(strings.TrimSpace(mt))
	for _, p := range strings.Split(rest, ";") {
		k, val, ok := strings.Cut(p, "=")
		if ok && strings.EqualFold(strings.TrimSpace(k), "charset") {
			charset = strings.Trim(strings.TrimSpace(val), `"`)
		}
	}
	return mimeType, charset
}

// readBody reads the body, decoding gzip/deflate when net/http did not (i.e.
// the request set its own Accept-Encoding).
func readBody(resp *http.Response) ([]byte, error) {
	var rd io.Reader = resp.Body
	if !resp.Uncompressed {
		switch strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Encoding"))) {
		case "gzip", "x-gzip":
			zr, err := gzip.NewReader(resp.Body)
			if err != nil {
				if err == io.EOF { // empty body
					return []byte{}, nil
				}
				return nil, err
			}
			defer zr.Close()
			rd = zr
		case "deflate":
			fr := flate.NewReader(resp.Body)
			defer fr.Close()
			rd = fr
		}
	}
	return io.ReadAll(rd)
}
