package toolpath

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

const Rule = "MODE-09"

type Fence struct {
	Dir  string
	Why  string
	Tree bool
}

type removed struct {
	dir string
	why string
}

var (
	mu       sync.Mutex
	on       bool
	original string
	fences   []Fence
	dropped  []removed
	used     = map[string]string{}
)

type FencedError struct {
	Name string
	Dir  string
	Why  string
}

func (e *FencedError) Error() string {
	return fmt.Sprintf("%s is on PATH only in %s, %s; an authoritative run doesn't run %s from there, since the tested commit could put a program of that name there: install %s in a folder outside the checkout and the binding's program folders, and put that folder on PATH (%s)", e.Name, e.Dir, e.Why, e.Name, e.Name, Rule)
}

func Restrict(add ...Fence) []string {
	mu.Lock()
	defer mu.Unlock()
	if !on {
		on, original = true, os.Getenv("PATH")
	}
	var fresh []Fence
	for _, f := range add {
		for _, d := range variants(f.Dir) {
			fresh = append(fresh, Fence{Dir: d, Why: f.Why, Tree: f.Tree})
		}
	}
	fences = append(fences, fresh...)
	var kept []string
	dropped = nil
	for _, entry := range filepath.SplitList(original) {
		switch {
		case entry == "" || !filepath.IsAbs(entry):
			dropped = append(dropped, removed{entry, "a relative folder, which names a folder by where Proctor runs"})
		case why(entry, false) != "":
			dropped = append(dropped, removed{entry, why(entry, false)})
		default:
			kept = append(kept, entry)
		}
	}
	_ = os.Setenv("PATH", strings.Join(kept, string(filepath.ListSeparator)))
	var ran []string
	for _, name := range sortedKeys(used) {
		p := used[name]
		for _, d := range variants(p) {
			if fencedBy(d, true, fresh) {
				ran = append(ran, fmt.Sprintf("%s already ran from %s, which is %s; an authoritative run runs its own tools only from folders outside the checkout and the binding's program folders, so keep the tested program's folder off PATH: give the program to the cli driver through the binding's programs, and to the environment scripts with --environment-var", name, p, why(d, true)))
				break
			}
		}
	}
	return ran
}

func Look(name string) (string, error) {
	mu.Lock()
	defer mu.Unlock()
	if !on {
		return exec.LookPath(name)
	}
	if strings.Contains(name, "/") {
		return exec.LookPath(name)
	}
	var hidden *FencedError
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		p := filepath.Join(dir, name)
		if !executable(p) {
			continue
		}
		if real, err := filepath.EvalSymlinks(p); err == nil {
			if w := why(real, true); w != "" {
				if hidden == nil {
					hidden = &FencedError{Name: name, Dir: dir, Why: "where " + p + " resolves to " + real + ", " + w}
				}
				continue
			}
		}
		used[name] = p
		return p, nil
	}
	if hidden != nil {
		return "", hidden
	}
	for _, r := range dropped {
		dir := r.dir
		if dir == "" {
			dir = "."
		}
		if executable(filepath.Join(dir, name)) {
			return "", &FencedError{Name: name, Dir: dir, Why: r.why}
		}
	}
	return "", &exec.Error{Name: name, Err: exec.ErrNotFound}
}

func why(p string, file bool) string {
	for _, v := range variants(p) {
		for _, f := range fences {
			if covers(f, v, file) {
				return f.Why
			}
		}
	}
	return ""
}

func fencedBy(p string, file bool, list []Fence) bool {
	for _, f := range list {
		if covers(f, p, file) {
			return true
		}
	}
	return false
}

func covers(f Fence, p string, file bool) bool {
	switch {
	case f.Tree:
		return inside(f.Dir, p)
	case file:
		return filepath.Dir(p) == f.Dir
	}
	return p == f.Dir
}

func inside(dir, p string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && (rel == "." || filepath.IsLocal(rel))
}

func variants(p string) []string {
	if p == "" {
		return nil
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return nil
	}
	out := []string{abs}
	if real, err := filepath.EvalSymlinks(abs); err == nil && real != abs {
		out = append(out, real)
	}
	return out
}

func executable(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o111 != 0
}

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
