package env

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Default environment file names.
const (
	PublicFileName  = "http-client.env.json"
	PrivateFileName = "http-client.private.env.json"
	// SharedEnvName is the environment whose values apply to every environment.
	SharedEnvName = "$shared"
)

// ErrNoEnvFiles is returned by Load when an environment name is given but no
// environment file is (ijhttp: "Environment files are not set while environment
// name passed").
var ErrNoEnvFiles = errors.New("environment files are not set while environment name passed")

// LoadOptions selects the environment to load.
type LoadOptions struct {
	// Name is the environment name (-e/--env). Empty: no named environment.
	Name string
	// PublicFile / PrivateFile are paths (-v / -p). Empty: not used.
	PublicFile  string
	PrivateFile string
	// PublicVars / PrivateVars are -V / -P overrides. They override the values of
	// the same layer only (-V beats the public file, -P beats the private file;
	// the private layer still beats -V).
	PublicVars  map[string]string
	PrivateVars map[string]string
}

// Env is a loaded environment, already flattened to strings.
type Env struct {
	Name string
	// Public = public file[Name] overlaid with -V.
	Public map[string]string
	// Private = private file[Name] overlaid with -P.
	Private map[string]string
	// Shared = `$shared` of the public file overlaid with `$shared` of the private
	// file. Lowest precedence (ijhttp 2026.3 ignores `$shared`; restcli supports it
	// like the IDE does — see docs/ijhttp-notes.md).
	Shared map[string]string
}

// Load reads the environment files selected by opts. A named environment that is
// missing from a file is silently ignored (as ijhttp does).
func Load(opts LoadOptions) (*Env, error) {
	e := &Env{Name: opts.Name, Public: map[string]string{}, Private: map[string]string{}, Shared: map[string]string{}}
	if opts.Name != "" && opts.PublicFile == "" && opts.PrivateFile == "" {
		return nil, ErrNoEnvFiles
	}
	for _, f := range []struct {
		path string
		dst  map[string]string
	}{{opts.PublicFile, e.Public}, {opts.PrivateFile, e.Private}} {
		if f.path == "" {
			continue
		}
		envs, err := readEnvFile(f.path)
		if err != nil {
			return nil, err
		}
		for k, v := range envs[SharedEnvName] {
			e.Shared[k] = v
		}
		if opts.Name != "" {
			for k, v := range envs[opts.Name] {
				f.dst[k] = v
			}
		}
	}
	for k, v := range opts.PublicVars {
		e.Public[k] = v
	}
	for k, v := range opts.PrivateVars {
		e.Private[k] = v
	}
	return e, nil
}

// Lookup returns the environment value of name (private > public > shared). This
// is what `request.environment.get` sees.
func (e *Env) Lookup(name string) (string, bool) {
	if e == nil {
		return "", false
	}
	for _, m := range []map[string]string{e.Private, e.Public, e.Shared} {
		if v, ok := m[name]; ok {
			return v, true
		}
	}
	return "", false
}

// Discover returns the env files that exist in dir (empty string when absent).
// ijhttp itself never auto-discovers env files; the CLI decides whether to use this.
func Discover(dir string) (public, private string) {
	if p := filepath.Join(dir, PublicFileName); fileExists(p) {
		public = p
	}
	if p := filepath.Join(dir, PrivateFileName); fileExists(p) {
		private = p
	}
	return public, private
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// readEnvFile parses an env file into env name → variable → string value.
func readEnvFile(path string) (map[string]map[string]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("env file: %w", err)
	}
	var raw map[string]map[string]json.RawMessage
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&raw); err != nil {
		return nil, fmt.Errorf("env file %s: %w", path, err)
	}
	out := make(map[string]map[string]string, len(raw))
	for name, vars := range raw {
		m := make(map[string]string, len(vars))
		for k, rv := range vars {
			v, err := decodeJSON(rv)
			if err != nil {
				return nil, fmt.Errorf("env file %s: %s.%s: %w", path, name, k, err)
			}
			m[k] = Stringify(v)
		}
		out[name] = m
	}
	return out, nil
}

func decodeJSON(b []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var v any
	err := dec.Decode(&v)
	return v, err
}
