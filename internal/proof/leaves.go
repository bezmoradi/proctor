package proof

import (
	"errors"
	"fmt"
	"math/big"
	"slices"
)

type leaf struct {
	numbers Memory
	isText  bool
	texts   []Memory
}

var errUncounted = errors.New("not a number that Proctor can show")

type reader func(memory string, at int64) (*big.Int, error)

func (i Item) entries() int {
	if i.Text != "" {
		return 2
	}
	return 1
}

func (l List) entries() int {
	n := 0
	for _, i := range l.Items {
		n += i.entries()
	}
	return n
}

func (l List) leaves(start, length int64, read reader) ([]leaf, error) {
	if length < 0 || length > mostRun {
		return nil, flawed("%s holds %d items, %w", l.Name, length, errUncounted)
	}
	between := func(memory string, from, count int64) (Memory, error) {
		if count < 0 || count > mostRun {
			return nil, flawed("a text in %s holds %d bytes, %w", l.Name, count, errUncounted)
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
	out := make([]leaf, len(l.Items))
	for k, item := range l.Items {
		numbers, err := between(item.Memory, start, length)
		if err != nil {
			return nil, err
		}
		if item.Text == "" {
			out[k].numbers = numbers
			continue
		}
		lengths, err := between(item.Length, start, length)
		if err != nil {
			return nil, err
		}
		out[k].isText = true
		for i, from := range numbers {
			if !from.IsInt64() || !lengths[i].IsInt64() {
				return nil, flawed("a text in %s lies outside every memory", l.Name)
			}
			text, err := between(item.Text, from.Int64(), lengths[i].Int64())
			if err != nil {
				return nil, err
			}
			out[k].texts = append(out[k].texts, text)
		}
	}
	return out, nil
}

func (x leaf) seen() []Memory {
	if !x.isText {
		return []Memory{x.numbers}
	}
	lengths, bytes := Memory{}, Memory{}
	for _, t := range x.texts {
		lengths, bytes = append(lengths, big.NewInt(int64(len(t)))), append(bytes, t...)
	}
	return []Memory{lengths, bytes}
}

func (l List) seenLeaves(items []Memory) ([]leaf, error) {
	out := make([]leaf, len(l.Items))
	for k, item := range l.Items {
		if item.Text == "" {
			out[k].numbers, items = items[0], items[1:]
			continue
		}
		lengths, bytes := items[0], items[1]
		out[k].isText, items = true, items[2:]
		for _, n := range lengths {
			if n == nil || n.Sign() < 0 || n.Cmp(big.NewInt(int64(len(bytes)))) > 0 {
				return nil, fmt.Errorf("the compiled function gave a text of %v bytes where %d are left in %s", n, len(bytes), l.Name)
			}
			out[k].texts, bytes = append(out[k].texts, bytes[:n.Int64()]), bytes[n.Int64():]
		}
		if len(bytes) > 0 {
			return nil, fmt.Errorf("the compiled function gave %d bytes more than the texts of %s hold", len(bytes), l.Name)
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

func (f Function) textStarts() map[string]bool {
	out := map[string]bool{}
	for _, l := range f.everyList() {
		for _, i := range l.Items {
			if i.Text != "" {
				out[i.Memory] = true
			}
		}
	}
	return out
}

func (f Function) textItems() []Item {
	var out []Item
	for _, l := range f.Given {
		for _, i := range l.Items {
			if i.Text != "" && !slices.ContainsFunc(out, func(o Item) bool { return o.Memory == i.Memory }) {
				out = append(out, i)
			}
		}
	}
	return out
}
