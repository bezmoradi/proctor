package main

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/jsonpath"
	"github.com/bezmoradi/proctor/protocol/refs"
)

var varName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)?$`)

const runIDRef = "run.id"

var formatFields = map[string]string{
	"text":           formatText,
	"text_truncated": formatText,
	"lines":          formatLines,
	"json":           formatJSON,
	"yaml":           formatYAML,
	"dotenv":         formatDotenv,
}

type validation struct {
	r protocol.ValidateResult
}

func (v *validation) add(rule, path, format string, args ...any) {
	v.r.Problems = append(v.r.Problems, protocol.Problem{Rule: rule, Message: fmt.Sprintf(format, args...), Path: path})
}

func (d *driver) Validate(ctx context.Context, p protocol.ValidateParams) (protocol.ValidateResult, error) {
	yes := true
	v := &validation{r: protocol.ValidateResult{Kind: protocol.KindObserve, OutsideApp: true, StateCheck: &yes, Problems: []protocol.Problem{}, Refs: []string{}}}
	switch p.Op {
	case opTree, opRead:
	default:
		v.add("EXE-01", "$.do", "the fs driver has no operation %q; it has %s and %s", p.Op, opTree, opRead)
		return v.r, nil
	}
	refuseFill(v.add, "$.with", p.Args, "an fs step")
	if p.Setup {
		v.add("FIX-03", "$.do", "fs.%s reads files, so it's a verification step; setup goes through an act, such as a cli command, or the application", p.Op)
	}
	args, _ := p.Args.(map[string]any)
	name, isText := args["root"].(string)
	switch {
	case !isText:
	case refs.Has(name):
		v.add(argsRule, "$.with.root", "root %q must be written as the policy names it; it can't hold ${...}", name)
	case d.roots[name] == nil:
		v.add(argsRule, "$.with.root", "root %q isn't one the fs driver's policy names (it names %s); the driver reads only inside its roots", name, strings.Join(sortedKeys(d.roots), ", "))
	default:
		v.r.Uses = []string{entryKey(name)}
		v.r.Targets = []string{"root/" + name}
	}
	if raw, has := args["path"]; has {
		if s, isText := raw.(string); isText {
			v.checkPath(s)
		}
	}
	if list, isList := args["exclude"].([]any); isList {
		v.checkExclude(list)
	}
	v.r.Refs = refs.NamesIn(args)
	if p.Op == opRead {
		format, _ := args["format"].(string)
		if format == "" {
			format = formatText
		}
		if slices.Contains(formats, format) {
			v.checkClaims(p.Expect, format)
		}
	}
	return v.r, nil
}

func (v *validation) checkPath(s string) {
	toks, err := refs.Scan(s)
	if err != nil {
		v.add(argsRule, "$.with.path", "%v", err)
		return
	}
	for _, t := range toks {
		if !t.Ref {
			continue
		}
		switch n := t.Name; {
		case strings.HasPrefix(n, "secret."):
			v.add(argsRule, "$.with.path", "${%s} can't name a file; a path is shown in the report", n)
			return
		case fillRE.MatchString(n):
			return
		case n != runIDRef && !varName.MatchString(n) && !refs.Computed(n):
			v.add(argsRule, "$.with.path", "unsupported reference ${%s}: supported are ${run.id}, ${<identity>.<value>}, ${instance.name}, ${instance.index} and ${name} for values saved by earlier steps", n)
			return
		}
	}
	if err := checkRelative(refs.Template(s, "x")); err != nil {
		v.add(argsRule, "$.with.path", "path %q %v", s, err)
	}
}

func (v *validation) checkExclude(list []any) {
	if len(list) > maxExclude {
		v.add(argsRule, "$.with.exclude", "exclude lists %d names; at most %d are allowed", len(list), maxExclude)
	}
	seen := map[string]bool{}
	for i, e := range list {
		s, _ := e.(string)
		at := fmt.Sprintf("$.with.exclude[%d]", i)
		switch {
		case refs.Has(s):
			v.add(argsRule, at, "%q must be a name as written; it can't hold ${...}", s)
		case s == "" || s == "." || s == ".." || strings.ContainsAny(s, `/\`) || strings.ContainsFunc(s, unicode.IsControl):
			v.add(argsRule, at, "%q must be one name in a folder, such as .git, with no / or control character", s)
		case seen[s]:
			v.add(argsRule, at, "repeats %q", s)
		}
		seen[s] = true
	}
}

func (v *validation) checkClaims(expect any, format string) {
	ex, _ := expect.(map[string]any)
	told := map[string]bool{}
	for _, matcher := range sortedKeys(ex) {
		for _, p := range claimPaths(ex[matcher]) {
			segs, err := jsonpath.ParseQuery(p)
			if err != nil || len(segs) == 0 || segs[0].IsIndex {
				continue
			}
			want, ok := formatFields[segs[0].Name]
			if ok && want != format && !told[segs[0].Name] {
				told[segs[0].Name] = true
				v.add(argsRule, "$.expect."+matcher, "%s: fs.read gives $.%s only with format: %s, and this step reads with format: %s, so the claim could never pass; set format: %s, or claim $.%s", p, segs[0].Name, want, format, want, fieldOf(format))
			}
		}
	}
}

func fieldOf(format string) string {
	if format == formatText {
		return "text"
	}
	return format
}

func claimPaths(raw any) []string {
	switch x := raw.(type) {
	case map[string]any:
		return sortedKeys(x)
	case []any:
		var out []string
		for _, e := range x {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
		return out
	case string:
		return []string{x}
	}
	return nil
}

const fillRefusal = "${%s} can't stand in %s: ${fill(N)} may stand only in an http request's body or headers, a ws.connect's headers, a ws.send's json or text, or a browser.fill value"

var fillRE = regexp.MustCompile(`^fill\([0-9]+\)$`)

func refuseFill(add func(rule, path, format string, args ...any), at string, value any, place string) {
	switch x := value.(type) {
	case string:
		for _, n := range refs.NamesIn(x) {
			if fillRE.MatchString(n) {
				add("HTTP-02", at, fillRefusal, n, place)
			}
		}
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(x)) {
			refuseFill(add, jsonpath.Child(at, k), k, place)
			refuseFill(add, jsonpath.Child(at, k), x[k], place)
		}
	case []any:
		for i, e := range x {
			refuseFill(add, fmt.Sprintf("%s[%d]", at, i), e, place)
		}
	}
}
