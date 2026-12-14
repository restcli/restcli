package httpexec

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"time"

	"github.com/restcli/restcli/v3/internal/env"
	"github.com/restcli/restcli/v3/internal/parser"
)

// ijhttp CLI defaults (see docs/ijhttp-notes.md, "HTTP executor").
const (
	DefaultConnectTimeout = 3 * time.Second
	DefaultSocketTimeout  = 10 * time.Second
	DefaultMaxRedirects   = 25
	DefaultUserAgent      = "restcli"
)

// Options configure an Executor. Zero values mean the ijhttp defaults.
type Options struct {
	// Insecure skips TLS certificate verification (`--insecure`).
	Insecure bool
	// ConnectTimeout bounds dialing + TLS handshake (`--connect-timeout`).
	// 0 = DefaultConnectTimeout, < 0 = none.
	ConnectTimeout time.Duration
	// SocketTimeout is the maximum idle time of a single socket read
	// (`-t/--socket-timeout`). 0 = DefaultSocketTimeout, < 0 = none.
	SocketTimeout time.Duration
	// MaxRedirects is the number of redirects followed before the last 3xx
	// response is returned as-is. 0 = DefaultMaxRedirects, < 0 = never follow.
	MaxRedirects int
	// UserAgent is sent when the request has no User-Agent header.
	// "" = DefaultUserAgent.
	UserAgent string
	// Proxy routes every request through this proxy (`--proxy`; http, https or
	// socks5 scheme). nil = the HTTP(S)_PROXY / NO_PROXY environment variables.
	Proxy *url.URL
}

func (o Options) withDefaults() Options {
	if o.ConnectTimeout == 0 {
		o.ConnectTimeout = DefaultConnectTimeout
	}
	if o.SocketTimeout == 0 {
		o.SocketTimeout = DefaultSocketTimeout
	}
	if o.MaxRedirects == 0 {
		o.MaxRedirects = DefaultMaxRedirects
	}
	if o.UserAgent == "" {
		o.UserAgent = DefaultUserAgent
	}
	return o
}

// Executor sends resolved requests. One Executor = one run: it owns the shared
// cookie jar and connection pools. It is safe for sequential use.
type Executor struct {
	opts Options
	jar  *cookiejar.Jar
	// tr negotiates HTTP/2 over TLS (ALPN); tr11 is HTTP/1.1 only.
	tr, tr11 *http.Transport
}

// New creates an Executor with a fresh cookie jar.
func New(opts Options) *Executor {
	opts = opts.withDefaults()
	jar, _ := cookiejar.New(nil) // never fails with nil options
	dialer := &net.Dialer{KeepAlive: 30 * time.Second}
	if opts.ConnectTimeout > 0 {
		dialer.Timeout = opts.ConnectTimeout
	}
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := dialer.DialContext(ctx, network, addr)
		if err != nil || opts.SocketTimeout <= 0 {
			return c, err
		}
		return &readTimeoutConn{Conn: c, timeout: opts.SocketTimeout}, nil
	}
	proxy := http.ProxyFromEnvironment
	if opts.Proxy != nil {
		proxy = http.ProxyURL(opts.Proxy)
	}
	tr := &http.Transport{
		Proxy:                 proxy,
		DialContext:           dial,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		ExpectContinueTimeout: time.Second,
		TLSClientConfig:       &tls.Config{InsecureSkipVerify: opts.Insecure}, //nolint:gosec // --insecure
	}
	if opts.ConnectTimeout > 0 {
		tr.TLSHandshakeTimeout = opts.ConnectTimeout
	}
	tr11 := tr.Clone()
	tr11.ForceAttemptHTTP2 = false
	tr11.TLSNextProto = map[string]func(string, *tls.Conn) http.RoundTripper{}
	tr11.TLSClientConfig.NextProtos = []string{"http/1.1"}
	return &Executor{opts: opts, jar: jar, tr: tr, tr11: tr11}
}

// Jar returns the run's shared cookie jar.
func (e *Executor) Jar() http.CookieJar { return e.jar }

// Close releases idle connections.
func (e *Executor) Close() {
	e.tr.CloseIdleConnections()
	e.tr11.CloseIdleConnections()
}

// Do sends req (method, URL, headers, body, HTTP version and directives all come
// from req) and reads the whole response. Transport failures (invalid URL,
// connect/read timeout, TLS errors, ctx cancellation) are returned as errors;
// any HTTP status is a successful *Response.
func (e *Executor) Do(ctx context.Context, req *env.Request) (*Response, error) {
	hreq, err := e.build(ctx, req)
	if err != nil {
		return nil, err
	}
	client := &http.Client{
		Transport:     e.transport(req.HTTPVersion),
		Jar:           e.jar,
		CheckRedirect: e.checkRedirect(req.Directives),
	}
	if req.Directives.NoCookieJar {
		// ijhttp: @no-cookie-jar does not store response cookies in the run's jar;
		// cookies already in the jar are still sent, and cookies set during this
		// request's redirect chain are sent on the following hops.
		tmp, _ := cookiejar.New(nil)
		client.Jar = overlayJar{shared: e.jar, local: tmp}
	}
	start := time.Now()
	resp, err := client.Do(hreq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := readBody(resp)
	if err != nil {
		return nil, fmt.Errorf("read response body: %w", err)
	}
	return newResponse(resp, body, time.Since(start)), nil
}

func (e *Executor) transport(version string) *http.Transport {
	if strings.EqualFold(version, "HTTP/1.1") || strings.EqualFold(version, "HTTP/1.0") {
		return e.tr11
	}
	return e.tr
}

func (e *Executor) checkRedirect(d parser.Directives) func(*http.Request, []*http.Request) error {
	max := e.opts.MaxRedirects
	if d.NoRedirect || max < 0 {
		max = 0
	}
	return func(_ *http.Request, via []*http.Request) error {
		// via holds the requests already sent; following one more redirect would
		// make len(via) requests + 1. ijhttp returns the last 3xx (no error).
		if len(via) > max {
			return http.ErrUseLastResponse
		}
		return nil
	}
}

func (e *Executor) build(ctx context.Context, req *env.Request) (*http.Request, error) {
	u, err := BuildURL(req.URL, req.Headers)
	if err != nil {
		return nil, err
	}
	var body []byte
	switch {
	case req.Multipart != nil:
		body = EncodeMultipart(req.Multipart)
	case req.Body != nil:
		body = req.Body
	}
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	method := req.Method
	if method == "" {
		method = http.MethodGet
	}
	hreq, err := http.NewRequestWithContext(ctx, method, u.String(), rd)
	if err != nil {
		return nil, fmt.Errorf("invalid request: %w", err)
	}
	for _, h := range req.Headers {
		switch strings.ToLower(h.Name) {
		case "host":
			hreq.Host = h.Value
		case "content-length", "transfer-encoding":
			// computed by net/http from the body
		default:
			hreq.Header.Add(h.Name, h.Value)
		}
	}
	if hreq.Header.Get("User-Agent") == "" {
		hreq.Header.Set("User-Agent", e.opts.UserAgent)
	}
	if hreq.Header.Get("Accept") == "" {
		hreq.Header.Set("Accept", "*/*")
	}
	return hreq, nil
}

// BuildURL turns a resolved request target into an absolute URL like ijhttp:
// `host:port/path` gets `http://`, an origin-form target (`/path`) is combined
// with the Host header. Characters not allowed in a query are percent-encoded
// (e.g. an unresolved `{{x}}`); an unresolved variable in the authority is an
// "invalid URL" error.
func BuildURL(raw string, headers []parser.Header) (*url.URL, error) {
	target := strings.TrimSpace(raw)
	if strings.HasPrefix(target, "/") || target == "*" {
		hosts := parser.HeaderValues(headers, "Host")
		if len(hosts) == 0 {
			return nil, fmt.Errorf("invalid URL %q: relative target without Host header", raw)
		}
		host := strings.TrimRight(strings.TrimSpace(hosts[0]), "/")
		if target == "*" {
			target = ""
		}
		target = host + target
	}
	if !strings.Contains(target, "://") {
		target = "http://" + target
	}
	u, err := url.Parse(target)
	if err != nil {
		return nil, fmt.Errorf("invalid URL %q: %w", raw, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("invalid URL %q: unsupported scheme %q", raw, u.Scheme)
	}
	if u.Host == "" || strings.ContainsAny(u.Host, "{} ") {
		return nil, fmt.Errorf("invalid URL %q", raw)
	}
	u.RawQuery = escapeQuery(u.RawQuery)
	return u, nil
}

// escapeQuery percent-encodes bytes that may not appear literally in a query,
// keeping existing escapes and delimiters intact.
func escapeQuery(q string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(q); i++ {
		c := q[i]
		if c <= ' ' || c >= 0x7f || strings.IndexByte("\"<>\\^`{|}", c) >= 0 {
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&15])
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

// overlayJar sends the shared jar's cookies plus cookies set during the current
// request (kept in local, which is discarded afterwards); the shared jar is never
// written. Local cookies win over shared ones with the same name.
type overlayJar struct{ shared, local http.CookieJar }

func (j overlayJar) SetCookies(u *url.URL, cs []*http.Cookie) { j.local.SetCookies(u, cs) }

func (j overlayJar) Cookies(u *url.URL) []*http.Cookie {
	local := j.local.Cookies(u)
	seen := make(map[string]bool, len(local))
	for _, c := range local {
		seen[c.Name] = true
	}
	out := local
	for _, c := range j.shared.Cookies(u) {
		if !seen[c.Name] {
			out = append(out, c)
		}
	}
	return out
}

// readTimeoutConn applies the socket timeout to every individual read, like a
// Java/Netty socket read timeout.
type readTimeoutConn struct {
	net.Conn
	timeout time.Duration
}

func (c *readTimeoutConn) Read(b []byte) (int, error) {
	if err := c.Conn.SetReadDeadline(time.Now().Add(c.timeout)); err != nil {
		return 0, err
	}
	return c.Conn.Read(b)
}

// IsTimeout reports whether err is a connect/read timeout.
func IsTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}
