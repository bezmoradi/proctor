package fake

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/duration"
	"github.com/bezmoradi/proctor/protocol/fakerec"
	"github.com/bezmoradi/proctor/protocol/jsonpath"
	"github.com/bezmoradi/proctor/protocol/refs"
	"github.com/bezmoradi/proctor/protocol/schema"
)

var (
	varName    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)?$`)
	secretRE   = regexp.MustCompile(`^secret\.`)
	idRE       = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)
	methodRE   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)*/[A-Za-z_][A-Za-z0-9_]*$`)
	clientIDRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._~-]{0,127}$`)
	userIDRE   = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)
	userNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._%+@-]{0,127}$`)
)

var allOps = []string{OpReceived, OpFail, OpRespond, OpScript, OpLogin, OpSeed}

var oidcEndpoints = []string{"discovery", "jwks", "authorize", "token", "userinfo", "introspect", "revoke", "end_session"}

var imapCommands = []string{"APPEND", "AUTHENTICATE", "CAPABILITY", "CHECK", "CLOSE", "CONNECT", "COPY", "CREATE", "DELETE", "ENABLE", "EXAMINE", "EXPUNGE", "FETCH", "ID", "IDLE", "LIST", "LOGIN", "LOGOUT", "LSUB", "MOVE", "NAMESPACE", "NOOP", "RENAME", "SEARCH", "SELECT", "STARTTLS", "STATUS", "STORE", "SUBSCRIBE", "UNSELECT", "UNSUBSCRIBE"}

type problems struct {
	r *protocol.ValidateResult
}

func (pr problems) add(rule, path, format string, args ...any) {
	pr.r.Problems = append(pr.r.Problems, protocol.Problem{Rule: rule, Message: fmt.Sprintf(format, args...), Path: path})
}

func references(s string) ([]string, error) {
	var names []string
	found, err := refs.Names(s)
	if err != nil {
		return nil, err
	}
	for _, m := range found {
		if m != refs.RunID && !varName.MatchString(m) && !refs.IsFill(m) && !secretRE.MatchString(m) && !refs.Computed(m) {
			return nil, fmt.Errorf("unsupported reference ${%s}: supported are ${run.id}, ${<identity>.<value>} and ${name} for values saved by earlier steps", m)
		}
		names = append(names, m)
	}
	return names, nil
}

func checkRefs(pr problems, path, s string) {
	names, err := references(s)
	if err != nil {
		pr.add(RuleArgs, path, "%v", err)
		return
	}
	for _, n := range names {
		if refs.IsFill(n) || secretRE.MatchString(n) {
			pr.add(RuleArgs, path, "${%s} can't be used with the fake driver: the fake's log and the report would hold it", n)
		}
	}
}

func literal(pr problems, path string, v any) bool {
	if s, ok := v.(string); ok && refs.Has(s) {
		pr.add(RuleArgs, path, "%s can't be a reference; write it out", path[strings.LastIndex(path, ".")+1:])
		return false
	}
	return true
}

func walkData(pr problems, path string, v any) {
	switch x := v.(type) {
	case string:
		checkRefs(pr, path, x)
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(x)) {
			checkRefs(pr, path, k)
			walkData(pr, path+"."+k, x[k])
		}
	case []any:
		for i, e := range x {
			walkData(pr, fmt.Sprintf("%s[%d]", path, i), e)
		}
	}
}

func checkDuration(pr problems, path string, v any, lo, hi time.Duration, example string) {
	s, ok := v.(string)
	if !ok || !literal(pr, path, v) {
		return
	}
	if d, err := duration.Parse(s); err != nil || d < lo || d > hi {
		pr.add(RuleArgs, path, "%s %q must be a duration from %s to %s, such as %s", path[strings.LastIndex(path, ".")+1:], s, duration.Format(lo), duration.Format(hi), example)
	}
}

func argsObject(pr problems, p protocol.ValidateParams, schemaOf any, what string) (map[string]any, bool) {
	if p.Args == nil {
		p.Args = map[string]any{}
	}
	m, ok := p.Args.(map[string]any)
	if !ok {
		pr.add("EXE-01", "$.with", "with must be an object %s", what)
		return nil, false
	}
	for _, msg := range schema.Check(schemaOf, m, schema.AllowRefs) {
		pr.add("EXE-01", "$.with", "%s", msg)
	}
	return m, true
}

func (d *Driver) PolicyEntries() []protocol.PolicyEntry {
	return nil
}

func (d *Driver) Validate(ctx context.Context, p protocol.ValidateParams) (protocol.ValidateResult, error) {
	r := protocol.ValidateResult{Kind: protocol.KindObserve}
	pr := problems{&r}
	if !slices.Contains(allOps, p.Op) {
		pr.add("EXE-01", "$.do", "unknown operation %q; the fake driver has %s", p.Op, strings.Join(allOps, ", "))
		return r, nil
	}
	if d.mode == "" {
		pr.add(RuleArgs, "$.do", "the driver's policy names no mode, so no operation can be checked; give it mode, one of %s", strings.Join(Modes, ", "))
		return r, nil
	}
	if !d.spec.has(p.Op) {
		if p.Op != OpReceived {
			r.Kind = protocol.KindAct
		}
		pr.add(RuleArgs, "$.do", "mode %s has no operation %q; it has %s", d.mode, p.Op, strings.Join(d.spec.ops, ", "))
		return r, nil
	}
	switch p.Op {
	case OpReceived:
		return d.validateReceived(p), nil
	case OpFail:
		switch d.mode {
		case ModeHTTP:
			return validateHTTPFail(p), nil
		case ModeGRPC:
			return validateGRPCFail(p), nil
		}
		return validateMailFail(p), nil
	case OpRespond:
		return validateRespond(p), nil
	case OpScript:
		if d.mode == ModeMCP {
			return validateMCPScript(p), nil
		}
		return validateScript(p), nil
	case OpLogin:
		return validateLogin(p), nil
	}
	return validateSeed(p), nil
}

func (d *Driver) validateReceived(p protocol.ValidateParams) protocol.ValidateResult {
	yes := true
	r := protocol.ValidateResult{Kind: protocol.KindObserve, StateCheck: &yes, Targets: []string{d.spec.target}}
	if d.mode == ModeMail {
		r.Targets = []string{smtpTarget, imapTarget}
	}
	pr := problems{&r}
	if p.Setup {
		pr.add("FIX-03", "$.do", "reading what the application sent a fake is a verification step; setup goes through the application, so move this read into a scenario's steps")
	}
	if p.Args == nil {
		p.Args = map[string]any{}
	}
	if m, isObj := p.Args.(map[string]any); isObj {
		for _, k := range slices.Sorted(maps.Keys(m)) {
			if k != "after" && k != "where" && k != "text_contains" && k != "file" {
				pr.add(RuleArgs, "$.with."+k, "received takes after, where and text_contains, not %q; keep the entries whose %s is something with where, such as where: { $.%s: <value> }", k, k, k)
				delete(m, k)
			}
		}
	}
	m, ok := argsObject(pr, p, ReceivedArgsSchema, "with optional after, where and text_contains")
	if !ok {
		return r
	}
	if v, has := m["file"]; has {
		s, _ := v.(string)
		switch {
		case d.spec.sim:
			pr.add(RuleArgs, "$.with.file", "file names the JSONL file to read under the binding's folder, so only modes custom and spy take it; mode %s reads %s", d.mode, d.simName())
		case s == "":
			pr.add(RuleArgs, "$.with.file", "file is empty; give the file's path under the binding's folder, such as \"${out}/tmp/spy/records.jsonl\"")
		default:
			checkRefs(pr, "$.with.file", s)
			if !refs.Has(s) && !filepath.IsLocal(s) {
				pr.add(RuleArgs, "$.with.file", "file %q must be a relative path under the binding's folder, without .. or a leading /", s)
			}
		}
	}
	if v, ok := m["after"].(string); ok {
		checkRefs(pr, "$.with.after", v)
		if name, whole := refs.Whole(v); !whole || name == refs.RunID || refs.Computed(name) {
			pr.add(RuleArgs, "$.with.after", "after takes a whole number or a saved mark written as the whole value, such as \"${mark}\" saved from $.last_seq")
		}
	}
	if s, ok := m["text_contains"].(string); ok {
		if s == "" {
			pr.add(RuleArgs, "$.with.text_contains", "text_contains is empty, so it would keep every entry; leave it out, or give the text an entry must hold, such as \"${run.id}\"")
		}
		checkRefs(pr, "$.with.text_contains", s)
	}
	if w, has := m["where"]; has {
		if targets := d.checkWhere(pr, w); len(targets) > 0 {
			r.Targets = targets
		}
	}
	d.checkEntryPaths(pr, p)
	r.Refs = refs.NamesIn(p.Args)
	return r
}

func (d *Driver) checkWhere(pr problems, raw any) []string {
	w, ok := raw.(map[string]any)
	if !ok {
		return nil
	}
	for _, k := range slices.Sorted(maps.Keys(w)) {
		at := "$.with.where['" + k + "']"
		path, err := fakerec.ParsePath(k)
		if err != nil {
			pr.add(RuleArgs, at, "%v", err)
			continue
		}
		head, plain := path.Head()
		if !plain || !d.spec.field(head) {
			pr.add(RuleArgs, at, "where path %s names %q, which a mode %s entry doesn't have; its fields are %s", k, head, d.mode, strings.Join(d.spec.fieldNames(), ", "))
			continue
		}
		walkData(pr, at, w[k])
		if inner, isObj := w[k].(map[string]any); isObj && len(inner) == 1 {
			if pat, has := inner[fakerec.OpMatches]; has {
				if s, isText := pat.(string); isText && refs.Has(s) {
					pr.add(RuleArgs, at, "matches must be written out; a pattern can't hold ${...}")
					continue
				}
			}
		}
		if _, err := fakerec.ParseWhere(map[string]any{k: w[k]}); err != nil {
			pr.add(RuleArgs, at, "%v", err)
		}
	}
	return d.whereTargets(pr, w)
}

func (d *Driver) whereTargets(pr problems, w map[string]any) []string {
	exact := func(key string) (string, bool) {
		for k, v := range w {
			if fakerec.SamePath(k, key) {
				s, isText := v.(string)
				return s, isText
			}
		}
		return "", false
	}
	switch d.mode {
	case ModeHTTP, ModeWS:
		if v, ok := exact("$.route"); ok {
			switch {
			case refs.Has(v):
				pr.add(RuleArgs, "$.with.where['$.route']", "$.route takes a route id from the route file, not a reference, so the step's target is fixed")
			case !idRE.MatchString(v):
				pr.add(RuleArgs, "$.with.where['$.route']", "route %q is not a route id (^[a-z][a-z0-9_]{0,62}$)", v)
			default:
				return []string{routesTarget + "/" + v}
			}
		}
	case ModeMCP:
		if v, ok := exact("$.server"); ok {
			switch {
			case refs.Has(v):
				pr.add(RuleArgs, "$.with.where['$.server']", "$.server takes a server id from the sim's file, not a reference, so the step's target is fixed")
			case !idRE.MatchString(v):
				pr.add(RuleArgs, "$.with.where['$.server']", "server %q is not a server id (^[a-z][a-z0-9_]{0,62}$)", v)
			default:
				return []string{serversTarget + "/" + v}
			}
		}
	case ModeGRPC:
		if v, ok := exact("$.method"); ok {
			switch {
			case refs.Has(v):
				pr.add(RuleArgs, "$.with.where['$.method']", "$.method takes a method name written out, such as payments.v1.Payments/Charge, not a reference, so the step's target is fixed")
			case !methodRE.MatchString(v):
				pr.add(RuleArgs, "$.with.where['$.method']", "method %q must be package.Service/Method, such as payments.v1.Payments/Charge, without a leading /", v)
			default:
				return []string{methodsTarget + "/" + v}
			}
		}
	case ModeOIDC:
		if v, ok := exact("$.endpoint"); ok && !refs.Has(v) && !slices.Contains(oidcEndpoints, v) {
			pr.add(RuleArgs, "$.with.where['$.endpoint']", "endpoint %q is not one of %s", v, strings.Join(oidcEndpoints, ", "))
		}
		if v, ok := exact("$.client"); ok {
			switch {
			case refs.Has(v):
				pr.add(RuleArgs, "$.with.where['$.client']", "$.client takes a client id from the sim's configuration, not a reference, so the step's target is fixed")
			case !clientIDRE.MatchString(v):
				pr.add(RuleArgs, "$.with.where['$.client']", "client %q is not a client id (^[A-Za-z0-9][A-Za-z0-9._~-]{0,127}$)", v)
			default:
				return []string{clientsTarget + "/" + v}
			}
		}
	case ModeMail:
		if v, ok := exact("$.command"); ok && !refs.Has(v) && !slices.Contains(imapCommands, v) {
			pr.add(RuleArgs, "$.with.where['$.command']", "command %q is not one of %s, in capitals; FETCH also reads UID FETCH, and likewise for SEARCH, STORE, COPY, MOVE and EXPUNGE", v, strings.Join(imapCommands, ", "))
		}
		if v, ok := exact("$.kind"); ok {
			switch v {
			case "email", "refusal":
				return []string{smtpTarget}
			case "imap":
				return []string{imapTarget}
			}
			pr.add(RuleArgs, "$.with.where['$.kind']", "kind %q is not one of email, refusal and imap", v)
		}
	}
	if v, ok := exact("$.kind"); ok && d.mode != ModeMail && !slices.Contains(d.spec.kinds, v) {
		pr.add(RuleArgs, "$.with.where['$.kind']", "kind %q is never a mode %s entry's kind, which is %s", v, d.mode, strings.Join(d.spec.kinds, " or "))
	}
	return nil
}

var listMatchers = []string{"present", "absent"}

func (d *Driver) checkEntryPaths(pr problems, p protocol.ValidateParams) {
	ex, _ := p.Expect.(map[string]any)
	for _, matcher := range slices.Sorted(maps.Keys(ex)) {
		at := "$.expect." + matcher
		switch x := ex[matcher].(type) {
		case []any:
			if slices.Contains(listMatchers, matcher) {
				for _, e := range x {
					if s, ok := e.(string); ok {
						d.checkFactPath(pr, at, s)
					}
				}
			}
		case map[string]any:
			for _, path := range slices.Sorted(maps.Keys(x)) {
				d.checkFactPath(pr, at, path)
				if matcher == "any" || matcher == "none" || matcher == "count" {
					d.checkElementClaims(pr, at, path, matcher, x[path])
				}
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(p.Save)) {
		d.checkFactPath(pr, "$.save."+name, p.Save[name])
	}
}

func (d *Driver) checkElementClaims(pr problems, at, path, matcher string, v any) {
	segs, err := jsonpath.ParseQuery(path)
	if err != nil || len(segs) != 1 || segs[0].Name != fakerec.FieldEntries || segs[0].IsIndex || segs[0].Filter != nil {
		return
	}
	var claims []any
	if list, isList := v.([]any); isList {
		claims = list
	} else {
		claims = []any{v}
	}
	for _, c := range claims {
		m, _ := c.(map[string]any)
		if matcher == "count" {
			m, _ = m["where"].(map[string]any)
		}
		for _, rel := range slices.Sorted(maps.Keys(m)) {
			d.checkRelative(pr, at, path, rel)
		}
	}
}

func (d *Driver) checkRelative(pr problems, at, outer, rel string) {
	if rel == "$" {
		return
	}
	segs, err := jsonpath.ParseRelativeQuery(rel)
	if err != nil || len(segs) == 0 || segs[0].IsIndex || segs[0].Filter != nil || segs[0].Wildcard {
		return
	}
	if !d.spec.field(segs[0].Name) {
		pr.add(RuleArgs, at, "%s claims %s of each entry, and a mode %s entry has no %q; its fields are %s", outer, rel, d.mode, segs[0].Name, strings.Join(d.spec.fieldNames(), ", "))
	}
}

func (d *Driver) checkFactPath(pr problems, at, path string) {
	segs, err := jsonpath.ParseQuery(path)
	if err != nil || len(segs) < 2 || segs[0].Name != fakerec.FieldEntries || segs[0].IsIndex || segs[0].Filter != nil {
		return
	}
	el := segs[1]
	if el.Filter != nil {
		for _, c := range el.Filter.Conds {
			if len(c.Path) == 0 {
				continue
			}
			f := c.Path[0]
			if !f.IsIndex && f.Filter == nil && !d.spec.field(f.Name) {
				pr.add(RuleArgs, at, "%s filters on %q, which a mode %s entry doesn't have; its fields are %s", path, f.Name, d.mode, strings.Join(d.spec.fieldNames(), ", "))
			}
		}
	}
	if len(segs) < 3 || (!el.IsIndex && el.Filter == nil) {
		return
	}
	f := segs[2]
	if !f.IsIndex && f.Filter == nil && !d.spec.field(f.Name) {
		pr.add(RuleArgs, at, "%s names %q, which a mode %s entry doesn't have; its fields are %s", path, f.Name, d.mode, strings.Join(d.spec.fieldNames(), ", "))
	}
}

func modeArgs(pr problems, p protocol.ValidateParams, s map[string]any, mode, op, what string) (map[string]any, bool) {
	m, ok := p.Args.(map[string]any)
	if !ok {
		pr.add("EXE-01", "$.with", "with must be an object %s", what)
		return nil, false
	}
	props, _ := s["properties"].(map[string]any)
	known := map[string]any{}
	for _, k := range slices.Sorted(maps.Keys(m)) {
		if _, has := props[k]; !has {
			pr.add(RuleArgs, "$.with."+k, "mode %s's %s has no %q; it takes %s", mode, op, k, strings.Join(slices.Sorted(maps.Keys(props)), ", "))
			continue
		}
		known[k] = m[k]
	}
	for _, msg := range schema.Check(s, known, schema.AllowRefs) {
		pr.add("EXE-01", "$.with", "%s", msg)
	}
	return m, true
}

func unionSchema(schemas ...map[string]any) map[string]any {
	props := map[string]any{}
	for _, s := range schemas {
		p, _ := s["properties"].(map[string]any)
		for k, v := range p {
			if old, has := props[k]; has && !same(old, v) {
				props[k] = true
				continue
			}
			props[k] = v
		}
	}
	return map[string]any{"type": "object", "properties": props, "additionalProperties": false}
}
