package fakerec

import (
	"encoding/json"
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/bezmoradi/proctor/protocol/pattern"
)

const (
	MaxWhere   = 32
	OpMatches  = "matches"
	OpContains = "contains"
	OpsText    = "an exact JSON value, { matches: <RE2> } or { contains: <value> }"
)

type Match struct {
	Path  Path
	Op    string
	Value any
	re    *regexp.Regexp
	fold  bool
	also  []string
}

func NewMatch(p Path, op string, value any) (Match, error) {
	m := Match{Path: p, Op: op, Value: Normalize(value)}
	switch op {
	case "", OpContains:
	case OpMatches:
		s, ok := value.(string)
		if !ok {
			return Match{}, fmt.Errorf("%s: matches takes an RE2 pattern as text", p.src)
		}
		re, err := pattern.Whole(s)
		if err != nil {
			return Match{}, fmt.Errorf("%s: invalid RE2 pattern: %v", p.src, err)
		}
		m.re = re
	default:
		return Match{}, fmt.Errorf("%s: unknown operator %q; give %s", p.src, op, OpsText)
	}
	return m, nil
}

func (m Match) Holds(doc any) bool {
	return slices.ContainsFunc(m.Path.Select(doc), m.test)
}

func (m Match) test(v any) bool {
	switch m.Op {
	case OpMatches:
		s, ok := v.(string)
		return ok && m.re.MatchString(s)
	case OpContains:
		switch x := v.(type) {
		case []any:
			if slices.ContainsFunc(x, m.equal) {
				return true
			}
		case string:
			want, ok := m.Value.(string)
			if m.fold {
				return ok && strings.Contains(strings.ToLower(x), strings.ToLower(want))
			}
			return ok && strings.Contains(x, want)
		}
		return false
	}
	if s, ok := v.(string); ok && slices.Contains(m.also, s) {
		return true
	}
	return m.equal(v)
}

func (m Match) equal(v any) bool {
	if m.fold {
		want, isText := m.Value.(string)
		got, gotText := v.(string)
		if isText && gotText {
			return strings.EqualFold(want, got)
		}
	}
	return JSONEqual(m.Value, v)
}

func (m Match) JSON() any {
	if m.Op == "" {
		return m.Value
	}
	return map[string]any{m.Op: m.Value}
}

type Where []Match

func ParseWhere(v any) (Where, error) {
	if v == nil {
		return nil, nil
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("where must map entry paths, such as $.route or \"$.argv[1]\", to %s", OpsText)
	}
	if len(obj) > MaxWhere {
		return nil, fmt.Errorf("where lists %d paths; at most %d", len(obj), MaxWhere)
	}
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var w Where
	for _, k := range keys {
		p, err := ParsePath(k)
		if err != nil {
			return nil, fmt.Errorf("where: %v", err)
		}
		if i := slices.IndexFunc(w, func(o Match) bool { return o.Path.Same(p) }); i >= 0 {
			return nil, fmt.Errorf("where: %s and %s are the same path; give it once", w[i].Path, p)
		}
		op, val := "", obj[k]
		if inner, isObj := val.(map[string]any); isObj && len(inner) == 1 {
			for name, arg := range inner {
				if name == OpMatches || name == OpContains {
					op, val = name, arg
				}
			}
		}
		m, err := NewMatch(p, op, val)
		if err != nil {
			return nil, fmt.Errorf("where: %v", err)
		}
		w = append(w, m)
	}
	return w, nil
}

func (w Where) FoldCase(heads ...string) Where {
	out := make(Where, len(w))
	for i, m := range w {
		if head, ok := m.Path.Head(); ok && slices.Contains(heads, head) {
			m.fold = true
			if m.re != nil {
				m.re = regexp.MustCompile("(?i)" + m.re.String())
			}
		}
		out[i] = m
	}
	return out
}

func (w Where) Holds(doc any) bool {
	for _, m := range w {
		if !m.Holds(doc) {
			return false
		}
	}
	return true
}

func (w Where) JSON() map[string]any {
	out := make(map[string]any, len(w))
	for _, m := range w {
		out[m.Path.src] = m.JSON()
	}
	return out
}

func (w Where) Exact(path string) (any, bool) {
	for _, m := range w {
		if m.Op == "" && SamePath(m.Path.src, path) {
			return m.Value, true
		}
	}
	return nil, false
}

func (w Where) Also(path string, more func(string) []string) Where {
	out := slices.Clone(w)
	for i, m := range out {
		if v, isText := m.Value.(string); isText && m.Op == "" && SamePath(m.Path.src, path) {
			out[i].also = more(v)
		}
	}
	return out
}

func Normalize(v any) any {
	switch x := v.(type) {
	case float64:
		return json.Number(strconv.FormatFloat(x, 'f', -1, 64))
	case float32:
		return json.Number(strconv.FormatFloat(float64(x), 'f', -1, 32))
	case int:
		return json.Number(strconv.Itoa(x))
	case int64:
		return json.Number(strconv.FormatInt(x, 10))
	case uint64:
		return json.Number(strconv.FormatUint(x, 10))
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = Normalize(e)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = Normalize(e)
		}
		return out
	}
	return v
}

func JSONEqual(a, b any) bool {
	switch x := a.(type) {
	case json.Number:
		y, ok := b.(json.Number)
		if !ok {
			return false
		}
		ra, okA := new(big.Rat).SetString(x.String())
		rb, okB := new(big.Rat).SetString(y.String())
		return okA && okB && ra.Cmp(rb) == 0
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for k, xv := range x {
			yv, ok := y[k]
			if !ok || !JSONEqual(xv, yv) {
				return false
			}
		}
		return true
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !JSONEqual(x[i], y[i]) {
				return false
			}
		}
		return true
	default:
		return a == b
	}
}
