package mock

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEndpoints(t *testing.T) {
	srv := httptest.NewServer(Handler())
	defer srv.Close()
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, tc := range []struct {
		path, ct string
		code     int
		contains string
	}{
		{"/get?a=1", "application/json", 200, `"a":"1"`},
		{"/status/418", "", 418, ""},
		{"/redirect/2", "", 302, ""},
		{"/cookies/set?x=1", "", 302, ""},
		{"/json", "application/json", 200, "slideshow"},
		{"/plus-json", "application/vnd.api+json", 200, `"id":"1"`},
		{"/malformed-json", "application/json", 200, "tru"},
		{"/xml", "application/xml", 200, "<slideshow"},
		{"/html", "text/html; charset=utf-8", 200, "<h1>"},
		{"/text", "text/plain; charset=utf-8", 200, "hello"},
		{"/bytes/8", "application/octet-stream", 200, ""},
		{"/delay/0", "application/json", 200, "/delay/0"},
		{"/headers", "application/json", 200, "headers"},
		{"/response-headers?X-A=1", "application/json", 200, "X-A"},
	} {
		res, err := noRedirect.Get(srv.URL + tc.path)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != tc.code || res.Header.Get("Content-Type") != tc.ct || !strings.Contains(string(b), tc.contains) {
			t.Errorf("%s: %d %q %s", tc.path, res.StatusCode, res.Header.Get("Content-Type"), b)
		}
	}
}

func TestCookiesAndEcho(t *testing.T) {
	srv := httptest.NewServer(Handler())
	defer srv.Close()
	res, err := http.Post(srv.URL+"/post", "application/json", strings.NewReader(`{"k":1}`))
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Method string         `json:"method"`
		JSON   map[string]any `json:"json"`
	}
	_ = json.NewDecoder(res.Body).Decode(&body)
	res.Body.Close()
	if body.Method != "POST" || body.JSON["k"] != float64(1) {
		t.Fatalf("%+v", body)
	}
	req, _ := http.NewRequest("GET", srv.URL+"/cookies", nil)
	req.AddCookie(&http.Cookie{Name: "a", Value: "1"})
	res, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if !strings.Contains(string(b), `"a":"1"`) {
		t.Fatalf("%s", b)
	}
}
