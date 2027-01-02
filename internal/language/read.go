package language

import (
	"fmt"
	"maps"
	"math/big"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"proctor/internal/proof"
)

const (
	mostBits     = 128
	mostDeep     = 1_000
	mostListSize = 1 << 48
	mostInside   = 8
	givenWhere   = "params"
	notAField    = "%q isn't a field's name after a dot, such as .price"
)

var (
	address   = proof.Type{Bits: 64, Signed: true}
	typeText  = regexp.MustCompile(`^(u?int)([1-9][0-9]{0,2})$`)
	fieldName = regexp.MustCompile(`^(\.[^.\[\]]+|\[[0-9]+\])+$`)
	decimal   = regexp.MustCompile(`^(0|-?[1-9][0-9]{0,39})$`)
)

type fault struct{ error }

type reader struct {
	types   map[string]proof.Type
	named   map[string]string
	roles   map[string]string
	free    proof.Variable
	nilable []proof.Variable
	loops   int
	spots   int
}

func fail(at, format string, args ...any) {
	message := fmt.Sprintf(format, args...)
	if at != "" {
		message = at + ": " + message
	}
	panic(fault{fmt.Errorf("%s", message)})
}

func guard(err *error) {
	switch v := recover().(type) {
	case nil:
	case fault:
		*err = v.error
	default:
		panic(v)
	}
}

func index(at string, i int) string { return at + "[" + strconv.Itoa(i) + "]" }

func read(f *function) (out proof.Function, err error) {
	defer guard(&err)
	if strings.TrimSpace(f.Assumes) == "" {
		fail("function.assumes", "it is missing; say what the translation takes for granted, such as how wide a number is")
	}
	r := &reader{types: map[string]proof.Type{}, named: map[string]string{}, roles: map[string]string{}}
	out.Params = r.fresh("function.params", f.Params, false)
	r.allWithin("function.params", out.Params, out.Params)
	out.Results = r.fresh("function.results", f.Results, false)
	r.allWithin("function.results", out.Results, r.nilable)
	for i, u := range f.Unread {
		if u.Name == "" || u.Is == "" {
			fail(index("function.unread", i), "it needs a name and is")
		}
		out.Unread = append(out.Unread, proof.Unread(u))
	}
	out.Memories = r.fresh("function.memories", f.Memories, true)
	if f.Free != "" {
		out.Free = proof.Variable{Name: f.Free, Type: address}
		r.declare("function.free", out.Free)
		r.free = out.Free
	}
	if (len(out.Memories) > 0) != (f.Free != "") {
		fail("function.free", "a function with memories names the first free address, and one without memories has none")
	}
	out.Given = r.lists("function.given", f.Given, out.Params, givenWhere)
	out.Returned = r.lists("function.returned", f.Returned, slices.Concat(out.Params, out.Results), "params or results")
	out.Steps = r.steps("function.steps", f.Steps)
	return out, nil
}

func readType(at, text string) proof.Type {
	name, memory := strings.CutSuffix(text, "[]")
	if name == "bool" {
		return proof.Type{Memory: memory}
	}
	if m := typeText.FindStringSubmatch(name); m != nil {
		if bits, err := strconv.Atoi(m[2]); err == nil && bits <= mostBits {
			return proof.Type{Bits: bits, Signed: m[1] == "int", Memory: memory}
		}
	}
	fail(at, "%q isn't a type; a type is bool, int1 to int%d or uint1 to uint%d, with [] after it for a memory", text, mostBits, mostBits)
	return proof.Type{}
}

func readNumber(at, text string, t proof.Type) *big.Int {
	if !decimal.MatchString(text) {
		fail(at, "%q isn't a whole number in decimal", text)
	}
	n, _ := new(big.Int).SetString(text, 10)
	if !holds(t, n) {
		fail(at, "%s isn't a value of %s", text, writeType(t))
	}
	return n
}

func holds(t proof.Type, n *big.Int) bool {
	switch {
	case t.IsBool():
		return n.Sign() >= 0 && n.BitLen() <= 1
	case !t.Signed:
		return n.Sign() >= 0 && n.BitLen() <= t.Bits
	case n.Sign() < 0:
		return new(big.Int).Not(n).BitLen() < t.Bits
	}
	return n.BitLen() < t.Bits
}

func (r *reader) variable(at string, v variable) proof.Variable {
	if v.Name == "" {
		fail(at, "it has no name")
	}
	out := proof.Variable{Name: v.Name, Type: readType(at+".type", v.Type), Aliases: v.Aliases, Unnamed: v.Unnamed, Nilable: v.Nilable, Within: v.Within}
	if v.Nilable {
		if out.Type != proof.Bool {
			fail(at+".nilable", "%q is %s, and what is nil or not is bool", v.Name, writeType(out.Type))
		}
		r.nilable = append(r.nilable, out)
	}
	return out
}

func within(at, name, pointer string, among []proof.Variable) {
	if pointer != "" && (pointer == name || !slices.ContainsFunc(among, func(v proof.Variable) bool { return v.Nilable && v.Name == pointer })) {
		fail(at+".within", "no other nilable truth here has the name %q", pointer)
	}
}

func (r *reader) allWithin(at string, list, among []proof.Variable) {
	for i, v := range list {
		within(index(at, i), v.Name, v.Within, among)
	}
	holder := map[string]string{}
	for _, v := range slices.Concat(among, list) {
		holder[v.Name] = v.Within
	}
	for i, v := range list {
		outer := v.Within
		for range len(holder) {
			outer = holder[outer]
		}
		if outer != "" {
			fail(index(at, i)+".within", "%q lies within itself", v.Within)
		}
	}
}

func (r *reader) declare(at string, v proof.Variable) {
	if _, taken := r.types[v.Name]; taken {
		fail(at, "the name %q is taken", v.Name)
	}
	r.types[v.Name] = v.Type
}

func (r *reader) nameOnce(at string, unnamed bool, name string, aliases []string, holder, set string) {
	if unnamed {
		return
	}
	for _, n := range append([]string{name}, aliases...) {
		if of, taken := r.named[n]; taken && (set == "" || of != set) {
			fail(at, "the name %q is taken, so a rule could mean either", n)
		}
		r.named[n] = holder
	}
}

func (r *reader) fresh(at string, list []variable, memory bool) []proof.Variable {
	var out []proof.Variable
	for i, v := range list {
		read := r.variable(index(at, i), v)
		if read.Type.Memory != memory {
			fail(index(at, i), "%s can't stand here; params and results have no memories, and memories nothing else", v.Type)
		}
		r.declare(index(at, i), read)
		if !memory {
			r.nameOnce(index(at, i), read.Unnamed, read.Name, read.Aliases, read.Name, "")
		}
		out = append(out, read)
	}
	return out
}

func (r *reader) known(at, name string) proof.Type {
	t, ok := r.types[name]
	if !ok {
		fail(at, "it reads %q, which nothing before it gives a value", name)
	}
	return t
}

func (r *reader) holds(at, name string, want proof.Type) {
	if t := r.known(at, name); t != want {
		fail(at, "%q is %s, and %s belongs here", name, writeType(t), writeType(want))
	}
}

func (r *reader) lists(at string, all []list, among []proof.Variable, where string) []proof.List {
	var out []proof.List
	for i, l := range all {
		out = append(out, r.list(index(at, i), l, among, where))
	}
	return out
}

func (r *reader) list(at string, l list, among []proof.Variable, where string) proof.List {
	if l.Name == "" {
		fail(at, "it has no name")
	}
	r.nameOnce(at, l.Unnamed, l.Name, l.Aliases, "", l.Set)
	part := func(member, name string, want proof.Type) {
		r.holds(at+member, name, want)
		if !slices.ContainsFunc(among, func(v proof.Variable) bool { return v.Name == name }) {
			fail(at+member, "%q isn't among the %s", name, where)
		}
	}
	part(".start", l.Start, address)
	part(".length", l.Length, address)
	if (l.Capacity == "") != (l.Set == "") {
		fail(at, "a list has both capacity and set, and a text has neither")
	}
	if l.Set != "" {
		part(".capacity", l.Capacity, address)
		part(".set", l.Set, proof.Bool)
	}
	r.most(at, l.Most)
	pointers := r.nilable
	if where == givenWhere {
		pointers = among
	}
	within(at, l.Set, l.Within, pointers)
	out := proof.List{Name: l.Name, Aliases: l.Aliases, Unnamed: l.Unnamed, Within: l.Within, Start: l.Start, Length: l.Length, Capacity: l.Capacity, Set: l.Set, Most: l.Most, Unread: l.Unread}
	out.Items = r.items(at, l.Items, l.Unread, 0)
	return out
}

func (r *reader) most(at string, n int64) {
	if n < 1 || n > mostListSize {
		fail(at+".most", "%d isn't from 1 to %d", n, int64(mostListSize))
	}
}

func (r *reader) items(at string, list []item, unread []string, depth int) []proof.Item {
	if len(list) == 0 {
		fail(at+".items", "it is empty; a list names the memory of its items")
	}
	if depth > mostInside {
		fail(at+".items", "lists lie more than %d deep in lists", mostInside)
	}
	var out []proof.Item
	fields := map[string]bool{}
	once := func(at, name string) {
		if fields[name] {
			fail(at, "another field of the list has the name %q", name)
		}
		fields[name] = true
	}
	for i, it := range list {
		at := index(at+".items", i)
		for _, name := range append([]string{it.Name}, it.Aliases...) {
			if (len(list) > 1 || len(it.Aliases) > 0 || name != "") && !fieldName.MatchString(name) {
				fail(at, notAField, name)
			}
			once(at, name)
		}
		if !r.known(at+".memory", it.Memory).Memory {
			fail(at+".memory", "%q isn't a memory", it.Memory)
		}
		out = append(out, r.item(at, it, depth))
	}
	if len(unread) > 0 && fields[""] {
		fail(at+".unread", "the list's items are single values, which have no other fields")
	}
	for i, name := range unread {
		at := index(at+".unread", i)
		if !fieldName.MatchString(name) {
			fail(at, notAField, name)
		}
		once(at, name)
	}
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		for end := strings.LastIndexAny(name, ".["); end > 0; end = strings.LastIndexAny(name[:end], ".[") {
			if fields[name[:end]] {
				fail(at+".items", "%q is a field of %q, which is a field with a value of its own", name, name[:end])
			}
		}
	}
	return out
}

func (r *reader) item(at string, it item, depth int) proof.Item {
	out := proof.Item{Name: it.Name, Aliases: it.Aliases, Memory: it.Memory, Length: it.Length, Text: it.Text, Capacity: it.Capacity, Set: it.Set, Most: it.Most, Unread: it.Unread}
	isList := it.Capacity != "" && it.Set != "" && it.Length != "" && it.Text == ""
	isText := it.Capacity == "" && it.Set == "" && it.Length != "" && it.Text != ""
	if !isList && (it.Most != 0 || len(it.Items) > 0 || len(it.Unread) > 0) || !isList && !isText && (it.Length != "" || it.Text != "" || it.Capacity != "" || it.Set != "") {
		fail(at, "an item that is text has length and text, one that is a list has length, capacity, set, most and items, and another has none of them")
	}
	if isText || isList {
		r.holds(at+".memory", it.Memory, memoryOf(address))
		r.holds(at+".length", it.Length, memoryOf(address))
	}
	switch {
	case isText:
		r.holds(at+".text", it.Text, memoryOf(proof.Type{Bits: 8}))
	case isList:
		r.holds(at+".capacity", it.Capacity, memoryOf(address))
		r.holds(at+".set", it.Set, memoryOf(proof.Bool))
		r.most(at, it.Most)
		out.Items = r.items(at, it.Items, it.Unread, depth+1)
	}
	r.play(at+".memory", it.Memory, roleOf(it))
	if isText {
		r.play(at+".text", it.Text, plainItems)
	}
	for _, part := range []struct{ member, memory, what string }{{".length", it.Length, "lengths"}, {".capacity", it.Capacity, "capacities"}, {".set", it.Set, "nil marks"}} {
		if part.memory != "" {
			r.play(at+part.member, part.memory, fmt.Sprintf("the %s of the lists or texts that start in %q", part.what, it.Memory))
		}
	}
	return out
}

const plainItems = "items that are single values"

func roleOf(i item) string {
	switch {
	case i.Text != "":
		return fmt.Sprintf("starts of texts in %q with their lengths in %q", i.Text, i.Length)
	case i.Capacity != "":
		inside := make([]string, len(i.Items))
		for k, held := range i.Items {
			inside[k] = strconv.Quote(held.Memory)
		}
		return fmt.Sprintf("starts of lists in %s with their lengths in %q, their capacities in %q, their nil marks in %q and at most %d items", strings.Join(inside, ", "), i.Length, i.Capacity, i.Set, i.Most)
	}
	return plainItems
}

func (r *reader) play(at, memory, role string) {
	if before, played := r.roles[memory]; played && before != role {
		fail(at, "%q holds %s here and %s elsewhere; a memory holds one kind of value", memory, role, before)
	}
	r.roles[memory] = role
}

func memoryOf(t proof.Type) proof.Type {
	t.Memory = true
	return t
}

func itemOf(t proof.Type) proof.Type {
	t.Memory = false
	return t
}

var members = map[proof.StepKind][]string{
	proof.StepAssign:      {"targets", "values"},
	proof.StepAny:         {"targets", "values"},
	proof.StepRoom:        {"targets", "values"},
	proof.StepBranch:      {"condition", "then", "else"},
	proof.StepLoop:        {"condition", "body", "loop"},
	proof.StepCall:        {"targets", "body"},
	proof.StepReturn:      {"values"},
	proof.StepPanic:       {"what"},
	proof.StepUnsupported: {"what"},
	proof.StepBreak:       nil,
	proof.StepContinue:    nil,
}

func (r *reader) steps(at string, list []step) []proof.Step {
	var out []proof.Step
	for i, s := range list {
		out = append(out, r.step(index(at, i), s))
	}
	return out
}

func (r *reader) step(at string, s step) proof.Step {
	kind := proof.StepKind(s.Kind)
	allowed, ok := members[kind]
	if !ok {
		fail(at+".kind", "%q isn't a kind of step", s.Kind)
	}
	for _, m := range []struct {
		name  string
		given bool
	}{
		{"targets", s.Targets != nil},
		{"values", s.Values != nil},
		{"condition", s.Condition != nil},
		{"then", s.Then != nil},
		{"else", s.Else != nil},
		{"body", s.Body != nil},
		{"loop", s.Loop != nil},
		{"what", s.What != nil},
	} {
		if m.given && !slices.Contains(allowed, m.name) {
			fail(at, "the kind %s has no member %q", kind, m.name)
		}
	}
	if s.File == "" || path.Clean(s.File) != s.File || path.IsAbs(s.File) || s.File == ".." || strings.HasPrefix(s.File, "../") {
		fail(at+".file", "%q isn't a file of the repository, as a clean path from its top level", s.File)
	}
	if s.Line < 1 {
		fail(at+".line", "%d isn't a line; the first line is 1", s.Line)
	}
	r.spots++
	out := proof.Step{Kind: kind, Place: proof.Place{File: s.File, Line: s.Line, Spot: r.spots}}
	switch kind {
	case proof.StepPanic, proof.StepUnsupported:
		if s.What == nil || strings.TrimSpace(*s.What) == "" {
			fail(at+".what", "it is missing")
		}
		out.What = *s.What
	case proof.StepBranch:
		out.Condition = r.condition(at, s.Condition)
		out.Then = r.steps(at+".then", s.Then)
		out.Else = r.steps(at+".else", s.Else)
	case proof.StepLoop:
		r.loop(at, s, &out)
	case proof.StepCall:
		out.Body = r.steps(at+".body", s.Body)
		out.Targets = r.targets(at, s.Targets)
	case proof.StepReturn:
		out.Values = r.exprs(at+".values", s.Values, 1)
	case proof.StepAssign, proof.StepAny, proof.StepRoom:
		out.Values = r.exprs(at+".values", s.Values, 1)
		out.Targets = r.targets(at, s.Targets)
		r.fits(at, out)
		if kind == proof.StepRoom {
			out.Targets = append(out.Targets, r.free)
		}
	}
	return out
}

func (r *reader) fits(at string, s proof.Step) {
	targets := s.Targets
	if s.Kind == proof.StepRoom && r.free.Name == "" {
		fail(at, "room is taken from the first free address, and this function names none in free")
	}
	switch isNumber := func(v proof.Variable) bool { return v.Type == address }; {
	case s.Kind == proof.StepAny && (len(targets) != 1 || !isNumber(targets[0])):
		fail(at+".targets", "the kind any has one target, of int64")
	case s.Kind == proof.StepRoom && (len(targets) != 2 || !isNumber(targets[0]) || !isNumber(targets[1])):
		fail(at+".targets", "the kind room has two targets, both int64: where the new list starts, and how many items it has room for")
	case s.Kind == proof.StepRoom && targets[0].Name == targets[1].Name:
		fail(at+".targets", "both are %q; the start of the new list and its room need a name each", targets[0].Name)
	case s.Kind == proof.StepAny:
		targets = []proof.Variable{targets[0], targets[0]}
	}
	if len(targets) != len(s.Values) {
		fail(at+".values", "%d values are given, and %d belong here", len(s.Values), len(targets))
	}
	for i, t := range targets {
		if t.Type != s.Values[i].Type {
			fail(index(at+".values", i), "it is %s, and %q is %s", writeType(s.Values[i].Type), t.Name, writeType(t.Type))
		}
	}
}

func (r *reader) targets(at string, list []variable) []proof.Variable {
	var out []proof.Variable
	for i, v := range list {
		at := index(at+".targets", i)
		read := r.variable(at, v)
		within(at, v.Name, v.Within, r.nilable)
		if read.Name == r.free.Name && r.free.Name != "" {
			fail(at, "%q is the first free address, which only Proctor raises; take new memory with a step of the kind room", read.Name)
		}
		if was, known := r.types[read.Name]; known && was != read.Type {
			fail(at, "%q is %s here and %s before", read.Name, writeType(read.Type), writeType(was))
		}
		r.types[read.Name] = read.Type
		out = append(out, read)
	}
	return out
}

func (r *reader) condition(at string, e *expr) proof.Expr {
	if e == nil {
		fail(at+".condition", "it is missing")
	}
	out := r.expr(at+".condition", *e, 1)
	if !out.Type.IsBool() {
		fail(at+".condition", "it is %s, and a condition is bool", writeType(out.Type))
	}
	return out
}

func (r *reader) loop(at string, s step, out *proof.Step) {
	if s.Loop == nil {
		fail(at+".loop", "it is missing")
	}
	l := *s.Loop
	if strings.TrimSpace(l.Line) == "" {
		fail(at+".loop.line", "it is missing; give the first line of the loop as the source has it")
	}
	read := &proof.Loop{Number: r.loops, Line: l.Line, Called: l.Called}
	r.loops++
	if l.Left != nil {
		read.Left = r.expr(at+".loop.left", *l.Left, 1)
		if read.Left.Type.IsBool() || read.Left.Type.Memory {
			fail(at+".loop.left", "it is %s, and what falls with every turn is a number", writeType(read.Left.Type))
		}
	}
	outside := r.named
	r.named = map[string]string{}
	for i, v := range l.Variables {
		at := index(at+".loop.variables", i)
		variable := r.variable(at, v)
		r.nameOnce(at, variable.Unnamed, variable.Name, variable.Aliases, variable.Name, "")
		r.holds(at, variable.Name, variable.Type)
		read.Variables = append(read.Variables, variable)
	}
	r.allWithin(at+".loop.variables", read.Variables, read.Variables)
	read.Lists = r.lists(at+".loop.lists", l.Lists, read.Variables, "loop's variables")
	r.named = outside
	read.Test = r.steps(at+".loop.test", l.Test)
	out.Condition = r.condition(at, s.Condition)
	out.Body = r.steps(at+".body", s.Body)
	read.After = r.steps(at+".loop.after", l.After)
	out.Loop = read
}
