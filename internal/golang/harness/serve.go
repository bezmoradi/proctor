package harness

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"runtime"
	"strconv"
	"strings"
)

const (
	casesPipe   = 3
	answersPipe = 4
	outside     = -1
)

type Most struct{ Turns, Watched int }

type (
	Any    = any
	Bool   = bool
	Int    = int
	Int8   = int8
	Int16  = int16
	Int32  = int32
	Int64  = int64
	Uint   = uint
	Uint8  = uint8
	Uint16 = uint16
	Uint32 = uint32
	Uint64 = uint64
)

type Function struct {
	Call, Copy            reflect.Value
	In, Out, Lists, Cells string
	Loops                 []Loop
}

type Loop struct {
	Number           int
	Variables, Lists string
}

type place struct {
	path  []int
	kind  string
	group int
}

type view struct{ values, lists []place }

type function struct {
	call, copied reflect.Value
	in           []place
	end          view
	cells        []place
	loops        map[int]view
}

type cells struct {
	count  int
	groups map[int]reflect.Value
	text   string
	given  []string
	places []place
}

type recording struct {
	loops map[int]view
	cells *cells
	turns int
	words []string
	seen  []string
	sites int
}

var (
	most     Most
	errGiven = errors.New("an error given by the caller")
	current  *recording
)

func Serve(limits Most, functions ...Function) {
	most = limits
	in, out := os.NewFile(casesPipe, "cases"), os.NewFile(answersPipe, "answers")
	answers := bufio.NewWriter(out)
	known, err := readAll(functions)
	if err == nil {
		err = serve(known, bufio.NewReader(in), answers)
	}
	if err != nil {
		fmt.Fprintf(answers, "fault %q\n", err.Error())
	}
	if answers.Flush() != nil || err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func Turn(loop, turns int, seen ...any) {
	if current.turns == most.Turns {
		return
	}
	current.turns++
	roots := make([]reflect.Value, len(seen))
	for i, v := range seen {
		roots[i] = reflect.ValueOf(v).Elem()
	}
	l := current.loops[loop]
	current.words = append(current.words, strconv.Itoa(loop))
	current.words = append(current.words, current.cells.seen(l, roots, turns)...)
}

func Watch[T any](site int, v T) T {
	if current.sites < most.Watched {
		current.sites++
		current.seen = append(append(current.seen, strconv.Itoa(site)), scalar(reflect.ValueOf(v))...)
	}
	return v
}

func Room[S ~[]T, T any](site int, v S) S {
	Watch(site, cap(v))
	return v
}

func readAll(functions []Function) ([]function, error) {
	out := make([]function, len(functions))
	for i, f := range functions {
		read := &reading{}
		out[i] = function{
			call: f.Call, copied: f.Copy, in: read.places(f.In), cells: read.places(f.Cells),
			end: view{values: read.places(f.Out), lists: read.places(f.Lists)}, loops: map[int]view{},
		}
		for _, l := range f.Loops {
			out[i].loops[l.Number] = view{values: read.places(l.Variables), lists: read.places(l.Lists)}
		}
		if read.err != nil {
			return nil, fmt.Errorf("function %d: %w", i, read.err)
		}
	}
	return out, nil
}

type reading struct{ err error }

func (r *reading) places(text string) []place {
	var out []place
	for word := range strings.FieldsSeq(text) {
		parts := strings.Split(word, "/")
		if len(parts) != 3 {
			r.err = fmt.Errorf("%q names no place", word)
			return nil
		}
		p := place{kind: parts[1], group: r.number(parts[2])}
		if parts[0] != "" {
			for step := range strings.SplitSeq(parts[0], ".") {
				p.path = append(p.path, r.number(step))
			}
		}
		out = append(out, p)
	}
	return out
}

func (r *reading) number(text string) int {
	n, err := strconv.Atoi(text)
	r.err = errors.Join(r.err, err)
	return n
}

func serve(functions []function, in *bufio.Reader, answers io.Writer) error {
	for n := 0; ; n++ {
		line, err := in.ReadString('\n')
		if err != nil {
			return fmt.Errorf("reading case %d: %w", n, err)
		}
		words := strings.Fields(line)
		if len(words) == 1 && words[0] == "end" {
			_, err := fmt.Fprintf(answers, "end %d\n", n)
			return err
		}
		if len(words) == 0 {
			return fmt.Errorf("case %d is empty", n)
		}
		index, err := strconv.Atoi(words[0])
		if err != nil || index < 0 || index >= len(functions) {
			return fmt.Errorf("case %d names function %q of %d", n, words[0], len(functions))
		}
		text, err := functions[index].answer(words[1:])
		if err != nil {
			return fmt.Errorf("case %d: %w", n, err)
		}
		if _, err := fmt.Fprintf(answers, "%d %s\n", n, text); err != nil {
			return err
		}
	}
}

func ending(said string) string {
	if kind, _, found := strings.Cut(said, " ["); found && strings.HasPrefix(said, "panic runtime ") {
		return kind
	}
	return said
}

func (f function) answer(words []string) (string, error) {
	said, err := f.run(f.call, words)
	if err != nil {
		return "", err
	}
	if f.copied.IsValid() {
		again, err := f.run(f.copied, words)
		if err != nil {
			return "", err
		}
		if ending(again) != ending(said) {
			return "", fmt.Errorf("the function gives %q, and its copy that reports the values on the way gives %q; what depends on the capacity Go picks for a new list can differ", said, again)
		}
	}
	turns := append([]string{said, "turns", strconv.Itoa(current.turns)}, current.words...)
	watched := append([]string{"watched", strconv.Itoa(current.sites)}, current.seen...)
	return strings.Join(append(turns, watched...), " "), nil
}

func (f function) run(call reflect.Value, words []string) (string, error) {
	args, memory, err := f.arguments(words)
	if err != nil {
		return "", err
	}
	current = &recording{loops: f.loops, cells: memory}
	outcomes, fault := outcomesOf(call, args)
	if fault != "" {
		return fault, nil
	}
	return strings.Join(append([]string{"values"}, memory.seen(f.end, append(outcomes, args...), 0)...), " "), nil
}

func outcomesOf(call reflect.Value, args []reflect.Value) (out []reflect.Value, fault string) {
	fault = "panic called"
	defer func() {
		if fault == "" {
			return
		}
		if raised, ok := recover().(runtime.Error); ok {
			fault = "panic runtime " + strconv.Quote(raised.Error())
		}
	}()
	out = call.Call(args)
	return out, ""
}

func (f function) arguments(words []string) ([]reflect.Value, *cells, error) {
	if len(words) < len(f.in)+1 {
		return nil, nil, fmt.Errorf("%d values for %d places", len(words), len(f.in))
	}
	values, rest := words[:len(f.in)], words[len(f.in):]
	count, err := strconv.Atoi(rest[0])
	if err != nil || count < 0 || len(rest) != 1+count*len(f.cells) {
		return nil, nil, fmt.Errorf("%d words for %d memories of %s items", len(rest)-1, len(f.cells), rest[0])
	}
	args := make([]reflect.Value, f.call.Type().NumIn())
	for i := range args {
		args[i] = reflect.New(f.call.Type().In(i)).Elem()
	}
	memory, err := f.fill(count, rest[1:])
	if err != nil {
		return nil, nil, err
	}
	for i := 0; i < len(values); {
		p, width := f.in[i], 1
		if p.kind == "start" {
			width = 2
			if typeAt(args[p.path[0]].Type(), p.path[1:]).Kind() == reflect.Slice {
				width = 4
			}
		}
		if err := memory.give(args, p, values[i:i+width]); err != nil {
			return nil, nil, fmt.Errorf("place %d: %w", i, err)
		}
		i += width
	}
	return args, memory, nil
}

func (f function) fill(count int, words []string) (*cells, error) {
	out := &cells{count: count, groups: map[int]reflect.Value{}, given: words, places: f.cells}
	for _, p := range f.in {
		if p.kind != "start" {
			continue
		}
		of := typeAt(f.call.Type().In(p.path[0]), p.path[1:])
		if _, made := out.groups[p.group]; !made && of.Kind() == reflect.Slice {
			out.groups[p.group] = reflect.MakeSlice(reflect.SliceOf(of.Elem()), count, count)
		}
	}
	for m, p := range f.cells {
		if p.kind == "bytes" {
			bytes := make([]byte, count)
			for i, word := range words[m*count : (m+1)*count] {
				if err := set(reflect.ValueOf(&bytes[i]).Elem(), word); err != nil {
					return nil, err
				}
			}
			out.text = string(bytes)
		}
	}
	for m, p := range f.cells {
		items := words[m*count : (m+1)*count]
		list, made := out.groups[p.group]
		for i := 0; made && i < count; i++ {
			v, _ := part(list.Index(i), p.path)
			var err error
			switch p.kind {
			case "":
				err = set(open(v), items[i])
			case "start":
				err = out.write(open(v), items[i], words[(m+1)*count+i])
			}
			if err != nil {
				return nil, fmt.Errorf("item %d of memory %d: %w", i, m, err)
			}
		}
	}
	return out, nil
}

func (c *cells) write(v reflect.Value, words ...string) error {
	read := &reading{}
	start, length := read.number(words[0]), read.number(words[1])
	if read.err != nil {
		return read.err
	}
	if start < 0 || length < 0 || start > c.count-length {
		return fmt.Errorf("text from %d with %d bytes isn't within %d", start, length, c.count)
	}
	v.SetString(c.text[start : start+length])
	return nil
}

func (c *cells) give(args []reflect.Value, p place, words []string) error {
	v, there := part(args[p.path[0]], p.path[1:])
	if !there {
		for _, word := range words {
			if word != "0" && word != "false" {
				return fmt.Errorf("%s within a nil pointer", word)
			}
		}
		return nil
	}
	v = open(v)
	if p.kind != "start" {
		return set(v, words[0])
	}
	if v.Kind() == reflect.String {
		return c.write(v, words...)
	}
	read := &reading{}
	start, length, capacity := read.number(words[0]), read.number(words[1]), read.number(words[2])
	if read.err != nil {
		return read.err
	}
	if start < 0 || length < 0 || capacity < length || start > c.count-capacity {
		return fmt.Errorf("a list from %d with %d of %d items isn't within %d", start, length, capacity, c.count)
	}
	if words[3] == "false" {
		if start != 0 || capacity != 0 {
			return errors.New("a nil list with items")
		}
		return nil
	}
	v.Set(c.groups[p.group].Slice3(start, start+length, start+capacity).Convert(v.Type()))
	return nil
}

func open(v reflect.Value) reflect.Value {
	return reflect.NewAt(v.Type(), v.Addr().UnsafePointer()).Elem()
}

func part(v reflect.Value, path []int) (reflect.Value, bool) {
	for _, field := range path {
		if v.Kind() == reflect.Pointer {
			if v.IsNil() {
				return reflect.Value{}, false
			}
			v = v.Elem()
		}
		v = v.Field(field)
	}
	return v, true
}

func typeAt(t reflect.Type, path []int) reflect.Type {
	for _, field := range path {
		if t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		t = t.Field(field).Type
	}
	return t
}

func partOrZero(roots []reflect.Value, path []int) reflect.Value {
	root := roots[path[0]]
	if v, there := part(root, path[1:]); there {
		return v
	}
	return reflect.Zero(typeAt(root.Type(), path[1:]))
}

func set(v reflect.Value, word string) error {
	switch v.Kind() {
	case reflect.Bool:
		b, err := strconv.ParseBool(word)
		v.SetBool(b)
		return err
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, err := strconv.ParseInt(word, 10, v.Type().Bits())
		v.SetInt(n)
		return err
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, err := strconv.ParseUint(word, 10, v.Type().Bits())
		v.SetUint(n)
		return err
	case reflect.Pointer, reflect.Interface:
		there, err := strconv.ParseBool(word)
		if err != nil || !there {
			return err
		}
		if v.Kind() == reflect.Pointer {
			v.Set(reflect.New(v.Type().Elem()))
		} else {
			v.Set(reflect.ValueOf(errGiven))
		}
		return nil
	}
	return fmt.Errorf("no value of type %s can be given", v.Type())
}

func (c *cells) seen(what view, roots []reflect.Value, turns int) []string {
	var words []string
	for _, p := range what.values {
		if p.kind == "turns" {
			words = append(words, "int64", strconv.Itoa(turns))
			continue
		}
		words = append(words, c.shown(partOrZero(roots, p.path), p)...)
	}
	for _, p := range what.lists {
		words = append(words, c.items(partOrZero(roots, p.path), p.group)...)
	}
	return append(words, c.now()...)
}

func (c *cells) shown(v reflect.Value, p place) []string {
	switch p.kind {
	case "start":
		return []string{"int64", strconv.Itoa(c.address(v, p.group))}
	case "length":
		return []string{"int64", strconv.Itoa(v.Len())}
	case "capacity":
		if v.Cap() > 0 && c.address(v, p.group) == outside {
			return []string{"int64", strconv.Itoa(outside)}
		}
		return []string{"int64", strconv.Itoa(v.Cap())}
	}
	return scalar(v)
}

func (c *cells) address(v reflect.Value, group int) int {
	list, given := c.groups[group]
	if v.Kind() != reflect.Slice || v.Cap() == 0 || !given || c.count == 0 {
		return outside
	}
	size := v.Type().Elem().Size()
	from, first := uintptr(v.UnsafePointer()), uintptr(list.UnsafePointer())
	if from < first || from >= first+size*uintptr(c.count) || (from-first)%size != 0 {
		return outside
	}
	return int((from - first) / size)
}

func (c *cells) items(v reflect.Value, group int) []string {
	var words []string
	for _, p := range c.places {
		if p.group != group {
			continue
		}
		if p.kind == "length" {
			continue
		}
		words = append(words, strconv.Itoa(v.Len()))
		bytes := 0
		for i := range v.Len() {
			item, _ := part(v.Index(i), p.path)
			if p.kind == "start" {
				bytes += item.Len()
				words = append(words, "int64", strconv.Itoa(item.Len()))
				continue
			}
			words = append(words, scalar(item)...)
		}
		if p.kind != "start" {
			continue
		}
		words = append(words, strconv.Itoa(bytes))
		for i := range v.Len() {
			item, _ := part(v.Index(i), p.path)
			for k := range item.Len() {
				words = append(words, scalar(item.Index(k))...)
			}
		}
	}
	return words
}

func (c *cells) now() []string {
	var words []string
	for m, p := range c.places {
		list, held := c.groups[p.group]
		for i := range c.count {
			if held {
				item, _ := part(list.Index(i), p.path)
				switch p.kind {
				case "start":
					words = append(words, "int64", strconv.Itoa(outside))
				case "length":
					words = append(words, "int64", strconv.Itoa(item.Len()))
				default:
					words = append(words, scalar(item)...)
				}
			} else {
				words = append(words, "given", c.given[m*c.count+i])
			}
		}
	}
	return words
}

func scalar(v reflect.Value) []string {
	kind, text := v.Kind().String(), "unread"
	switch v.Kind() {
	case reflect.Bool:
		text = strconv.FormatBool(v.Bool())
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		text = strconv.FormatInt(v.Int(), 10)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		text = strconv.FormatUint(v.Uint(), 10)
	case reflect.Interface, reflect.Pointer, reflect.Slice:
		kind, text = "set", strconv.FormatBool(!v.IsNil())
	}
	return []string{kind, text}
}
