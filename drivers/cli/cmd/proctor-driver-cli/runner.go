package main

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

type runner struct {
	programs []string
	here     []string
	nearest  []string
	every    []string
	named    []string
	flags    []string
	imports  bool
}

var (
	pythonName = regexp.MustCompile(`^(python|pypy)[0-9.]*$`)
	jsFiles    = []string{"package.json", ".npmrc", ".yarnrc", ".yarnrc.yml", "pnpm-workspace.yaml", "bunfig.toml"}
	runners    = []runner{
		{programs: []string{"make", "gmake"}, here: []string{"Makefile", "makefile", "GNUmakefile"}, named: []string{"-f", "--file", "--makefile"}},
		{programs: []string{"just"}, nearest: []string{"justfile", "Justfile", ".justfile"}, named: []string{"-f", "--justfile"}},
		{programs: []string{"rake"}, nearest: []string{"Rakefile", "rakefile", "Rakefile.rb", "rakefile.rb"}, named: []string{"-f", "--rakefile"}},
		{programs: []string{"npm", "npx", "pnpm", "pnpx", "yarn", "yarnpkg", "bun", "bunx"}, nearest: []string{"package.json"}, every: jsFiles},
		{programs: []string{"deno"}, nearest: []string{"deno.json", "deno.jsonc", "package.json"}, every: []string{"deno.json", "deno.jsonc", "package.json"}},
		{programs: []string{"go"}, nearest: []string{"go.mod"}, every: []string{"go.work"}},
		{programs: []string{"cargo"}, nearest: []string{"Cargo.toml"}, every: []string{"Cargo.toml", ".cargo/config.toml", ".cargo/config", "rust-toolchain", "rust-toolchain.toml"}},
		{programs: []string{"gradle", "gradlew"}, nearest: []string{"settings.gradle", "settings.gradle.kts"}},
		{programs: []string{"mvn", "mvnw"}, here: []string{"pom.xml"}, every: []string{".mvn"}, named: []string{"-f", "--file"}, flags: []string{"-fae", "-ff", "-fn"}},
		{programs: []string{"bundle"}, nearest: []string{"Gemfile", "gems.rb"}},
		{programs: []string{"poetry"}, nearest: []string{"pyproject.toml"}},
		{programs: []string{"uv"}, nearest: []string{"pyproject.toml"}, every: []string{"pyproject.toml", "uv.toml"}},
		{programs: []string{"python"}, imports: true},
	}
)

type folderView struct {
	rel       string
	inside    bool
	protected bool
	host      string
}

func (v folderView) has(name string) bool {
	if !v.inside {
		return false
	}
	_, err := os.Lstat(filepath.Join(v.host, filepath.FromSlash(name)))
	return err == nil
}

func (v folderView) first(names []string) string {
	for _, n := range names {
		if v.has(n) {
			return n
		}
	}
	return ""
}

func (v folderView) show() string {
	if v.rel == "." {
		return "the repository root"
	}
	return v.rel
}

func (v folderView) file(name string) string {
	if v.rel == "." {
		return name
	}
	return v.rel + "/" + name
}

func findRunner(c *command, args []string, complete bool) (*runner, string) {
	base := path.Base(filepath.ToSlash(c.Program))
	if pythonName.MatchString(base) {
		if !pythonImportsHere(c, args, complete) {
			return nil, ""
		}
		return &runners[len(runners)-1], base
	}
	for i := range runners {
		if slices.Contains(runners[i].programs, base) {
			ru := runners[i]
			if base == "go" && c.FixedEnv["GOWORK"] == "off" {
				ru.every = nil
			}
			return &ru, base
		}
	}
	return nil, ""
}

func pythonImportsHere(c *command, args []string, complete bool) bool {
	if c.FixedEnv["PYTHONSAFEPATH"] != "" {
		return false
	}
	safe := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-":
			return !safe
		case a == "--":
			return i+1 == len(args) && !safe && complete
		case a == "--version", a == "--help":
			return false
		case a == "--check-hash-based-pycs":
			i++
			continue
		case strings.HasPrefix(a, "--"):
			continue
		case len(a) < 2 || a[0] != '-':
			return false
		}
		for j := 1; j < len(a); j++ {
			switch a[j] {
			case 'I', 'P':
				safe = true
			case 'm', 'c':
				return !safe
			case 'V', 'h', '?':
				return false
			case 'W', 'X':
				if j == len(a)-1 {
					i++
				}
				j = len(a)
			}
		}
	}
	return !safe && complete
}

func (ru *runner) namesFile(args []string) bool {
	for _, a := range args {
		if slices.Contains(ru.flags, a) {
			continue
		}
		for _, o := range ru.named {
			switch {
			case a == o, strings.HasPrefix(a, o+"="):
				return true
			case len(o) == 2 && strings.HasPrefix(a, o) && !strings.HasPrefix(a, "--"):
				return true
			}
		}
	}
	return false
}

func attachedPaths(arg string) []string {
	if len(arg) < 3 || arg[0] != '-' || arg[1] == '-' {
		return nil
	}
	var out []string
	for i := range arg {
		if i >= 2 {
			out = append(out, arg[i:])
		}
	}
	return out
}

func orList(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " or " + names[len(names)-1]
}

func (r *repository) runnerProblem(c *command, args []string, complete bool, views []folderView) error {
	ru, name := findRunner(c, args, complete)
	if ru == nil || len(views) == 0 {
		return nil
	}
	checks := r.protectedRoot + "/checks"
	w := views[0]
	named := ru.namesFile(args)
	if w.inside && !w.protected {
		switch {
		case ru.imports:
			return fmt.Errorf("program %s imports modules from its working folder, %s, with -m, -c or a script on stdin; that folder is in the repository's unprotected tree, where a pull request could add a module that changes what the check reports; set the command's dir to a folder under %s/ or a protected_paths folder, such as %s, or pass -I so it doesn't import from there (%s)", c.Program, w.show(), r.protectedRoot, checks, locationRule)
		case len(ru.here) > 0 && !named:
			return fmt.Errorf("program %s reads %s from its working folder, %s, which is in the repository's unprotected tree, where a pull request could change what the check reports; move the file under %s/, such as %s/%s, and set the command's dir to that folder, or name a protected file with %s (%s)", c.Program, orList(ru.here), w.show(), r.protectedRoot, checks, ru.here[0], ru.named[0], locationRule)
		}
	}
	need := len(ru.nearest) > 0 && !named
	for _, v := range views {
		if !v.inside {
			continue
		}
		found := ""
		if need {
			found = v.first(ru.nearest)
		}
		switch {
		case need && found != "" && v.protected:
			need = false
		case need && found != "":
			return fmt.Errorf("program %s reads the %s nearest its working folder, %s, and the nearest is %s, in the repository's unprotected tree, where a pull request could change what the check reports; move it under %s/, such as %s/%s, and set the command's dir to that folder (%s)", c.Program, orList(ru.nearest), w.show(), v.file(found), r.protectedRoot, checks, ru.nearest[0], locationRule)
		case need && !v.protected:
			return fmt.Errorf("program %s reads the %s nearest its working folder, %s, and none is in a protected folder before its search reaches %s, in the repository's unprotected tree, where a pull request could add one that changes what the check reports; put a %s under %s/, such as %s/%s, and set the command's dir to that folder (%s)", c.Program, orList(ru.nearest), w.show(), v.show(), ru.nearest[0], r.protectedRoot, checks, ru.nearest[0], locationRule)
		}
		if v.protected {
			continue
		}
		if f := v.first(ru.every); f != "" {
			return fmt.Errorf("program %s also reads %s from every folder above its working folder, %s, and %s is in the repository's unprotected tree, where a pull request could change what the check reports; run a program under %s/ that doesn't read the repository's folders, such as a script in %s, or set the command's dir to a folder outside the repository (%s)", name, f, w.show(), v.file(f), r.protectedRoot, checks, locationRule)
		}
	}
	return nil
}

func (r *repository) hostViews(wd string) []folderView {
	p := wd
	if real, err := filepath.EvalSymlinks(wd); err == nil {
		p = real
	}
	var out []folderView
	for {
		rel, inside := r.inside(p)
		out = append(out, folderView{rel: rel, inside: inside, protected: inside && r.protected(rel), host: p})
		parent := filepath.Dir(p)
		if parent == p {
			return out
		}
		p = parent
	}
}

func (r *repository) holdsRepository(p string) bool {
	paths := []string{p}
	if real, err := filepath.EvalSymlinks(p); err == nil {
		paths = append(paths, real)
	}
	for _, q := range paths {
		for _, base := range []string{r.root, r.real} {
			if base == "" {
				continue
			}
			rel, err := filepath.Rel(q, base)
			if err == nil && rel != "." && filepath.IsLocal(rel) {
				return true
			}
		}
	}
	return false
}
