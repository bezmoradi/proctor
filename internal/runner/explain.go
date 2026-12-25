package runner

import (
	"fmt"
	"maps"
	"regexp"
	"regexp/syntax"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/expr"
)

const (
	maxDifferences  = 10
	maxCollected    = 1000
	diffValueBytes  = 100
	stopContext     = 40
	longText        = 80
	maxMultisetWork = 4_000_000
	maxPatternWork  = 50_000_000
)

type explainer func(s *scrubber) []string

type difference struct {
	format string
	values []any
}

func (r *Runner) hiddenTarget(target string, red []string) bool {
	return r.listedPath(target, red) || r.sensitiveTarget(target)
}

func (r *Runner) explainEqual(target string, want, got any, red []string, fact any) explainer {
	if r.hiddenTarget(target, red) {
		return nil
	}
	return withElsewhere(r.explainValues(target, want, got, red), r.elsewhere(target, want, red, fact))
}

func (r *Runner) explainValues(target string, want, got any, red []string) explainer {
	wt, wantText := want.(string)
	gt, gotText := got.(string)
	if wantText && gotText {
		if len(wt) < longText && len(gt) < longText && !strings.Contains(wt+gt, "\n") {
			return nil
		}
		return func(s *scrubber) []string { return []string{textDifference(s, wt, gt)} }
	}
	_, wantList := want.([]any)
	_, wantObj := want.(map[string]any)
	if !wantList && !wantObj {
		return nil
	}
	return func(s *scrubber) []string {
		var out diffs
		r.differ(r.newRedactPath(target), want, got, red, &out)
		return out.render(s)
	}
}

func withElsewhere(e explainer, line explainer) explainer {
	switch {
	case line == nil:
		return e
	case e == nil:
		return line
	}
	return func(s *scrubber) []string { return append(line(s), e(s)...) }
}

const maxElsewhere = 3

var literalIndex = regexp.MustCompile(`\[[0-9]+\]`)

func (r *Runner) elsewhere(target string, want any, red []string, fact any) explainer {
	for _, at := range slices.Backward(literalIndex.FindAllStringIndex(target, -1)) {
		prefix, here, suffix := target[:at[0]], target[at[0]:at[1]], target[at[1]:]
		lp, err := expr.ParseQuery(prefix)
		if err != nil {
			continue
		}
		list, isList := lp.Lookup(fact).Value.([]any)
		if !isList {
			continue
		}
		var hits []string
		for i := range min(len(list), maxCollected) {
			cand := fmt.Sprintf("%s[%d]%s", prefix, i, suffix)
			if fmt.Sprintf("[%d]", i) == here || r.hiddenTarget(cand, red) {
				continue
			}
			cp, err := expr.ParseQuery(cand)
			if err != nil {
				continue
			}
			if sel := cp.Lookup(fact); sel.Found && expr.Equal(want, sel.Value) {
				hits = append(hits, cand)
			}
		}
		if len(hits) == 0 {
			continue
		}
		where := strings.Join(hits[:min(len(hits), maxElsewhere)], ", ")
		if len(hits) > maxElsewhere {
			where += fmt.Sprintf(" and %d more", len(hits)-maxElsewhere)
		}
		key, keyed := strings.CutPrefix(suffix, ".")
		return func(s *scrubber) []string {
			claim := "claim the element with any on " + prefix + " instead of a fixed index"
			if keyed && key != "" {
				claim = "claim the element instead with any: { " + prefix + ": { " + key + ": " + ShortValue(s.walk(want), diffValueBytes) + " } }"
			}
			return []string{s.clean(target + ": the expected value is at " + where + ", another element of the list " + prefix + "; if the step doesn't check the list's order, " + claim)}
		}
	}
	return nil
}

func (r *Runner) explainUnordered(target string, want, got []any, red []string) explainer {
	if r.hiddenTarget(target, red) {
		return nil
	}
	return func(s *scrubber) []string {
		var out diffs
		r.listItems(r.newRedactPath(target), want, got, red, &out)
		return out.render(s)
	}
}

func (r *Runner) differ(p redactPath, want, got any, red []string, out *diffs) {
	if expr.Equal(want, got) {
		return
	}
	add := func(format string, values ...any) {
		out.add(difference{format: p.canonical + ": " + format, values: values})
	}
	if out.full() {
		return
	}
	if r.listedAt(p, red) {
		add("expected %s, got %s", redacted, redacted)
		return
	}
	switch w := want.(type) {
	case map[string]any:
		g, isObj := got.(map[string]any)
		if !isObj {
			add("expected an object, got %s", r.redactAt(p, got, red))
			return
		}
		keys := slices.Sorted(maps.Keys(w))
		for _, k := range slices.Sorted(maps.Keys(g)) {
			if _, has := w[k]; !has {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			at := p.child(k)
			wv, inWant := w[k]
			gv, inGot := g[k]
			switch {
			case !inGot:
				out.add(difference{format: at.canonical + ": missing; expected %s", values: []any{r.redactAt(at, wv, red)}})
			case !inWant:
				out.add(difference{format: at.canonical + ": not expected; got %s", values: []any{r.redactAt(at, gv, red)}})
			default:
				r.differ(at, wv, gv, red, out)
			}
		}
	case []any:
		g, isList := got.([]any)
		if !isList {
			add("expected a list, got %s", r.redactAt(p, got, red))
			return
		}
		if len(w) == len(g) && (len(w)*len(g) > maxMultisetWork || !expr.SameMultiset(w, g)) {
			for i := range w {
				r.differ(p.index(i), w[i], g[i], red, out)
			}
			return
		}
		r.listItems(p, w, g, red, out)
	default:
		add("expected %s, got %s", r.redactAt(p, want, red), r.redactAt(p, got, red))
	}
}

func (r *Runner) listItems(p redactPath, want, got []any, red []string, out *diffs) {
	if len(want)*len(got) > maxMultisetWork {
		out.add(difference{format: fmt.Sprintf("%s: expected %s, got %d; the lists are too long to pair their elements", p.canonical, plural.Count(len(want), "element"), len(got))})
		return
	}
	used := make([]bool, len(got))
	var missing []int
	for i, w := range want {
		found := false
		for j, g := range got {
			if !used[j] && expr.Equal(w, g) {
				used[j], found = true, true
				break
			}
		}
		if !found {
			missing = append(missing, i)
		}
	}
	var extra []int
	for j := range got {
		if !used[j] {
			extra = append(extra, j)
		}
	}
	if len(missing)+len(extra) == 0 {
		for i := range want {
			if !expr.Equal(want[i], got[i]) {
				out.add(difference{format: fmt.Sprintf("%s: the same elements in another order; first at [%d]: expected %%s, got %%s", p.canonical, i), values: []any{r.redactAt(p.index(i), want[i], red), r.redactAt(p.index(i), got[i], red)}})
				return
			}
		}
		return
	}
	if len(want) != len(got) {
		out.add(difference{format: fmt.Sprintf("%s: expected %s, got %d", p.canonical, plural.Count(len(want), "element"), len(got))})
	}
	for _, i := range missing {
		out.add(difference{format: fmt.Sprintf("%s: missing %%s (expected element [%d])", p.canonical, i), values: []any{r.redactAt(p.index(i), want[i], red)}})
	}
	for _, j := range extra {
		out.add(difference{format: fmt.Sprintf("%s: not expected %%s (element [%d])", p.canonical, j), values: []any{r.redactAt(p.index(j), got[j], red)}})
	}
}

type diffs struct {
	list   []difference
	capped bool
}

func (d *diffs) full() bool { return len(d.list) >= maxCollected }

func (d *diffs) add(e difference) {
	if d.full() {
		d.capped = true
		return
	}
	d.list = append(d.list, e)
}

func (d *diffs) render(s *scrubber) []string {
	out := make([]string, 0, min(len(d.list), maxDifferences+1))
	for i, e := range d.list {
		if i == maxDifferences {
			more := "and " + plural.Count(len(d.list)-maxDifferences, "other difference")
			if d.capped {
				more = "and more than " + plural.Count(len(d.list)-maxDifferences, "other difference")
			}
			out = append(out, more)
			break
		}
		vals := make([]any, len(e.values))
		for k, v := range e.values {
			vals[k] = s.clean(ShortValue(s.walk(v), diffValueBytes))
		}
		out = append(out, s.clean(fmt.Sprintf(e.format, vals...)))
	}
	return out
}

func ShortValue(v any, limit int) string {
	if t, isText := v.(string); isText && len(t) > limit {
		n := limit
		for n > 0 && !utf8.RuneStart(t[n]) {
			n--
		}
		return fmt.Sprintf("%s… (%d bytes)", CompactJSON(t[:n]), len(t))
	}
	t := CompactJSON(v)
	if len(t) <= limit {
		return t
	}
	n := limit
	for n > 0 && !utf8.RuneStart(t[n]) {
		n--
	}
	return fmt.Sprintf("%s… (%d bytes of JSON)", t[:n], len(t))
}

func (r *Runner) explainPattern(target string, re *regexp.Regexp, source, text string, red []string) explainer {
	if r.hiddenTarget(target, red) {
		return nil
	}
	return func(s *scrubber) []string {
		if s.clean(source) != source {
			return []string{"the pattern holds a hidden value, so where it stops matching isn't shown: it would tell how much of the hidden value the text holds"}
		}
		if gap, ok := patternGap(re, text); ok {
			return []string{gapDifference(s, text, gap)}
		}
		if rc, ok := patternReach(re, text); ok {
			return []string{reachDifference(s, text, rc)}
		}
		at, ok := patternStop(re, text)
		if !ok {
			return nil
		}
		return []string{patternDifference(s, text, at)}
	}
}

type reach struct {
	from, to int
	lineOnly bool
}

func reachDifference(s *scrubber, text string, rc reach) string {
	const rest = "the rest of the pattern, after its leading .*,"
	switch {
	case rc.to == rc.from && rc.lineOnly && strings.Contains(text, "\n"):
		return rest + " starts nowhere in the text's first line, and the .* can't cross a line break without (?s)"
	case rc.to == rc.from:
		return rest + " starts nowhere in the text"
	}
	from, fromInside := s.outside(text, rc.from)
	if fromInside {
		return rest + " gets furthest from inside a hidden value, so where isn't shown: it would tell how the hidden value ends"
	}
	if rc.to >= len(text) {
		return fmt.Sprintf("%s matches from %s to the text's end, %s, and expects more after %s", rest, position(text, from), plural.Count(len(text), "byte"), s.window(text, len(text), -stopContext))
	}
	to, toInside := s.outside(text, rc.to)
	end := "to"
	if toInside {
		end = "to a hidden value that starts at"
	}
	return fmt.Sprintf("%s gets furthest from %s %s %s%s, at %s", rest, position(text, from), end, position(text, to), s.after(text, to), s.window(text, to, stopContext))
}

func patternReach(re *regexp.Regexp, text string) (reach, bool) {
	parsed, err := syntax.Parse(re.String(), syntax.Perl)
	if err != nil {
		return reach{}, false
	}
	parsed = parsed.Simplify()
	if parsed.Op != syntax.OpConcat || len(parsed.Sub) < 3 || parsed.Sub[0].Op != syntax.OpBeginText {
		return reach{}, false
	}
	lead := parsed.Sub[1]
	if lead.Op != syntax.OpStar || lead.Sub[0].Op != syntax.OpAnyChar && lead.Sub[0].Op != syntax.OpAnyCharNotNL {
		return reach{}, false
	}
	prog, err := syntax.Compile(&syntax.Regexp{Op: syntax.OpConcat, Sub: parsed.Sub[2:]})
	if err != nil {
		return reach{}, false
	}
	m := &patternVM{prog: prog, seen: make([]int, len(prog.Inst))}
	starts, nextStarts := make([]int, len(prog.Inst)), make([]int, len(prog.Inst))
	carry := func(list []uint32, pc uint32, flag syntax.EmptyOp, start int, into []int) []uint32 {
		n := len(list)
		list = m.add(list, pc, flag)
		for _, q := range list[n:] {
			into[q] = start
		}
		return list
	}
	best := reach{lineOnly: lead.Sub[0].Op == syntax.OpAnyCharNotNL}
	first := rune(-1)
	if len(text) > 0 {
		first, _ = utf8.DecodeRuneInString(text)
	}
	list := carry(nil, uint32(prog.Start), syntax.EmptyOpContext(-1, first), 0, starts)
	open, work := true, 0
	for i := 0; i < len(text); {
		r, w := utf8.DecodeRuneInString(text[i:])
		after := rune(-1)
		if i+w < len(text) {
			after, _ = utf8.DecodeRuneInString(text[i+w:])
		}
		flag := syntax.EmptyOpContext(r, after)
		m.stamp++
		var next []uint32
		for _, pc := range list {
			if work++; work > maxPatternWork {
				return reach{}, false
			}
			if inst := &prog.Inst[pc]; takes(inst, r) {
				if i+w-starts[pc] > best.to-best.from {
					best.from, best.to = starts[pc], i+w
				}
				next = carry(next, inst.Out, flag, starts[pc], nextStarts)
			}
		}
		i += w
		open = open && (!best.lineOnly || r != '\n')
		if open {
			next = carry(next, uint32(prog.Start), flag, i, nextStarts)
		}
		list, starts, nextStarts = next, nextStarts, starts
	}
	return best, true
}

type gap struct {
	literal  string
	anyCase  bool
	run      string
	from     int
	lineOnly bool
}

func gapDifference(s *scrubber, text string, g gap) string {
	from, inside := s.outside(text, g.from)
	what := CompactJSON(g.literal)
	if g.anyCase {
		what += " (in any letter case)"
	}
	past := fmt.Sprintf("past %s%s, where what comes before that %s can first end", position(text, from), s.after(text, from), g.run)
	switch {
	case inside:
		past = fmt.Sprintf("past a hidden value that starts at %s, where what comes before that %s can first end", position(text, from), g.run)
	case from == 0:
		past = "anywhere"
	}
	if g.lineOnly && from == 0 {
		return fmt.Sprintf("the pattern needs %s after a %s, and the text holds it only on a later line, which %s can't reach without (?s)", what, g.run, g.run)
	}
	if g.lineOnly {
		return fmt.Sprintf("the pattern needs %s after a %s, and the text holds it only on a later line, which %s can't reach without (?s), %s", what, g.run, g.run, past)
	}
	return fmt.Sprintf("the pattern needs %s after a %s, and the text doesn't hold it %s", what, g.run, past)
}

func anyRun(re *syntax.Regexp) bool {
	return (re.Op == syntax.OpStar || re.Op == syntax.OpPlus) && (re.Sub[0].Op == syntax.OpAnyChar || re.Sub[0].Op == syntax.OpAnyCharNotNL)
}

func pieces(re *syntax.Regexp) []*syntax.Regexp {
	if re.Op != syntax.OpCapture && re.Op != syntax.OpConcat {
		return []*syntax.Regexp{re}
	}
	var out []*syntax.Regexp
	for _, sub := range re.Sub {
		out = append(out, pieces(sub)...)
	}
	return out
}

func patternGap(re *regexp.Regexp, text string) (gap, bool) {
	parsed, err := syntax.Parse(re.String(), syntax.Perl)
	if err != nil {
		return gap{}, false
	}
	all := pieces(parsed.Simplify())
	if len(all) < 2 || all[0].Op != syntax.OpBeginText {
		return gap{}, false
	}
	work := 0
	failing := sort.Search(len(all), func(n int) bool {
		_, reached := earliestEnd(all[:n+1], text, &work)
		return !reached
	})
	if work > maxPatternWork || failing == len(all) || all[failing].Op != syntax.OpLiteral {
		return gap{}, false
	}
	run := failing - 1
	for run > 1 && !anyRun(all[run]) {
		run--
	}
	if run <= 1 {
		return gap{}, false
	}
	from, reached := earliestEnd(all[:run], text, &work)
	literal, err := regexp.Compile(all[failing].String())
	if err != nil || !reached || work > maxPatternWork {
		return gap{}, false
	}
	g := gap{literal: string(all[failing].Rune), anyCase: all[failing].Flags&syntax.FoldCase != 0, run: ".*", from: from}
	if all[run].Op == syntax.OpPlus {
		g.run = ".+"
	}
	if at := literal.FindStringIndex(text[from:]); at != nil {
		g.lineOnly = run == failing-1 && all[run].Sub[0].Op == syntax.OpAnyCharNotNL && strings.Contains(text[from:from+at[0]], "\n")
		return g, g.lineOnly
	}
	return g, true
}

func earliestEnd(part []*syntax.Regexp, text string, work *int) (int, bool) {
	prog, err := syntax.Compile(&syntax.Regexp{Op: syntax.OpConcat, Sub: part})
	if err != nil {
		*work = maxPatternWork + 1
		return 0, false
	}
	m := &patternVM{prog: prog, seen: make([]int, len(prog.Inst))}
	before, list := rune(-1), []uint32{uint32(prog.Start)}
	for i := 0; ; {
		r, w := rune(-1), 0
		if i < len(text) {
			r, w = utf8.DecodeRuneInString(text[i:])
		}
		flag := syntax.EmptyOpContext(before, r)
		m.stamp++
		var now []uint32
		for _, pc := range list {
			now = m.add(now, pc, flag)
		}
		if m.matched == m.stamp {
			return i, true
		}
		if w == 0 || len(now) == 0 {
			return 0, false
		}
		list = list[:0]
		for _, pc := range now {
			if *work++; *work > maxPatternWork {
				return 0, false
			}
			if inst := &prog.Inst[pc]; takes(inst, r) {
				list = append(list, inst.Out)
			}
		}
		before = r
		i += w
	}
}

func patternDifference(s *scrubber, text string, at int) string {
	switch {
	case text == "":
		return "the text is empty, and the pattern needs at least one character"
	case at >= len(text):
		return fmt.Sprintf("the whole text, %s, matches the start of the pattern, which expects more after %s", plural.Count(len(text), "byte"), s.window(text, at, -stopContext))
	}
	at, inside := s.outside(text, at)
	what := "the pattern stops matching at"
	if inside {
		what = "the pattern stops matching in a hidden value that starts at"
	}
	return fmt.Sprintf("%s %s%s, at %s", what, position(text, at), s.after(text, at), s.window(text, at, stopContext))
}

func textDifference(s *scrubber, want, got string) string {
	at := 0
	for at < len(want) && at < len(got) && want[at] == got[at] {
		at++
	}
	for at > 0 && (at < len(want) && !utf8.RuneStart(want[at]) || at < len(got) && !utf8.RuneStart(got[at])) {
		at--
	}
	gotAt, inGot := s.outside(got, at)
	wantAt, inWant := s.outside(want, at)
	at = min(gotAt, wantAt)
	where, before := position(got, at), s.after(got, at)
	hidden := ""
	if inGot || inWant {
		hidden = " in a hidden value"
	}
	switch {
	case at >= len(got):
		return fmt.Sprintf("the text ends at %s%s, where the expected text goes on with %s", where, before, s.window(want, at, stopContext))
	case at >= len(want):
		return fmt.Sprintf("the text goes on past the expected text's end at %s%s, with %s", where, before, s.window(got, at, stopContext))
	}
	return fmt.Sprintf("the texts first differ%s at %s%s: expected %s, got %s", hidden, where, before, s.window(want, at, stopContext), s.window(got, at, stopContext))
}

func position(text string, at int) string {
	line := 1 + strings.Count(text[:at], "\n")
	start := strings.LastIndexByte(text[:at], '\n') + 1
	return fmt.Sprintf("line %d, column %d (byte %d of %d)", line, 1+utf8.RuneCountInString(text[start:at]), at, len(text))
}

func (s *scrubber) after(text string, at int) string {
	if at == 0 {
		return ""
	}
	return ", after " + s.window(text, at, -stopContext)
}

func (s *scrubber) spans(text string, from, to int) [][2]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.spansLocked(text, from, to)
}

func (s *scrubber) spansLocked(text string, from, to int) [][2]int {
	longest := 0
	for _, v := range append(append([]string(nil), s.values...), s.numbers...) {
		longest = max(longest, len(v))
	}
	lo, hi := max(from-longest, 0), min(to+longest, len(text))
	region := text[lo:hi]
	var out [][2]int
	find := func(v string, whole bool) {
		for i := 0; i <= len(region)-len(v); {
			k := strings.Index(region[i:], v)
			if k < 0 {
				break
			}
			if at := lo + i + k; !whole || wholeNumberAt(text, at, at+len(v)) {
				out = append(out, [2]int{at, at + len(v)})
			}
			i += k + 1
		}
	}
	for _, v := range s.values {
		find(v, false)
	}
	for _, v := range s.numbers {
		find(v, true)
	}
	sort.Slice(out, func(i, j int) bool { return out[i][0] < out[j][0] })
	return out
}

func (s *scrubber) outside(text string, at int) (int, bool) {
	inside := false
	for moved := true; moved; {
		moved = false
		for _, sp := range s.spans(text, at, at) {
			if sp[0] < at && at < sp[1] {
				at, inside, moved = sp[0], true, true
			}
		}
	}
	return at, inside
}

func (s *scrubber) window(text string, at, n int) string {
	from, to := at, min(at+n, len(text))
	if n < 0 {
		from, to = max(at+n, 0), at
	}
	for from > 0 && !utf8.RuneStart(text[from]) {
		from--
	}
	for to < len(text) && !utf8.RuneStart(text[to]) {
		to++
	}
	for _, sp := range s.spans(text, from, to) {
		if sp[0] < from && from < sp[1] {
			from = sp[0]
		}
		if sp[0] < to && to < sp[1] {
			to = sp[1]
		}
	}
	out := CompactJSON(s.clean(text[from:to]))
	if n < 0 && from > 0 {
		out = "…" + out
	}
	if n > 0 && to < len(text) {
		out += "…"
	}
	return out
}

func patternStop(re *regexp.Regexp, text string) (int, bool) {
	parsed, err := syntax.Parse(re.String(), syntax.Perl)
	if err != nil {
		return 0, false
	}
	prog, err := syntax.Compile(parsed.Simplify())
	if err != nil {
		return 0, false
	}
	m := &patternVM{prog: prog, seen: make([]int, len(prog.Inst))}
	first := rune(-1)
	if len(text) > 0 {
		first, _ = utf8.DecodeRuneInString(text)
	}
	list := m.add(nil, uint32(prog.Start), syntax.EmptyOpContext(-1, first))
	work := 0
	for i := 0; i < len(text); {
		r, w := utf8.DecodeRuneInString(text[i:])
		after := rune(-1)
		if i+w < len(text) {
			after, _ = utf8.DecodeRuneInString(text[i+w:])
		}
		flag := syntax.EmptyOpContext(r, after)
		m.stamp++
		var next []uint32
		took := false
		for _, pc := range list {
			if work++; work > maxPatternWork {
				return 0, false
			}
			inst := &prog.Inst[pc]
			if takes(inst, r) {
				took = true
				next = m.add(next, inst.Out, flag)
			}
		}
		switch {
		case len(next) == 0 && took:
			return i + w, true
		case len(next) == 0:
			return i, true
		}
		list = next
		i += w
	}
	return len(text), true
}

type patternVM struct {
	prog    *syntax.Prog
	seen    []int
	stamp   int
	matched int
}

func (m *patternVM) add(list []uint32, pc uint32, flag syntax.EmptyOp) []uint32 {
	if m.seen[pc] == m.stamp+1 {
		return list
	}
	m.seen[pc] = m.stamp + 1
	inst := &m.prog.Inst[pc]
	switch inst.Op {
	case syntax.InstAlt, syntax.InstAltMatch:
		list = m.add(list, inst.Out, flag)
		return m.add(list, inst.Arg, flag)
	case syntax.InstCapture, syntax.InstNop:
		return m.add(list, inst.Out, flag)
	case syntax.InstEmptyWidth:
		if syntax.EmptyOp(inst.Arg)&^flag == 0 {
			return m.add(list, inst.Out, flag)
		}
		return list
	case syntax.InstMatch:
		m.matched = m.stamp
		return list
	case syntax.InstFail:
		return list
	}
	return append(list, pc)
}

func takes(inst *syntax.Inst, r rune) bool {
	switch inst.Op {
	case syntax.InstRune:
		return inst.MatchRune(r)
	case syntax.InstRune1:
		return r == inst.Rune[0]
	case syntax.InstRuneAny:
		return true
	case syntax.InstRuneAnyNotNL:
		return r != '\n'
	}
	return false
}
