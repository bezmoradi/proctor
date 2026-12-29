package runner

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/bezmoradi/proctor/protocol/redact"
	"github.com/bezmoradi/proctor/protocol/schema"
	"github.com/bezmoradi/proctor/protocol/secretcut"
	"github.com/bezmoradi/proctor/protocol/secretname"
	"proctor/internal/expr"
	"proctor/internal/runlog"
)

const (
	minScrubbed  = 4
	minInLog     = 8
	plainWordMax = 16
)

type scrubber struct {
	mu      sync.Mutex
	values  textTree
	numbers textTree
	known   textTree
	whats   map[string]string
	inLogs  textTree
	logged  map[string]string
	lines   lineValues
	parts   map[string]bool
	over    *scrubber
	tell    func(values, numbers []string)
}

type knownValue struct {
	value, what string
}

func (s *scrubber) layers() []*scrubber {
	if s.over == nil {
		return []*scrubber{s}
	}
	return append(s.over.layers(), s)
}

func SensitiveName(name string) bool {
	return secretname.Sensitive(bareName(name))
}

func bareName(name string) string { return strings.Trim(name, `'"]`) }

type SharedScrub struct{ s *scrubber }

func NewSharedScrub() *SharedScrub { return &SharedScrub{s: &scrubber{}} }

func (sh *SharedScrub) Tell(tell func(values, numbers []string)) { sh.s.tell = tell }

func (sh *SharedScrub) Learn(values, numbers []string) { sh.s.learn(values, numbers) }

func (sh *SharedScrub) LearnTexts(texts []string) {
	for _, t := range texts {
		sh.s.add(t)
	}
}

func (sh *SharedScrub) Clean(t string) string { return sh.s.clean(t) }

func (sh *SharedScrub) CleanLogged(t string) string {
	starts, ends := runlog.Cuts(t)
	return sh.s.cleanCuts(t, starts, ends)
}

func (sh *SharedScrub) CleanOutput(t string, startCut bool, also []string) string {
	more := &scrubber{}
	for _, v := range also {
		more.add(v)
	}
	return sh.s.with(more).cleanOutput(t, startCut)
}

func (s *scrubber) cleanOutput(t string, startCut bool) string {
	var starts []int
	if startCut {
		starts = []int{0}
	}
	return s.cleanCuts(t, starts, nil)
}

func (s *scrubber) know(v, what string) {
	s.add(v)
	if len(v) < minScrubbed {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.knowLocked(v, what)
}

func (s *scrubber) knowLocked(v, what string) {
	if _, before := s.whats[v]; before {
		return
	}
	if s.whats == nil {
		s.whats = map[string]string{}
	}
	s.known.add(v)
	s.whats[v] = what
	in := oneLineBreak(v)
	if len(in) < minInLog {
		return
	}
	if s.logged[in] == "" {
		if s.logged == nil {
			s.logged = map[string]string{}
		}
		s.logged[in] = what
		s.inLogs.add(in)
	}
	if first, ok := s.lines.add(v); ok && s.lines.whats[first] == "" {
		s.lines.whats[first] = what
	}
}

func (s *scrubber) knownCount() int {
	count := 0
	for _, layer := range s.layers() {
		layer.mu.Lock()
		count += len(layer.known.all)
		layer.mu.Unlock()
	}
	return count
}

func (s *scrubber) knownIn(texts ...string) []string {
	return s.whatsIn(func(layer *scrubber) (*textTree, map[string]string) { return &layer.known, layer.whats }, texts...)
}

func (s *scrubber) loggedIn(text string) []string {
	return s.whatsIn(func(layer *scrubber) (*textTree, map[string]string) { return &layer.inLogs, layer.logged }, oneLineBreak(text))
}

func (s *scrubber) whatsIn(of func(*scrubber) (*textTree, map[string]string), texts ...string) []string {
	var found []knownValue
	seen := map[string]bool{}
	for _, layer := range s.layers() {
		layer.mu.Lock()
		tree, whats := of(layer)
		for _, v := range tree.in(texts...) {
			if !seen[v] {
				seen[v] = true
				found = append(found, knownValue{value: v, what: whats[v]})
			}
		}
		layer.mu.Unlock()
	}
	slices.SortStableFunc(found, func(a, b knownValue) int { return len(b.value) - len(a.value) })
	var whats []string
	for _, k := range found {
		if !slices.Contains(whats, k.what) {
			whats = append(whats, k.what)
		}
	}
	return whats
}

func (s *scrubber) leaked(t string) (string, bool) {
	found := s.knownIn(t, decoded(t))
	if len(found) == 0 {
		return "", false
	}
	return found[0], true
}

func decoded(t string) string {
	b, err := base64.StdEncoding.DecodeString(t)
	if err != nil {
		return ""
	}
	return string(b)
}

func (s *scrubber) holds(vs ...any) []string {
	var texts []string
	var leaves func(v any)
	leaves = func(v any) {
		switch x := v.(type) {
		case string:
			texts = append(texts, x)
		case json.Number:
			texts = append(texts, x.String())
		case []string:
			texts = append(texts, x...)
		case []any:
			for _, e := range x {
				leaves(e)
			}
		case map[string]any:
			for k, e := range x {
				texts = append(texts, k)
				leaves(e)
			}
		}
	}
	for _, v := range vs {
		leaves(v)
	}
	return s.knownIn(texts...)
}

func (s *scrubber) inLog(texts ...string) []string {
	var found []string
	look := func(form string) {
		for _, what := range s.loggedIn(form) {
			if !slices.Contains(found, what) {
				found = append(found, what)
			}
		}
	}
	for _, t := range texts {
		eachUnescaped(t, look)
		look(decoded(t))
	}
	return found
}

func (s *scrubber) add(v string) {
	if len(v) < minScrubbed {
		return
	}
	forms := []string{v}
	if q := regexp.QuoteMeta(v); q != v {
		forms = append(forms, q)
	}
	for _, raw := range append([]string(nil), forms...) {
		for _, html := range []bool{true, false} {
			var b strings.Builder
			enc := json.NewEncoder(&b)
			enc.SetEscapeHTML(html)
			if enc.Encode(raw) == nil {
				q := strings.TrimSuffix(b.String(), "\n")
				if q = q[1 : len(q)-1]; !slices.Contains(forms, q) {
					forms = append(forms, q)
				}
			}
		}
	}
	s.learn(forms, nil)
}

func (s *scrubber) learn(values, numbers []string) {
	s.mu.Lock()
	knownValues, knownNumbers := len(s.values.all), len(s.numbers.all)
	for _, v := range values {
		s.values.add(v)
		s.lines.add(v)
	}
	for _, n := range numbers {
		s.numbers.add(n)
	}
	newValues, newNumbers := slices.Clone(s.values.all[knownValues:]), slices.Clone(s.numbers.all[knownNumbers:])
	s.mu.Unlock()
	if s.tell != nil && len(newValues)+len(newNumbers) > 0 {
		s.tell(newValues, newNumbers)
	}
}

func (s *scrubber) addNumber(v string) {
	if len(v) < minScrubbed {
		return
	}
	s.learn(nil, []string{v, regexp.QuoteMeta(v)})
}

func (s *scrubber) addLeaves(v any) {
	switch x := v.(type) {
	case string:
		s.add(x)
	case json.Number:
		s.addNumber(x.String())
	case map[string]any:
		for _, e := range x {
			s.addLeaves(e)
		}
	case []any:
		for _, e := range x {
			s.addLeaves(e)
		}
	}
}

func (s *scrubber) absorb(o *scrubber) {
	if o == nil {
		return
	}
	for _, layer := range o.layers() {
		s.absorbLayer(layer)
	}
}

func (s *scrubber) absorbLayer(o *scrubber) {
	o.mu.Lock()
	values, numbers, known, whats := slices.Clone(o.values.all), slices.Clone(o.numbers.all), slices.Clone(o.known.all), maps.Clone(o.whats)
	o.mu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, v := range values {
		s.values.add(v)
		s.lines.add(v)
	}
	for _, v := range numbers {
		s.numbers.add(v)
	}
	for _, v := range known {
		s.knowLocked(v, whats[v])
	}
}

func (s *scrubber) with(o *scrubber) *scrubber {
	if o == nil {
		return s
	}
	out := &scrubber{over: s}
	out.absorb(o)
	if len(out.values.all) == 0 && len(out.numbers.all) == 0 {
		return s
	}
	return out
}

func (s *scrubber) clean(t string) string { return s.cleanCuts(t, nil, nil) }

func (s *scrubber) cleanCuts(t string, starts, ends []int) string {
	return s.hide(t, s.hiddenIn(t, starts, ends))
}

func (s *scrubber) hiddenIn(t string, starts, ends []int) [][2]int {
	spans := s.spans(t, 0, len(t))
	for _, at := range starts {
		spans = append(spans, [2]int{at, at + s.ended(t[at:])})
	}
	for _, at := range append(cutsAt(cutMark, t), ends...) {
		spans = append(spans, [2]int{at - s.begun(t[:at]), at})
	}
	spans = slices.DeleteFunc(spans, func(span [2]int) bool { return span[0] == span[1] })
	slices.SortFunc(spans, func(a, b [2]int) int { return a[0] - b[0] })
	return spans
}

func (s *scrubber) hide(t string, spans [][2]int) string {
	if len(spans) == 0 {
		return t
	}
	t = hideSpans(t, spans)
	for _, v := range s.numbersIn(t) {
		t = replaceWhole(t, v)
	}
	return t
}

func (s *scrubber) numbersIn(t string) []string {
	var found []string
	for _, layer := range s.layers() {
		layer.mu.Lock()
		found = append(found, layer.numbers.in(t)...)
		layer.mu.Unlock()
	}
	slices.SortStableFunc(found, func(a, b string) int { return len(b) - len(a) })
	return found
}

func hideSpans(t string, spans [][2]int) string {
	if len(spans) == 0 {
		return t
	}
	var b strings.Builder
	last := 0
	for i := 0; i < len(spans); {
		from, to := spans[i][0], spans[i][1]
		for i++; i < len(spans) && spans[i][0] < to; i++ {
			to = max(to, spans[i][1])
		}
		b.WriteString(t[last:from])
		b.WriteString(redact.Mark)
		last = to
	}
	b.WriteString(t[last:])
	return b.String()
}

const (
	driverCutAtLeast = 1000
	partShown        = 4
	programNameCut   = 15
	exitedProgram    = " <defunct>"
)

var (
	cutMark      = regexp.MustCompile(`\x{FFFD}?(?:…|\.{3,})`)
	unmarkedCuts = regexp.MustCompile(`\x{FFFD}?(?:\n|"|$)`)
)

func cutsAt(cut *regexp.Regexp, t string) []int {
	var ends []int
	for _, at := range cut.FindAllStringIndex(t, -1) {
		ends = append(ends, at[0])
	}
	return ends
}

func (s *scrubber) cleanCut(t string) string {
	if len(t) < driverCutAtLeast {
		return s.clean(t)
	}
	return s.cleanCuts(t, nil, cutsAt(unmarkedCuts, t))
}

func (s *scrubber) cleanProgramName(t string) string {
	name, exited := strings.CutSuffix(t, exitedProgram)
	if len(name) >= programNameCut {
		name = s.cleanCuts(name, nil, cutsAt(unmarkedCuts, name))
	} else {
		name = s.clean(name)
	}
	if exited {
		name += exitedProgram
	}
	return name
}

func (s *scrubber) trimCuts(v any, sh schema.Shape) {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			if text, isText := e.(string); isText {
				if mark, ok := cutMarkOf(k); ok && x[mark] == true {
					x[k] = s.trimCut(text)
				}
				continue
			}
			s.trimPart(e, sh, expr.Segment{Name: k})
		}
	case []any:
		for i, e := range x {
			s.trimPart(e, sh, expr.Segment{IsIndex: true, Index: i})
		}
	}
}

func (s *scrubber) trimPart(part any, whole schema.Shape, at expr.Segment) {
	if sh, app := shapeAt(whole, []expr.Segment{at}); !app {
		s.trimCuts(part, sh)
	}
}

func (s *scrubber) trimCut(text string) string {
	kept := strings.TrimSuffix(text, string(utf8.RuneError))
	n := s.begun(kept)
	if n == 0 {
		return text
	}
	from := len(kept) - n
	for _, span := range s.spans(kept, from, len(kept)) {
		from = max(from, span[1])
	}
	return kept[:from]
}

func (s *scrubber) begun(cutText string) int {
	n := secretcut.Begun(cutText, s.longest(), s.begins)
	if n < partShown {
		return 0
	}
	return n
}

func (s *scrubber) ended(cutText string) int {
	n := 0
	for _, layer := range s.layers() {
		layer.mu.Lock()
		n = max(n, layer.values.restIn(cutText), layer.numbers.restIn(cutText))
		layer.mu.Unlock()
	}
	if n < partShown {
		return 0
	}
	return n
}

func (s *scrubber) longest() int {
	longest := 0
	for _, layer := range s.layers() {
		layer.mu.Lock()
		longest = max(longest, layer.values.longest, layer.numbers.longest)
		layer.mu.Unlock()
	}
	return longest
}

func (s *scrubber) begins(part string) bool {
	for _, layer := range s.layers() {
		layer.mu.Lock()
		begins := layer.values.goesOn(part) || layer.numbers.goesOn(part)
		layer.mu.Unlock()
		if begins {
			return true
		}
	}
	return false
}

func replaceWhole(t, v string) string {
	var b strings.Builder
	last := 0
	for i := 0; i <= len(t)-len(v); {
		k := strings.Index(t[i:], v)
		if k < 0 {
			break
		}
		at := i + k
		if !wholeNumberAt(t, at, at+len(v)) {
			i = at + 1
			continue
		}
		b.WriteString(t[last:at])
		b.WriteString(redact.Mark)
		last = at + len(v)
		i = last
	}
	if last == 0 {
		return t
	}
	b.WriteString(t[last:])
	return b.String()
}

func wholeNumberAt(t string, from, to int) bool {
	if from > 0 && (wordByte(t[from-1]) || t[from-1] == '.' && from > 1 && digitByte(t[from-2])) {
		return false
	}
	if to < len(t) && (wordByte(t[to]) || t[to] == '.' && to+1 < len(t) && digitByte(t[to+1])) {
		return false
	}
	return true
}

func digitByte(c byte) bool { return c >= '0' && c <= '9' }

func wordByte(c byte) bool {
	return digitByte(c) || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_'
}

func (s *scrubber) walk(v any) any {
	switch t := v.(type) {
	case string:
		return s.clean(t)
	case []any:
		out := make([]any, len(t))
		for i, e := range s.hideSpread(t) {
			out[i] = s.walk(e)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			out[s.clean(k)] = s.walk(x)
		}
		return out
	case []string:
		out := make([]string, len(t))
		for i := range t {
			out[i] = s.clean(t[i])
		}
		return out
	case json.Number:
		if c := s.clean(t.String()); c != t.String() {
			return c
		}
	}
	return v
}

const redactedShown = 5

var describingKeys = map[string]bool{"$ref": true, "description": true, "enum": true, "format": true, "length": true, "pattern": true, "title": true}

func (r *Runner) redactedWhy(c check, a Assertion, elem string, red []string) []string {
	var out []string
	more := 0
	add := func(p redactPath, why string) {
		line := p.canonical + " is hidden because " + why
		switch {
		case slices.Contains(out, line):
		case len(out) < redactedShown:
			out = append(out, line)
		default:
			more++
		}
	}
	var walk func(p redactPath, v any)
	walk = func(p redactPath, v any) {
		if v == nil {
			return
		}
		if r.listedAt(p, red) {
			add(p, r.listedWhy(p))
			return
		}
		switch x := v.(type) {
		case string, json.Number, int, int64, uint64, float64:
			if p.sensitive() {
				add(p, r.sensitiveWhy(p))
			}
		case map[string]any:
			for _, k := range slices.Sorted(maps.Keys(x)) {
				walk(p.child(k), x[k])
			}
		case []any:
			for i, e := range x {
				walk(p.index(i), e)
			}
		}
	}
	target := r.newRedactPath(c.target)
	switch c.kind {
	case "keys":
		switch {
		case r.listedPath(c.target, red):
			add(target, r.listedWhy(target))
		case r.sensitiveTarget(c.target):
			add(target, r.sensitiveWhy(target))
		}
	case "any", "none", "count":
		if r.listedPath(c.target, red) {
			add(target, r.listedWhy(target))
			break
		}
		at := target
		if _, isList := a.Actual.([]any); !isList && c.kind != "count" {
			at = r.newRedactPath(elem)
		}
		if _, isCount := a.Actual.(int); !isCount {
			walk(at, a.Actual)
		}
	case "length":
		if _, isCount := a.Actual.(int); !isCount || r.listedPath(c.target, red) {
			walk(target, a.Actual)
		}
	default:
		if !specTextMatchers[c.kind] {
			walk(target, a.Expected)
		}
		walk(target, a.Actual)
	}
	if more > 0 {
		out = append(out, fmt.Sprintf("%d more values are hidden because of their paths", more))
	}
	return out
}

func (r *Runner) listedWhy(p redactPath) string {
	for _, at := range []string{p.canonical, p.dotted} {
		parsed, err := expr.ParsePath(at)
		if err == nil && headerPath(at, r.headers) {
			for _, seg := range parsed.Segments() {
				if !seg.IsIndex && r.headers[strings.ToLower(seg.Name)] {
					return fmt.Sprintf("redaction.headers lists %q", strings.ToLower(seg.Name))
				}
			}
		}
		for q := range r.redactJS {
			if expr.Under(at, q) {
				return fmt.Sprintf("redaction.json_paths lists %s", q)
			}
		}
	}
	return "the operation's redact list names it"
}

func (r *Runner) sensitiveWhy(p redactPath) string {
	for _, part := range strings.FieldsFunc(p.dotted, func(c rune) bool { return c == '.' || c == '[' }) {
		lower := strings.ToLower(part)
		for _, w := range secretname.Markers {
			if strings.Contains(lower, w) {
				return fmt.Sprintf("its name holds %q", w)
			}
		}
		for h := range strings.SplitSeq(strings.Trim(lower, "']"), ".") {
			if credentialHeaders[h] {
				return fmt.Sprintf("its name holds the credential header %q", h)
			}
			if r.headers[h] {
				return fmt.Sprintf("its name holds %q, which redaction.headers lists", h)
			}
		}
	}
	return "its name marks it as sensitive"
}

func (r *Runner) scrubOutcome(out *Outcome) {
	s := r.scrub
	out.Readiness = s.clean(out.Readiness)
	out.Target = s.clean(out.Target)
	for i := range out.Violations {
		out.Violations[i] = s.clean(out.Violations[i])
	}
	if ic := out.Identity; ic != nil {
		ic.Message = s.clean(ic.Message)
		for i := range ic.Identities {
			e := &ic.Identities[i]
			e.Message, e.Expected, e.Actual = s.clean(e.Message), s.clean(e.Expected), s.clean(e.Actual)
		}
	}
	for i := range out.Drivers {
		d := &out.Drivers[i]
		d.Stderr = s.clean(d.Stderr)
		for j := range d.Proofs {
			d.Proofs[j].Detail = s.clean(d.Proofs[j].Detail)
		}
	}
	for i := range out.Tables {
		r.scrubAppLogs(out.Tables[i].AppLogs)
		s.scrubApproved(out.Tables[i].ApprovedLog)
	}
	for i := range out.Scenarios {
		out.Scenarios[i].Message = s.clean(out.Scenarios[i].Message)
		r.scrubAppLogs(out.Scenarios[i].AppLogs)
		s.scrubApproved(out.Scenarios[i].Transcript)
		s.scrubApproved(out.Scenarios[i].ApprovedLog)
		for j := range out.Scenarios[i].Handles {
			hr := &out.Scenarios[i].Handles[j]
			hr.Handle, hr.Message = s.clean(hr.Handle), s.clean(hr.Message)
		}
		for j := range out.Scenarios[i].Steps {
			r.scrubStep(&out.Scenarios[i].Steps[j])
		}
		for _, list := range [][]StepResult{out.Scenarios[i].LeftStateBehind, out.Scenarios[i].InvariantErrors, out.Scenarios[i].FailedInvariants} {
			for j := range list {
				r.scrubStep(&list[j])
			}
		}
	}
	for j := range out.DirtyStart {
		r.scrubStep(&out.DirtyStart[j])
	}
	for i := range out.Fixtures {
		fr := &out.Fixtures[i]
		fr.Message = s.clean(fr.Message)
		for j := range fr.Steps {
			r.scrubStep(&fr.Steps[j])
		}
		for j := range fr.Refreshes {
			fr.Refreshes[j].Message = s.clean(fr.Refreshes[j].Message)
			for k := range fr.Refreshes[j].Steps {
				r.scrubStep(&fr.Refreshes[j].Steps[k])
			}
		}
	}
}

func (r *Runner) scrubStep(st *StepResult) {
	s := r.scrub.with(st.local)
	st.Message = s.clean(st.Message)
	if st.Action != nil {
		st.Action.Summary = s.clean(st.Action.Summary)
	}
	for i := range st.Repetitions {
		st.Repetitions[i].Message = s.clean(st.Repetitions[i].Message)
		st.Repetitions[i].Summary = s.clean(st.Repetitions[i].Summary)
	}
	if st.Evidence != nil {
		st.Evidence.RequestExcerpt = s.excerpt(st.Evidence.RequestExcerpt)
		st.Evidence.ResponseExcerpt = s.excerpt(st.Evidence.ResponseExcerpt)
	}
	scrubAssertions(s, st.Assertions)
	for i := range st.Implied {
		st.Implied[i].Problem = s.clean(st.Implied[i].Problem)
		scrubAssertions(s, st.Implied[i].Assertions)
	}
}

func (r *Runner) failure(sc ScenarioResult) *ScenarioResult {
	if sc.Result != Fail && sc.Result != Error {
		return nil
	}
	bare := ScenarioResult{ID: sc.ID, Result: sc.Result, Reason: sc.Reason, FirstFailure: sc.FirstFailure}
	for _, st := range sc.Steps {
		if st.Result == Fail || st.Result == Error {
			bare.Steps = append(bare.Steps, StepResult{ID: st.ID, Phase: st.Phase, Case: st.Case, Result: st.Result, Reason: st.Reason, Cause: st.Cause, Message: r.scrub.with(st.local).clean(claimOnly(st))})
		}
	}
	if sc.AppLogs != nil {
		bare.AppLogs = &AppLogResult{Result: sc.AppLogs.Result, Message: valuesLater}
	}
	bare.Transcript, bare.ApprovedLog = resultOnly(sc.Transcript), resultOnly(sc.ApprovedLog)
	if len(bare.Steps) == 0 && bare.AppLogs == nil && bare.Transcript == nil && bare.ApprovedLog == nil {
		bare.Message = valuesLater
	}
	return &bare
}

const valuesLater = "the end of the run says why"

func claimOnly(st StepResult) string {
	i := slices.IndexFunc(st.Assertions, func(a Assertion) bool { return a.Result != Pass })
	if i < 0 || st.Assertions[i].Kind == KindSecretScan {
		return st.Reason
	}
	a := st.Assertions[i]
	target := a.Target
	for _, valueAfter := range []string{"[?", " capture "} {
		if shown, _, holds := strings.Cut(target, valueAfter); holds {
			target = shown + "…"
		}
	}
	claim := strings.TrimSpace(a.Kind + " " + target)
	if a.Claim != nil {
		claim += fmt.Sprintf(" claim[%d]", *a.Claim)
	}
	return claim
}

func resultOnly(tr *TranscriptResult) *TranscriptResult {
	if tr == nil {
		return nil
	}
	return &TranscriptResult{Result: tr.Result, Message: valuesLater}
}

func scrubAssertions(s *scrubber, as []Assertion) {
	for k := range as {
		a := &as[k]
		if a.explain != nil && a.Result != Pass {
			a.Differences = a.explain(s)
		}
		a.explain = nil
		for i := range a.Differences {
			a.Differences[i] = s.clean(a.Differences[i])
		}
		if a.Result == Pass {
			a.Secrets, a.Redacted = nil, nil
		} else {
			a.Secrets = addFound(a.Secrets, s.holds(a.Expected, a.Actual, a.Response))
			for i := range a.Redacted {
				a.Redacted[i] = s.clean(a.Redacted[i])
			}
		}
		a.Expected, a.Actual, a.Message, a.Target = s.walk(a.Expected), s.walk(a.Actual), s.clean(a.Message), s.clean(a.Target)
		if a.Response != "" {
			a.Response = s.response(a.Response, a.responseBytes)
		}
	}
}

func (s *scrubber) response(t string, whole int) string {
	var ends []int
	if len(t) < whole {
		ends = []int{len(t)}
	}
	shown := s.cleanCuts(t, nil, ends)
	if ends == nil && len(shown) <= defaultExcerpt {
		return shown
	}
	return runlog.CutOf(shown, defaultExcerpt, whole-len(t)+len(shown))
}

var driverCut = regexp.MustCompile(`(?:\n|… )\[([0-9]+) more bytes\]`)

func (s *scrubber) excerpt(t string) string {
	whole, cut := len(t), false
	for _, m := range driverCut.FindAllStringSubmatch(t, -1) {
		if more, err := strconv.Atoi(m[1]); err == nil {
			whole, cut = whole-len(m[0])+more, true
		}
	}
	shown := s.cleanCut(t)
	switch {
	case len(shown) <= defaultExcerpt:
		return shown
	case cut:
		return runlog.CutOf(shown, defaultExcerpt, whole-len(t)+len(shown))
	}
	return runlog.CutOfUnknown(shown, defaultExcerpt)
}

func (s *scrubber) scrubApproved(tr *TranscriptResult) {
	if tr == nil {
		return
	}
	tr.Message = s.clean(tr.Message)
	for j := range tr.Diff {
		tr.Diff[j] = s.clean(tr.Diff[j])
	}
}

func (r *Runner) scrubAppLogs(al *AppLogResult) {
	if al == nil {
		return
	}
	s := r.scrub
	al.Message, al.Note = s.clean(al.Message), s.clean(al.Note)
	al.FirstUnparsed = runlog.Cut(s.cleanLogText(al.FirstUnparsed), defaultExcerpt)
	al.UnmappedLevel, al.FirstUnmapped = runlog.Cut(s.clean(al.UnmappedLevel), defaultExcerpt), runlog.Cut(s.cleanLogText(al.FirstUnmapped), defaultExcerpt)
	for i := range al.Unexpected {
		l := &al.Unexpected[i]
		l.Level, l.Time = runlog.Cut(s.clean(l.Level), defaultExcerpt), runlog.Cut(s.cleanLogText(l.Time), defaultExcerpt)
		l.Message, l.Line = runlog.Cut(s.cleanLogText(l.Message), defaultExcerpt), runlog.Cut(s.cleanLogText(l.Line), defaultExcerpt)
	}
	for i := range al.Expected {
		e := &al.Expected[i]
		e.Message = s.walk(e.Message)
	}
}

func (r *Runner) signed(with any, vars expr.Vars) (expr.Vars, error) {
	out, sigs, err := vars.Signed(with)
	for _, s := range sigs {
		r.scrub.add(s)
	}
	return out, err
}
