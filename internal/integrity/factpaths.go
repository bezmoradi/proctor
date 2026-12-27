package integrity

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/bezmoradi/proctor/protocol/refs"
	"github.com/bezmoradi/proctor/protocol/schema"
	"proctor/internal/expr"
	"proctor/internal/model"
)

const factPathsRule = "EXE-11"

var factPathNeeds = map[string][]string{
	"keys":      {"object"},
	"length":    {"array"},
	"unordered": {"array"},
	"any":       {"array"},
	"none":      {"array"},
	"count":     {"array"},
	"contains":  {"string"},
	"matches":   {"string", "number"},
	"excludes":  {"string", "number", "object", "array"},
	"at_least":  {"number"},
	"at_most":   {"number"},
}

var needText = map[string]string{"object": "an object", "array": "a list", "string": "text", "number": "a number"}

type factPaths struct {
	do       string
	problems []model.Problem
}

func FactPaths(do string, factSchema any, ex *model.Expect, save map[string]string) []model.Problem {
	if factSchema == nil {
		return nil
	}
	root, errs := schema.ShapeOf(factSchema)
	if len(errs) > 0 {
		return nil
	}
	f := &factPaths{do: do}
	if ex != nil {
		for _, k := range slices.Sorted(maps.Keys(ex.Equal)) {
			f.check(root, "equal", k)
		}
		for _, k := range ex.Present {
			f.check(root, "present", k)
		}
		for _, k := range ex.Absent {
			f.check(root, "absent", k)
		}
		for _, k := range slices.Sorted(maps.Keys(ex.Keys)) {
			f.check(root, "keys", k)
		}
		for _, k := range slices.Sorted(maps.Keys(ex.Length)) {
			f.check(root, "length", k)
		}
		for _, k := range slices.Sorted(maps.Keys(ex.Unordered)) {
			f.check(root, "unordered", k)
		}
		for _, k := range slices.Sorted(maps.Keys(ex.Contains)) {
			f.check(root, "contains", k)
		}
		for _, k := range slices.Sorted(maps.Keys(ex.Matches)) {
			f.check(root, "matches", k)
		}
		for _, k := range slices.Sorted(maps.Keys(ex.Excludes)) {
			f.check(root, "excludes", k)
		}
		for _, k := range slices.Sorted(maps.Keys(ex.Differs)) {
			f.check(root, "differs", k)
		}
		for _, k := range slices.Sorted(maps.Keys(ex.AtLeast)) {
			f.check(root, "at_least", k)
		}
		for _, k := range slices.Sorted(maps.Keys(ex.AtMost)) {
			f.check(root, "at_most", k)
		}
		for _, k := range slices.Sorted(maps.Keys(ex.Any)) {
			f.claims(root, "any", k, ex.Any[k].All())
		}
		for _, k := range slices.Sorted(maps.Keys(ex.None)) {
			f.claims(root, "none", k, ex.None[k].All())
		}
		for _, k := range slices.Sorted(maps.Keys(ex.Counts)) {
			var wheres []map[string]any
			for _, c := range ex.Counts[k].All() {
				wheres = append(wheres, c.Where)
			}
			f.claims(root, "count", k, wheres)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(save)) {
		p, err := expr.ParseQuery(save[name])
		if err != nil {
			continue
		}
		if _, why := walkShape(root, p, "$"); why != "" {
			f.add("save."+name, "%s: the fact of %s can't hold this path (%s), so nothing could ever be saved; save a path the fact holds, as the driver's reference lists it", save[name], do, why)
		}
	}
	return f.problems
}

func FactFeatures(factSchema any, expects []*model.Expect) []string {
	if factSchema == nil {
		return nil
	}
	root, errs := schema.ShapeOf(factSchema)
	if len(errs) > 0 {
		return nil
	}
	used := map[string]bool{}
	shapeAt := func(target string) (schema.Shape, bool) {
		p, err := expr.ParseQuery(target)
		if err != nil {
			return schema.Shape{}, false
		}
		sh, why := walkShape(root, p, "$")
		return sh, why == "" && typed(sh)
	}
	typedAt := func(target, t string) bool {
		sh, ok := shapeAt(target)
		return ok && sh.Allows(t)
	}
	for _, ex := range expects {
		if ex == nil {
			continue
		}
		for k := range ex.Matches {
			if typedAt(k, "number") {
				used["matchers.matches_numbers"] = true
			}
		}
		for k := range ex.Excludes {
			sh, ok := shapeAt(k)
			if !ok {
				continue
			}
			item := sh.Item()
			if sh.Allows("array") && (item.Open() || item.Allows("string")) {
				used["matchers.excludes_lists"] = true
			}
			if sh.Allows("object") || sh.Allows("number") || sh.Allows("array") && !item.Open() && (item.Allows("object") || item.Allows("array") || item.Allows("number")) {
				used["matchers.excludes_values"] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(used))
}

func typed(sh schema.Shape) bool {
	if sh.Open() || sh.Never() {
		return false
	}
	for _, t := range []string{"string", "number", "boolean", "object", "array", "null"} {
		if !sh.Allows(t) {
			return true
		}
	}
	return false
}

func (f *factPaths) add(path, format string, args ...any) {
	f.problems = append(f.problems, model.Problem{Rule: factPathsRule, Path: path, Message: fmt.Sprintf(format, args...)})
}

func (f *factPaths) check(root schema.Shape, matcher, target string) (schema.Shape, bool) {
	p, err := expr.ParseQuery(target)
	if err != nil {
		return schema.Shape{}, false
	}
	at := "expect." + matcher
	sh, why := walkShape(root, p, "$")
	if why != "" {
		f.add(at, "%s: the fact of %s can't hold this path (%s), so %s %s; use a path the fact holds, as the driver's reference lists it", target, f.do, why, matcher, consequence(matcher))
		return schema.Shape{}, false
	}
	if needs := factPathNeeds[matcher]; len(needs) > 0 && !sh.Open() && !allowsAny(sh, needs) {
		if _, _, refused := elementNotList(p); refused && matcher == "length" {
			return schema.Shape{}, false
		}
		if matcher == "excludes" {
			f.add(at, "%s: excludes needs a value that can hold text, such as text, a number, a list or an object, but the fact of %s holds %s there; check that value with equal instead", target, f.do, sh.TypeText())
			return schema.Shape{}, false
		}
		f.add(at, "%s: %s needs %s, but the fact of %s holds %s there; use a matcher for that kind of value, or a path that holds %s", target, matcher, needsText(needs), f.do, sh.TypeText(), needsText(needs))
		return schema.Shape{}, false
	}
	return sh, true
}

func allowsAny(sh schema.Shape, types []string) bool {
	return slices.ContainsFunc(types, sh.Allows)
}

func needsText(types []string) string {
	words := make([]string, 0, len(types))
	for _, t := range types {
		words = append(words, needText[t])
	}
	return strings.Join(words, " or ")
}

func (f *factPaths) claims(root schema.Shape, matcher, target string, claims []map[string]any) {
	list, ok := f.check(root, matcher, target)
	if !ok {
		return
	}
	elem := list.Item()
	for i, claim := range claims {
		label := ""
		if len(claims) > 1 {
			label = " claim[" + strconv.Itoa(i) + "]"
		}
		for _, sk := range slices.Sorted(maps.Keys(claim)) {
			p, err := expr.ParseRelativeQuery(sk)
			if err != nil {
				continue
			}
			if _, why := walkShape(elem, p, target+"[*]"); why != "" {
				f.add("expect."+matcher, "%s%s: claim key %s: an element of %s can't hold it (%s), so the claim %s; claim a key the elements hold", target, label, sk, target, why, claimConsequence(matcher))
				continue
			}
			if t, known := jsonType(claim[sk]); len(p.Segments()) == 0 && known && !elem.Open() && !elem.Never() && !elem.Allows(t) {
				f.add("expect."+matcher, "%s%s: the claimed value %s is %s, but an element of %s is %s, so the claim %s; claim a value of the kind the elements are", target, label, expr.ToText(claim[sk]), typeWords[t], target, elem.TypeText(), claimConsequence(matcher))
			}
		}
	}
}

func consequence(matcher string) string {
	if matcher == "absent" {
		return "would always pass"
	}
	return "would always fail"
}

func claimConsequence(matcher string) string {
	switch matcher {
	case "any":
		return "would never match and any would always fail"
	case "none":
		return "would never match and none could never fail"
	}
	return "would never match"
}

var typeWords = map[string]string{"string": "text", "number": "a number", "boolean": "a boolean", "null": "null", "object": "an object", "array": "a list"}

func jsonType(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		_, whole := refs.Whole(x)
		return "string", !whole
	case bool:
		return "boolean", true
	case nil:
		return "null", true
	case map[string]any:
		return "object", true
	case []any:
		return "array", true
	}
	if _, isNumber := expr.Number(v); isNumber {
		return "number", true
	}
	return "", false
}

func filterShape(item schema.Shape, f *expr.Filter, at string) string {
	for _, c := range f.Conds {
		operand := expr.FromSegments(c.Path)
		sh, why := walkShape(item, operand, at)
		if why != "" {
			return why
		}
		t, known := jsonType(c.Value)
		key := strings.TrimPrefix(operand.String(), "$")
		if known && !sh.Open() && !sh.Never() && !sh.Allows(t) {
			return fmt.Sprintf("its filter compares @%s with %s, which is %s, but %s%s is %s, so the filter never picks an element", key, c.Literal, typeWords[t], at, key, sh.TypeText())
		}
	}
	return ""
}

func walkShape(sh schema.Shape, p expr.Path, at string) (schema.Shape, string) {
	for _, seg := range p.Segments() {
		switch {
		case sh.Open():
			return sh, ""
		case sh.Never():
			return sh, at + " never holds a value"
		case seg.Filter != nil:
			if !sh.Allows("array") {
				return sh, fmt.Sprintf("%s is %s, not a list, so the filter %s can't pick an element", at, sh.TypeText(), expr.SegmentText(seg))
			}
			if why := filterShape(sh.Item(), seg.Filter, at+"[*]"); why != "" {
				return sh, why
			}
			sh = sh.Item()
			at += expr.SegmentText(seg)
			continue
		case seg.IsIndex:
			if !sh.Allows("array") {
				return sh, fmt.Sprintf("%s is %s, not a list", at, sh.TypeText())
			}
			sh = sh.Item()
			at = fmt.Sprintf("%s[%d]", at, seg.Index)
			continue
		case !sh.Allows("object"):
			return sh, fmt.Sprintf("%s is %s, so it has no field %s", at, sh.TypeText(), seg.Name)
		}
		next, ok := sh.Field(seg.Name)
		if !ok {
			has := "no fields"
			if names := sh.Fields(); len(names) > 0 {
				has = strings.Join(names, ", ")
			}
			return sh, fmt.Sprintf("%s has no field %s; it has %s", at, seg.Name, has)
		}
		sh = next
		at = expr.Child(at, seg.Name)
	}
	if sh.Never() {
		return sh, at + " never holds a value"
	}
	return sh, ""
}
