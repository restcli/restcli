package script

import (
	"encoding/json"
	"errors"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/dop251/goja"

	"github.com/restcli/restcli/v3/internal/env"
	"github.com/restcli/restcli/v3/internal/httpexec"
)

// session is the per-run bridge state between Go and one VM.
type session struct {
	vm      *goja.Runtime
	src     Source
	res     *Result
	globals *Store

	jsonParse     goja.Callable
	jsonStringify goja.Callable

	// live holds the JS objects handed out by / given to client.global in this
	// run, so mutations after set/get are visible (as in ijhttp) and are
	// written back to the store when the script ends.
	live map[string]*goja.Object

	// testLogs is non-nil while a client.test function runs.
	testLogs *[]string

	rejections []*goja.Promise
}

func newSession(vm *goja.Runtime, src Source, res *Result, globals *Store) *session {
	s := &session{vm: vm, src: src, res: res, globals: globals, live: map[string]*goja.Object{}}
	j := vm.Get("JSON").ToObject(vm)
	s.jsonParse, _ = goja.AssertFunction(j.Get("parse"))
	s.jsonStringify, _ = goja.AssertFunction(j.Get("stringify"))
	vm.SetPromiseRejectionTracker(func(p *goja.Promise, op goja.PromiseRejectionOperation) {
		switch op {
		case goja.PromiseRejectionReject:
			s.rejections = append(s.rejections, p)
		case goja.PromiseRejectionHandle:
			for i, q := range s.rejections {
				if q == p {
					s.rejections = append(s.rejections[:i], s.rejections[i+1:]...)
					break
				}
			}
		}
	})
	return s
}

func (s *session) firstUnhandledRejection() (goja.Value, bool) {
	if len(s.rejections) == 0 {
		return nil, false
	}
	return s.rejections[0].Result(), true
}

func (s *session) set(obj *goja.Object, name string, v any) {
	if err := obj.Set(name, v); err != nil {
		panic(err)
	}
}

func (s *session) fn(obj *goja.Object, name string, f func(goja.FunctionCall) goja.Value) {
	s.set(obj, name, f)
}

// ---- client ----

func (s *session) installClient(handler bool) {
	vm := s.vm
	client := vm.NewObject()
	s.fn(client, "log", func(c goja.FunctionCall) goja.Value {
		s.log(c.Arguments)
		return goja.Undefined()
	})
	if handler {
		s.fn(client, "test", s.clientTest)
		s.fn(client, "assert", s.clientAssert)
		s.fn(client, "setNextRequest", func(c goja.FunctionCall) goja.Value {
			s.res.NextRequest = c.Argument(0).String()
			s.res.HasNextRequest = true
			return goja.Undefined()
		})
	}
	s.set(client, "global", s.globalObject())
	s.set(vm.GlobalObject(), "client", client)

	// ijhttp's GraalVM context also has `console`; map it onto client.log.
	console := vm.NewObject()
	for _, n := range []string{"log", "info", "warn", "error", "debug"} {
		s.fn(console, n, func(c goja.FunctionCall) goja.Value {
			s.log(c.Arguments)
			return goja.Undefined()
		})
	}
	s.set(vm.GlobalObject(), "console", console)
}

func (s *session) log(args []goja.Value) {
	parts := make([]string, len(args))
	for i, a := range args {
		parts[i] = s.logString(a)
	}
	line := strings.Join(parts, " ")
	s.res.Logs = append(s.res.Logs, line)
	if s.testLogs != nil {
		*s.testLogs = append(*s.testLogs, line)
	}
}

// logString renders strings verbatim and objects/arrays as JSON.
func (s *session) logString(v goja.Value) string {
	if obj, ok := v.(*goja.Object); ok {
		if _, isFn := goja.AssertFunction(obj); !isFn && obj.ClassName() != "Error" {
			if r, err := s.jsonStringify(goja.Undefined(), obj); err == nil && !goja.IsUndefined(r) {
				return r.String()
			}
		}
	}
	return valueString(v)
}

func (s *session) clientTest(c goja.FunctionCall) goja.Value {
	t := Test{Name: c.Argument(0).String(), Passed: true}
	logs := []string{}
	if f, ok := goja.AssertFunction(c.Argument(1)); ok {
		prev := s.testLogs
		s.testLogs = &logs
		_, err := f(goja.Undefined())
		s.testLogs = prev
		if err != nil {
			var ie *goja.InterruptedError
			var so *goja.StackOverflowError
			if errors.As(err, &ie) || errors.As(err, &so) {
				panic(err) // uncatchable: abort the whole script
			}
			t.Passed = false
			t.File = s.src.File
			var ex *goja.Exception
			if errors.As(err, &ex) {
				t.Message = valueString(ex.Value())
				t.Line = s.frameLine(ex.Stack())
			} else {
				t.Message = err.Error()
			}
		}
	}
	if len(logs) > 0 {
		t.Logs = logs
	}
	s.res.Tests = append(s.res.Tests, t)
	return goja.Undefined()
}

func (s *session) clientAssert(c goja.FunctionCall) goja.Value {
	if c.Argument(0).ToBoolean() {
		return goja.Undefined()
	}
	msg := "Assert failed"
	if m := c.Argument(1); !goja.IsUndefined(m) && !goja.IsNull(m) {
		msg = m.String()
	}
	ctor, _ := goja.AssertConstructor(s.vm.Get("Error"))
	errObj, err := ctor(nil, s.vm.ToValue(msg))
	if err != nil {
		panic(err)
	}
	s.set(errObj, "name", "AssertionError")
	panic(errObj)
}

// ---- client.global ----

func (s *session) globalObject() *goja.Object {
	g := s.vm.NewObject()
	s.fn(g, "set", func(c goja.FunctionCall) goja.Value {
		name, v := c.Argument(0).String(), c.Argument(1)
		delete(s.live, name)
		s.globals.Set(name, s.export(v))
		if obj, ok := v.(*goja.Object); ok {
			s.live[name] = obj
		}
		return goja.Undefined()
	})
	s.fn(g, "get", func(c goja.FunctionCall) goja.Value {
		name := c.Argument(0).String()
		if obj, ok := s.live[name]; ok {
			return obj
		}
		v, ok := s.globals.Get(name)
		if !ok {
			return goja.Undefined()
		}
		jv := s.toJS(v)
		if obj, ok := jv.(*goja.Object); ok {
			s.live[name] = obj
		}
		return jv
	})
	s.fn(g, "isEmpty", func(goja.FunctionCall) goja.Value {
		s.flushGlobals()
		return s.vm.ToValue(s.globals.Len() == 0)
	})
	s.fn(g, "clear", func(c goja.FunctionCall) goja.Value {
		name := c.Argument(0).String()
		delete(s.live, name)
		s.globals.Delete(name)
		return goja.Undefined()
	})
	s.fn(g, "clearAll", func(goja.FunctionCall) goja.Value {
		s.live = map[string]*goja.Object{}
		s.globals.Clear()
		return goja.Undefined()
	})
	return g
}

// flushGlobals writes live objects back to the store.
func (s *session) flushGlobals() {
	for name, obj := range s.live {
		s.globals.Set(name, s.export(obj))
	}
}

// ---- request (pre-request scripts) ----

func (s *session) installRequest(vars *Store, environ env.Source) {
	if vars == nil {
		vars = NewStore()
	}
	req := s.vm.NewObject()
	variables := s.vm.NewObject()
	s.fn(variables, "set", func(c goja.FunctionCall) goja.Value {
		name := c.Argument(0).String()
		v := s.export(c.Argument(1))
		vars.Set(name, v)
		if s.res.RequestVars == nil {
			s.res.RequestVars = map[string]any{}
		}
		s.res.RequestVars[name] = v
		return goja.Undefined()
	})
	s.fn(variables, "get", func(c goja.FunctionCall) goja.Value {
		v, ok := vars.Get(c.Argument(0).String())
		if !ok {
			return goja.Undefined()
		}
		return s.toJS(v)
	})
	environment := s.vm.NewObject()
	s.fn(environment, "get", func(c goja.FunctionCall) goja.Value {
		if environ == nil {
			return goja.Null()
		}
		v, ok := environ.Lookup(c.Argument(0).String())
		if !ok {
			return goja.Null() // ijhttp returns null for unknown env vars
		}
		return s.vm.ToValue(v)
	})
	s.set(req, "variables", variables)
	s.set(req, "environment", environment)
	s.set(s.vm.GlobalObject(), "request", req)
}

// ---- response ----

func (s *session) installResponse(r *httpexec.Response) {
	if r == nil {
		r = &httpexec.Response{}
	}
	vm := s.vm
	resp := vm.NewObject()
	s.set(resp, "status", r.Status)
	s.set(resp, "body", s.responseBody(r))

	headers := vm.NewObject()
	s.fn(headers, "valueOf", func(c goja.FunctionCall) goja.Value {
		vs := r.HeaderValues(c.Argument(0).String())
		if len(vs) == 0 {
			return goja.Null()
		}
		return vm.ToValue(vs[0])
	})
	s.fn(headers, "valuesOf", func(c goja.FunctionCall) goja.Value {
		vs := r.HeaderValues(c.Argument(0).String())
		items := make([]any, len(vs))
		for i, v := range vs {
			items[i] = v
		}
		return vm.NewArray(items...)
	})
	s.set(resp, "headers", headers)

	ct := vm.NewObject()
	s.set(ct, "mimeType", r.MimeType)
	s.set(ct, "charset", canonicalCharset(r.Charset))
	s.set(resp, "contentType", ct)

	s.set(vm.GlobalObject(), "response", resp)
}

// responseBody follows ijhttp: application/json and */*+json bodies are parsed
// (empty → null, malformed → the raw string); binary media types (isBinaryMime)
// are an array of byte values 0–255; everything else (incl. XML) is a string.
func (s *session) responseBody(r *httpexec.Response) goja.Value {
	if isBinaryMime(r.MimeType) {
		arr := make([]any, len(r.Body))
		for i, b := range r.Body {
			arr[i] = int64(b)
		}
		return s.vm.NewArray(arr...)
	}
	text := bodyString(r.Body)
	if !isJSONMime(r.MimeType) {
		return s.vm.ToValue(text)
	}
	if strings.TrimSpace(text) == "" {
		return goja.Null()
	}
	if !json.Valid(r.Body) {
		return s.vm.ToValue(text)
	}
	// Validated in Go; JSON.parse builds native JS values and keeps key order.
	v, err := s.jsonParse(goja.Undefined(), s.vm.ToValue(text))
	if err != nil {
		return s.vm.ToValue(text)
	}
	return v
}

func isJSONMime(m string) bool {
	return m == "application/json" || (strings.HasSuffix(m, "+json") && strings.Contains(m, "/"))
}

// textApplication lists application/* subtypes treated as text (string body).
var textApplication = map[string]bool{
	"javascript": true, "ecmascript": true, "x-javascript": true, "x-www-form-urlencoded": true,
	"yaml": true, "x-yaml": true, "graphql": true, "x-ndjson": true, "ndjson": true,
	"toml": true, "sql": true, "csv": true, "x-sh": true, "x-httpd-php": true, "problem+json": true,
	"xhtml+xml": true, "rtf": true, "jsonl": true, "json-seq": true, "x-tex": true,
}

// isBinaryMime reports whether a response body is exposed as a byte array:
// image/*, audio/*, video/*, font/*, multipart/* and application/* except JSON,
// XML and known text formats (ijhttp exposes these as an array of bytes). A
// missing or unknown top-level type stays a string.
func isBinaryMime(m string) bool {
	top, sub, ok := strings.Cut(strings.ToLower(m), "/")
	if !ok || strings.HasSuffix(sub, "+xml") || strings.HasSuffix(sub, "+json") {
		return false
	}
	switch top {
	case "image", "audio", "video", "font", "multipart":
		return true
	case "application":
		if sub == "json" || sub == "xml" || strings.HasSuffix(sub, "+json") || strings.HasSuffix(sub, "+xml") ||
			strings.HasSuffix(sub, "+yaml") || textApplication[sub] {
			return false
		}
		return true
	}
	return false
}

func bodyString(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	return strings.ToValidUTF8(string(b), "�")
}

// canonicalCharset mimics Java's Charset.name() for common charsets
// (ijhttp reports `UTF-8` for `charset=utf-8`).
func canonicalCharset(c string) string {
	l := strings.ToLower(c)
	switch {
	case c == "":
		return ""
	case strings.HasPrefix(l, "windows-"):
		return l
	case l == "utf8":
		return "UTF-8"
	case l == "latin1":
		return "ISO-8859-1"
	}
	return strings.ToUpper(c)
}

// ---- conversions ----

// export converts a JS value into a JSON-able Go value: nil for
// null/undefined/functions/NaN, string, bool, float64, or map[string]any /
// []any (via JSON.stringify, so toJSON, Dates etc. behave as in JSON).
func (s *session) export(v goja.Value) any {
	if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return nil
	}
	if _, ok := v.(*goja.Object); !ok {
		switch x := v.Export().(type) {
		case string, bool:
			return x
		case int64:
			return float64(x)
		case float64:
			if math.IsNaN(x) || math.IsInf(x, 0) {
				return nil
			}
			return x
		default:
			return v.String() // symbols, bigint
		}
	}
	r, err := s.jsonStringify(goja.Undefined(), v)
	if err != nil || r == nil || goja.IsUndefined(r) {
		return nil
	}
	var out any
	if err := json.Unmarshal([]byte(r.String()), &out); err != nil {
		return nil
	}
	return out
}

// toJS converts a JSON-able Go value into a native JS value.
func (s *session) toJS(v any) goja.Value {
	switch v.(type) {
	case nil:
		return goja.Null()
	case string, bool, float64, int, int64:
		return s.vm.ToValue(v)
	}
	b, err := json.Marshal(v)
	if err != nil {
		return goja.Undefined()
	}
	r, err := s.jsonParse(goja.Undefined(), s.vm.ToValue(string(b)))
	if err != nil {
		return goja.Undefined()
	}
	return r
}

// valueString is String(v) as JS would print it for a thrown value.
func valueString(v goja.Value) string {
	if v == nil {
		return "undefined"
	}
	return v.String()
}
