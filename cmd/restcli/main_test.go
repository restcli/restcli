package main

import (
	"bytes"
	"testing"
)

func TestRunPrintsVersion(t *testing.T) {
	old := version
	t.Cleanup(func() { version = old })
	version = "1.2.3"

	var out bytes.Buffer
	if code := run(nil, &out); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if got, want := out.String(), "restcli 1.2.3\n"; got != want {
		t.Fatalf("output = %q, want %q", got, want)
	}
}
