package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"

	"github.com/restcli/restcli/v3/internal/env"
	"github.com/restcli/restcli/v3/internal/httpexec"
	"github.com/restcli/restcli/v3/internal/report"
	"github.com/restcli/restcli/v3/internal/runner"
)

// Exit codes.
const (
	ExitOK     = 0
	ExitFailed = 1
	ExitUsage  = 2
)

// Main runs the CLI and returns the process exit code.
func Main(version string, args []string, stdout, stderr io.Writer) int {
	opts, err := Parse(args)
	if err != nil {
		fmt.Fprintf(stderr, "restcli: %v\n\n%s", err, Usage())
		return ExitUsage
	}
	if opts.Help {
		fmt.Fprint(stdout, Usage())
		return ExitOK
	}
	if opts.Version {
		fmt.Fprintf(stdout, "restcli %s\n", version)
		return ExitOK
	}
	for _, w := range opts.Warnings {
		fmt.Fprintf(stderr, "restcli: warning: %s\n", w)
	}

	e, err := loadEnv(opts)
	if err != nil {
		fmt.Fprintf(stderr, "restcli: %v\n", err)
		return ExitFailed
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	console := &report.Console{W: stdout, Color: report.ColorEnabled(stdout), Level: opts.LogLevel}
	r := runner.New(runner.Options{
		Env: e,
		HTTP: httpexec.Options{
			Insecure:       opts.Insecure,
			ConnectTimeout: opts.ConnectTimeout,
			SocketTimeout:  opts.SocketTimeout,
			Proxy:          opts.Proxy,
		},
		OnEvent: console.OnEvent,
	})
	defer r.Close()

	run := r.Run(ctx, opts.Files)
	console.Summary(run)

	code := run.ExitCode()
	if opts.Report {
		p, err := report.WriteJUnitFile(opts.ReportDir, run)
		if err != nil {
			fmt.Fprintf(stderr, "restcli: writing report: %v\n", err)
			return ExitFailed
		}
		fmt.Fprintf(stdout, "Report: %s\n", p)
	}
	return code
}

// loadEnv follows ijhttp, except that `-e` without `-v`/`-p` discovers the env
// files next to the first .http file (ijhttp errors out).
func loadEnv(o *Options) (*env.Env, error) {
	lo := env.LoadOptions{
		Name:        o.EnvName,
		PublicFile:  o.PublicFile,
		PrivateFile: o.PrivateFile,
		PublicVars:  o.PublicVars,
		PrivateVars: o.PrivateVars,
	}
	if lo.Name != "" && lo.PublicFile == "" && lo.PrivateFile == "" && len(o.Files) > 0 {
		lo.PublicFile, lo.PrivateFile = env.Discover(filepath.Dir(o.Files[0]))
	}
	return env.Load(lo)
}
