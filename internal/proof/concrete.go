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
	return nil
}

func (l List) fill(numbers map[string]*big.Int, items []Memory, memories []Variable) amount {
	out := &listed{text: l.isText(), start: numbers[l.Start], room: numbers[l.Length], length: numbers[l.Length].Int64(), fields: l.Items, items: items}
	for _, i := range l.Items {
		out.memories = append(out.memories, i.Memory)
		at := slices.IndexFunc(memories, func(m Variable) bool { return m.Name == i.Memory })
		out.truths = append(out.truths, memories[at].Type.item().IsBool())
	}
	if out.text {
		return amount{list: out}
	}
	out.room = numbers[l.Capacity]
	return amount{list: out, nilable: true, truth: numbers[l.Set].Sign() != 0}
}

func (l List) cut(numbers map[string]*big.Int, f Function, memories []Memory) []Memory {
	from := numbers[l.Start].Int64()
	to := from + numbers[l.Length].Int64()
	var out []Memory
	for _, i := range l.Items {
		at := slices.IndexFunc(f.Memories, func(m Variable) bool { return m.Name == i.Memory })
		out = append(out, memories[at][from:to])
	}
	return out
}

func (f Function) givenAmounts(c Case) map[string]amount {
	numbers, out := f.numbers(c), named(f.Params, c.Values)
	f.dropParts(out)
	for _, l := range f.Given {
		l.name(out, l.fill(numbers, l.cut(numbers, f, c.Memories), f.Memories))
	}
	return out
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

func (f Function) allAmounts(c Case, o Seen) map[string]amount {
	out := f.givenAmounts(c)
	numbers := f.numbers(c)
	results := named(f.Results, o.Values)
	f.dropParts(results)
	maps.Copy(out, results)
	for i, r := range f.Results {
		numbers[r.Name] = o.Values[i]
	}
	at := 0
	for _, l := range f.Returned {
		l.name(out, l.fill(numbers, o.Items[at:at+len(l.Items)], f.Memories))
		at += len(l.Items)
	}
	return out
}

func (f Function) fits(c Case, o Outcome) error {
	if o.Panic != "" {
		return nil
	}
	leaves := 0
	for _, l := range f.Returned {
		leaves += len(l.Items)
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
		for range l.Items {
			if n := numbers[l.Length]; !n.IsInt64() || int64(len(o.Items[at])) != n.Int64() {
				return fmt.Errorf("the compiled function gave %d items of %s, whose length is %s", len(o.Items[at]), l.Name, n)
			}
			at++
		}
	}
	return nil
}

func (f Function) shownGiven(c Case) []Input {
	numbers := f.numbers(c)
	amounts := map[string]amount{}
	slots := f.slots()
	for _, l := range slots {
		amounts[l.Start] = l.fill(numbers, l.cut(numbers, f, c.Memories), f.Memories)
	}
	return shownAll(f.Params, c.Values, slots, func(l List) string {
		return amounts[l.Start].String() + f.extras(l, slots, numbers, c)
	}, numbers)
}

func (f Function) shownResults(c Case, o Outcome) []Input {
	numbers := f.numbers(c)
	for i, r := range f.Results {
		numbers[r.Name] = o.Values[i]
	}
	amounts, at := map[string]amount{}, 0
	for _, l := range f.Returned {
		amounts[l.Name] = l.fill(numbers, o.Items[at:at+len(l.Items)], f.Memories)
		at += len(l.Items)
	}
	show := func(l List) string { return amounts[l.Name].String() }
	out := shownAll(slices.Concat(f.Results, f.Params), slices.Concat(o.Values, c.Values), f.Returned, show, numbers)
	return slices.DeleteFunc(out, func(in Input) bool {
		return slices.ContainsFunc(f.Params, func(p Variable) bool { return p.Name == in.Name }) && amounts[in.Name].list == nil
	})
}

func shownAll(vars []Variable, values []*big.Int, lists []List, show func(List) string, numbers map[string]*big.Int) []Input {
	var out []Input
	for i, v := range vars {
		at := slices.IndexFunc(lists, func(l List) bool { return l.has(v.Name) })
		if pointer := pointerOf(v, vars); pointer >= 0 && values[pointer].Sign() == 0 {
			continue
		}
		switch {
		case at < 0:
			out = append(out, Input{v.Name, valueText(v, values[i])})
		case lists[at].Start == v.Name && !lists[at].absent(numbers):
			out = append(out, Input{lists[at].Name, show(lists[at])})
		}
	}
	return out
}

func (l List) absent(numbers map[string]*big.Int) bool {
	return l.Within != "" && numbers[l.Within] != nil && numbers[l.Within].Sign() == 0
}

func (l List) has(part string) bool {
	return part == l.Start || part == l.Length || l.Capacity != "" && (part == l.Capacity || part == l.Set)
}

func (l *listed) quoted() string {
	b := make([]byte, l.length)
	for i, n := range l.items[0] {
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

func (f Function) extras(l List, slots []List, numbers map[string]*big.Int, c Case) string {
	if l.isText() || numbers[l.Capacity].Sign() == 0 {
		return ""
	}
	var out []string
	if numbers[l.Capacity].Cmp(numbers[l.Length]) > 0 {
		spare := maps.Clone(numbers)
		spare[l.Start] = new(big.Int).Add(numbers[l.Start], numbers[l.Length])
		spare[l.Length] = new(big.Int).Sub(numbers[l.Capacity], numbers[l.Length])
		out = append(out, "spare "+l.fill(spare, l.cut(spare, f, c.Memories), f.Memories).list.shownItems())
	}
	for _, o := range slots {
		if o.Start == l.Start {
			break
		}
		if s := shared(o, l, numbers); s != "" {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return ""
	}
	return " (" + strings.Join(out, "; ") + ")"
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
	return fmt.Sprintf("%s[%s] is %s[%s]", l.Name, new(big.Int).Sub(first, from), o.Name, new(big.Int).Sub(first, other))
}
