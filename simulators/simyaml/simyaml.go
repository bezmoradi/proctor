package simyaml

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/bezmoradi/proctor/protocol/duration"
)

type Path []any

func (p Path) Key(k string) Path { return append(append(Path(nil), p...), k) }

func (p Path) Index(i int) Path { return append(append(Path(nil), p...), i) }

func (p Path) String() string {
	var b strings.Builder
	for _, s := range p {
		switch x := s.(type) {
		case int:
			fmt.Fprintf(&b, "[%d]", x)
		case string:
			if b.Len() > 0 {
				b.WriteByte('.')
			}
			b.WriteString(x)
		}
	}
	if b.Len() == 0 {
		return "the top level"
	}
	return b.String()
}

type SpecError struct {
	At   Path
	Msg  string
	Line int
}

func (e *SpecError) Error() string {
	if e.Line > 0 {
		return fmt.Sprintf("line %d: %s: %s", e.Line, e.At, e.Msg)
	}
	return fmt.Sprintf("%s: %s", e.At, e.Msg)
}

func ErrAt(at Path, format string, args ...any) *SpecError {
	return &SpecError{At: at, Msg: fmt.Sprintf(format, args...)}
}

func Object(v any, at Path, what string, allowed ...string) (map[string]any, *SpecError) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, ErrAt(at, "%s must be a mapping", what)
	}
	for _, k := range SortedKeys(m) {
		if !slices.Contains(allowed, k) {
			return nil, ErrAt(at.Key(k), "unknown key (allowed: %s)", strings.Join(allowed, ", "))
		}
	}
	return m, nil
}

func List(v any, at Path, what string, most int) ([]any, *SpecError) {
	l, ok := v.([]any)
	if !ok {
		return nil, ErrAt(at, "%s must be a list", what)
	}
	if len(l) > most {
		return nil, ErrAt(at, "%s holds %d items; at most %d", what, len(l), most)
	}
	return l, nil
}

func Text(v any, at Path, what string) (string, *SpecError) {
	s, ok := v.(string)
	if !ok {
		return "", ErrAt(at, "%s must be text", what)
	}
	return s, nil
}

func Whole(v any, at Path, what string, least, most int64) (int, *SpecError) {
	n, ok := v.(json.Number)
	if ok {
		if i, err := strconv.ParseInt(n.String(), 10, 64); err == nil && i >= least && i <= most {
			return int(i), nil
		}
	}
	return 0, ErrAt(at, "%s must be a whole number from %d to %d", what, least, most)
}

func Duration(v any, at Path, what string, least, most time.Duration, example string) (time.Duration, *SpecError) {
	s, ok := v.(string)
	if ok {
		if d, err := duration.Parse(s); err == nil && d >= least && d <= most {
			return d, nil
		}
	}
	return 0, ErrAt(at, "%s must be a duration from %s to %s, such as %s", what, short(least), short(most), example)
}

func short(d time.Duration) string {
	switch {
	case d >= time.Hour && d%time.Hour == 0:
		return fmt.Sprintf("%dh", d/time.Hour)
	case d >= time.Minute && d%time.Minute == 0:
		return fmt.Sprintf("%dm", d/time.Minute)
	case d >= time.Second && d%time.Second == 0:
		return fmt.Sprintf("%ds", d/time.Second)
	}
	return d.String()
}

func SortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func ParseStrict(data []byte) (*yaml.Node, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, &LoadError{Msg: "empty document"}
		}
		return nil, &LoadError{Msg: err.Error()}
	}
	var extra yaml.Node
	switch err := dec.Decode(&extra); {
	case err == nil:
		return nil, &LoadError{Line: extra.Line, Msg: "more than one YAML document"}
	case !errors.Is(err, io.EOF):
		return nil, &LoadError{Msg: err.Error()}
	}
	if err := checkStrict(&doc); err != nil {
		return nil, err
	}
	if len(doc.Content) == 0 {
		return nil, &LoadError{Msg: "empty document"}
	}
	return &doc, nil
}

func checkStrict(n *yaml.Node) error {
	if n.Anchor != "" {
		return &LoadError{Line: n.Line, Msg: fmt.Sprintf("anchor &%s is not allowed; write the repeated part out in full", n.Anchor)}
	}
	if n.Kind == yaml.AliasNode {
		return &LoadError{Line: n.Line, Msg: "alias is not allowed; write the repeated part out in full"}
	}
	if n.Style&yaml.TaggedStyle != 0 {
		return &LoadError{Line: n.Line, Msg: fmt.Sprintf("explicit tag %s is not allowed", n.Tag)}
	}
	if n.Kind == yaml.MappingNode {
		seen := make(map[string]int, len(n.Content)/2)
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i]
			if k.Kind != yaml.ScalarNode {
				return &LoadError{Line: k.Line, Msg: "mapping keys must be scalars"}
			}
			if k.Tag == "!!merge" {
				return &LoadError{Line: k.Line, Msg: "merge key << is not allowed"}
			}
			if first, dup := seen[k.Value]; dup {
				return &LoadError{Line: k.Line, Msg: fmt.Sprintf("duplicate key %q (first at line %d)", k.Value, first)}
			}
			seen[k.Value] = k.Line
		}
	}
	for _, c := range n.Content {
		if err := checkStrict(c); err != nil {
			return err
		}
	}
	return nil
}

func NodeJSON(n *yaml.Node) (any, error) {
	switch n.Kind {
	case yaml.ScalarNode:
		switch n.ShortTag() {
		case "!!null":
			return nil, nil
		case "!!bool":
			var b bool
			if err := n.Decode(&b); err != nil {
				return nil, fmt.Errorf("line %d: %v", n.Line, err)
			}
			return b, nil
		case "!!int":
			var i int64
			if err := n.Decode(&i); err == nil {
				return json.Number(strconv.FormatInt(i, 10)), nil
			}
			var f float64
			if err := n.Decode(&f); err != nil {
				return nil, fmt.Errorf("line %d: %v", n.Line, err)
			}
			return json.Number(strconv.FormatFloat(f, 'g', -1, 64)), nil
		case "!!float":
			var f float64
			if err := n.Decode(&f); err != nil {
				return nil, fmt.Errorf("line %d: %v", n.Line, err)
			}
			if math.IsNaN(f) || math.IsInf(f, 0) {
				return nil, fmt.Errorf("line %d: %s is not a JSON number", n.Line, n.Value)
			}
			return json.Number(strconv.FormatFloat(f, 'g', -1, 64)), nil
		case "!!str":
			return n.Value, nil
		default:
			return nil, fmt.Errorf("line %d: %s values aren't JSON; quote %q to make it text", n.Line, n.ShortTag(), n.Value)
		}
	case yaml.MappingNode:
		out := make(map[string]any, len(n.Content)/2)
		for i := 0; i+1 < len(n.Content); i += 2 {
			v, err := NodeJSON(n.Content[i+1])
			if err != nil {
				return nil, err
			}
			out[n.Content[i].Value] = v
		}
		return out, nil
	case yaml.SequenceNode:
		out := make([]any, 0, len(n.Content))
		for _, c := range n.Content {
			v, err := NodeJSON(c)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	}
	return nil, fmt.Errorf("line %d: not a JSON value", n.Line)
}

func LineOf(n *yaml.Node, at Path) int {
	line := n.Line
	for _, s := range at {
		switch x := s.(type) {
		case string:
			if n.Kind != yaml.MappingNode {
				return line
			}
			found := false
			for i := 0; i+1 < len(n.Content); i += 2 {
				if n.Content[i].Value == x {
					line, n, found = n.Content[i].Line, n.Content[i+1], true
					break
				}
			}
			if !found {
				return line
			}
		case int:
			if n.Kind != yaml.SequenceNode || x >= len(n.Content) {
				return line
			}
			n = n.Content[x]
			line = n.Line
		}
	}
	return line
}
