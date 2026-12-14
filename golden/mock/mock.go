// Package mock is the deterministic httpbin-like server used by the golden tests.
//
// It replaces the httpbin endpoints the fixtures use so that golden runs are
// hermetic and identical for ijhttp (in Docker) and restcli (local). Responses
// never contain the server's host or port, so snapshots do not depend on how the
// client reached the server. Redirect locations are relative.
package mock

import (
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// DefaultAddr is the fixed listen address used by `make golden-record` and the
// comparison tests (all interfaces so Docker can reach it via host.docker.internal).
const DefaultAddr = ":18080"

// Handler returns the mock server's handler.
func Handler() http.Handler {
	mux := http.NewServeMux()
	for _, p := range []string{"/get", "/post", "/put", "/patch", "/delete", "/anything", "/anything/"} {
		mux.HandleFunc(p, echo)
	}
	mux.HandleFunc("/status/{code}", status)
	mux.HandleFunc("/headers", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, "application/json", map[string]any{"headers": headers(r)})
	})
	mux.HandleFunc("/redirect/{n}", redirect)
	mux.HandleFunc("/redirect-to", redirectTo)
	mux.HandleFunc("/cookies", cookies)
	mux.HandleFunc("/cookies/set", setCookies)
	mux.HandleFunc("/json", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, "application/json", slideshow)
	})
	mux.HandleFunc("/plus-json", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, "application/vnd.api+json", map[string]any{"data": map[string]any{"type": "item", "id": "1"}})
	})
	mux.HandleFunc("/malformed-json", func(w http.ResponseWriter, r *http.Request) {
		raw(w, "application/json", `{"broken": tru`)
	})
	mux.HandleFunc("/empty-json", func(w http.ResponseWriter, r *http.Request) {
		raw(w, "application/json", "")
	})
	mux.HandleFunc("/text", func(w http.ResponseWriter, r *http.Request) {
		raw(w, "text/plain; charset=utf-8", "hello text")
	})
	mux.HandleFunc("/xml", func(w http.ResponseWriter, r *http.Request) {
		raw(w, "application/xml", `<?xml version="1.0"?><slideshow title="Sample"><slide>one</slide></slideshow>`)
	})
	mux.HandleFunc("/html", func(w http.ResponseWriter, r *http.Request) {
		raw(w, "text/html; charset=utf-8", "<!DOCTYPE html><html><body><h1>Hello</h1></body></html>")
	})
	mux.HandleFunc("/bytes/{n}", byteBody)
	mux.HandleFunc("/delay/{s}", delay)
	mux.HandleFunc("/response-headers", responseHeaders)
	return mux
}

// Start listens on addr (DefaultAddr when empty) and serves Handler in the
// background. The returned server is shut down with Close.
func Start(addr string) (*http.Server, error) {
	if addr == "" {
		addr = DefaultAddr
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	srv := &http.Server{Handler: Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	return srv, nil
}

var slideshow = map[string]any{
	"slideshow": map[string]any{
		"author": "Yours Truly",
		"date":   "date of publication",
		"title":  "Sample Slide Show",
		"slides": []any{
			map[string]any{"title": "Wake up to WonderWidgets!", "type": "all"},
			map[string]any{"title": "Overview", "type": "all", "items": []any{"Why WonderWidgets", "Who buys"}},
		},
	},
}

// skipHeaders are transport/client-specific request headers omitted from echoes
// so that ijhttp and restcli produce the same response bodies.
var skipHeaders = map[string]bool{
	"Host": true, "User-Agent": true, "Accept-Encoding": true, "Connection": true,
	"Content-Length": true, "Transfer-Encoding": true, "Upgrade": true, "Http2-Settings": true,
	"Cookie": true,
}

func headers(r *http.Request) map[string]string {
	out := map[string]string{}
	for k, v := range r.Header {
		if skipHeaders[k] {
			continue
		}
		out[k] = strings.Join(v, ",")
	}
	return out
}

func echo(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	args := map[string]any{}
	for k, v := range r.URL.Query() {
		args[k] = joinValues(v)
	}
	res := map[string]any{
		"method":  r.Method,
		"path":    r.URL.Path,
		"args":    args,
		"headers": headers(r),
		"data":    "",
		"form":    map[string]any{},
		"files":   map[string]any{},
		"json":    nil,
	}
	mt, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	switch {
	case strings.HasPrefix(mt, "multipart/"):
		form, files := map[string]any{}, map[string]any{}
		mr := multipart.NewReader(strings.NewReader(string(body)), params["boundary"])
		for {
			p, err := mr.NextPart()
			if err != nil {
				break
			}
			b, _ := io.ReadAll(p)
			if p.FileName() != "" {
				files[p.FormName()] = map[string]any{"filename": p.FileName(), "content": string(b)}
			} else {
				form[p.FormName()] = string(b)
			}
		}
		res["form"], res["files"] = form, files
	case mt == "application/x-www-form-urlencoded":
		form := map[string]any{}
		vals, _ := url.ParseQuery(string(body))
		for k, v := range vals {
			form[k] = joinValues(v)
		}
		res["form"] = form
	default:
		res["data"] = string(body)
		var j any
		if json.Unmarshal(body, &j) == nil {
			res["json"] = j
		}
	}
	writeJSON(w, "application/json", res)
}

func joinValues(v []string) any {
	if len(v) == 1 {
		return v[0]
	}
	return v
}

func status(w http.ResponseWriter, r *http.Request) {
	code, err := strconv.Atoi(r.PathValue("code"))
	if err != nil || code < 100 || code > 599 {
		http.Error(w, "bad status", http.StatusBadRequest)
		return
	}
	if code >= 300 && code < 400 {
		w.Header().Set("Location", "/get")
	}
	w.WriteHeader(code)
}

func redirect(w http.ResponseWriter, r *http.Request) {
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil || n < 1 {
		http.Error(w, "bad n", http.StatusBadRequest)
		return
	}
	loc := "/get"
	if n > 1 {
		loc = "/redirect/" + strconv.Itoa(n-1)
	}
	w.Header().Set("Location", loc)
	w.WriteHeader(http.StatusFound)
}

func redirectTo(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	code, _ := strconv.Atoi(q.Get("status_code"))
	if code < 300 || code > 399 {
		code = http.StatusFound
	}
	w.Header().Set("Location", q.Get("url"))
	w.WriteHeader(code)
}

func cookies(w http.ResponseWriter, r *http.Request) {
	c := map[string]any{}
	for _, ck := range r.Cookies() {
		c[ck.Name] = ck.Value
	}
	writeJSON(w, "application/json", map[string]any{"cookies": c})
}

func setCookies(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		http.SetCookie(w, &http.Cookie{Name: k, Value: q.Get(k), Path: "/"})
	}
	w.Header().Set("Location", "/cookies")
	w.WriteHeader(http.StatusFound)
}

func byteBody(w http.ResponseWriter, r *http.Request) {
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil || n < 0 || n > 100*1024 {
		http.Error(w, "bad n", http.StatusBadRequest)
		return
	}
	b := make([]byte, n)
	x := uint32(42)
	for i := range b {
		x = x*1664525 + 1013904223
		b[i] = byte(x >> 24)
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	_, _ = w.Write(b)
}

func delay(w http.ResponseWriter, r *http.Request) {
	s, err := strconv.ParseFloat(r.PathValue("s"), 64)
	if err != nil || s < 0 {
		http.Error(w, "bad delay", http.StatusBadRequest)
		return
	}
	s = min(s, 10)
	select {
	case <-time.After(time.Duration(s * float64(time.Second))):
	case <-r.Context().Done():
		return
	}
	echo(w, r)
}

// responseHeaders sets every query parameter as a response header (repeated
// keys become repeated header fields) and echoes them as JSON.
func responseHeaders(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	for k, vs := range q {
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	args := map[string]any{}
	for k, v := range q {
		args[k] = joinValues(v)
	}
	writeJSON(w, "application/json", args)
}

func raw(w http.ResponseWriter, ct, body string) {
	w.Header().Set("Content-Type", ct)
	_, _ = io.WriteString(w, body)
}

func writeJSON(w http.ResponseWriter, ct string, v any) {
	b, _ := json.Marshal(v)
	raw(w, ct, string(b))
}
