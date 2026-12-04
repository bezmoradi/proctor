package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/bezmoradi/proctor/protocol"
)

const (
	policyRule  = "FS-01"
	bindingRule = "FS-02"
	argsRule    = "FS-03"
	readRule    = "FS-04"
)

var rootNameRE = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)

type root struct {
	name  string
	given string
	real  string
}

type location struct {
	given string
	real  string
}

func parsePolicy(raw any) (map[string]*root, error) {
	var msgs []string
	bad := func(format string, args ...any) {
		msgs = append(msgs, "policy: "+fmt.Sprintf(format, args...))
	}
	pol, isObject := raw.(map[string]any)
	switch {
	case raw == nil:
		bad("is required: the fs driver reads only inside the folders its policy names, as roots: [<name>, ...], each given its path by the binding")
		return nil, ruleError(msgs, policyRule)
	case !isObject:
		bad("must be an object with roots, not %s", show(raw))
		return nil, ruleError(msgs, policyRule)
	}
	for _, k := range sortedKeys(pol) {
		if k != "roots" {
			bad("unknown key %q; the fs driver's policy has only roots", k)
		}
	}
	list, isList := pol["roots"].([]any)
	switch {
	case !isList:
		bad("roots must be a list of root names, such as [work], not %s", show(pol["roots"]))
	case len(list) == 0:
		bad("roots is empty; name at least one folder the driver may read")
	case len(list) > maxRoots:
		bad("roots names %d roots; at most %d are allowed", len(list), maxRoots)
	}
	out := map[string]*root{}
	for i, e := range list {
		name, isText := e.(string)
		switch {
		case !isText || !rootNameRE.MatchString(name):
			bad("roots[%d] %s must be a name matching %s", i, show(e), rootNameRE.String())
		case out[name] != nil:
			bad("roots[%d] repeats %q", i, name)
		default:
			out[name] = &root{name: name}
		}
	}
	if len(msgs) > 0 {
		return nil, ruleError(msgs, policyRule)
	}
	return out, nil
}

func parseConnection(raw any, roots map[string]*root) (*location, *containerTarget, error) {
	var msgs []string
	bad := func(format string, args ...any) {
		msgs = append(msgs, "connection: "+fmt.Sprintf(format, args...))
	}
	var conn struct {
		Roots      map[string]string `json:"roots"`
		Container  map[string]any    `json:"container"`
		Repository *struct {
			Root string `json:"root"`
		} `json:"repository"`
	}
	if err := protocol.Decode(raw, &conn); err != nil {
		bad("%v; the fs binding has only roots: { <name>: <absolute path> } and container: { name, socket }", err)
		return nil, nil, ruleError(msgs, bindingRule)
	}
	if conn.Repository == nil || !clean(conn.Repository.Root) {
		bad("repository.root is set by Proctor, as the clean absolute path of the repository; this command gave none")
		return nil, nil, ruleError(msgs, bindingRule)
	}
	var target *containerTarget
	if conn.Container != nil {
		target = parseContainer(conn.Container, bad)
	}
	repo := &location{given: conn.Repository.Root}
	if real, err := filepath.EvalSymlinks(repo.given); err == nil {
		repo.real = real
	} else {
		bad("repository.root %s can't be read: %v", repo.given, pathProblem(err))
	}
	for _, name := range sortedKeys(roots) {
		if _, ok := conn.Roots[name]; !ok {
			bad("roots.%s is required: the policy names root %s, so give the absolute path of the folder it stands for, such as roots: { %s: /tmp/work }", name, name, name)
		}
	}
	for _, name := range sortedKeys(conn.Roots) {
		p := conn.Roots[name]
		r := roots[name]
		switch {
		case r == nil:
			bad("roots.%s names a root the policy doesn't (it names %s); remove it, or add it to the fs driver's policy in proctor.yaml", name, strings.Join(sortedKeys(roots), ", "))
		case !clean(p):
			bad("roots.%s %q must be a clean absolute path, with no .., . or repeated separator", name, p)
		case target != nil:
			if p == "/" {
				bad("roots.%s is the container's /; give the folder whose files the steps read, such as the application's home", name)
			}
			r.given = p
		default:
			r.given = p
			if _, _, err := r.locate(repo); err != nil {
				bad("roots.%s: %s", name, strings.TrimSuffix(err.Error(), " ("+bindingRule+")"))
			}
		}
	}
	if len(msgs) > 0 {
		return nil, nil, ruleError(msgs, bindingRule)
	}
	return repo, target, nil
}

func (r *root) settle(repo *location) error {
	if r.real != "" {
		return nil
	}
	real, exists, err := r.locate(repo)
	switch {
	case err != nil:
		return err
	case !exists:
		return fmt.Errorf("%s doesn't exist; give the binding's roots.%s the path of a folder that is there before the run starts, such as one the environment's up script makes (%s)", r.given, r.name, bindingRule)
	}
	fi, err := os.Lstat(real)
	switch {
	case err != nil:
		return fmt.Errorf("%s can't be read: %v (%s)", real, pathProblem(err), bindingRule)
	case !fi.IsDir():
		return fmt.Errorf("%s isn't a folder; give the binding's roots.%s the path of the folder whose files the steps read (%s)", r.given, r.name, bindingRule)
	}
	r.real = real
	return nil
}

func (r *root) locate(repo *location) (string, bool, error) {
	real, err := filepath.EvalSymlinks(r.given)
	exists := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", false, fmt.Errorf("%s can't be read: %v (%s)", r.given, pathProblem(err), bindingRule)
	}
	pairs := [][2]string{{r.given, repo.given}}
	if repo.real != "" {
		pairs = append(pairs, [2]string{resolvedPart(r.given, real, exists), repo.real})
	}
	for _, p := range pairs {
		switch {
		case p[0] == p[1]:
			return "", false, fmt.Errorf("%s is the repository (%s), where the tested commit can plant the files a step reads; give a folder outside it, such as one under the instance's folder (%s)", r.given, p[1], bindingRule)
		case within(p[0], p[1]):
			return "", false, fmt.Errorf("%s is inside the repository (%s), where the tested commit can plant the files a step reads; give a folder outside it, such as one under the instance's folder (%s)", r.given, p[1], bindingRule)
		case within(p[1], p[0]):
			return "", false, fmt.Errorf("%s holds the repository (%s), where the tested commit can plant the files a step reads; give a folder outside it, such as one under the instance's folder (%s)", r.given, p[1], bindingRule)
		}
	}
	return real, exists, nil
}

func resolvedPart(given, real string, exists bool) string {
	if exists {
		return real
	}
	rest := ""
	for p := given; ; {
		parent := filepath.Dir(p)
		rest = filepath.Join(filepath.Base(p), rest)
		if parent == p {
			return given
		}
		if r, err := filepath.EvalSymlinks(parent); err == nil {
			return filepath.Join(r, rest)
		}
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

func checkRelative(p string) error {
	switch {
	case p == "":
		return errors.New("is empty; leave path out to name the root itself")
	case len(p) > maxPath:
		return fmt.Errorf("is %d bytes long; at most %d are allowed", len(p), maxPath)
	case strings.ContainsFunc(p, unicode.IsControl):
		return errors.New("can't hold a NUL, a line break or another control character")
	case strings.Contains(p, `\`):
		return errors.New("can't hold a backslash; separate names with /")
	case strings.HasPrefix(p, "/"):
		return errors.New("must be relative to the root, since the driver reads only inside its roots")
	case slices.Contains(strings.Split(p, "/"), ".."):
		return errors.New("can't hold .., since the driver reads only inside its roots")
	case path.Clean(p) != p || p == ".":
		return errors.New("must be a clean path below the root, with no . and no empty or repeated /")
	}
	return nil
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
