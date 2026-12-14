// Package cases lists the golden cases: every sub-directory of golden/cases is
// one case, run with `-V base=<mock base URL>` plus the arguments of its `args`
// file (see List).
package cases

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Case is one golden case directory.
type Case struct {
	Name string   // directory name, also the snapshot name
	Dir  string   // absolute path
	Args []string // client arguments after `--report … -V base=…`, files included
}

// List returns the cases under dir in lexical order. Args come from the case's
// `args` file (one argument per line, blank lines and `#` comments ignored);
// without it, all *.http files of the case in lexical order.
func List(dir string) ([]Case, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(abs)
	if err != nil {
		return nil, err
	}
	var out []Case
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		c := Case{Name: e.Name(), Dir: filepath.Join(abs, e.Name())}
		data, err := os.ReadFile(filepath.Join(c.Dir, "args"))
		switch {
		case err == nil:
			for _, l := range strings.Split(string(data), "\n") {
				l = strings.TrimSpace(l)
				if l != "" && !strings.HasPrefix(l, "#") {
					c.Args = append(c.Args, l)
				}
			}
		case os.IsNotExist(err):
			files, _ := filepath.Glob(filepath.Join(c.Dir, "*.http"))
			sort.Strings(files)
			for _, f := range files {
				c.Args = append(c.Args, filepath.Base(f))
			}
		default:
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}
