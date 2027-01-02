package proof

import (
	"errors"
	"fmt"
	"math/big"
	"slices"
)

type leaf struct {
	numbers Memory
	texts   []Memory
	lists   []heldList
}

type heldList struct {
	start, room *big.Int
	length      int64
	set         bool
	items       []leaf
}

const mostSeenItems = 1 << 32

var errUncounted = errors.New("not a number that Proctor can show")

type reader func(memory string, at int64) (*big.Int, error)

func (i Item) isText() bool { return i.Text != "" }

func (i Item) isList() bool { return i.Capacity != "" }

func (i Item) isPlain() bool { return !i.isText() && !i.isList() }

func (i Item) parts() []string {
	switch {
	case i.isText():
		return []string{i.Memory, i.Length}
	case i.isList():
		return []string{i.Memory, i.Length, i.Capacity, i.Set}
	}
	return []string{i.Memory}
}

func (i Item) entries() int {
	switch {
	case i.isText():
		return 2
	case i.isList():
		return 2 + entriesOf(i.Items)
	}
	return 1
}

func entriesOf(items []Item) int {
	n := 0
	for _, i := range items {
		n += i.entries()
	}
	return n
}

func (l List) Entries() int { return entriesOf(l.Items) }

func (l List) leaves(start, length int64, read reader) ([]leaf, error) {
	return leavesOf(l.Name, l.Items, start, length, read)
}

func leavesOf(name string, items []Item, start, length int64, read reader) ([]leaf, error) {
	if length < 0 || length > mostRun {
		return nil, flawed("%s holds %d items, %w", name, length, errUncounted)
	}
	between := func(memory string, from, count int64) (Memory, error) {
		if count < 0 || count > mostRun {
			return nil, flawed("a text in %s holds %d bytes, %w", name, count, errUncounted)
		}
		out := make(Memory, count)
		for i := range out {
			var err error
			if out[i], err = read(memory, from+int64(i)); err != nil {
				return nil, err
			}
		}
		return out, nil
	}
	out := make([]leaf, len(items))
	for k, item := range items {
		var parts []Memory
		for _, memory := range item.parts() {
			numbers, err := between(memory, start, length)
			if err != nil {
				return nil, err
			}
			parts = append(parts, numbers)
		}
		if item.isPlain() {
			out[k].numbers = parts[0]
			continue
		}
		for i, from := range parts[0] {
			count := parts[1][i]
			if !from.IsInt64() || !count.IsInt64() {
				return nil, flawed("an item of %s lies outside every memory", name)
			}
			if item.isText() {
				text, err := between(item.Text, from.Int64(), count.Int64())
				if err != nil {
					return nil, err
				}
				out[k].texts = append(out[k].texts, text)
				continue
			}
			inner, err := leavesOf(name+"[i]"+item.Name, item.Items, from.Int64(), count.Int64(), read)
			if err != nil {
				return nil, err
			}
			out[k].lists = append(out[k].lists, heldList{start: from, room: parts[2][i], length: count.Int64(), set: parts[3][i].Sign() != 0, items: inner})
		}
	}
	return out, nil
}

func (x leaf) between(from, to int64) leaf {
	switch {
	case x.texts != nil:
		x.texts = x.texts[from:to]
	case x.lists != nil:
		x.lists = x.lists[from:to]
	case x.numbers != nil:
		x.numbers = x.numbers[from:to]
	}
	return x
}

func (x leaf) seen(item Item) []Memory {
	if item.isPlain() {
		return []Memory{x.numbers}
	}
	lengths, rest := Memory{}, Memory{}
	if item.isText() {
		for _, t := range x.texts {
			lengths, rest = append(lengths, big.NewInt(int64(len(t)))), append(rest, t...)
		}
		return []Memory{lengths, rest}
	}
	for _, l := range x.lists {
		lengths, rest = append(lengths, big.NewInt(l.length)), append(rest, Truth(l.set).Number)
	}
	out := []Memory{lengths, rest}
	for k, inner := range item.Items {
		var all leaf
		for _, l := range x.lists {
			of := l.items[k]
			all.numbers, all.texts, all.lists = append(all.numbers, of.numbers...), append(all.texts, of.texts...), append(all.lists, of.lists...)
		}
		out = append(out, all.seen(inner)...)
	}
	return out
}

func (l List) seenLeaves(length *big.Int, items []Memory) ([]leaf, error) {
	if length == nil || !length.IsInt64() {
		return nil, fmt.Errorf("the compiled function gave %s a length of %v", l.Name, length)
	}
	return seenOf(l.Name, l.Items, length.Int64(), items)
}

func seenOf(name string, fields []Item, count int64, items []Memory) ([]leaf, error) {
	out := make([]leaf, len(fields))
	for k, item := range fields {
		own := items[:item.entries()]
		items = items[item.entries():]
		if int64(len(own[0])) != count {
			return nil, fmt.Errorf("the compiled function gave %d items of %s%s, whose length is %d", len(own[0]), name, item.Name, count)
		}
		if item.isPlain() {
			out[k].numbers = own[0]
			continue
		}
		total, ends := int64(0), []int64{0}
		for _, n := range own[0] {
			if n == nil || n.Sign() < 0 || !n.IsInt64() || n.Int64() > mostSeenItems {
				return nil, fmt.Errorf("the compiled function gave an item of %s%s the length %v", name, item.Name, n)
			}
			total += n.Int64()
			ends = append(ends, total)
		}
		if item.isText() {
			if int64(len(own[1])) != total {
				return nil, fmt.Errorf("the compiled function gave %d bytes for the texts of %s, which hold %d", len(own[1]), name, total)
			}
			for i := range own[0] {
				out[k].texts = append(out[k].texts, own[1][ends[i]:ends[i+1]])
			}
			continue
		}
		if int64(len(own[1])) != count {
			return nil, fmt.Errorf("the compiled function told of %d lists in %s%s whether they are nil, and there are %d", len(own[1]), name, item.Name, count)
		}
		inner, err := seenOf(name+"[i]"+item.Name, item.Items, total, own[2:])
		if err != nil {
			return nil, err
		}
		for i, n := range own[0] {
			held := heldList{length: n.Int64(), set: own[1][i].Sign() != 0}
			for _, x := range inner {
				held.items = append(held.items, x.between(ends[i], ends[i+1]))
			}
			out[k].lists = append(out[k].lists, held)
		}
	}
	return out, nil
}

func (f Function) reads(c Case) reader {
	return func(memory string, at int64) (*big.Int, error) {
		k := slices.IndexFunc(f.Memories, func(m Variable) bool { return m.Name == memory })
		if k < 0 || at < 0 || at >= int64(len(c.Memories[k])) || c.Memories[k][at] == nil {
			return nil, fmt.Errorf("an input holds no item %d of %s; %s", at, memory, ourMistake)
		}
		return c.Memories[k][at], nil
	}
}

func textOf(bytes Memory) *listed {
	length := int64(len(bytes))
	return &listed{text: true, start: new(big.Int), room: big.NewInt(length), length: length, fields: []Item{{}}, truths: []bool{false}, items: []leaf{{numbers: bytes}}}
}

func (f Function) everyList() []List {
	out := slices.Concat(f.Given, f.Returned)
	for _, s := range f.allLoops() {
		out = append(out, s.Loop.Lists...)
	}
	return out
}

func (f Function) addressed() []Item {
	out := f.heldItems()
	for _, i := range heldIn(f.everyList()) {
		if i.isText() && !partOf(out, i.Memory) {
			out = append(out, i)
		}
	}
	return out
}

func (f Function) heldItems() []Item { return heldIn(f.Given) }

func heldIn(lists []List) []Item {
	var out []Item
	var gather func([]Item)
	gather = func(items []Item) {
		for _, i := range items {
			if !i.isPlain() && !slices.ContainsFunc(out, func(o Item) bool { return o.Memory == i.Memory }) {
				out = append(out, i)
				gather(i.Items)
			}
		}
	}
	for _, l := range lists {
		gather(l.Items)
	}
	return out
}

func partOf(items []Item, memory string) bool {
	return slices.ContainsFunc(items, func(i Item) bool { return slices.Contains(i.parts(), memory) })
}
