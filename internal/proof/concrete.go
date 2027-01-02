package proof

import (
	"fmt"
	"maps"
	"math/big"
	"slices"
	"strconv"
	"strings"
)

func (f Function) numbers(c Case) map[string]*big.Int {
	out := map[string]*big.Int{}
	for i, p := range f.Params {
		out[p.Name] = c.Values[i]
	}
	return out
}

func (f Function) holdsCase(c Case) error {
	numbers, size := f.numbers(c), big.NewInt(c.cells())
	for _, l := range f.slots() {
		start, length, room := numbers[l.Start], numbers[l.Length], numbers[l.Length]
		if !l.isText() {
			room = numbers[l.Capacity]
		}
		if start.Sign() < 0 || length.Sign() < 0 || length.Cmp(room) > 0 || new(big.Int).Add(start, room).Cmp(size) > 0 {
			return fmt.Errorf("an input holds %s from %s with %s of %s items, which doesn't fit its %s items; %s", l.Name, start, length, room, size, ourMistake)
		}
	}
	memory := func(name string) Memory {
		return c.Memories[slices.IndexFunc(f.Memories, func(m Variable) bool { return m.Name == name })]
	}
	for _, i := range f.heldItems() {
		for at, start := range memory(i.Memory) {
			length, room := memory(i.Length)[at], memory(i.Length)[at]
			if i.isList() {
				room = memory(i.Capacity)[at]
			}
			if start.Sign() < 0 || length.Sign() < 0 || length.Cmp(room) > 0 || new(big.Int).Add(start, room).Cmp(size) > 0 {
				return fmt.Errorf("an input holds an item of %s from %s with %s of %s items, which doesn't fit its %s; %s", i.Memory, start, length, room, size, ourMistake)
			}
		}
	}
	return nil
}

func (l List) fill(numbers map[string]*big.Int, items []leaf, memories []Variable) amount {
	of := Item{Items: l.Items, Capacity: l.Capacity}
	held := heldList{start: numbers[l.Start], room: numbers[l.Length], length: numbers[l.Length].Int64(), items: items}
	if of.isList() {
		held.room, held.set = numbers[l.Capacity], numbers[l.Set].Sign() != 0
	}
	return of.amount(held, memories)
}

func (i Item) amount(held heldList, memories []Variable) amount {
	out := &listed{text: !i.isList(), start: held.start, room: held.room, length: held.length, fields: i.Items, items: held.items, memories: memories}
	for _, inner := range i.Items {
		at := slices.IndexFunc(memories, func(m Variable) bool { return m.Name == inner.Memory })
		out.truths = append(out.truths, memories[at].Type.item().IsBool())
	}
	return amount{list: out, nilable: !out.text, truth: held.set}
}

func (l List) amount(numbers map[string]*big.Int, read reader, memories []Variable) (amount, error) {
	start, length := numbers[l.Start], numbers[l.Length]
	if start == nil || length == nil || !start.IsInt64() || !length.IsInt64() {
		return amount{}, flawed("%s starts at %v with %v items", l.Name, start, length)
	}
	items, err := l.leaves(start.Int64(), length.Int64(), read)
	if err != nil {
		return amount{}, err
	}
	return l.fill(numbers, items, memories), nil
}

func (f Function) givenAmounts(c Case) (map[string]amount, error) {
	return f.amounts(f.numbers(c), f.reads(c))
}

func (f Function) amounts(numbers map[string]*big.Int, read reader) (map[string]amount, error) {
	numbers = sight{f.outcomes(), numbers}.read(f.Given)
	values := make([]*big.Int, len(f.Params))
	for i, p := range f.Params {
		if values[i] = numbers[p.Name]; values[i] == nil {
			return nil, fmt.Errorf("%s has no value; %s", p.Name, ourMistake)
		}
	}
	out := named(f.Params, values)
	f.dropParts(out)
	for _, l := range f.Given {
		v, err := l.amount(numbers, read, f.Memories)
		if err != nil {
			return nil, err
		}
		l.name(out, v)
	}
	return out, nil
}

func (f Function) dropParts(out map[string]amount) {
	for _, l := range slices.Concat(f.Given, f.Returned) {
		for _, part := range []string{l.Start, l.Length, l.Capacity, l.Set} {
			delete(out, part)
		}
	}
}

func (l List) name(out map[string]amount, v amount) {
	if l.Unnamed {
		return
	}
	for _, name := range append([]string{l.Name}, l.Aliases...) {
		out[name] = v
	}
}

func (f Function) allAmounts(c Case, o Seen) (map[string]amount, error) {
	out, err := f.givenAmounts(c)
	if err != nil {
		return nil, err
	}
	s := f.sees(c).with(f.Results, o.Values)
	o = s.seen(o, f.Results, f.Returned)
	results := named(f.Results, o.Values)
	f.dropParts(results)
	maps.Copy(out, results)
	numbers := s.read(f.lists())
	at := 0
	for _, l := range f.Returned {
		items, err := l.seenLeaves(numbers[l.Length], o.Items[at:at+l.Entries()])
		if err != nil {
			return nil, err
		}
		l.name(out, l.fill(numbers, items, f.Memories))
		at += l.Entries()
	}
	return out, nil
}

func (f Function) fits(c Case, o Outcome) error {
	if o.Panic != "" {
		return nil
	}
	leaves := 0
	for _, l := range f.Returned {
		leaves += l.Entries()
	}
	if len(o.Values) != len(f.Results) || len(o.Items) != leaves || len(o.Memories) != len(f.Memories) {
		return fmt.Errorf("the compiled function gave %d values, %d lists of items and %d memories where %d, %d and %d were asked", len(o.Values), len(o.Items), len(o.Memories), len(f.Results), leaves, len(f.Memories))
	}
	numbers := f.numbers(c)
	for i, r := range f.Results {
		numbers[r.Name] = o.Values[i]
	}
	at := 0
	for _, l := range f.Returned {
		if _, err := l.seenLeaves(numbers[l.Length], o.Items[at:at+l.Entries()]); err != nil {
			return err
		}
		at += l.Entries()
	}
	return nil
}

const (
	unshown        = "?"
	mostSparesTold = 3
)

func (l List) shown(numbers map[string]*big.Int, read reader, memories []Variable) string {
	v, err := l.amount(numbers, read, memories)
	if err != nil {
		return unshown
	}
	return v.String()
}

func (f Function) shownGiven(c Case) []Input {
	numbers, slots := f.numbers(c), f.slots()
	return f.shownAll(f.Params, c.Values, slots, func(l List) string {
		return l.shown(numbers, f.reads(c), f.Memories) + f.extras(l, slots, c)
	}, numbers)
}

func (f Function) shownResults(c Case, o Outcome) []Input {
	s := f.sees(c).with(f.Results, o.Values)
	o.Seen = s.seen(o.Seen, f.Results, f.Returned)
	numbers := s.read(f.lists())
	told, at := map[string]string{}, 0
	for _, l := range f.Returned {
		told[l.Name] = unshown
		if items, err := l.seenLeaves(numbers[l.Length], o.Items[at:at+l.Entries()]); err == nil {
			told[l.Name] = l.fill(numbers, items, f.Memories).String()
		}
		at += l.Entries()
	}
	show := func(l List) string { return told[l.Name] }
	out := f.shownAll(slices.Concat(f.Results, f.Params), slices.Concat(o.Values, c.Values), f.Returned, show, numbers)
	return slices.DeleteFunc(out, func(in Input) bool {
		return slices.ContainsFunc(f.Params, func(p Variable) bool { return p.Name == in.Name }) && told[in.Name] == ""
	})
}

func (f Function) shownAll(vars []Variable, values []*big.Int, lists []List, show func(List) string, numbers map[string]*big.Int) []Input {
	var out []Input
	s := sight{vars, numbers}
	for i, v := range vars {
		at := slices.IndexFunc(lists, func(l List) bool { return l.has(v.Name) })
		switch {
		case at < 0 && !f.leavesOut(s, v.Within, values[i]):
			out = append(out, Input{v.Name, valueText(v, values[i])})
		case at >= 0 && lists[at].Start == v.Name && !f.leavesOut(s, lists[at].Within, numbers[lists[at].Length]):
			out = append(out, Input{lists[at].Name, show(lists[at])})
		}
	}
	return out
}

func (f Function) leavesOut(s sight, pointer string, n *big.Int) bool {
	return s.hides(pointer) && (f.By == "" || n.Sign() == 0)
}

func (l List) has(part string) bool {
	return part == l.Start || part == l.Length || l.Capacity != "" && (part == l.Capacity || part == l.Set)
}

func (l *listed) quoted() string {
	b := make([]byte, l.length)
	for i, n := range l.items[0].numbers {
		b[i] = byte(n.Uint64())
	}
	return strconv.Quote(string(b))
}

func (l *listed) shownItem(i int64) string {
	if len(l.fields) == 1 && l.fields[0].Name == "" {
		return l.at(0, i).String()
	}
	parts := make([]string, len(l.fields))
	for k, f := range l.fields {
		parts[k] = strings.TrimPrefix(f.Name, ".") + ": " + l.at(k, i).String()
	}
	return "{" + strings.Join(parts, ", ") + "}"
}

func (l *listed) shownItems() string {
	parts := make([]string, l.length)
	for i := range parts {
		parts[i] = l.shownItem(int64(i))
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

func (f Function) extras(l List, slots []List, c Case) string {
	numbers := f.numbers(c)
	if l.isText() || numbers[l.Capacity].Sign() == 0 {
		return ""
	}
	var before []List
	for _, o := range slots {
		if o.Start == l.Start {
			break
		}
		before = append(append(before, o), f.heldLists(o, numbers, c)...)
	}
	var out []string
	if spare := f.spare(l, numbers, c); spare != "" {
		out = append(out, "spare "+spare)
	}
	for _, o := range before {
		if s := shared(o, l, numbers); s != "" {
			out = append(out, s)
		}
	}
	inside := f.heldLists(l, numbers, c)
	out = append(out, sharedCells(append(before, l), inside, numbers)...)
	var spares []string
	for _, x := range inside {
		if spare := f.spare(x, numbers, c); spare != "" {
			spares = append(spares, x.Name+" has spare "+spare)
		}
	}
	if more := len(spares) - mostSparesTold; more > 0 {
		spares = append(spares[:mostSparesTold], fmt.Sprintf("and %d more have spare room", more))
	}
	if out = append(out, spares...); len(out) == 0 {
		return ""
	}
	return " (" + strings.Join(out, "; ") + ")"
}

func sharedCells(before, inside []List, numbers map[string]*big.Int) []string {
	var out []string
	lists := slices.Concat(before, inside)
	placed := make([]int, len(lists))
	for i, x := range lists {
		placed[i] = i
		for j, o := range lists[:i] {
			text := shared(o, x, numbers)
			if text == "" || placed[j] == placed[i] {
				continue
			}
			if i >= len(before) && o.Within != x.Within {
				out = append(out, text)
			}
			from, to := placed[i], placed[j]
			for k := range placed[:i+1] {
				if placed[k] == from {
					placed[k] = to
				}
			}
		}
	}
	return out
}

func (f Function) spare(l List, numbers map[string]*big.Int, c Case) string {
	if l.isText() || numbers[l.Capacity].Cmp(numbers[l.Length]) <= 0 {
		return ""
	}
	spare := maps.Clone(numbers)
	spare[l.Start] = new(big.Int).Add(numbers[l.Start], numbers[l.Length])
	spare[l.Length] = new(big.Int).Sub(numbers[l.Capacity], numbers[l.Length])
	return l.shown(spare, f.reads(c), f.Memories)
}

func (f Function) heldLists(l List, numbers map[string]*big.Int, c Case) []List {
	var out []List
	read := f.reads(c)
	for i := range numbers[l.Length].Int64() {
		for _, item := range l.Items {
			if !item.isList() {
				continue
			}
			cell := numbers[l.Start].Int64() + i
			name := fmt.Sprintf("%s[%d]%s", l.Name, i, item.Name)
			held := List{Name: name, Within: fmt.Sprintf("%s %d", item.Memory, cell), Start: "start of " + name, Length: "length of " + name, Capacity: "capacity of " + name, Set: "set of " + name, Items: item.Items}
			known := true
			for k, part := range []string{held.Start, held.Length, held.Capacity, held.Set} {
				n, err := read(item.parts()[k], cell)
				known = known && err == nil
				numbers[part] = n
			}
			if known {
				out = append(append(out, held), f.heldLists(held, numbers, c)...)
			}
		}
	}
	return out
}

func shared(o, l List, numbers map[string]*big.Int) string {
	if o.isText() || o.Items[0].Memory != l.Items[0].Memory {
		return ""
	}
	from, other := numbers[l.Start], numbers[o.Start]
	first := from
	if other.Cmp(from) > 0 {
		first = other
	}
	inside := func(x List) bool { return first.Cmp(new(big.Int).Add(numbers[x.Start], numbers[x.Capacity])) < 0 }
	if !inside(o) || !inside(l) {
		return ""
	}
	item := func(x List) string {
		at := new(big.Int).Sub(first, numbers[x.Start])
		if at.Cmp(numbers[x.Length]) >= 0 {
			return fmt.Sprintf("the spare %s[%s]", x.Name, at)
		}
		return fmt.Sprintf("%s[%s]", x.Name, at)
	}
	return item(l) + " is " + item(o)
}
