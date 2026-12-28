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

	"github.com/bezmoradi/proctor/protocol/duration"
	"github.com/bezmoradi/proctor/protocol/exact"
	protoschema "github.com/bezmoradi/proctor/protocol/schema"
)

type Error struct {
	Line    int
	Msg     string
	Unknown bool
	Where   string
	at      []int
	render  func(path string) string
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
	return DecodeRoot(data, "", v)
}

func DecodeRoot(data []byte, root string, v any) error {
	return Read(data).decode(v, root)
}

type Document struct {
	doc  *document
	errs Errors
}

func Read(data []byte) *Document {
	doc, errs := parse(data)
	return &Document{doc: doc, errs: errs}
}

func (d *Document) Node() (*yaml.Node, error) {
	if len(d.errs) > 0 {
		return nil, d.errs
	}
	root := d.doc.root
	return &yaml.Node{Kind: yaml.DocumentNode, Line: root.Line, Column: root.Column, Content: []*yaml.Node{root}}, nil
}

func (d *Document) Decode(v any) error {
	return d.decode(v, "")
}

func (d *Document) decode(v any, root string) error {
	if d.doc == nil {
		return d.errs
	}
	return d.doc.into(v, root, slices.Clone(d.errs))
}

func DecodeDocument(data []byte, v any) (*yaml.Node, error) {
	doc, errs := parse(data)
	if doc == nil {
		return nil, errs
	}
	return doc.root, doc.into(v, "", errs)
}

func (d *document) into(v any, root string, errs Errors) error {
	errs = d.fill(v, errs)
	place(errs, d.root, root)
	return finish(errs)
}

func DecodeNode(n, lines *yaml.Node, base string, v any) error {
	data, err := yaml.Marshal(n)
	if err != nil {
		return Errors{{Line: lines.Line, Msg: fmt.Sprintf("%s can't be written as YAML to be read: %v", located(base, ""), err)}}
	}
	doc, errs := parse(data)
	if doc == nil {
		for _, e := range errs {
			e.Line = lines.Line
		}
		return errs
	}
	errs = doc.fill(v, errs)
	for _, e := range errs {
		at := e.at
		e.Line = lines.Line
		if e.render == nil {
			continue
		}
		_, path := follow(n, at, base)
		if l, _ := follow(lines, at, ""); l != nil && l.Line > 0 {
			e.Line = l.Line
		}
		e.Msg, e.Where, e.render, e.at = e.render(path), path, nil, nil
	}
	return finish(errs)
}

func (d *document) fill(v any, errs Errors) Errors {
	if err := d.decode(v); err != nil {
		lines, seen := map[int]bool{}, map[string]bool{}
		for _, e := range errs {
			lines[e.Line] = true
		}
		for _, e := range explain(err, reflect.TypeOf(v), d.root) {
			k := fmt.Sprintf("%d\x00%s", e.Line, e.Msg)
			if !seen[k] && !(lines[e.Line] && duplicate.MatchString(e.Msg)) {
				seen[k] = true
				errs = append(errs, e)
			}
		}
	}
	checkText(d.root, reflect.TypeOf(v), nil, "", errs.add)
	told := map[int]bool{}
	for _, e := range errs {
		told[e.Line] = true
	}
	checkValues(d.root, reflect.TypeOf(v), nil, func(e *Error) {
		if !told[e.Line] {
			errs.add(e)
		}
	})
	return errs
}

func checkValues(n *yaml.Node, t reflect.Type, at []int, add func(*Error)) {
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t != nil && (t == rawNode || t.Kind() == reflect.Interface || reflect.PointerTo(t).Implements(unmarshaler)) {
		t = nil
	}
	report := func(n *yaml.Node, at []int, msg string) {
		add(&Error{Line: n.Line, Msg: msg, at: slices.Clone(at), render: func(path string) string { return located(path, msg) }})
	}
	switch n.Kind {
	case yaml.ScalarNode:
		if t == nil {
			if msg := inexact(n); msg != "" {
				report(n, at, msg)
			}
		}
	case yaml.SequenceNode:
		var elem reflect.Type
		if t != nil && (t.Kind() == reflect.Slice || t.Kind() == reflect.Array) {
			elem = t.Elem()
		}
		for i, c := range n.Content {
			checkValues(c, elem, append(slices.Clone(at), i), add)
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i]
			if t == nil && k.Kind == yaml.ScalarNode && k.ShortTag() != "!!str" {
				report(k, append(slices.Clone(at), i), fmt.Sprintf("the key %s isn't text, and a JSON object's keys are; quote it, as \"%s\"", k.Value, k.Value))
				continue
			}
			vt := valueType(t, k.Value)
			if t != nil && vt == nil {
				continue
			}
			checkValues(n.Content[i+1], vt, append(slices.Clone(at), i+1), add)
		}
	}
}

func inexact(n *yaml.Node) string {
	switch n.ShortTag() {
	case "!!timestamp":
		return fmt.Sprintf("%s is a date to YAML, which no JSON value equals; quote it, as \"%s\"", n.Value, n.Value)
	case "!!int", "!!float":
	default:
		return ""
	}
	var v any
	if n.Decode(&v) != nil {
		return ""
	}
	f, isFloat := v.(float64)
	if !isFloat {
		return ""
	}
	return exact.Problem(n.Value, f)
}

func finish(errs Errors) error {
	if len(errs) == 0 {
		return nil
	}
	once := map[string]bool{}
	errs = slices.DeleteFunc(errs, func(e *Error) bool {
		k := fmt.Sprintf("%d\x00%s", e.Line, e.Msg)
		dup := once[k]
		once[k] = true
		return dup
	})
	slices.SortStableFunc(errs, func(a, b *Error) int { return a.Line - b.Line })
	return errs
}

func (l *Errors) add(e *Error) { *l = append(*l, e) }

func place(errs Errors, root *yaml.Node, base string) {
	for _, e := range errs {
		if e.render == nil {
			continue
		}
		n, path := follow(root, e.at, base)
		if n != nil && n.Line > 0 {
			e.Line = n.Line
		}
		e.Msg, e.Where, e.render, e.at = e.render(path), path, nil, nil
	}
}

func follow(root *yaml.Node, at []int, base string) (*yaml.Node, string) {
	n, path := root, base
	for _, i := range at {
		if i >= len(n.Content) {
			return nil, path
		}
		switch n.Kind {
		case yaml.MappingNode:
			if i%2 == 0 {
				return n.Content[i], path
			}
			path = joinKey(path, n.Content[i-1].Value)
		case yaml.SequenceNode:
			path += "[" + strconv.Itoa(i) + "]"
		}
		n = n.Content[i]
	}
	return n, path
}

var plainKey = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*$`)

func joinKey(path, key string) string {
	switch {
	case !plainKey.MatchString(key):
		return path + "[" + strconv.Quote(key) + "]"
	case path == "":
		return key
	}
	return path + "." + key
}

type placed struct {
	n   *yaml.Node
	t   reflect.Type
	at  []int
	key bool
}

func onLine(n *yaml.Node, t reflect.Type, at []int, line int, out *[]placed) {
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if n.Line == line {
		*out = append(*out, placed{n: n, t: t, at: slices.Clone(at)})
	}
	if n.Kind == yaml.AliasNode {
		return
	}
	if t != nil && (t == rawNode || reflect.PointerTo(t).Implements(unmarshaler)) {
		t = nil
	}
	switch n.Kind {
	case yaml.SequenceNode:
		var elem reflect.Type
		if t != nil && (t.Kind() == reflect.Slice || t.Kind() == reflect.Array) {
			elem = t.Elem()
		}
		for i, c := range n.Content {
			onLine(c, elem, append(slices.Clone(at), i), line, out)
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			if k.Line == line {
				*out = append(*out, placed{n: k, t: t, at: append(slices.Clone(at), i), key: true})
			}
			onLine(v, valueType(t, k.Value), append(slices.Clone(at), i+1), line, out)
		}
	}
}

func valueType(t reflect.Type, key string) reflect.Type {
	if t == nil {
		return nil
	}
	switch t.Kind() {
	case reflect.Map:
		return t.Elem()
	case reflect.Struct:
		for f := range t.Fields() {
			tag, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
			if tag == "" {
				tag = strings.ToLower(f.Name)
			}
			if tag == key && f.IsExported() {
				return f.Type
			}
		}
	}
	return nil
}

func only(doc *yaml.Node, root reflect.Type, line int, match func(p placed) bool) *placed {
	var all []placed
	onLine(doc, root, nil, line, &all)
	var hit *placed
	for i := range all {
		if !match(all[i]) {
			continue
		}
		if hit != nil {
			return nil
		}
		hit = &all[i]
	}
	return hit
}

var (
	unknownField = regexp.MustCompile(`field (\S+) not found in type ([\w.\[\]*]+)`)
	badValue     = regexp.MustCompile("(?s)cannot unmarshal !!(\\w+)(?: `(.*)`)? into ([^`]+)$")
	lineMsg      = regexp.MustCompile(`(?s)^line (\d+): (.*)$`)
	duplicate    = regexp.MustCompile(`already defined at line \d+$|^field \S+ already set in type `)
)

const (
	yamlCutLen  = 10
	yamlCutMark = "..."
)

type schema struct {
	where map[string][]string
	keys  map[string][]string
	kinds map[string]string
}

func explain(err error, root reflect.Type, doc *yaml.Node) Errors {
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
		if g := unknownField.FindStringSubmatch(e.Msg); g != nil && g[0] == e.Msg {
			e.Unknown = true
			sc.unknown(e, g[1], g[2], doc, root)
		} else if g := badValue.FindStringSubmatch(e.Msg); g != nil && g[0] == e.Msg {
			sc.badValue(e, g, doc, root)
		}
		out = append(out, e)
	}
	return out
}

func (sc schema) unknown(e *Error, key, typ string, doc *yaml.Node, root reflect.Type) {
	allowed := sc.keys[typ]
	tail := ""
	if len(allowed) > 0 {
		tail = " (allowed: " + strings.Join(allowed, ", ") + ")"
	}
	var at []int
	if p := only(doc, root, e.Line, func(p placed) bool {
		return p.key && p.n.Value == key && (p.t == nil || p.t.String() == typ)
	}); p != nil {
		at = p.at
	}
	var given []string
	if at != nil {
		if parent, _ := follow(doc, at[:len(at)-1], ""); parent != nil {
			for i := 0; i+1 < len(parent.Content); i += 2 {
				given = append(given, parent.Content[i].Value)
			}
		}
	}
	var absent []string
	for _, k := range allowed {
		if !slices.Contains(given, k) {
			absent = append(absent, k)
		}
	}
	if meant := protoschema.Closest(key, absent); meant != "" {
		tail = fmt.Sprintf(", did you mean %q?", meant) + tail
	}
	if at == nil {
		where := ""
		if w := sc.where[typ]; len(w) > 0 {
			where = " in " + strings.Join(w, " or ")
		}
		e.Msg = fmt.Sprintf("unknown key %q%s%s", key, where, tail)
		return
	}
	e.at = at
	e.render = func(path string) string {
		if path == "" {
			path = "the top level"
		}
		return fmt.Sprintf("unknown key %q in %s%s", key, path, tail)
	}
}

func (sc schema) badValue(e *Error, g []string, doc *yaml.Node, root reflect.Type) {
	want := sc.kinds[g[3]]
	if want == "" {
		want = "another kind of value"
	}
	kind := map[string]string{"str": "text", "int": "a number", "float": "a number", "bool": "true or false", "seq": "a list", "map": "a mapping", "null": "null", "timestamp": "a date"}[g[1]]
	if kind == "" {
		kind = "!!" + g[1]
	}
	shown, cut := g[2], len(g[2]) == yamlCutLen && strings.HasSuffix(g[2], yamlCutMark)
	var value *yaml.Node
	var at []int
	if p := only(doc, root, e.Line, func(p placed) bool {
		if p.key || p.n.ShortTag() != "!!"+g[1] || p.t != nil && p.t.String() != g[3] {
			return false
		}
		return p.n.Kind != yaml.ScalarNode || p.n.Value == shown || cut && len(p.n.Value) > yamlCutLen && strings.HasPrefix(p.n.Value, strings.TrimSuffix(shown, yamlCutMark))
	}); p != nil {
		value, at = p.n, p.at
	}
	got := kind
	switch {
	case value != nil && value.Kind == yaml.ScalarNode && g[1] == "str":
		got = fmt.Sprintf("the text %q", value.Value)
	case value != nil && value.Kind == yaml.ScalarNode && g[1] == "bool":
		got = value.Value
	case value != nil && value.Kind == yaml.ScalarNode:
		got += " " + value.Value
	case cut && g[1] == "str":
		got = fmt.Sprintf("text that starts with %q", strings.TrimSuffix(shown, yamlCutMark))
	case cut:
		got += fmt.Sprintf(" that starts with %s", strings.TrimSuffix(shown, yamlCutMark))
	case g[1] == "str":
		got = fmt.Sprintf("the text %q", shown)
	case g[1] == "bool" && shown != "":
		got = shown
	case shown != "":
		got += " " + shown
	}
	msg := "expected " + want + ", got " + got
	e.Msg = msg
	if at == nil {
		return
	}
	e.at = at
	e.render = func(path string) string { return located(path, msg) }
}

func located(path, msg string) string {
	if path == "" {
		return msg
	}
	return path + ": " + msg
}

func (sc schema) walk(t reflect.Type, where string, seen map[reflect.Type]bool) {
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

var (
	unmarshaler = reflect.TypeFor[yaml.Unmarshaler]()
	rawNode     = reflect.TypeFor[yaml.Node]()
)

const durationKind = "a duration with a unit (" + duration.Units + ")"

func checkText(n *yaml.Node, t reflect.Type, at []int, field string, add func(*Error)) {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if n.Kind == yaml.AliasNode || t == rawNode || reflect.PointerTo(t).Implements(unmarshaler) {
		return
	}
	report := func(msg func(path string) string) {
		add(&Error{Line: n.Line, Msg: msg(""), at: slices.Clone(at), render: msg})
	}
	switch t.Kind() {
	case reflect.String:
		if n.Kind != yaml.ScalarNode {
			return
		}
		switch {
		case n.Tag != "!!str" && field == "duration":
			report(func(path string) string { return located(path, notDuration(n)) })
		case n.Tag != "!!str":
			report(func(path string) string { return located(path, notText(n)) })
		case n.Value == "" && field == "empty_when_left_out":
			report(func(path string) string {
				return fmt.Sprintf("%s is empty text, which is what leaving the key out gives; leave it out", path)
			})
		case n.Value == "" && field != "":
			report(func(path string) string {
				return fmt.Sprintf("%s is empty text; give it a value, or leave the key out where it is optional", path)
			})
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if n.Kind != yaml.ScalarNode {
			return
		}
		switch n.Tag {
		case "!!float":
			report(func(path string) string { return located(path, "expected a whole number, got a number "+n.Value) })
		case "!!null":
			report(func(path string) string {
				return located(path, "expected a whole number, got null; give the value, or leave the key out")
			})
		}
	case reflect.Bool:
		if n.Kind != yaml.ScalarNode {
			return
		}
		var asRead bool
		switch {
		case n.Tag == "!!null":
			report(func(path string) string {
				return located(path, "expected true or false, got null; give the value, or leave the key out")
			})
		case n.Tag == "!!str" && n.Decode(&asRead) == nil:
			report(func(path string) string {
				return located(path, fmt.Sprintf("expected true or false, got the text %q; write %t", n.Value, asRead))
			})
		}
	case reflect.Struct:
		if n.Kind != yaml.MappingNode {
			return
		}
		type fieldInfo struct {
			t    reflect.Type
			kind string
		}
		fields := map[string]fieldInfo{}
		for f := range t.Fields() {
			tag, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
			if tag == "-" || !f.IsExported() {
				continue
			}
			if tag == "" {
				tag = strings.ToLower(f.Name)
			}
			kind := f.Tag.Get("strictyaml")
			if kind == "" {
				kind = "text"
			}
			fields[tag] = fieldInfo{f.Type, kind}
		}
		for i := 0; i+1 < len(n.Content); i += 2 {
			if fi, ok := fields[n.Content[i].Value]; ok {
				checkText(n.Content[i+1], fi.t, append(slices.Clone(at), i+1), fi.kind, add)
			}
		}
	case reflect.Slice, reflect.Array:
		if n.Kind == yaml.SequenceNode {
			for i, c := range n.Content {
				checkText(c, t.Elem(), append(slices.Clone(at), i), "", add)
			}
		}
	case reflect.Map:
		if n.Kind == yaml.MappingNode {
			for i := 1; i < len(n.Content); i += 2 {
				checkText(n.Content[i], t.Elem(), append(slices.Clone(at), i), "", add)
			}
		}
	}
}

func notDuration(n *yaml.Node) string {
	switch n.Tag {
	case "!!null":
		return "expected " + durationKind + ", got null; give the value, or leave the key out"
	case "!!int", "!!float":
		if duration.MissesOnlyUnit(n.Value) {
			return fmt.Sprintf("expected %s, such as %sms or %ss, got the number %s", durationKind, n.Value, n.Value, n.Value)
		}
		return fmt.Sprintf("expected %s, such as 10s, got the number %s", durationKind, n.Value)
	}
	return fmt.Sprintf("expected %s, such as 10s, got %s", durationKind, n.Value)
}

func notText(n *yaml.Node) string {
	switch n.Tag {
	case "!!null":
		return "expected text, got null; give the value, or leave the key out"
	case "!!bool":
		return fmt.Sprintf("expected text, got %s; quote it, as %q, if you mean the text", n.Value, n.Value)
	}
	got := map[string]string{"!!int": "a number", "!!float": "a number", "!!timestamp": "a date"}[n.Tag]
	if got == "" {
		got = n.Tag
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

func Parse(data []byte) (*yaml.Node, error) {
	return Read(data).Node()
}

func parse(data []byte) (*document, Errors) {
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
	check(doc.root, &errs)
	return doc, errs
}

type document struct {
	root   *yaml.Node
	decode func(v any) error
}

type rootNode struct{ found *yaml.Node }

func (r *rootNode) UnmarshalYAML(n *yaml.Node) error {
	r.found = n
	return nil
}

func (d *document) UnmarshalYAML(decode func(any) error) error {
	var root rootNode
	err := decode(&root)
	d.root, d.decode = root.found, decode
	return err
}

func read(data []byte) (*document, int, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var doc document
	if err := dec.Decode(&doc); err != nil {
		return nil, 0, err
	}
	if doc.root == nil {
		var null yaml.Node
		if err := yaml.Unmarshal(data, &null); err != nil {
			return nil, 0, err
		}
		doc = document{root: null.Content[0], decode: null.Decode}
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
