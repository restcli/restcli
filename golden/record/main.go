// Command record re-records the golden snapshots with ijhttp in Docker
// (`make golden-record`).
//
// It starts the mock server (golden/mock) on a fixed port, runs
// `ijhttp --report -V base=<GOLDEN_BASE_URL> <case args>` for every case in
// golden/cases/<name>/ with the case directory mounted at /workdir, normalises
// the JUnit report (golden/normalize) and writes golden/snapshots/<name>.json and
// golden/snapshots/<name>.xml.
//
// Case args: golden/cases/<name>/args holds extra ijhttp arguments, one per line
// (blank lines and `#` comments ignored), including the .http files in run
// order. Without an args file all *.http files are run in lexical order.
//
// Environment: GOLDEN_BASE_URL (default http://host.docker.internal:18080, the
// mock as seen from the container), GOLDEN_IJHTTP_IMAGE (default
// jetbrains/intellij-http-client).
package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/restcli/restcli/v3/golden/cases"
	"github.com/restcli/restcli/v3/golden/mock"
	"github.com/restcli/restcli/v3/golden/normalize"
)

func main() {
	casesDir := flag.String("cases", "golden/cases", "cases directory")
	outDir := flag.String("out", "golden/snapshots", "snapshot output directory")
	addr := flag.String("addr", mock.DefaultAddr, "mock server listen address")
	only := flag.String("run", "", "record only cases whose name contains this")
	flag.Parse()

	base := envOr("GOLDEN_BASE_URL", "http://host.docker.internal:18080")
	image := envOr("GOLDEN_IJHTTP_IMAGE", "jetbrains/intellij-http-client")

	srv, err := mock.Start(*addr)
	if err != nil {
		log.Fatalf("mock server: %v", err)
	}
	defer srv.Close()

	list, err := cases.List(*casesDir)
	if err != nil {
		log.Fatal(err)
	}
	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		log.Fatal(err)
	}
	failed := false
	for _, c := range list {
		if *only != "" && !strings.Contains(c.Name, *only) {
			continue
		}
		if err := record(c, base, image, *outDir); err != nil {
			log.Printf("%s: %v", c.Name, err)
			failed = true
		}
	}
	if failed {
		os.Exit(1)
	}
}

func record(c cases.Case, base, image, outDir string) error {
	tmp, err := os.MkdirTemp("", "golden-"+c.Name+"-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)

	args := []string{"run", "--rm",
		"--add-host=host.docker.internal:host-gateway",
		"-v", c.Dir + ":/workdir", "-v", tmp + ":/out",
		image, "--report=/out/report", "-V", "base=" + base}
	args = append(args, c.Args...)
	cmd := exec.Command("docker", args...)
	out, err := cmd.CombinedOutput()
	code := 0
	var ee *exec.ExitError
	switch {
	case errors.As(err, &ee):
		code = ee.ExitCode()
	case err != nil:
		return fmt.Errorf("docker: %w\n%s", err, out)
	}
	if code > 1 {
		return fmt.Errorf("ijhttp exit %d:\n%s", code, out)
	}
	junit, err := os.ReadFile(filepath.Join(tmp, "report", "report.xml"))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	snap, xml, err := normalize.Build(c.Name, junit, code, normalize.Options{
		Dirs: []string{"/workdir", c.Dir}, BaseURLs: []string{base},
	})
	if err != nil {
		return err
	}
	js, err := normalize.MarshalSnapshot(snap)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(outDir, c.Name+".json"), js, 0o644); err != nil {
		return err
	}
	if xml != nil {
		if err := os.WriteFile(filepath.Join(outDir, c.Name+".xml"), xml, 0o644); err != nil {
			return err
		}
	}
	log.Printf("%s: exit %d, %d requests, %d globals", c.Name, code, len(snap.Requests), len(snap.Globals))
	return nil
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
