// Command restcli runs JetBrains-style .http files; it is a drop-in replacement
// for ijhttp in CI.
package main

import (
	"os"

	"github.com/restcli/restcli/internal/cli"
)

// version is overridden at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	os.Exit(cli.Main(version, os.Args[1:], os.Stdout, os.Stderr))
}
