package script

import "testing"

func TestNewVMIsIsolated(t *testing.T) {
	a := newVM()
	if _, err := a.RunString(`var leaked = 41 + 1`); err != nil {
		t.Fatalf("run: %v", err)
	}
	if got := a.Get("leaked").ToInteger(); got != 42 {
		t.Fatalf("leaked = %d, want 42", got)
	}
	b := newVM()
	if v := b.Get("leaked"); v != nil {
		t.Fatalf("fresh VM sees variable from another VM: %v", v)
	}
}
