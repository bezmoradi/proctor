package discover

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

type fileSource struct {
	from string
	data []byte
}

type fileValue struct {
	edits   []fileEdit
	content []byte
	problem string
}

type pathStep struct {
	key   string
	index int
	isKey bool
}

type fileEdit struct {
	op    string
	path  []pathStep
	value string
}

const (
	editDelete = "delete"
	editSet    = "set"
	editAdd    = "add"
	unknownKey = "proctor_discover_"
)

var editValues = []string{`""`, "0", "-1", "2147483648", "9223372036854775807", "-9223372036854775808", "1.5", "true", "null", "[]", "{}", "x"}

var plainKey = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*$`)

func (e fileEdit) String() string {
	var b strings.Builder
	b.WriteString("$")
	for _, s := range e.path {
		switch {
		case !s.isKey:
			fmt.Fprintf(&b, "[%d]", s.index)
		case plainKey.MatchString(s.key):
			b.WriteString("." + s.key)
		default:
			b.WriteString("[" + strconv.Quote(s.key) + "]")
		}
	}
	switch e.op {
	case editDelete:
		return "delete " + b.String()
	case editSet:
		return "set " + b.String() + " to " + e.value
	}
	return "add " + b.String() + "." + e.value + ": x"
}

func (f *fileSource) parse() (*yaml.Node, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(f.data, &doc); err != nil {
		return nil, err
	}
	if len(doc.Content) == 0 {
		return nil, fmt.Errorf("%s is empty", f.from)
	}
	return &doc, nil
}

func (f *fileSource) edited(g *gen, n int) *fileValue {
	doc, err := f.parse()
	if err != nil {
		return &fileValue{problem: err.Error()}
	}
	var edits []fileEdit
	for i := range n {
		e, ok := randomEdit(g, doc.Content[0], i+1)
		if !ok {
			break
		}
		if applyEdit(doc.Content[0], e) {
			edits = append(edits, e)
		}
	}
	return rendered(doc, edits)
}

func (f *fileSource) apply(edits []fileEdit) *fileValue {
	doc, err := f.parse()
	if err != nil {
		return &fileValue{problem: err.Error()}
	}
	for _, e := range edits {
		if !applyEdit(doc.Content[0], e) {
			return nil
		}
	}
	return rendered(doc, edits)
}

func rendered(doc *yaml.Node, edits []fileEdit) *fileValue {
	content, err := encodeYAML(doc)
	if err != nil {
		return &fileValue{edits: edits, problem: err.Error()}
	}
	return &fileValue{edits: edits, content: content}
}

type spot struct {
	path []pathStep
	node *yaml.Node
}

func spots(root *yaml.Node) (mappings, values []spot) {
	var walk func(n *yaml.Node, path []pathStep)
	walk = func(n *yaml.Node, path []pathStep) {
		switch n.Kind {
		case yaml.MappingNode:
			mappings = append(mappings, spot{path: path, node: n})
			for i := 0; i+1 < len(n.Content); i += 2 {
				p := append(append([]pathStep{}, path...), pathStep{key: n.Content[i].Value, isKey: true})
				values = append(values, spot{path: p, node: n.Content[i+1]})
				walk(n.Content[i+1], p)
			}
		case yaml.SequenceNode:
			for i, c := range n.Content {
				p := append(append([]pathStep{}, path...), pathStep{index: i})
				values = append(values, spot{path: p, node: c})
				walk(c, p)
			}
		}
	}
	walk(root, nil)
	return mappings, values
}

func randomEdit(g *gen, root *yaml.Node, ordinal int) (fileEdit, bool) {
	mappings, values := spots(root)
	var keyed []spot
	for _, v := range values {
		if v.path[len(v.path)-1].isKey {
			keyed = append(keyed, v)
		}
	}
	first := g.intn(3)
	for k := range 3 {
		switch (first + k) % 3 {
		case 0:
			if len(keyed) > 0 {
				return fileEdit{op: editDelete, path: keyed[g.intn(len(keyed))].path}, true
			}
		case 1:
			if len(values) > 0 {
				return fileEdit{op: editSet, path: values[g.intn(len(values))].path, value: editValues[g.intn(len(editValues))]}, true
			}
		default:
			if len(mappings) > 0 {
				return fileEdit{op: editAdd, path: mappings[g.intn(len(mappings))].path, value: unknownKey + strconv.Itoa(ordinal)}, true
			}
		}
	}
	return fileEdit{}, false
}

func find(root *yaml.Node, path []pathStep) (parent *yaml.Node, at int, ok bool) {
	n := root
	for i, s := range path {
		at = -1
		switch {
		case s.isKey && n.Kind == yaml.MappingNode:
			for j := 0; j+1 < len(n.Content); j += 2 {
				if n.Content[j].Value == s.key {
					at = j + 1
					break
				}
			}
		case !s.isKey && n.Kind == yaml.SequenceNode && s.index < len(n.Content):
			at = s.index
		}
		if at < 0 {
			return nil, 0, false
		}
		if i == len(path)-1 {
			return n, at, true
		}
		n = n.Content[at]
	}
	return nil, 0, false
}

func applyEdit(root *yaml.Node, e fileEdit) bool {
	switch e.op {
	case editAdd:
		target := root
		if len(e.path) > 0 {
			parent, at, ok := find(root, e.path)
			if !ok {
				return false
			}
			target = parent.Content[at]
		}
		if target.Kind != yaml.MappingNode {
			return false
		}
		for j := 0; j+1 < len(target.Content); j += 2 {
			if target.Content[j].Value == e.value {
				return false
			}
		}
		target.Content = append(target.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: e.value}, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "x"})
		return true
	case editDelete:
		parent, at, ok := find(root, e.path)
		if !ok || parent.Kind != yaml.MappingNode {
			return false
		}
		parent.Content = append(parent.Content[:at-1], parent.Content[at+1:]...)
		return true
	}
	parent, at, ok := find(root, e.path)
	if !ok {
		return false
	}
	var v yaml.Node
	if err := yaml.Unmarshal([]byte(e.value), &v); err != nil || len(v.Content) == 0 {
		return false
	}
	parent.Content[at] = v.Content[0]
	return true
}
