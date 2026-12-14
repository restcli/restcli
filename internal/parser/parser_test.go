package parser

import (
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func testdataDir(t *testing.T, sub string) string {
	t.Helper()
	d, err := filepath.Abs(filepath.Join("..", "..", "testdata", sub))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func eq(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s:\n got  %#v\n want %#v", what, got, want)
	}
}

func names(f *File) []string {
	var out []string
	for _, r := range f.Requests {
		out = append(out, r.Name)
	}
	return out
}

func TestSyntaxFixtures(t *testing.T) {
	dir := testdataDir(t, "syntax")
	p := func(rel string) string { return filepath.Join(dir, rel) }

	tests := []struct {
		file  string
		check func(t *testing.T, f *File)
	}{
		{"naming.http", func(t *testing.T, f *File) {
			eq(t, "names", names(f), []string{"", "Titled request", "named", "eqname", "spaced"})
			eq(t, "title", f.Requests[2].Title, "Title is overridden")
		}},
		{"request-line.http", func(t *testing.T, f *File) {
			type rl struct{ M, U, V string }
			var got []rl
			for _, r := range f.Requests {
				got = append(got, rl{r.Method, r.URL, r.HTTPVersion})
			}
			eq(t, "request lines", got, []rl{
				{"GET", "https://example.com/a", ""},
				{"POST", "https://example.com/b", "HTTP/1.1"},
				{"GET", "https://example.com/c", "HTTP/2"},
				{"GET", "https://example.com/d?a=1&b={{b}}", ""},
				{"GET", "https://example.com/ip eq+ 10", ""},
				{"GET", "/ip", ""},
			})
			eq(t, "host header", f.Requests[5].Headers, []Header{{"Host", "example.com", 20}})
			eq(t, "line", f.Requests[3].Line, 11)
		}},
		{"headers-body.http", func(t *testing.T, f *File) {
			r := f.Requests[0]
			eq(t, "headers", r.Headers, []Header{
				{"Content-Type", "application/json", 3},
				{"X-Multi", "one", 5},
				{"X-Multi", "two", 6},
			})
			eq(t, "multi", HeaderValues(r.Headers, "x-multi"), []string{"one", "two"})
			eq(t, "body", r.Body, &Body{Segments: []Segment{{Text: "{\n  \"id\": 1,\n  \"name\": \"{{name}}\"\n}", Line: 8}}})
			r = f.Requests[1]
			eq(t, "no body", r.Body, (*Body)(nil))
			eq(t, "headers2", len(r.Headers), 1)
			eq(t, "handler", r.ResponseScripts, []Script{{Inline: ` client.log("x"); `, Line: 17}})
		}},
		{"body-file.http", func(t *testing.T, f *File) {
			eq(t, "file body", f.Requests[0].Body, &Body{Segments: []Segment{{File: p("data/body.json"), Line: 5}}})
			eq(t, "mixed body", f.Requests[1].Body, &Body{Segments: []Segment{
				{Text: "prefix", Line: 10},
				{File: p("data/body.json"), Line: 11},
				{Text: "suffix", Line: 12},
			}})
		}},
		{"multipart.http", func(t *testing.T, f *File) {
			r := f.Requests[0]
			eq(t, "multipart", r.Body, &Body{Multipart: &Multipart{
				Boundary: "WebAppBoundary",
				Parts: []Part{
					{
						Headers: []Header{
							{"Content-Disposition", `form-data; name="field"`, 6},
							{"Content-Type", "text/plain", 7},
						},
						Segments: []Segment{{Text: "value {{v}}", Line: 9}},
						Line:     5,
					},
					{
						Headers: []Header{
							{"Content-Disposition", `form-data; name="data"; filename="body.json"`, 11},
							{"Content-Type", "application/json", 12},
						},
						Segments: []Segment{{File: p("data/body.json"), Line: 14}},
						Line:     10,
					},
				},
			}})
			eq(t, "handler", len(r.ResponseScripts), 1)
		}},
		{"scripts.http", func(t *testing.T, f *File) {
			r := f.Requests[0]
			eq(t, "pre inline", r.PreScripts, []Script{{Inline: "\n  request.variables.set(\"id\", \"42\");\n", Line: 2}})
			eq(t, "url", r.URL, "https://example.com/items/{{id}}")
			eq(t, "line", r.Line, 5)
			eq(t, "resp inline", r.ResponseScripts, []Script{{
				Inline: "\nclient.test(\"ok\", function() {\n  client.assert(response.status === 200);\n});\n",
				Line:   7,
			}})
			r = f.Requests[1]
			eq(t, "pre file", r.PreScripts, []Script{{Path: p("scripts/pre.js"), Line: 14}})
			eq(t, "resp file", r.ResponseScripts, []Script{{Path: p("scripts/handler.js"), Line: 17}})
			r = f.Requests[2]
			eq(t, "one-line", r.ResponseScripts, []Script{{Inline: ` client.global.set("k", "v"); `, Line: 22}})
			eq(t, "no body", r.Body, (*Body)(nil))
		}},
		{"directives.http", func(t *testing.T, f *File) {
			eq(t, "all", f.Requests[0].Directives, Directives{
				NoRedirect: true, NoCookieJar: true, NoLog: true,
				Other: map[string]string{"timeout": "5"},
			})
			eq(t, "none", f.Requests[1].Directives, Directives{})
		}},
		{"variables.http", func(t *testing.T, f *File) {
			eq(t, "vars", f.Variables, []Variable{{"host", "https://example.com", 1}, {"token", "abc", 2}})
			eq(t, "url", f.Requests[0].URL, "{{host}}/me")
			eq(t, "count", len(f.Requests), 1)
		}},
	}
	for _, tc := range tests {
		t.Run(tc.file, func(t *testing.T) {
			f, err := ParseFile(p(tc.file))
			if err != nil {
				t.Fatal(err)
			}
			eq(t, "path", f.Path, p(tc.file))
			tc.check(t, f)
		})
	}
}

// TestLegacyFixtures checks that every fixture ported from the Kotlin implementation
// parses, with the expected request count and a few spot checks.
func TestLegacyFixtures(t *testing.T) {
	dir := testdataDir(t, "requests")
	tests := []struct {
		file  string
		count int
		check func(t *testing.T, f *File)
	}{
		{"get-requests.http", 9, func(t *testing.T, f *File) {
			eq(t, "url", f.Requests[0].URL, "https://httpbin.org/ip eq+ 10")
			eq(t, "star", f.Requests[4].URL, "*")
			eq(t, "no-redirect", f.Requests[7].Directives.NoRedirect, true)
			eq(t, "handler", len(f.Requests[7].ResponseScripts), 1)
		}},
		{"post-requests.http", 4, func(t *testing.T, f *File) {
			mp := f.Requests[2].Body.Multipart
			if mp == nil || len(mp.Parts) != 2 {
				t.Fatalf("multipart: %#v", f.Requests[2].Body)
			}
			eq(t, "file part", mp.Parts[1].Segments[0].File, filepath.Join(dir, "request-form-data.json"))
			eq(t, "form body", f.Requests[1].Body.Segments[0].Text, "id=999&value=content")
		}},
		{"requests-bad-ssl.http", 3, nil},
		{"requests-share-var-between-files1.http", 1, nil},
		{"requests-share-var-between-files2.http", 1, func(t *testing.T, f *File) {
			eq(t, "url", f.Requests[0].URL, "https://httpbin.org/get?id={{my_variable}}")
		}},
		{"requests-simple.http", 1, nil},
		{"requests-with-authorization.http", 7, func(t *testing.T, f *File) {
			eq(t, "auth", f.Requests[2].Headers[0].Value, "Basic    {{username}} {{password}}")
		}},
		{"requests-with-failing-test.http", 1, nil},
		{"requests-with-failing-tests.http", 7, func(t *testing.T, f *File) {
			// Last script ends at EOF with `%}` and no trailing newline.
			eq(t, "last script", f.Requests[6].ResponseScripts[0].Inline, "\nresponse.body.undified_field.hasOwnProperty(\"dummy\")\n")
			eq(t, "head", f.Requests[5].Method, "HEAD")
		}},
		{"requests-with-name.http", 4, func(t *testing.T, f *File) {
			eq(t, "names", names(f), []string{"request1", "request2", "request3", "request4"})
			eq(t, "no-redirect", f.Requests[0].Directives.NoRedirect, true)
		}},
		{"requests-with-passing-test.http", 1, nil},
		{"requests-with-tests.http", 3, nil},
	}
	for _, tc := range tests {
		t.Run(tc.file, func(t *testing.T) {
			f, err := ParseFile(filepath.Join(dir, tc.file))
			if err != nil {
				t.Fatal(err)
			}
			if len(f.Requests) != tc.count {
				t.Fatalf("requests = %d, want %d (%v)", len(f.Requests), tc.count, names(f))
			}
			if tc.check != nil {
				tc.check(t, f)
			}
		})
	}
	all, _ := filepath.Glob(filepath.Join(dir, "*.http"))
	if len(all) != len(tests) {
		t.Errorf("fixtures = %d, tested = %d", len(all), len(tests))
	}
}

func TestParseInline(t *testing.T) {
	tests := []struct {
		name  string
		src   string
		check func(t *testing.T, f *File)
	}{
		{"empty", "", func(t *testing.T, f *File) { eq(t, "n", len(f.Requests), 0) }},
		{"only separators and comments", "###\n# hi\n###\n", func(t *testing.T, f *File) { eq(t, "n", len(f.Requests), 0) }},
		{"crlf and bom", "\ufeff### a\r\nPOST http://x\r\nA: b\r\n\r\nbody\r\n", func(t *testing.T, f *File) {
			r := f.Requests[0]
			eq(t, "name", r.Name, "a")
			eq(t, "headers", r.Headers, []Header{{"A", "b", 3}})
			eq(t, "body", r.Body.Segments, []Segment{{Text: "body", Line: 5}})
		}},
		{"body keeps comment-like lines", "POST http://x\n\nline1\n# hash\n// slash\n\n\n", func(t *testing.T, f *File) {
			eq(t, "body", f.Requests[0].Body.Segments[0].Text, "line1\n# hash\n// slash")
		}},
		{"lowercase-led line is url not method", "get http://x", func(t *testing.T, f *File) {
			eq(t, "method", f.Requests[0].Method, "GET")
			eq(t, "url", f.Requests[0].URL, "get http://x")
		}},
		{"custom method", "PROPFIND http://x HTTP/1.1", func(t *testing.T, f *File) {
			eq(t, "method", f.Requests[0].Method, "PROPFIND")
			eq(t, "version", f.Requests[0].HTTPVersion, "HTTP/1.1")
		}},
		{"version after continuation", "GET http://x\n  ?a=1 HTTP/2\n", func(t *testing.T, f *File) {
			eq(t, "url", f.Requests[0].URL, "http://x?a=1")
			eq(t, "version", f.Requests[0].HTTPVersion, "HTTP/2")
		}},
		{"multipart without boundary is plain", "POST http://x\nContent-Type: multipart/form-data\n\n--b\nx\n", func(t *testing.T, f *File) {
			eq(t, "multipart", f.Requests[0].Body.Multipart, (*Multipart)(nil))
		}},
		{"multiple handlers", "GET http://x\n\n> {% a %}\n> {% b %}\n", func(t *testing.T, f *File) {
			eq(t, "scripts", f.Requests[0].ResponseScripts, []Script{{Inline: " a ", Line: 3}, {Inline: " b ", Line: 4}})
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f, err := Parse("/tmp/x/test.http", []byte(tc.src))
			if err != nil {
				t.Fatal(err)
			}
			tc.check(t, f)
		})
	}
}

func TestParseErrors(t *testing.T) {
	tests := []struct {
		name string
		src  string
		line int
		msg  string
	}{
		{"missing url", "###\nGET\n", 2, "missing URL"},
		{"bad header", "GET http://x\nnot a header\n", 2, "invalid header line"},
		{"unclosed inline script", "GET http://x\n\n> {%\nclient.log(1)\n", 3, "unclosed script block"},
		{"unclosed pre script", "< {%\nx\n###\nGET http://x\n", 1, "unclosed script block"},
		{"pre script without request", "### a\n< ./pre.js\n", 2, "pre-request script without a request"},
		{"content after handler", "GET http://x\n\n> {% %}\ngarbage\n", 4, "unexpected content after response handler"},
		{"missing script path", "GET http://x\n\n>\n", 3, "missing script path"},
		{"bad multipart header", "POST http://x\nContent-Type: multipart/form-data; boundary=b\n\n--b\nbad header\n", 5, "invalid multipart header"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse("/tmp/x/test.http", []byte(tc.src))
			var pe *Error
			if !errors.As(err, &pe) {
				t.Fatalf("err = %v, want *Error", err)
			}
			wantFile, _ := filepath.Abs("/tmp/x/test.http")
			eq(t, "file", pe.File, wantFile)
			eq(t, "line", pe.Line, tc.line)
			if !strings.Contains(pe.Msg, tc.msg) {
				t.Errorf("msg = %q, want %q", pe.Msg, tc.msg)
			}
			if !strings.HasPrefix(err.Error(), pe.File+":") {
				t.Errorf("Error() = %q", err.Error())
			}
		})
	}
}

func TestParseFileMissing(t *testing.T) {
	if _, err := ParseFile(filepath.Join(t.TempDir(), "nope.http")); err == nil {
		t.Fatal("want error")
	}
}
