package expr

import (
	"fmt"
	"maps"
	"slices"

	"github.com/bezmoradi/proctor/protocol/jsonpath"
)

func (p Path) ValueAt(doc any) (any, error) {
	cur := doc
	for _, s := range p.steps {
		next, err := child(cur, s)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p.String(), err)
		}
		cur = next
	}
	return cur, nil
}

func (p Path) SetAt(doc any, v any) (any, error) {
	out, err := setAt(doc, p.steps, v)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", p.String(), err)
	}
	return out, nil
}

func child(doc any, s jsonpath.Segment) (any, error) {
	switch {
	case s.Wildcard || s.Filter != nil:
		return nil, fmt.Errorf("a wildcard or a filter doesn't name one value")
	case s.IsIndex:
		list, ok := doc.([]any)
		if !ok || s.Index < 0 || s.Index >= len(list) {
			return nil, fmt.Errorf("there is no item [%d]", s.Index)
		}
		return list[s.Index], nil
	}
	m, ok := doc.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("there is no key %s", s.Name)
	}
	v, ok := m[s.Name]
	if !ok {
		return nil, fmt.Errorf("there is no key %s", s.Name)
	}
	return v, nil
}

func setAt(doc any, segs []jsonpath.Segment, v any) (any, error) {
	if len(segs) == 0 {
		return v, nil
	}
	s := segs[0]
	old, err := child(doc, s)
	if err != nil {
		return nil, err
	}
	next, err := setAt(old, segs[1:], v)
	if err != nil {
		return nil, err
	}
	if s.IsIndex {
		list := slices.Clone(doc.([]any))
		list[s.Index] = next
		return list, nil
	}
	m := maps.Clone(doc.(map[string]any))
	m[s.Name] = next
	return m, nil
}
