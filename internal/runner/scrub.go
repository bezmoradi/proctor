package runner

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"proctor/internal/expr"
)

const (
	minScrubbed  = 4
	minInLog     = 8
	plainWordMax = 16
)

type scrubber struct {
	mu      sync.Mutex
	values  []string
	numbers []string
	known   []knownValue
}

type SharedScrub struct{ s *scrubber }

func NewSharedScrub() *SharedScrub { return &SharedScrub{s: &scrubber{}} }

func (sh *SharedScrub) Clean(t string) string { return sh.s.clean(t) }

func (sh *SharedScrub) CleanAlso(t string, values []string) string {
	t = sh.s.clean(t)
	vs := append([]string(nil), values...)
	sort.Slice(vs, func(i, j int) bool { return len(vs[i]) > len(vs[j]) })
	for _, v := range vs {
		if len(v) >= minScrubbed {
			t = strings.ReplaceAll(t, v, redacted)
		}
	}
	return t
}

func SensitiveName(name string) bool {
	name = strings.Trim(name, `'"]`)
	if name == "" || strings.IndexFunc(name, notNameRune) >= 0 {
		return false
	}
	if words := nameWords(name); len(words) > 1 && (describingWords[words[len(words)-1]] || hitWords[words[len(words)-1]] || tokenCount(words)) {
		return false
	}
	lower := strings.ToLower(name)
	for _, w := range sensitiveWords {
		if strings.Contains(lower, w) {
			return true
		}
	}
	return false
}

func notNameRune(c rune) bool {
	return !(c == '_' || c == '-' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z')
}

func nameWords(name string) []string {
	var words []string
	var b strings.Builder
	flush := func() {
		if b.Len() > 0 {
			words = append(words, strings.ToLower(b.String()))
			b.Reset()
		}
	}
	prev := rune(0)
	for _, c := range name {
		switch {
		case c == '_' || c == '-':
			flush()
		case c >= 'A' && c <= 'Z' && prev >= 'a' && prev <= 'z':
			flush()
			b.WriteRune(c)
		default:
			b.WriteRune(c)
		}
		prev = c
	}
	flush()
	return words
}

type knownValue struct {
	value, what string
}

func (s *scrubber) know(v, what string) {
	s.add(v)
	if len(v) < minScrubbed {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, k := range s.known {
		if k.value == v {
			return
		}
	}
	s.known = append(s.known, knownValue{value: v, what: what})
	sort.SliceStable(s.known, func(i, j int) bool { return len(s.known[i].value) > len(s.known[j].value) })
}

func (s *scrubber) leaked(t string) (string, bool) {
	bytes := decoded(t)
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, k := range s.known {
		if strings.Contains(t, k.value) || strings.Contains(bytes, k.value) {
			return k.what, true
		}
	}
	return "", false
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
	s.mu.Lock()
	defer s.mu.Unlock()
	var found []string
	for _, k := range s.known {
		for _, t := range texts {
			if strings.Contains(t, k.value) && !contains(found, k.what) {
				found = append(found, k.what)
				break
			}
		}
	}
	return found
}

func (s *scrubber) inLog(texts ...string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var found []string
	look := func(form string) {
		for _, k := range s.known {
			if len(k.value) >= minInLog && strings.Contains(form, k.value) && !slices.Contains(found, k.what) {
				found = append(found, k.what)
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
				if q = q[1 : len(q)-1]; !contains(forms, q) {
					forms = append(forms, q)
				}
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, f := range forms {
		if !contains(s.values, f) {
			s.values = append(s.values, f)
		}
	}
	sort.Slice(s.values, func(i, j int) bool { return len(s.values[i]) > len(s.values[j]) })
}

func (s *scrubber) addNumber(v string) {
	if len(v) < minScrubbed {
		return
	}
	forms := []string{v}
	if q := regexp.QuoteMeta(v); q != v {
		forms = append(forms, q)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, f := range forms {
		if !contains(s.numbers, f) {
			s.numbers = append(s.numbers, f)
		}
	}
	sort.Slice(s.numbers, func(i, j int) bool { return len(s.numbers[i]) > len(s.numbers[j]) })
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
	if o == nil || o == s {
		return
	}
	o.mu.Lock()
	values, numbers, known := append([]string(nil), o.values...), append([]string(nil), o.numbers...), append([]knownValue(nil), o.known...)
	o.mu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, v := range values {
		if !contains(s.values, v) {
			s.values = append(s.values, v)
		}
	}
	for _, v := range numbers {
		if !contains(s.numbers, v) {
			s.numbers = append(s.numbers, v)
		}
	}
	for _, k := range known {
		if !slices.ContainsFunc(s.known, func(e knownValue) bool { return e.value == k.value }) {
			s.known = append(s.known, k)
		}
	}
	sort.Slice(s.values, func(i, j int) bool { return len(s.values[i]) > len(s.values[j]) })
	sort.Slice(s.numbers, func(i, j int) bool { return len(s.numbers[i]) > len(s.numbers[j]) })
	sort.SliceStable(s.known, func(i, j int) bool { return len(s.known[i].value) > len(s.known[j].value) })
}

func (s *scrubber) with(o *scrubber) *scrubber {
	if o == nil {
		return s
	}
	o.mu.Lock()
	empty := len(o.values) == 0 && len(o.numbers) == 0
	o.mu.Unlock()
	if empty {
		return s
	}
	out := &scrubber{}
	out.absorb(s)
	out.absorb(o)
	return out
}

func (s *scrubber) clean(t string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, v := range s.values {
		t = strings.ReplaceAll(t, v, redacted)
	}
	for _, v := range s.numbers {
		t = replaceWhole(t, v)
	}
	return t
}

const (
	driverCutAtLeast = 1000
	partShown        = 4
)

var afterDriverCut = regexp.MustCompile(`\x{FFFD}?(?:…|\n|"|$)`)

func (s *scrubber) cleanCut(t string) string {
	long := len(t) >= driverCutAtLeast
	t = s.clean(t)
	if !long {
		return t
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var b strings.Builder
	last := 0
	for _, at := range afterDriverCut.FindAllStringIndex(t, -1) {
		if at[0] < last {
			continue
		}
		part := 0
		for _, vs := range [][]string{s.values, s.numbers} {
			for _, v := range vs {
				for n := min(len(v)-1, at[0]-last); n >= partShown && n > part; n-- {
					if strings.HasSuffix(t[last:at[0]], v[:n]) {
						part = n
						break
					}
				}
			}
		}
		if part > 0 {
			b.WriteString(t[last : at[0]-part])
			b.WriteString(redacted)
			last = at[0]
		}
	}
	b.WriteString(t[last:])
	return b.String()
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
		b.WriteString(redacted)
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
		for i := range t {
			out[i] = s.walk(t[i])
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

var sensitiveWords = []string{"password", "secret", "token", "api_key"}

var describingWords = map[string]bool{"type": true, "kind": true, "name": true, "label": true, "count": true, "url": true, "uri": true, "said": true}

var hitWords = map[string]bool{"hits": true, "places": true}

var describingKeys = map[string]bool{"$ref": true, "description": true, "enum": true, "format": true, "length": true, "pattern": true, "title": true}

var countedTokens = map[string]bool{"audio": true, "budget": true, "completion": true, "image": true, "input": true, "max": true, "min": true, "num": true, "output": true, "prediction": true, "prompt": true, "reasoning": true, "text": true, "thinking": true, "total": true}

func tokenCount(words []string) bool {
	n := len(words)
	if n < 2 || words[n-1] != "tokens" || !countedTokens[words[n-2]] {
		return false
	}
	rest := strings.Join(words[:n-1], "_")
	for _, w := range sensitiveWords {
		if strings.Contains(rest, w) {
			return false
		}
	}
	return true
}

func (r *Runner) redactedWhy(c check, a Assertion, elem string, red []string) []string {
	var out []string
	more := 0
	add := func(p redactPath, why string) {
		line := p.canonical + " is hidden because " + why
		switch {
		case contains(out, line):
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
			add(p, r.listedWhy(p, red))
			return
		}
		switch x := v.(type) {
		case string, json.Number, int, int64, uint64, float64:
			if p.sensitive() {
				add(p, r.sensitiveWhy(p))
			}
		case map[string]any:
			for _, k := range sortedKeys(x) {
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
			add(target, r.listedWhy(target, red))
		case r.sensitiveTarget(c.target):
			add(target, r.sensitiveWhy(target))
		}
	case "any", "none", "count":
		if r.listedPath(c.target, red) {
			add(target, r.listedWhy(target, red))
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

func (r *Runner) listedWhy(p redactPath, red []string) string {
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
			if pathUnder(at, q) {
				return fmt.Sprintf("redaction.json_paths lists %s", q)
			}
		}
	}
	return "the operation's redact list names it"
}

func (r *Runner) sensitiveWhy(p redactPath) string {
	for _, part := range strings.FieldsFunc(p.dotted, func(c rune) bool { return c == '.' || c == '[' }) {
		lower := strings.ToLower(part)
		for _, w := range sensitiveWords {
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

func cut(t string, limit int) string {
	if len(t) <= limit {
		return t
	}
	n := limit
	for n > 0 && !utf8.RuneStart(t[n]) {
		n--
	}
	return t[:n] + fmt.Sprintf(" [cut at %d of %d bytes]", n, len(t))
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
		st.Evidence.RequestExcerpt = cut(s.cleanCut(st.Evidence.RequestExcerpt), defaultExcerpt)
		st.Evidence.ResponseExcerpt = cut(s.cleanCut(st.Evidence.ResponseExcerpt), defaultExcerpt)
	}
	scrubAssertions(s, st.Assertions)
	for i := range st.Implied {
		st.Implied[i].Problem = s.clean(st.Implied[i].Problem)
		scrubAssertions(s, st.Implied[i].Assertions)
	}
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
			a.Response = cut(s.clean(a.Response), defaultExcerpt)
		}
	}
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
	al.FirstUnparsed = cut(s.clean(al.FirstUnparsed), defaultExcerpt)
	al.UnmappedLevel, al.FirstUnmapped = cut(s.clean(al.UnmappedLevel), defaultExcerpt), cut(s.clean(al.FirstUnmapped), defaultExcerpt)
	for i := range al.Unexpected {
		l := &al.Unexpected[i]
		l.Level, l.Time = cut(s.clean(l.Level), defaultExcerpt), cut(s.clean(l.Time), defaultExcerpt)
		l.Message, l.Line = cut(s.clean(l.Message), defaultExcerpt), cut(s.clean(l.Line), defaultExcerpt)
	}
	for i := range al.Expected {
		e := &al.Expected[i]
		e.Message = s.walk(e.Message)
	}
}

func normalizeJSON(v any) (any, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var out any
	if err := dec.Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *Runner) signed(with any, vars expr.Vars) (expr.Vars, error) {
	out, sigs, err := vars.Signed(with)
	for _, s := range sigs {
		r.scrub.add(s)
	}
	return out, err
}
