package script

import (
	"sort"
	"sync"

	"github.com/restcli/restcli/v3/internal/env"
)

// Store is a Go-side variable store holding JSON-able values (string, float64,
// int64, bool, nil, map[string]any, []any). It backs `client.global` (one Store
// shared by every script of a run) and `request.variables` (one Store per
// request). Safe for concurrent use.
//
// A Store is an env.Source: Lookup renders the value with env.Stringify, the
// way ijhttp substitutes `{{name}}`.
type Store struct {
	mu sync.Mutex
	m  map[string]any
}

// NewStore returns an empty store.
func NewStore() *Store { return &Store{m: map[string]any{}} }

// Get returns the value stored under name.
func (s *Store) Get(name string) (any, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.m[name]
	return v, ok
}

// Set stores a JSON-able value. A nil value deletes the key (ijhttp: setting
// null/undefined leaves the variable unset).
func (s *Store) Set(name string, v any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[string]any{}
	}
	if v == nil {
		delete(s.m, name)
		return
	}
	s.m[name] = v
}

// Delete removes name.
func (s *Store) Delete(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, name)
}

// Clear removes every variable.
func (s *Store) Clear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m = map[string]any{}
}

// Len returns the number of variables.
func (s *Store) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.m)
}

// Keys returns the variable names, sorted.
func (s *Store) Keys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	keys := make([]string, 0, len(s.m))
	for k := range s.m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Snapshot returns a shallow copy of the variables.
func (s *Store) Snapshot() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]any, len(s.m))
	for k, v := range s.m {
		out[k] = v
	}
	return out
}

// Lookup implements env.Source.
func (s *Store) Lookup(name string) (string, bool) {
	if s == nil {
		return "", false
	}
	v, ok := s.Get(name)
	if !ok {
		return "", false
	}
	return env.Stringify(v), true
}

var _ env.Source = (*Store)(nil)
