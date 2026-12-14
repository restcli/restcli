package script

import "github.com/dop251/goja"

// newVM returns a fresh goja runtime. Every script gets its own VM so that
// top-level JS variables never leak between scripts.
func newVM() *goja.Runtime {
	return goja.New()
}
