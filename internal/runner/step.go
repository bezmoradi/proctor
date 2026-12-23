package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/duration"
	"github.com/bezmoradi/proctor/protocol/plural"
	"github.com/bezmoradi/proctor/protocol/schema"
	"proctor/internal/expr"
	"proctor/internal/model"
)

const (
	modeEventually   = "eventually"
	modeConsistently = "consistently"
	modeNever        = "never"
	modeRetry        = "retry"
)

const SamplingNotice = "passed on samples: a change between samples, or after the window, can't be seen (TIME-05)"

type timing struct {
	mode   string
	window time.Duration
	every  time.Duration
}

func timingOf(st model.Step) (timing, error) {
	var t timing
	n := 0
	parse := func(mode, field, window, every string) error {
		n++
		t.mode = mode
		d, err := duration.Parse(window)
		if err != nil || d <= 0 {
			return fmt.Errorf("%s.%s %q is not a positive duration", mode, field, window)
		}
		t.window = d
		t.every = defaultEvery
		if every != "" {
			e, err := duration.Parse(every)
			if err != nil || e <= 0 {
				return fmt.Errorf("%s.every %q is not a positive duration", mode, every)
			}
			t.every = e
		}
		return nil
	}
	var err error
	if st.Eventually != nil {
		err = errors.Join(err, parse(modeEventually, "within", st.Eventually.Within, st.Eventually.Every))
	}
	if st.Consistently != nil {
		err = errors.Join(err, parse(modeConsistently, "for", st.Consistently.For, st.Consistently.Every))
	}
	if st.Never != nil {
		err = errors.Join(err, parse(modeNever, "for", st.Never.For, st.Never.Every))
	}
	if st.Retry != nil {
		err = errors.Join(err, parse(modeRetry, "within", st.Retry.Within, st.Retry.Every))
	}
	if n > 1 {
		return t, errors.New("a step can have only one of eventually, consistently, never and retry")
	}
	return t, err
}

func (t timing) settled(pass bool) bool {
	switch t.mode {
	case modeEventually, modeNever:
		return pass
	case modeConsistently:
		return !pass
	}
	return true
}

func (t timing) lastDue() int {
	if t.mode == "" {
		return 0
	}
	k := int(t.window / t.every)
	if t.window%t.every != 0 {
		k++
	}
	return k
}

func (t timing) due(k int) time.Duration {
	if d := time.Duration(k) * t.every; d < t.window {
		return d
	}
	return t.window
}

type sampleResult struct {
	handle  string
	fact    any
	ev      protocol.Evidence
	asserts []Assertion
	pass    bool
	vacuous bool
	leaks   []leak
	local   *scrubber
}

const KindSecretScan = "secret_scan"

type leak struct {
	path, what string
}

const leaksShown = 20

func (r *Runner) once(ctx context.Context, ref model.StepRef, st model.Step, sr StepResult, vars expr.Vars, hs *handleSet, saves bool) (out StepResult) {
	var captured map[string][]string
	var lastFact any
	sampled, saving := false, false
	defer func() {
		for _, name := range sortedKeys(captured) {
			for _, t := range captured[name] {
				r.scrub.know(t, fmt.Sprintf("the secret captured as %q", name))
			}
		}
		if sampled && !saving {
			out.Assertions = append(out.Assertions, unsavedSecrets(r.heldSecrets(st, lastFact, vars))...)
		}
	}()
	errorf := func(cause, format string, args ...any) StepResult {
		sr.Result, sr.Cause = Error, cause
		sr.Message = fmt.Sprintf(format, args...)
		return sr
	}
	name, opName, _ := model.SplitDo(st.Do)
	r.atStep = st.ID
	sr.Driver = name
	sr.Action = &Action{Driver: name, Op: opName, Identity: st.Identity, Variant: st.Variant, As: st.As, On: st.On}
	h := r.sess.hosts[name]
	if h == nil {
		return errorf(CauseInvalidRequest, "driver %q isn't declared in proctor.yaml", name)
	}
	if h.stopped != "" {
		sr.Result, sr.Reason, sr.Message = NotRun, ReasonDriverStopped, stoppedMessage(h)
		return sr
	}
	sr.Origin = h.origin
	op, ok := h.ops[opName]
	if !ok {
		return errorf(CauseInvalidRequest, "driver %s has no operation %q", name, opName)
	}
	handle := ""
	if st.On != "" {
		ref, msg := hs.use(st.On, h)
		if ref == nil {
			return errorf(CauseInvalidRequest, "%s", msg)
		}
		handle = ref.id
	}
	if st.As != "" {
		hs.missing[st.As] = st.ID
	}
	signed, err := r.signed(st.With, vars)
	if err != nil {
		return errorf(CauseInvalidRequest, "with: %v", err)
	}
	args, err := argsFor(argsSent(op.ArgsSchema, st.With), signed, op.Escape)
	if err != nil {
		return errorf(CauseInvalidRequest, "with: %v", err)
	}
	args = textWhereText(op.ArgsSchema, st.With, args)
	r.scrubHeaders(args)
	r.keepWith(&sr, args)
	files, err := r.files(op, st.With)
	if err != nil {
		return errorf(CauseInvalidRequest, "%v", err)
	}
	var cred *protocol.Credential
	if st.Identity != "" && op.Credential != protocol.CredentialNone {
		if r.cfg.Identities[st.Identity].Minted {
			c, from, msg := r.mintedCredential(ref, st, vars)
			switch {
			case msg != "":
				sr.Result, sr.Reason, sr.Message = NotRun, ReasonMissingSavedValue, msg
				return sr
			case from == "":
				return errorf(CauseInvalidRequest, "identity %q is minted, but no step of this scenario and no fixture saves its credential", st.Identity)
			}
			cred = &c
			sr.Action.CredentialFrom = from
		} else if c, ok := r.creds[credKey(st.Identity, st.Variant)]; ok {
			cred = &c
		} else if st.Variant != "" || r.cfg.Identities[st.Identity].Type != "none" {
			return errorf(CauseInvalidRequest, "identity %q has no loaded credential", st.Identity)
		}
	}
	checks, err := r.prepare(st.Expect, vars)
	if err != nil {
		return errorf(CauseInvalidRequest, "%v", err)
	}
	var alts [][]check
	for i := range st.ExpectOneOf {
		c, err := r.prepare(&st.ExpectOneOf[i], vars)
		if err != nil {
			return errorf(CauseInvalidRequest, "expect_one_of[%d]: %v", i, err)
		}
		alts = append(alts, c)
	}
	var busy []check
	if st.Retry != nil {
		if busy, err = r.prepare(st.Retry.While, vars); err != nil {
			return errorf(CauseInvalidRequest, "retry.while: %v", err)
		}
	}
	stillBusy := false
	t, err := timingOf(st)
	if err != nil {
		return errorf(CauseInvalidRequest, "%v", err)
	}
	callTimeout, err := r.callTimeoutOf(ref, st)
	if err != nil {
		return errorf(CauseInvalidRequest, "%v", err)
	}
	if t.mode == modeNever {
		for _, c := range checks {
			if c.perr != nil {
				return errorf(CauseInvalidRequest, "%s %s: %v", c.kind, c.target, c.perr)
			}
		}
	}
	start := time.Now()
	var last sampleResult
	n, k, skipped, lastDue := 0, 0, 0, t.lastDue()
	for {
		s, perr := r.sample(ctx, h, op, args, files, cred, handle, op.OpensHandle && st.As != "", checks, callTimeout, hs.window)
		if s.handle != "" {
			if kerr := hs.keep(st, h, op, s.handle); kerr != nil && perr == nil {
				perr = kerr
			}
		}
		n++
		sr.DurationMS = millis(time.Since(start))
		if t.mode != "" {
			sr.Samples, sr.timing = n, t.mode
		}
		if perr != nil {
			sr.Result, sr.Cause, sr.Message = Error, perr.Data.Cause, perr.Message
			if n > 1 {
				sr.Message = fmt.Sprintf("sample %d: %s", n, perr.Message)
			}
			if errors.Is(ctx.Err(), context.Canceled) {
				whole := n - 1
				sr.Reason, sr.Samples = ReasonAborted, 0
				if t.mode != "" {
					sr.Samples = whole
				}
				sr.Message = interruptedMessage(time.Since(start), t.mode != "", whole, perr.Message)
				if whole > 0 {
					r.showLastSample(&sr, last, op, t)
				}
			}
			return sr
		}
		sampled, lastFact = true, s.fact
		for _, h := range r.heldSecrets(st, s.fact, vars) {
			if captured == nil {
				captured = map[string][]string{}
			}
			captured[h.name] = append(captured[h.name], h.texts...)
		}
		if alts != nil {
			r.chooseAlternative(&s, alts, op)
		}
		last = s
		if _, known := hs.firstActs[name]; !known && h.official == model.OfficialFake && op.Kind == protocol.KindAct {
			if seq, ok := wholeNumber(mapField(s.fact, lastSeqName)); ok {
				hs.firstActs[name] = fakeAct{step: st.ID, seq: seq}
			}
		}
		if sr.local == nil {
			sr.local = &scrubber{}
		}
		sr.local.absorb(s.local)
		r.record(&sr, s.ev)
		if len(s.leaks) > 0 {
			break
		}
		settled := t.settled(s.pass)
		if t.mode == modeRetry {
			stillBusy = r.holds(busy, s.fact, op)
			settled = !stillBusy
		}
		if settled || (s.vacuous && t.mode == modeNever) || k >= lastDue {
			break
		}
		next, elapsed := k+1, time.Since(start)
		for next < lastDue && t.due(next+1) <= elapsed {
			next++
		}
		skipped += next - k - 1
		sr.SamplesSkipped = skipped
		k = next
		timer := time.NewTimer(max(t.due(k)-time.Since(start), 0))
		select {
		case <-ctx.Done():
			timer.Stop()
			sr.DurationMS = millis(time.Since(start))
			sr.Result, sr.Reason = Error, ReasonAborted
			sr.Message = interruptedMessage(time.Since(start), true, n, "")
			r.showLastSample(&sr, last, op, t)
			return sr
		case <-timer.C:
		}
	}
	if len(last.leaks) > 0 {
		r.keepFact(&sr, last.fact, op.Redact, t)
		return leakFailure(sr, last.leaks, n, t, h, readScope{fact: last.fact, act: hs.firstActs[name], acted: hs.firstActs[name].step != ""})
	}
	if sr.Phase == PhaseVerification && len(r.implying) > 0 {
		sr.Implied = r.imply(last.fact, op, vars)
	}
	elapsed := time.Since(start).Round(time.Millisecond)
	vacuity := ""
	if t.mode == modeNever && last.vacuous {
		vacuity = vacuityOf(checks, last, op)
	}
	r.keepFact(&sr, last.fact, op.Redact, t)
	sr.Result = Pass
	if t.mode == modeNever {
		judgeNever(last)
		switch {
		case last.vacuous:
			sr.Result = Fail
			sr.Message = fmt.Sprintf("at sample %d a claim can't be judged, because %s, so never can't tell whether the expectations held", n, vacuity)
		case last.pass:
			sr.Result = Fail
			sr.Message = fmt.Sprintf("the expectations all held at sample %d, after %s; never requires that they don't for %s", n, duration.Format(elapsed), duration.Format(t.window))
		}
	} else if !last.pass || t.mode == modeRetry && stillBusy {
		sr.Result = Fail
		switch t.mode {
		case modeEventually:
			sr.Message = fmt.Sprintf("the expectations didn't all hold within %s (%s); the last sample is shown", duration.Format(t.window), plural.Count(n, "sample"))
		case modeConsistently:
			sr.Message = fmt.Sprintf("sample %d, after %s of the %s window, didn't meet the expectations", n, duration.Format(elapsed), duration.Format(t.window))
			if elapsed > t.window {
				sr.Message = fmt.Sprintf("sample %d didn't meet the expectations; it was due at %s of the %s window and its answer came at %s, and the last sample decides however late it is read: if what it reads may change right after the window, give a shorter for", n, duration.Format(t.due(k)), duration.Format(t.window), duration.Format(elapsed))
			}
		case modeRetry:
			if stillBusy {
				sr.Message = fmt.Sprintf("the act still gave the answer retry.while waits out after %d %s in %s", n, plural.Word(n, "try", "tries"), duration.Format(elapsed))
			}
		}
		if alts != nil && sr.Message == "" {
			sr.Message = fmt.Sprintf("none of the %d expectations in expect_one_of held; each one's assertions are shown", len(alts))
		}
	}
	sr.Assertions = append(sr.Assertions, last.asserts...)
	if sr.Result != Pass {
		sr.Cause = CauseUnexpectedResponse
		return sr
	}
	saving = true
	if !saves {
		return sr
	}
	for _, name := range sortedKeys(st.Save) {
		path, err := savePath(st.Save[name].From, vars)
		if err != nil {
			return errorf(CauseInvalidRequest, "save %s: %v", name, err)
		}
		var capture *regexp.Regexp
		target := name + " = " + path.String()
		if c := st.Save[name].Capture; c != "" {
			if capture, err = model.CapturePattern(c); err != nil {
				return errorf(CauseInvalidRequest, "save %s: %v", name, err)
			}
			target += " capture " + strconv.Quote(c)
		}
		a := Assertion{Kind: "save", Target: target, Result: Pass}
		sel := path.Lookup(last.fact)
		got, ok := sel.Value, sel.Found
		at := path.String()
		if ok && path.Query() {
			at = sel.At.String()
			a.At = at
		}
		kept, mark, isCut := truncatedText(check{kind: "equal", target: at, path: path}, last.fact, got, op.FactSchema)
		switch {
		case !ok && sel.Miss != nil:
			a.Result, a.Message = Fail, "nothing to save: "+sel.Miss.Error()
			sr.Result = Fail
		case !ok:
			a.Result, a.Message = Fail, "nothing to save: not present in the fact"
			sr.Result = Fail
		case isCut:
			a.Present, a.CutAt = true, kept
			a.Result, a.Message = Fail, fmt.Sprintf("can't save %s: it was cut at %d bytes (%s: true), so the saved value wouldn't be the whole text (HTTP-13); save from a shorter text, such as a field of a JSON body", at, kept, mark)
			sr.Result = Fail
		case capture != nil:
			a.Present = true
			r.scrubRedacted(at, got, op.Redact)
			text, isText := got.(string)
			m := capture.FindStringSubmatchIndex(text)
			a.Actual = r.redactValue(at, got, op.Redact)
			switch {
			case !isText:
				a.Result, a.Message = Fail, fmt.Sprintf("nothing to save: capture reads text, and %s is %s", at, jsonKind(got))
				sr.Result = Fail
			case m == nil || m[2] < 0:
				a.Result, a.Message = Fail, "nothing to save: the capture pattern doesn't match the text"
				sr.Result = Fail
			case m[2] == m[3]:
				a.Result, a.Message = Fail, "nothing to save: the capture group matched empty text"
				sr.Result = Fail
			default:
				a.Actual = nil
				part := text[m[2]:m[3]]
				r.scrubRedacted(at, part, op.Redact)
				vars[name] = part
				sr.Saved = append(sr.Saved, name)
			}
		default:
			a.Present = true
			r.scrubRedacted(at, got, op.Redact)
			vars[name] = got
			sr.Saved = append(sr.Saved, name)
		}
		if a.Result == Pass && st.Save[name].Secret {
			r.keepSecret(&a, &sr, vars[name], name)
		}
		if a.Result == Pass && st.Save[name].CredentialFor != "" {
			r.checkMinted(&a, &sr, ref, st.Save[name].CredentialFor, path.String(), vars[name], vars)
		}
		sr.Assertions = append(sr.Assertions, a)
	}
	if sr.Result != Pass {
		for name := range st.Save {
			delete(vars, name)
		}
		sr.Saved = nil
		sr.Cause = CauseUnexpectedResponse
	} else if t.mode == modeConsistently || t.mode == modeNever {
		sr.Notice = SamplingNotice
	}
	return sr
}

func leakFailure(sr StepResult, leaks []leak, n int, t timing, h *host, scope readScope) StepResult {
	first := leaks[0]
	sr.Result, sr.Reason = Fail, ReasonSecretInTelemetry
	sr.Message = fmt.Sprintf("%s is in the telemetry at %s (shown as %s): whoever can read the telemetry can read it", first.what, first.path, redacted)
	if h.official == model.OfficialFake {
		sr.Reason = ReasonSecretSentToFake
		switch h.mode {
		case model.FakeMail:
			sr.Message = fmt.Sprintf("%s is in mail the application sent through %s, the fake of a mail server it uses, at %s (shown as %s): every recipient of that mail would get it; if it is a header the application is meant to send, list the header under redact.headers in the sim's configuration", first.what, h.name, first.path, redacted)
		case model.FakeSES:
			sr.Message = fmt.Sprintf("%s is in mail the application sent through %s, the fake of Amazon SES, at %s (shown as %s): every recipient of that mail would get it", first.what, h.name, first.path, redacted)
		case model.FakeCustom:
			sr.Message = fmt.Sprintf("%s is in what the application sent to %s, a fake of a service it calls, at %s (shown as %s): the real service would get it; if the application is meant to send it there, list that place under the driver's policy redact in proctor.yaml", first.what, h.name, first.path, redacted)
		case model.FakeSpy:
			sr.Message = fmt.Sprintf("%s is in how the application started the program %s watches, at %s (shown as %s): the program, and whoever can list the machine's processes, gets it; if the application is meant to pass it there, list that place under the driver's policy redact in proctor.yaml", first.what, h.name, first.path, redacted)
		default:
			file := "route file"
			if h.mode == model.FakeOIDC || h.mode == model.FakeMCP {
				file = "sim's configuration"
			}
			sr.Message = fmt.Sprintf("%s is in what the application sent to %s, the fake of a service it calls, at %s (shown as %s): the real service would get it; if the application is meant to send it there, list that place under the %s's redact", first.what, h.name, first.path, redacted, file)
		}
	}
	if h.official == "browser" {
		sr.Reason = ReasonSecretInStorage
		sr.Message = fmt.Sprintf("%s is in the page's web storage at %s (shown as %s): every script the page runs can read it", first.what, first.path, redacted)
	}
	fake := h.official == model.OfficialFake
	if fake {
		if when := scope.sent(h.name, first.path); when != "" {
			sr.Message += "; " + when
		}
		if lead := scope.wider(h.name); lead != "" {
			sr.Message = lead + "; " + sr.Message
		}
	}
	if t.mode != "" {
		sr.Message += fmt.Sprintf("; the step failed at sample %d without sampling again, since a value already sent can't be taken back", n)
	}
	if len(leaks) > 1 {
		sr.Message += fmt.Sprintf("; %d places hold a known value, listed below", len(leaks))
	}
	for _, l := range leaks {
		msg := l.what + " is in this text"
		if when := scope.sent(h.name, l.path); fake && when != "" {
			msg += "; " + when
		}
		sr.Assertions = append(sr.Assertions, Assertion{Kind: KindSecretScan, Target: l.path, Actual: redacted, Present: true, Result: Fail,
			Message: msg})
	}
	return sr
}

func (r *Runner) scanFact(h *host, window uint64, paths []string, fact any) []leak {
	var out []leak
	var walk func(at string, v any)
	hit := func(at, text string) {
		if what, found := r.scrub.leaked(text); found && len(out) < leaksShown && !h.scannedEarlier(window, fact, at, text) {
			out = append(out, leak{path: at, what: what})
		}
	}
	walk = func(at string, v any) {
		switch x := v.(type) {
		case string:
			hit(at, x)
		case json.Number:
			hit(at, x.String())
		case map[string]any:
			for _, k := range sortedKeys(x) {
				child := expr.Child(at, k)
				hit(child, k)
				walk(child, x[k])
			}
		case []any:
			for i, e := range x {
				walk(fmt.Sprintf("%s[%d]", at, i), e)
			}
		}
	}
	for _, p := range paths {
		parsed, err := expr.ParsePattern(p)
		if err != nil {
			continue
		}
		parsed.Each(fact, walk)
	}
	return sameMessage(out)
}

func vacuityOf(checks []check, s sampleResult, op protocol.Operation) string {
	var why []string
	add := func(w string) {
		if slices.Contains(why, w) {
			return
		}
		why = append(why, w)
	}
	for i, a := range s.asserts {
		if !a.vacuous || i >= len(checks) {
			continue
		}
		c := checks[i]
		got, _ := c.path.Select(s.fact)
		if text, bad := invalidBody(c, s.fact); bad {
			add(fmt.Sprintf("the response body isn't valid JSON (%s: %s)", invalidMarkName, text))
		} else if _, mark, cut := truncatedText(c, s.fact, got, op.FactSchema); cut {
			add(fmt.Sprintf("the text of %s was cut (%s: true)", c.target, mark))
		} else if list, _, over := overflowed(c, s.fact, op.Name); over {
			unit := "records"
			if isStream(s.fact) {
				unit = "frames"
			}
			add(fmt.Sprintf("the driver left %s out of %s (%s: true)", unit, list, overflowMarkName))
		} else if got, isList := got.([]any); c.kind == "excludes" && isList && len(got) == 0 {
			add(fmt.Sprintf("%s is an empty list, so excludes on it can't be judged", c.target))
		} else if c.kind == "absent" {
			add(fmt.Sprintf("the field above %s isn't there as an object or list, so absent on it can't be judged", c.target))
		} else if c.kind == "excludes" {
			add(fmt.Sprintf("%s holds no text, key or number, so excludes on it can't be judged", c.target))
		} else if m, _ := keyInNoElement(c.subs, got); m.kind != "" {
			add(fmt.Sprintf("no element of %s is %s, as the claimed value is (EXE-11)", c.target, m.kind))
		} else {
			add(fmt.Sprintf("a key of the claim on %s is in no element (EXE-11)", c.target))
		}
	}
	return strings.Join(why, " and ")
}

func (r *Runner) record(sr *StepResult, ev protocol.Evidence) {
	sr.Action.Summary = ev.Summary
	if ev.RequestExcerpt == "" && ev.ResponseExcerpt == "" && ev.DurationMS == 0 {
		sr.Evidence = nil
		return
	}
	sr.Evidence = &Evidence{RequestExcerpt: r.redactExcerpt(ev.RequestExcerpt), ResponseExcerpt: r.redactExcerpt(ev.ResponseExcerpt), DriverDurationMS: ev.DurationMS}
}

func (r *Runner) callTimeoutOf(ref model.StepRef, st model.Step) (time.Duration, error) {
	if st.Timeout == "" {
		if in := r.info[ref]; in.Timeout > 0 {
			return in.Timeout, nil
		}
		return r.opt.CallTimeout, nil
	}
	d, err := duration.Parse(st.Timeout)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("timeout %q is not a positive duration", st.Timeout)
	}
	limit, err := r.cfg.TimeLimits.MaxCallLimit()
	if err != nil {
		return 0, err
	}
	if d > limit {
		return 0, fmt.Errorf("timeout %s is longer than time_limits.max_call (%s)", duration.Format(d), duration.Format(limit))
	}
	return d, nil
}

func (r *Runner) files(op protocol.Operation, with any) (map[string]protocol.File, error) {
	files, probs := r.sess.readFiles(op, with)
	if len(probs) > 0 {
		return nil, fmt.Errorf("%s: %s", probs[0].Path, probs[0].Message)
	}
	for _, at := range sortedKeys(files) {
		f := files[at]
		want, ok := r.checked[f.Path]
		switch {
		case !ok:
			return nil, fmt.Errorf("%s: %s wasn't read when the specifications were validated", "with"+strings.TrimPrefix(at, "$"), f.Path)
		case want != f.SHA256:
			return nil, fmt.Errorf("%s: %s changed after the specifications were validated (sha256 %s, now %s); nothing was sent", "with"+strings.TrimPrefix(at, "$"), f.Path, want, f.SHA256)
		}
	}
	return files, nil
}

func (r *Runner) sample(ctx context.Context, h *host, op protocol.Operation, args any, files map[string]protocol.File, cred *protocol.Credential, handle string, open bool, checks []check, callTimeout time.Duration, window uint64) (sampleResult, *protocol.Error) {
	cctx, cancel := context.WithTimeout(ctx, callTimeout+callMargin)
	defer cancel()
	var res protocol.CallResult
	p := protocol.CallParams{Op: op.Name, Args: args, Credential: cred, Handle: handle, Open: open, DeadlineMS: callTimeout.Milliseconds(), Files: files}
	err := r.sess.withStderr(h.client, h.client.Call(cctx, protocol.MethodCall, p, &res))
	if err != nil {
		if brokenClient(err) {
			r.markDead(h)
		}
		return sampleResult{}, asProtocolError(err)
	}
	if op.FactSchema != nil {
		if msgs := schema.CheckDecoded(op.FactSchema, res.Fact); len(msgs) > 0 {
			if len(msgs) > 5 {
				msgs = append(msgs[:5], fmt.Sprintf("and %d more", len(msgs)-5))
			}
			return sampleResult{handle: res.Handle}, protocol.Errorf(protocol.CauseDriverFailed, "the fact doesn't match the fact_schema of %s: %s", op.Name, strings.Join(msgs, "; "))
		}
	}
	local := r.scrubFact(res.Fact, op.Redact)
	r.scrubHeaders(res.Fact)
	s := sampleResult{handle: res.Handle, fact: res.Fact, ev: res.Evidence, pass: true, leaks: r.scanFact(h, window, op.Scan, res.Fact), local: local}
	for _, c := range checks {
		a := r.judge(c, res.Fact, op)
		if a.Result != Pass {
			s.pass = false
		}
		if a.vacuous {
			s.vacuous = true
		}
		s.asserts = append(s.asserts, a)
	}
	return s, nil
}

func millis(d time.Duration) float64 {
	return float64(d.Microseconds()) / 1000
}

func argsFor(with any, vars expr.Vars, escape map[string]string) (any, error) {
	if len(escape) == 0 {
		return vars.Value(with)
	}
	return escapedValue("$", with, vars, escape)
}

func escapedValue(path string, t any, vars expr.Vars, escape map[string]string) (any, error) {
	switch x := t.(type) {
	case string:
		if escape[path] == protocol.EscapePathSegment {
			return vars.Text(x, url.PathEscape)
		}
		return vars.Value(x)
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			nk, err := vars.Text(k, nil)
			if err != nil {
				return nil, err
			}
			ne, err := escapedValue(expr.Child(path, k), e, vars, escape)
			if err != nil {
				return nil, err
			}
			out[nk] = ne
		}
		return out, nil
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			ne, err := escapedValue(fmt.Sprintf("%s[%d]", path, i), e, vars, escape)
			if err != nil {
				return nil, err
			}
			out[i] = ne
		}
		return out, nil
	}
	return t, nil
}

func (r *Runner) keepSecret(a *Assertion, sr *StepResult, v any, name string) {
	texts := secretLeaves(v)
	if why := secretRefusal(texts); why != "" {
		a.Result, a.Message, a.Actual = Fail, "can't keep it secret: "+why, redacted
		sr.Result = Fail
		return
	}
	for _, t := range texts {
		r.scrub.know(t, fmt.Sprintf("the secret saved as %q", name))
	}
}

func secretLeaves(v any) []string {
	switch x := v.(type) {
	case json.Number:
		return []string{x.String()}
	case bool, nil:
		return nil
	}
	return textLeaves(v)
}

func secretRefusal(texts []string) string {
	for _, t := range texts {
		if len(t) < minScrubbed {
			return fmt.Sprintf("it holds text of fewer than %d characters, which Proctor can't hide from its output without hiding unrelated text", minScrubbed)
		}
	}
	if len(texts) == 0 {
		return "it holds no text or number to hide"
	}
	return ""
}

type heldSecret struct {
	name, target string
	capture      bool
	texts        []string
	nothing      string
}

func (r *Runner) heldSecrets(st model.Step, fact any, vars expr.Vars) []heldSecret {
	var out []heldSecret
	for _, name := range sortedKeys(st.Save) {
		save := st.Save[name]
		path, err := savePath(save.From, vars)
		if !save.Secret || err != nil {
			continue
		}
		h := heldSecret{name: name, target: name + " = " + path.String(), capture: save.Capture != ""}
		var capture *regexp.Regexp
		if h.capture {
			if capture, err = model.CapturePattern(save.Capture); err != nil {
				continue
			}
			h.target += " capture " + strconv.Quote(save.Capture)
		}
		sel := path.Lookup(fact)
		got, ok := sel.Value, sel.Found
		text, isText := got.(string)
		switch {
		case !ok && sel.Miss != nil:
			h.nothing = sel.Miss.Error()
		case !ok:
			h.nothing = path.String() + " is " + notPresent
		case capture == nil:
			h.texts = secretLeaves(got)
		case !isText:
			h.nothing = fmt.Sprintf("capture reads text, and %s is %s", path.String(), jsonKind(got))
		default:
			m := capture.FindStringSubmatchIndex(text)
			switch {
			case m == nil || m[2] < 0:
				h.nothing = "the capture pattern doesn't match the text"
			case m[2] == m[3]:
				h.nothing = "the capture group matched empty text"
			default:
				h.texts = []string{text[m[2]:m[3]]}
			}
		}
		out = append(out, h)
	}
	return out
}

func unsavedSecrets(held []heldSecret) []Assertion {
	var out []Assertion
	for _, h := range held {
		msg := "not saved, since the step didn't pass; "
		why := secretRefusal(h.texts)
		switch {
		case h.nothing != "":
			msg += h.nothing + ", so there is nothing to hide"
		case why != "" && len(h.texts) > 0:
			msg += why + ", so this step's evidence shows it"
		case why != "":
			msg += why
		case h.capture:
			msg += "the captured text is hidden as " + redacted + " all the same"
		default:
			msg += "its value is hidden as " + redacted + " all the same"
		}
		out = append(out, Assertion{Kind: "save", Target: h.target, Result: NotRun, Message: msg})
	}
	return out
}

func (r *Runner) holds(checks []check, fact any, op protocol.Operation) bool {
	for _, c := range checks {
		if r.judge(c, fact, op).Result != Pass {
			return false
		}
	}
	return len(checks) > 0
}

func (r *Runner) chooseAlternative(s *sampleResult, alts [][]check, op protocol.Operation) {
	var all []Assertion
	vacuous := false
	for i, checks := range alts {
		pass := true
		var asserts []Assertion
		for _, c := range checks {
			a := r.judge(c, s.fact, op)
			if a.Result != Pass {
				pass = false
			}
			vacuous = vacuous || a.vacuous
			asserts = append(asserts, a)
		}
		if pass {
			s.pass, s.asserts = true, append(s.asserts, asserts...)
			return
		}
		for _, a := range asserts {
			a.Target = fmt.Sprintf("expect_one_of[%d] %s", i, a.Target)
			all = append(all, a)
		}
	}
	s.pass, s.vacuous, s.asserts = false, s.vacuous || vacuous, append(s.asserts, all...)
}

func (r *Runner) credentialSource(p, scenario string, st model.Step) string {
	if st.Identity == "" || !r.cfg.Identities[st.Identity].Minted {
		return ""
	}
	if src, ok := r.fixCreds[st.Identity]; ok {
		return model.FixtureVar(src.Save)
	}
	sc := r.scenarioOf(p, scenario)
	if sc == nil {
		return ""
	}
	return model.CredentialSources(sc)[st.Identity].Save
}

func (r *Runner) mintedCredential(ref model.StepRef, st model.Step, vars expr.Vars) (protocol.Credential, string, string) {
	from := r.credentialSource(ref.Spec, ref.Scenario, st)
	if from == "" {
		return protocol.Credential{}, "", ""
	}
	v, ok := vars[from].(string)
	if !ok {
		return protocol.Credential{}, from, fmt.Sprintf("the credential of identity %q, saved as ${%s}, wasn't saved, because an earlier step failed or didn't run", st.Identity, from)
	}
	return protocol.Credential{Identity: st.Identity, Scheme: protocol.SchemeBearer, Value: v}, from, ""
}

func (r *Runner) checkMinted(a *Assertion, sr *StepResult, ref model.StepRef, identity, at string, v any, vars expr.Vars) {
	fail := func(format string, args ...any) {
		a.Result, a.Message, a.Actual = Fail, fmt.Sprintf(format, args...), redacted
		sr.Result = Fail
	}
	text, isText := v.(string)
	kind := jsonKind(v)
	if _, isNumber := v.(json.Number); isNumber {
		kind = "a number"
	}
	switch {
	case !isText:
		fail("can't send it as the credential of identity %q: a credential is text, and %s is %s", identity, at, kind)
		return
	case hasControl(text):
		fail("can't send it as the credential of identity %q: it holds a line break or another control character, which no header can carry", identity)
		return
	}
	for _, key := range sortedKeys(r.creds) {
		c := r.creds[key]
		if c.Scheme == protocol.SchemeBearer && c.Value == text || c.Scheme == protocol.SchemeHeader && c.Value == "Bearer "+text {
			who := fmt.Sprintf("identity %q", c.Identity)
			if c.Variant != "" {
				who += fmt.Sprintf(" variant %q", c.Variant)
			}
			fail("can't send it as the credential of identity %q: %s already sends it, and each identity needs its own credential, or a scenario that keeps one user from another's data tests a user against themselves (AUTH-03)", identity, who)
			return
		}
	}
	for _, other := range sortedKeys(r.fixCreds) {
		if other == identity {
			continue
		}
		if got, ok := vars[model.FixtureVar(r.fixCreds[other].Save)].(string); ok && got == text {
			fail("can't send it as the credential of identity %q: it is the credential fixture step %s saved for identity %q, and each identity needs its own credential, or a scenario that keeps one user from another's data tests a user against themselves (AUTH-03)", identity, r.fixCreds[other].Step, other)
			return
		}
	}
	sc := r.scenarioOf(ref.Spec, ref.Scenario)
	if sc == nil {
		return
	}
	sources := model.CredentialSources(sc)
	for _, other := range sortedKeys(sources) {
		if other == identity {
			continue
		}
		if got, ok := vars[sources[other].Save].(string); ok && got == text {
			fail("can't send it as the credential of identity %q: it is the credential saved for identity %q, and each identity needs its own credential, or a scenario that keeps one user from another's data tests a user against themselves (AUTH-03)", identity, other)
			return
		}
	}
}

func hasControl(s string) bool {
	for _, c := range s {
		if c < 0x20 || c == 0x7f {
			return true
		}
	}
	return false
}

func judgeNever(last sampleResult) {
	for i := range last.asserts {
		a := &last.asserts[i]
		switch {
		case a.vacuous:
		case last.pass:
			a.Result = Fail
			a.Message = "held, but never requires that the expectations don't all hold"
		case a.Result != Pass:
			a.Result = Pass
			a.Message = "did not hold, as never requires: " + a.Message
		default:
			a.Message = "held, but not together with every other expectation"
		}
	}
}

func (r *Runner) showLastSample(sr *StepResult, last sampleResult, op protocol.Operation, t timing) {
	r.keepFact(sr, last.fact, op.Redact, t)
	if t.mode == modeNever {
		judgeNever(last)
	}
	sr.Assertions = append(sr.Assertions, last.asserts...)
}

func interruptedMessage(elapsed time.Duration, sampling bool, whole int, driverError string) string {
	m := fmt.Sprintf("the run was interrupted %s into the step", duration.Format(elapsed.Round(time.Millisecond)))
	if sampling {
		m += ", after " + plural.Count(whole, "whole sample")
		if whole > 0 {
			m += "; the last whole sample is shown"
		}
	}
	if driverError != "" {
		m += "; " + driverError
	}
	return m
}
