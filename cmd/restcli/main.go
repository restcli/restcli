// Command restcli runs JetBrains-style .http files; it is a drop-in replacement
// for ijhttp in CI.
package main

import (
	"fmt"
	"io"
	"os"
)

// version is overridden at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout))
}

func run(args []string, out io.Writer) int {
	_ = args
	fmt.Fprintf(out, "restcli %s\n", version)
	return 0
}
