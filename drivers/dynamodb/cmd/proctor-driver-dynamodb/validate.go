package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/refs"
)

var savedNameRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func tableEntry(alias string) string {
	return "tables." + alias
}

type validation struct {
	r protocol.ValidateResult
}

func (v *validation) add(rule, path, format string, args ...any) {
	v.r.Problems = append(v.r.Problems, protocol.Problem{Rule: rule, Message: fmt.Sprintf(format, args...), Path: path})
}

func (d *driver) PolicyEntries() []protocol.PolicyEntry {
	out := make([]protocol.PolicyEntry, 0, len(d.aliases))
	for _, alias := range d.aliases {
		out = append(out, protocol.PolicyEntry{Key: tableEntry(alias), Rule: "DDB-01", Use: "a dynamodb step with table: " + alias})
	}
	return out
}

func (d *driver) Validate(ctx context.Context, p protocol.ValidateParams) (protocol.ValidateResult, error) {
	v := &validation{r: protocol.ValidateResult{Kind: protocol.KindObserve, Problems: []protocol.Problem{}}}
	switch p.Op {
	case opGet, opQuery:
		if p.Setup {
			v.add("FIX-03", "$.do", "reading DynamoDB is a verification step; setup goes through the application, so move this read into a scenario's steps")
		}
	case opPut:
		v.r.Kind = protocol.KindAct
	case opUpdate, opDelete:
		v.r.Kind, v.r.Destructive = protocol.KindAct, true
	default:
		v.add("EXE-01", "$.do", "the dynamodb driver has no operation %q; its operations are get, query, put, update and delete", p.Op)
		return v.r, nil
	}
	v.r.Refs = refs.NamesIn(p.Args)
	refs.RefuseFill(v.add, "$.with", p.Args, "a DynamoDB step")
	args, ok := p.Args.(map[string]any)
	if !ok {
		v.add("EXE-01", "$.with", "with must be an object")
		return v.r, nil
	}
	alias := ""
	switch t := args["table"].(type) {
	case string:
		if refs.Has(t) {
			v.add("DDB-01", "$.with.table", "table must name a table alias from the driver's policy literally, not through ${...}")
		} else if _, declared := d.tables[t]; !declared {
			v.add("DDB-01", "$.with.table", "table %q is not an alias in the dynamodb driver's policy in proctor.yaml (aliases: %s); name one of them, or add the table to the policy's tables", t, strings.Join(d.aliases, ", "))
		} else {
			alias = t
			v.r.Targets = []string{t}
			v.r.Uses = []string{tableEntry(t)}
		}
	default:
		v.add("DDB-01", "$.with.table", "table must name a table alias from the driver's policy")
	}
	if p.Op == opPut {
		item, isObject := args["item"].(map[string]any)
		if !isObject || len(item) == 0 {
			v.add("DDB-02", "$.with.item", "item must be an object with at least one attribute")
		} else if v.names("DDB-02", "$.with.item", "item", item) {
			v.values("$.with.item", item)
		}
		return v.r, nil
	}
	key, keyOK := v.key(args["key"])
	if _, has := args["index"]; has && p.Op == opGet {
		v.add("DDB-03", "$.with.index", "get reads a table by its primary key and can't use an index; use query to read an index")
	}
	if idx, has := args["index"].(string); has && p.Op == opQuery && strings.TrimSpace(idx) == "" {
		v.add("DDB-03", "$.with.index", "index must name an index of the table")
	}
	if p.Op == opUpdate {
		v.update(args, key)
	}
	if p.Op == opUpdate || p.Op == opDelete {
		v.condition(args)
		v.r.FixedTarget = !runScoped(refs.NamesIn(key))
	}
	if alias != "" && keyOK && p.Op != opQuery {
		if t, ok := itemTarget(alias, key); ok {
			v.r.ExactTargets = []string{t}
		}
	}
	return v.r, nil
}

func (v *validation) key(raw any) (map[string]any, bool) {
	m, isObject := raw.(map[string]any)
	switch {
	case !isObject || len(m) == 0:
		v.add("DDB-02", "$.with.key", "key must be an object with at least one attribute")
		return m, false
	case len(m) > 2:
		v.add("DDB-02", "$.with.key", "key names %d attributes; a key has a partition key and at most a sort key", len(m))
		return m, false
	}
	ok := v.names("DDB-02", "$.with.key", "key", m)
	for _, name := range slices.Sorted(maps.Keys(m)) {
		switch x := m[name].(type) {
		case string:
		case json.Number:
			if !jsonNumber.MatchString(x.String()) {
				v.add("DDB-02", "$.with.key."+name, "key attribute %s: %q isn't a JSON number", name, x.String())
				ok = false
			}
		default:
			v.add("DDB-02", "$.with.key."+name, "key attribute %s must be text or a number, as a DynamoDB key is, not %s", name, describeValue(x))
			ok = false
		}
	}
	return m, ok
}

func describeValue(x any) string {
	if m, isObject := x.(map[string]any); isObject {
		if tag, isSet := setTag(m); isSet {
			return "a set (" + tag + ")"
		}
	}
	return describe(x)
}

func (v *validation) names(rule, path, what string, m map[string]any) bool {
	for name := range m {
		if name == "" {
			v.add(rule, path, "%s has an attribute with an empty name; name every attribute", what)
			return false
		}
	}
	return true
}

func (v *validation) values(path string, m map[string]any) {
	if _, err := toValidate.attrMap(m, path); err != nil {
		if ae, ok := errors.AsType[*attrError](err); ok {
			v.add("DDB-05", ae.at, "%s", ae.msg)
		} else {
			v.add("DDB-05", path, "%v", err)
		}
	}
}

func (v *validation) update(args map[string]any, key map[string]any) {
	set, setIsObject := args["set"].(map[string]any)
	if raw, has := args["set"]; has && !setIsObject {
		v.add("DDB-04", "$.with.set", "set must be an object of attribute names and the values to write, not %s", describe(raw))
	}
	var remove []string
	if raw, has := args["remove"]; has {
		list, isList := raw.([]any)
		if !isList {
			v.add("DDB-04", "$.with.remove", "remove must be a list of attribute names, not %s", describe(raw))
		}
		seen := map[string]bool{}
		for i, e := range list {
			s, isText := e.(string)
			switch {
			case !isText || s == "":
				v.add("DDB-04", fmt.Sprintf("$.with.remove[%d]", i), "remove lists attribute names; this entry is %s", describeName(e))
			case seen[s]:
				v.add("DDB-04", fmt.Sprintf("$.with.remove[%d]", i), "remove lists %s twice", s)
			default:
				seen[s] = true
				remove = append(remove, s)
			}
		}
	}
	if len(set) == 0 && len(remove) == 0 {
		v.add("DDB-04", "$.with", "update needs set, remove or both, with at least one attribute between them")
	}
	if v.names("DDB-04", "$.with.set", "set", set) {
		for _, name := range slices.Sorted(maps.Keys(set)) {
			if _, isKey := key[name]; isKey {
				v.add("DDB-04", "$.with.set."+name, "set names %s, an attribute of key; an item's key can't change, so delete the item and put a new one instead", name)
			}
		}
		v.values("$.with.set", set)
	}
	for _, name := range remove {
		if _, isKey := key[name]; isKey {
			v.add("DDB-04", "$.with.remove", "remove names %s, an attribute of key; an item's key can't be removed, so delete the item instead", name)
		}
		if _, both := set[name]; both {
			v.add("DDB-04", "$.with.remove", "remove names %s, which set also names; an update either writes an attribute or removes it", name)
		}
	}
}

func describeName(e any) string {
	if s, isText := e.(string); isText && s == "" {
		return "empty"
	}
	return describe(e)
}

func (v *validation) condition(args map[string]any) {
	raw, has := args["condition"]
	if !has {
		return
	}
	m, isObject := raw.(map[string]any)
	if !isObject || len(m) == 0 {
		v.add("DDB-04", "$.with.condition", "condition must be an object of attribute names and the values the item must hold, with at least one attribute; leave it out to act without one")
		return
	}
	if v.names("DDB-04", "$.with.condition", "condition", m) {
		v.values("$.with.condition", m)
	}
}

func runScoped(names []string) bool {
	for _, n := range names {
		if refs.RunScoped(n) || savedNameRE.MatchString(n) {
			return true
		}
	}
	return false
}

func itemTarget(alias string, key map[string]any) (string, bool) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(key); err != nil {
		return "", false
	}
	return alias + "/" + strings.TrimSuffix(b.String(), "\n"), true
}
