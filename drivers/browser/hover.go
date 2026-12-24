package browser

import (
	"context"
	"fmt"
	"time"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp"

	"github.com/bezmoradi/proctor/protocol"
)

const hoverTries = 3

type hoverArgs struct {
	Selector string `json:"selector"`
}

type hoverState struct {
	State   string   `json:"state"`
	Count   int      `json:"count"`
	Sample  []string `json:"sample"`
	X       float64  `json:"x"`
	Y       float64  `json:"y"`
	Hovered bool     `json:"hovered"`
}

const hoverScript = `(function (spec, move, picked) {` + findJS + `
	const r = resolve(spec, picked);
	if (r.ambiguous) return {state: "ambiguous", count: r.count, sample: r.sample};
	const el = r.el;
	if (!el) return {state: "missing"};
	if (move) el.scrollIntoView({block: "center", inline: "center", behavior: "instant"});
	const b = el.getBoundingClientRect();
	return {state: "done", x: b.left + b.width / 2, y: b.top + b.height / 2, hovered: el.matches(":hover")};
})`

func (d *Driver) hover(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	t, err := d.lookup(p.Handle)
	if err != nil {
		return protocol.CallResult{}, err
	}
	var a hoverArgs
	if err := protocol.Decode(p.Args, &a); err != nil {
		return protocol.CallResult{}, invalid(OpHover, err)
	}
	sel, err := parseSelector(a.Selector)
	if err != nil {
		return protocol.CallResult{}, invalid(OpHover, fmt.Errorf("selector %v", err))
	}
	start := time.Now()
	cctx, cancel := within(ctx, t.ctx)
	defer cancel()
	wctx, wcancel := waitWithin(cctx)
	defer wcancel()
	what := fmt.Sprintf("hover %s on %s", a.Selector, p.Handle)
	if err := t.awaitStill(wctx, cctx, what, sel); err != nil {
		return protocol.CallResult{}, err
	}
	look := func(move bool) (hoverState, error) {
		spec := sel.spec()
		st, err := scriptOnce[hoverState](cctx, hoverScript, []any{spec, move}, []selector{sel}, []map[string]any{spec})
		switch {
		case err != nil:
			return st, failed(cctx, what, err)
		case st.State == "ambiguous":
			return st, t.ambiguous(what, sel, st.Count, st.Sample)
		case st.State == "missing":
			return st, protocol.Errorf(protocol.CauseQueryError, "%s: no element matches the selector any more%s", what, t.state(cctx).note())
		}
		return st, nil
	}
	var st hoverState
	for range hoverTries {
		if st, err = look(true); err != nil {
			return protocol.CallResult{}, err
		}
		if _, err := chromedp.Call(cctx, input.DispatchMouseEvent, input.DispatchMouseEventParams{Type: input.DispatchMouseEventTypeMouseMoved, X: st.X, Y: st.Y}); err != nil {
			return protocol.CallResult{}, failed(cctx, what, err)
		}
		if st, err = look(false); err != nil {
			return protocol.CallResult{}, err
		}
		if st.Hovered {
			break
		}
		select {
		case <-cctx.Done():
			return protocol.CallResult{}, failed(cctx, what, cctx.Err())
		case <-time.After(pollEvery):
		}
	}
	summary := what + ": the pointer is over it"
	if !st.Hovered {
		summary = what + ": the pointer moved to its center, but the browser doesn't count it as over the element, as when another element covers it"
	}
	return protocol.CallResult{
		Fact: map[string]any{"hovered": st.Hovered},
		Evidence: protocol.Evidence{
			Summary:         summary,
			RequestExcerpt:  "hover " + a.Selector,
			ResponseExcerpt: excerpt(t.state(cctx).lines()),
			DurationMS:      time.Since(start).Milliseconds(),
		},
	}, nil
}
