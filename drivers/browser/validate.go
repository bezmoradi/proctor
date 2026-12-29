package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/refs"
	"github.com/bezmoradi/proctor/protocol/requestpath"
)

const (
	statusPath  = "$.status"
	waitMetPath = "$.wait_for_met"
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
	v := &validation{r: protocol.ValidateResult{Kind: protocol.KindAct, Problems: []protocol.Problem{}, Refs: []string{}}}
	args, _ := p.Args.(map[string]any)
	v.r.Refs = uniqueSorted(refNames(p.Args))
	switch p.Op {
	case OpOpen:
		v.r.NoStateChange = true
		v.open(args, p)
	case OpFill:
		v.r.NoStateChange = true
		v.selector(args, "selector")
		if s, ok := args["value"].(string); ok && !refs.Has(s) {
			if typedControl(s) {
				v.add("BROWSER-05", "$.with.value", "value contains a control character other than a tab or a line break; fill types text, it doesn't press keys")
			}
			if len(s) > maxValue {
				v.add("BROWSER-05", "$.with.value", "value is %d bytes; fill types at most %d", len(s), maxValue)
			}
		}
		if s, ok := args["value"].(string); ok {
			for _, m := range refs.NamesIn(s) {
				if n, ok := refs.FillSize(m); ok && n > maxValue {
					v.add("BROWSER-05", "$.with.value", "${%s} is longer than the %d bytes fill types; fill a shorter value", m, maxValue)
				}
			}
		}
		v.onlyInData("$.with.selector", args["selector"])
	case OpClick:
		v.selector(args, "selector")
		if w, ok := args["wait_for"].(string); ok {
			switch {
			case strings.HasPrefix(w, "/"):
				if err := requestpath.Check(w, false); err != nil {
					v.add("BROWSER-04", "$.with.wait_for", "wait_for: %v", err)
				}
			case strings.TrimSpace(w) == "":
				v.add("BROWSER-04", "$.with.wait_for", "wait_for is empty; give a selector to wait for, or a path starting with /, or leave it out")
			case !refs.Has(w):
				if _, err := parseSelector(w); err != nil {
					v.add("BROWSER-04", "$.with.wait_for", "wait_for %v", err)
				}
			}
		}
		v.waitClaim(args, p.Expect)
		v.onlyInData("$.with.selector", args["selector"])
		v.onlyInData("$.with.wait_for", args["wait_for"])
	case OpHover:
		v.r.NoStateChange = true
		v.selector(args, "selector")
		v.onlyInData("$.with.selector", args["selector"])
	case OpPage:
		v.r.Kind = protocol.KindObserve
		no := false
		v.r.StateCheck = &no
		v.page(args)
		v.onlyInData("$.with", p.Args)
	case OpNavigate:
		v.r.NoStateChange = true
		v.navigate(args)
	case OpAuthenticator:
		v.r.NoStateChange = true
		for _, msg := range authenticatorProblems(args) {
			v.add("BROWSER-07", "$.with.credential", "%s", msg)
		}
		v.onlyInData("$.with", p.Args)
	case OpCredentials, OpStorage:
		v.r.Kind = protocol.KindObserve
		no := false
		v.r.StateCheck = &no
		v.onlyInData("$.with", p.Args)
	case OpClock:
		for _, msg := range clockProblems(args) {
			v.add("BROWSER-08", "$.with", "%s", msg)
		}
		v.onlyInData("$.with", p.Args)
	default:
		v.add("EXE-01", "$.do", "the browser driver has no operation %q; it has %s", p.Op, strings.Join([]string{OpOpen, OpFill, OpClick, OpHover, OpPage, OpNavigate, OpAuthenticator, OpCredentials, OpStorage, OpClock}, ", "))
	}
	return v.r, nil
}

func (v *validation) open(args map[string]any, p protocol.ValidateParams) {
	if path, ok := args["path"].(string); ok {
		v.r.FixedTarget = !refs.Has(path)
		v.r.Targets = []string{"page" + refs.Template(path, "{}")}
		if err := requestpath.Check(path, false); err != nil {
			v.add("BROWSER-01", "$.with.path", "%v", err)
		}
	}
	query, _ := args["query"].(map[string]any)
	for _, k := range slices.Sorted(maps.Keys(query)) {
		if k == "" || strings.ContainsFunc(k, unicode.IsControl) {
			v.add("BROWSER-01", "$.with.query", "query parameter name %q is empty or has a control character; give a name of printable characters", k)
		}
	}
	if raw, has := args["auth"]; has {
		if s, ok := raw.(string); ok {
			if _, err := parseAuth(s); err != nil {
				v.add("BROWSER-02", "$.with.auth", "%v", err)
			} else if p.Identity == "" {
				v.add("BROWSER-02", "$.with.auth", "auth %q says where the credential goes, but the step names no identity; give the step an identity, or leave auth out", s)
			}
		}
	}
	for _, key := range []string{"path", "query", "auth", "clock"} {
		v.onlyInData("$.with."+key, args[key])
	}
	v.checkVariant(p)
}

func (v *validation) navigate(args map[string]any) {
	reload, hasReload := args["reload"]
	_, hasQuery := args["query"]
	path, hasPath := args["path"]
	switch {
	case hasReload && (hasPath || hasQuery):
		v.add("BROWSER-01", "$.with", "give path (with query) or reload: true, not both")
	case hasReload && reload != true:
		v.add("BROWSER-01", "$.with.reload", "reload must be true; leave it out and give path to go to a page")
	case !hasReload && !hasPath:
		v.add("BROWSER-01", "$.with", "give path (with query) to go to a page under base_url, or reload: true to load the page again")
	}
	if s, ok := path.(string); ok {
		if err := requestpath.Check(s, false); err != nil {
			v.add("BROWSER-01", "$.with.path", "%v", err)
		}
	}
	query, _ := args["query"].(map[string]any)
	for _, k := range slices.Sorted(maps.Keys(query)) {
		if k == "" || strings.ContainsFunc(k, unicode.IsControl) {
			v.add("BROWSER-01", "$.with.query", "query parameter name %q is empty or has a control character; give a name of printable characters", k)
		}
	}
	for _, key := range []string{"path", "query", "reload"} {
		v.onlyInData("$.with."+key, args[key])
	}
}

func (v *validation) waitClaim(args map[string]any, expect any) {
	ex, _ := expect.(map[string]any)
	equal, _ := ex["equal"].(map[string]any)
	claim, claimed := equal[waitMetPath]
	_, waits := args["wait_for"]
	switch {
	case waits && !claimed:
		v.add("BROWSER-04", "$.expect.equal", "a click with wait_for must expect %s: true in expect.equal, so a page that never gets there fails the step", waitMetPath)
	case waits && claim != true:
		v.add("BROWSER-04", "$.expect.equal", "%s must be expected to be true; to check that something doesn't appear, read it with %s.%s and never", waitMetPath, Name, OpPage)
	case !waits && claimed:
		v.add("BROWSER-04", "$.expect.equal", "%s is only in the answer of a click with wait_for", waitMetPath)
	}
}

func (v *validation) selector(args map[string]any, key string) {
	s, ok := args[key].(string)
	switch {
	case ok && strings.TrimSpace(s) == "":
		v.add("BROWSER-03", "$.with."+key, "%s is empty; give a CSS, role= or text= selector", key)
	case ok && !refs.Has(s):
		if _, err := parseSelector(s); err != nil {
			v.add("BROWSER-03", "$.with."+key, "%s %v", key, err)
		}
	}
}

func (v *validation) page(args map[string]any) {
	sel, _ := args["selectors"].(map[string]any)
	counts, _ := args["counts"].(map[string]any)
	if n := len(sel) + len(counts); n > maxSelectors {
		v.add("BROWSER-03", "$.with", "selectors and counts name %d elements; a read takes at most %d", n, maxSelectors)
	}
	for _, key := range []string{"selectors", "counts"} {
		group, _ := args[key].(map[string]any)
		for _, name := range slices.Sorted(maps.Keys(group)) {
			if !nameRE.MatchString(name) {
				v.add("BROWSER-03", "$.with."+key, "%s name %q must match ^[a-z][a-z0-9_]{0,62}$, so $.%s.<name> reads it", key, name, key)
			}
			s, ok := group[name].(string)
			at := "$.with." + key + "." + name
			switch {
			case ok && strings.TrimSpace(s) == "":
				v.add("BROWSER-03", at, "%s %s is empty; give a CSS, role= or text= selector", key, name)
			case ok && !refs.Has(s):
				parsed, err := parseSelector(s)
				switch {
				case err != nil:
					v.add("BROWSER-03", at, "%s %s %v", key, name, err)
				case key == "counts" && parsed.indexed:
					v.add("BROWSER-03", at, "counts %s %q counts every match, so it can't pick one with nth; read one element under selectors", name, s)
				}
			}
		}
	}
}

func (v *validation) onlyInData(at string, value any) {
	reported := map[string]bool{}
	for _, n := range refNames(value) {
		if (refs.IsFill(n) || refs.IsSecret(n)) && !reported[n] {
			reported[n] = true
			v.add("HTTP-02", at, "${%s} may be used only in the value of %s.%s", n, Name, OpFill)
		}
	}
}

func (v *validation) checkVariant(p protocol.ValidateParams) {
	if p.Variant == "" {
		return
	}
	if p.Setup {
		v.add("AUTH-06", "$.variant", "a credential variant is for negative tests, not setup; send it in the scenario's own steps")
		return
	}
	ex, _ := p.Expect.(map[string]any)
	equal, _ := ex["equal"].(map[string]any)
	raw, has := equal[statusPath]
	n, _ := raw.(json.Number)
	if !has || (n.String() != "401" && n.String() != "403") {
		v.add("AUTH-06", "$.expect.equal", "an open with credential variant %q must expect the page to be refused with 401 or 403 in expect.equal[%q]", p.Variant, statusPath)
	}
}

type authPlace struct {
	kind string
	name string
}

func parseAuth(s string) (authPlace, error) {
	switch {
	case s == "" || s == "header":
		return authPlace{kind: "header", name: "Authorization"}, nil
	case strings.HasPrefix(s, "header:"):
		name := strings.TrimPrefix(s, "header:")
		if !isToken(name) {
			return authPlace{}, fmt.Errorf("auth %q needs a valid HTTP header name after header:", s)
		}
		switch strings.ToLower(name) {
		case "cookie", "host", "content-length", "transfer-encoding", "connection":
			return authPlace{}, fmt.Errorf("auth %q names a header the browser owns; use cookie:<name> for a cookie", s)
		}
		return authPlace{kind: "header", name: name}, nil
	case strings.HasPrefix(s, "cookie:"):
		name := strings.TrimPrefix(s, "cookie:")
		if !isToken(name) {
			return authPlace{}, fmt.Errorf("auth %q needs a valid cookie name after cookie:", s)
		}
		return authPlace{kind: "cookie", name: name}, nil
	}
	return authPlace{}, fmt.Errorf("auth %q must be header (Authorization), header:<name> or cookie:<name>", s)
}
