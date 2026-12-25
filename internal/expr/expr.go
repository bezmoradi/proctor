package expr

import (
	"encoding/json"
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/bezmoradi/proctor/protocol/jsonpath"
	"github.com/bezmoradi/proctor/protocol/number"
	"github.com/bezmoradi/proctor/protocol/refs"
)

type Path struct {
	steps []jsonpath.Segment
}

func ParsePath(s string) (Path, error) {
	steps, err := jsonpath.Parse(s)
	return Path{steps: steps}, err
}

func ParseRelative(s string) (Path, error) {
	steps, err := jsonpath.ParseRelative(s)
	return Path{steps: steps}, err
}

func (p Path) String() string { return jsonpath.String(p.steps) }

func (p Path) Relative() string { return jsonpath.Relative(p.steps) }

type Segment = jsonpath.Segment

func (p Path) Segments() []Segment {
	return append([]Segment(nil), p.steps...)
}

func (p Path) Prefix(n int) Path {
	if n > len(p.steps) {
		n = len(p.steps)
	}
	return Path{steps: append([]jsonpath.Segment(nil), p.steps[:n]...)}
}

func Child(path, name string) string { return jsonpath.Child(path, name) }

func Canonical(s string) (string, bool) {
	p, err := ParsePath(s)
	if err != nil {
		return "", false
	}
	return p.String(), true
}

func (p Path) Select(doc any) (any, bool) {
	sel := p.lookup(doc, false)
	return sel.Value, sel.Found
}

var varName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func VarName(s string) bool { return varName.MatchString(s) }

const RunID = "run.id"

const (
	InstanceIndex = "instance.index"
	InstanceName  = "instance.name"
	InstanceDir   = "instance.dir"
)

func IsInstance(ref string) bool {
	return ref == InstanceIndex || ref == InstanceName || ref == InstanceDir
}

const (
	RepeatIndex  = "repeat.index"
	RepeatPrefix = "repeat."
)

func IsRepeat(ref string) bool { return strings.HasPrefix(ref, RepeatPrefix) }

const UUIDPrefix = refs.UUIDPrefix

func IsUUID(ref string) bool { return refs.IsUUID(ref) }

func RunScoped(ref string) bool { return refs.RunScoped(ref) }

func UUIDs(names []string) []string {
	var out []string
	for _, n := range names {
		switch {
		case IsUUID(n):
			out = append(out, n)
		case IsHMAC(n):
			h, err := ParseHMAC(n)
			if err != nil {
				continue
			}
			for _, p := range h.Parts {
				if IsUUID(p.Ref) {
					out = append(out, p.Ref)
				}
			}
		}
	}
	return out
}

func NamesIn(v any) []string { return refs.NamesIn(v) }

func Literal(s string) string { return refs.Literal(s) }

const standInFirst = 0xA000

func StandIns(pattern string) (string, func(string) (string, bool)) {
	toks, _ := refs.Scan(pattern)
	next := rune(standInFirst)
	unused := func() rune {
		for strings.ContainsRune(pattern, next) {
			next++
		}
		next++
		return next - 1
	}
	var b strings.Builder
	pairs := map[string]string{}
	for _, t := range toks {
		if !t.Ref {
			b.WriteString(t.Text)
			continue
		}
		pair := string([]rune{unused(), unused()})
		pairs[pair] = t.Raw
		b.WriteString("(?:" + pair + ")")
	}
	return b.String(), func(changed string) (string, bool) {
		changed = strings.ReplaceAll(changed, "${", "$${")
		for pair, raw := range pairs {
			if strings.Count(changed, pair) != 1 {
				return "", false
			}
			changed = strings.Replace(changed, pair, raw, 1)
		}
		return changed, true
	}
}

var (
	fillRE      = regexp.MustCompile(`^fill\(([1-9][0-9]{0,7})\)$`)
	fillShapeRE = regexp.MustCompile(`^fill\(-?[0-9]+\)$`)
	secretRE    = regexp.MustCompile(`^secret\.([A-Za-z_][A-Za-z0-9_]*)$`)
)

const MaxFill = 16 << 20

func IsFill(ref string) bool {
	m := fillRE.FindStringSubmatch(ref)
	if m == nil {
		return false
	}
	n, _ := strconv.Atoi(m[1])
	return n <= MaxFill
}

func FillOutOfRange(ref string) error {
	if !fillShapeRE.MatchString(ref) || IsFill(ref) {
		return nil
	}
	return fmt.Errorf("${%s}: fill(N) takes N from 1 to %d (16 MiB)", ref, MaxFill)
}

func IsSecret(ref string) bool { return secretRE.MatchString(ref) }

func SecretName(ref string) string { return secretRE.FindStringSubmatch(ref)[1] }

func (v Vars) lookup(name string) (any, bool) {
	if m := fillRE.FindStringSubmatch(name); m != nil {
		n, _ := strconv.Atoi(m[1])
		if n <= MaxFill {
			return strings.Repeat("x", n), true
		}
	}
	if IsTime(name) {
		return v.timeValue(name)
	}
	val, ok := v[name]
	return val, ok
}

type Vars map[string]any

func SameKey(m map[string]any, name string, v Vars) error {
	var keys []string
	for k := range m {
		if t, err := v.Text(k, nil); err == nil && t == name {
			keys = append(keys, strconv.Quote(k))
		}
	}
	slices.Sort(keys)
	return fmt.Errorf("the keys %s are all %q once their references are filled in, so only one value would count; keep one of them", strings.Join(keys, ", "), name)
}

func (v Vars) Value(t any) (any, error) {
	switch x := t.(type) {
	case string:
		if name, whole := refs.Whole(x); whole {
			val, ok := v.lookup(name)
			if !ok {
				return nil, fmt.Errorf("${%s} has no saved value", name)
			}
			return val, nil
		}
		return v.Text(x, nil)
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			nk, err := v.Text(k, nil)
			if err != nil {
				return nil, err
			}
			ne, err := v.Value(e)
			if err != nil {
				return nil, err
			}
			if _, twice := out[nk]; twice {
				return nil, SameKey(x, nk, v)
			}
			out[nk] = ne
		}
		return out, nil
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			ne, err := v.Value(e)
			if err != nil {
				return nil, err
			}
			out[i] = ne
		}
		return out, nil
	default:
		return t, nil
	}
}

func (v Vars) Text(t string, escape func(string) string) (string, error) {
	var err error
	out := refs.Resolve(t, func(name string) (string, bool) {
		val, ok := v.lookup(name)
		if !ok {
			if err == nil {
				err = fmt.Errorf("${%s} has no saved value", name)
			}
			return "", true
		}
		s := ToText(val)
		if escape != nil {
			s = escape(s)
		}
		return s, true
	})
	return out, err
}

func ToText(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}

func Equal(want, got any) bool {
	if w, ok := want.(json.Number); ok {
		if g, ok := got.(json.Number); ok {
			return number.Equal(w, g)
		}
	}
	if wn, ok := Number(want); ok {
		gn, ok := Number(got)
		return ok && wn.Cmp(gn) == 0
	}
	switch w := want.(type) {
	case nil:
		return got == nil
	case bool:
		g, ok := got.(bool)
		return ok && g == w
	case string:
		g, ok := got.(string)
		return ok && g == w
	case []any:
		g, ok := got.([]any)
		if !ok || len(g) != len(w) {
			return false
		}
		for i := range w {
			if !Equal(w[i], g[i]) {
				return false
			}
		}
		return true
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok || len(g) != len(w) {
			return false
		}
		for k, wv := range w {
			gv, ok := g[k]
			if !ok || !Equal(wv, gv) {
				return false
			}
		}
		return true
	}
	return false
}

func Number(v any) (*big.Rat, bool) {
	var s string
	switch n := v.(type) {
	case json.Number:
		s = n.String()
	case int:
		s = strconv.Itoa(n)
	case int64:
		s = strconv.FormatInt(n, 10)
	case uint64:
		s = strconv.FormatUint(n, 10)
	case float64:
		s = strconv.FormatFloat(n, 'g', -1, 64)
	default:
		return nil, false
	}
	r, ok := new(big.Rat).SetString(s)
	return r, ok
}

func FromSegments(segs []Segment) Path {
	return Path{steps: append([]jsonpath.Segment(nil), segs...)}
}
