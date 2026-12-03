package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"

	"github.com/bezmoradi/proctor/protocol"
)

const hidden = "[hidden]"

type openArgs struct {
	Path  string         `json:"path"`
	Query map[string]any `json:"query"`
	Auth  string         `json:"auth"`
	Clock string         `json:"clock"`
}

type navigateArgs struct {
	Path   string         `json:"path"`
	Query  map[string]any `json:"query"`
	Reload *bool          `json:"reload"`
}

type fillArgs struct {
	Selector string `json:"selector"`
	Value    string `json:"value"`
}

type clickArgs struct {
	Selector string `json:"selector"`
	WaitFor  string `json:"wait_for"`
}

type pageArgs struct {
	Selectors map[string]string `json:"selectors"`
}

func (d *Driver) Call(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	if !d.configured {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseNotConfigured, "the browser driver has no connection")
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultTimeout)
		defer cancel()
	}
	switch p.Op {
	case OpOpen:
		return d.open(ctx, p)
	case OpFill:
		return d.fill(ctx, p)
	case OpClick:
		return d.click(ctx, p)
	case OpPage:
		return d.page(ctx, p)
	case OpNavigate:
		return d.navigate(ctx, p)
	case OpAuthenticator:
		return d.authenticator(ctx, p)
	case OpCredentials:
		return d.credentials(ctx, p)
	case OpStorage:
		return d.storage(ctx, p)
	case OpClock:
		return d.clock(ctx, p)
	}
	return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "the browser driver has no operation %q", p.Op)
}

func invalid(op string, err error) error {
	return protocol.Errorf(protocol.CauseInvalidRequest, "%s: %v", op, err)
}

func failed(ctx context.Context, what string, err error) error {
	var le *chromedp.LoadError
	if errors.As(err, &le) {
		return protocol.Errorf(protocol.CauseUnreachable, "%s: the page didn't load: %s", what, le.ErrorText)
	}
	cause := errCause(ctx, err)
	if cause == protocol.CauseTimeout && errors.Is(err, context.DeadlineExceeded) {
		return protocol.Errorf(cause, "%s: the browser didn't finish before the deadline", what)
	}
	return protocol.Errorf(cause, "%s: %v", what, err)
}

func (d *Driver) buildCredential(a openArgs, cred *protocol.Credential) (credential, error) {
	var c credential
	place, err := parseAuth(a.Auth)
	if err != nil {
		return c, err
	}
	if cred == nil {
		if a.Auth != "" {
			return c, fmt.Errorf("auth %q is set but the step has no identity with a credential", a.Auth)
		}
		return c, nil
	}
	switch {
	case cred.Value == "":
		return c, fmt.Errorf("identity %q: the credential is empty", cred.Identity)
	case hasControl(cred.Value):
		return c, fmt.Errorf("identity %q: the credential contains a line break or control character", cred.Identity)
	case cred.Scheme != protocol.SchemeBearer && cred.Scheme != protocol.SchemeHeader:
		return c, fmt.Errorf("identity %q: unknown credential scheme %q", cred.Identity, cred.Scheme)
	}
	c.secret = cred.Value
	c.value = cred.Value
	switch place.kind {
	case "cookie":
		if !isCookieValue(cred.Value) {
			return c, fmt.Errorf("identity %q: the credential can't be sent as a cookie because it holds a space, a quote, a comma, a semicolon or a backslash", cred.Identity)
		}
		c.cookie = place.name
	default:
		c.header = place.name
		if cred.Scheme == protocol.SchemeBearer {
			c.value = "Bearer " + cred.Value
		}
	}
	return c, nil
}

func (d *Driver) pageURL(a openArgs) (string, error) {
	if err := checkPath(a.Path, true); err != nil {
		return "", err
	}
	q := url.Values{}
	for _, k := range sortedKeys(a.Query) {
		v, err := scalarText(a.Query[k])
		if err != nil {
			return "", fmt.Errorf("query %s: %v", k, err)
		}
		q.Set(k, v)
	}
	target := d.base.Scheme + "://" + d.base.Host + d.basePath() + a.Path
	if len(q) > 0 {
		target += "?" + q.Encode()
	}
	u, err := url.Parse(target)
	if err != nil {
		return "", err
	}
	if o, _ := originOf(u); o != d.baseOrigin || !strings.HasPrefix(u.EscapedPath(), d.basePath()+"/") {
		return "", fmt.Errorf("URL %s leaves base_url", target)
	}
	return target, nil
}

func shownPath(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	out := u.EscapedPath()
	if u.RawQuery != "" {
		out += "?" + u.RawQuery
	}
	return out
}

func (d *Driver) open(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	if p.Handle != "" {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "%s opens a handle; it can't run on one", OpOpen)
	}
	var a openArgs
	if err := protocol.Decode(p.Args, &a); err != nil {
		return protocol.CallResult{}, invalid(OpOpen, err)
	}
	cred, err := d.buildCredential(a, p.Credential)
	if err != nil {
		return protocol.CallResult{}, invalid(OpOpen, err)
	}
	target, err := d.pageURL(a)
	if err != nil {
		return protocol.CallResult{}, invalid(OpOpen, err)
	}
	if a.Clock != "" && a.Clock != clockInstall {
		return protocol.CallResult{}, invalid(OpOpen, fmt.Errorf("clock %q must be %s", a.Clock, clockInstall))
	}
	start := time.Now()
	t, err := d.openTab(ctx, cred)
	if err != nil {
		if lasting(err) {
			return protocol.CallResult{}, protocol.Lastingf(protocol.CauseNotConfigured, "open %s: %v", shownPath(target), err)
		}
		return protocol.CallResult{}, failed(ctx, "open "+shownPath(target), err)
	}
	cctx, cancel := within(ctx, t.ctx)
	defer cancel()
	if a.Clock == clockInstall {
		if err := t.installClock(cctx, 0); err != nil {
			d.discard(t)
			return protocol.CallResult{}, failed(cctx, "open "+t.scrub(shownPath(target)), err)
		}
	}
	resp, err := chromedp.Run(cctx, chromedp.NavigateResponse(target))
	if err != nil {
		d.discard(t)
		return protocol.CallResult{}, d.loadFailed(cctx, "open "+t.scrub(shownPath(target)), target, err)
	}
	status := int64(0)
	if resp != nil {
		status = resp.Status
	}
	if status < 100 || status > 999 {
		d.discard(t)
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "open %s: the page loaded without an HTTP status", shownPath(target))
	}
	where, title, err := t.location(cctx)
	if err != nil {
		d.discard(t)
		return protocol.CallResult{}, failed(cctx, "open "+shownPath(target), err)
	}
	st := t.state(cctx)
	id := d.add(t)
	return protocol.CallResult{
		Fact: map[string]any{"url": where, "status": status, "title": title},
		Evidence: protocol.Evidence{
			Summary:         fmt.Sprintf("open %s -> %d, %q, as %s%s", t.scrub(shownPath(target)), status, cut(title, 200), id, clockNote(a.Clock)),
			RequestExcerpt:  "GET " + t.scrub(target) + d.credentialNote(cred),
			ResponseExcerpt: excerpt(fmt.Sprintf("HTTP %d\n", status) + st.lines()),
			DurationMS:      time.Since(start).Milliseconds(),
		},
		Handle: id,
	}, nil
}

func clockNote(c string) string {
	if c == clockInstall {
		return ", with a fake clock"
	}
	return ""
}

func (d *Driver) navigate(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	t, err := d.lookup(p.Handle)
	if err != nil {
		return protocol.CallResult{}, err
	}
	var a navigateArgs
	if err := protocol.Decode(p.Args, &a); err != nil {
		return protocol.CallResult{}, invalid(OpNavigate, err)
	}
	reload := a.Reload != nil
	switch {
	case reload && (a.Path != "" || a.Query != nil):
		return protocol.CallResult{}, invalid(OpNavigate, errors.New("give path (with query) or reload, not both"))
	case reload && !*a.Reload:
		return protocol.CallResult{}, invalid(OpNavigate, errors.New("reload must be true; leave it out to go to a path"))
	case !reload && a.Path == "":
		return protocol.CallResult{}, invalid(OpNavigate, errors.New("give path (with query) or reload: true"))
	}
	target := ""
	if !reload {
		if target, err = d.pageURL(openArgs{Path: a.Path, Query: a.Query}); err != nil {
			return protocol.CallResult{}, invalid(OpNavigate, err)
		}
	}
	start := time.Now()
	cctx, cancel := within(ctx, t.ctx)
	defer cancel()
	what, request := "", ""
	var resp *network.Response
	if reload {
		what, request = "reload on "+p.Handle, "reload"
		resp, err = chromedp.RunResponse(cctx, chromedp.Func(func(ctx context.Context, tg *chromedp.Target) error {
			_, err := cdp.Call(ctx, tg, page.Reload, page.ReloadParams{})
			return err
		}))
	} else {
		what = fmt.Sprintf("navigate %s on %s", t.scrub(shownPath(target)), p.Handle)
		request = "GET " + t.scrub(target)
		resp, err = chromedp.Run(cctx, chromedp.NavigateResponse(target))
	}
	if err != nil {
		if target == "" {
			return protocol.CallResult{}, failed(cctx, what, err)
		}
		return protocol.CallResult{}, d.loadFailed(cctx, what, target, err)
	}
	status := int64(0)
	if resp != nil {
		status = resp.Status
	}
	if status < 100 || status > 999 {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "%s: the page loaded without an HTTP status", what)
	}
	where, title, err := t.location(cctx)
	if err != nil {
		return protocol.CallResult{}, failed(cctx, what, err)
	}
	st := t.state(cctx)
	return protocol.CallResult{
		Fact: map[string]any{"url": where, "status": status, "title": title},
		Evidence: protocol.Evidence{
			Summary:         fmt.Sprintf("%s -> %s %d, %q", what, shownPath(where), status, cut(title, 200)),
			RequestExcerpt:  request,
			ResponseExcerpt: excerpt(fmt.Sprintf("HTTP %d\n", status) + st.lines()),
			DurationMS:      time.Since(start).Milliseconds(),
		},
	}, nil
}

func (d *Driver) loadFailed(ctx context.Context, what, target string, err error) error {
	var le *chromedp.LoadError
	if !errors.As(err, &le) || d.remoteURL != "" || (!strings.Contains(le.ErrorText, "PROXY") && !strings.Contains(le.ErrorText, "SOCKS")) {
		return failed(ctx, what, err)
	}
	u, perr := url.Parse(target)
	if perr != nil {
		return failed(ctx, what, err)
	}
	port := u.Port()
	if port == "" {
		port = "80"
		if u.Scheme == "https" {
			port = "443"
		}
	}
	if why := d.engine.gateOutcome(net.JoinHostPort(strings.ToLower(u.Hostname()), port)); why != "" {
		return protocol.Errorf(protocol.CauseUnreachable, "%s: the page didn't load: the browser driver's network gate %s (%s)", what, why, le.ErrorText)
	}
	return protocol.Errorf(protocol.CauseUnreachable, "%s: the page didn't load: the browser couldn't use the browser driver's network gate (%s)", what, le.ErrorText)
}

func (d *Driver) credentialNote(c credential) string {
	switch {
	case c.header != "":
		return fmt.Sprintf("\n%s: %s (sent to %s only)", c.header, hidden, d.baseOrigin)
	case c.cookie != "":
		return fmt.Sprintf("\nCookie: %s=%s", c.cookie, hidden)
	}
	return ""
}

func (t *tab) location(ctx context.Context) (string, string, error) {
	type where struct {
		URL   string `json:"url"`
		Title string `json:"title"`
	}
	w, err := retryEval[where](ctx, `({url: location.href, title: document.title})`)
	if err != nil {
		return "", "", err
	}
	return t.scrub(w.URL), t.scrub(w.Title), nil
}

func retryEval[T any](ctx context.Context, expr string) (T, error) {
	for {
		v, err := chromedp.Run(ctx, chromedp.Evaluate[T](expr))
		if err == nil || ctx.Err() != nil {
			return v, err
		}
		if !transient(err) {
			return v, err
		}
		select {
		case <-ctx.Done():
			return v, ctx.Err()
		case <-time.After(pollEvery):
		}
	}
}

func transient(err error) bool {
	msg := err.Error()
	for _, s := range []string{"context was destroyed", "Cannot find context", "Execution context", "Inspected target navigated", "uniqueContextId"} {
		if strings.Contains(msg, s) {
			return true
		}
	}
	return false
}

const fillScript = `(function (spec, value, typed, picked) {` + findJS + `
	const el = findOne(spec, picked);
	if (!el) return {state: "missing"};
	const tag = el.tagName;
	const type = (el.getAttribute("type") || "").toLowerCase();
	const fire = (name) => el.dispatchEvent(new Event(name, {bubbles: true}));
	const set = (v) => {
		let proto = Object.getPrototypeOf(el), desc;
		while (proto && !(desc = Object.getOwnPropertyDescriptor(proto, "value"))) proto = Object.getPrototypeOf(proto);
		if (desc && desc.set) desc.set.call(el, v); else el.value = v;
	};
	if (tag === "INPUT" && ["checkbox", "radio", "file", "submit", "button", "image", "reset", "hidden"].includes(type)) {
		return {state: "unsupported", kind: "input type " + type};
	}
	if (!typed) {
		return {state: "done", filled: (el.isContentEditable ? el.textContent : el.value) === value};
	}
	el.focus();
	if (tag === "SELECT" || (tag === "INPUT" && ["date", "time", "datetime-local", "month", "week", "color", "range"].includes(type))) {
		set(value);
		fire("input");
		fire("change");
		return {state: "done", filled: el.value === value};
	}
	if (el.isContentEditable) {
		const range = document.createRange();
		range.selectNodeContents(el);
		const s = window.getSelection();
		s.removeAllRanges();
		s.addRange(range);
		document.execCommand("delete");
		return {state: "type"};
	}
	if (tag === "INPUT" || tag === "TEXTAREA") {
		if (el.value !== "") {
			set("");
			fire("input");
		}
		return {state: "type"};
	}
	return {state: "unsupported", kind: tag.toLowerCase() + " element"};
})`

const fillCheckScript = `(function (spec, value, picked) {` + findJS + `
	const el = findOne(spec, picked);
	if (!el) return {state: "missing"};
	el.dispatchEvent(new Event("change", {bubbles: true}));
	return {state: "done", filled: (el.isContentEditable ? el.textContent : el.value) === value};
})`

type fillState struct {
	State  string `json:"state"`
	Kind   string `json:"kind"`
	Filled bool   `json:"filled"`
}

func jsCall(fn string, args ...any) (string, error) {
	parts := make([]string, 0, len(args))
	for _, a := range args {
		b, err := json.Marshal(a)
		if err != nil {
			return "", err
		}
		parts = append(parts, string(b))
	}
	return fn + "(" + strings.Join(parts, ", ") + ")", nil
}

func (d *Driver) fill(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	t, err := d.lookup(p.Handle)
	if err != nil {
		return protocol.CallResult{}, err
	}
	var a fillArgs
	if err := protocol.Decode(p.Args, &a); err != nil {
		return protocol.CallResult{}, invalid(OpFill, err)
	}
	sel, serr := parseSelector(a.Selector)
	switch {
	case serr != nil:
		return protocol.CallResult{}, invalid(OpFill, fmt.Errorf("selector %v", serr))
	case typedControl(a.Value):
		return protocol.CallResult{}, invalid(OpFill, errors.New("value contains a control character other than a tab or a line break"))
	case len(a.Value) > maxValue:
		return protocol.CallResult{}, invalid(OpFill, fmt.Errorf("value is %d bytes; fill types at most %d", len(a.Value), maxValue))
	}
	start := time.Now()
	cctx, cancel := within(ctx, t.ctx)
	defer cancel()
	what := fmt.Sprintf("fill %s on %s", a.Selector, p.Handle)
	wctx, wcancel := waitWithin(cctx)
	defer wcancel()
	if err := chromedp.Do(wctx, waitVisible(sel)); err != nil {
		return protocol.CallResult{}, t.waitFailed(wctx, cctx, what, "the element isn't visible", err)
	}
	sels, spec := []selector{sel}, sel.spec()
	st, err := scriptOnce[fillState](cctx, fillScript, []any{spec, a.Value, true}, sels, []map[string]any{spec})
	if err != nil {
		return protocol.CallResult{}, failed(cctx, what, err)
	}
	switch st.State {
	case "missing":
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseQueryError, "%s: no element matches the selector any more%s", what, t.state(cctx).note())
	case "unsupported":
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "%s: fill types into text fields, text areas, selects and editable elements, not a %s; use %s.%s for it", what, st.Kind, Name, OpClick)
	case "type":
		if a.Value != "" {
			if _, err := chromedp.Call(cctx, input.InsertText, input.InsertTextParams{Text: a.Value}); err != nil {
				return protocol.CallResult{}, failed(cctx, what, err)
			}
		}
		if st, err = scriptOnce[fillState](cctx, fillCheckScript, []any{spec, a.Value}, sels, []map[string]any{spec}); err != nil {
			return protocol.CallResult{}, failed(cctx, what, err)
		}
		if st.State == "missing" {
			return protocol.CallResult{}, protocol.Errorf(protocol.CauseQueryError, "%s: the element went away while typing%s", what, t.state(cctx).note())
		}
	}
	return protocol.CallResult{
		Fact: map[string]any{"filled": st.Filled},
		Evidence: protocol.Evidence{
			Summary:         fmt.Sprintf("%s: typed %d characters, filled %t", what, len([]rune(a.Value)), st.Filled),
			RequestExcerpt:  fmt.Sprintf("fill %s with %d characters", a.Selector, len([]rune(a.Value))),
			ResponseExcerpt: excerpt(t.state(cctx).lines()),
			DurationMS:      time.Since(start).Milliseconds(),
		},
	}, nil
}

func (t *tab) waitFailed(wctx, ctx context.Context, what, why string, err error) error {
	if wctx.Err() != nil && ctx.Err() == nil {
		return protocol.Errorf(protocol.CauseTimeout, "%s: %s before the deadline%s", what, why, t.state(ctx).note())
	}
	if ctx.Err() != nil {
		return protocol.Errorf(protocol.CauseTimeout, "%s: %s before the deadline", what, why)
	}
	return failed(ctx, what, err)
}

func (d *Driver) click(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	t, err := d.lookup(p.Handle)
	if err != nil {
		return protocol.CallResult{}, err
	}
	var a clickArgs
	if err := protocol.Decode(p.Args, &a); err != nil {
		return protocol.CallResult{}, invalid(OpClick, err)
	}
	sel, err := parseSelector(a.Selector)
	if err != nil {
		return protocol.CallResult{}, invalid(OpClick, fmt.Errorf("selector %v", err))
	}
	waitPath := ""
	var waitSel selector
	switch {
	case strings.HasPrefix(a.WaitFor, "/"):
		if err := checkPath(a.WaitFor, true); err != nil {
			return protocol.CallResult{}, invalid(OpClick, fmt.Errorf("wait_for: %v", err))
		}
		waitPath = d.basePath() + a.WaitFor
	case a.WaitFor != "":
		if waitSel, err = parseSelector(a.WaitFor); err != nil {
			return protocol.CallResult{}, invalid(OpClick, fmt.Errorf("wait_for %v", err))
		}
	}
	start := time.Now()
	cctx, cancel := within(ctx, t.ctx)
	defer cancel()
	wctx, wcancel := waitWithin(cctx)
	defer wcancel()
	what := fmt.Sprintf("click %s on %s", a.Selector, p.Handle)
	again := false
	if waitPath != "" {
		now, err := chromedp.Run(wctx, chromedp.Evaluate[string](`location.pathname`))
		again = err == nil && now == waitPath
	}
	navs, loads := t.counters()
	commits := t.committed()
	if err := chromedp.Do(wctx, clickOn(sel)); err != nil {
		return protocol.CallResult{}, t.waitFailed(wctx, cctx, what, "the element isn't visible", err)
	}
	var unmet string
	switch {
	case waitPath != "":
		if err := t.waitPath(wctx, waitPath, commits, again); err != nil {
			if wctx.Err() == nil || cctx.Err() != nil {
				return protocol.CallResult{}, t.waitFailed(wctx, cctx, what, fmt.Sprintf("the page didn't reach wait_for %s", a.WaitFor), err)
			}
			unmet = fmt.Sprintf("the page didn't reach wait_for %s", a.WaitFor)
			if again {
				unmet = fmt.Sprintf("the page was on wait_for %s already and didn't navigate back to it", a.WaitFor)
			}
		}
	case a.WaitFor != "":
		if err := chromedp.Do(wctx, waitVisible(waitSel)); err != nil {
			if wctx.Err() == nil || cctx.Err() != nil {
				return protocol.CallResult{}, t.waitFailed(wctx, cctx, what, fmt.Sprintf("wait_for %s didn't appear", a.WaitFor), err)
			}
			unmet = fmt.Sprintf("wait_for %s didn't appear", a.WaitFor)
		}
	default:
		if err := t.settle(wctx, navs, loads); err != nil {
			return protocol.CallResult{}, t.waitFailed(wctx, cctx, what, "the page it started loading didn't finish", err)
		}
	}
	where, title, err := t.location(cctx)
	if err != nil {
		return protocol.CallResult{}, failed(cctx, what, err)
	}
	after, _ := t.counters()
	fact := map[string]any{"url": where, "title": title, "navigated": after > navs}
	summary := fmt.Sprintf("%s -> %s", what, shownPath(where))
	if status, ok := t.lastStatus(navs); ok {
		fact["status"] = status
		summary += fmt.Sprintf(" (%d)", status)
	}
	if a.WaitFor != "" {
		fact["wait_for_met"] = unmet == ""
		if unmet != "" {
			summary += fmt.Sprintf("; %s in %s", unmet, time.Since(start).Round(100*time.Millisecond))
		}
	}
	return protocol.CallResult{
		Fact: fact,
		Evidence: protocol.Evidence{
			Summary:         summary,
			RequestExcerpt:  fmt.Sprintf("click %s\nwait_for: %s", a.Selector, a.WaitFor),
			ResponseExcerpt: excerpt(t.state(cctx).lines()),
			DurationMS:      time.Since(start).Milliseconds(),
		},
	}, nil
}

func (t *tab) waitPath(ctx context.Context, want string, commits int, again bool) error {
	for {
		if !again || t.committed() > commits {
			p, err := chromedp.Run(ctx, chromedp.Evaluate[string](`location.pathname`))
			if err == nil && p == want {
				ready, rerr := chromedp.Run(ctx, chromedp.Evaluate[string](`document.readyState`))
				if rerr == nil && ready == "complete" {
					return nil
				}
			}
			if err != nil && !transient(err) && ctx.Err() == nil {
				return err
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pollEvery):
		}
	}
}

func (t *tab) settle(ctx context.Context, navs, loads int) error {
	grace := time.After(settleWait)
	for {
		n, l := t.counters()
		if n > navs && l > loads {
			ready, err := chromedp.Run(ctx, chromedp.Evaluate[string](`document.readyState`))
			if err == nil && ready == "complete" {
				return nil
			}
		}
		select {
		case <-grace:
			if n == navs {
				return nil
			}
			grace = nil
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pollEvery):
		}
	}
}

const pageScript = `(function (sels, textLimit, attrLimit, picked) {` + findJS + `
	const out = {url: location.href, title: document.title, selectors: {}};
	for (const name of Object.keys(sels)) {
		let found;
		try {
			found = findAll(sels[name], picked);
		} catch (e) {
			out.selectors[name] = {invalid: String(e && e.message || e)};
			continue;
		}
		const all = found.all;
		const r = {count: found.count >= 0 ? found.count : all.length, text: "", visible: false, attributes: {}};
		if (all.length > 0) {
			const el = all[0];
			const text = (typeof el.innerText === "string" ? el.innerText : el.textContent) || "";
			r.text = text.length > textLimit ? text.slice(0, textLimit + 1) : text;
			if (typeof el.checkVisibility === "function") {
				r.visible = el.checkVisibility({opacityProperty: true, visibilityProperty: true});
			} else {
				const st = getComputedStyle(el);
				r.visible = !!(el.offsetWidth || el.offsetHeight || el.getClientRects().length) && st.visibility !== "hidden";
			}
			for (const a of el.attributes) {
				r.attributes[a.name] = a.value.length > attrLimit ? a.value.slice(0, attrLimit + 1) : a.value;
			}
		}
		out.selectors[name] = r;
	}
	return out;
})`

type element struct {
	Invalid    string            `json:"invalid"`
	Count      int               `json:"count"`
	Text       string            `json:"text"`
	Visible    bool              `json:"visible"`
	Attributes map[string]string `json:"attributes"`
}

type pageRead struct {
	URL       string             `json:"url"`
	Title     string             `json:"title"`
	Selectors map[string]element `json:"selectors"`
}

func (d *Driver) page(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	t, err := d.lookup(p.Handle)
	if err != nil {
		return protocol.CallResult{}, err
	}
	var a pageArgs
	if p.Args != nil {
		if err := protocol.Decode(p.Args, &a); err != nil {
			return protocol.CallResult{}, invalid(OpPage, err)
		}
	}
	if len(a.Selectors) > maxSelectors {
		return protocol.CallResult{}, invalid(OpPage, fmt.Errorf("selectors names %d elements; a read takes at most %d", len(a.Selectors), maxSelectors))
	}
	var parsed []selector
	var specList []map[string]any
	specs := map[string]any{}
	for _, name := range sortedKeys(a.Selectors) {
		if !nameRE.MatchString(name) || strings.TrimSpace(a.Selectors[name]) == "" {
			return protocol.CallResult{}, invalid(OpPage, fmt.Errorf("selector %q needs a name matching ^[a-z][a-z0-9_]{0,62}$ and a selector", name))
		}
		s, err := parseSelector(a.Selectors[name])
		if err != nil {
			return protocol.CallResult{}, invalid(OpPage, fmt.Errorf("selector %s %v", name, err))
		}
		spec := s.spec()
		parsed, specList, specs[name] = append(parsed, s), append(specList, spec), spec
	}
	sels := a.Selectors
	if sels == nil {
		sels = map[string]string{}
	}
	start := time.Now()
	cctx, cancel := within(ctx, t.ctx)
	defer cancel()
	read, err := runScript[pageRead](cctx, pageScript, []any{specs, textBytes, attrBytes}, parsed, specList)
	if err != nil {
		return protocol.CallResult{}, failed(cctx, "page on "+p.Handle, err)
	}
	console, failedReqs, overflow, reasons := t.snapshot()
	selectors := map[string]any{}
	var sb strings.Builder
	for _, name := range sortedKeys(sels) {
		el, ok := read.Selectors[name]
		if !ok {
			return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "page on %s: the page gave no answer for selector %s", p.Handle, name)
		}
		if el.Invalid != "" {
			return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "page on %s: selector %s (%q) isn't valid CSS: %s", p.Handle, name, sels[name], el.Invalid)
		}
		text := t.scrub(el.Text)
		truncated := len(el.Text) > textBytes
		if truncated {
			text = cut(text, textBytes)
			overflow = true
			reasons = append(reasons, fmt.Sprintf("selector %s: text cut at %d bytes", name, textBytes))
		}
		attrs := map[string]string{}
		for _, k := range sortedKeys(el.Attributes) {
			v := el.Attributes[k]
			if len(v) > attrBytes {
				v = cut(v, attrBytes)
				overflow = true
				reasons = append(reasons, fmt.Sprintf("selector %s: attribute %s cut at %d bytes", name, k, attrBytes))
			}
			attrs[k] = t.scrub(v)
		}
		selectors[name] = map[string]any{"count": el.Count, "text": text, "text_truncated": truncated, "visible": el.Visible, "attributes": attrs}
		fmt.Fprintf(&sb, "%s (%s): count %d, visible %t, text %q\n", name, sels[name], el.Count, el.Visible, cut(text, 200))
	}
	fact := map[string]any{
		"url":             t.scrub(read.URL),
		"title":           t.scrub(read.Title),
		"selectors":       selectors,
		"console_errors":  console,
		"failed_requests": failedReqs,
		"overflow":        overflow,
	}
	if overflow {
		fact["overflow_reason"] = strings.Join(reasons, "; ")
	}
	state := ""
	if overflow {
		state = ", overflowed"
	}
	return protocol.CallResult{
		Fact: fact,
		Evidence: protocol.Evidence{
			Summary:         fmt.Sprintf("page on %s: %s, %d selectors, %d console errors, %d failed requests%s", p.Handle, shownPath(t.scrub(read.URL)), len(sels), len(console), len(failedReqs), state),
			ResponseExcerpt: excerpt(t.state(cctx).lines() + "\n" + sb.String()),
			DurationMS:      time.Since(start).Milliseconds(),
		},
	}, nil
}

const stateScript = `(function (limit) {
	const b = document.body;
	let text = b ? ((typeof b.innerText === "string" ? b.innerText : b.textContent) || "") : "";
	text = text.replace(/\s+/g, " ").trim();
	return {url: location.href, title: document.title, text: text.length > limit ? text.slice(0, limit + 1) : text};
})`

type pageState struct {
	URL     string `json:"url"`
	Title   string `json:"title"`
	Text    string `json:"text"`
	read    bool
	console []any
	failed  []any
}

func (t *tab) state(ctx context.Context) pageState {
	var st pageState
	if expr, err := jsCall(stateScript, stateBytes); err == nil {
		if got, err := chromedp.Run(ctx, chromedp.Evaluate[pageState](expr)); err == nil {
			st = got
			st.URL, st.Title, st.Text, st.read = t.scrub(st.URL), t.scrub(st.Title), t.scrub(st.Text), true
		}
	}
	st.console, st.failed, _, _ = t.snapshot()
	return st
}

func (s pageState) shownText(limit int) string {
	if len(s.Text) > limit {
		return strconv.Quote(cut(s.Text, limit)) + " (cut)"
	}
	return strconv.Quote(s.Text)
}

func lastEntry(entries []any) string {
	if len(entries) == 0 {
		return ""
	}
	e, _ := entries[len(entries)-1].(map[string]any)
	if text, ok := e["text"].(string); ok {
		return fmt.Sprintf("%q (%v)", cut(text, noteBytes), e["source"])
	}
	out := fmt.Sprintf("%v %s", e["method"], cut(fmt.Sprint(e["url"]), noteBytes))
	if status, _ := e["status"].(int64); status > 0 {
		return out + fmt.Sprintf(" answered %d", status)
	}
	return out + ": " + cut(fmt.Sprint(e["error"]), noteBytes)
}

func (s pageState) lines() string {
	var sb strings.Builder
	if s.read {
		fmt.Fprintf(&sb, "url: %s\ntitle: %s\ntext: %s\n", s.URL, s.Title, s.shownText(stateBytes))
	}
	fmt.Fprintf(&sb, "console errors: %d", len(s.console))
	if last := lastEntry(s.console); last != "" {
		fmt.Fprintf(&sb, ", the last: %s", last)
	}
	fmt.Fprintf(&sb, "\nfailed requests: %d", len(s.failed))
	if last := lastEntry(s.failed); last != "" {
		fmt.Fprintf(&sb, ", the last: %s", last)
	}
	return sb.String()
}

func (s pageState) note() string {
	var parts []string
	if s.read {
		parts = append(parts, fmt.Sprintf("the page is %s, title %q, showing %s", shownPath(s.URL), cut(s.Title, noteBytes), s.shownText(noteBytes)))
	}
	if last := lastEntry(s.console); last != "" {
		parts = append(parts, fmt.Sprintf("%d console errors, the last: %s", len(s.console), last))
	}
	if last := lastEntry(s.failed); last != "" {
		parts = append(parts, fmt.Sprintf("%d failed requests, the last: %s", len(s.failed), last))
	}
	if len(parts) == 0 {
		return ""
	}
	return "; " + strings.Join(parts, "; ")
}

func waitWithin(ctx context.Context) (context.Context, context.CancelFunc) {
	dl, ok := ctx.Deadline()
	if !ok {
		return context.WithCancel(ctx)
	}
	return context.WithDeadline(ctx, dl.Add(-min(waitReserve, time.Until(dl)/5)))
}
