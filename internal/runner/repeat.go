package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strconv"
	"time"

	"github.com/bezmoradi/proctor/protocol/duration"
	"proctor/internal/expr"
	"proctor/internal/model"
)

type Repetition struct {
	Index      int     `json:"index"`
	Result     Result  `json:"result"`
	Unjudged   bool    `json:"unjudged,omitempty"`
	Reason     string  `json:"reason,omitempty"`
	Cause      string  `json:"cause,omitempty"`
	Message    string  `json:"message,omitempty"`
	Summary    string  `json:"summary,omitempty"`
	DurationMS float64 `json:"duration_ms,omitempty"`
}

func (r *Runner) step(ctx context.Context, ref model.StepRef, st model.Step, sr StepResult, vars expr.Vars, hs *handleSet) StepResult {
	out := r.take(ctx, ref, st, sr, vars, hs)
	r.logStep(ctx, st, out)
	return out
}

func (r *Runner) take(ctx context.Context, ref model.StepRef, st model.Step, sr StepResult, vars expr.Vars, hs *handleSet) StepResult {
	name, _, _ := model.SplitDo(st.Do)
	if h := r.sess.hosts[name]; st.Wait != "" && h != nil && h.stopped == "" {
		d, err := duration.Parse(st.Wait)
		if err != nil || d <= 0 {
			sr.Result, sr.Cause, sr.Message = Error, CauseInvalidRequest, fmt.Sprintf("wait %q is not a positive duration", st.Wait)
			return sr
		}
		start := time.Now()
		ok := pause(ctx, d)
		sr.WaitedMS = millis(time.Since(start))
		if !ok {
			sr.Result, sr.Reason = Error, ReasonAborted
			sr.Message = fmt.Sprintf("the run was interrupted during the step's wait of %s, so nothing was sent", duration.Format(d))
			return sr
		}
	}
	waited := sr.WaitedMS
	var out StepResult
	if st.Repeat == nil {
		out = r.once(ctx, ref, st, sr, vars, hs, true)
	} else {
		out = r.repeat(ctx, ref, st, sr, vars, hs)
	}
	out.WaitedMS = waited
	return r.screenshot(ctx, ref, st, out, hs)
}

func pause(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (r *Runner) repeat(ctx context.Context, ref model.StepRef, st model.Step, base StepResult, vars expr.Vars, hs *handleSet) StepResult {
	rp := st.Repeat
	fail := func(format string, args ...any) StepResult {
		base.Result, base.Cause, base.Message = Error, CauseInvalidRequest, fmt.Sprintf(format, args...)
		return base
	}
	if rp.Times < 2 {
		return fail("repeat.times is %d; it must be 2 or more", rp.Times)
	}
	var every time.Duration
	if rp.Every != "" {
		d, err := duration.Parse(rp.Every)
		if err != nil || d <= 0 {
			return fail("repeat.every %q is not a positive duration", rp.Every)
		}
		every = d
	}
	lastOnly := rp.LastOnly()
	var recs []*stepRecord
	var reps []Repetition
	var res StepResult
	var local *scrubber
	var implied []Implied
	start := time.Now()
	for i := 1; i <= rp.Times; i++ {
		if i > 1 && !pause(ctx, time.Until(start.Add(time.Duration(i-1)*every))) {
			out := res
			out.Repetitions, out.DurationMS, out.local = reps, millis(time.Since(start)), local
			out.Result, out.Reason, out.Cause = Error, ReasonAborted, ""
			out.Message = fmt.Sprintf("the run was interrupted after %d of %d repetitions", i-1, rp.Times)
			out.rec = repeatRecord(base.rec, recs)
			return out
		}
		one := st
		one.Repeat, one.Wait = nil, ""
		unjudged := lastOnly && i < rp.Times
		if unjudged {
			one.Expect = nil
		}
		rv := make(expr.Vars, len(vars)+1)
		maps.Copy(rv, vars)
		rv[expr.RepeatIndex] = json.Number(strconv.Itoa(i))
		in := base
		if base.rec != nil {
			in.rec = &stepRecord{}
		}
		at := time.Now()
		res = r.once(ctx, ref, one, in, rv, hs, i == rp.Times)
		rep := Repetition{Index: i, Result: res.Result, Unjudged: unjudged, Reason: res.Reason, Cause: res.Cause, Message: res.Message, DurationMS: millis(time.Since(at))}
		if res.Action != nil {
			rep.Summary = res.Action.Summary
		}
		reps = append(reps, rep)
		if local == nil {
			local = &scrubber{}
		}
		local.absorb(res.local)
		implied = append(implied, res.Implied...)
		if res.rec != nil {
			recs = append(recs, res.rec)
		}
		if res.Result != Pass {
			break
		}
		if i == rp.Times {
			for _, name := range res.Saved {
				vars[name] = rv[name]
			}
		}
	}
	out := res
	out.Repetitions, out.DurationMS, out.local, out.Implied = reps, millis(time.Since(start)), local, implied
	out.rec = repeatRecord(base.rec, recs)
	if out.Result == Pass {
		return out
	}
	n := len(reps)
	which := fmt.Sprintf("repetition %d of %d", n, rp.Times)
	if lastOnly && n == rp.Times {
		which += " (the last, the only one check: last judges)"
	}
	if out.Message != "" {
		out.Message = which + ": " + out.Message
	} else {
		out.Message = which + " didn't meet the expectations"
	}
	if n < rp.Times && out.Result != NotRun {
		out.Message += fmt.Sprintf("; the %d after it weren't sent", rp.Times-n)
	}
	return out
}

func repeatRecord(base *stepRecord, recs []*stepRecord) *stepRecord {
	if base == nil {
		return nil
	}
	return &stepRecord{reps: recs, repeated: true}
}
