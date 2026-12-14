package cli

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/restcli/restcli/v3/internal/report"
)

func TestParse(t *testing.T) {
	tests := []struct {
		name  string
		args  []string
		check func(t *testing.T, o *Options)
	}{
		{"files and interleaved options", []string{"a.http", "--insecure", "b.http", "-L", "VERBOSE"}, func(t *testing.T, o *Options) {
			if !reflect.DeepEqual(o.Files, []string{"a.http", "b.http"}) || !o.Insecure || o.LogLevel != report.LogVerbose {
				t.Errorf("%+v", o)
			}
		}},
		{"long with = and space", []string{"--env=dev", "--env-file", "pub.json", "--private-env-file=priv.json", "a.http"}, func(t *testing.T, o *Options) {
			if o.EnvName != "dev" || o.PublicFile != "pub.json" || o.PrivateFile != "priv.json" {
				t.Errorf("%+v", o)
			}
		}},
		{"short forms", []string{"-e=dev", "-vpub.json", "-p", "priv.json", "-Lheaders", "a.http"}, func(t *testing.T, o *Options) {
			if o.EnvName != "dev" || o.PublicFile != "pub.json" || o.PrivateFile != "priv.json" || o.LogLevel != report.LogHeaders {
				t.Errorf("%+v", o)
			}
		}},
		{"repeatable vars", []string{"-V", "a=1", "-Vb=x=y", "--env-variables=c=", "-P", "s=2", "--private-env-variables", "t=3", "a.http"}, func(t *testing.T, o *Options) {
			if !reflect.DeepEqual(o.PublicVars, map[string]string{"a": "1", "b": "x=y", "c": ""}) ||
				!reflect.DeepEqual(o.PrivateVars, map[string]string{"s": "2", "t": "3"}) {
				t.Errorf("%+v %+v", o.PublicVars, o.PrivateVars)
			}
		}},
		{"report without value", []string{"--report", "a.http"}, func(t *testing.T, o *Options) {
			if !o.Report || o.ReportDir != "" || len(o.Files) != 1 {
				t.Errorf("%+v", o)
			}
		}},
		{"report followed by option", []string{"-r", "--insecure", "a.http"}, func(t *testing.T, o *Options) {
			if !o.Report || o.ReportDir != "" || !o.Insecure {
				t.Errorf("%+v", o)
			}
		}},
		{"report with dir", []string{"--report", "out", "a.http", "-r=x"}, func(t *testing.T, o *Options) {
			if !o.Report || o.ReportDir != "x" || !reflect.DeepEqual(o.Files, []string{"a.http"}) {
				t.Errorf("%+v", o)
			}
		}},
		{"report with dir space", []string{"--report", "out", "a.http"}, func(t *testing.T, o *Options) {
			if o.ReportDir != "out" {
				t.Errorf("%+v", o)
			}
		}},
		{"timeouts", []string{"--connect-timeout=500", "-t", "0", "a.http"}, func(t *testing.T, o *Options) {
			if o.ConnectTimeout != 500*time.Millisecond || o.SocketTimeout != -1 {
				t.Errorf("%+v", o)
			}
		}},
		{"proxy socks", []string{"--proxy", "socks://u:p@h:1080", "a.http"}, func(t *testing.T, o *Options) {
			if o.Proxy == nil || o.Proxy.Scheme != "socks5" || o.Proxy.Host != "h:1080" {
				t.Errorf("%+v", o.Proxy)
			}
		}},
		{"ignored flags warn", []string{"-D", "--js=rhino", "--no-progress", "a.http"}, func(t *testing.T, o *Options) {
			if len(o.Warnings) != 2 {
				t.Errorf("%v", o.Warnings)
			}
		}},
		{"double dash", []string{"--", "-weird.http"}, func(t *testing.T, o *Options) {
			if !reflect.DeepEqual(o.Files, []string{"-weird.http"}) {
				t.Errorf("%+v", o)
			}
		}},
		{"help and version need no files", []string{"-h", "--version"}, func(t *testing.T, o *Options) {
			if !o.Help || !o.Version {
				t.Errorf("%+v", o)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o, err := Parse(tt.args)
			if err != nil {
				t.Fatal(err)
			}
			tt.check(t, o)
		})
	}
}

func TestParseErrors(t *testing.T) {
	for _, args := range [][]string{
		{},
		{"--bogus", "a.http"},
		{"-x", "a.http"},
		{"a.http", "-e"},
		{"-V", "novalue", "a.http"},
		{"-L", "LOUD", "a.http"},
		{"-t", "abc", "a.http"},
		{"--insecure=yes", "a.http"},
		{"--proxy", "ftp://h:1", "a.http"},
	} {
		_, err := Parse(args)
		var ue *UsageError
		if !errors.As(err, &ue) {
			t.Errorf("%v: err = %v, want UsageError", args, err)
		}
	}
}

func TestMainExitCodes(t *testing.T) {
	var out, errb bytes.Buffer
	if code := Main("1.0", []string{"--help"}, &out, &errb); code != 0 || !strings.Contains(out.String(), "--env-file") {
		t.Errorf("help: code=%d out=%q", code, out.String())
	}
	out.Reset()
	if code := Main("1.0", []string{"--version"}, &out, &errb); code != 0 || out.String() != "restcli 1.0\n" {
		t.Errorf("version: code=%d out=%q", code, out.String())
	}
	errb.Reset()
	if code := Main("1.0", nil, &out, &errb); code != ExitUsage || !strings.Contains(errb.String(), "files") {
		t.Errorf("no files: code=%d err=%q", code, errb.String())
	}
	errb.Reset()
	// -e with no env files anywhere (ijhttp error message).
	dir := t.TempDir()
	if code := Main("1.0", []string{"-e", "dev", dir + "/x.http"}, &out, &errb); code != ExitFailed ||
		!strings.Contains(errb.String(), "environment files are not set") {
		t.Errorf("env: code=%d err=%q", code, errb.String())
	}
}
