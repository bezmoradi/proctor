package simyaml

import (
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

type LoadError struct {
	Line int
	Msg  string
}

func (e *LoadError) Error() string {
	if e.Line > 0 {
		return fmt.Sprintf("line %d: %s", e.Line, e.Msg)
	}
	return e.Msg
}

func NodeErrAt(n *yaml.Node, format string, args ...any) *LoadError {
	line := 0
	if n != nil {
		line = n.Line
	}
	return &LoadError{Line: line, Msg: fmt.Sprintf(format, args...)}
}

func Bool(n *yaml.Node, key string) error {
	if n == nil || n.Kind == yaml.ScalarNode && n.Tag == "!!bool" {
		return nil
	}
	return NodeErrAt(n, "%s must be true or false; leave the key out for its default", key)
}

func Child(n *yaml.Node, key string) *yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

func Item(n *yaml.Node, i int) *yaml.Node {
	if n == nil || n.Kind != yaml.SequenceNode || i >= len(n.Content) {
		return n
	}
	return n.Content[i]
}

func OrNode(n, fallback *yaml.Node) *yaml.Node {
	if n != nil {
		return n
	}
	return fallback
}

var (
	unknownField = regexp.MustCompile(`field (\S+) not found in type ([\w.\[\]*]+)`)
	badValue     = regexp.MustCompile("(?s)^(.*)cannot unmarshal !!(\\w+)(?: `(.*)`)? into ([^`]+)$")
)

const (
	yamlCutLen  = 10
	yamlCutMark = "..."
)

type shape struct {
	where map[string][]string
	keys  map[string][]string
	kinds map[string]string
}

func Explain(err error, root reflect.Type) string {
	sc := shape{where: map[string][]string{}, keys: map[string][]string{}, kinds: map[string]string{}}
	sc.walk(root, "the top level", map[reflect.Type]bool{})
	lines := strings.Split(strings.TrimPrefix(err.Error(), "yaml: unmarshal errors:\n  "), "\n  ")
	for i, line := range lines {
		lines[i] = sc.explainLine(line)
	}
	return strings.Join(lines, "; ")
}

func (sc shape) explainLine(line string) string {
	if g := unknownField.FindStringSubmatch(line); g != nil {
		out := fmt.Sprintf("unknown key %q", g[1])
		if w := sc.where[g[2]]; len(w) > 0 {
			out += " in " + strings.Join(w, " or ")
		}
		if k := sc.keys[g[2]]; len(k) > 0 {
			out += " (allowed: " + strings.Join(k, ", ") + ")"
		}
		return strings.Replace(line, g[0], out, 1)
	}
	g := badValue.FindStringSubmatch(line)
	if g == nil {
		return line
	}
	want := sc.kinds[g[4]]
	if want == "" {
		want = "another kind of value"
	}
	got := map[string]string{"str": "text", "int": "a number", "float": "a number", "bool": "true or false", "seq": "a list", "map": "a mapping", "null": "null", "timestamp": "a date"}[g[2]]
	if got == "" {
		got = "!!" + g[2]
	}
	shown, cut := g[3], len(g[3]) == yamlCutLen && strings.HasSuffix(g[3], yamlCutMark)
	start := strings.TrimSuffix(shown, yamlCutMark)
	switch {
	case cut && g[2] == "str":
		got = fmt.Sprintf("text that starts with %q", start)
	case cut:
		got += " that starts with " + start
	case g[2] == "str":
		got = fmt.Sprintf("the text %q", shown)
	case g[2] == "bool" && shown != "":
		got = shown
	case shown != "":
		got += " " + shown
	}
	return g[1] + "expected " + want + ", got " + got
}

func (sc shape) walk(t reflect.Type, where string, seen map[reflect.Type]bool) {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	name := t.String()
	if _, ok := sc.kinds[name]; !ok {
		sc.kinds[name] = kindName(t)
	}
	if t.Kind() == reflect.Struct && !slices.Contains(sc.where[name], where) {
		sc.where[name] = append(sc.where[name], where)
	}
	switch t.Kind() {
	case reflect.Slice, reflect.Array, reflect.Map:
		sc.walk(t.Elem(), where, seen)
	case reflect.Struct:
		if seen[t] {
			return
		}
		seen[t] = true
		if t.PkgPath() != "" && strings.HasPrefix(t.PkgPath(), "go.yaml.in/") {
			return
		}
		for f := range t.Fields() {
			tag, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
			if tag == "-" || !f.IsExported() {
				continue
			}
			if tag == "" {
				tag = strings.ToLower(f.Name)
			}
			sc.keys[name] = append(sc.keys[name], tag)
			sc.walk(f.Type, tag, seen)
		}
	}
}

func kindName(t reflect.Type) string {
	switch t.Kind() {
	case reflect.Struct, reflect.Map:
		return "a mapping"
	case reflect.Slice, reflect.Array:
		return "a list"
	case reflect.String:
		return "text"
	case reflect.Bool:
		return "true or false"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "a whole number"
	case reflect.Float32, reflect.Float64:
		return "a number"
	}
	return "a value"
}
