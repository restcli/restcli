package cli

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/restcli/restcli/v3/internal/report"
)

// Options are the parsed command-line options (ijhttp 2026.3 flag set).
type Options struct {
	Files []string

	EnvName     string            // -e, --env
	PublicFile  string            // -v, --env-file
	PrivateFile string            // -p, --private-env-file
	PublicVars  map[string]string // -V, --env-variables
	PrivateVars map[string]string // -P, --private-env-variables

	Report    bool   // -r, --report[=dir]
	ReportDir string // "" = report.DefaultReportDir

	LogLevel report.LogLevel // -L, --log-level

	Insecure       bool          // --insecure
	ConnectTimeout time.Duration // --connect-timeout (ms); 0 = default, <0 = none
	SocketTimeout  time.Duration // -t, --socket-timeout (ms); 0 = default, <0 = none
	Proxy          *url.URL      // --proxy

	Help, Version bool

	// Warnings about accepted-but-ignored flags (-D, --js).
	Warnings []string
}

type argKind int

const (
	argNone     argKind = iota // boolean flag
	argRequired                // takes a value
	argOptional                // value only via `=` or a following non-option arg
)

type flagSpec struct {
	short, long string
	kind        argKind
	param       string
	help        string
	set         func(o *Options, v string) error
}

// UsageError is a command-line error (exit code 2, like picocli).
type UsageError struct{ Msg string }

func (e *UsageError) Error() string { return e.Msg }

func usageErr(format string, a ...any) error {
	return &UsageError{Msg: fmt.Sprintf(format, a...)}
}

func millis(dst *time.Duration, name string) func(*Options, string) error {
	return func(_ *Options, v string) error {
		n, err := strconv.Atoi(v)
		if err != nil {
			return usageErr("invalid value for option '%s': '%s' is not an int", name, v)
		}
		if n <= 0 {
			*dst = -1 // no timeout
		} else {
			*dst = time.Duration(n) * time.Millisecond
		}
		return nil
	}
}

func keyValue(name string, dst func(o *Options) map[string]string) func(*Options, string) error {
	return func(o *Options, v string) error {
		k, val, ok := strings.Cut(v, "=")
		if !ok || k == "" {
			return usageErr("value for option '%s' should be in KEY=VALUE format but was %s", name, v)
		}
		dst(o)[k] = val
		return nil
	}
}

func specs(o *Options) []flagSpec {
	return []flagSpec{
		{"", "connect-timeout", argRequired, "ms", "Connection timeout in milliseconds (default 3000; 0 = none)",
			millis(&o.ConnectTimeout, "--connect-timeout")},
		{"D", "docker-mode", argNone, "", "Accepted for ijhttp compatibility; ignored",
			func(o *Options, _ string) error {
				o.Warnings = append(o.Warnings, "--docker-mode is ignored by restcli")
				return nil
			}},
		{"e", "env", argRequired, "name", "Name of the environment in the env files",
			func(o *Options, v string) error { o.EnvName = v; return nil }},
		{"h", "help", argNone, "", "Show this help and exit",
			func(o *Options, _ string) error { o.Help = true; return nil }},
		{"", "insecure", argNone, "", "Allow insecure SSL connections",
			func(o *Options, _ string) error { o.Insecure = true; return nil }},
		{"", "js", argRequired, "engine", "Accepted for ijhttp compatibility; ignored (restcli always uses goja)",
			func(o *Options, v string) error {
				o.Warnings = append(o.Warnings, fmt.Sprintf("--js=%s is ignored by restcli", v))
				return nil
			}},
		{"L", "log-level", argRequired, "level", "Logging level: BASIC, HEADERS, VERBOSE (default BASIC)",
			func(o *Options, v string) error {
				l, err := report.ParseLogLevel(v)
				if err != nil {
					return usageErr("%v", err)
				}
				o.LogLevel = l
				return nil
			}},
		{"", "no-progress", argNone, "", "Accepted for ijhttp compatibility (restcli has no progress bar)",
			func(*Options, string) error { return nil }},
		{"p", "private-env-file", argRequired, "file", "Private environment file (http-client.private.env.json)",
			func(o *Options, v string) error { o.PrivateFile = v; return nil }},
		{"P", "private-env-variables", argRequired, "key=value", "Private environment variable (repeatable)",
			keyValue("--private-env-variables", func(o *Options) map[string]string { return o.PrivateVars })},
		{"", "proxy", argRequired, "url", "Proxy 'scheme://login:password@host:port'; scheme http, https or socks",
			func(o *Options, v string) error {
				u, err := url.Parse(v)
				if err != nil || u.Host == "" {
					return usageErr("invalid proxy URL %q", v)
				}
				switch u.Scheme {
				case "socks", "socks5", "socks5h":
					u.Scheme = "socks5"
				case "http", "https":
				default:
					return usageErr("unsupported proxy scheme %q (use http, https or socks)", u.Scheme)
				}
				o.Proxy = u
				return nil
			}},
		{"r", "report", argOptional, "dir", "Write a JUnit XML report to <dir>/report.xml (default dir: reports)",
			func(o *Options, v string) error { o.Report, o.ReportDir = true, v; return nil }},
		{"t", "socket-timeout", argRequired, "ms", "Socket read timeout in milliseconds (default 10000; 0 = none)",
			millis(&o.SocketTimeout, "--socket-timeout")},
		{"v", "env-file", argRequired, "file", "Public environment file (http-client.env.json)",
			func(o *Options, v string) error { o.PublicFile = v; return nil }},
		{"V", "env-variables", argRequired, "key=value", "Public environment variable (repeatable)",
			keyValue("--env-variables", func(o *Options) map[string]string { return o.PublicVars })},
		{"", "version", argNone, "", "Print the version and exit",
			func(o *Options, _ string) error { o.Version = true; return nil }},
	}
}

// looksLikeRequestFile is used to keep `--report a.http` from swallowing the
// file (picocli would take it as the report directory).
func looksLikeRequestFile(s string) bool {
	l := strings.ToLower(s)
	return strings.HasSuffix(l, ".http") || strings.HasSuffix(l, ".rest")
}

// Parse parses args picocli-style: `--long=v`, `--long v`, `-sv`, `-s v`,
// `-s=v`, clustered boolean short flags, options and files interleaved, `--`
// ends options.
func Parse(args []string) (*Options, error) {
	o := &Options{PublicVars: map[string]string{}, PrivateVars: map[string]string{}}
	all := specs(o)
	byShort, byLong := map[string]*flagSpec{}, map[string]*flagSpec{}
	for i := range all {
		if all[i].short != "" {
			byShort[all[i].short] = &all[i]
		}
		byLong[all[i].long] = &all[i]
	}

	apply := func(s *flagSpec, name, val string, hasVal bool, i *int) error {
		switch s.kind {
		case argNone:
			if hasVal {
				return usageErr("option '%s' does not take a value", name)
			}
			return s.set(o, "")
		case argRequired:
			if !hasVal {
				if *i+1 >= len(args) {
					return usageErr("missing required parameter for option '%s' (<%s>)", name, s.param)
				}
				*i++
				val = args[*i]
			}
			return s.set(o, val)
		default: // argOptional
			if !hasVal && *i+1 < len(args) {
				next := args[*i+1]
				if !strings.HasPrefix(next, "-") && !looksLikeRequestFile(next) {
					*i++
					val = next
				}
			}
			return s.set(o, val)
		}
	}

	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			o.Files = append(o.Files, args[i+1:]...)
			i = len(args)
		case strings.HasPrefix(a, "--"):
			name, val, hasVal := strings.Cut(a[2:], "=")
			s, ok := byLong[name]
			if !ok {
				return nil, usageErr("unknown option: '%s'", a)
			}
			if err := apply(s, "--"+name, val, hasVal, &i); err != nil {
				return nil, err
			}
		case strings.HasPrefix(a, "-") && len(a) > 1:
			rest := a[1:]
			for rest != "" {
				name := rest[:1]
				rest = rest[1:]
				s, ok := byShort[name]
				if !ok {
					return nil, usageErr("unknown option: '-%s'", name)
				}
				if s.kind == argNone {
					if strings.HasPrefix(rest, "=") {
						return nil, usageErr("option '-%s' does not take a value", name)
					}
					if err := s.set(o, ""); err != nil {
						return nil, err
					}
					continue // clustered booleans: -Dh
				}
				val, hasVal := strings.TrimPrefix(rest, "="), rest != ""
				if err := apply(s, "-"+name, val, hasVal, &i); err != nil {
					return nil, err
				}
				rest = ""
			}
		default:
			o.Files = append(o.Files, a)
		}
	}
	if !o.Help && !o.Version && len(o.Files) == 0 {
		return nil, usageErr("missing required parameter: 'files'")
	}
	return o, nil
}

// Usage returns the help text.
func Usage() string {
	var sb strings.Builder
	sb.WriteString("Usage: restcli [options] files...\n\n")
	sb.WriteString("Runs JetBrains HTTP Client .http files (ijhttp-compatible).\n\nOptions:\n")
	for _, s := range specs(&Options{}) {
		var names string
		if s.short != "" {
			names = "-" + s.short + ", --" + s.long
		} else {
			names = "    --" + s.long
		}
		switch s.kind {
		case argRequired:
			names += "=<" + s.param + ">"
		case argOptional:
			names += "[=<" + s.param + ">]"
		}
		fmt.Fprintf(&sb, "  %-38s %s\n", names, s.help)
	}
	sb.WriteString("\nWith -e/--env but without -v/-p, http-client.env.json and\n" +
		"http-client.private.env.json next to the first file are used.\n" +
		"Exit code: 0 when everything passed, 1 on any failure, 2 on usage errors.\n")
	return sb.String()
}
