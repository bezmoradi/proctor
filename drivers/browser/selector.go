package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/chromedp/cdproto/accessibility"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/dom"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

const (
	selCSS    = "css"
	selRole   = "role"
	selText   = "text"
	pickGroup = "proctor-pick"
)

var roleRE = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)

type selector struct {
	raw   string
	kind  string
	role  string
	name  string
	named bool
	text  string
	exact bool
}

func parseSelector(s string) (selector, error) {
	sel := selector{raw: s, kind: selCSS}
	switch {
	case strings.TrimSpace(s) == "":
		return sel, errors.New("is empty")
	case strings.HasPrefix(s, "role="):
		sel.kind = selRole
		rest := strings.TrimPrefix(s, "role=")
		role, attr, has := strings.Cut(rest, "[")
		if !roleRE.MatchString(role) {
			return sel, fmt.Errorf("%q needs an ARIA role in lower case after role=, such as role=button or role=link", s)
		}
		sel.role = role
		if !has {
			return sel, nil
		}
		if !strings.HasPrefix(attr, "name=") || !strings.HasSuffix(attr, "]") {
			return sel, fmt.Errorf("%q: after the role, only [name=\"...\"] may follow, such as role=button[name=\"Log out\"]", s)
		}
		name, err := unquote(strings.TrimSuffix(strings.TrimPrefix(attr, "name="), "]"))
		if err != nil {
			return sel, fmt.Errorf("%q: the name %v", s, err)
		}
		sel.name, sel.named = fold(name), true
		if sel.name == "" {
			return sel, fmt.Errorf("%q: the name is empty; leave [name=...] out to match any name", s)
		}
	case strings.HasPrefix(s, "text="):
		sel.kind = selText
		rest := strings.TrimPrefix(s, "text=")
		if strings.HasPrefix(rest, `"`) {
			t, err := unquote(rest)
			if err != nil {
				return sel, fmt.Errorf("%q: the text %v", s, err)
			}
			rest, sel.exact = t, true
		}
		sel.text = fold(rest)
		if sel.text == "" {
			return sel, fmt.Errorf("%q has no text after text=", s)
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

func (s selector) spec() map[string]any {
	switch s.kind {
	case selText:
		return map[string]any{"text": s.text, "exact": s.exact}
	case selRole:
		return map[string]any{"pick": -1, "count": 0}
	}
	return map[string]any{"css": s.raw}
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
	const findAll = (spec, picked) => {
		if (spec.css !== undefined) return {all: Array.from(document.querySelectorAll(spec.css)), count: -1};
		if (spec.text !== undefined) return {all: byText(spec.text, spec.exact), count: -1};
		return {all: spec.pick >= 0 ? [picked[spec.pick]] : [], count: spec.count};
	};
	const findOne = (spec, picked) => {
		if (spec.css !== undefined) return document.querySelector(spec.css);
		const r = findAll(spec, picked);
		return r.all.length > 0 ? r.all[0] : null;
	};
`

func textQuery(s selector) string {
	b, _ := json.Marshal(s.text)
	return fmt.Sprintf("(function (want, exact) {%s\treturn byText(want, exact)[0] || null;\n})(%s, %t)", findJS, b, s.exact)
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
		if len(found) == 0 {
			return []cdp.NodeID{}, nil
		}
		pushed, err := cdp.Call(ctx, t, dom.PushNodesByBackendIDsToFrontend, dom.PushNodesByBackendIDsToFrontendParams{BackendNodeIDs: found[:1]})
		if err != nil {
			return nil, err
		}
		return pushed.NodeIDs, nil
	}
}

func waitVisible(s selector) chromedp.Action[chromedp.Void] {
	switch s.kind {
	case selRole:
		return chromedp.WaitVisible(s.raw, chromedp.ByFunc(roleLookup(s)))
	case selText:
		return chromedp.WaitVisible(chromedp.JSPath(textQuery(s)))
	}
	return chromedp.WaitVisible(chromedp.CSS(s.raw))
}

func clickOn(s selector) chromedp.Action[chromedp.Void] {
	switch s.kind {
	case selRole:
		return chromedp.Click(s.raw, chromedp.ByFunc(roleLookup(s)))
	case selText:
		return chromedp.Click(chromedp.JSPath(textQuery(s)))
	}
	return chromedp.Click(chromedp.CSS(s.raw))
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
		specs[i]["pick"], specs[i]["count"] = -1, 0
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
		if len(found) == 0 {
			continue
		}
		obj, err := chromedp.Call(ctx, dom.ResolveNode, dom.ResolveNodeParams{BackendNodeID: found[0], ObjectGroup: pickGroup})
		if err != nil {
			return nil, err
		}
		if obj.Object == nil || obj.Object.ObjectID == "" {
			return nil, fmt.Errorf("selector %s matched an element the page can't hand over", s.raw)
		}
		specs[i]["pick"] = len(objs)
		objs = append(objs, obj.Object.ObjectID)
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
		return chromedp.Run(ctx, chromedp.Evaluate[T](expr))
	}
	call := make([]*runtime.CallArgument, 0, len(args)+len(objs))
	for _, a := range args {
		b, err := json.Marshal(a)
		if err != nil {
			return zero, err
		}
		call = append(call, &runtime.CallArgument{Value: b})
	}
	for _, o := range objs {
		call = append(call, &runtime.CallArgument{ObjectID: o})
	}
	yes := true
	r, err := chromedp.Call(ctx, runtime.CallFunctionOn, runtime.CallFunctionOnParams{
		FunctionDeclaration: fmt.Sprintf("function (...all) { return (%s).apply(null, all.slice(0, %d).concat([all.slice(%d)])); }", fn, len(args), len(args)),
		ObjectID:            objs[0],
		Arguments:           call,
		ReturnByValue:       &yes,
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
