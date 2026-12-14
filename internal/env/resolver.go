package env

import (
	"regexp"
	"strings"
)

// Source is one layer of variables.
type Source interface {
	Lookup(name string) (string, bool)
}

// Map is a Source backed by a map.
type Map map[string]string

// Lookup implements Source.
func (m Map) Lookup(name string) (string, bool) {
	v, ok := m[name]
	return v, ok
}

// SourceFunc adapts a function to Source (e.g. a view on Go-side client.global).
type SourceFunc func(name string) (string, bool)

// Lookup implements Source.
func (f SourceFunc) Lookup(name string) (string, bool) { return f(name) }

// Layers are the variable sources of one request, ijhttp precedence (verified
// against ijhttp 2026.3, see docs/ijhttp-notes.md), highest first:
//
//	RequestVars (pre-script request.variables)
//	> FileVars (in-file `@x = y`, evaluated once per file, see EvalFileVars)
//	> Globals (client.global)
//	> Env.Private (-P over private env file)
//	> Env.Public (-V over public env file)
//	> Env.Shared ($shared; restcli extension)
//
// Nil fields are skipped.
type Layers struct {
	RequestVars Source
	FileVars    Source
	Globals     Source
	Env         *Env
}

// Lookup implements Source over all layers.
func (l Layers) Lookup(name string) (string, bool) {
	for _, s := range []Source{l.RequestVars, l.FileVars, l.Globals} {
		if s == nil {
			continue
		}
		if v, ok := s.Lookup(name); ok {
			return v, true
		}
	}
	return l.Env.Lookup(name)
}

// placeholder matches `{{ name }}`; the name cannot contain braces.
var placeholder = regexp.MustCompile(`\{\{([^{}]*)\}\}`)

// Resolver substitutes `{{var}}` placeholders. Values are inserted verbatim and are
// not substituted again (ijhttp does not expand `{{x}}` inside env values or
// request.variables values).
type Resolver struct {
	Vars    Source
	Dynamic *Dynamic
	// Unresolved receives the names of placeholders that could not be resolved.
	// Optional.
	Unresolved func(name string)
}

// lookup resolves one placeholder name (already trimmed).
func (r *Resolver) lookup(name string) (string, bool) {
	if strings.HasPrefix(name, "$") {
		return r.Dynamic.Value(name)
	}
	if r.Vars == nil {
		return "", false
	}
	return r.Vars.Lookup(name)
}

// Substitute replaces every resolvable `{{name}}` in s. Unresolved placeholders
// (unknown variables and unknown dynamic variables) are left as-is, like ijhttp.
func (r *Resolver) Substitute(s string) string {
	return r.substitute(s, false)
}

func (r *Resolver) substitute(s string, emptyUnresolved bool) string {
	if !strings.Contains(s, "{{") {
		return s
	}
	return placeholder.ReplaceAllStringFunc(s, func(m string) string {
		name := strings.TrimSpace(m[2 : len(m)-2])
		if v, ok := r.lookup(name); ok {
			return v
		}
		if r.Unresolved != nil {
			r.Unresolved(name)
		}
		if emptyUnresolved {
			return ""
		}
		return m
	})
}
