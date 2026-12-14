package env

import (
	"errors"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/restcli/restcli/v3/internal/parser"
)

func writeFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	pub := writeFile(t, dir, PublicFileName, `{
	  "$shared": {"s": "shared", "s2": "shared", "p": "shared"},
	  "dev": {"p": "public", "pv": "public", "s2": "public", "num": 42, "f": 1.5, "b": true, "n": null,
	          "obj": {"b": [1, "x"], "a": {}}, "arr": [], "ref": "R-{{p}}"},
	  "prod": {"p": "prod"}
	}`)
	priv := writeFile(t, dir, PrivateFileName, `{"dev": {"p": "private", "pp": "private"}, "$shared": {"s2": "privshared"}}`)

	e, err := Load(LoadOptions{
		Name: "dev", PublicFile: pub, PrivateFile: priv,
		PublicVars:  map[string]string{"pv": "cliV", "p": "cliV", "only": "V"},
		PrivateVars: map[string]string{"pp": "cliP"},
	})
	if err != nil {
		t.Fatal(err)
	}
	tests := map[string]string{
		"p":    "private", // private file beats -V (ijhttp)
		"pv":   "cliV",    // -V beats public file
		"pp":   "cliP",    // -P beats private file
		"only": "V",
		"s":    "shared",
		"s2":   "public",
		"num":  "42",
		"f":    "1.5",
		"b":    "true",
		"n":    "null",
		"obj":  "{\n  \"a\" : { },\n  \"b\" : [ 1, \"x\" ]\n}",
		"arr":  "[ ]",
		"ref":  "R-{{p}}", // env values are not expanded
	}
	for k, want := range tests {
		if got, ok := e.Lookup(k); !ok || got != want {
			t.Errorf("%s = %q (%v), want %q", k, got, ok, want)
		}
	}
	if v := e.Shared["s2"]; v != "privshared" {
		t.Errorf("private $shared should override public $shared: %q", v)
	}

	// Unknown env name: ignored silently, -V still applies.
	e, err = Load(LoadOptions{Name: "nope", PublicFile: pub, PublicVars: map[string]string{"x": "1"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := e.Lookup("p"); !ok { // only $shared p
		t.Error("expected $shared value")
	}
	if v, _ := e.Lookup("x"); v != "1" {
		t.Error("-V lost")
	}

	if _, err := Load(LoadOptions{Name: "dev"}); !errors.Is(err, ErrNoEnvFiles) {
		t.Errorf("want ErrNoEnvFiles, got %v", err)
	}
	if _, err := Load(LoadOptions{Name: "dev", PublicFile: filepath.Join(dir, "missing.json")}); err == nil {
		t.Error("missing explicit file must fail")
	}
	bad := writeFile(t, dir, "bad.json", `{"dev": [1]}`)
	if _, err := Load(LoadOptions{Name: "dev", PublicFile: bad}); err == nil {
		t.Error("malformed env file must fail")
	}

	p, q := Discover(dir)
	if p != pub || q != priv {
		t.Errorf("Discover = %q %q", p, q)
	}
	if p, q := Discover(t.TempDir()); p != "" || q != "" {
		t.Errorf("Discover empty dir = %q %q", p, q)
	}
}

func TestStringify(t *testing.T) {
	tests := []struct {
		in   any
		want string
	}{
		{"s", "s"}, {float64(7), "7"}, {1.25, "1.25"}, {int64(-3), "-3"}, {false, "false"}, {nil, "null"},
		{map[string]any{"x": float64(1)}, "{\n  \"x\" : 1\n}"},
		{map[string]any{"o": map[string]any{"k": "v"}}, "{\n  \"o\" : {\n    \"k\" : \"v\"\n  }\n}"},
		{[]any{float64(1), "a", nil}, `[ 1, "a", null ]`},
	}
	for _, tt := range tests {
		if got := Stringify(tt.in); got != tt.want {
			t.Errorf("Stringify(%#v) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestLayersPrecedence(t *testing.T) {
	e := &Env{
		Public:  map[string]string{"a": "public", "b": "public", "c": "public", "d": "public", "e": "public"},
		Private: map[string]string{"a": "private", "b": "private", "c": "private", "d": "private"},
		Shared:  map[string]string{"a": "shared", "f": "shared"},
	}
	l := Layers{
		RequestVars: Map{"a": "reqvar"},
		FileVars:    Map{"a": "file", "b": "file"},
		Globals:     Map{"a": "global", "b": "global", "c": "global"},
		Env:         e,
	}
	want := map[string]string{"a": "reqvar", "b": "file", "c": "global", "d": "private", "e": "public", "f": "shared"}
	for k, w := range want {
		if v, _ := l.Lookup(k); v != w {
			t.Errorf("%s = %q, want %q", k, v, w)
		}
	}
	if _, ok := (Layers{}).Lookup("x"); ok {
		t.Error("empty layers resolved something")
	}
}

func TestSubstitute(t *testing.T) {
	var unresolved []string
	r := &Resolver{
		Vars:       Map{"host": "http://h", "v": "{{host}}", "e": ""},
		Dynamic:    &Dynamic{Now: func() time.Time { return time.Unix(1700000000, 0) }},
		Unresolved: func(n string) { unresolved = append(unresolved, n) },
	}
	tests := []struct{ in, want string }{
		{"{{host}}/a", "http://h/a"},
		{"[{{ host }}]", "[http://h]"},
		{"{{v}}", "{{host}}"}, // no recursive expansion
		{"x{{nope}}y", "x{{nope}}y"},
		{"{{$foo}}", "{{$foo}}"},
		{"{{e}}|", "|"},
		{"{{$timestamp}}", "1700000000"},
		{"{{{host}}}", "{http://h}"},
		{"no vars", "no vars"},
	}
	for _, tt := range tests {
		if got := r.Substitute(tt.in); got != tt.want {
			t.Errorf("Substitute(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
	if strings.Join(unresolved, ",") != "nope,$foo" {
		t.Errorf("unresolved = %v", unresolved)
	}
}

func TestEvalFileVars(t *testing.T) {
	vars := []parser.Variable{
		{Name: "fwd", Value: "W-{{later}}"},
		{Name: "g", Value: "G-{{gg}}"},
		{Name: "u", Value: "U-{{undef}}"},
		{Name: "later", Value: "L"},
		{Name: "self", Value: "{{self}}x"},
		{Name: "c1", Value: "{{c2}}1"},
		{Name: "c2", Value: "{{c1}}2"},
		{Name: "id", Value: "{{$uuid}}"},
		{Name: "dup", Value: "first"},
		{Name: "dup", Value: "second"},
		{Name: "unk", Value: "{{$nope}}"},
	}
	lower := Layers{Globals: Map{"gg": "glob"}, Env: &Env{Public: map[string]string{"later": "envlater"}}}
	m := EvalFileVars(vars, lower, &Dynamic{Rand: rand.New(rand.NewPCG(1, 2))})
	want := map[string]string{"fwd": "W-L", "g": "G-glob", "u": "U-", "later": "L", "self": "x", "dup": "second", "unk": ""}
	for k, w := range want {
		if m[k] != w {
			t.Errorf("%s = %q, want %q", k, m[k], w)
		}
	}
	if !strings.HasSuffix(m["c1"], "1") || !strings.HasSuffix(m["c2"], "2") {
		t.Errorf("cycle: c1=%q c2=%q", m["c1"], m["c2"])
	}
	if len(m["id"]) != 36 {
		t.Errorf("id = %q", m["id"])
	}
}

func TestDynamic(t *testing.T) {
	now := time.Date(2026, 12, 14, 4, 5, 8, 496305959, time.UTC)
	d := &Dynamic{Now: func() time.Time { return now }, Rand: rand.New(rand.NewPCG(7, 9))}
	uuidRe := `^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`
	tests := []struct{ name, re string }{
		{"$uuid", uuidRe},
		{"$random.uuid", uuidRe},
		{"$timestamp", `^1797221108$`},
		{"$isoTimestamp", `^2026-12-14T04:05:08\.496305959Z$`},
		{"$randomInt", `^\d{1,3}$`},
		{"$random.integer(1, 5)", `^[1-4]$`},
		{"$random.integer(10)", `^\d$`},
		{"$random.float(1,2)", `^1(\.\d+)?$`},
		{"$random.alphabetic(5)", `^[A-Za-z]{5}$`},
		{"$random.alphanumeric(6)", `^[A-Za-z0-9]{6}$`},
		{"$random.hexadecimal(4)", `^[0-9A-F]{4}$`},
		{"$random.email", `^[A-Za-z0-9]+@[A-Za-z]{5}\.[a-z]+$`},
	}
	for _, tt := range tests {
		for i := 0; i < 20; i++ {
			v, ok := d.Value(tt.name)
			if !ok || !regexp.MustCompile(tt.re).MatchString(v) {
				t.Fatalf("%s = %q (%v), want /%s/", tt.name, v, ok, tt.re)
			}
		}
	}
	a, _ := d.Value("$uuid")
	b, _ := d.Value("$uuid")
	if a == b {
		t.Error("each $uuid must be fresh")
	}
	for _, bad := range []string{"$foo", "$uuid(1)", "$random.integer(a,b)", "$random.integer(5,1)", "$random.alphabetic()", "$random.float(1)"} {
		if v, ok := d.Value(bad); ok {
			t.Errorf("%s should be unknown, got %q", bad, v)
		}
	}
	// Seeded rand is deterministic.
	d1 := &Dynamic{Rand: rand.New(rand.NewPCG(1, 1))}
	d2 := &Dynamic{Rand: rand.New(rand.NewPCG(1, 1))}
	x, _ := d1.Value("$uuid")
	y, _ := d2.Value("$uuid")
	if x != y {
		t.Error("seeded uuid not deterministic")
	}
	if NewDynamic() == nil {
		t.Fatal("nil")
	}
	if v, ok := (*Dynamic)(nil).Value("$randomInt"); !ok || v == "" {
		t.Error("nil Dynamic must use defaults")
	}
}

func TestIsoInstant(t *testing.T) {
	tests := []struct {
		ns   int
		want string
	}{{0, "2026-01-02T03:04:05Z"}, {5e8, "2026-01-02T03:04:05.500Z"}, {123456000, "2026-01-02T03:04:05.123456Z"}, {1, "2026-01-02T03:04:05.000000001Z"}}
	for _, tt := range tests {
		tm := time.Date(2026, 1, 2, 3, 4, 5, tt.ns, time.FixedZone("x", 3600)).Add(time.Hour)
		if got := isoInstant(tm); got != tt.want {
			t.Errorf("isoInstant(%d) = %q, want %q", tt.ns, got, tt.want)
		}
	}
}

func TestResolveRequest(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "body.txt", "file {{v}} {{nope}}\n")
	writeFile(t, dir, "bin.dat", "\xff\xfe{{v}}")
	src := `@f = F-{{v}}
POST {{host}}/p?q={{f}}
X-A: {{ v }}
Content-Type: text/plain

inline {{v}}
< ./body.txt
tail {{$foo}}

###
POST {{host}}/mp
Content-Type: multipart/form-data; boundary=BB

--BB
Content-Disposition: form-data; name="a"

part {{v}}
--BB
Content-Disposition: form-data; name="f"; filename="{{v}}.txt"

< ./{{name}}.txt
--BB
Content-Disposition: form-data; name="b"; filename="bin.dat"

< ./bin.dat
--BB--

###
GET {{host}}/nobody
`
	f, err := parser.Parse(filepath.Join(dir, "t.http"), []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	e := &Env{Public: map[string]string{"host": "http://h", "v": "V", "name": "body", "bnd": "BB"}}
	fv := EvalFileVars(f.Variables, Layers{Env: e}, nil)
	r := &Resolver{Vars: Layers{FileVars: fv, Env: e}}

	got, err := r.ResolveRequest(f.Requests[0], nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.URL != "http://h/p?q=F-V" || got.Method != "POST" {
		t.Errorf("url = %s %q", got.Method, got.URL)
	}
	if v := parser.HeaderValues(got.Headers, "X-A"); len(v) != 1 || v[0] != "V" {
		t.Errorf("header = %v", v)
	}
	if want := "inline Vfile V {{nope}}\ntail {{$foo}}"; string(got.Body) != want {
		t.Errorf("body = %q, want %q", got.Body, want)
	}

	got, err = r.ResolveRequest(f.Requests[1], nil)
	if err != nil {
		t.Fatal(err)
	}
	mp := got.Multipart
	if mp == nil || len(mp.Parts) != 3 || got.Body != nil {
		t.Fatalf("multipart = %+v", got)
	}
	if string(mp.Parts[0].Content) != "part V" || mp.Parts[0].FileName != "" {
		t.Errorf("part0 = %q", mp.Parts[0].Content)
	}
	if string(mp.Parts[1].Content) != "file V {{nope}}\n" || mp.Parts[1].FileName != "body.txt" {
		t.Errorf("part1 = %q %q", mp.Parts[1].Content, mp.Parts[1].FileName)
	}
	if cd := parser.HeaderValues(mp.Parts[1].Headers, "Content-Disposition"); len(cd) != 1 || !strings.Contains(cd[0], `filename="V.txt"`) {
		t.Errorf("part1 headers = %v", mp.Parts[1].Headers)
	}
	if string(mp.Parts[2].Content) != "\xff\xfe{{v}}" {
		t.Errorf("binary part must be verbatim: %q", mp.Parts[2].Content)
	}

	got, err = r.ResolveRequest(f.Requests[2], nil)
	if err != nil || got.Body != nil || got.Multipart != nil || got.URL != "http://h/nobody" {
		t.Errorf("nobody = %+v, %v", got, err)
	}

	e.Public["name"] = "missing"
	if _, err := r.ResolveRequest(f.Requests[1], nil); err == nil {
		t.Error("missing body file must fail")
	}
	calls := 0
	_, err = r.ResolveRequest(f.Requests[0], func(string) ([]byte, error) { calls++; return []byte("x"), nil })
	if err != nil || calls != 1 {
		t.Errorf("custom readFile: calls=%d err=%v", calls, err)
	}
}
