package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/jsonpath"
	"github.com/bezmoradi/proctor/protocol/refs"
)

var redactRoots = []string{"from", "to", "headers", "body", "meta"}

var hiddenHeaders = []string{"authorization", "cookie", "private-token", "proxy-authorization", "set-cookie", "x-api-key", "x-auth-token", "x-subject-token"}

type redaction struct {
	written string
	segs    []jsonpath.Segment
}

func parsePolicy(raw any) ([]redaction, error) {
	if raw == nil {
		return nil, nil
	}
	var msgs []string
	bad := func(format string, args ...any) {
		msgs = append(msgs, "policy: "+fmt.Sprintf(format, args...))
	}
	pol, isObject := raw.(map[string]any)
	if !isObject {
		return nil, ruleError([]string{fmt.Sprintf("policy: must be an object with redact, or left out, not %s", show(raw))}, policyRule)
	}
	for _, k := range sortedKeys(pol) {
		if k != "redact" {
			bad("unknown key %q; the notebook driver's policy has only redact", k)
		}
	}
	var out []redaction
	if r, has := pol["redact"]; has {
		list, isList := r.([]any)
		switch {
		case !isList:
			bad("redact must be a list of paths in a message, such as [$.headers.x-vendor-key, $.body.card.number], not %s", show(r))
		case len(list) == 0:
			bad("redact is empty; leave it out, or list the paths in a message the driver hides")
		case len(list) > maxRedact:
			bad("redact lists %d paths; at most %d are allowed", len(list), maxRedact)
		}
		seen := map[string]bool{}
		for i, e := range list {
			s, isText := e.(string)
			if !isText {
				bad("redact[%d] %s must be a path, such as $.body.password", i, show(e))
				continue
			}
			segs, err := checkRedact(s)
			switch {
			case err != nil:
				bad("redact[%d] %q %v", i, s, err)
			case seen[jsonpath.String(segs)]:
				bad("redact[%d] repeats %q", i, s)
			default:
				seen[jsonpath.String(segs)] = true
				out = append(out, redaction{written: s, segs: segs})
			}
		}
	}
	if len(msgs) > 0 {
		return nil, ruleError(msgs, policyRule)
	}
	return out, nil
}

func checkRedact(s string) ([]jsonpath.Segment, error) {
	if refs.Has(s) {
		return nil, errors.New("must be written out; it can't hold ${...}")
	}
	segs, err := jsonpath.ParsePattern(s)
	if err != nil {
		return nil, err
	}
	if len(segs) == 0 || segs[0].IsIndex || segs[0].Wildcard || segs[0].Filter != nil || !slices.Contains(redactRoots, segs[0].Name) {
		return nil, fmt.Errorf("must start with one of %s, the keys of a message that hold what the application sent", "$."+strings.Join(redactRoots, ", $."))
	}
	return segs, nil
}

func redactAt(v any, segs []jsonpath.Segment) any {
	if len(segs) == 0 {
		return redactedValue
	}
	sg := segs[0]
	switch x := v.(type) {
	case map[string]any:
		switch {
		case sg.Wildcard:
			for k := range x {
				x[k] = redactAt(x[k], segs[1:])
			}
		case !sg.IsIndex:
			if child, has := x[sg.Name]; has {
				x[sg.Name] = redactAt(child, segs[1:])
			}
		}
	case []any:
		switch {
		case sg.Wildcard:
			for i := range x {
				x[i] = redactAt(x[i], segs[1:])
			}
		case sg.IsIndex:
			i := sg.Index
			if i < 0 {
				i += len(x)
			}
			if i >= 0 && i < len(x) {
				x[i] = redactAt(x[i], segs[1:])
			}
		}
	}
	return v
}

func (d *driver) hide(m map[string]any) {
	if h, ok := m["headers"].(map[string]any); ok {
		for _, name := range hiddenHeaders {
			if vals, has := h[name].([]any); has {
				for i := range vals {
					vals[i] = redactedValue
				}
			}
		}
	}
	for _, r := range d.redact {
		if child, has := m[r.segs[0].Name]; has {
			m[r.segs[0].Name] = redactAt(child, r.segs[1:])
		}
	}
}

type location struct {
	given string
	real  string
}

type book struct {
	given string
	dir   string
	name  string
	real  string
	repo  location
	index index
}

func parseConnection(raw any) (*book, error) {
	var msgs []string
	bad := func(format string, args ...any) {
		msgs = append(msgs, "connection: "+fmt.Sprintf(format, args...))
	}
	var conn struct {
		File       *string `json:"file"`
		Repository *struct {
			Root string `json:"root"`
		} `json:"repository"`
	}
	if err := protocol.Decode(raw, &conn); err != nil {
		bad("%v; the notebook binding has only file: <absolute path>", err)
		return nil, ruleError(msgs, bindingRule)
	}
	if conn.Repository == nil || !clean(conn.Repository.Root) {
		bad("repository.root is set by Proctor, as the clean absolute path of the repository; this command gave none")
		return nil, ruleError(msgs, bindingRule)
	}
	repo := location{given: conn.Repository.Root}
	if real, err := filepath.EvalSymlinks(repo.given); err == nil {
		repo.real = real
	} else {
		bad("repository.root %s can't be read: %v", repo.given, pathProblem(err))
	}
	switch {
	case conn.File == nil:
		bad("file is required: the absolute path of the notebook the fake writes, such as one under the instance's folder that up makes empty")
	case !clean(*conn.File):
		bad("file %q must be a clean absolute path, with no .., . or repeated separator", *conn.File)
	}
	if len(msgs) > 0 {
		return nil, ruleError(msgs, bindingRule)
	}
	b := &book{given: *conn.File, dir: filepath.Dir(*conn.File), name: filepath.Base(*conn.File), repo: repo}
	if err := b.outside(); err != nil {
		return nil, ruleError([]string{"connection: " + err.Error()}, bindingRule)
	}
	return b, nil
}

func (b *book) outside() error {
	pairs := [][2]string{{b.given, b.repo.given}}
	if b.repo.real != "" {
		pairs = append(pairs, [2]string{resolved(b.given), b.repo.real})
	}
	for _, p := range pairs {
		if within(p[0], p[1]) {
			return fmt.Errorf("file %s is inside the repository (%s), where the tested commit could plant a notebook that already holds the messages a step expects; give a path outside it, such as one under the instance's folder", b.given, p[1])
		}
	}
	return nil
}

func (b *book) settle() error {
	if b.real != "" {
		return nil
	}
	if err := b.outside(); err != nil {
		return fmt.Errorf("%v (%s)", err, bindingRule)
	}
	dir, err := filepath.EvalSymlinks(b.dir)
	if err != nil {
		return fmt.Errorf("the notebook's folder %s can't be read: %s; make it, and the notebook in it, before the run starts, such as with : > \"$notebook\" in up (%s)", b.dir, pathProblem(err), bindingRule)
	}
	full := filepath.Join(dir, b.name)
	fi, err := os.Lstat(full)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("the notebook %s doesn't exist; make it empty before the fake starts, such as with : > \"$notebook\" in up, so a wrong path can't read as a notebook with no messages (%s)", b.given, bindingRule)
	case err != nil:
		return fmt.Errorf("the notebook %s can't be read: %s (%s)", b.given, pathProblem(err), fileRule)
	case fi.Mode()&fs.ModeSymlink != 0:
		return fmt.Errorf("the notebook %s is a symbolic link, and the driver never follows one; give the path of the file itself (%s)", b.given, fileRule)
	case !fi.Mode().IsRegular():
		return fmt.Errorf("the notebook %s isn't a regular file; give the path of a file the fake appends to (%s)", b.given, fileRule)
	}
	if n, ok := links(fi); ok && n != 1 {
		return fmt.Errorf("the notebook %s has %d hard links, so it may share its content with a file elsewhere; give the fake a file of its own (%s)", b.given, n, fileRule)
	}
	b.dir = dir
	b.real = full
	return nil
}

func resolved(given string) string {
	rest := ""
	for p := given; ; {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return filepath.Join(r, rest)
		}
		parent := filepath.Dir(p)
		if parent == p {
			return given
		}
		rest = filepath.Join(filepath.Base(p), rest)
		p = parent
	}
}

func within(p, dir string) bool {
	if p == dir {
		return true
	}
	if !strings.HasSuffix(dir, string(filepath.Separator)) {
		dir += string(filepath.Separator)
	}
	return strings.HasPrefix(p, dir)
}

func clean(p string) bool {
	return p != "" && filepath.IsAbs(p) && filepath.Clean(p) == p && !strings.ContainsFunc(p, unicode.IsControl)
}

func pathProblem(err error) string {
	var pe *fs.PathError
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "it doesn't exist"
	case errors.Is(err, fs.ErrPermission):
		return "permission denied"
	case errors.As(err, &pe):
		return pe.Err.Error()
	}
	return err.Error()
}

func ruleError(msgs []string, rule string) error {
	return fmt.Errorf("%s (%s)", strings.Join(msgs, "; "), rule)
}

func show(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}

func sortedKeys[V any](m map[string]V) []string {
	return slices.Sorted(maps.Keys(m))
}
