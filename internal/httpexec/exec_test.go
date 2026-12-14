package httpexec

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/restcli/restcli/v3/internal/env"
	"github.com/restcli/restcli/v3/internal/parser"
)

func hdr(kv ...string) []parser.Header {
	var hs []parser.Header
	for i := 0; i+1 < len(kv); i += 2 {
		hs = append(hs, parser.Header{Name: kv[i], Value: kv[i+1]})
	}
	return hs
}

func do(t *testing.T, e *Executor, req *env.Request) *Response {
	t.Helper()
	resp, err := e.Do(context.Background(), req)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	return resp
}

// redirectServer: /redir/N redirects to /redir/N-1 (code from ?code=, default 302);
// /redir/0 answers "done" with the method and body it received.
func redirectServer(t *testing.T, hits *int) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*hits++
		n, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/redir/"))
		code, _ := strconv.Atoi(r.URL.Query().Get("code"))
		if code == 0 {
			code = http.StatusFound
		}
		if n > 0 {
			w.Header().Set("Location", fmt.Sprintf("/redir/%d?code=%d", n-1, code))
			w.WriteHeader(code)
			return
		}
		b, _ := io.ReadAll(r.Body)
		fmt.Fprintf(w, "done %s %s", r.Method, b)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestRedirects(t *testing.T) {
	tests := []struct {
		name       string
		path       string
		method     string
		body       string
		noRedirect bool
		wantStatus int
		wantHits   int
		wantBody   string
	}{
		{"follow", "/redir/3", "GET", "", false, 200, 4, "done GET "},
		{"limit 25 ok", "/redir/25", "GET", "", false, 200, 26, "done GET "},
		{"over limit returns last 3xx", "/redir/30", "GET", "", false, 302, 26, ""},
		{"no-redirect", "/redir/1", "GET", "", true, 302, 1, ""},
		{"307 keeps method and body", "/redir/1?code=307", "POST", "xyz", false, 200, 2, "done POST xyz"},
		{"302 POST becomes GET", "/redir/1?code=302", "POST", "xyz", false, 200, 2, "done GET "},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			hits := 0
			srv := redirectServer(t, &hits)
			req := &env.Request{Method: tc.method, URL: srv.URL + tc.path,
				Directives: parser.Directives{NoRedirect: tc.noRedirect}}
			if tc.body != "" {
				req.Body = []byte(tc.body)
			}
			resp := do(t, New(Options{}), req)
			if resp.Status != tc.wantStatus || hits != tc.wantHits || string(resp.Body) != tc.wantBody {
				t.Fatalf("status=%d hits=%d body=%q; want %d %d %q", resp.Status, hits, resp.Body,
					tc.wantStatus, tc.wantHits, tc.wantBody)
			}
			if tc.noRedirect && resp.HeaderValue("location") != "/redir/0?code=302" {
				t.Fatalf("location = %q", resp.HeaderValue("Location"))
			}
		})
	}
}

func TestCookies(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.URL.Path+"="+r.Header.Get("Cookie"))
		if v := r.URL.Query().Get("set"); v != "" {
			http.SetCookie(w, &http.Cookie{Name: v, Value: "1", Path: "/"})
		}
		if to := r.URL.Query().Get("to"); to != "" {
			http.Redirect(w, r, to, http.StatusFound)
		}
	}))
	defer srv.Close()

	e := New(Options{})
	step := func(path string, noJar bool) {
		do(t, e, &env.Request{URL: srv.URL + path, Directives: parser.Directives{NoCookieJar: noJar}})
	}
	step("/a?set=sid", false)
	step("/b", false)
	step("/c?set=other", true) // not stored, but sid is still sent
	step("/d", true)
	step("/r?set=hop&to=/r2", true) // hop cookie sent on the redirect, not stored
	step("/e", false)
	want := []string{"/a=", "/b=sid=1", "/c=sid=1", "/d=sid=1", "/r=sid=1", "/r2=hop=1; sid=1", "/e=sid=1"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("cookies:\n got %v\nwant %v", got, want)
	}
	// A new Executor (new run) has an empty jar.
	got = nil
	do(t, New(Options{}), &env.Request{URL: srv.URL + "/f"})
	if got[0] != "/f=" {
		t.Fatalf("new executor sent cookies: %v", got)
	}
}

func TestDefaultAndUserHeaders(t *testing.T) {
	var h http.Header
	var host string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h, host = r.Header.Clone(), r.Host
		w.Header().Add("X-Multi", "1")
		w.Header().Add("X-Multi", "2")
		w.Header().Set("Content-Type", "application/json; charset=UTF-8")
		w.WriteHeader(201)
		w.Write([]byte(`{"a":1}`))
	}))
	defer srv.Close()

	e := New(Options{UserAgent: "restcli/test"})
	resp := do(t, e, &env.Request{URL: srv.URL + "/x", Headers: hdr("X-A", "1", "x-a", "2")})
	if h.Get("User-Agent") != "restcli/test" || h.Get("Accept") != "*/*" {
		t.Fatalf("defaults: %v", h)
	}
	if got := h.Values("X-A"); strings.Join(got, ",") != "1,2" {
		t.Fatalf("X-A = %v", got)
	}
	if resp.Status != 201 || resp.StatusText != "Created" || resp.Proto != "HTTP/1.1" {
		t.Fatalf("status %d %q %q", resp.Status, resp.StatusText, resp.Proto)
	}
	if resp.MimeType != "application/json" || resp.Charset != "UTF-8" {
		t.Fatalf("content type %q %q", resp.MimeType, resp.Charset)
	}
	if strings.Join(resp.HeaderValues("x-multi"), ",") != "1,2" || string(resp.Body) != `{"a":1}` {
		t.Fatalf("headers %v body %q", resp.Headers, resp.Body)
	}
	if resp.Duration <= 0 {
		t.Fatal("duration not set")
	}

	// User-supplied User-Agent (any case) replaces the default; Host header sets r.Host.
	do(t, e, &env.Request{URL: srv.URL, Headers: hdr("user-agent", "mine", "Host", "example.test", "Accept", "text/plain")})
	if strings.Join(h.Values("User-Agent"), ",") != "mine" || host != "example.test" || h.Get("Accept") != "text/plain" {
		t.Fatalf("user headers: %v host=%q", h, host)
	}
}

func TestBuildURL(t *testing.T) {
	tests := []struct {
		raw     string
		headers []parser.Header
		want    string
		wantErr bool
	}{
		{"http://h:1/p?q=1", nil, "http://h:1/p?q=1", false},
		{"h:1/p", nil, "http://h:1/p", false},
		{"/p?a=b", hdr("Host", "h:1"), "http://h:1/p?a=b", false},
		{"/p", hdr("Host", "https://h"), "https://h/p", false},
		{"/p", nil, "", true},
		{"http://h/{{x}}?v={{y}}", nil, "http://h/%7B%7Bx%7D%7D?v=%7B%7By%7D%7D", false},
		{"http://{{host}}/p", nil, "", true},
		{"ftp://h/p", nil, "", true},
	}
	for _, tc := range tests {
		u, err := BuildURL(tc.raw, tc.headers)
		if tc.wantErr {
			if err == nil {
				t.Errorf("%q: want error, got %v", tc.raw, u)
			}
			continue
		}
		if err != nil || u.String() != tc.want {
			t.Errorf("%q: got %v, %v; want %q", tc.raw, u, err, tc.want)
		}
	}
}

func TestBodies(t *testing.T) {
	type got struct {
		ct, cl string
		body   []byte
		parts  map[string]string
	}
	var g got
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g = got{ct: r.Header.Get("Content-Type"), cl: r.Header.Get("Content-Length")}
		g.body, _ = io.ReadAll(r.Body)
		if mt, params, _ := mime.ParseMediaType(g.ct); strings.HasPrefix(mt, "multipart/") {
			g.parts = map[string]string{}
			mr := multipart.NewReader(bytes.NewReader(g.body), params["boundary"])
			for {
				p, err := mr.NextPart()
				if err != nil {
					break
				}
				c, _ := io.ReadAll(p)
				g.parts[p.FormName()] = fmt.Sprintf("%s|%s|%s|%s", p.FileName(), c,
					p.Header.Get("Content-Type"), p.Header.Get("Content-Transfer-Encoding"))
			}
		}
	}))
	defer srv.Close()
	e := New(Options{})

	// File body: the resolver has already read the file; bytes are sent verbatim.
	dir := t.TempDir()
	bin := []byte{0, 1, 2, 0xff, '\n'}
	os.WriteFile(filepath.Join(dir, "b.bin"), bin, 0o644)
	res := &env.Resolver{Dynamic: env.NewDynamic()}
	preq := &parser.Request{Method: "POST", URL: srv.URL,
		Body: &parser.Body{Segments: []parser.Segment{{File: filepath.Join(dir, "b.bin")}}}}
	rreq, err := res.ResolveRequest(preq, nil)
	if err != nil {
		t.Fatal(err)
	}
	do(t, e, rreq)
	if !bytes.Equal(g.body, bin) || g.cl != "5" || g.ct != "" {
		t.Fatalf("file body: %q cl=%q ct=%q", g.body, g.cl, g.ct)
	}

	// Multipart.
	mreq := &env.Request{Method: "POST", URL: srv.URL,
		Headers: hdr("Content-Type", "multipart/form-data; boundary=WebAppBoundary"),
		Multipart: &env.Multipart{Boundary: "WebAppBoundary", Parts: []env.Part{
			{Headers: hdr("Content-Disposition", `form-data; name="field"`), Content: []byte("value1")},
			{Headers: hdr("Content-Disposition", `form-data; name="file"; filename="f.txt"`, "Content-Type", "text/plain"),
				Content: []byte("hello file\n"), FileName: "f.txt"},
			{Headers: hdr("Content-Disposition", `form-data; name="bin"; filename="b.bin"`), Content: bin, FileName: "b.bin"},
		}}}
	do(t, e, mreq)
	want := map[string]string{
		"field": "|value1|*/*; charset=UTF-8|",
		"file":  "f.txt|hello file\n|text/plain|binary",
		"bin":   "b.bin|" + string(bin) + "|*/*|binary",
	}
	if fmt.Sprint(g.parts) != fmt.Sprint(want) {
		t.Fatalf("multipart parts:\n got %q\nwant %q\nraw:\n%s", g.parts, want, g.body)
	}
	if !strings.Contains(string(g.body), "content-disposition: form-data; name=\"field\"\r\ncontent-length: 6\r\n") {
		t.Fatalf("part header layout:\n%s", g.body)
	}
}

func TestGzipResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		zw := gzip.NewWriter(w)
		zw.Write([]byte("zipped"))
		zw.Close()
	}))
	defer srv.Close()
	e := New(Options{})
	for _, hs := range [][]parser.Header{nil, hdr("Accept-Encoding", "gzip")} {
		resp := do(t, e, &env.Request{URL: srv.URL, Headers: hs})
		if string(resp.Body) != "zipped" {
			t.Fatalf("headers %v: body %q", hs, resp.Body)
		}
	}
}

func TestTLS(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, r.Proto)
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()

	if _, err := New(Options{}).Do(context.Background(), &env.Request{URL: srv.URL}); err == nil ||
		!strings.Contains(err.Error(), "certificate") {
		t.Fatalf("self-signed without --insecure: err = %v", err)
	}
	e := New(Options{Insecure: true})
	if resp := do(t, e, &env.Request{URL: srv.URL}); string(resp.Body) != "HTTP/2.0" || resp.Proto != "HTTP/2.0" {
		t.Fatalf("default over TLS: %q %q", resp.Body, resp.Proto)
	}
	if resp := do(t, e, &env.Request{URL: srv.URL, HTTPVersion: "HTTP/1.1"}); string(resp.Body) != "HTTP/1.1" {
		t.Fatalf("HTTP/1.1 forced: %q", resp.Body)
	}
	if resp := do(t, e, &env.Request{URL: srv.URL, HTTPVersion: "HTTP/2"}); string(resp.Body) != "HTTP/2.0" {
		t.Fatalf("HTTP/2: %q", resp.Body)
	}
}

func TestTimeouts(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slowbody" {
			w.Write([]byte("start"))
			w.(http.Flusher).Flush()
		}
		select {
		case <-release:
		case <-time.After(5 * time.Second):
		}
	}))
	defer srv.Close()
	defer close(release)

	e := New(Options{SocketTimeout: 100 * time.Millisecond})
	for _, p := range []string{"/slowheaders", "/slowbody"} {
		start := time.Now()
		_, err := e.Do(context.Background(), &env.Request{URL: srv.URL + p})
		if err == nil || !IsTimeout(err) {
			t.Fatalf("%s: want timeout, got %v", p, err)
		}
		if d := time.Since(start); d > 2*time.Second {
			t.Fatalf("%s: took %v", p, d)
		}
	}

	// Context cancellation.
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := New(Options{}).Do(ctx, &env.Request{URL: srv.URL + "/slowheaders"}); err == nil {
		t.Fatal("want ctx error")
	}

	// Connect timeout: a non-routable address.
	e = New(Options{ConnectTimeout: 100 * time.Millisecond})
	start := time.Now()
	if _, err := e.Do(context.Background(), &env.Request{URL: "http://10.255.255.1:81/"}); err == nil {
		t.Fatal("want connect error")
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("connect timeout took %v", d)
	}
}

func TestParseContentType(t *testing.T) {
	tests := []struct{ in, mt, cs string }{
		{"", "", ""},
		{"text/plain", "text/plain", ""},
		{"Application/JSON; charset=utf-8", "application/json", "utf-8"},
		{"text/html; charset=\"ISO-8859-1\"; bad", "text/html", "ISO-8859-1"},
	}
	for _, tc := range tests {
		mt, cs := ParseContentType(tc.in)
		if mt != tc.mt || cs != tc.cs {
			t.Errorf("%q: %q %q", tc.in, mt, cs)
		}
	}
}
