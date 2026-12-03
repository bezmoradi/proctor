package expr

import (
	"strings"

	"github.com/bezmoradi/proctor/protocol/jsonpath"
)

func ParsePattern(s string) (Path, error) {
	steps, err := jsonpath.ParsePattern(s)
	return Path{steps: steps}, err
}

func CanonicalPattern(s string) (string, bool) {
	p, err := ParsePattern(s)
	if err != nil {
		return "", false
	}
	return p.String(), true
}

func (p Path) Wildcard() bool {
	for _, st := range p.steps {
		if st.Wildcard {
			return true
		}
	}
	return false
}

func Under(p, root string) bool {
	if !strings.Contains(root, "[*]") {
		return underText(p, root)
	}
	parsed, err := ParsePattern(root)
	if err != nil || !parsed.Wildcard() {
		return underText(p, root)
	}
	rest, ok := strings.CutPrefix(p, "$")
	if !ok {
		return false
	}
	var part []jsonpath.Segment
	for _, st := range parsed.steps {
		if !st.Wildcard {
			part = append(part, st)
			continue
		}
		if rest, ok = strings.CutPrefix(rest, jsonpath.String(part)[1:]); !ok {
			return false
		}
		part = part[:0]
		if rest, ok = cutIndex(rest); !ok {
			return false
		}
	}
	if rest, ok = strings.CutPrefix(rest, jsonpath.String(part)[1:]); !ok {
		return false
	}
	return rest == "" || rest[0] == '.' || rest[0] == '['
}

func underText(p, root string) bool {
	return p == root || strings.HasPrefix(p, root+".") || strings.HasPrefix(p, root+"[")
}

func cutIndex(s string) (string, bool) {
	if rest, ok := strings.CutPrefix(s, "[*]"); ok {
		return rest, true
	}
	if !strings.HasPrefix(s, "[") {
		return s, false
	}
	end := strings.IndexByte(s, ']')
	if end < 2 {
		return s, false
	}
	digits := s[1:end]
	if len(digits) > 1 && digits[0] == '0' {
		return s, false
	}
	for i := 0; i < len(digits); i++ {
		if digits[i] < '0' || digits[i] > '9' {
			return s, false
		}
	}
	return s[end+1:], true
}

func (p Path) Each(doc any, fn func(at string, v any)) {
	var walk func(i int, at string, cur any)
	walk = func(i int, at string, cur any) {
		if i == len(p.steps) {
			fn(at, cur)
			return
		}
		st := p.steps[i]
		if !st.Wildcard {
			sel := Path{steps: p.steps[i : i+1]}.lookup(cur, false)
			if sel.Found {
				walk(i+1, at+jsonpath.String(p.steps[i : i+1])[1:], sel.Value)
			}
			return
		}
		arr, ok := cur.([]any)
		if !ok {
			return
		}
		for n, el := range arr {
			walk(i+1, at+jsonpath.String([]jsonpath.Segment{{Index: n, IsIndex: true}})[1:], el)
		}
	}
	walk(0, "$", doc)
}
