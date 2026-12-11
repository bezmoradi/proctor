package expr

import (
	"regexp"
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
		if _, isNumber := Number(v); isNumber {
			return Undecided
		}
		text, isText := v.(string)
		return verdictOf(isText && pattern.MatchString(text))
	case "excludes":
		w, ok := want.(string)
		text, isText := v.(string)
		if !ok || !isText {
			return Undecided
		}
		return verdictOf(!strings.Contains(text, w))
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
	return verdictOf(isList && LengthWithin(len(list), lo, hi))
}

func LengthWithin(n, lo, hi int) bool {
	return n >= lo && (hi < 0 || n <= hi)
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
