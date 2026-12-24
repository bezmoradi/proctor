package browser

import (
	"context"
	"time"
)

const (
	stillFrames = 3
	stillWithin = 0.1

	placeStill  = "still"
	placeMoving = "moving"
)

const stillScript = `(async function (spec, frames, within, picked) {` + findJS + `
	const el = resolve(spec, picked).el;
	if (!el || !shown(el)) return {state: "gone"};
	const center = () => {
		const b = el.getBoundingClientRect();
		return {x: b.left + b.width / 2, y: b.top + b.height / 2};
	};
	const from = center();
	const moved = () => {
		const now = center();
		return Math.abs(now.x - from.x) > within || Math.abs(now.y - from.y) > within;
	};
	for (let i = 0; i < frames; i++) {
		await new Promise((next) => requestAnimationFrame(next));
		if (!el.isConnected) return {state: "gone"};
		if (moved()) return {state: "moving"};
	}
	if (from.x < 0 || from.y < 0 || from.x > innerWidth || from.y > innerHeight) {
		el.scrollIntoView({block: "center", inline: "center", behavior: "instant"});
		if (moved()) return {state: "moving"};
	}
	return {state: "still"};
})`

type placeState struct {
	State string `json:"state"`
}

func (t *tab) awaitStill(wctx, ctx context.Context, what string, s selector) error {
	if err := t.awaitOne(wctx, ctx, what, s); err != nil {
		return err
	}
	sels, spec := []selector{s}, s.spec()
	why := "the page drew no frames to show that the element stays in place"
	for {
		st, err := scriptOnce[placeState](wctx, stillScript, []any{spec, stillFrames, stillWithin}, sels, []map[string]any{spec})
		switch {
		case err != nil && (wctx.Err() != nil || !transient(err)):
			return t.waitFailed(wctx, ctx, what, why, err)
		case err == nil && st.State == placeStill:
			return nil
		case err == nil && st.State == placeMoving:
			why = "the element never stopped moving"
			continue
		}
		select {
		case <-wctx.Done():
		case <-time.After(pollEvery):
		}
		if err := t.awaitOne(wctx, ctx, what, s); err != nil {
			return err
		}
	}
}
