package integrity

import (
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/bezmoradi/proctor/protocol/clipolicy"
	"github.com/bezmoradi/proctor/protocol/refs"
)

const officialCLI = "cli"

type cliProgram struct {
	driver  string
	command string
	program string
	observe bool
}

func (r *Report) cliPrograms() []cliProgram {
	if r.Config == nil {
		return nil
	}
	var out []cliProgram
	for _, name := range slices.Sorted(maps.Keys(r.Config.Drivers)) {
		d := r.Config.Drivers[name]
		if d.Official != officialCLI || d.Repository() || d.PolicyFrom != "" {
			continue
		}
		commands, _ := clipolicy.Expand(d.Policy)
		for _, cmd := range slices.Sorted(maps.Keys(commands)) {
			c := commands[cmd].Fields
			prog, _ := c["program"].(string)
			kind, _ := c["kind"].(string)
			if !repositoryProgram(prog) {
				continue
			}
			out = append(out, cliProgram{driver: name, command: cmd, program: prog, observe: kind == kindObserve})
		}
	}
	return out
}

func repositoryProgram(p string) bool {
	return strings.Contains(p, "/") && !strings.HasPrefix(p, "/") && !refs.Has(p) && !strings.ContainsAny(p, "\\") &&
		path.Clean(p) == p && filepath.IsLocal(filepath.FromSlash(p))
}

func (r *Report) CLIProgramPaths() []string {
	var out []string
	for _, c := range r.cliPrograms() {
		out = append(out, c.program)
	}
	return dedupeStrings(out)
}

func (r *Report) cliProtected(p string) bool {
	if strings.HasPrefix(p, r.ProtectedRoot+"/") {
		return true
	}
	for _, e := range r.Config.ProtectedPaths {
		if p == e || strings.HasSuffix(e, "/") && strings.HasPrefix(p, e) {
			return true
		}
	}
	return false
}

func (r *Report) CheckCLIPrograms(state func(p string) (FileState, error)) {
	for _, c := range r.cliPrograms() {
		where := "drivers." + c.driver + ".policy: commands." + c.command + ": program " + c.program
		if !r.cliProtected(c.program) {
			if c.observe {
				r.add(Invalid, "CLI-04", r.ConfigPath, "%s is in the repository's unprotected tree, where a pull request could change what the check reports; keep an observe command's program under %s/ or a protected_paths folder, or use a program outside the repository", where, r.ProtectedRoot)
			}
			continue
		}
		st, err := state(c.program)
		linked := st.Kind == kindSymlink || st.Kind == kindUnderLink
		switch {
		case err != nil:
			r.add(Invalid, "CLI-01", r.ConfigPath, "%s: %v", where, err)
		case (!st.Listed || st.Kind == kindDeleted) && strings.HasPrefix(c.program, r.ProtectedRoot+"/"):
			r.add(Invalid, "CLI-01", r.ConfigPath, "%s isn't in the repository, or Git ignores it; a program under %s/ is a reviewed file, so add and commit it", where, r.ProtectedRoot)
		case !st.Listed || st.Kind == kindDeleted:
		case linked && c.observe:
			r.add(Invalid, "CLI-04", r.ConfigPath, "%s is reached through a symbolic link inside the repository; an observe command's program must be reached without one", where)
		case linked:
		case !st.Regular:
			r.add(Invalid, "CLI-01", r.ConfigPath, "%s is a %s; the driver runs only a regular file", where, st.Kind)
		case !st.Exec:
			r.add(Invalid, "CLI-01", r.ConfigPath, "%s isn't executable, so run would refuse it; the driver runs it directly, without a shell, so set its executable bit (chmod +x, with a #! line for a script) and commit the change", where)
		}
	}
}
