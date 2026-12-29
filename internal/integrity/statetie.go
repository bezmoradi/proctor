package integrity

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/bezmoradi/proctor/protocol/refs"
	"proctor/internal/expr"
	"proctor/internal/model"
)

type keyedValue struct {
	key   string
	value any
}

func tiedToAct(ds []described, act int, a described, read int) bool {
	later := ds[read]
	if later.opener == a.at.step || arrivedSince(a, later) {
		return true
	}
	for _, d := range ds[:act] {
		if d.at.ref.Scenario == a.at.ref.Scenario && d.observes() && d.at.step.Never == nil && sameRequest(d.at.step, later.at.step) && changed(d.at.step.Expect, later.at.step.Expect) {
			return true
		}
	}
	tied := map[string]bool{}
	for _, n := range namesIn([]any{a.info.ExactTargets, stringsOf(dataLeaves(a.at.step.With, a.info.Data))}) {
		if identityValue(n) {
			tied[n] = true
		}
	}
	inputs := []any{later.at.step.With}
	if later.opener != nil {
		inputs = append(inputs, later.opener.With)
	}
	for _, n := range append(namesIn(inputs), namesIn(expectTexts(later.at.step.Expect))...) {
		if expr.RunScoped(n) || expr.VarName(n) || tied[n] {
			return true
		}
	}
	sent := dataValues(a.at.step.With, a.info.Data)
	for _, v := range sent {
		s, isText := v.value.(string)
		if !isText {
			continue
		}
		if s == "" || refs.Has(s) {
			continue
		}
		if later.expects.assertsWhole(s) || later.expects.asserts(s, true) && observedBefore(ds, act, later, s) || inInputs(inputs, s) || asLine(expectTexts(later.at.step.Expect), s) {
			return true
		}
	}
	expected := expectScalars(later.at.step.Expect)
	for _, v := range sent {
		if _, isText := v.value.(string); isText || v.key == "" {
			continue
		}
		for _, e := range expected {
			if e.key == v.key && expr.Equal(v.value, e.value) {
				return true
			}
		}
	}
	return false
}

func arrivedSince(act, later described) bool {
	return later.opener != nil && later.info.Accumulates && later.openedAt <= act.order && later.at.ref.Scenario == act.at.ref.Scenario
}

func identityValue(n string) bool {
	_, _, dotted := identityRef(n)
	return dotted && !expr.RunScoped(n) && !refs.ValidSecret(n) && !refs.ValidFill(n) && !expr.IsInstance(n) && !expr.IsTime(n) && !expr.IsHMAC(n) && n != expr.RepeatIndex
}

func stringsOf(list []string) []any {
	out := make([]any, len(list))
	for i, x := range list {
		out[i] = x
	}
	return out
}

func changed(before, after *model.Expect) bool {
	if before == nil || after == nil {
		return false
	}
	for _, p := range slices.Sorted(maps.Keys(after.Equal)) {
		for _, q := range slices.Sorted(maps.Keys(before.Equal)) {
			if canonicalPath(p) == canonicalPath(q) && !expr.Equal(before.Equal[q], after.Equal[p]) {
				return true
			}
		}
	}
	for _, p := range slices.Sorted(maps.Keys(after.Length)) {
		for _, q := range slices.Sorted(maps.Keys(before.Length)) {
			if canonicalPath(p) == canonicalPath(q) && !expr.Equal(before.Length[q], after.Length[p]) {
				return true
			}
		}
	}
	for _, p := range slices.Sorted(maps.Keys(after.Any)) {
		for _, q := range slices.Sorted(maps.Keys(before.Any)) {
			if canonicalPath(p) != canonicalPath(q) {
				continue
			}
			for _, c := range after.Any[p].All() {
				for _, b := range before.Any[q].All() {
					if sameKeys(b, c) && !expr.Equal(b, c) {
						return true
					}
				}
			}
		}
	}
	return emptied(before, after) || emptied(after, before)
}

func emptied(gone, there *model.Expect) bool {
	for _, p := range gone.Absent {
		for _, q := range claimedPaths(there) {
			if pathWithin(canonicalPath(q), canonicalPath(p)) {
				return true
			}
		}
	}
	for _, p := range emptyLists(gone) {
		if holdsElement(there, p) {
			return true
		}
	}
	for _, p := range slices.Sorted(maps.Keys(gone.None)) {
		for _, n := range gone.None[p].All() {
			for _, c := range requiredElements(there, canonicalPath(p)) {
				if claimWithin(n, c) {
					return true
				}
			}
		}
	}
	return false
}

func claimedPaths(ex *model.Expect) []string {
	var out []string
	for _, p := range expectPaths(ex) {
		if !slices.Contains(ex.Absent, p) {
			out = append(out, p)
		}
	}
	return out
}

func emptyLists(ex *model.Expect) []string {
	var out []string
	for _, p := range slices.Sorted(maps.Keys(ex.Length)) {
		if emptyLength(ex.Length[p]) {
			out = append(out, canonicalPath(p))
		}
	}
	for _, p := range slices.Sorted(maps.Keys(ex.Equal)) {
		if list, isList := ex.Equal[p].([]any); isList && len(list) == 0 {
			out = append(out, canonicalPath(p))
		}
	}
	for _, p := range slices.Sorted(maps.Keys(ex.Unordered)) {
		if len(ex.Unordered[p]) == 0 {
			out = append(out, canonicalPath(p))
		}
	}
	return out
}

func emptyLength(v any) bool {
	if bounds, isBounds := v.(map[string]any); isBounds {
		most, hasMost := bounds[model.LengthAtMost].(int)
		return hasMost && most == 0
	}
	n, isInt := v.(int)
	return isInt && n == 0
}

func nonEmptyLength(v any) bool {
	if bounds, isBounds := v.(map[string]any); isBounds {
		least, hasLeast := bounds[model.LengthAtLeast].(int)
		return hasLeast && least > 0
	}
	return positive(v)
}

func positive(v any) bool {
	n, isInt := v.(int)
	return isInt && n > 0
}

func requiredElements(ex *model.Expect, list string) []map[string]any {
	var out []map[string]any
	for _, p := range slices.Sorted(maps.Keys(ex.Any)) {
		if canonicalPath(p) == list {
			out = append(out, ex.Any[p].All()...)
		}
	}
	for _, p := range slices.Sorted(maps.Keys(ex.Counts)) {
		if canonicalPath(p) != list {
			continue
		}
		for _, c := range ex.Counts[p].All() {
			if c.Where != nil && positive(c.Is) {
				out = append(out, c.Where)
			}
		}
	}
	return out
}

func holdsElement(ex *model.Expect, list string) bool {
	for _, p := range slices.Sorted(maps.Keys(ex.Length)) {
		if canonicalPath(p) == list && nonEmptyLength(ex.Length[p]) {
			return true
		}
	}
	for _, p := range slices.Sorted(maps.Keys(ex.Equal)) {
		if items, isList := ex.Equal[p].([]any); isList && len(items) > 0 && canonicalPath(p) == list {
			return true
		}
	}
	for _, p := range slices.Sorted(maps.Keys(ex.Unordered)) {
		if len(ex.Unordered[p]) > 0 && canonicalPath(p) == list {
			return true
		}
	}
	if len(requiredElements(ex, list)) > 0 {
		return true
	}
	for _, q := range claimedPaths(ex) {
		if throughElement(canonicalPath(q), list) {
			return true
		}
	}
	return false
}

func throughElement(p, list string) bool {
	q, err := expr.ParseQuery(p)
	if err != nil {
		return false
	}
	segs := q.Segments()
	for i, seg := range segs {
		if expr.FromSegments(segs[:i]).String() == list {
			return seg.IsIndex || seg.Filter != nil
		}
	}
	return false
}

func sameKeys(a, b map[string]any) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if _, ok := b[k]; !ok {
			return false
		}
	}
	return true
}

func untiedRead(act, later described) string {
	return fmt.Sprintf("step %s reads what step %s changed, but neither its inputs nor its expectations use a value tied to step %s: ${run.id}, a ${uuid.<label>}, a saved value, the whole of a value step %s sends or an identity value in its target; it doesn't read what has arrived on a handle opened at or before step %s; and no earlier step makes the same read expecting something else before step %s, so what an earlier run left could pass it", later.at.step.ID, act.at.step.ID, act.at.step.ID, act.at.step.ID, act.at.step.ID, act.at.step.ID)
}

func namesIn(v any) []string {
	var out []string
	switch t := v.(type) {
	case string:
		names, _ := refs.Names(t)
		out = append(out, names...)
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(t)) {
			out = append(out, namesIn(k)...)
			out = append(out, namesIn(t[k])...)
		}
	case []any:
		for _, x := range t {
			out = append(out, namesIn(x)...)
		}
	case []string:
		for _, x := range t {
			out = append(out, namesIn(x)...)
		}
	}
	return out
}

func expectTexts(ex *model.Expect) []any {
	if ex == nil {
		return nil
	}
	var out []any
	for _, p := range expectPaths(ex) {
		out = append(out, p)
	}
	for _, m := range []map[string]any{ex.Equal, ex.Length, ex.Contains, ex.Matches, ex.Excludes, ex.Differs, ex.AtLeast, ex.AtMost} {
		for _, k := range slices.Sorted(maps.Keys(m)) {
			out = append(out, m[k])
		}
	}
	for _, k := range slices.Sorted(maps.Keys(ex.Unordered)) {
		out = append(out, ex.Unordered[k])
	}
	for _, m := range []map[string]model.Claims[map[string]any]{ex.Any, ex.None} {
		for _, k := range slices.Sorted(maps.Keys(m)) {
			for _, c := range m[k].All() {
				out = append(out, c)
			}
		}
	}
	for _, k := range slices.Sorted(maps.Keys(ex.Counts)) {
		for _, c := range ex.Counts[k].All() {
			out = append(out, c.Where, c.Is)
		}
	}
	return out
}

func asLine(texts []any, v string) bool {
	for _, t := range stringLeaves(texts) {
		if slices.Contains(strings.Split(t, "\n"), v) {
			return true
		}
	}
	return false
}

func inInputs(inputs []any, v string) bool {
	for _, leaf := range stringLeaves(inputs) {
		if leaf == v || leaf != "" && leaf[0] == '/' && slices.Contains(splitSegments(leaf), v) {
			return true
		}
	}
	return false
}

func splitSegments(p string) []string {
	var out []string
	start := 0
	for i := 0; i <= len(p); i++ {
		if i == len(p) || p[i] == '/' {
			if i > start {
				out = append(out, p[start:i])
			}
			start = i + 1
		}
	}
	return out
}

func dataValues(with any, data []string) []keyedValue {
	var out []keyedValue
	if len(data) == 0 {
		scalarsIn("", with, &out)
		return out
	}
	for _, p := range data {
		path, err := expr.ParsePattern(p)
		if err != nil {
			scalarsIn("", with, &out)
			return out
		}
		path.Each(with, func(_ string, v any) { scalarsIn("", v, &out) })
	}
	return out
}

func scalarsIn(key string, v any, out *[]keyedValue) {
	switch t := v.(type) {
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(t)) {
			scalarsIn(k, t[k], out)
		}
	case []any:
		for _, x := range t {
			scalarsIn(key, x, out)
		}
	default:
		*out = append(*out, keyedValue{key: key, value: t})
	}
}

func lastName(p string, relative bool) string {
	parse := expr.ParseQuery
	if relative {
		parse = expr.ParseRelativeQuery
	}
	q, err := parse(p)
	if err != nil {
		return ""
	}
	segs := q.Segments()
	if len(segs) == 0 || segs[len(segs)-1].IsIndex || segs[len(segs)-1].Filter != nil {
		return ""
	}
	return segs[len(segs)-1].Name
}

func expectScalars(ex *model.Expect) []keyedValue {
	if ex == nil {
		return nil
	}
	var out []keyedValue
	for _, p := range slices.Sorted(maps.Keys(ex.Equal)) {
		scalarsIn(lastName(p, false), ex.Equal[p], &out)
	}
	for _, p := range slices.Sorted(maps.Keys(ex.Unordered)) {
		scalarsIn(lastName(p, false), ex.Unordered[p], &out)
	}
	claims := func(c map[string]any) {
		for _, k := range slices.Sorted(maps.Keys(c)) {
			scalarsIn(lastName(k, true), c[k], &out)
		}
	}
	for _, m := range []map[string]model.Claims[map[string]any]{ex.Any, ex.None} {
		for _, p := range slices.Sorted(maps.Keys(m)) {
			for _, c := range m[p].All() {
				claims(c)
			}
		}
	}
	for _, p := range slices.Sorted(maps.Keys(ex.Counts)) {
		for _, c := range ex.Counts[p].All() {
			claims(c.Where)
		}
	}
	return out
}
