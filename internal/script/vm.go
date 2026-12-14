package script

import "github.com/dop251/goja"

// maxCallStack bounds JS recursion so runaway scripts fail with a RangeError
// instead of exhausting the Go stack.
const maxCallStack = 10000

// newVM returns a fresh goja runtime. Every script gets its own VM so that
// top-level JS variables never leak between scripts. goja exposes only ECMAScript
// built-ins: no require, fs, network, process or timers.
func newVM() *goja.Runtime {
	vm := goja.New()
	vm.SetMaxCallStackSize(maxCallStack)
	return vm
}
