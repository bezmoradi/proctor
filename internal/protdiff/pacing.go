package protdiff

import (
	"fmt"
	"strings"

	"github.com/bezmoradi/proctor/protocol/duration"
	"proctor/internal/model"
)

func (d *stepDiff) compareWait(b, h string) {
	if b == h {
		return
	}
	bd, berr := duration.Parse(b)
	hd, herr := duration.Parse(h)
	switch {
	case b == "":
		d.weaken("step_wait_longer", 0, "wait %s added; the step now runs %s later, so what it checks has that long to settle, which can hide a race it used to catch", h, h)
	case h == "":
		d.change("wait", b, "(none)")
	case berr != nil || herr != nil:
		d.weaken("step_wait_longer", 0, "wait %s became %s, but one side doesn't parse; read the file diff", b, h)
	case hd > bd:
		d.weaken("step_wait_longer", 0, "wait %s became %s; the step now runs later, so what it checks has longer to settle", b, h)
	default:
		d.change("wait", b, h)
	}
}

func repeatText(rp *model.Repeat) string {
	if rp == nil {
		return "(none)"
	}
	return fmt.Sprintf("%d times %s, check %s", rp.Times, everyText(rp.Every), rp.CheckName())
}

func everyText(every string) string {
	if every == "" {
		return "back to back"
	}
	return "every " + every
}

func (d *stepDiff) compareRepeat(b, h *model.Repeat) {
	switch {
	case b == nil && h == nil:
		return
	case b == nil:
		d.change("repeat_added", "(none)", repeatText(h))
	case h == nil:
		d.weaken("repeat_times_lower", 0, "repeat (%s) was removed; the step is now sent once, so what only a later repetition shows, such as a lockout, may no longer be reached", repeatText(b))
	case h.Times < b.Times:
		d.weaken("repeat_times_lower", 0, "repeat.times %d became %d; the step is sent fewer times, so what only a later repetition shows, such as a lockout, may no longer be reached", b.Times, h.Times)
	case h.Times > b.Times:
		d.change("repeat.times", fmt.Sprint(b.Times), fmt.Sprint(h.Times))
	}
	if b != nil && h != nil && strings.TrimSpace(b.Every) != strings.TrimSpace(h.Every) {
		d.change("repeat_every_changed", everyText(b.Every), everyText(h.Every))
	}
	switch {
	case h.LastOnly() && !b.LastOnly():
		was := "every repetition"
		if b == nil {
			was = "the step's one call"
		}
		d.weaken("repeat_checks_last", 0, "the expectations now judge only the last of %d repetitions (check: last), not %s; the earlier answers are sent but no longer checked", h.Times, was)
	case b.LastOnly() && h != nil && !h.LastOnly():
		d.change("repeat.check", model.RepeatCheckLast, h.CheckName())
	}
}

func pacingText(st model.Step) string {
	var parts []string
	if st.Timeout != "" {
		parts = append(parts, "timeout "+st.Timeout)
	}
	if st.Wait != "" {
		parts = append(parts, "wait "+st.Wait)
	}
	if st.Repeat != nil {
		parts = append(parts, "repeat "+repeatText(st.Repeat))
	}
	return strings.Join(parts, ", ")
}
