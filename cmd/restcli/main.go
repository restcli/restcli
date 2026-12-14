// Command restcli runs JetBrains-style .http files; it is a drop-in replacement
// for ijhttp in CI.
package main

import (
	"os"
	"runtime/debug"

	"github.com/restcli/restcli/v3/internal/cli"
)

// version is overridden at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	os.Exit(cli.Main(resolveVersion(version), os.Args[1:], os.Stdout, os.Stderr))
}

// resolveVersion falls back to the module version recorded by `go install
// github.com/restcli/restcli/v3/cmd/restcli@vX.Y.Z` when no -ldflags version is set.
func resolveVersion(v string) string {
	if v != "dev" {
		return v
	}
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		return bi.Main.Version
	}
	return v
}
