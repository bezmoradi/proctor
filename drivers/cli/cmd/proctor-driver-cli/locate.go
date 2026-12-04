package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/bezmoradi/proctor/protocol"
)

type repository struct {
	root           string
	real           string
	protectedRoot  string
	protectedPaths []string
}

func (r *repository) resolve(c *command) (string, error) {
	var p string
	switch {
	case filepath.IsAbs(c.Program):
		p = c.Program
	case strings.Contains(c.Program, "/"):
		p = filepath.Join(r.root, filepath.FromSlash(c.Program))
	default:
		found, err := exec.LookPath(c.Program)
		switch {
		case errors.Is(err, exec.ErrDot):
			return "", fmt.Errorf("program %s is found only through a relative folder on PATH, which the driver doesn't use; put its folder on PATH as an absolute path, or give program as an absolute path (%s)", c.Program, policyRule)
		case err != nil:
			return "", fmt.Errorf("program %s isn't on PATH; install it, put its folder on PATH, or give program as an absolute path (%s)", c.Program, policyRule)
		case !filepath.IsAbs(found):
			return "", fmt.Errorf("program %s resolves to %s, which isn't an absolute path; put its folder on PATH as an absolute path, or give program as an absolute path (%s)", c.Program, found, policyRule)
		}
		p = found
	}
	fi, err := os.Stat(p)
	switch {
	case err != nil:
		return "", fmt.Errorf("program %s can't be run: %v (%s)", c.Program, pathProblem(err), policyRule)
	case !fi.Mode().IsRegular():
		return "", fmt.Errorf("program %s (%s) isn't a regular file; point program at the program file itself (%s)", c.Program, p, policyRule)
	case fi.Mode().Perm()&0o111 == 0:
		return "", fmt.Errorf("program %s (%s) isn't executable; the driver runs it directly, without a shell, so set its executable bit (chmod +x, with a #! line for a script) (%s)", c.Program, p, policyRule)
	}
	if c.Kind == protocol.KindObserve {
		if err := r.checkObserved(p, "program "+c.Program, ""); err != nil {
			return "", err
		}
	}
	return p, nil
}

func (r *repository) checkObserved(p, what, hint string) error {
	if rel, inside := r.inside(p); inside {
		if link := r.linkOnPath(rel); link != "" {
			return fmt.Errorf("%s: %s is a symbolic link inside the repository; an observe command's program and the files it reads must be reached without one%s (%s)", what, link, hint, locationRule)
		}
		if !r.protected(rel) {
			if !strings.HasSuffix(what, " "+rel) && !strings.HasSuffix(what, "("+rel+")") {
				what += " (" + rel + ")"
			}
			return fmt.Errorf("%s is in the repository's unprotected tree, where a pull request could change what the check reports; keep it under %s/ or a protected_paths folder, or use a program outside the repository%s (%s)", what, r.protectedRoot, hint, locationRule)
		}
	}
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return fmt.Errorf("%s can't be resolved: %v; check that it is there (%s)", what, pathProblem(err), locationRule)
	}
	if rel, inside := r.inside(real); inside && !r.protected(rel) {
		return fmt.Errorf("%s resolves to %s, in the repository's unprotected tree, where a pull request could change what the check reports; keep what it resolves to under %s/ or a protected_paths folder, or outside the repository%s (%s)", what, rel, r.protectedRoot, hint, locationRule)
	}
	return nil
}

func (r *repository) inside(p string) (string, bool) {
	for _, base := range []string{r.root, r.real} {
		if base == "" {
			continue
		}
		rel, err := filepath.Rel(base, p)
		if err == nil && rel != "." && filepath.IsLocal(rel) {
			return filepath.ToSlash(rel), true
		}
		if err == nil && rel == "." {
			return ".", true
		}
	}
	return "", false
}

func (r *repository) linkOnPath(rel string) string {
	if rel == "." {
		return ""
	}
	parts := strings.Split(rel, "/")
	for i := range parts {
		sub := strings.Join(parts[:i+1], "/")
		fi, err := os.Lstat(filepath.Join(r.root, filepath.FromSlash(sub)))
		if err == nil && fi.Mode()&fs.ModeSymlink != 0 {
			return sub
		}
	}
	return ""
}

func (r *repository) protected(rel string) bool {
	if strings.HasPrefix(rel, r.protectedRoot+"/") {
		return true
	}
	for _, e := range r.protectedPaths {
		if rel == e || (strings.HasSuffix(e, "/") && strings.HasPrefix(rel, e)) {
			return true
		}
	}
	return false
}

func (r *repository) dirPath(dir string) (string, bool, error) {
	switch {
	case dir == "":
		return r.root, false, nil
	case strings.HasPrefix(dir, instanceDirRef):
		return "", true, nil
	case filepath.IsAbs(dir):
		p := filepath.FromSlash(dir)
		rel, inside := r.inside(p)
		if !inside {
			return p, true, nil
		}
		if link := r.linkOnPath(rel); link != "" {
			return "", false, fmt.Errorf("%s is a symbolic link; a working folder in the repository must be reached without one", link)
		}
		return p, false, nil
	}
	if link := r.linkOnPath(dir); link != "" {
		return "", false, fmt.Errorf("%s is a symbolic link; the working folder must be a folder in the repository", link)
	}
	return filepath.Join(r.root, filepath.FromSlash(dir)), false, nil
}

func (r *repository) workDir(dir string) (string, error) {
	p, _, err := r.dirPath(dir)
	switch {
	case err != nil:
		return "", err
	case p == "":
		return "", fmt.Errorf("%s holds %s, which Proctor fills in only when it runs the command", dir, instanceDirRef)
	}
	fi, err := os.Stat(p)
	switch {
	case err != nil:
		return "", fmt.Errorf("%s can't be used: %v", dir, pathProblem(err))
	case !fi.IsDir():
		return "", fmt.Errorf("%s isn't a folder; point dir at a folder", dir)
	}
	return p, nil
}

func (r *repository) checkArgFiles(c *command, args []string) error {
	wd, _, err := r.dirPath(c.Dir)
	if err != nil {
		return err
	}
	from := "the repository root"
	if c.Dir != "" {
		from = c.Dir + "/"
	}
	for i, a := range args {
		if a == "" || strings.ContainsRune(a, 0) || c.FileArgs != nil && !slices.Contains(*c.FileArgs, i+1) {
			continue
		}
		p := a
		if strings.HasPrefix(a, "-") {
			_, value, isOption := strings.Cut(a, "=")
			if !isOption || value == "" {
				continue
			}
			p = value
		}
		hint := ""
		if c.FileArgs == nil {
			hint = fmt.Sprintf(", or, if the program doesn't read argument %d as a path from %s, list in the command's file_args the positions of the arguments that do (file_args: [] when none does)", i+1, from)
		}
		if err := r.checkFile(wd, p, fmt.Sprintf("argument %d (%s)", i+1, a), hint); err != nil {
			return err
		}
	}
	return nil
}

func (r *repository) checkEnvFiles(c *command, env map[string]string) error {
	wd, _, err := r.dirPath(c.Dir)
	if err != nil {
		return err
	}
	for _, name := range sortedKeys(env) {
		v := env[name]
		if v == "" || strings.ContainsRune(v, 0) {
			continue
		}
		if err := r.checkFile(wd, v, fmt.Sprintf("the step's env %s (%s)", name, v), ""); err != nil {
			return err
		}
	}
	return nil
}

func (r *repository) checkFile(wd, p, what, hint string) error {
	if !filepath.IsAbs(p) {
		if wd == "" {
			return nil
		}
		p = filepath.Join(wd, filepath.FromSlash(p))
	}
	fi, err := os.Stat(p)
	if err != nil || !fi.Mode().IsRegular() {
		return nil
	}
	return r.checkObserved(p, what, hint)
}

func pathProblem(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}
