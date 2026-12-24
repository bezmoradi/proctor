package expr

import (
	"fmt"
	"strings"

	"github.com/bezmoradi/proctor/protocol/jsonpath"
)

func ParseQuery(s string) (Path, error) {
	steps, err := jsonpath.ParseQuery(s)
	return Path{steps: steps}, err
}

func ParseSelector(s string) (Path, error) {
	steps, err := jsonpath.ParseSelector(s)
	return Path{steps: steps}, err
}

func ParseRelativeQuery(s string) (Path, error) {
	steps, err := jsonpath.ParseRelativeQuery(s)
	return Path{steps: steps}, err
}

func CanonicalQuery(s string) (string, bool) {
	p, err := ParseQuery(s)
	if err != nil {
		return "", false
	}
	return p.String(), true
}

func CanonicalRelativeQuery(s string) (string, bool) {
	p, err := ParseRelativeQuery(s)
	if err != nil {
		return "", false
	}
	return p.Relative(), true
}

func (p Path) Query() bool { return jsonpath.Query(p.steps) }

func (p Path) Filters() []int {
	var out []int
	for i, st := range p.steps {
		if st.Filter != nil {
			out = append(out, i)
		}
	}
	return out
}

func (p Path) FilterTexts() []string {
	var out []string
	for _, st := range p.steps {
		if st.Filter == nil {
			continue
		}
		for _, c := range st.Filter.Conds {
			if c.Text {
				out = append(out, c.Value.(string))
			}
		}
	}
	return out
}

func (p Path) Bind(v Vars) (Path, error) {
	if len(p.Filters()) == 0 {
		return p, nil
	}
	out := Path{steps: append([]jsonpath.Segment(nil), p.steps...)}
	for i, st := range out.steps {
		if st.Filter == nil {
			continue
		}
		f := jsonpath.Filter{Conds: append([]jsonpath.Cond(nil), st.Filter.Conds...)}
		for j, c := range f.Conds {
			if !c.Text {
				continue
			}
			val, err := v.Value(c.Value.(string))
			if err != nil {
				return p, fmt.Errorf("the filter %s: %v", jsonpath.String(p.steps[i : i+1])[1:], err)
			}
			f.Conds[j].Value, f.Conds[j].Text = val, false
		}
		out.steps[i].Filter = &f
	}
	return out, nil
}

type Miss struct {
	List    string
	Filter  string
	Len     int
	Matches []int
	NotList string
}

func (m Miss) Error() string {
	switch {
	case m.NotList != "":
		return fmt.Sprintf("%s is %s, not a list, so the filter %s picks no element", m.List, m.NotList, m.Filter)
	case len(m.Matches) == 0:
		return m.none() + "; it must pick exactly one"
	}
	at := make([]string, len(m.Matches))
	for i, n := range m.Matches {
		at[i] = fmt.Sprintf("[%d]", n)
	}
	return fmt.Sprintf("the filter %s picks %d of the %d elements of %s, %s; it must pick exactly one, so filter on a value only one element has, such as one holding ${run.id}", m.Filter, len(m.Matches), m.Len, m.List, strings.Join(at, ", "))
}

func (m Miss) NonePicked() string {
	if m.NotList != "" {
		return m.Error()
	}
	return m.none()
}

func (m Miss) none() string {
	switch m.Len {
	case 0:
		return fmt.Sprintf("the filter %s picks no element, since %s is empty", m.Filter, m.List)
	case 1:
		return fmt.Sprintf("the filter %s doesn't pick the 1 element of %s", m.Filter, m.List)
	}
	return fmt.Sprintf("the filter %s picks none of the %d elements of %s", m.Filter, m.Len, m.List)
}

type Selection struct {
	Value   any
	Found   bool
	At      Path
	Reached int
	Miss    *Miss
}

func (p Path) Lookup(doc any) Selection {
	return p.lookup(doc, true)
}

func (p Path) lookup(doc any, track bool) Selection {
	cur := doc
	at := Path{}
	step := func(seg jsonpath.Segment) {
		if track {
			at.steps = append(at.steps, seg)
		}
	}
	for i, st := range p.steps {
		switch {
		case st.Filter != nil:
			arr, ok := cur.([]any)
			if !ok {
				return Selection{At: at, Reached: i, Miss: &Miss{List: at.String(), Filter: jsonpath.String(p.steps[i : i+1])[1:], NotList: KindOf(cur)}}
			}
			var hits []int
			for n, el := range arr {
				if picks(st.Filter, el) {
					hits = append(hits, n)
				}
			}
			if len(hits) != 1 {
				return Selection{At: at, Reached: i, Miss: &Miss{List: at.String(), Filter: jsonpath.String(p.steps[i : i+1])[1:], Len: len(arr), Matches: hits}}
			}
			cur = arr[hits[0]]
			step(jsonpath.Segment{Index: hits[0], IsIndex: true})
		case st.Wildcard:
			return Selection{At: at, Reached: i}
		case st.IsIndex:
			arr, ok := cur.([]any)
			n := st.Index
			if ok && n < 0 {
				n += len(arr)
			}
			if !ok || n < 0 || n >= len(arr) {
				return Selection{At: at, Reached: i}
			}
			cur = arr[n]
			step(jsonpath.Segment{Index: n, IsIndex: true})
		default:
			obj, ok := cur.(map[string]any)
			if !ok {
				return Selection{At: at, Reached: i}
			}
			v, ok := obj[st.Name]
			if !ok {
				return Selection{At: at, Reached: i}
			}
			cur = v
			step(st)
		}
	}
	return Selection{Value: cur, Found: true, At: at, Reached: len(p.steps)}
}

func KindOf(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case string:
		return "text"
	case bool:
		return "a boolean"
	case map[string]any:
		return "an object"
	case []any:
		return "a list"
	}
	if _, ok := Number(v); ok {
		return "a number"
	}
	return "another kind of value"
}

type ElementCond struct {
	Operand string
	Literal string
	OfList  bool
}

func (p Path) ElementFilter() (string, []ElementCond, bool) {
	n := len(p.steps)
	if n == 0 || p.steps[n-1].Filter == nil {
		return "", nil, false
	}
	var conds []ElementCond
	for _, c := range p.steps[n-1].Filter.Conds {
		conds = append(conds, ElementCond{Operand: jsonpath.Relative(c.Path), Literal: c.Literal, OfList: len(c.Path) > 0 && c.Path[0].IsIndex})
	}
	return jsonpath.String(p.steps[:n-1]), conds, true
}

func picks(f *jsonpath.Filter, el any) bool {
	for _, c := range f.Conds {
		if got := (Path{steps: c.Path}).lookup(el, false); !got.Found || !Equal(c.Value, got.Value) {
			return false
		}
	}
	return true
}

func PathOf(segs []Segment) Path {
	return Path{steps: append([]jsonpath.Segment(nil), segs...)}
}

func SegmentText(s Segment) string {
	return jsonpath.String([]jsonpath.Segment{s})[1:]
}

type Filter = jsonpath.Filter

func Plain(name string) bool { return jsonpath.Plain(name) }

func (p Path) LookupEach(doc any) ([]Selection, *Miss) {
	var out []Selection
	var miss *Miss
	var walk func(cur any, i int, at Path)
	walk = func(cur any, i int, at Path) {
		for ; i < len(p.steps); i++ {
			st := p.steps[i]
			if st.Filter == nil {
				j := i
				for j < len(p.steps) && p.steps[j].Filter == nil {
					j++
				}
				part := Path{steps: p.steps[i:j]}.lookup(cur, true)
				at = Path{steps: append(append([]jsonpath.Segment(nil), at.steps...), part.At.steps...)}
				if !part.Found {
					out = append(out, Selection{At: at, Reached: i + part.Reached})
					return
				}
				cur, i = part.Value, j-1
				continue
			}
			arr, ok := cur.([]any)
			if !ok {
				if miss == nil {
					miss = &Miss{List: at.String(), Filter: jsonpath.String(p.steps[i : i+1])[1:], NotList: KindOf(cur)}
				}
				return
			}
			var hits []int
			for n, el := range arr {
				if picks(st.Filter, el) {
					hits = append(hits, n)
				}
			}
			if len(hits) == 0 {
				if miss == nil {
					miss = &Miss{List: at.String(), Filter: jsonpath.String(p.steps[i : i+1])[1:], Len: len(arr)}
				}
				return
			}
			for _, n := range hits {
				next := Path{steps: append(append([]jsonpath.Segment(nil), at.steps...), jsonpath.Segment{Index: n, IsIndex: true})}
				walk(arr[n], i+1, next)
			}
			return
		}
		out = append(out, Selection{Value: cur, Found: true, At: at, Reached: len(p.steps)})
	}
	walk(doc, 0, Path{})
	return out, miss
}
