package integrity

import (
	"time"

	"github.com/bezmoradi/proctor/protocol/duration"
	"proctor/internal/model"
)

const (
	repeatRule = "EXE-17"
	waitRule   = "TIME-15"
)

func (r *Report) checkWait(p, where string, st *model.Step) {
	if st.Wait == "" {
		return
	}
	d, err := model.ParseDuration(st.Wait)
	switch {
	case err != nil:
		r.add(Invalid, waitRule, p, "%s: wait: %v", where, err)
	case d > r.limits.maxWindow:
		r.add(Invalid, waitRule, p, "%s: wait is %s, longer than time_limits.max_window (%s); raise max_window in proctor.yaml, where review sees it, or wait for what the step needs with eventually", where, duration.Format(d), duration.Format(r.limits.maxWindow))
	}
}

func (r *Report) checkRepeat(p, where string, at stepAt, st *model.Step) {
	rp := st.Repeat
	if rp == nil {
		return
	}
	if at.cleanup {
		r.add(Invalid, repeatRule, p, "%s: repeat can't be used in cleanup or teardown; a cleanup step frees what the scenario made once, and retry sends a busy act again; remove repeat", where)
	}
	if hasTime(st) {
		r.add(Invalid, repeatRule, p, "%s: a step can't have both repeat and eventually, consistently or never; repeat sends the step a set number of times and judges each answer, while those sample a read over a window; keep one of them", where)
	}
	if st.As != "" {
		r.add(Invalid, repeatRule, p, "%s: repeat can't be used with as, since every repetition would open another handle under one name; open the handle in an earlier step, and repeat a step that uses it with on", where)
	}
	switch {
	case rp.Times < 2:
		r.add(Invalid, repeatRule, p, "%s: repeat.times is %d; give 2 or more, since a step sent once needs no repeat", where, rp.Times)
	case rp.Times > maxSamples:
		r.add(Invalid, repeatRule, p, "%s: repeat.times is %d, more than %d, the most calls one step may make; give fewer times", where, rp.Times, maxSamples)
	}
	switch rp.Check {
	case "", model.RepeatCheckEach, model.RepeatCheckLast:
	default:
		r.add(Invalid, repeatRule, p, "%s: repeat.check is %q; give each (the default: every repetition must meet the expectations) or last (only the last one is judged)", where, rp.Check)
	}
	if rp.Every == "" {
		return
	}
	every, err := model.ParseDuration(rp.Every)
	switch {
	case err != nil:
		r.add(Invalid, waitRule, p, "%s: repeat.every: %v", where, err)
		return
	case every < minInterval:
		r.add(Invalid, waitRule, p, "%s: repeat.every is %s, shorter than %s, the shortest every; leave every out to send the repetitions back to back", where, duration.Format(every), duration.Format(minInterval))
	}
	if rp.Times < 2 || rp.Times > maxSamples {
		return
	}
	if span := time.Duration(rp.Times-1) * every; span > r.limits.maxWindow || span/time.Duration(rp.Times-1) != every {
		r.add(Invalid, waitRule, p, "%s: repeat of %d every %s spans %s from the first repetition to the last, longer than time_limits.max_window (%s); give fewer times or a shorter every", where, rp.Times, duration.Format(every), duration.Format(span), duration.Format(r.limits.maxWindow))
	}
}
