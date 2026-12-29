package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/chromedp/cdproto/accessibility"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/dom"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"

	"github.com/bezmoradi/proctor/protocol/secretcut"
)

const (
	selCSS    = "css"
	selRole   = "role"
	selText   = "text"
	pickGroup = "proctor-pick"
	sampleCut = "..."
)

var (
	roleRE = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)
	nthRE  = regexp.MustCompile(`\s*>>\s*nth=(-?[0-9]+)$`)
)

const (
	nthLimit     = 9999
	shownMatches = 3
)

type selector struct {
	raw     string
	base    string
	kind    string
	role    string
	name    string
	named   bool
	text    string
	exact   bool
	nth     int
	indexed bool
}

func parseSelector(raw string) (selector, error) {
	sel := selector{raw: raw, base: raw, kind: selCSS}
	s := raw
	if m := nthRE.FindStringSubmatchIndex(raw); m != nil {
		n, err := strconv.Atoi(raw[m[2]:m[3]])
		if err != nil || n > nthLimit || n < -nthLimit {
			return sel, fmt.Errorf("%q: nth must be a whole number from %d to %d", raw, -nthLimit, nthLimit)
		}
		s, sel.nth, sel.indexed = raw[:m[0]], n, true
		sel.base = s
		if strings.TrimSpace(s) == "" {
			return sel, fmt.Errorf("%q has no selector before >> nth=", raw)
		}
	}
	if strings.Contains(unquoted(s), ">>") {
		return sel, fmt.Errorf("%q: only nth=<index> may follow >>, at the end, such as %s >> nth=0 for the first match (write text with >> in it as text=\"...\")", raw, strings.TrimSpace(strings.SplitN(s, ">>", 2)[0]))
	}
	switch {
	case strings.TrimSpace(s) == "":
		return sel, errors.New("is empty")
	case strings.HasPrefix(s, "role="):
		sel.kind = selRole
		rest := strings.TrimPrefix(s, "role=")
		role, attr, has := strings.Cut(rest, "[")
		if !roleRE.MatchString(role) {
			return sel, fmt.Errorf("%q needs an ARIA role in lower case after role=, such as role=button or role=link", raw)
		}
		sel.role = role
		if !has {
			return sel, nil
		}
		if !strings.HasPrefix(attr, "name=") || !strings.HasSuffix(attr, "]") {
			return sel, fmt.Errorf("%q: after the role, only [name=\"...\"] may follow, such as role=button[name=\"Log out\"]", raw)
		}
		name, err := unquote(strings.TrimSuffix(strings.TrimPrefix(attr, "name="), "]"))
		if err != nil {
			return sel, fmt.Errorf("%q: the name %v", raw, err)
		}
		sel.name, sel.named = fold(name), true
		if sel.name == "" {
			return sel, fmt.Errorf("%q: the name is empty; leave [name=...] out to match any name", raw)
		}
	case strings.HasPrefix(s, "text="):
		sel.kind = selText
		rest := strings.TrimPrefix(s, "text=")
		if strings.HasPrefix(rest, `"`) {
			t, err := unquote(rest)
			if err != nil {
				return sel, fmt.Errorf("%q: the text %v", raw, err)
			}
			rest, sel.exact = t, true
		}
		sel.text = fold(rest)
		if sel.text == "" {
			return sel, fmt.Errorf("%q has no text after text=", raw)
		}
	}
	return sel, nil
}

func unquote(s string) (string, error) {
	if len(s) < 2 || s[0] != '"' || s[len(s)-1] != '"' {
		return "", errors.New(`must be in double quotes`)
	}
	var b strings.Builder
	body := s[1 : len(s)-1]
	for i := 0; i < len(body); i++ {
		c := body[i]
		switch {
		case c == '\\' && i+1 < len(body) && (body[i+1] == '"' || body[i+1] == '\\'):
			b.WriteByte(body[i+1])
			i++
		case c == '\\' || c == '"':
			return "", errors.New(`may hold " and \ only as \" and \\`)
		default:
			b.WriteByte(c)
		}
	}
	return b.String(), nil
}

func fold(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func unquoted(s string) string {
	var b strings.Builder
	in := false
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case in && c == '\\' && i+1 < len(s):
			i++
		case c == '"':
			in = !in
		case !in:
			b.WriteByte(c)
		}
	}
	return b.String()
}

func (s selector) spec() map[string]any {
	out := map[string]any{"nth": nil}
	if s.indexed {
		out["nth"] = s.nth
	}
	switch s.kind {
	case selText:
		out["text"], out["exact"] = s.text, s.exact
	case selRole:
		out["pick"], out["count"], out["sample"] = -1, 0, []int{}
	default:
		out["css"] = s.base
	}
	return out
}

func (s selector) pickIndex(count int) int {
	switch {
	case !s.indexed && count == 1:
		return 0
	case !s.indexed:
		return -1
	case s.nth < 0 && count+s.nth >= 0:
		return count + s.nth
	case s.nth >= 0 && s.nth < count:
		return s.nth
	}
	return -1
}

const findJS = `
	const fold = (s) => String(s || "").replace(/\s+/g, " ").trim();
	const squeeze = (s) => String(s || "").replace(/\s+/g, "");
	const shown = (el) => typeof el.checkVisibility === "function" ? el.checkVisibility({visibilityProperty: true}) : !!(el.offsetWidth || el.offsetHeight || el.getClientRects().length);
	const skip = new Set(["SCRIPT", "STYLE", "TEMPLATE", "NOSCRIPT", "HEAD"]);
	const byText = (want, exact) => {
		const out = [];
		const low = want.toLowerCase();
		const bare = exact ? squeeze(want) : squeeze(low);
		const has = (text) => exact ? fold(text) === want : fold(text).toLowerCase().includes(low);
		const visit = (el) => {
			const all = exact ? squeeze(el.textContent) : squeeze(el.textContent).toLowerCase();
			if (skip.has(el.tagName) || !all.includes(bare)) return false;
			let inner = false;
			for (const c of el.children) {
				if (visit(c)) inner = true;
			}
			if (inner) return true;
			const text = typeof el.innerText === "string" ? el.innerText : el.textContent;
			if (has(text) && shown(el)) {
				out.push(el);
				return true;
			}
			return false;
		};
		const root = document.body || document.documentElement;
		if (root) visit(root);
		return out;
	};
	const describe = (el) => {
		let d = String(el.tagName || "").toLowerCase();
		if (el.id) d += "#" + el.id;
		const cls = typeof el.className === "string" ? el.className.trim().split(/\s+/).filter(Boolean).slice(0, 3) : [];
		for (const c of cls) d += "." + c;
		const text = fold(typeof el.innerText === "string" ? el.innerText : el.textContent);
		const short = (t) => JSON.stringify(t.length > 40 ? t.slice(0, 40) + "` + sampleCut + `" : t);
		if (text) {
			d += " " + short(text);
		} else {
			for (const a of ["aria-label", "placeholder", "name", "title"]) {
				const v = fold(el.getAttribute(a));
				if (v) {
					d += "[" + a + "=" + short(v) + "]";
					break;
				}
			}
		}
		if (!shown(el)) d += " (hidden)";
		return d;
	};
	const resolve = (spec, picked) => {
		let all = null, count;
		if (spec.css !== undefined) {
			all = Array.from(document.querySelectorAll(spec.css));
			count = all.length;
		} else if (spec.text !== undefined) {
			all = byText(spec.text, spec.exact);
			count = all.length;
		} else {
			count = spec.count;
		}
		const sample = all ? all.slice(0, 3) : spec.sample.map((i) => picked[i]);
		let el = null;
		if (spec.nth !== null) {
			if (all) {
				const i = spec.nth < 0 ? count + spec.nth : spec.nth;
				el = i >= 0 && i < count ? all[i] : null;
			} else if (spec.pick >= 0) {
				el = picked[spec.pick];
			}
		} else if (count === 1) {
			el = all ? all[0] : picked[spec.pick];
		}
		return {count: count, el: el, ambiguous: spec.nth === null && count > 1, sample: sample.map(describe)};
	};
`

const probeScript = `(function (spec, picked) {` + findJS + `
	const r = resolve(spec, picked);
	return {count: r.count, found: !!r.el, visible: !!r.el && shown(r.el), ambiguous: r.ambiguous, sample: r.sample};
})`

type matchState struct {
	Count     int      `json:"count"`
	Found     bool     `json:"found"`
	Visible   bool     `json:"visible"`
	Ambiguous bool     `json:"ambiguous"`
	Sample    []string `json:"sample"`
}

func elementQuery(s selector) string {
	b, _ := json.Marshal(s.spec())
	return fmt.Sprintf("(function (spec) {%s\tconst r = resolve(spec, []);\n\treturn r.ambiguous ? null : r.el;\n})(%s)", findJS, b)
}

func (s selector) roleMatches(nodes []*accessibility.Node) []cdp.BackendNodeID {
	var out []cdp.BackendNodeID
	for _, n := range nodes {
		if n == nil || n.Ignored || n.BackendDOMNodeID == 0 {
			continue
		}
		out = append(out, n.BackendDOMNodeID)
	}
	return out
}

func (s selector) roleParams() accessibility.QueryAXTreeParams {
	p := accessibility.QueryAXTreeParams{Role: s.role}
	if s.named {
		p.AccessibleName = s.name
	}
	return p
}

func roleLookup(s selector) func(context.Context, *chromedp.Target, *chromedp.Node) ([]cdp.NodeID, error) {
	return func(ctx context.Context, t *chromedp.Target, n *chromedp.Node) ([]cdp.NodeID, error) {
		p := s.roleParams()
		p.BackendNodeID = n.BackendNodeID
		res, err := cdp.Call(ctx, t, accessibility.QueryAXTree, p)
		if err != nil {
			return nil, err
		}
		found := s.roleMatches(res.Nodes)
		i := s.pickIndex(len(found))
		if i < 0 {
			return []cdp.NodeID{}, nil
		}
		pushed, err := cdp.Call(ctx, t, dom.PushNodesByBackendIDsToFrontend, dom.PushNodesByBackendIDsToFrontendParams{BackendNodeIDs: found[i : i+1]})
		if err != nil {
			return nil, err
		}
		return pushed.NodeIDs, nil
	}
}

func clickOn(s selector) chromedp.Action[chromedp.Void] {
	if s.kind == selRole {
		return chromedp.Click(s.raw, chromedp.ByFunc(roleLookup(s)))
	}
	return chromedp.Click(chromedp.JSPath(elementQuery(s)))
}

func matchesNote(count int, sample []string) string {
	shown := strings.Join(sample, ", ")
	if more := count - len(sample); more > 0 {
		shown += fmt.Sprintf(" and %d more", more)
	}
	return shown
}

func (t *tab) shownSample(sample string) string {
	at := strings.LastIndex(sample, sampleCut+`"`)
	if at < 0 {
		return sample
	}
	return secretcut.Trim(t.scrub(sample[:at]), t.cred.secret) + sample[at:]
}

func (t *tab) ambiguity(s selector, count int, sample []string) string {
	shown := make([]string, len(sample))
	for i, one := range sample {
		shown[i] = t.shownSample(one)
	}
	order := "document order"
	if s.kind == selRole {
		order = "the accessibility tree's order"
	}
	return fmt.Sprintf("the selector %s matches %d elements, and the browser driver never picks one of several: %s. Make the selector match only the element you mean, or pick one with %s >> nth=<index> (0 is the first match in %s, -1 the last)", s.raw, count, matchesNote(count, shown), s.base, order)
}

func (t *tab) waitOne(ctx context.Context, s selector) (matchState, error) {
	sels, spec := []selector{s}, s.spec()
	for {
		p, err := scriptOnce[matchState](ctx, probeScript, []any{spec}, sels, []map[string]any{spec})
		switch {
		case err != nil && (ctx.Err() != nil || !transient(err)):
			return p, err
		case err == nil && (p.Ambiguous || p.Visible):
			return p, nil
		}
		select {
		case <-ctx.Done():
			return p, ctx.Err()
		case <-time.After(pollEvery):
		}
	}
}

func (s selector) unseen(p matchState) string {
	switch {
	case p.Count == 0:
		return "no element matched the selector"
	case !p.Found:
		return fmt.Sprintf("nth=%d picked no element (%d matched)", s.nth, p.Count)
	}
	return "the element isn't visible"
}

func hasRole(sels []selector) bool {
	for _, s := range sels {
		if s.kind == selRole {
			return true
		}
	}
	return false
}

func resolveRoles(ctx context.Context, sels []selector, specs []map[string]any) ([]runtime.RemoteObjectID, error) {
	var objs []runtime.RemoteObjectID
	var doc runtime.RemoteObjectID
	for i, s := range sels {
		if s.kind != selRole {
			continue
		}
		specs[i]["pick"], specs[i]["count"], specs[i]["sample"] = -1, 0, []int{}
		if doc == "" {
			r, err := chromedp.Call(ctx, runtime.Evaluate, runtime.EvaluateParams{Expression: "document", ObjectGroup: pickGroup})
			if err != nil {
				return nil, err
			}
			if r.ExceptionDetails != nil || r.Result == nil || r.Result.ObjectID == "" {
				return nil, errors.New("the page has no document to search")
			}
			doc = r.Result.ObjectID
		}
		params := s.roleParams()
		params.ObjectID = doc
		res, err := chromedp.Call(ctx, accessibility.QueryAXTree, params)
		if err != nil {
			return nil, err
		}
		found := s.roleMatches(res.Nodes)
		specs[i]["count"] = len(found)
		resolve := func(id cdp.BackendNodeID) (int, error) {
			obj, err := chromedp.Call(ctx, dom.ResolveNode, dom.ResolveNodeParams{BackendNodeID: id, ObjectGroup: pickGroup})
			if err != nil {
				return 0, err
			}
			if obj.Object == nil || obj.Object.ObjectID == "" {
				return 0, fmt.Errorf("selector %s matched an element the page can't hand over", s.raw)
			}
			objs = append(objs, obj.Object.ObjectID)
			return len(objs) - 1, nil
		}
		sample := []int{}
		for _, id := range found[:min(len(found), shownMatches)] {
			k, err := resolve(id)
			if err != nil {
				return nil, err
			}
			sample = append(sample, k)
		}
		specs[i]["sample"] = sample
		if k := s.pickIndex(len(found)); k >= 0 {
			if k < len(sample) {
				specs[i]["pick"] = sample[k]
			} else if specs[i]["pick"], err = resolve(found[k]); err != nil {
				return nil, err
			}
		}
	}
	return objs, nil
}

func scriptOnce[T any](ctx context.Context, fn string, args []any, sels []selector, specs []map[string]any) (T, error) {
	var zero T
	var objs []runtime.RemoteObjectID
	if hasRole(sels) {
		defer func() {
			_, _ = chromedp.Call(ctx, runtime.ReleaseObjectGroup, runtime.ReleaseObjectGroupParams{ObjectGroup: pickGroup})
		}()
		var err error
		if objs, err = resolveRoles(ctx, sels, specs); err != nil {
			return zero, err
		}
	}
	if len(objs) == 0 {
		expr, err := jsCall(fn, append(append([]any{}, args...), []any{})...)
		if err != nil {
			return zero, err
		}
		return chromedp.Run(ctx, chromedp.Evaluate[T](expr, chromedp.EvalAwaitPromise))
	}
	packed, err := json.Marshal(args)
	if err != nil {
		return zero, err
	}
	call := make([]*runtime.CallArgument, 0, 1+len(objs))
	call = append(call, &runtime.CallArgument{Value: packed})
	for _, o := range objs {
		call = append(call, &runtime.CallArgument{ObjectID: o})
	}
	yes := true
	r, err := chromedp.Call(ctx, runtime.CallFunctionOn, runtime.CallFunctionOnParams{
		FunctionDeclaration: fmt.Sprintf("function (args, ...picked) { return (%s).apply(null, args.concat([picked])); }", fn),
		ObjectID:            objs[0],
		Arguments:           call,
		ReturnByValue:       &yes,
		AwaitPromise:        &yes,
		Silent:              &yes,
	})
	if err != nil {
		return zero, err
	}
	if r.ExceptionDetails != nil {
		return zero, &chromedp.ExceptionError{ExceptionDetails: r.ExceptionDetails}
	}
	if r.Result == nil {
		return zero, errors.New("the page gave no answer")
	}
	var out T
	if err := json.Unmarshal(r.Result.Value, &out); err != nil {
		return zero, fmt.Errorf("reading the page's answer: %v", err)
	}
	return out, nil
}

func runScript[T any](ctx context.Context, fn string, args []any, sels []selector, specs []map[string]any) (T, error) {
	for {
		v, err := scriptOnce[T](ctx, fn, args, sels, specs)
		if err == nil || ctx.Err() != nil || !transient(err) {
			return v, err
		}
		select {
		case <-ctx.Done():
			return v, ctx.Err()
		case <-time.After(pollEvery):
		}
	}
}
