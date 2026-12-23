package runner

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"math/big"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol/duration"
	"proctor/internal/expr"
	"proctor/internal/model"
)

const (
	ReasonFixtureFailed        = "fixture_failed"
	ReasonFixtureRefreshFailed = "fixture_refresh_failed"
)

const RefreshProgress = "fixtures refresh"

type FixtureRun struct {
	Instance     int                 `json:"instance,omitempty"`
	Result       Result              `json:"result"`
	Reason       string              `json:"reason,omitempty"`
	Message      string              `json:"message,omitempty"`
	BeforeExpiry string              `json:"before_expiry,omitempty"`
	DurationMS   float64             `json:"duration_ms"`
	Steps        []StepResult        `json:"steps"`
	Credentials  []FixtureCredential `json:"credentials,omitempty"`
	Refreshes    []FixtureRefresh    `json:"refreshes,omitempty"`
}

type FixtureCredential struct {
	Identity  string `json:"identity"`
	Save      string `json:"save"`
	Step      string `json:"step"`
	ExpiresAt string `json:"expires_at,omitempty"`
}

type FixtureRefresh struct {
	Before     string       `json:"before"`
	Identities []string     `json:"identities"`
	Result     Result       `json:"result"`
	Reason     string       `json:"reason,omitempty"`
	Message    string       `json:"message,omitempty"`
	DurationMS float64      `json:"duration_ms"`
	Steps      []StepResult `json:"steps"`
}

type fixtureState struct {
	scope   string
	vars    expr.Vars
	uuids   expr.Vars
	expires map[string]time.Time
	margin  time.Duration
	run     *FixtureRun
	notice  string
}

func (r *Runner) fixtureVars(vars expr.Vars) {
	if r.fix == nil {
		return
	}
	maps.Copy(vars, r.fix.vars)
}

func (r *Runner) fixtureScope(runID string) string {
	return runID + "i" + model.InstanceNumber(r.opt.Instance.Index) + "-" + model.FixturesPhase
}

func (r *Runner) instanceNote() string {
	if r.opt.Instances < 2 {
		return ""
	}
	return fmt.Sprintf(" on instance %d", r.opt.Instance.Index)
}

func (r *Runner) runFixtures(ctx context.Context, runID string, total int, stopAll string) string {
	steps := r.cfg.Fixtures.List()
	if len(steps) == 0 {
		return stopAll
	}
	fs := &fixtureState{scope: r.fixtureScope(runID), vars: expr.Vars{}, uuids: expr.Vars{}, expires: map[string]time.Time{}, run: &FixtureRun{Result: Pass, Steps: []StepResult{}}}
	if r.cfg.Fixtures.Refreshes() {
		fs.margin, _ = r.cfg.Fixtures.Refresh.Margin()
		fs.run.BeforeExpiry = duration.Format(fs.margin)
	}
	addUUIDs(fs.uuids, uuidNames(steps, nil))
	r.fix = fs
	notRun := func(reason, msg string) string {
		fs.run.Result, fs.run.Reason, fs.run.Message = NotRun, reason, msg
		for _, st := range steps {
			fs.run.Steps = append(fs.run.Steps, StepResult{ID: st.ID, Phase: model.FixturesPhase, Result: NotRun, Reason: reason})
		}
		return reason
	}
	switch {
	case stopAll != "":
		return notRun(stopAll, "")
	case ctx.Err() != nil:
		return notRun(ReasonAborted, "")
	}
	for _, st := range steps {
		if name, _, ok := model.SplitDo(st.Do); ok && r.opt.Withheld[name] != "" {
			reason := r.opt.Withheld[name]
			fs.notice = fmt.Sprintf("fixture step %s uses driver %s, which this run doesn't start (%s), so no fixture and no scenario ran%s", st.ID, name, reason, r.instanceNote())
			return notRun(reason, fs.notice)
		}
	}
	r.progress(Progress{Index: 0, Total: total, ID: model.FixturesPhase})
	r.at, r.atStep = model.FixturesPhase, ""
	began := time.Now()
	vars := r.fixtureBase(fs)
	hs := newHandleSet()
	stop := ""
	for i, st := range steps {
		if stop != "" {
			fs.run.Steps = append(fs.run.Steps, StepResult{ID: st.ID, Phase: model.FixturesPhase, Result: NotRun, Reason: stop})
			continue
		}
		if ctx.Err() != nil {
			stop = ReasonAborted
			fs.run.Result, fs.run.Reason = Error, ReasonAborted
			fs.run.Steps = append(fs.run.Steps, StepResult{ID: st.ID, Phase: model.FixturesPhase, Result: NotRun, Reason: stop})
			continue
		}
		sr := interrupted(r.step(ctx, model.FixtureRef(i), st, StepResult{ID: st.ID, Phase: model.FixturesPhase}, vars, hs))
		if sr.Result == Pass {
			r.keepFixtureSaves(st, vars)
		} else {
			stop = ReasonFixtureFailed
			if sr.Reason == ReasonAborted {
				stop = ReasonAborted
			}
			sr.Result, sr.Reason = Error, stop
			fs.run.Result, fs.run.Reason = Error, stop
			if stop == ReasonFixtureFailed {
				fs.notice = fmt.Sprintf("fixture step %s didn't pass%s, so no scenario ran; its result is under fixtures", st.ID, r.instanceNote())
				fs.run.Message = fmt.Sprintf("fixture step %s didn't pass, so the later fixture steps and every scenario%s are NOT_RUN %s", st.ID, r.instanceNote(), ReasonFixtureFailed)
			}
		}
		fs.run.Steps = append(fs.run.Steps, sr)
	}
	r.closeHandles(ctx, hs)
	fs.run.DurationMS = millis(time.Since(began))
	fs.run.Credentials = r.fixtureCredentials()
	r.progress(Progress{Index: 0, Total: total, ID: model.FixturesPhase, Done: true, Result: fs.run.Result, Reason: fs.run.Reason, Elapsed: time.Since(began)})
	if r.logs != nil {
		r.flushLogs(ctx)
	}
	if fs.run.Result != Pass {
		return fs.run.Reason
	}
	return ""
}

func (r *Runner) keepFixtureSaves(st model.Step, vars expr.Vars) {
	fs := r.fix
	for _, name := range slices.Sorted(maps.Keys(st.Save)) {
		v, ok := vars[name]
		if !ok {
			continue
		}
		key := model.FixtureVar(name)
		fs.vars[key], vars[key] = v, v
		if ident := st.Save[name].CredentialFor; ident != "" {
			if exp, ok := jwtExpiry(v); ok {
				fs.expires[ident] = exp
			} else {
				delete(fs.expires, ident)
			}
		}
	}
}

func (r *Runner) fixtureCredentials() []FixtureCredential {
	sources := r.cfg.FixtureCredentials()
	var out []FixtureCredential
	for _, ident := range slices.Sorted(maps.Keys(sources)) {
		src := sources[ident]
		c := FixtureCredential{Identity: ident, Save: src.Save, Step: src.Step}
		if exp, ok := r.fix.expires[ident]; ok {
			c.ExpiresAt = exp.UTC().Format(time.RFC3339)
		}
		out = append(out, c)
	}
	return out
}

func (r *Runner) refreshFixtures(ctx context.Context, before string, done, total int, table *tableWindow) string {
	fs := r.fix
	if fs == nil || fs.margin == 0 || fs.run.Result != Pass {
		return ""
	}
	sources := r.cfg.FixtureCredentials()
	saves := r.cfg.FixtureSaves()
	due := map[int][]string{}
	now := time.Now()
	for _, ident := range slices.Sorted(maps.Keys(sources)) {
		exp, ok := fs.expires[ident]
		if !ok || exp.Sub(now) > fs.margin {
			continue
		}
		i := saves[sources[ident].Save].Step
		due[i] = append(due[i], ident)
	}
	if len(due) == 0 {
		return ""
	}
	order := make([]int, 0, len(due))
	for i := range due {
		order = append(order, i)
	}
	sort.Ints(order)
	if table != nil {
		r.pauseLogs(ctx, table.w)
	}
	r.revive(ctx, RefreshProgress+" before "+before)
	r.progress(Progress{Index: done, Total: total, ID: RefreshProgress})
	r.at, r.atStep = RefreshProgress, ""
	began := time.Now()
	rf := FixtureRefresh{Before: before, Result: Pass, Steps: []StepResult{}}
	vars := r.fixtureBase(fs)
	hs := newHandleSet()
	steps := r.cfg.Fixtures.Steps
	for _, i := range order {
		st := steps[i]
		rf.Identities = append(rf.Identities, due[i]...)
		if rf.Result != Pass {
			rf.Steps = append(rf.Steps, StepResult{ID: st.ID, Phase: model.FixturesPhase, Result: NotRun, Reason: rf.Reason})
			continue
		}
		var why []string
		for _, ident := range due[i] {
			why = append(why, fmt.Sprintf("identity %q expires at %s", ident, fs.expires[ident].UTC().Format(time.RFC3339)))
		}
		sr := interrupted(r.step(ctx, model.FixtureRef(i), st, StepResult{ID: st.ID, Phase: model.FixturesPhase}, vars, hs))
		if sr.Result == Pass {
			r.keepFixtureSaves(st, vars)
			for _, ident := range due[i] {
				if exp, ok := fs.expires[ident]; ok && !exp.After(time.Now()) {
					sr.Result, sr.Cause = Fail, CauseUnexpectedResponse
					sr.Message = fmt.Sprintf("the credential it saved for identity %q expired at %s, before it could be sent", ident, exp.UTC().Format(time.RFC3339))
				}
			}
		}
		if sr.Result != Pass {
			reason := ReasonFixtureRefreshFailed
			if sr.Reason == ReasonAborted {
				reason = ReasonAborted
			}
			sr.Result, sr.Reason = Error, reason
			rf.Result, rf.Reason = Error, reason
			if reason == ReasonFixtureRefreshFailed {
				rf.Message = fmt.Sprintf("fixture step %s, run again because %s (within before_expiry %s), didn't pass, so the remaining scenarios%s are NOT_RUN %s", st.ID, strings.Join(why, " and "), duration.Format(fs.margin), r.instanceNote(), ReasonFixtureRefreshFailed)
				fs.notice = fmt.Sprintf("the fixture refresh before %s didn't pass%s, so this scenario didn't run; the refresh is under fixtures.refreshes", before, r.instanceNote())
			}
		} else {
			sr.Notice = "run again because " + strings.Join(why, " and ") + ", within before_expiry " + duration.Format(fs.margin)
		}
		rf.Steps = append(rf.Steps, sr)
	}
	r.closeHandles(ctx, hs)
	rf.DurationMS = millis(time.Since(began))
	fs.run.Refreshes = append(fs.run.Refreshes, rf)
	fs.run.Credentials = r.fixtureCredentials()
	r.progress(Progress{Index: done, Total: total, ID: RefreshProgress, Done: true, Result: rf.Result, Reason: rf.Reason, Elapsed: time.Since(began)})
	switch {
	case table != nil:
		r.resumeLogs(ctx, table.w)
	case r.logs != nil:
		r.flushLogs(ctx)
	}
	if rf.Result != Pass {
		if rf.Reason == ReasonAborted {
			return ReasonAborted
		}
		return ReasonFixtureRefreshFailed
	}
	return ""
}

func (r *Runner) fixtureNotice(res *ScenarioResult) {
	if r.fix == nil || res.Result != NotRun {
		return
	}
	switch res.Reason {
	case ReasonFixtureFailed, ReasonFixtureRefreshFailed:
		res.Message = r.fix.notice
	case r.fix.run.Reason:
		if r.fix.notice != "" {
			res.Message = r.fix.notice
		}
	}
}

func (r *Runner) fixtureOutcome(out *Outcome) {
	if r.fix != nil {
		out.Fixtures = []FixtureRun{*r.fix.run}
	}
}

func jwtExpiry(v any) (time.Time, bool) {
	s, ok := v.(string)
	if !ok {
		return time.Time{}, false
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 || parts[1] == "" {
		return time.Time{}, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return time.Time{}, false
	}
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.UseNumber()
	var claims map[string]any
	if err := dec.Decode(&claims); err != nil {
		return time.Time{}, false
	}
	n, ok := claims["exp"].(json.Number)
	if !ok {
		return time.Time{}, false
	}
	exp, ok := new(big.Rat).SetString(n.String())
	if !ok || exp.Sign() <= 0 || exp.Cmp(big.NewRat(1<<40, 1)) > 0 {
		return time.Time{}, false
	}
	ms, _ := new(big.Rat).Mul(exp, big.NewRat(1000, 1)).Float64()
	return time.UnixMilli(int64(ms)), true
}

func (r *Runner) fixtureBase(fs *fixtureState) expr.Vars {
	vars := r.baseVars(fs.scope)
	maps.Copy(vars, fs.uuids)
	return vars
}
