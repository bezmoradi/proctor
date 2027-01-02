package runner

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/plural"
	"github.com/bezmoradi/proctor/protocol/redact"
	"github.com/bezmoradi/proctor/protocol/schema"
	"github.com/bezmoradi/proctor/protocol/secretname"
	"proctor/internal/expr"
	"proctor/internal/model"
	"proctor/internal/runlog"
)

type subCheck struct {
	key  string
	path expr.Path
	perr error
	want any
}

type check struct {
	kind    string
	target  string
	path    expr.Path
	perr    error
	want    any
	subs    []subCheck
	n       int
	claim   *int
	bare    bool
	pattern *regexp.Regexp
	lo, hi  int
	quant   string
}

func newCheck(kind, target string) check {
	c := check{kind: kind, target: target}
	c.path, c.perr = expr.ParseQuery(target)
	return c
}

func (r *Runner) prepare(ex *model.Expect, vars expr.Vars) ([]check, error) {
	checks, err := r.prepareChecks(ex, vars)
	if err != nil {
		return nil, err
	}
	for i := range checks {
		c := &checks[i]
		if c.perr == nil {
			if c.path, err = c.path.Bind(vars); err != nil {
				return nil, fmt.Errorf("%s %s%s: %v", c.kind, c.target, claimLabel(c.claim), err)
			}
		}
		for j := range c.subs {
			if s := &c.subs[j]; s.perr == nil {
				if s.path, err = s.path.Bind(vars); err != nil {
					return nil, fmt.Errorf("%s %s%s: claim key %s: %v", c.kind, c.target, claimLabel(c.claim), s.key, err)
				}
			}
		}
	}
	return checks, nil
}

func (r *Runner) prepareChecks(ex *model.Expect, vars expr.Vars) ([]check, error) {
	if ex == nil {
		return nil, nil
	}
	var out []check
	for _, key := range slices.Sorted(maps.Keys(ex.Equal)) {
		want, err := vars.Value(ex.Equal[key])
		if err != nil {
			return nil, fmt.Errorf("equal %s: %v", key, err)
		}
		c := newCheck("equal", key)
		c.want = want
		out = append(out, c)
	}
	for _, key := range ex.Present {
		out = append(out, newCheck("present", key))
	}
	for _, key := range ex.Absent {
		out = append(out, newCheck("absent", key))
	}
	for _, key := range slices.Sorted(maps.Keys(ex.Keys)) {
		want := make([]string, 0, len(ex.Keys[key]))
		for _, k := range ex.Keys[key] {
			t, err := vars.Text(k, nil)
			if err != nil {
				return nil, fmt.Errorf("keys %s: %v", key, err)
			}
			want = append(want, t)
		}
		sort.Strings(want)
		c := newCheck("keys", key)
		c.want = want
		out = append(out, c)
	}
	for _, key := range slices.Sorted(maps.Keys(ex.Length)) {
		c := newCheck("length", key)
		if err := lengthCheck(&c, ex.Length[key], vars); err != nil {
			return nil, fmt.Errorf("length of %s: %v", key, err)
		}
		out = append(out, c)
	}
	for _, key := range slices.Sorted(maps.Keys(ex.Unordered)) {
		want, err := vars.Value(anyList(ex.Unordered[key]))
		if err != nil {
			return nil, fmt.Errorf("unordered %s: %v", key, err)
		}
		c := newCheck("unordered", key)
		c.want = want
		out = append(out, c)
	}
	for _, kind := range []string{"any", "none"} {
		m := ex.Any
		if kind == "none" {
			m = ex.None
		}
		for _, key := range slices.Sorted(maps.Keys(m)) {
			for i, claim := range m[key].All() {
				c := newCheck(kind, key)
				c.claim = claimIndex(m[key].Multi, i)
				c.bare = m[key].IsBare(i)
				want, err := whereChecks(&c, claim, vars)
				if err != nil {
					return nil, fmt.Errorf("%s %s%s: %v", kind, key, claimLabel(c.claim), err)
				}
				c.want = want
				out = append(out, c)
			}
		}
	}
	for _, key := range slices.Sorted(maps.Keys(ex.Contains)) {
		texts, multi, quant, ok := model.ContainsTexts(ex.Contains[key])
		if !ok {
			return nil, fmt.Errorf("contains %s: the expected text must be text, a list of texts, or { each: ... } or { some: ... } holding one", key)
		}
		for i, text := range texts {
			c := newCheck("contains", key)
			c.claim = claimIndex(multi, i)
			c.quant = quant
			want, err := vars.Text(text, nil)
			if err != nil {
				return nil, fmt.Errorf("contains %s%s: %v", key, claimLabel(c.claim), err)
			}
			if want == "" {
				return nil, fmt.Errorf("contains %s%s: the text is empty, and every text contains it", key, claimLabel(c.claim))
			}
			c.want = want
			out = append(out, c)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(ex.Matches)) {
		text, isText := ex.Matches[key].(string)
		if !isText {
			return nil, fmt.Errorf("matches %s: the pattern must be text", key)
		}
		source, err := vars.Text(text, model.QuoteRef)
		if err != nil {
			return nil, fmt.Errorf("matches %s: %v", key, err)
		}
		re, err := model.CompilePattern(text, source)
		if err != nil {
			return nil, fmt.Errorf("matches %s: %v", key, err)
		}
		c := newCheck("matches", key)
		c.want, c.pattern = source, re
		out = append(out, c)
	}
	for _, b := range []struct {
		kind   string
		bounds map[string]any
	}{{"at_least", ex.AtLeast}, {"at_most", ex.AtMost}} {
		for _, key := range slices.Sorted(maps.Keys(b.bounds)) {
			want, err := vars.Value(b.bounds[key])
			if err != nil {
				return nil, fmt.Errorf("%s %s: %v", b.kind, key, err)
			}
			if _, isNumber := expr.Number(want); !isNumber {
				return nil, fmt.Errorf("%s %s: %s holds %s, which is not a number", b.kind, key, expr.ToText(b.bounds[key]), CompactJSON(want))
			}
			c := newCheck(b.kind, key)
			c.want = want
			out = append(out, c)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(ex.Excludes)) {
		texts, multi, ok := model.Exclusions(ex.Excludes[key])
		if !ok {
			return nil, fmt.Errorf("excludes %s: each entry must be text or { pattern: <RE2 pattern> }, alone or in a list", key)
		}
		for i, text := range texts {
			c := newCheck("excludes", key)
			c.claim = claimIndex(multi, i)
			var escape func(string) string
			if text.Pattern {
				escape = model.QuoteRef
			}
			want, err := vars.Text(text.Text, escape)
			if err != nil {
				return nil, fmt.Errorf("excludes %s%s: %v", key, claimLabel(c.claim), err)
			}
			if want == "" {
				return nil, fmt.Errorf("excludes %s%s: the text is empty, and every text contains it", key, claimLabel(c.claim))
			}
			c.want = model.Exclusion{Text: want, Pattern: text.Pattern}.Value()
			if text.Pattern {
				if c.pattern, err = model.CompileExcluded(text.Text, want); err != nil {
					return nil, fmt.Errorf("excludes %s%s: %v", key, claimLabel(c.claim), err)
				}
			}
			out = append(out, c)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(ex.Differs)) {
		want, err := vars.Value(ex.Differs[key])
		if err != nil {
			return nil, fmt.Errorf("differs %s: %v", key, err)
		}
		c := newCheck("differs", key)
		c.want = want
		out = append(out, c)
	}
	for _, key := range slices.Sorted(maps.Keys(ex.Counts)) {
		for i, cm := range ex.Counts[key].All() {
			c := newCheck("count", key)
			c.claim = claimIndex(ex.Counts[key].Multi, i)
			where, err := whereChecks(&c, cm.Where, vars)
			if err != nil {
				return nil, fmt.Errorf("count %s%s: %v", key, claimLabel(c.claim), err)
			}
			if c.n, err = lengthValue(cm.Is, vars); err != nil {
				return nil, fmt.Errorf("count %s%s: is: %v", key, claimLabel(c.claim), err)
			}
			c.want = map[string]any{"where": where, "is": c.n}
			out = append(out, c)
		}
	}
	slices.SortStableFunc(out, func(a, b check) int { return statusRank(a) - statusRank(b) })
	return out, nil
}

func statusRank(c check) int {
	if c.target == statusPath {
		return 0
	}
	return 1
}

func claimIndex(multi bool, i int) *int {
	if !multi {
		return nil
	}
	return &i
}

func claimLabel(claim *int) string {
	if claim == nil {
		return ""
	}
	return fmt.Sprintf(" claim[%d]", *claim)
}

func whereChecks(c *check, m map[string]any, vars expr.Vars) (map[string]any, error) {
	want := map[string]any{}
	for _, sk := range slices.Sorted(maps.Keys(m)) {
		v, err := vars.Value(m[sk])
		if err != nil {
			return nil, fmt.Errorf("%s: %v", sk, err)
		}
		p, perr := expr.ParseRelativeQuery(sk)
		c.subs = append(c.subs, subCheck{key: sk, path: p, perr: perr, want: v})
		want[sk] = v
	}
	return want, nil
}

func anyList(l []any) any {
	if l == nil {
		return []any{}
	}
	return l
}

func lengthValue(v any, vars expr.Vars) (int, error) {
	x, err := vars.Value(v)
	if err != nil {
		return 0, err
	}
	bad := fmt.Errorf("%s is not a non-negative whole number", expr.ToText(x))
	switch n := x.(type) {
	case int:
		if n < 0 {
			return 0, bad
		}
		return n, nil
	case int64:
		if n < 0 || n > math.MaxInt32 {
			return 0, bad
		}
		return int(n), nil
	case uint64:
		if n > math.MaxInt32 {
			return 0, bad
		}
		return int(n), nil
	case json.Number:
		i, err := strconv.Atoi(n.String())
		if err != nil || i < 0 {
			return 0, bad
		}
		return i, nil
	}
	return 0, bad
}

func lengthCheck(c *check, v any, vars expr.Vars) error {
	bounds, isBounds := v.(map[string]any)
	if !isBounds {
		n, err := lengthValue(v, vars)
		c.want, c.lo, c.hi = n, n, n
		return err
	}
	c.lo, c.hi = 0, -1
	want := map[string]any{}
	for _, k := range slices.Sorted(maps.Keys(bounds)) {
		n, err := lengthValue(bounds[k], vars)
		if err != nil {
			return fmt.Errorf("%s: %v", k, err)
		}
		switch k {
		case model.LengthAtLeast:
			c.lo = n
		case model.LengthAtMost:
			c.hi = n
		default:
			return fmt.Errorf("unknown key %s; a length takes a whole number, or %s and %s", k, model.LengthAtLeast, model.LengthAtMost)
		}
		want[k] = n
	}
	c.want = want
	return nil
}

func lengthText(lo, hi int) string {
	switch {
	case lo == hi:
		return strconv.Itoa(lo)
	case hi < 0:
		return fmt.Sprintf("at least %d", lo)
	case lo == 0:
		return fmt.Sprintf("at most %d", hi)
	}
	return fmt.Sprintf("%d to %d", lo, hi)
}

type missingKey struct {
	key, part string
	whole     bool
	kind      string
}

func keyInNoElement(subs []subCheck, list []any) (missingKey, bool) {
	if len(list) == 0 {
		return missingKey{}, false
	}
	for _, s := range subs {
		element := len(s.path.Segments()) == 0
		found := false
		for _, el := range list {
			if v, ok := s.path.Select(el); ok && (!element || expr.KindOf(v) == expr.KindOf(s.want)) {
				found = true
				break
			}
		}
		switch {
		case found:
		case element:
			return missingKey{key: s.key, kind: expr.KindOf(s.want)}, true
		default:
			return missingPart(s, list), true
		}
	}
	return missingKey{}, false
}

func missingPart(s subCheck, list []any) missingKey {
	n := len(s.path.Segments())
	held := 0
	for _, el := range list {
		for held < n-1 {
			if _, ok := s.path.Prefix(held + 1).Select(el); !ok {
				break
			}
			held++
		}
	}
	return missingKey{key: s.key, part: s.path.Prefix(held + 1).Relative(), whole: held+1 >= n}
}

func vacuousMessage(m missingKey, target string) string {
	if m.kind != "" {
		return fmt.Sprintf("the claimed value is %s, and no element of %s is %s, so the claim can't fail (EXE-11): claim a value of the kind the list holds, or add a claim that some element is %s (any, or count with is above 0)", m.kind, target, m.kind, m.kind)
	}
	head := fmt.Sprintf("claim key %s is in no element of %s; the claim can't fail (EXE-11)", m.key, target)
	if m.whole {
		return head + ": check the key against an element, or add a claim that some element has it (any, or count with is above 0)"
	}
	return fmt.Sprintf("%s: no element has %s. A missing %s isn't read as \"not this value\", since the claim would then pass whenever the elements stop carrying %s; add a claim that some element has it (any, or count with is above 0, on %s), or, if no element should, assert what the elements are instead (for example count them by type)", head, m.part, m.part, m.part, m.key)
}

func unheldReason(m missingKey, target string) string {
	if m.kind != "" {
		return fmt.Sprintf("no element of %s is %s, as the claimed value is (EXE-11)", target, m.kind)
	}
	return fmt.Sprintf("a key of the claim on %s is in no element (EXE-11)", target)
}

func cutTextReason(target, mark string) string {
	return fmt.Sprintf("the text of %s was cut (%s: true)", target, mark)
}

func cutRecordReason(kind, target string) string {
	return fmt.Sprintf("a record the driver cut short (%s: true) could change %s on %s", cutRecordMarkName, kind, target)
}

func leftOutReason(fact any, list string) string {
	unit := "records"
	if isStream(fact) {
		unit = "frames"
	}
	return fmt.Sprintf("the driver left %s out of %s (%s: true)", unit, list, overflowMarkName)
}

func (c check) incomplete(fact any) string {
	segs := c.path.Segments()
	obj, _ := fact.(map[string]any)
	if len(segs) == 0 || segs[0].IsIndex || obj[overflowMarkName] != true {
		return ""
	}
	if _, isList := obj[segs[0].Name].([]any); !isList {
		return ""
	}
	return leftOutReason(fact, expr.Child("$", segs[0].Name))
}

func (c check) inCutRecord(fact any, op protocol.Operation) bool {
	segs := c.path.Segments()
	if !fakeRead(fact, op.Name) || len(segs) < 3 || segs[0].IsIndex || segs[0].Name != entriesName {
		return false
	}
	entry := c.path.Prefix(2).Lookup(fact)
	return entry.Found && isCutRecord(entry.Value)
}

func (c check) missingUnknown(fact any, op protocol.Operation) string {
	segs := c.path.Segments()
	if c.inCutRecord(fact, op) {
		return cutRecordReason(c.kind, c.target)
	}
	if len(segs) > 1 && !c.path.Prefix(2).Lookup(fact).Found {
		return c.incomplete(fact)
	}
	return ""
}

func (c check) anyUnknown(fact any, list []any, op protocol.Operation) string {
	if len(c.path.Segments()) == 1 {
		if why := c.incomplete(fact); why != "" {
			return why
		}
	}
	if c.inCutRecord(fact, op) {
		return cutRecordReason(c.kind, c.target)
	}
	if maybe := c.undecided(fact, list, op); len(maybe) > 0 {
		return c.partCut(maybe)
	}
	return ""
}

func (c check) listsRecords(fact any, op protocol.Operation) bool {
	return fakeRead(fact, op.Name) && len(c.path.Segments()) == 1
}

func (c check) matchUnknown(fact, el any, op protocol.Operation) (string, string) {
	list, app := shapeAt(factShape(op.FactSchema), c.path.Segments())
	if app {
		return "", ""
	}
	item, _ := list.DeclaredItem()
	record := c.listsRecords(fact, op) && isCutRecord(el)
	if record && picksFromCut(c.subs, el, item) {
		return "the claim counts from the end of a list the driver cut short", cutRecordReason(c.kind, c.target)
	}
	if loss, lost := subFilterLoss(c.subs, el, item, record); lost {
		return loss.String(), loss.String()
	}
	if key, cut := cutTextRead(c.subs, el, item); cut {
		why := "the text its " + key + " reads was cut"
		return why, why
	}
	return "", ""
}

func cutTextRead(subs []subCheck, el any, elShape schema.Shape) (string, bool) {
	for _, s := range subs {
		if isCutText(s.path.Segments(), el, elShape) {
			return s.key, true
		}
	}
	return "", false
}

func isCutText(segs []expr.Segment, el any, elShape schema.Shape) bool {
	return expr.FromSegments(segs).Lookup(el).Found && !condKnown(segs, el, elShape)
}

func (c check) undecided(fact any, list []any, op protocol.Operation) []int {
	item, app := shapeAt(factShape(op.FactSchema), c.path.Segments())
	if app {
		return nil
	}
	item, _ = item.DeclaredItem()
	var out []int
	for i, el := range list {
		if couldMatch(c.subs, el, item, c.listsRecords(fact, op) && isCutRecord(el)) {
			out = append(out, i)
		}
	}
	return out
}

func (c check) partCut(elements []int) string {
	return fmt.Sprintf("a part of element [%d] of %s the claim reads was cut", elements[0], c.target)
}

func couldMatch(subs []subCheck, el any, elShape schema.Shape, cutRecord bool) bool {
	unknown := false
	for _, s := range subs {
		got, ok := s.path.Select(el)
		switch {
		case cutRecord && picksFromCut([]subCheck{s}, el, elShape):
			unknown = true
		case losesFilter(s, el, elShape, cutRecord):
			unknown = true
		case !ok && cutRecord:
			unknown = true
		case isCutText(s.path.Segments(), el, elShape):
			kept, _ := got.(string)
			want, isText := s.want.(string)
			if !isText || !strings.HasPrefix(want, kept) {
				return false
			}
			unknown = true
		case ok && expr.Equal(s.want, got):
		default:
			return false
		}
	}
	return unknown
}

func (r *Runner) closest(c check, list []any, red []string) (string, explainer, int) {
	if len(list) == 0 || len(c.subs) == 0 {
		return "", nil, -1
	}
	best, most := 0, -1
	for i, el := range list {
		n := 0
		for _, s := range c.subs {
			if got, ok := s.path.Select(el); ok && expr.Equal(s.want, got) {
				n++
			}
		}
		if n > most {
			best, most = i, n
		}
	}
	var off []subCheck
	var keys []string
	hint := ""
	for _, s := range c.subs {
		got, ok := s.path.Select(list[best])
		if ok && expr.Equal(s.want, got) {
			continue
		}
		off, keys = append(off, s), append(keys, s.key)
		if hint != "" || !ok {
			continue
		}
		switch w := s.want.(type) {
		case map[string]any:
			hint = " (a claimed object is compared whole, as equal compares it, so it must have exactly these keys"
			if names := slices.Sorted(maps.Keys(w)); len(names) > 0 {
				hint += fmt.Sprintf("; to claim one of its keys, give that key's path as the claim key, such as %s", strings.TrimPrefix(expr.Child("$"+whereSuffix(s.key), names[0]), "$."))
			}
			hint += ")"
		case []any:
			hint = " (a claimed list is compared whole, as equal compares it, so it must hold exactly these elements in this order)"
		}
	}
	msg := fmt.Sprintf("; the closest, element [%d], has %d of the %d claimed values and differs at %s%s", best, most, len(c.subs), strings.Join(keys, ", "), hint)
	if len(c.subs) == 1 {
		msg = fmt.Sprintf("; element [%d] differs at %s%s", best, keys[0], hint)
	}
	if r.hiddenTarget(c.target, red) {
		return msg, nil, best
	}
	el, elem := list[best], fmt.Sprintf("%s[%d]", c.target, best)
	return msg, func(sc *scrubber) []string {
		var out diffs
		for _, s := range off {
			if s.path.Query() {
				continue
			}
			p := r.newRedactPath(elem + whereSuffix(s.key))
			got, ok := s.path.Select(el)
			if !ok {
				out.add(difference{format: p.canonical + ": missing; expected %s", values: []any{r.redactAt(p, s.want, red)}})
				continue
			}
			r.differ(p, s.want, got, red, &out)
		}
		return out.render(sc)
	}, best
}

func elementsText(n int, has string) string {
	if n == 0 {
		return "the list is empty"
	}
	if n == 1 {
		return "the 1 element " + map[string]string{"has these values": "doesn't have these values", "is this value": "isn't this value"}[has]
	}
	return fmt.Sprintf("none of the %d elements %s", n, has)
}

func matchesAll(subs []subCheck, el any) bool {
	for _, s := range subs {
		got, ok := s.path.Select(el)
		if !ok || !expr.Equal(s.want, got) {
			return false
		}
	}
	return true
}

const notPresent = "not present in the fact"

func saveTarget(name string, path expr.Path, capture string) string {
	target := name + " = " + path.String()
	if capture != "" {
		target += " capture " + strconv.Quote(capture)
	}
	return target
}

func SaveTarget(name, from, capture string) string {
	path, err := expr.ParseQuery(from)
	if err != nil {
		return ""
	}
	return saveTarget(name, path, capture)
}

func savePath(from string, vars expr.Vars) (expr.Path, error) {
	p, err := expr.ParseQuery(from)
	if err != nil {
		return p, err
	}
	return p.Bind(vars)
}

const absentFilter = "absent with a filter passes only when the one element the filter picks lacks the rest of the path"

func filterMiss(c check, sel expr.Selection) (string, bool) {
	filters := c.path.Filters()
	switch {
	case sel.Found || len(filters) == 0:
		return "", false
	case sel.Miss != nil && c.kind == "absent":
		return "absent can't be judged: " + sel.Miss.Error() + ": " + absentFilter, true
	case sel.Miss != nil:
		return sel.Miss.Error(), true
	case c.kind == "absent" && sel.Reached <= filters[len(filters)-1]:
		return fmt.Sprintf("absent can't be judged: %s is %s, so the filter picks no element: %s", c.path.Prefix(sel.Reached+1).String(), notPresent, absentFilter), true
	}
	return "", false
}

func filterUnjudged(c check, sel expr.Selection, claimed string) string {
	switch {
	case sel.Miss != nil && len(sel.Miss.Matches) > 1:
		return fmt.Sprintf("the filter in %s picks several elements, so which one %s claims can't be told", claimed, c.kind)
	case c.kind == "absent":
		return fmt.Sprintf("the filter in %s picks no element, so absent on it can't be judged", claimed)
	}
	return ""
}

func absentParent(c check, fact any) (string, bool) {
	segs := c.path.Segments()
	if len(segs) < 2 {
		return "", false
	}
	parent := c.path.Prefix(len(segs) - 1)
	sel := parent.Lookup(fact)
	if !sel.Found {
		return fmt.Sprintf("absent can't be judged: %s is %s, so nothing shows that %s is missing from it; absent passes only when the field above the path is there and is %s", parent.String(), notPresent, c.target, parentKind(segs)), true
	}
	_, isObj := sel.Value.(map[string]any)
	_, isList := sel.Value.([]any)
	if last := segs[len(segs)-1]; last.IsIndex && !isList || !last.IsIndex && !isObj {
		return fmt.Sprintf("absent can't be judged: %s is %s, so nothing shows that %s is missing from it; absent passes only when the field above the path is there and is %s", parent.String(), expr.KindOf(sel.Value), c.target, parentKind(segs)), true
	}
	return "", false
}

func likeAbsent(c check, fact any) string {
	segs := c.path.Segments()
	last := segs[len(segs)-1]
	if last.IsIndex || len(segs) < 2 {
		return ""
	}
	parent := c.path.Prefix(len(segs) - 1)
	fields, _ := parent.Lookup(fact).Value.(map[string]any)
	like := schema.Mistyped(last.Name, slices.Sorted(maps.Keys(fields)))
	if like == "" {
		return ""
	}
	return fmt.Sprintf("%s has %s, which is written almost like %s, and absent passes for a mistyped path; if you meant that field, correct the path", parent, like, last.Name)
}

func parentKind(segs []expr.Segment) string {
	if segs[len(segs)-1].IsIndex {
		return "a list"
	}
	return "an object"
}

func textsOnly(list []any) bool {
	for _, el := range list {
		if _, isText := el.(string); !isText {
			return false
		}
	}
	return true
}

func excludedMessage(target, what string, hit expr.ExcludedHit) string {
	where := hit.Path
	if strings.HasPrefix(hit.Path, target+"[") && !strings.ContainsAny(hit.Path[len(target)+1:], ".[") {
		where = "element " + hit.Path[len(target):]
	}
	if hit.Key {
		parent := strings.TrimSuffix(hit.Path, expr.Child("", hit.Text))
		return fmt.Sprintf("a key of %s contains %s at byte %d of %d", parent, what, hit.At, len(hit.Text))
	}
	return fmt.Sprintf("%s contains %s at byte %d of %d", where, what, hit.At, len(hit.Text))
}

func (r *Runner) judge(c check, fact any, op protocol.Operation) Assertion {
	red, claimed := op.Redact, c.target
	a := Assertion{Kind: c.kind, Target: c.target, Claim: c.claim, Result: Pass}
	elem := c.target + "[0]"
	fail := func(msg string) { a.Result, a.Message = Fail, msg }
	if c.perr != nil {
		fail(c.perr.Error())
		return a
	}
	if why, bad := invalidBody(c, fact); bad {
		a.Expected, a.unjudged = c.want, fmt.Sprintf("the response body isn't valid JSON (%s: %s)", invalidMarkName, why)
		fail(fmt.Sprintf("the response body isn't valid JSON (body_invalid: %s), so %s on %s can't be judged (HTTP-10); fix the application so the body it sends as JSON is valid JSON, or claim on its text, which is in $.%s", why, c.kind, c.target, cutTextName))
		return r.redactAssertion(a, c, elem, red)
	}
	sel := c.path.Lookup(fact)
	got, ok := sel.Value, sel.Found
	if ok && c.path.Query() {
		c.target = sel.At.String()
		a.At, elem = c.target, c.target+"[0]"
	}
	if kept, mark, cut := truncatedText(c, fact, got, op.FactSchema); cut {
		a.Expected, a.Present, a.CutAt, a.unjudged = c.want, true, kept, cutTextReason(claimed, mark)
		fail(fmt.Sprintf("%s was cut at %d bytes (%s: true): %s", c.target, kept, mark, cutAdvice(mark, c.kind)))
		return r.redactAssertion(a, c, elem, red)
	}
	if list, why, over := overflowed(c, fact, op.Name); over {
		a.Expected, a.Present, a.Overflow, a.unjudged = c.want, ok, true, leftOutReason(fact, list)
		if isStream(fact) {
			fail(fmt.Sprintf("the driver left frames out of %s (%s: true%s), so %s on %s can't be judged: a frame left out could change it. On a stream that overflowed only any, present and checks on a frame that is there are judged; assert on a shorter stream", list, overflowMarkName, why, c.kind, c.target))
		} else {
			fail(fmt.Sprintf("the driver marked %s incomplete (%s: true%s), so %s on %s can't be judged: a record it left out or cut short could change it. On an incomplete list only any, present and checks on a record that is there are judged; narrow the read so that no such record matches", list, overflowMarkName, why, c.kind, c.target))
		}
		return r.redactAssertion(a, c, elem, red)
	}
	if loss, lost := filterLossIn(c.path, fact, factShape(op.FactSchema), c.recordAt(fact, op)); lost && (c.quant != model.ContainsSome || loss.mark == cutRecordMarkName) {
		a.Expected, a.Present, a.unjudged = c.want, ok, loss.String()
		fail(fmt.Sprintf("%s, so which elements the filter picks, and so %s on %s, can't be judged; %s", loss, c.kind, c.path, filterLossAdvice))
		return r.redactAssertion(a, c, elem, red)
	}
	if why, cut := cutRecord(c, fact, got, op); cut {
		a.Expected, a.Present, a.unjudged = c.want, ok, cutRecordReason(c.kind, claimed)
		fail(why)
		return r.redactAssertion(a, c, elem, red)
	}
	if c.quant != "" {
		return r.judgeEach(c, fact, op, a)
	}
	if !ok && c.kind != "absent" {
		if why := c.missingUnknown(fact, op); why != "" {
			a.Expected, a.unjudged = c.want, why
			fail(fmt.Sprintf("%s is %s, but %s, so %s on it can't be judged", c.target, notPresent, why, c.kind))
			return r.redactAssertion(a, c, elem, red)
		}
	}
	if why, unjudged := filterMiss(c, sel); unjudged {
		if c.kind == "contains" && sel.Miss != nil && len(sel.Miss.Matches) > 1 {
			why += ", or write { each: <text> } to judge every element it picks, or { some: <text> } for one of them"
		}
		if of, _, last := c.path.ElementFilter(); c.kind == "length" && last && sel.Miss != nil && sel.Miss.NotList == "" {
			why += ", or say how many elements match with count on " + of
		}
		a.Expected, a.unjudged = c.want, filterUnjudged(c, sel, claimed)
		fail(why)
		return r.redactAssertion(a, c, elem, red)
	}
	if list, isList := got.([]any); isList {
		a.Elements = new(len(list))
	}
	holds := func() bool { return expr.Decide(c.kind, c.want, got, c.pattern) == expr.Holds }
	switch c.kind {
	case "equal":
		a.Expected = c.want
		if !ok {
			fail(notPresent)
			if !r.hiddenTarget(c.target, red) {
				a.explain = r.elsewhere(c.target, c.want, red, fact)
			}
			break
		}
		a.Present, a.Actual = true, got
		if !holds() {
			fail("value differs")
			a.explain = r.explainEqual(c.target, c.want, got, red, fact)
			if c.target == statusPath {
				a.Response, a.responseBytes = r.responseCause(fact, red)
			}
		}
	case "differs":
		a.Expected = c.want
		if !ok {
			fail(notPresent)
			break
		}
		a.Present, a.Actual = true, got
		if !holds() {
			fail("the value is the one it must differ from")
		}
	case "excludes":
		want, _ := c.want.(string)
		a.Expected = c.want
		if !ok {
			fail(notPresent)
			break
		}
		a.Present = true
		hit, held, found := expr.Excluded(c.target, want, c.pattern, got)
		_, isText := got.(string)
		_, isNumber := got.(json.Number)
		list, isList := got.([]any)
		_, isObj := got.(map[string]any)
		switch {
		case found:
			a.Actual = hit.Value
			what := "the excluded text"
			if c.pattern != nil {
				what = "text the excluded pattern matches,"
			}
			if isText {
				fail(fmt.Sprintf("contains %s at byte %d of %d", what, hit.At, len(hit.Text)))
			} else {
				fail(excludedMessage(c.target, what, hit))
				c.target, a.InnerActual = hit.Path, true
			}
			if c.pattern != nil {
				a.explain = r.explainFound(c.target, hit, red)
			}
		case isList && len(list) == 0:
			a.Actual, a.unjudged = list, fmt.Sprintf("%s is an empty list, so excludes on it can't be judged", claimed)
			fail(fmt.Sprintf("%s is an empty list, so excludes can't be judged: no element could hold the text. Assert that the list has elements too, or that it is empty with length", c.target))
		case held == 0 && (isList || isObj):
			a.Actual, a.unjudged = got, fmt.Sprintf("%s holds no text, key or number, so excludes on it can't be judged", claimed)
			fail(fmt.Sprintf("%s holds no text, key or number, so excludes can't be judged: nothing in it could hold the text. Assert what it holds instead", c.target))
		case held == 0:
			a.Actual = got
			fail(notText("excludes", got))
		case holdsCutRecordPart(got, op.FactSchema, c.path.Segments()):
			a.Actual, a.unjudged = got, fmt.Sprintf("%s holds a part the driver cut, which could hold the text", claimed)
			fail(fmt.Sprintf("%s, so excludes on %s can't be judged; %s", a.unjudged, c.target, cutElementAdvice))
		case isText || isNumber || isList && textsOnly(list):
			a.Actual = got
		}
	case "matches":
		want := c.want.(string)
		a.Expected = want
		text, isText := got.(string)
		num, isNumber := got.(json.Number)
		switch {
		case !ok:
			fail(notPresent)
		case isNumber:
			a.Present, a.Actual = true, num
			if !holds() {
				fail("doesn't match the pattern, which must match the whole number as the fact's JSON writes it")
				a.explain = r.explainPattern(c.target, c.pattern, want, num.String(), red)
			}
		case !isText:
			a.Present, a.Actual = true, got
			fail(notText("matches", got))
		default:
			a.Present, a.Actual = true, text
			if !holds() {
				fail("doesn't match the pattern, which must match the whole text")
				a.explain = r.explainPattern(c.target, c.pattern, want, text, red)
			}
		}
	case "at_least", "at_most":
		a.Expected = c.want
		if !ok {
			fail(notPresent)
			break
		}
		a.Present, a.Actual = true, got
		if !holds() {
			_, isNumber := expr.Number(got)
			switch {
			case !isNumber:
				fail("not a number")
			case c.kind == "at_least":
				fail("below the bound")
			default:
				fail("above the bound")
			}
		}
	case "present":
		if !ok {
			fail(notPresent)
			break
		}
		a.Present = true
	case "absent":
		if ok {
			a.Present, a.Actual = true, got
			fail("present in the fact, expected absent")
		} else if why, unjudged := absentParent(c, fact); unjudged {
			a.unjudged = fmt.Sprintf("the field above %s isn't there as an object or list, so absent on it can't be judged", claimed)
			fail(why)
		} else if !r.hiddenTarget(c.target, red) {
			a.Note = likeAbsent(c, fact)
		}
	case "keys":
		want := c.want.([]string)
		a.Expected = want
		obj, isObj := got.(map[string]any)
		switch {
		case !ok:
			fail(notPresent)
		case !isObj:
			a.Present, a.Actual = true, got
			fail("not an object")
		default:
			have := append([]string{}, slices.Sorted(maps.Keys(obj))...)
			a.Present, a.Actual = true, have
			if !holds() {
				var extra, missing []string
				for _, k := range have {
					if !slices.Contains(want, k) {
						extra = append(extra, k)
					}
				}
				for _, k := range want {
					if _, ok := obj[k]; !ok {
						missing = append(missing, k)
					}
				}
				fail(fmt.Sprintf("unexpected keys %v, missing keys %v", extra, missing))
			}
		}
	case "length":
		a.Expected = c.want
		list, isList := got.([]any)
		switch {
		case !ok:
			fail(notPresent)
		case !isList:
			a.Present, a.Actual = true, got
			fail("not a list")
		default:
			a.Present, a.Actual = true, len(list)
			if expr.DecideLength(c.lo, c.hi, list) != expr.Holds {
				fail(fmt.Sprintf("expected length %s, got %d", lengthText(c.lo, c.hi), len(list)))
			}
		}
	case "unordered":
		want, _ := c.want.([]any)
		a.Expected = want
		list, isList := got.([]any)
		switch {
		case !ok:
			fail(notPresent)
		case !isList:
			a.Present, a.Actual = true, got
			fail("not a list")
		default:
			a.Present, a.Actual = true, list
			if !holds() {
				fail("values differ (order ignored)")
				a.explain = r.explainUnordered(c.target, want, list, red)
			}
		}
	case "contains":
		want := c.want.(string)
		a.Expected = want
		text, isText := got.(string)
		switch {
		case !ok:
			fail(notPresent)
		case !isText:
			a.Present, a.Actual = true, got
			fail(notText("contains", got))
		default:
			a.Present, a.Actual = true, text
			if !holds() {
				fail("doesn't contain the expected text")
				a.explain = r.explainContains(c.target, want, text, red)
			}
		}
	case "count":
		a.Expected = c.want
		for _, s := range c.subs {
			if s.perr != nil {
				fail(fmt.Sprintf("%s: %v", s.key, s.perr))
				return r.redactAssertion(a, c, elem, red)
			}
		}
		list, isList := got.([]any)
		switch {
		case !ok:
			fail(notPresent)
		case !isList:
			a.Present, a.Actual = true, got
			fail("not a list")
		default:
			a.Present = true
			maybe := c.undecided(fact, list, op)
			var at []string
			for i, el := range list {
				if matchesAll(c.subs, el) && !slices.Contains(maybe, i) {
					at = append(at, fmt.Sprintf("[%d]", i))
				}
			}
			a.Actual = len(at)
			matched := elementsText(len(list), "has these values")
			if len(at) > 0 {
				matched = fmt.Sprintf("%d of the %s %s these values: %s", len(at), plural.Count(len(list), "element"), plural.Word(len(at), "has", "have"), strings.Join(at, ", "))
			}
			key, vacuous := keyInNoElement(c.subs, list)
			switch {
			case len(at) <= c.n && c.n <= len(at)+len(maybe) && len(maybe) > 0:
				a.unjudged = c.partCut(maybe)
				fail(fmt.Sprintf("%s, so count on %s can't be judged; %s", a.unjudged, c.target, cutElementAdvice))
			case c.n == 0 && vacuous:
				a.unjudged = unheldReason(key, claimed)
				fail(vacuousMessage(key, c.target))
			case len(at) == c.n:
				a.Message = matched
			default:
				fail(fmt.Sprintf("%s; expected %d", matched, c.n))
			}
		}
	case "any", "none":
		a.Expected = c.want
		for _, s := range c.subs {
			if s.perr != nil {
				fail(fmt.Sprintf("%s: %v", s.key, s.perr))
				return r.redactAssertion(a, c, elem, red)
			}
		}
		list, isList := got.([]any)
		switch {
		case !ok:
			fail(notPresent)
		case !isList:
			a.Present, a.Actual = true, got
			fail("not a list")
		default:
			a.Present = true
			idx, unsure := -1, -1
			var maybe []int
			if c.kind == "none" {
				maybe = c.undecided(fact, list, op)
			}
			why, reason := "", ""
			for i, el := range list {
				if !matchesAll(c.subs, el) {
					continue
				}
				doubt, unjudged := c.matchUnknown(fact, el, op)
				if doubt == "" {
					idx = i
					break
				}
				if unsure < 0 {
					unsure, why, reason = i, doubt, unjudged
				}
			}
			has := "has these values"
			if c.bare {
				has = "is this value"
			}
			switch {
			case c.kind == "any" && idx < 0 && unsure >= 0:
				a.Actual, elem = list[unsure], fmt.Sprintf("%s[%d]", c.target, unsure)
				a.unjudged = reason
				fail(fmt.Sprintf("element [%d] %s in the part the driver kept, but %s, so any on %s can't be judged; %s", unsure, has, why, c.target, cutElementAdvice))
			case c.kind == "any" && idx < 0:
				a.Actual = list
				fail(elementsText(len(list), has))
				if !c.bare {
					why, explain, best := r.closest(c, list, red)
					a.Message += why
					a.explain = explain
					if best >= 0 {
						a.Actual, elem = list[best], fmt.Sprintf("%s[%d]", c.target, best)
					}
				}
				if why := c.anyUnknown(fact, list, op); why != "" {
					a.unjudged = why
					a.Message += fmt.Sprintf("; %s, so an element that has them could be missing here", why)
				}
			case c.kind == "any":
				a.Actual, elem = list[idx], fmt.Sprintf("%s[%d]", c.target, idx)
				a.Message = fmt.Sprintf("element [%d] %s", idx, has)
			case idx >= 0:
				a.Actual, elem = list[idx], fmt.Sprintf("%s[%d]", c.target, idx)
				fail(fmt.Sprintf("element [%d] %s, expected none", idx, has))
			case len(maybe) > 0:
				a.Actual, elem = list[maybe[0]], fmt.Sprintf("%s[%d]", c.target, maybe[0])
				a.unjudged = c.partCut(maybe)
				fail(fmt.Sprintf("%s, so none on %s can't be judged; %s", a.unjudged, c.target, cutElementAdvice))
			default:
				if key, vacuous := keyInNoElement(c.subs, list); vacuous {
					a.Actual, a.unjudged = list, unheldReason(key, claimed)
					fail(vacuousMessage(key, c.target))
				}
			}
		}
	default:
		a.unjudged = fmt.Sprintf("this proctor knows no expectation %q", c.kind)
		fail(a.unjudged + ", so it can't be judged")
	}
	return r.redactAssertion(a, c, elem, red)
}

const (
	statusPath      = "$.status"
	cutTextName     = "body_text"
	cutMarkName     = "body_truncated"
	plainTextName   = "text"
	htmlTextName    = "html"
	cutTextSuffix   = "_text"
	cutMarkSuffix   = "_truncated"
	bodyName        = "body"
	invalidMarkName = "body_invalid"
	responseSlack   = 64 << 10
)

const (
	overflowMarkName = "overflow"
	overflowWhyName  = "overflow_reason"
	countFieldName   = "count"
	closedFieldName  = "closed"
)

var overflowJudged = map[string]bool{"any": true, "present": true}

func isStream(fact any) bool {
	obj, _ := fact.(map[string]any)
	_, has := obj[closedFieldName]
	return has
}

func overflowed(c check, fact any, op string) (string, string, bool) {
	segs := c.path.Segments()
	obj, _ := fact.(map[string]any)
	if len(segs) == 0 || segs[0].IsIndex || obj[overflowMarkName] != true {
		return "", "", false
	}
	name := segs[0].Name
	_, isList := obj[name].([]any)
	if !isList && name != countFieldName {
		return "", "", false
	}
	at := expr.Child("$", name)
	if _, own := obj[op].([]any); !isList && own {
		at = expr.Child("$", op)
	} else if !isList {
		for _, sibling := range slices.Sorted(maps.Keys(obj)) {
			if _, ok := obj[sibling].([]any); ok {
				at = expr.Child("$", sibling)
				break
			}
		}
	}
	why := ""
	if text, isText := obj[overflowWhyName].(string); isText && text != "" {
		why = "; " + text
	}
	switch {
	case len(segs) == 1 && !overflowJudged[c.kind]:
		return at, why, true
	case len(segs) > 1 && isList && segs[1].IsIndex && segs[1].Index < 0:
		return at, why, true
	case len(segs) > 1 && isList && segs[1].Filter != nil && !overflowJudged[c.kind] && c.quant != model.ContainsSome:
		return at, why, true
	case len(segs) > 1 && isList && (c.kind == "absent" || segs[1].Filter != nil):
		if l := c.path.Prefix(2).Lookup(fact); !l.Found && (l.Miss == nil || len(l.Miss.Matches) == 0) {
			return at, why, true
		}
	}
	return "", "", false
}

const (
	cutRecordMarkName = "truncated"
	fakeReadOp        = "received"
	entriesName       = "entries"
	lastSeqName       = "last_seq"
)

var (
	cutRecordUnjudged      = map[string]bool{"none": true, "count": true, "unordered": true, "equal": true, "differs": true, "excludes": true}
	cutRecordUnjudgedBelow = map[string]bool{"absent": true, "none": true, "count": true, "unordered": true}
	cutRecordWholeBelow    = map[string]bool{"equal": true, "differs": true, "excludes": true}
)

func isCutRecord(v any) bool {
	obj, isObj := v.(map[string]any)
	return isObj && obj[cutRecordMarkName] == true
}

func fakeRead(fact any, op string) bool {
	obj, isObj := fact.(map[string]any)
	if !isObj || op != fakeReadOp {
		return false
	}
	_, isList := obj[entriesName].([]any)
	_, hasSeq := obj[lastSeqName]
	return isList && hasSeq
}

func holdsCutPart(v any, sh schema.Shape) bool {
	switch v := v.(type) {
	case map[string]any:
		for k, e := range v {
			if e == true && (k == cutRecordMarkName || strings.HasSuffix(k, cutMarkSuffix)) {
				return true
			}
			if field, declared := sh.Declared(k); declared && field.Any() {
				continue
			}
			if next, _ := sh.Field(k); holdsCutPart(e, next) {
				return true
			}
		}
	case []any:
		item, declared := sh.DeclaredItem()
		if declared && item.Any() {
			return false
		}
		return slices.ContainsFunc(v, func(e any) bool { return holdsCutPart(e, item) })
	}
	return false
}

func factShape(factSchema any) schema.Shape {
	if factSchema == nil {
		return schema.Shape{}
	}
	sh, errs := schema.ShapeOf(factSchema)
	if len(errs) > 0 {
		return schema.Shape{}
	}
	return sh
}

func shapeAt(sh schema.Shape, segs []expr.Segment) (schema.Shape, bool) {
	for _, seg := range segs {
		next, declared := sh.DeclaredItem()
		if !seg.IsIndex && !seg.Wildcard && seg.Filter == nil {
			if next, declared = sh.Declared(seg.Name); !declared {
				next, _ = sh.Field(seg.Name)
			}
		}
		if declared && next.Any() {
			return next, true
		}
		sh = next
	}
	return sh, false
}

func cutRecord(c check, fact, got any, op protocol.Operation) (string, bool) {
	segs := c.path.Segments()
	if !fakeRead(fact, op.Name) || len(segs) == 0 || segs[0].IsIndex || segs[0].Name != entriesName {
		return "", false
	}
	where := ""
	for _, one := range c.perEntry(fact) {
		var cut bool
		if where, cut = cutRecordAt(one, fact, got, op.FactSchema); cut {
			break
		}
	}
	if where == "" {
		return "", false
	}
	return fmt.Sprintf("over the size limit: %s (%s: true), so %s on %s can't be judged: a part that was cut could change it. Where a record was cut, only any, present, length, $.count and checks on what wasn't cut are judged; narrow the read so that no cut record matches", where, cutRecordMarkName, c.kind, c.target), true
}

func (c check) perEntry(fact any) []check {
	segs := c.path.Segments()
	if c.quant == "" || len(segs) < 3 || segs[1].Filter == nil {
		return []check{c}
	}
	picks, _ := c.path.Prefix(2).LookupEach(fact)
	var out []check
	for _, pick := range picks {
		one := c
		one.path = expr.FromSegments(append(slices.Clone(pick.At.Segments()), segs[2:]...))
		out = append(out, one)
	}
	return out
}

func cutRecordAt(c check, fact, got any, factSchema any) (string, bool) {
	segs := c.path.Segments()
	switch {
	case len(segs) == 1 && cutRecordUnjudged[c.kind]:
		list, _ := got.([]any)
		var at []string
		for i, el := range list {
			if isCutRecord(el) {
				at = append(at, fmt.Sprintf("[%d]", i))
			}
		}
		switch len(at) {
		case 0:
		case 1:
			return fmt.Sprintf("element %s of %s is a record the driver cut short", at[0], c.target), true
		default:
			return fmt.Sprintf("elements %s of %s are records the driver cut short", strings.Join(at, ", "), c.target), true
		}
	case len(segs) == 2 && cutRecordUnjudged[c.kind]:
		if isCutRecord(got) {
			return c.target + " is a record the driver cut short", true
		}
	case len(segs) > 2:
		entry := c.path.Prefix(2).Lookup(fact)
		if !entry.Found || !isCutRecord(entry.Value) {
			break
		}
		if cutRecordUnjudgedBelow[c.kind] {
			return fmt.Sprintf("%s, which holds it, is a record the driver cut short", c.path.Prefix(2)), true
		}
		if list, mark, cut := cutList(c.path, 2, fact, factShape(factSchema)); cut && (cutRecordWholeBelow[c.kind] || c.picksPastCut(list)) {
			return fmt.Sprintf("%s is a list the driver cut short (%s: true), in %s, a record the driver cut short", list, mark, c.path.Prefix(2)), true
		}
		if cutRecordWholeBelow[c.kind] && holdsCutRecordPart(got, factSchema, segs) {
			return fmt.Sprintf("%s, which holds it, is a record the driver cut short", c.path.Prefix(2)), true
		}
	}
	return "", false
}

func cutList(p expr.Path, from int, doc any, sh schema.Shape) (expr.Path, string, bool) {
	segs := p.Segments()
	for k := from; k < len(segs); k++ {
		seg := segs[k]
		if seg.IsIndex || seg.Wildcard || seg.Filter != nil {
			continue
		}
		if _, app := shapeAt(sh, segs[:k+1]); app {
			break
		}
		if k+1 < len(segs) && segs[k+1].IsIndex && segs[k+1].Index >= 0 {
			continue
		}
		parent, _ := p.Prefix(k).Lookup(doc).Value.(map[string]any)
		_, isList := parent[seg.Name].([]any)
		mark := seg.Name + cutMarkSuffix
		if isList && parent[mark] == true {
			return p.Prefix(k + 1), mark, true
		}
	}
	return expr.Path{}, "", false
}

func (c check) picksPastCut(list expr.Path) bool {
	segs, at := c.path.Segments(), len(list.Segments())
	switch {
	case at == len(segs):
		return false
	case segs[at].IsIndex:
		return c.kind != "present" || at+1 < len(segs)
	}
	return !overflowJudged[c.kind] && c.quant != model.ContainsSome
}

func pickedUnknown(p expr.Path, fact any, op protocol.Operation) string {
	c := check{kind: "save", target: p.String(), path: p}
	if loss, lost := filterLossIn(p, fact, factShape(op.FactSchema), c.recordAt(fact, op)); lost {
		return loss.String()
	}
	segs := p.Segments()
	if len(segs) > 1 && picksByWhole(segs[1]) {
		if list, _, over := overflowed(c, fact, op.Name); over {
			return leftOutReason(fact, list)
		}
	}
	if !c.inCutRecord(fact, op) {
		return ""
	}
	list, mark, cut := cutList(p, 2, fact, factShape(op.FactSchema))
	if at := len(list.Segments()); !cut || at == len(segs) || !picksByWhole(segs[at]) {
		return ""
	}
	return fmt.Sprintf("the driver cut %s short (%s: true)", list, mark)
}

func picksByWhole(seg expr.Segment) bool {
	return seg.Filter != nil || seg.IsIndex && seg.Index < 0
}

func picksFromCut(subs []subCheck, el any, elShape schema.Shape) bool {
	return slices.ContainsFunc(subs, func(s subCheck) bool {
		list, _, cut := cutList(s.path, 0, el, elShape)
		segs, at := s.path.Segments(), len(list.Segments())
		return cut && at < len(segs) && picksByWhole(segs[at])
	})
}

func holdsCutRecordPart(got, factSchema any, segs []expr.Segment) bool {
	sh, app := shapeAt(factShape(factSchema), segs)
	return !app && holdsCutPart(got, sh)
}

const cutElementAdvice = "claim on what wasn't cut, or narrow the read so that no cut record matches"

const filterLossAdvice = "filter on a field the driver doesn't cut, or narrow the read so that no cut record matches"

type filterLoss struct {
	list, filter, field, mark string
	element                   int
}

func (l filterLoss) String() string {
	how := "was cut"
	if l.mark == cutRecordMarkName {
		how = "is a record the driver cut short"
	}
	return fmt.Sprintf("element [%d] of %s %s (%s: true), and @%s, which the filter %s compares, was cut from it", l.element, l.list, how, l.mark, l.field, l.filter)
}

func (c check) recordAt(fact any, op protocol.Operation) func(list expr.Path, el any) bool {
	segs := c.path.Segments()
	if !fakeRead(fact, op.Name) || len(segs) == 0 || segs[0].IsIndex || segs[0].Name != entriesName {
		return func(expr.Path, any) bool { return false }
	}
	return func(list expr.Path, el any) bool {
		if len(list.Segments()) > 1 {
			el = list.Prefix(2).Lookup(fact).Value
		}
		return isCutRecord(el)
	}
}

func filterLossIn(p expr.Path, doc any, sh schema.Shape, inCutRecord func(list expr.Path, el any) bool) (filterLoss, bool) {
	segs := p.Segments()
	for _, k := range p.Filters() {
		listShape, app := shapeAt(sh, segs[:k])
		if app {
			return filterLoss{}, false
		}
		elShape, _ := listShape.DeclaredItem()
		lists, _ := p.Prefix(k).LookupEach(doc)
		for _, list := range lists {
			elems, _ := list.Value.([]any)
			for i, el := range elems {
				if field, mark, lost := lostToFilter(segs[k].Filter, el, elShape, inCutRecord(list.At, el)); lost {
					return filterLoss{list: list.At.String(), filter: expr.SegmentText(segs[k]), field: field, mark: mark, element: i}, true
				}
			}
		}
	}
	return filterLoss{}, false
}

func subFilterLoss(subs []subCheck, el any, elShape schema.Shape, cutRecord bool) (filterLoss, bool) {
	for _, s := range subs {
		if loss, lost := filterLossIn(s.path, el, elShape, func(expr.Path, any) bool { return cutRecord }); lost {
			return loss, true
		}
	}
	return filterLoss{}, false
}

func losesFilter(s subCheck, el any, elShape schema.Shape, cutRecord bool) bool {
	_, lost := subFilterLoss([]subCheck{s}, el, elShape, cutRecord)
	return lost
}

func lostToFilter(f *expr.Filter, el any, elShape schema.Shape, inCutRecord bool) (string, string, bool) {
	if inCutRecord && isCutRecord(el) {
		for _, cond := range f.Conds {
			if !condKnown(cond.Path, el, elShape) {
				return expr.FromSegments(cond.Path).String()[1:], cutRecordMarkName, true
			}
		}
		return "", "", false
	}
	field, mark := "", ""
	for _, cond := range f.Conds {
		p := expr.FromSegments(cond.Path)
		if m, lost := lostToCond(cond.Path, cond.Value, el, elShape, inCutRecord); lost {
			field, mark = p.String()[1:], m
		} else if got, ok := p.Select(el); !ok || !expr.Equal(cond.Value, got) {
			return "", "", false
		}
	}
	return field, mark, mark != ""
}

func lostToCond(segs []expr.Segment, want, el any, elShape schema.Shape, inCutRecord bool) (string, bool) {
	p := expr.FromSegments(segs)
	at := p.Lookup(el).Reached
	found := at == len(segs)
	if found {
		at--
	}
	if at < 0 || segs[at].IsIndex {
		return "", false
	}
	if _, app := shapeAt(elShape, segs[:at]); app {
		return "", false
	}
	parent, _ := p.Prefix(at).Lookup(el).Value.(map[string]any)
	mark, isText := cutMarkOf(segs[at].Name)
	if !isText {
		mark = segs[at].Name + cutMarkSuffix
	}
	if parent[mark] != true {
		return "", false
	}
	if !found {
		return mark, inCutRecord
	}
	kept, keptText := parent[segs[at].Name].(string)
	text, wantText := want.(string)
	return mark, isText && keptText && wantText && strings.HasPrefix(text, kept)
}

func condKnown(segs []expr.Segment, el any, elShape schema.Shape) bool {
	p := expr.FromSegments(segs)
	l := p.Lookup(el)
	if !l.Found {
		return false
	}
	if _, isText := l.Value.(string); !isText || len(segs) == 0 || segs[len(segs)-1].IsIndex {
		return true
	}
	mark, ok := cutMarkOf(segs[len(segs)-1].Name)
	if !ok {
		return true
	}
	if _, app := shapeAt(elShape, segs[:len(segs)-1]); app {
		return true
	}
	parent, _ := p.Prefix(len(segs) - 1).Select(el)
	obj, _ := parent.(map[string]any)
	return obj[mark] != true
}

func invalidBody(c check, fact any) (string, bool) {
	segs := c.path.Segments()
	if len(segs) == 0 || segs[0].IsIndex || segs[0].Name != bodyName {
		return "", false
	}
	obj, _ := fact.(map[string]any)
	why, has := obj[invalidMarkName]
	if !has {
		return "", false
	}
	text, _ := why.(string)
	return text, true
}

var textMatchers = map[string]bool{"equal": true, "contains": true, "matches": true, "excludes": true, "differs": true}

func truncatedText(c check, fact, got, factSchema any) (int, string, bool) {
	text, isText := got.(string)
	segs := c.path.Segments()
	if !textMatchers[c.kind] || !isText || len(segs) == 0 {
		return 0, "", false
	}
	last := segs[len(segs)-1]
	if last.IsIndex {
		return 0, "", false
	}
	mark, ok := cutMarkOf(last.Name)
	if !ok {
		return 0, "", false
	}
	parent, _ := c.path.Prefix(len(segs) - 1).Select(fact)
	obj, _ := parent.(map[string]any)
	if obj[mark] != true {
		return 0, "", false
	}
	if _, app := shapeAt(factShape(factSchema), segs[:len(segs)-1]); app {
		return 0, "", false
	}
	return len(text), mark, true
}

func cutMarkOf(name string) (string, bool) {
	switch {
	case name == plainTextName || name == htmlTextName:
		return name + cutMarkSuffix, true
	case strings.HasSuffix(name, cutTextSuffix) && len(name) > len(cutTextSuffix):
		return strings.TrimSuffix(name, cutTextSuffix) + cutMarkSuffix, true
	}
	return "", false
}

func cutAdvice(mark, kind string) string {
	if mark == cutMarkName {
		return fmt.Sprintf("the driver keeps only the start of a longer body, so %s can't judge the text after the cut (HTTP-13); assert on a smaller response", kind)
	}
	return fmt.Sprintf("the driver keeps only the start of a longer text, so %s can't judge the text after the cut (HTTP-13); assert on a shorter text", kind)
}

func (r *Runner) responseCause(fact any, red []string) (text string, whole int) {
	obj, _ := fact.(map[string]any)
	if body, isObj := obj["body"].(map[string]any); isObj {
		var parts []string
		for _, k := range []string{"error", "message"} {
			if v, has := body[k]; has {
				parts = append(parts, k+" "+CompactJSON(r.redactValue("$.body."+k, v, red)))
			}
		}
		if len(parts) > 0 {
			text = strings.Join(parts, ", ")
			return text, len(text)
		}
	}
	switch {
	case obj[cutTextName] != nil:
		text, _ = r.redactValue("$."+cutTextName, obj[cutTextName], red).(string)
	case obj["body"] != nil:
		text = CompactJSON(r.redactValue("$.body", obj["body"], red))
	}
	if text == "" {
		return "", 0
	}
	text = "body " + text
	return runlog.Head(text, defaultExcerpt+responseSlack), len(text)
}

func CompactJSON(v any) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return fmt.Sprint(v)
	}
	return strings.TrimSuffix(b.String(), "\n")
}

func (r *Runner) redactAssertion(a Assertion, c check, elem string, red []string) Assertion {
	a.Redacted = r.redactedWhy(c, a, elem, red)
	switch c.kind {
	case "keys":
		switch {
		case r.listedPath(c.target, red):
			if a.Expected != nil {
				a.Expected = redact.Mark
			}
			if a.Actual != nil {
				a.Actual = redact.Mark
			}
		case r.sensitiveTarget(c.target):
			if a.Expected != nil {
				a.Expected = redact.Mark
			}
			if _, names := a.Actual.([]string); names {
				a.Actual = redact.Mark
			} else {
				a.Actual = r.redactValue(c.target, a.Actual, red)
			}
		}
		return a
	case "any", "none":
		if r.listedPath(c.target, red) {
			if a.Expected != nil {
				a.Expected = redact.Mark
			}
			if a.Actual != nil {
				a.Actual = redact.Mark
			}
			return a
		}
		if want, ok := a.Expected.(map[string]any); ok {
			a.Expected = r.redactWhere(c.target, want, red)
			if c.bare {
				a.Expected = a.Expected.(map[string]any)[model.ElementKey]
			}
		}
		if _, isList := a.Actual.([]any); isList {
			elem = c.target
		}
		a.Actual = r.redactValue(elem, a.Actual, red)
		return a
	case "count":
		want, isCount := a.Expected.(map[string]any)
		switch {
		case r.listedPath(c.target, red):
			a.Expected = redact.Mark
		case isCount:
			where, _ := want["where"].(map[string]any)
			a.Expected = map[string]any{"where": r.redactWhere(c.target, where, red), "is": want["is"]}
		}
		if _, isCount := a.Actual.(int); !isCount {
			a.Actual = r.redactValue(c.target, a.Actual, red)
		}
		return a
	case "length":
		if !r.listedPath(c.target, red) {
			if _, isCount := a.Actual.(int); !isCount {
				a.Actual = r.redactValue(c.target, a.Actual, red)
			}
			return a
		}
	}
	if !specTextMatchers[c.kind] {
		a.Expected = r.redactValue(c.target, a.Expected, red)
	}
	a.Actual = r.redactValue(c.target, a.Actual, red)
	return a
}

var specTextMatchers = map[string]bool{"matches": true, "excludes": true, "contains": true}

func (r *Runner) redactWhere(target string, want map[string]any, red []string) map[string]any {
	out := map[string]any{}
	for k, v := range want {
		out[k] = r.redactValue(target+"[0]"+whereSuffix(k), v, red)
	}
	return out
}

func whereSuffix(k string) string {
	if p, err := expr.ParseRelativeQuery(k); err == nil {
		return strings.TrimPrefix(p.String(), "$")
	}
	if after, ok := strings.CutPrefix(k, "$"); ok {
		return after
	}
	return "." + k
}

type redactPath struct {
	canonical, dotted  string
	names, dottedNames pathNameState
	headers            map[string]bool
	parsed, header     bool
}

type pathNameState struct {
	count                             int
	last                              string
	lastSensitive, lastCredential     bool
	sensitiveBefore, credentialBefore bool
}

func (s pathNameState) with(text string) pathNameState {
	for _, name := range pathNames(text) {
		s = s.push(name)
	}
	return s
}

func (s pathNameState) push(name string) pathNameState {
	if s.count > 0 {
		s.sensitiveBefore = s.sensitiveBefore || s.lastSensitive
		s.credentialBefore = s.credentialBefore || s.lastCredential
	}
	s.count++
	s.last = name
	s.lastSensitive = SensitiveName(name)
	s.lastCredential = s.lastSensitive && credentialKey(name)
	return s
}

func (s pathNameState) withField(name string) pathNameState {
	if name == "" || strings.ContainsAny(name, ".[") {
		return s.with("." + name)
	}
	if indexPart(name) {
		return s
	}
	return s.push(name)
}

func (s pathNameState) sensitive() bool {
	switch {
	case s.count == 0:
		return false
	case s.lastSensitive:
		return true
	case describingKey(s.last):
		return false
	}
	return s.sensitiveBefore
}

func (s pathNameState) ownSensitive() bool {
	return s.count > 0 && s.lastSensitive
}

func (s pathNameState) wrapped() bool {
	if s.count < 2 || describingKey(s.last) {
		return false
	}
	return s.credentialBefore
}

func (p redactPath) child(name string) redactPath {
	canonical := expr.Child(p.canonical, name)
	c := redactPath{canonical: canonical, dotted: p.dotted + "." + name, headers: p.headers, dottedNames: p.dottedNames.withField(name)}
	suffix := canonical[len(p.canonical):]
	if p.parsed && strings.HasPrefix(suffix, ".") {
		c.names = p.names.push(name)
		c.parsed, c.header = true, p.header || headerName(name, p.headers)
		return c
	}
	c.names = p.names.with(suffix)
	segs, err := expr.ParsePath("$" + suffix)
	if !p.parsed || err != nil || len(segs.Segments()) != 1 || segs.Segments()[0].IsIndex {
		c.parsed, c.header = parseHeaderKey(canonical, p.headers)
		return c
	}
	c.parsed, c.header = true, p.header || headerName(segs.Segments()[0].Name, p.headers)
	return c
}

func (p redactPath) index(i int) redactPath {
	at := "[" + strconv.Itoa(i) + "]"
	c := redactPath{canonical: p.canonical + at, dotted: p.dotted + at, names: p.names, dottedNames: p.dottedNames, headers: p.headers, parsed: p.parsed, header: p.header}
	if !p.parsed || i < 0 {
		c.parsed, c.header = parseHeaderKey(c.canonical, p.headers)
	}
	return c
}

func (r *Runner) listedAt(p redactPath, red []string) bool {
	return r.listedPath(p.canonical, red) || r.listedPath(p.dotted, red)
}

func (p redactPath) sensitive() bool {
	return p.names.sensitive() || p.dottedNames.sensitive() || p.header
}

func (p redactPath) ownSensitive() bool {
	return p.names.ownSensitive() || p.dottedNames.ownSensitive()
}

func (p redactPath) wrapped() bool {
	return p.names.wrapped() || p.dottedNames.wrapped()
}

func (r *Runner) sensitiveTarget(p string) bool {
	return sensitivePath(p) || r.headerKeyPath(p)
}

func (r *Runner) headerKeyPath(p string) bool {
	_, header := parseHeaderKey(p, r.headers)
	return header
}

func parseHeaderKey(p string, headers map[string]bool) (parsed, header bool) {
	path, err := expr.ParsePath(p)
	if err != nil {
		return false, false
	}
	for _, seg := range path.Segments() {
		if !seg.IsIndex && headerName(seg.Name, headers) {
			return true, true
		}
	}
	return true, false
}

func headerName(name string, headers map[string]bool) bool {
	lower := strings.ToLower(name)
	return credentialHeaders[lower] || headers[lower] || dottedHeader(name, headers)
}

func dottedHeader(name string, headers map[string]bool) bool {
	if !strings.Contains(name, ".") {
		return false
	}
	for part := range strings.SplitSeq(strings.ToLower(name), ".") {
		if credentialHeaders[part] || headers[part] {
			return true
		}
	}
	return false
}

func (r *Runner) newRedactPath(path string) redactPath {
	p, err := expr.ParsePath(path)
	if err != nil {
		return redactPath{canonical: path, dotted: path, names: pathNameState{}.with(path), dottedNames: pathNameState{}.with(path), headers: r.headers}
	}
	var dotted strings.Builder
	dotted.WriteString("$")
	header := false
	for _, seg := range p.Segments() {
		if seg.IsIndex {
			fmt.Fprintf(&dotted, "[%d]", seg.Index)
		} else {
			dotted.WriteString("." + seg.Name)
			header = header || headerName(seg.Name, r.headers)
		}
	}
	return redactPath{canonical: path, dotted: dotted.String(), names: pathNameState{}.with(path), dottedNames: pathNameState{}.with(dotted.String()),
		headers: r.headers, parsed: true, header: header}
}

func (r *Runner) redactValue(path string, v any, red []string) any {
	return r.redactAt(r.newRedactPath(path), v, red)
}

func (r *Runner) redactAt(path redactPath, v any, red []string) any {
	if v == nil {
		return nil
	}
	if r.listedAt(path, red) {
		return redact.Mark
	}
	switch x := v.(type) {
	case string, json.Number, int, int64, uint64, float64:
		if path.sensitive() {
			return redact.Mark
		}
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = r.redactAt(path.child(k), e, red)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = r.redactAt(path.index(i), e, red)
		}
		return out
	}
	return v
}

func (r *Runner) scrubRedacted(path string, v any, red []string) {
	r.scrubAt(r.newRedactPath(path), v, red)
}

func (r *Runner) scrubAt(path redactPath, v any, red []string) {
	if r.listedAt(path, red) {
		r.scrub.addLeaves(v)
		return
	}
	switch x := v.(type) {
	case string:
		if path.sensitive() {
			r.scrub.add(x)
		}
	case json.Number:
		if path.sensitive() {
			r.scrub.addNumber(x.String())
		}
	case map[string]any:
		for k, e := range x {
			r.scrubAt(path.child(k), e, red)
		}
	case []any:
		for i, e := range x {
			r.scrubAt(path.index(i), e, red)
		}
	}
}

func (r *Runner) scrubFact(fact any, red []string) *scrubber {
	local := &scrubber{}
	r.scrubFactAt(r.newRedactPath("$"), fact, red, local)
	return local
}

func (r *Runner) scrubFactAt(path redactPath, v any, red []string, local *scrubber) {
	if r.listedAt(path, red) {
		r.scrub.addLeaves(v)
		return
	}
	switch x := v.(type) {
	case string:
		switch {
		case path.header || (path.ownSensitive() || path.wrapped()) && !plainWord(x):
			r.scrub.add(x)
		case path.sensitive():
			local.add(x)
		}
	case json.Number:
		switch {
		case path.header || path.ownSensitive():
			r.scrub.addNumber(x.String())
		case path.sensitive():
			local.addNumber(x.String())
		}
	case map[string]any:
		for k, e := range x {
			r.scrubFactAt(path.child(k), e, red, local)
		}
	case []any:
		for i, e := range x {
			r.scrubFactAt(path.index(i), e, red, local)
		}
	}
}

func plainWord(t string) bool {
	n := 0
	for _, c := range t {
		if !unicode.IsLetter(c) {
			return false
		}
		n++
	}
	return n < plainWordMax
}

func textLeaves(v any) []string {
	switch x := v.(type) {
	case string:
		return []string{x}
	case map[string]any:
		var out []string
		for _, e := range x {
			out = append(out, textLeaves(e)...)
		}
		return out
	case []any:
		var out []string
		for _, e := range x {
			out = append(out, textLeaves(e)...)
		}
		return out
	}
	return nil
}

func (r *Runner) listedPath(p string, red []string) bool {
	if listedIn(p, r.headers, r.redactJS) {
		return true
	}
	for _, q := range red {
		if expr.Under(p, q) {
			return true
		}
	}
	return false
}

func listedIn(p string, headers, paths map[string]bool) bool {
	if headerPath(p, headers) {
		return true
	}
	for q := range paths {
		if expr.Under(p, q) {
			return true
		}
	}
	return false
}

func headerPath(p string, headers map[string]bool) bool {
	if len(headers) == 0 {
		return false
	}
	parsed, err := expr.ParsePath(p)
	if err != nil {
		return false
	}
	for _, seg := range parsed.Segments() {
		if !seg.IsIndex && headers[strings.ToLower(seg.Name)] {
			return true
		}
	}
	return false
}

func (r *Runner) scrubHeaders(v any) {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			if headerName(k, r.headers) {
				for _, s := range textLeaves(e) {
					r.scrub.add(s)
				}
				continue
			}
			r.scrubHeaders(e)
		}
	case []any:
		for _, e := range x {
			r.scrubHeaders(e)
		}
	}
}

func (r *Runner) redactExcerpt(text string) string {
	if len(r.headers) == 0 || text == "" {
		return text
	}
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if line == "" {
			break
		}
		name, _, ok := strings.Cut(line, ": ")
		if ok && r.headers[strings.ToLower(name)] {
			lines[i] = name + ": " + redact.Mark
		}
	}
	return strings.Join(lines, "\n")
}

func pathParts(p string) []string {
	return strings.FieldsFunc(p, func(c rune) bool { return c == '.' || c == '[' })
}

func indexPart(part string) bool {
	i := strings.TrimSuffix(part, "]")
	return i != part && strings.Trim(strings.TrimPrefix(i, "-"), "0123456789") == ""
}

func pathNames(p string) []string {
	var names []string
	for _, part := range pathParts(p) {
		if !indexPart(part) {
			names = append(names, part)
		}
	}
	return names
}

func credentialKey(name string) bool {
	if !SensitiveName(name) {
		return false
	}
	words := secretname.Words(bareName(name))
	for i, w := range words {
		switch strings.TrimSuffix(w, "s") {
		case "password", "secret", "token":
			return true
		case "api":
			if i+1 < len(words) && words[i+1] == "key" {
				return true
			}
		}
	}
	return false
}

func sensitivePath(p string) bool {
	return pathNameState{}.with(p).sensitive()
}

func describingKey(name string) bool {
	words := secretname.Words(bareName(name))
	return secretname.Describing(words) || len(words) > 0 && describingKeys[words[len(words)-1]]
}

func (r *Runner) judgeEach(c check, fact any, op protocol.Operation, a Assertion) Assertion {
	red, claimed := op.Redact, c.target
	want := c.want.(string)
	a.Expected, a.InnerActual = want, true
	elem := c.target + "[0]"
	picks, miss := c.path.LookupEach(fact)
	loss, lost := filterLossIn(c.path, fact, factShape(op.FactSchema), c.recordAt(fact, op))
	if miss != nil && lost {
		a.unjudged = loss.String()
		a.Result, a.Message = Fail, fmt.Sprintf("%s, but %s, so contains with %s on %s can't be judged; %s", miss.NonePicked(), loss, c.quant, claimed, filterLossAdvice)
		return r.redactAssertion(a, c, elem, red)
	}
	if miss != nil {
		a.Result, a.Message = Fail, fmt.Sprintf("%s; contains with %s needs it to pick at least one", miss.NonePicked(), c.quant)
		return r.redactAssertion(a, c, elem, red)
	}
	failed, unknown := -1, -1
	why := ""
	var texts []any
	passed := 0
	for i, sel := range picks {
		text, isText := sel.Value.(string)
		if sel.Found && isText && strings.Contains(text, want) {
			passed++
		} else if reason := c.pickUnknown(fact, sel, op); reason != "" {
			if unknown < 0 {
				unknown, why = i, reason
			}
		} else if failed < 0 {
			failed = i
		}
		if sel.Found {
			texts = append(texts, sel.Value)
		}
	}
	if c.quant == model.ContainsSome && passed == 0 && unknown < 0 {
		for _, one := range c.perEntry(fact) {
			if list, _, cut := cutList(one.path, 2, fact, factShape(op.FactSchema)); cut && one.inCutRecord(fact, op) && len(list.Segments()) < len(one.path.Segments()) {
				unknown, why = 0, cutRecordReason(c.kind, claimed)
			}
		}
		if unknown < 0 && lost {
			unknown, why = 0, loss.String()
		}
	}
	a.Present = true
	switch {
	case c.quant == model.ContainsEach && failed >= 0:
		sel := picks[failed]
		c.target = sel.At.String()
		a.At, elem = c.target, c.target+"[0]"
		text, isText := sel.Value.(string)
		switch {
		case !sel.Found:
			a.Present = false
			a.Result, a.Message = Fail, fmt.Sprintf("%s, %s, is %s", c.target, pickedOne(len(picks)), notPresent)
		case !isText:
			a.Actual = sel.Value
			a.Result, a.Message = Fail, fmt.Sprintf("%s, %s, is not text", c.target, pickedOne(len(picks)))
		default:
			a.Actual = text
			a.Result, a.Message = Fail, fmt.Sprintf("%s, %s, doesn't contain the expected text (%d of %d do)", c.target, pickedOne(len(picks)), passed, len(picks))
		}
	case c.quant == model.ContainsEach && unknown >= 0:
		a.At, a.unjudged = picks[unknown].At.String(), why
		a.Result, a.Message = Fail, fmt.Sprintf("%s, so contains with each on %s can't be judged", why, claimed)
	case c.quant == model.ContainsSome && passed == 0 && (unknown >= 0 || c.incomplete(fact) != ""):
		if why == "" {
			why = c.incomplete(fact)
			a.Overflow = true
		}
		a.Actual, a.unjudged = texts, why
		a.Result, a.Message = Fail, fmt.Sprintf("no element the filter picks shows the expected text, but %s, so contains with some on %s can't be judged", why, claimed)
	case c.quant == model.ContainsSome && passed == 0:
		a.Actual = texts
		a.Result, a.Message = Fail, plural.Word(len(picks), "the one element the filter picks doesn't contain the expected text", fmt.Sprintf("none of the %d elements the filter picks contains the expected text", len(picks)))
	}
	return r.redactAssertion(a, c, elem, red)
}

func (c check) pickUnknown(fact any, sel expr.Selection, op protocol.Operation) string {
	c.path, c.target = sel.At, sel.At.String()
	if _, mark, cut := truncatedText(c, fact, sel.Value, op.FactSchema); cut {
		return cutTextReason(c.target, mark)
	}
	if !sel.Found && c.inCutRecord(fact, op) {
		return cutRecordReason(c.kind, c.target)
	}
	return ""
}

func notText(kind string, got any) string {
	reads := "only text"
	if kind == "matches" {
		reads = "only text or a number"
	}
	switch got.(type) {
	case map[string]any:
		return fmt.Sprintf("not text but an object; %s reads %s, so claim a text field below it", kind, reads)
	case []any:
		return fmt.Sprintf("not text but a list; %s reads %s, so claim an element or a text field below it", kind, reads)
	}
	return "not text"
}

func pickedOne(n int) string {
	return plural.Word(n, "the one element the filter picks", fmt.Sprintf("one of the %d elements the filter picks", n))
}
