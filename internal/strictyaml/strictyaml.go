package strictyaml

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

type Error struct {
	Line    int
	Msg     string
	Unknown bool
}

func (e *Error) Error() string {
	if e.Line > 0 {
		return fmt.Sprintf("line %d: %s", e.Line, e.Msg)
	}
	return e.Msg
}

type Errors []*Error

func UnknownKeysOnly(err error) bool {
	var list Errors
	if !errors.As(err, &list) || len(list) == 0 {
		return false
	}
	for _, e := range list {
		if !e.Unknown {
			return false
		}
	}
	return true
}

func (l Errors) Error() string {
	parts := make([]string, len(l))
	for i, e := range l {
		parts[i] = e.Error()
	}
	return strings.Join(parts, "; ")
}

func Decode(data []byte, v any) error {
	doc, errs := parse(data)
	if doc == nil {
		return errs
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(v); err != nil {
		lines, seen := map[int]bool{}, map[Error]bool{}
		for _, e := range errs {
			lines[e.Line] = true
		}
		for _, e := range explain(err, reflect.TypeOf(v)) {
			if !seen[*e] && !(lines[e.Line] && duplicate.MatchString(e.Msg)) {
				seen[*e] = true
				errs = append(errs, e)
			}
		}
	}
	checkText(doc.Content[0], reflect.TypeOf(v), "", &errs)
	if len(errs) == 0 {
		return nil
	}
	once := map[Error]bool{}
	errs = slices.DeleteFunc(errs, func(e *Error) bool {
		dup := once[*e]
		once[*e] = true
		return dup
	})
	slices.SortStableFunc(errs, func(a, b *Error) int { return a.Line - b.Line })
	return errs
}

var (
	unknownField = regexp.MustCompile(`field (\S+) not found in type ([\w.\[\]*]+)`)
	badValue     = regexp.MustCompile("cannot unmarshal !!(\\w+)(?: `([^`]*)`)? into ([\\w.\\[\\]*]+)")
	lineMsg      = regexp.MustCompile(`(?s)^line (\d+): (.*)$`)
	duplicate    = regexp.MustCompile(`already defined at line \d+$|^field \S+ already set in type `)
)

type schema struct {
	where map[string][]string
	keys  map[string][]string
	kinds map[string]string
}

func explain(err error, root reflect.Type) Errors {
	var te *yaml.TypeError
	if !errors.As(err, &te) {
		return Errors{{Msg: err.Error()}}
	}
	sc := schema{where: map[string][]string{}, keys: map[string][]string{}, kinds: map[string]string{}}
	sc.walk(root, "the top level", map[reflect.Type]bool{})
	out := make(Errors, 0, len(te.Errors))
	for _, msg := range te.Errors {
		e := &Error{Msg: msg}
		if m := lineMsg.FindStringSubmatch(msg); m != nil {
			e.Line, _ = strconv.Atoi(m[1])
			e.Msg = m[2]
		}
		e.Unknown = unknownField.FindString(e.Msg) == e.Msg
		e.Msg = sc.explain(e.Msg)
		out = append(out, e)
	}
	return out
}

func (sc schema) explain(msg string) string {
	msg = unknownField.ReplaceAllStringFunc(msg, func(m string) string {
		g := unknownField.FindStringSubmatch(m)
		out := fmt.Sprintf("unknown key %q", g[1])
		if w := sc.where[g[2]]; len(w) > 0 {
			out += " in " + strings.Join(w, " or ")
		}
		if k := sc.keys[g[2]]; len(k) > 0 {
			out += " (allowed: " + strings.Join(k, ", ") + ")"
		}
		return out
	})
	return badValue.ReplaceAllStringFunc(msg, func(m string) string {
		g := badValue.FindStringSubmatch(m)
		want := sc.kinds[g[3]]
		if want == "" {
			want = "another kind of value"
		}
		got := map[string]string{"str": "text", "int": "a number", "float": "a number", "bool": "true or false", "seq": "a list", "map": "a mapping", "null": "null", "timestamp": "a date"}[g[1]]
		if got == "" {
			got = "!!" + g[1]
		}
		switch {
		case g[1] == "str":
			got = fmt.Sprintf("the text %q", g[2])
		case g[2] != "":
			got += " " + g[2]
		}
		return "expected " + want + ", got " + got
	})
}

func (sc schema) walk(t reflect.Type, where string, seen map[reflect.Type]bool) {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	name := t.String()
	if _, ok := sc.kinds[name]; !ok {
		sc.kinds[name] = kindName(t)
	}
	if t.Kind() == reflect.Struct && !contains(sc.where[name], where) {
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

var (
	unmarshaler = reflect.TypeFor[yaml.Unmarshaler]()
	rawNode     = reflect.TypeFor[yaml.Node]()
)

func checkText(n *yaml.Node, t reflect.Type, key string, errs *Errors) {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if n.Kind == yaml.AliasNode || t == rawNode || reflect.PointerTo(t).Implements(unmarshaler) {
		return
	}
	switch t.Kind() {
	case reflect.String:
		if n.Kind != yaml.ScalarNode {
			return
		}
		switch {
		case n.Tag != "!!str":
			*errs = append(*errs, &Error{Line: n.Line, Msg: notText(n)})
		case n.Value == "" && key != "":
			*errs = append(*errs, &Error{Line: n.Line, Msg: fmt.Sprintf("%s is empty text; give it a value, or leave the key out where it is optional", key)})
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if n.Kind != yaml.ScalarNode {
			return
		}
		switch n.Tag {
		case "!!float":
			*errs = append(*errs, &Error{Line: n.Line, Msg: "expected a whole number, got a number " + n.Value})
		case "!!null":
			*errs = append(*errs, &Error{Line: n.Line, Msg: "expected a whole number, got null; give the value, or leave the key out"})
		}
	case reflect.Struct:
		if n.Kind != yaml.MappingNode {
			return
		}
		fields := map[string]reflect.Type{}
		for f := range t.Fields() {
			tag, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
			if tag == "-" || !f.IsExported() {
				continue
			}
			if tag == "" {
				tag = strings.ToLower(f.Name)
			}
			fields[tag] = f.Type
		}
		for i := 0; i+1 < len(n.Content); i += 2 {
			if ft, ok := fields[n.Content[i].Value]; ok {
				checkText(n.Content[i+1], ft, n.Content[i].Value, errs)
			}
		}
	case reflect.Slice, reflect.Array:
		if n.Kind == yaml.SequenceNode {
			for _, c := range n.Content {
				checkText(c, t.Elem(), "", errs)
			}
		}
	case reflect.Map:
		if n.Kind == yaml.MappingNode {
			for i := 1; i < len(n.Content); i += 2 {
				checkText(n.Content[i], t.Elem(), "", errs)
			}
		}
	}
}

func notText(n *yaml.Node) string {
	got := map[string]string{"!!int": "a number", "!!float": "a number", "!!bool": "true or false", "!!null": "null", "!!timestamp": "a date"}[n.Tag]
	if got == "" {
		got = n.Tag
	}
	if n.Tag == "!!null" {
		return "expected text, got null; give the value, or leave the key out"
	}
	return fmt.Sprintf("expected text, got %s (%s); quote it, as %q, if you mean the text", n.Value, got, n.Value)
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

func contains(list []string, s string) bool {
	return slices.Contains(list, s)
}

func Parse(data []byte) (*yaml.Node, error) {
	doc, errs := parse(data)
	if len(errs) > 0 {
		return nil, errs
	}
	return doc, nil
}

func parse(data []byte) (*yaml.Node, Errors) {
	doc, extra, err := read(data)
	switch {
	case errors.Is(err, io.EOF):
		return nil, Errors{{Msg: "empty document"}}
	case err != nil:
		return nil, Errors{syntax(data, err)}
	case extra > 0:
		return nil, Errors{{Line: extra, Msg: "more than one YAML document"}}
	}
	var errs Errors
	check(doc, &errs)
	return doc, errs
}

func read(data []byte) (*yaml.Node, int, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		return nil, 0, err
	}
	var extra yaml.Node
	switch err := dec.Decode(&extra); {
	case err == nil:
		return &doc, extra.Line, nil
	case !errors.Is(err, io.EOF):
		return nil, 0, err
	}
	return &doc, 0, nil
}

func syntax(data []byte, err error) *Error {
	from, msg := problem(err)
	e := &Error{Msg: msg}
	lines := strings.SplitAfter(string(data), "\n")
	lo, hi := min(max(from-1, 0), len(lines)-1), len(lines)
	for hi-lo > 1 {
		mid := (lo + hi) / 2
		if _, _, err := read([]byte(strings.Join(lines[:mid], ""))); err != nil && sameProblem(err, msg) {
			hi = mid
		} else {
			lo = mid
		}
	}
	e.Line = hi
	if hint := flowPathHint(data, from); hint != "" {
		e.Msg += hint
	} else {
		e.Msg += "; correct the YAML on that line, such as its indentation, a missing colon or an unclosed quote or bracket"
	}
	e.Msg += "; reading the YAML stopped at that line, so nothing else in this file is checked until it is fixed"
	return e
}

func problem(err error) (int, string) {
	msg := strings.TrimPrefix(err.Error(), "yaml: ")
	if m := lineMsg.FindStringSubmatch(msg); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n, m[2]
	}
	return 0, msg
}

func sameProblem(err error, msg string) bool {
	_, got := problem(err)
	return got == msg
}

var (
	flowPath = regexp.MustCompile(`(?:[{,]|: )[ \t]*(\$\.[^\s:'"{}\[\],]*\[[^\s:'"{},]*)`)
)

const flowWindow = 20

func flowPathHint(data []byte, line int) string {
	lines := strings.Split(string(data), "\n")
	from, to, window := 0, len(lines), false
	if line > 0 {
		from, to, window = max(line-1, 0), min(line+flowWindow, len(lines)), true
	}
	brace := false
	for i := from; i < to; i++ {
		for _, loc := range flowPath.FindAllStringSubmatchIndex(lines[i], -1) {
			if brace || strings.Contains(lines[i][:loc[2]], "{") {
				p := lines[i][loc[2]:loc[3]]
				return fmt.Sprintf("; on line %d, %s is a path holding [ inside { }, where [ and ] end text that isn't quoted: quote it, as \"%s\"", i+1, p, p)
			}
		}
		brace = window && (brace || strings.Contains(lines[i], "{"))
	}
	return ""
}

func check(n *yaml.Node, errs *Errors) {
	add := func(line int, format string, args ...any) {
		*errs = append(*errs, &Error{Line: line, Msg: fmt.Sprintf(format, args...)})
	}
	switch {
	case n.Anchor != "":
		add(n.Line, "anchor &%s is not allowed: one anchor edit could change many scenarios while the diff shows one line; write the repeated part out in full", n.Anchor)
	case n.Kind == yaml.AliasNode:
		add(n.Line, "alias is not allowed: one anchor edit could change many scenarios while the diff shows one line; write the repeated part out in full")
		return
	}
	if n.Style&yaml.TaggedStyle != 0 {
		add(n.Line, "explicit tag %s is not allowed", n.Tag)
	}
	if n.Kind == yaml.MappingNode {
		seen := make(map[string]int, len(n.Content)/2)
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i]
			switch {
			case k.Kind != yaml.ScalarNode:
				add(k.Line, "mapping keys must be scalars")
				continue
			case k.Tag == "!!merge":
				add(k.Line, "merge key << is not allowed")
			}
			if first, dup := seen[k.Value]; dup {
				add(k.Line, "duplicate key %q (first at line %d)", k.Value, first)
			} else {
				seen[k.Value] = k.Line
			}
		}
	}
	for _, c := range n.Content {
		check(c, errs)
	}
}
