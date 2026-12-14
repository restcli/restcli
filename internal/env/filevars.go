package env

import "github.com/restcli/restcli/v3/internal/parser"

// EvalFileVars evaluates in-file `@name = value` variables once, at the start of a
// file run (ijhttp: a later client.global.set or request.variables.set does not
// change them; `@id = {{$uuid}}` keeps one value for the whole file).
//
// lower is the chain below file variables at that moment (typically
// Layers{Globals: g, Env: e}). Inside file-variable values: references to other
// file variables work in any order (forward references included), dynamic
// variables are evaluated, and anything unresolved (including cycles) becomes "".
// When a name is declared twice the last declaration wins.
func EvalFileVars(vars []parser.Variable, lower Source, dyn *Dynamic) Map {
	raw := make(map[string]string, len(vars))
	for _, v := range vars {
		raw[v.Name] = v.Value
	}
	out := make(Map, len(raw))
	state := make(map[string]int, len(raw)) // 0 new, 1 evaluating, 2 done
	var eval func(name string) (string, bool)
	r := &Resolver{Dynamic: dyn}
	r.Vars = SourceFunc(func(name string) (string, bool) {
		if _, ok := raw[name]; ok {
			return eval(name)
		}
		if lower == nil {
			return "", false
		}
		return lower.Lookup(name)
	})
	eval = func(name string) (string, bool) {
		switch state[name] {
		case 2:
			return out[name], true
		case 1: // cycle
			return "", true
		}
		state[name] = 1
		v := r.substitute(raw[name], true)
		state[name] = 2
		out[name] = v
		return v, true
	}
	for name := range raw {
		eval(name)
	}
	return out
}
