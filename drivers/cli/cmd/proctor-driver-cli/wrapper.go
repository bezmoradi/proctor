package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path"
	"strconv"
	"strings"
	"unicode"

	"proctor/drivers/cli/sandbox"
)

const maxWrapperArgs = 64

var sandboxSHA256 string

type wrapper struct {
	path    string
	args    []string
	sha256  string
	sandbox *sandbox.Spec
}

func parseWrapper(list []string) (*wrapper, []string) {
	var msgs []string
	bad := func(format string, args ...any) {
		msgs = append(msgs, fmt.Sprintf(format, args...))
	}
	if len(list) == 0 {
		bad("is empty; give the absolute path of the program every command runs through, then its arguments, such as [/opt/sandbox/run, --]")
		return nil, msgs
	}
	w := &wrapper{path: list[0], args: list[1:]}
	switch p := w.path; {
	case strings.ContainsFunc(p, unicode.IsControl) || strings.ContainsAny(p, "\\"):
		bad("the program %q can't hold a backslash or a control character", p)
	case !strings.HasPrefix(p, "/") || path.Clean(p) != p:
		bad("the program %q must be a clean absolute path, such as /opt/sandbox/run; the wrapper isn't looked up on PATH", p)
	}
	if len(w.args) > maxWrapperArgs {
		bad("has %d arguments after the program; at most %d are allowed", len(w.args), maxWrapperArgs)
	}
	for i, a := range w.args {
		if strings.ContainsRune(a, 0) {
			bad("[%d] contains a NUL character", i+1)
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
	if sandboxSHA256 == "" || sum != sandboxSHA256 {
		return w, nil
	}
	spec, rest, err := sandbox.Parse(w.args)
	switch {
	case err != nil:
		bad("is %s, so its arguments must be its options, ending with --: %v", sandbox.Program, err)
	case len(rest) > 0:
		bad("is %s, so its arguments must end with --, after which the driver gives each command's program and arguments; remove %q", sandbox.Program, rest)
	default:
		if err := spec.Check(); err != nil {
			bad("is %s: %v", sandbox.Program, err)
		}
	}
	if len(msgs) > 0 {
		return nil, msgs
	}
	w.sandbox = &spec
	return w, nil
}

func (w *wrapper) hash() (string, error) {
	fi, err := os.Stat(w.path)
	switch {
	case err != nil:
		return "", fmt.Errorf("the program %s can't be run: %v", w.path, pathProblem(err))
	case !fi.Mode().IsRegular():
		return "", fmt.Errorf("the program %s isn't a regular file; point wrapper at the program file itself", w.path)
	case fi.Mode().Perm()&0o111 == 0:
		return "", fmt.Errorf("the program %s isn't executable; the driver runs it directly, without a shell, so set its executable bit (chmod +x, with a #! line for a script)", w.path)
	}
	f, err := os.Open(w.path)
	if err != nil {
		return "", fmt.Errorf("the program %s can't be read: %v", w.path, pathProblem(err))
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", fmt.Errorf("the program %s can't be read: %v", w.path, err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (w *wrapper) unchanged() error {
	sum, err := w.hash()
	switch {
	case err != nil:
		return fmt.Errorf("the binding's wrapper: %v (%s)", err, connectionRule)
	case sum != w.sha256:
		return fmt.Errorf("the binding's wrapper %s changed since the driver started: its sha256 was %s and is now %s, so the report would name another program than the one that ran; leave the wrapper unchanged while Proctor runs, and run again (%s)", w.path, w.sha256, sum, connectionRule)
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
