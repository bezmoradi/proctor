package desktop

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
)

type wrapper struct {
	path   string
	args   []string
	sha256 string
}

func parseWrapper(list []string) (*wrapper, []string) {
	var msgs []string
	bad := func(format string, args ...any) {
		msgs = append(msgs, fmt.Sprintf(format, args...))
	}
	if len(list) == 0 {
		bad("is empty; give the absolute path of the program that reaches the desktop, then its arguments, such as [/usr/bin/docker, exec, -i, <container>]")
		return nil, msgs
	}
	w := &wrapper{path: list[0], args: list[1:]}
	switch p := w.path; {
	case strings.ContainsFunc(p, unicode.IsControl) || strings.ContainsAny(p, "\\"):
		bad("program %q can't hold a backslash or a control character", p)
	case !strings.HasPrefix(p, "/") || path.Clean(p) != p:
		bad("program %q must be a clean absolute path, such as /usr/bin/docker; the wrapper isn't looked up on PATH", p)
	}
	if len(w.args) > maxWrapperArgs {
		bad("has %d arguments after the program; at most %d are allowed", len(w.args), maxWrapperArgs)
	}
	for i, a := range w.args {
		if strings.ContainsRune(a, 0) {
			bad("[%d] holds a NUL character", i+1)
		}
	}
	if len(msgs) > 0 {
		return nil, msgs
	}
	sum, err := w.hash()
	if err != nil {
		bad("%v", err)
		return nil, msgs
	}
	w.sha256 = sum
	return w, nil
}

func (w *wrapper) hash() (string, error) {
	fi, err := os.Stat(w.path)
	switch {
	case err != nil:
		return "", fmt.Errorf("program %s can't be run: %v", w.path, pathProblem(err))
	case !fi.Mode().IsRegular():
		return "", fmt.Errorf("program %s isn't a regular file; point wrapper at the program file itself", w.path)
	case fi.Mode().Perm()&0o111 == 0:
		return "", fmt.Errorf("program %s isn't executable; the driver runs it directly, without a shell, so set its executable bit (chmod +x)", w.path)
	}
	f, err := os.Open(w.path)
	if err != nil {
		return "", fmt.Errorf("program %s can't be read: %v", w.path, pathProblem(err))
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", fmt.Errorf("program %s can't be read: %v", w.path, err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (w *wrapper) unchanged() error {
	sum, err := w.hash()
	switch {
	case err != nil:
		return fmt.Errorf("the binding's wrapper: %v (%s)", err, BindingRule)
	case sum != w.sha256:
		return fmt.Errorf("the binding's wrapper %s changed since the driver started: its sha256 was %s and is now %s, so the report would name another program than the one that ran; leave the wrapper unchanged while Proctor runs, and run again (%s)", w.path, w.sha256, sum, BindingRule)
	}
	return nil
}

func (w *wrapper) describe() string {
	quoted := []string{strconv.Quote(w.path)}
	for _, a := range w.args {
		quoted = append(quoted, strconv.Quote(a))
	}
	return "[" + strings.Join(quoted, " ") + "]"
}

func pathProblem(err error) string {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "it doesn't exist"
	case errors.Is(err, fs.ErrPermission):
		return "permission denied"
	}
	return err.Error()
}

type repository struct {
	root           string
	real           string
	protectedRoot  string
	protectedPaths []string
}

func (r *repository) resolveReal() {
	if r.root == "" {
		return
	}
	if real, err := filepath.EvalSymlinks(r.root); err == nil {
		r.real = real
	}
}

func (r *repository) checkOutside(p string) error {
	if rel, inside := r.inside(p); inside {
		if link := r.linkOnPath(rel); link != "" {
			return fmt.Errorf("%s: %s is a symbolic link inside the repository; a wrapper in the repository must be reached without one", p, link)
		}
		if !r.protected(rel) {
			return fmt.Errorf("%s is in the repository's unprotected tree (%s), where a pull request could change what runs on this machine; keep it under %s/ or a protected_paths folder, or use a program outside the repository", p, rel, r.protectedRoot)
		}
	}
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return fmt.Errorf("%s can't be resolved: %v", p, pathProblem(err))
	}
	if rel, inside := r.inside(real); inside && !r.protected(rel) {
		return fmt.Errorf("%s resolves to %s, in the repository's unprotected tree, where a pull request could change what runs on this machine; keep what it resolves to under %s/ or a protected_paths folder, or outside the repository", p, rel, r.protectedRoot)
	}
	return nil
}

func (r *repository) inside(p string) (string, bool) {
	for _, base := range []string{r.root, r.real} {
		if base == "" {
			continue
		}
		rel, err := filepath.Rel(base, p)
		if err != nil {
			continue
		}
		if rel == "." {
			return ".", true
		}
		if filepath.IsLocal(rel) {
			return filepath.ToSlash(rel), true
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
	if r.protectedRoot != "" && strings.HasPrefix(rel, r.protectedRoot+"/") {
		return true
	}
	for _, e := range r.protectedPaths {
		if rel == e || (strings.HasSuffix(e, "/") && strings.HasPrefix(rel, e)) {
			return true
		}
	}
	return false
}
