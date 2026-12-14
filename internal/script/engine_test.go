package script

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/restcli/restcli/v3/internal/env"
	"github.com/restcli/restcli/v3/internal/httpexec"
	"github.com/restcli/restcli/v3/internal/parser"
)

func jsonResp(mime, body string) *httpexec.Response {
	r := &httpexec.Response{
		Status: 200,
		Headers: []httpexec.Header{
			{Name: "Content-Type", Value: mime},
			{Name: "X-Mixed-Case", Value: "MC"},
			{Name: "X-Multi", Value: "one"},
			{Name: "X-Multi", Value: "two"},
		},
		Body: []byte(body),
	}
	r.MimeType, r.Charset = httpexec.ParseContentType(mime)
	return r
}

func src(code string) Source { return Source{Code: code, File: "/w/a.http", Line: 1} }

func handler(t *testing.T, code string, resp *httpexec.Response, g *Store) *Result {
	t.Helper()
	if resp == nil {
		resp = jsonResp("text/plain", "x")
	}
	return New().RunResponseHandler(src(code), resp, g)
}

// mustPass runs a handler and requires no error and all tests passing.
func mustPass(t *testing.T, code string, resp *httpexec.Response, g *Store) *Result {
	t.Helper()
	res := handler(t, code, resp, g)
	if res.Err != nil {
		t.Fatalf("script error: %+v", res.Err)
	}
	if len(res.Tests) == 0 {
		t.Fatalf("no tests ran")
	}
	for _, tt := range res.Tests {
		if !tt.Passed {
			t.Errorf("test %q failed: %s", tt.Name, tt.Message)
		}
	}
	return res
}

func names(res *Result) []string {
	var out []string
	for _, t := range res.Tests {
		out = append(out, t.Name)
	}
	return out
}

func TestResponseBody(t *testing.T) {
	cases := []struct {
		name, mime, body, check string
	}{
		{"json object", "application/json", `{"a":1,"b":[1,2]}`, `typeof response.body === "object" && response.body.a === 1 && response.body.b[1] === 2`},
		{"json charset", "application/json; charset=utf-8", `{"a":1}`, `response.body.a === 1 && response.contentType.charset === "UTF-8"`},
		{"vnd +json", "application/vnd.api+json", `{"a":1}`, `response.body.a === 1`},
		{"problem+json number", "application/problem+json", `42`, `response.body === 42`},
		{"json key order", "application/json", `{"z":1,"a":2}`, `JSON.stringify(response.body) === '{"z":1,"a":2}'`},
		{"json array", "application/json", `[1,"x"]`, `Array.isArray(response.body) && response.body.length === 2`},
		{"malformed json", "application/json", `{bad`, `response.body === "{bad"`},
		{"empty json", "application/json", ``, `response.body === null`},
		{"text/json is text", "text/json", `[1]`, `response.body === "[1]"`},
		{"text", "text/plain", `hello`, `response.body === "hello"`},
		{"xml", "application/xml", `<a/>`, `response.body === "<a/>"`},
		{"octet-stream is byte array", "application/octet-stream", "\x00\xff\x41", `Array.isArray(response.body) && JSON.stringify(response.body) === "[0,255,65]"`},
		{"image is byte array", "image/png", "AB", `Array.isArray(response.body) && response.body[0] === 65`},
		{"svg+xml is text", "image/svg+xml", "<svg/>", `response.body === "<svg/>"`},
		{"javascript is text", "application/javascript", "x()", `response.body === "x()"`},
		{"form is text", "application/x-www-form-urlencoded", "a=1", `response.body === "a=1"`},
		{"no content type", "", `{"a":1}`, `response.body === '{"a":1}' && response.contentType.mimeType === ""`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			mustPass(t, `client.test("t", function() { client.assert(`+c.check+`, JSON.stringify(response.body)); });`, jsonResp(c.mime, c.body), nil)
		})
	}
}

func TestResponseFields(t *testing.T) {
	mustPass(t, `
client.test("status", function() { client.assert(response.status === 200); });
client.test("valueOf ci", function() {
  client.assert(response.headers.valueOf("x-mixed-case") === "MC");
  client.assert(response.headers.valueOf("X-MIXED-CASE") === "MC");
  client.assert(response.headers.valueOf("x-multi") === "one");
});
client.test("missing header null", function() { client.assert(response.headers.valueOf("nope") === null); });
client.test("valuesOf", function() {
  client.assert(JSON.stringify(response.headers.valuesOf("X-MULTI")) === '["one","two"]');
  client.assert(Array.isArray(response.headers.valuesOf("nope")) && response.headers.valuesOf("nope").length === 0);
});
client.test("contentType", function() {
  client.assert(response.contentType.mimeType === "text/plain");
  client.assert(response.contentType.charset === "ISO-8859-1", response.contentType.charset);
});
`, jsonResp("text/plain; charset=latin1", "x"), nil)
}

func TestClientTestAndAssert(t *testing.T) {
	res := handler(t, `
client.test("pass", function() { client.log("in pass"); });
client.test("assert msg", function() { client.log("before"); client.assert(false, "my message"); });
client.test("assert nomsg", function() { client.assert(1 === 2); });
client.test("throw error", function() { throw new Error("thrown"); });
client.test("throw string", function() { throw "plain"; });
client.test("type error", function() { undefined.x; });
client.test("no function");
client.log("outside");
`, nil, nil)
	if res.Err != nil {
		t.Fatalf("err: %v", res.Err)
	}
	want := []Test{
		{Name: "pass", Passed: true, Logs: []string{"in pass"}},
		{Name: "assert msg", Message: "AssertionError: my message", File: "/w/a.http", Line: 3, Logs: []string{"before"}},
		{Name: "assert nomsg", Message: "AssertionError: Assert failed", File: "/w/a.http", Line: 4},
		{Name: "throw error", Message: "Error: thrown", File: "/w/a.http", Line: 5},
		{Name: "throw string", Message: "plain", File: "/w/a.http", Line: 6},
		{Name: "type error", Message: "TypeError: Cannot read property 'x' of undefined", File: "/w/a.http", Line: 7},
		{Name: "no function", Passed: true},
	}
	if !reflect.DeepEqual(res.Tests, want) {
		t.Errorf("tests:\n got %+v\nwant %+v", res.Tests, want)
	}
	if !reflect.DeepEqual(res.Logs, []string{"in pass", "before", "outside"}) {
		t.Errorf("logs = %q", res.Logs)
	}
	if !res.Failed() {
		t.Error("Failed() = false")
	}
}

func TestLogFormatting(t *testing.T) {
	res := handler(t, `client.log({a: 1}); client.log([1, "x"]); client.log("a", 2, true); client.log(null); client.log(undefined); console.log("c"); client.log(new Error("e"));`, nil, nil)
	want := []string{`{"a":1}`, `[1,"x"]`, `a 2 true`, `null`, `undefined`, `c`, `Error: e`}
	if !reflect.DeepEqual(res.Logs, want) {
		t.Errorf("logs = %q, want %q", res.Logs, want)
	}
}

func TestErrors(t *testing.T) {
	cases := []struct {
		name  string
		code  string
		line  int // Source.Line
		kind  ErrorKind
		msg   string
		eline int
		tests []string
	}{
		{"syntax", "client.test('a', function(){});\nvar = ;", 10, ErrSyntax, "SyntaxError: Unexpected token =", 11, nil},
		{"throw outside", "client.test('before', function(){});\nthrow new Error('boom');\nclient.test('after', function(){});", 20, ErrException, "Error: boom", 21, []string{"before"}},
		{"assert outside", "\n\nclient.assert(false, 'outside');", 1, ErrException, "AssertionError: outside", 3, nil},
		{"reference error", "nope();", 5, ErrException, "ReferenceError: nope is not defined", 5, nil},
		{"unhandled rejection", "Promise.reject(new Error('rej'));", 1, ErrException, "Uncaught (in promise) Error: rej", 1, nil},
		{"async throw", "(async function(){ await null; throw new Error('late'); })();", 1, ErrException, "Uncaught (in promise) Error: late", 1, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := New().RunResponseHandler(Source{Code: c.code, File: "/w/a.http", Line: c.line}, jsonResp("text/plain", ""), nil)
			if res.Err == nil {
				t.Fatalf("no error")
			}
			if res.Err.Kind != c.kind || !strings.HasPrefix(res.Err.Message, c.msg) || res.Err.Line != c.eline || res.Err.File != "/w/a.http" {
				t.Errorf("err = %+v (kind %s), want kind %s msg %q line %d", res.Err, res.Err.Kind, c.kind, c.msg, c.eline)
			}
			if !reflect.DeepEqual(names(res), c.tests) {
				t.Errorf("tests = %v, want %v", names(res), c.tests)
			}
		})
	}
}

func TestTimeout(t *testing.T) {
	cases := map[string]string{
		"loop":         "for(;;){}",
		"in test":      "client.test('spin', function(){ for(;;){} }); client.test('never', function(){});",
		"in microtask": "Promise.resolve().then(function(){ for(;;){} });",
	}
	for name, code := range cases {
		t.Run(name, func(t *testing.T) {
			e := &Engine{Timeout: 50 * time.Millisecond}
			start := time.Now()
			res := e.RunResponseHandler(src(code), jsonResp("text/plain", ""), nil)
			if time.Since(start) > 2*time.Second {
				t.Fatalf("timeout not enforced")
			}
			if res.Err == nil || res.Err.Kind != ErrTimeout || res.Err.Line != 1 {
				t.Fatalf("err = %+v", res.Err)
			}
			if len(res.Tests) != 0 {
				t.Errorf("tests = %v", names(res))
			}
		})
	}
}

func TestAsync(t *testing.T) {
	res := mustPass(t, `
Promise.resolve(1).then(function(v) { client.test("in-then " + v, function() {}); });
(async function() { await null; client.test("in-async", function() {}); })();
const f = async () => { const v = await Promise.resolve(2); client.test("await " + v, () => client.assert(v === 2)); };
f();
client.test("sync-last", function() {});
`, nil, nil)
	want := []string{"sync-last", "in-then 1", "in-async", "await 2"}
	if !reflect.DeepEqual(names(res), want) {
		t.Errorf("order = %v, want %v", names(res), want)
	}
}

func TestES6(t *testing.T) {
	mustPass(t, `
const {a, b: [x, ...rest]} = {a: 1, b: [2, 3, 4]};
let s = `+"`a=${a} x=${x}`"+`;
class P { constructor(n) { this.n = n; } get double() { return this.n * 2; } }
const sum = (...xs) => xs.reduce((p, c) => p + c, 0);
const o = {...{k: 1}, j: 2};
client.test("es6", () => {
  client.assert(s === "a=1 x=2", s);
  client.assert(rest.length === 2 && sum(...rest) === 7);
  client.assert(new P(4).double === 8);
  client.assert(o.k === 1 && o.j === 2);
  client.assert([1, 2].includes(2) && Object.entries({q: 1})[0][0] === "q");
  for (const [k, v] of new Map([["m", 1]])) client.assert(k === "m" && v === 1);
});
`, nil, nil)
}

func TestSandbox(t *testing.T) {
	mustPass(t, `
client.test("no host access", function() {
  ["require", "process", "module", "exports", "setTimeout", "setInterval", "fetch", "XMLHttpRequest", "Java", "fs"].forEach(function(n) {
    client.assert(typeof globalThis[n] === "undefined", n + " is defined");
  });
});
`, nil, nil)
}

func TestVMIsolation(t *testing.T) {
	e := New()
	g := NewStore()
	e.RunResponseHandler(src(`var leaked = 1; globalThis.alsoLeaked = 2;`), jsonResp("text/plain", ""), g)
	mustPass(t, `client.test("isolated", function() { client.assert(typeof leaked === "undefined" && typeof alsoLeaked === "undefined"); });`, nil, g)
}

func TestGlobals(t *testing.T) {
	g := NewStore()
	mustPass(t, `
client.test("empty", function() { client.assert(client.global.isEmpty()); client.assert(client.global.get("nokey") === undefined); });
client.global.set("str", "v");
client.global.set("num", 42);
client.global.set("flt", 1.5);
client.global.set("bool", true);
client.global.set("obj", {x: 1, y: [1, "two", null], z: {n: false}});
client.global.set("arr", [1, 2]);
client.global.set("nul", null);
client.global.set("undef", undefined);
client.global.set("fn", function() {});
client.global.set("gone", "x");
client.global.clear("gone");
var o = client.global.get("obj"); o.x = 2;
client.test("same script live object", function() { client.assert(client.global.get("obj").x === 2); });
var later = {k: 1}; client.global.set("later", later); later.k = 9;
client.test("not empty", function() { client.assert(!client.global.isEmpty()); });
`, nil, g)
	want := map[string]any{
		"str": "v", "num": float64(42), "flt": 1.5, "bool": true,
		"obj":   map[string]any{"x": float64(2), "y": []any{float64(1), "two", nil}, "z": map[string]any{"n": false}},
		"arr":   []any{float64(1), float64(2)},
		"later": map[string]any{"k": float64(9)},
	}
	if got := g.Snapshot(); !reflect.DeepEqual(got, want) {
		t.Fatalf("store = %#v\nwant %#v", got, want)
	}
	// Next script (fresh VM) sees the same JSON-able values.
	mustPass(t, `
client.test("round trip", function() {
  client.assert(client.global.get("str") === "v");
  client.assert(client.global.get("num") === 42 && typeof client.global.get("num") === "number");
  client.assert(client.global.get("bool") === true);
  var o = client.global.get("obj");
  client.assert(typeof o === "object" && o.x === 2 && o.y[1] === "two" && o.y[2] === null && o.z.n === false);
  client.assert(Array.isArray(client.global.get("arr")));
  client.assert(client.global.get("nul") === undefined && client.global.get("fn") === undefined);
});
client.global.clearAll();
client.test("cleared", function() { client.assert(client.global.isEmpty()); });
`, nil, g)
	if g.Len() != 0 {
		t.Errorf("store not cleared: %v", g.Snapshot())
	}
}

func TestStoreLookup(t *testing.T) {
	g := NewStore()
	g.Set("s", "v")
	g.Set("n", float64(42))
	g.Set("o", map[string]any{"x": float64(1)})
	var src env.Source = g
	for name, want := range map[string]string{"s": "v", "n": "42", "o": "{\n  \"x\" : 1\n}"} {
		if got, ok := src.Lookup(name); !ok || got != want {
			t.Errorf("Lookup(%s) = %q, %v; want %q", name, got, ok, want)
		}
	}
	if _, ok := src.Lookup("missing"); ok {
		t.Error("missing found")
	}
}

func TestSetNextRequest(t *testing.T) {
	res := handler(t, `client.setNextRequest("second"); client.setNextRequest("third");`, nil, nil)
	if !res.HasNextRequest || res.NextRequest != "third" {
		t.Errorf("next = %q %v", res.NextRequest, res.HasNextRequest)
	}
	res = handler(t, `1`, nil, nil)
	if res.HasNextRequest {
		t.Error("HasNextRequest without call")
	}
}

func TestPreRequest(t *testing.T) {
	vars := NewStore()
	vars.Set("existing", "E")
	g := NewStore()
	environ := env.Map{"host": "example.org"}
	res := New().RunPreRequest(Source{Code: `
request.variables.set("rv", "RV");
request.variables.set("obj", {a: 1});
request.variables.set("num", 7);
client.global.set("fromPre", "P");
client.log("pre " + request.variables.get("existing") + " " + request.environment.get("host"));
client.global.set("missing", String(request.variables.get("nope")) + "/" + String(request.environment.get("nope")));
`, File: "/w/a.http", Line: 3}, vars, environ, g)
	if res.Err != nil {
		t.Fatalf("err: %v", res.Err)
	}
	wantVars := map[string]any{"rv": "RV", "obj": map[string]any{"a": float64(1)}, "num": float64(7)}
	if !reflect.DeepEqual(res.RequestVars, wantVars) {
		t.Errorf("RequestVars = %#v", res.RequestVars)
	}
	if v, _ := vars.Lookup("rv"); v != "RV" {
		t.Errorf("store rv = %q", v)
	}
	if v, _ := vars.Lookup("num"); v != "7" {
		t.Errorf("store num = %q", v)
	}
	if !reflect.DeepEqual(res.Logs, []string{"pre E example.org"}) {
		t.Errorf("logs = %q", res.Logs)
	}
	if v, _ := g.Get("missing"); v != "undefined/null" {
		t.Errorf("missing = %v", v)
	}
	if v, _ := g.Get("fromPre"); v != "P" {
		t.Errorf("fromPre = %v", v)
	}
}

func TestPreRequestHasNoHandlerAPI(t *testing.T) {
	g := NewStore()
	res := New().RunPreRequest(src(`client.global.set("t", typeof client.test + "," + typeof response + "," + typeof client.setNextRequest + "," + request.environment.get("x"))`), nil, nil, g)
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	if v, _ := g.Get("t"); v != "undefined,undefined,undefined,null" {
		t.Errorf("t = %v", v)
	}
}

func TestFromScript(t *testing.T) {
	dir := t.TempDir()
	js := filepath.Join(dir, "h.js")
	if err := os.WriteFile(js, []byte("client.test('ext', function(){});\nthrow new Error('x');\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := FromScript(parser.Script{Path: js, Line: 9}, "/w/a.http")
	if err != nil {
		t.Fatal(err)
	}
	res := New().RunResponseHandler(s, jsonResp("text/plain", ""), nil)
	if res.Err == nil || res.Err.File != js || res.Err.Line != 2 {
		t.Errorf("err = %+v", res.Err)
	}
	s, _ = FromScript(parser.Script{Inline: "\nthrow 1;\n", Line: 9}, "/w/a.http")
	res = New().RunResponseHandler(s, jsonResp("text/plain", ""), nil)
	if res.Err == nil || res.Err.File != "/w/a.http" || res.Err.Line != 10 || res.Err.Message != "1" {
		t.Errorf("err = %+v", res.Err)
	}
	if _, err := FromScript(parser.Script{Path: filepath.Join(dir, "missing.js")}, ""); err == nil {
		t.Error("missing file: no error")
	}
}

// TestParsedInlineLineMapping checks the line contract with the parser.
func TestParsedInlineLineMapping(t *testing.T) {
	content := "GET http://x/\n\n> {%\n  client.test('a', function(){});\n  throw new Error('here');\n%}\n"
	f, err := parser.Parse("/w/a.http", []byte(content))
	if err != nil {
		t.Fatal(err)
	}
	s, err := FromScript(f.Requests[0].ResponseScripts[0], f.Path)
	if err != nil {
		t.Fatal(err)
	}
	res := New().RunResponseHandler(s, jsonResp("text/plain", ""), nil)
	if res.Err == nil || res.Err.Line != 5 {
		t.Errorf("err = %+v, want line 5", res.Err)
	}
}
