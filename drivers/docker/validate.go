package docker

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/refs"
)

const (
	argsRule    = "DKR-03"
	maxLabels   = 20
	ruleUnknown = "EXE-01"
)

var (
	varName  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)?$`)
	secretRE = regexp.MustCompile(`^secret\.`)
)

type validation struct {
	r protocol.ValidateResult
}

func (v *validation) add(rule, path, format string, args ...any) {
	v.r.Problems = append(v.r.Problems, protocol.Problem{Rule: rule, Message: fmt.Sprintf(format, args...), Path: path})
}

func (d *Driver) PolicyEntries() []protocol.PolicyEntry {
	return nil
}

func (d *Driver) Validate(ctx context.Context, p protocol.ValidateParams) (protocol.ValidateResult, error) {
	v := &validation{r: protocol.ValidateResult{Kind: protocol.KindObserve, OutsideApp: true}}
	o, known := ops[p.Op]
	if !known {
		v.add(ruleUnknown, "$.do", "unknown operation %q; the docker driver has %s", p.Op, strings.Join(operations, ", "))
		return v.r, nil
	}
	if p.Setup {
		v.add("FIX-03", "$.do", "reading Docker is a verification step; setup goes through the application, so move this read into a scenario's steps")
	}
	args, isObject := p.Args.(map[string]any)
	if o.list {
		v.r.Targets = []string{o.kind.plural}
	}
	switch {
	case p.Args == nil && o.list:
	case !isObject:
		if o.list {
			v.add(argsRule, "$.with", "with must be an object with optional labels and has_labels, or left out")
		} else {
			v.add(argsRule, "$.with", "with must be an object with name")
		}
	case o.list:
		v.checkListArgs(args)
	default:
		v.checkName(args)
		if name, ok := args["name"].(string); ok {
			v.r.Targets = []string{o.kind.single + "/" + refs.Template(name, "{}")}
		}
	}
	v.r.Refs = refNames(p.Args)
	return v.r, nil
}

func (v *validation) checkName(args map[string]any) {
	raw, has := args["name"]
	name, isText := raw.(string)
	switch {
	case !has:
		v.add(argsRule, "$.with.name", "name is required: the exact name of the object, without Docker's leading /")
		return
	case !isText:
		v.add(argsRule, "$.with.name", "name must be text, not %s", show(raw))
		return
	}
	names, ok := v.refs("$.with.name", name)
	if !ok {
		return
	}
	if len(names) == 0 && !objectName.MatchString(name) {
		v.add(argsRule, "$.with.name", "name %q must match %s", name, objectName.String())
	}
}

func (v *validation) refs(at, s string) ([]string, bool) {
	names, err := references(s)
	if err != nil {
		v.add("HTTP-02", at, "%v", err)
		return nil, false
	}
	ok := true
	for _, n := range names {
		switch {
		case secretRE.MatchString(n):
			v.add("HTTP-02", at, refs.SecretRefusal("docker"), n, "a Docker read")
			ok = false
		case refs.IsFill(n):
			v.add("HTTP-02", at, refs.FillRefusal, n, "a Docker read")
			ok = false
		}
	}
	return names, ok
}

func (v *validation) checkListArgs(args map[string]any) {
	labels, hasLabels := args["labels"]
	lm, labelsAreObject := labels.(map[string]any)
	switch {
	case !hasLabels:
	case !labelsAreObject:
		v.add(argsRule, "$.with.labels", "labels must be an object of label keys and values, not %s", show(labels))
	case len(lm) == 0:
		v.add(argsRule, "$.with.labels", "labels is empty; leave it out to read every object in scope")
	case len(lm) > maxLabels:
		v.add(argsRule, "$.with.labels", "labels names %d keys; at most %d are allowed", len(lm), maxLabels)
	}
	for _, k := range slices.Sorted(maps.Keys(lm)) {
		at := "$.with.labels"
		switch {
		case refs.Has(k):
			v.add(argsRule, at, "label key %q must be literal; only values may hold ${...}", k)
			continue
		case !labelKey.MatchString(k):
			v.add(argsRule, at, "label key %q must match %s", k, labelKey.String())
			continue
		}
		val, isText := lm[k].(string)
		if !isText {
			v.add(argsRule, at, "the value of label %s must be text, not %s", k, show(lm[k]))
			continue
		}
		if strings.ContainsFunc(val, unicode.IsControl) {
			v.add(argsRule, at, "the value of label %s can't hold a newline or another control character", k)
			continue
		}
		v.refs(at, val)
	}
	has, hasHas := args["has_labels"]
	list, isList := has.([]any)
	switch {
	case !hasHas:
	case !isList:
		v.add(argsRule, "$.with.has_labels", "has_labels must be a list of label keys, not %s", show(has))
	case len(list) == 0 || len(list) > maxLabels:
		v.add(argsRule, "$.with.has_labels", "has_labels must name 1 to %d label keys", maxLabels)
	}
	seen := map[string]bool{}
	for i, e := range list {
		at := fmt.Sprintf("$.with.has_labels[%d]", i)
		k, isText := e.(string)
		switch {
		case !isText:
			v.add(argsRule, at, "a label key must be text, not %s", show(e))
		case refs.Has(k):
			v.add(argsRule, at, "label key %q must be literal", k)
		case !labelKey.MatchString(k):
			v.add(argsRule, at, "label key %q must match %s", k, labelKey.String())
		case seen[k]:
			v.add(argsRule, at, "label key %s is listed twice", k)
		case lm[k] != nil:
			v.add(argsRule, at, "label key %s is also in labels; name it once", k)
		}
		seen[k] = true
	}
	if len(lm)+len(list) > maxFilterTerms-1 {
		v.add(argsRule, "$.with", "labels and has_labels name %d keys together; at most %d are allowed", len(lm)+len(list), maxFilterTerms-1)
	}
}

func references(s string) ([]string, error) {
	var names []string
	found, err := refs.Names(s)
	if err != nil {
		return nil, err
	}
	for _, m := range found {
		if m != "run.id" && !varName.MatchString(m) && !refs.IsFill(m) && !secretRE.MatchString(m) && !refs.Computed(m) {
			return nil, fmt.Errorf("unsupported reference ${%s}: supported are ${run.id}, ${<identity>.<value>} and ${name} for values saved by earlier steps", m)
		}
		names = append(names, m)
	}
	return names, nil
}

func refNames(v any) []string {
	seen := map[string]bool{}
	var walk func(any)
	walk = func(v any) {
		switch x := v.(type) {
		case string:
			for _, m := range refs.NamesIn(x) {
				seen[m] = true
			}
		case map[string]any:
			for _, e := range x {
				walk(e)
			}
		case []any:
			for _, e := range x {
				walk(e)
			}
		}
	}
	walk(v)
	return slices.Sorted(maps.Keys(seen))
}
