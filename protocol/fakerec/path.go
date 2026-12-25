package fakerec

import (
	"reflect"
	"slices"

	"github.com/bezmoradi/proctor/protocol/jsonpath"
)

type Path struct {
	src  string
	segs []jsonpath.Segment
}

func ParsePath(s string) (Path, error) {
	segs, err := jsonpath.ParseSelector(s)
	if err != nil {
		return Path{}, err
	}
	return Path{src: s, segs: segs}, nil
}

func (p Path) String() string { return p.src }

func (p Path) Same(q Path) bool { return reflect.DeepEqual(p.segs, q.segs) }

func SamePath(a, b string) bool {
	p, err := ParsePath(a)
	if err != nil {
		return false
	}
	q, err := ParsePath(b)
	return err == nil && p.Same(q)
}

func (p Path) Head() (string, bool) {
	if len(p.segs) == 0 || !plainSegment(p.segs[0]) {
		return "", false
	}
	return p.segs[0].Name, true
}

func (p Path) Plain() bool {
	for _, seg := range p.segs {
		if !plainSegment(seg) {
			return false
		}
	}
	return true
}

func (p Path) FromEnd() bool { return fromEnd(p.segs) }

func fromEnd(segs []jsonpath.Segment) bool {
	return slices.ContainsFunc(segs, func(seg jsonpath.Segment) bool {
		if seg.Filter == nil {
			return seg.IsIndex && seg.Index < 0
		}
		return slices.ContainsFunc(seg.Filter.Conds, func(c jsonpath.Cond) bool { return fromEnd(c.Path) })
	})
}

func (p Path) Select(doc any) []any {
	return selectPath(doc, p.segs)
}

func plainSegment(seg jsonpath.Segment) bool {
	return !seg.IsIndex && !seg.Wildcard && seg.Filter == nil
}

func picks(f *jsonpath.Filter, el any) bool {
	for _, c := range f.Conds {
		got := selectPath(el, c.Path)
		if len(got) != 1 || !JSONEqual(c.Value, got[0]) {
			return false
		}
	}
	return true
}

func selectPath(doc any, segs []jsonpath.Segment) []any {
	cur := []any{doc}
	for _, seg := range segs {
		var next []any
		for _, v := range cur {
			switch {
			case seg.Wildcard:
				if arr, ok := v.([]any); ok {
					next = append(next, arr...)
				}
			case seg.Filter != nil:
				arr, ok := v.([]any)
				if !ok {
					continue
				}
				for _, el := range arr {
					if picks(seg.Filter, el) {
						next = append(next, el)
					}
				}
			case seg.IsIndex:
				arr, ok := v.([]any)
				if !ok {
					continue
				}
				n := seg.Index
				if n < 0 {
					n += len(arr)
				}
				if n >= 0 && n < len(arr) {
					next = append(next, arr[n])
				}
			default:
				if obj, ok := v.(map[string]any); ok {
					if e, ok := obj[seg.Name]; ok {
						next = append(next, e)
					}
				}
			}
		}
		cur = next
		if len(cur) == 0 {
			return nil
		}
	}
	return cur
}
