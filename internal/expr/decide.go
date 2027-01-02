package expr

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

type Verdict int

const (
	Undecided Verdict = iota
	Holds
	Fails
)

func verdictOf(holds bool) Verdict {
	if holds {
		return Holds
	}
	return Fails
}

func Decide(kind string, want, v any, pattern *regexp.Regexp) Verdict {
	switch kind {
	case "equal":
		return verdictOf(Equal(want, v))
	case "differs":
		return verdictOf(!Equal(want, v))
	case "at_least", "at_most":
		bound, ok := Number(want)
		if !ok {
			return Undecided
		}
		n, isNumber := Number(v)
		switch {
		case !isNumber:
			return Fails
		case kind == "at_least":
			return verdictOf(n.Cmp(bound) >= 0)
		default:
			return verdictOf(n.Cmp(bound) <= 0)
		}
	case "contains":
		w, ok := want.(string)
		if !ok {
			return Undecided
		}
		text, isText := v.(string)
		return verdictOf(isText && strings.Contains(text, w))
	case "matches":
		if pattern == nil {
			return Undecided
		}
		switch x := v.(type) {
		case string:
			return verdictOf(pattern.MatchString(x))
		case json.Number:
			return verdictOf(pattern.MatchString(x.String()))
		}
		return Fails
	case "excludes":
		w, ok := want.(string)
		if !ok && pattern == nil {
			return Undecided
		}
		_, held, found := Excluded("$", w, pattern, v)
		switch {
		case found:
			return Fails
		case held == 0:
			return Undecided
		}
		return Holds
	case "keys":
		w, ok := want.([]string)
		if !ok {
			return Undecided
		}
		obj, isObj := v.(map[string]any)
		if !isObj || len(obj) != len(w) {
			return Fails
		}
		for _, k := range w {
			if _, has := obj[k]; !has {
				return Fails
			}
		}
		return Holds
	case "unordered":
		w, ok := want.([]any)
		if !ok {
			return Undecided
		}
		list, isList := v.([]any)
		return verdictOf(isList && SameMultiset(w, list))
	}
	return Undecided
}

func DecideLength(lo, hi int, v any) Verdict {
	list, isList := v.([]any)
	if !isList {
		return Fails
	}
	n := len(list)
	return verdictOf(n >= lo && (hi < 0 || n <= hi))
}

type ExcludedHit struct {
	Path, Text string
	Value      any
	Key        bool
	At, Len    int
}

func Excluded(target, want string, pattern *regexp.Regexp, v any) (ExcludedHit, int, bool) {
	find := func(text string) (int, int) { return strings.Index(text, want), len(want) }
	if pattern != nil {
		find = func(text string) (int, int) {
			if at := pattern.FindStringIndex(text); at != nil {
				return at[0], at[1] - at[0]
			}
			return -1, 0
		}
	}
	held := 0
	var hit ExcludedHit
	found := false
	var walk func(p string, v any)
	walk = func(p string, v any) {
		if found {
			return
		}
		var text string
		switch x := v.(type) {
		case string:
			text = x
		case json.Number:
			text = x.String()
		case map[string]any:
			for _, k := range slices.Sorted(maps.Keys(x)) {
				child := Child(p, k)
				held++
				if at, n := find(k); at >= 0 {
					hit, found = ExcludedHit{Path: child, Text: k, Value: k, Key: true, At: at, Len: n}, true
					return
				}
				walk(child, x[k])
				if found {
					return
				}
			}
			return
		case []any:
			for i, e := range x {
				walk(fmt.Sprintf("%s[%d]", p, i), e)
				if found {
					return
				}
			}
			return
		default:
			return
		}
		held++
		if at, n := find(text); at >= 0 {
			hit, found = ExcludedHit{Path: p, Text: text, Value: v, At: at, Len: n}, true
		}
	}
	walk(target, v)
	return hit, held, found
}

func SameMultiset(want, got []any) bool {
	if len(want) != len(got) {
		return false
	}
	used := make([]bool, len(got))
	for _, w := range want {
		i := -1
		for j, g := range got {
			if !used[j] && Equal(w, g) {
				i = j
				break
			}
		}
		if i < 0 {
			return false
		}
		used[i] = true
	}
	return true
}
