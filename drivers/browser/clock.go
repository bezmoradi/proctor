package browser

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/duration"
	"github.com/bezmoradi/proctor/protocol/refs"
)

const (
	clockInstall = "install"
	clockKey     = "__proctorClock"
	maxAdvance   = 366 * 24 * time.Hour
)

const clockScript = `(function (shift) {
	const key = "` + clockKey + `";
	if (Object.prototype.hasOwnProperty.call(window, key)) {
		window[key].shift(shift);
		return;
	}
	const RealDate = Date;
	const realNow = Date.now.bind(Date);
	const perf = window.performance;
	const realPerf = perf.now.bind(perf);
	const realSet = window.setTimeout.bind(window);
	const realClear = window.clearTimeout.bind(window);
	let dateShift = shift, ahead = 0, seq = 0;
	const timers = new Map();
	const now = () => realNow() + dateShift;
	const mono = () => realPerf() + ahead;
	const FakeDate = function Date(...args) {
		if (new.target === undefined) return new RealDate(now()).toString();
		return Reflect.construct(RealDate, args.length > 0 ? args : [now()], new.target);
	};
	Object.setPrototypeOf(FakeDate, RealDate);
	FakeDate.prototype = RealDate.prototype;
	Object.defineProperty(RealDate.prototype, "constructor", {value: FakeDate, writable: true, configurable: true});
	FakeDate.now = now;
	FakeDate.parse = RealDate.parse;
	FakeDate.UTC = RealDate.UTC;
	FakeDate.toString = () => RealDate.toString();
	const run = (t) => {
		if (typeof t.fn === "function") t.fn.apply(window, t.args);
		else (0, eval)(String(t.fn));
	};
	const arm = (t) => {
		t.real = realSet(() => fire(t.id, false), Math.max(0, t.at - mono()));
	};
	const fire = (id, jumped) => {
		const t = timers.get(id);
		if (!t) return false;
		if (t.every === undefined) timers.delete(id);
		else {
			t.at = mono() + t.every;
			arm(t);
		}
		if (!jumped) {
			run(t);
			return true;
		}
		try {
			run(t);
		} catch (e) {
			realSet(() => { throw e; }, 0);
		}
		return true;
	};
	const add = (fn, delay, args, repeat) => {
		const ms = Math.max(0, Number(delay) || 0);
		const t = {id: ++seq, fn, args, at: mono() + ms, every: repeat ? ms : undefined};
		timers.set(t.id, t);
		arm(t);
		return t.id;
	};
	const clear = (id) => {
		const t = timers.get(id);
		if (t) {
			realClear(t.real);
			timers.delete(id);
		}
	};
	const own = (name, value) => Object.defineProperty(window, name, {value, writable: true, configurable: true});
	own("Date", FakeDate);
	own("setTimeout", function setTimeout(fn, delay, ...args) { return add(fn, delay, args, false); });
	own("setInterval", function setInterval(fn, delay, ...args) { return add(fn, delay, args, true); });
	own("clearTimeout", function clearTimeout(id) { clear(id); });
	own("clearInterval", function clearInterval(id) { clear(id); });
	Object.defineProperty(perf, "now", {value: function now() { return mono(); }, writable: true, configurable: true});
	Object.defineProperty(window, key, {value: Object.freeze({
		shift: (s) => { dateShift = s; },
		advance: (ms) => {
			ahead += ms;
			dateShift += ms;
			const due = Array.from(timers.values()).filter((t) => t.at <= mono()).sort((a, b) => a.at - b.at || a.id - b.id);
			let fired = 0;
			for (const t of due) {
				if (!timers.has(t.id)) continue;
				realClear(t.real);
				if (fire(t.id, true)) fired++;
			}
			return fired;
		},
		set: (ms) => { dateShift = ms - realNow(); },
		state: () => ({now: now(), shift: dateShift}),
	}), enumerable: false, configurable: false, writable: false});
})`

const clockCallScript = `(function (op, ms) {
	const key = "` + clockKey + `";
	const own = window[key];
	if (!own) return {installed: false};
	let fired = 0;
	const walk = (w) => {
		let c;
		try {
			c = Object.prototype.hasOwnProperty.call(w, key) ? w[key] : null;
		} catch (e) {
			return;
		}
		if (c) {
			if (op === "advance") fired += c.advance(ms);
			else c.set(ms);
		}
		for (let i = 0; i < w.frames.length; i++) walk(w.frames[i]);
	};
	walk(window);
	const st = own.state();
	return {installed: true, fired, now: st.now, shift: st.shift};
})`

type clockArgs struct {
	Advance string `json:"advance"`
	Set     string `json:"set"`
}

type clockState struct {
	Installed bool    `json:"installed"`
	Fired     int     `json:"fired"`
	Now       float64 `json:"now"`
	Shift     float64 `json:"shift"`
}

func clockSource(shift float64) string {
	return clockScript + fmt.Sprintf("(%s);", formatMS(shift))
}

func formatMS(v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return "0"
	}
	return fmt.Sprintf("%.3f", v)
}

func (t *tab) installClock(ctx context.Context, shift float64) error {
	res, err := chromedp.Call(ctx, page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{Source: clockSource(shift)})
	if err != nil {
		return fmt.Errorf("installing the clock: %v", err)
	}
	t.mu.Lock()
	old := t.clockScript
	t.clockScript, t.clock, t.clockShift = res.Identifier, true, shift
	t.mu.Unlock()
	if old != "" {
		if _, err := chromedp.Call(ctx, page.RemoveScriptToEvaluateOnNewDocument, page.RemoveScriptToEvaluateOnNewDocumentParams{Identifier: old}); err != nil {
			return fmt.Errorf("updating the clock: %v", err)
		}
	}
	return nil
}

func (t *tab) clockOn() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.clock
}

func checkAdvance(s string) (time.Duration, error) {
	d, err := duration.Parse(s)
	switch {
	case err != nil:
		return 0, fmt.Errorf("advance %q isn't a duration with a unit (ms, s, m or h), such as 13m or 1h30m", s)
	case d <= 0:
		return 0, fmt.Errorf("advance %q must be above 0; the clock moves only forward, so use set to go back", s)
	case d > maxAdvance:
		return 0, fmt.Errorf("advance %q is more than %s; advance in several steps, or use set", s, maxAdvance)
	case d%time.Millisecond != 0:
		return 0, fmt.Errorf("advance %q isn't a whole number of milliseconds; round it to one", s)
	}
	return d, nil
}

func checkSet(s string) (time.Time, error) {
	at, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("set %q isn't an RFC 3339 time such as 2026-11-29T14:03:07Z", s)
	}
	if at.Year() < 1970 || at.Year() > 9999 {
		return time.Time{}, fmt.Errorf("set %q must be between 1970 and 9999", s)
	}
	return at, nil
}

func clockProblems(args map[string]any) []string {
	adv, hasAdv := args["advance"]
	set, hasSet := args["set"]
	switch {
	case hasAdv == hasSet:
		return []string{"give advance (a duration, such as 13m) or set (an RFC 3339 time), one of them"}
	case hasAdv:
		if s, ok := adv.(string); ok && !refs.Has(s) {
			if _, err := checkAdvance(s); err != nil {
				return []string{err.Error()}
			}
		}
	case hasSet:
		if s, ok := set.(string); ok && !refs.Has(s) {
			if _, err := checkSet(s); err != nil {
				return []string{err.Error()}
			}
		}
	}
	return nil
}

func (d *Driver) clock(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	t, err := d.lookup(p.Handle)
	if err != nil {
		return protocol.CallResult{}, err
	}
	var a clockArgs
	if err := protocol.Decode(p.Args, &a); err != nil {
		return protocol.CallResult{}, invalid(OpClock, err)
	}
	var op, shown string
	var ms float64
	switch {
	case (a.Advance == "") == (a.Set == ""):
		return protocol.CallResult{}, invalid(OpClock, errors.New("give advance or set, one of them"))
	case a.Advance != "":
		dur, err := checkAdvance(a.Advance)
		if err != nil {
			return protocol.CallResult{}, invalid(OpClock, err)
		}
		op, ms, shown = "advance", float64(dur.Milliseconds()), "advance "+a.Advance
	default:
		at, err := checkSet(a.Set)
		if err != nil {
			return protocol.CallResult{}, invalid(OpClock, err)
		}
		op, ms, shown = "set", float64(at.UnixMilli()), "set "+at.UTC().Format(time.RFC3339Nano)
	}
	what := fmt.Sprintf("clock %s on %s", shown, p.Handle)
	if !t.clockOn() {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "%s: the handle has no fake clock; open it with clock: install", what)
	}
	start := time.Now()
	cctx, cancel := within(ctx, t.ctx)
	defer cancel()
	expr, err := jsCall(clockCallScript, op, ms)
	if err != nil {
		return protocol.CallResult{}, invalid(OpClock, err)
	}
	st, err := retryEval[clockState](cctx, expr)
	if err != nil {
		return protocol.CallResult{}, failed(cctx, what, err)
	}
	if !st.Installed {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "%s: the page has no fake clock, so it didn't load through the handle's own navigation%s", what, t.state(cctx).note())
	}
	if err := t.installClock(cctx, st.Shift); err != nil {
		return protocol.CallResult{}, failed(cctx, what, err)
	}
	now := time.UnixMilli(int64(st.Now)).UTC().Format("2006-01-02T15:04:05.000Z07:00")
	summary := fmt.Sprintf("%s: the page's clock reads %s", what, now)
	if op == "advance" {
		summary += fmt.Sprintf(", %d timers fired", st.Fired)
	}
	return protocol.CallResult{
		Fact: map[string]any{"now": now, "fired": st.Fired},
		Evidence: protocol.Evidence{
			Summary:         summary,
			RequestExcerpt:  strings.Replace(shown, " ", ": ", 1),
			ResponseExcerpt: excerpt(fmt.Sprintf("now: %s\nfired: %d\n", now, st.Fired) + t.state(cctx).lines()),
			DurationMS:      time.Since(start).Milliseconds(),
		},
	}, nil
}
