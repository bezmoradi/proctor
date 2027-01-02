package proof

import (
	"maps"
	"math/big"
	"slices"
)

const (
	drawsOfShort  = 6
	drawsOfMiddle = 3
	drawsOfLong   = 6
	longDraw      = 40
	beyondTurns   = mostTurns + 6

	leastHeldCells = 4
	longestHeld    = 3
)

type style int

const (
	smallItems style = iota
	namedItems
	pooledItems
	anyItems
	styles
)

type drawer struct {
	*chooser
	function Function
	slots    []List
	named    []*big.Int
	words    [][]*big.Int
	sorted   bool
}

func chooseLists(f Function, rules []rule) []Case {
	slots := f.slots()
	if len(slots) == 0 {
		cases := chooseCases(f, rules)
		for i := range cases {
			cases[i].Memories = blank(f, 1)
		}
		return cases
	}
	numbers := occurring(f.Steps, rules)
	d := &drawer{chooser: newChooser(f, rules), function: f, slots: slots, named: numbers, words: words(f, rules), sorted: wantsSorted(rules)}
	d.addLists(d.lengths(func() int { return 0 }), smallItems, false)
	d.addLists(d.lengths(func() int { return 0 }), smallItems, true)
	for _, group := range []struct{ from, to, draws int }{{1, 4, drawsOfShort}, {5, 8, drawsOfMiddle}} {
		for length := group.from; length <= group.to; length++ {
			for s := range styles {
				for range group.draws {
					d.addLists(d.lengths(func() int { return d.below(length + 1) }, length), s, false)
				}
			}
		}
	}
	for range drawsOfLong {
		d.addLists(d.lengths(func() int { return d.below(longDraw + 1) }), style(d.below(int(styles))), false)
	}
	for range 2 {
		d.addLists(d.lengths(func() int { return beyondTurns + d.below(8) }), smallItems, false)
	}
	for _, w := range d.words {
		d.addWord(w)
	}
	for i := range slots {
		alone := make([]int, len(slots))
		alone[i] = 1
		d.addLists(alone, smallItems, false)
	}
	return d.cases
}

func blank(f Function, size int64) []Memory {
	out := make([]Memory, len(f.Memories))
	for i := range out {
		out[i] = make(Memory, size)
		for n := range out[i] {
			out[i][n] = new(big.Int)
		}
	}
	return out
}

func wantsSorted(rules []rule) bool {
	return slices.ContainsFunc(rules, func(r rule) bool { return anyTerm(r.term, func(t Term) bool { return t.Op == "sorted" }) })
}

func anyTerm(t Term, is func(Term) bool) bool {
	return is(t) || slices.ContainsFunc(t.Args, func(a Term) bool { return anyTerm(a, is) })
}

func words(f Function, rules []rule) [][]*big.Int {
	var out [][]*big.Int
	add := func(w []*big.Int) {
		if len(w) > 0 {
			out = append(out, w, append(slices.Clip(w), big.NewInt('x')), w[:len(w)-1], w[1:])
		}
	}
	for _, r := range rules {
		anyTerm(r.term, func(t Term) bool {
			if t.Op == "text" {
				w := make([]*big.Int, len(t.Args))
				for i, a := range t.Args {
					w[i] = a.Number
				}
				add(w)
			}
			return false
		})
	}
	var last []*big.Int
	var before *big.Int
	for _, put := range constantPuts(f.Steps) {
		if before != nil && plus(before, 1).Cmp(put.Args[1].Number) != 0 {
			add(last)
			last = nil
		}
		last, before = append(last, put.Args[2].Number), put.Args[1].Number
	}
	add(last)
	return out
}

func constantPuts(steps []Step) []Expr {
	var out []Expr
	var gather func(Expr)
	gather = func(e Expr) {
		for _, a := range e.Args {
			gather(a)
		}
		if e.isTextConstant() {
			out = append(out, e)
		}
	}
	for _, s := range steps {
		for _, v := range s.Values {
			gather(v)
		}
	}
	return out
}

func (e Expr) isTextConstant() bool {
	return e.Op == OpPut && e.Args[1].Op == OpConst && e.Args[1].Number.Sign() < 0 && e.Args[2].Op == OpConst
}

func (d *drawer) below(n int) int { return int(d.source.Uint64() % uint64(n)) }

func (d *drawer) lengths(other func() int, fixed ...int) []int {
	out := make([]int, len(d.slots))
	for i := range out {
		out[i] = other()
	}
	if len(fixed) > 0 {
		out[d.below(len(out))] = fixed[0]
	}
	return out
}

func (d *drawer) item(t Type, s style) *big.Int {
	switch {
	case t.IsBool():
		return big.NewInt(int64(d.below(2)))
	case s == smallItems:
		return big.NewInt(int64(d.below(3)))
	case s == anyItems:
		return d.number(t)
	}
	pool := fitting(t, d.named)
	if s == pooledItems || len(pool) == 0 {
		pool = fitting(t, slices.Concat(edgeNumbers(t), []*big.Int{big.NewInt(0x80), big.NewInt(0xff), big.NewInt(0xc3)}, d.named))
	}
	return pool[d.below(len(pool))]
}

func (d *drawer) addWord(word []*big.Int) {
	for i, l := range d.slots {
		if !l.isText() {
			continue
		}
		lengths := d.lengths(func() int { return d.below(3) })
		lengths[i] = len(word)
		c, starts := d.place(lengths, smallItems)
		copy(d.memory(c, l.Items[0].Memory)[starts[i]:], word)
		d.add(c)
	}
	for i, l := range d.slots {
		for _, item := range l.Items {
			if !item.isText() {
				continue
			}
			lengths := d.lengths(func() int { return 1 + d.below(2) })
			c, starts := d.place(lengths, smallItems)
			from := len(c.Memories[0])
			for k := range c.Memories {
				c.Memories[k] = append(c.Memories[k], blank(d.function, int64(len(word)))[k]...)
			}
			copy(d.memory(c, item.Text)[from:], word)
			n := starts[i] + d.below(lengths[i])
			d.memory(c, item.Memory)[n], d.memory(c, item.Length)[n] = big.NewInt(int64(from)), big.NewInt(int64(len(word)))
			d.add(c)
		}
	}
	for _, item := range d.function.heldItems() {
		if item.isText() && !slices.ContainsFunc(d.slots, func(l List) bool {
			return slices.ContainsFunc(l.Items, func(i Item) bool { return i.Memory == item.Memory })
		}) {
			d.addInnerWord(item, word)
		}
	}
}

func (d *drawer) addInnerWord(item Item, word []*big.Int) {
	for range drawsOfMiddle {
		c, _ := d.place(d.lengths(func() int { return 1 + d.below(2) }), smallItems)
		from := len(c.Memories[0])
		for k, more := range blank(d.function, int64(len(word))) {
			c.Memories[k] = append(c.Memories[k], more...)
		}
		copy(d.memory(c, item.Text)[from:], word)
		starts, lengths := d.memory(c, item.Memory), d.memory(c, item.Length)
		for n := range from {
			if d.below(2) == 0 {
				starts[n], lengths[n] = big.NewInt(int64(from)), big.NewInt(int64(len(word)))
			}
		}
		d.add(c)
	}
}

func (d *drawer) addLists(lengths []int, s style, null bool) {
	c, starts := d.place(lengths, s)
	if d.sorted && d.below(4) > 0 {
		d.sort(c, starts, lengths)
	}
	d.aim(&c, lengths)
	if null {
		for i, p := range d.function.Params {
			if slices.ContainsFunc(d.slots, func(l List) bool { return l.has(p.Name) }) {
				c.Values[i] = new(big.Int)
			}
		}
	}
	d.add(c)
}

func (d *drawer) sort(c Case, starts, lengths []int) {
	for i, l := range d.slots {
		if len(l.Items) == 1 && l.Items[0].isPlain() {
			slices.SortFunc(d.memory(c, l.Items[0].Memory)[starts[i]:starts[i]+lengths[i]], (*big.Int).Cmp)
		}
	}
}

func (d *drawer) place(lengths []int, s style) (Case, []int) {
	c, starts, free := Case{Values: d.mixed()}, make([]int, len(lengths)), map[string]int{}
	if s == smallItems || s == anyItems {
		c.Values = d.scattered()
	}
	set := func(name string, n int) {
		for i, p := range d.function.Params {
			if p.Name == name {
				c.Values[i] = big.NewInt(int64(n))
			}
		}
	}
	for i, l := range d.slots {
		room := lengths[i]
		if !l.isText() && d.below(4) == 0 {
			room += 1 + d.below(2)
		}
		kind := l.Items[0].Memory
		starts[i] = free[kind]
		if i > 0 && d.slots[i-1].Items[0].Memory == kind && d.below(4) == 0 {
			starts[i] = starts[i-1] + d.below(lengths[i-1]+1)
		}
		if d.function.sharedInside(l) {
			starts[i] += d.below(longestHeld)
		}
		free[kind] = max(free[kind], starts[i]+room)
		set(l.Start, starts[i])
		set(l.Length, lengths[i])
		if !l.isText() {
			set(l.Capacity, room)
			set(l.Set, 1)
		}
	}
	held := d.function.heldItems()
	cells := int64(max(1, slices.Max(slices.Collect(maps.Values(free)))))
	if len(held) > 0 {
		cells = max(cells, leastHeldCells)
	}
	c.Memories = blank(d.function, cells)
	for i, m := range d.function.Memories {
		for n := range c.Memories[i] {
			c.Memories[i][n] = d.item(m.Type.item(), s)
		}
	}
	for _, i := range held {
		start, length := d.memory(c, i.Memory), d.memory(c, i.Length)
		for n := range start {
			from := d.below(len(start) + 1)
			count := d.below(min(len(start)-from, longestHeld) + 1)
			if i.isList() {
				room, set := count, d.below(6) > 0
				if set && d.below(4) == 0 {
					room += d.below(len(start) - from - count + 1)
				}
				if !set {
					from, count, room = 0, 0, 0
				}
				d.memory(c, i.Capacity)[n], d.memory(c, i.Set)[n] = big.NewInt(int64(room)), Truth(set).Number
			}
			start[n], length[n] = big.NewInt(int64(from)), big.NewInt(int64(count))
		}
	}
	return c, starts
}

func (d *drawer) memory(c Case, name string) Memory {
	return c.Memories[slices.IndexFunc(d.function.Memories, func(m Variable) bool { return m.Name == name })]
}

func (d *drawer) aim(c *Case, lengths []int) {
	for i, p := range d.function.Params {
		if p.Type.IsBool() || d.below(2) == 0 || slices.ContainsFunc(d.slots, func(l List) bool { return l.has(p.Name) }) {
			continue
		}
		wish := big.NewInt(int64(lengths[d.below(len(lengths))] + d.below(3) - 1))
		if m := c.Memories[d.below(len(c.Memories))]; d.below(2) == 0 {
			wish = m[d.below(len(m))]
		} else if d.below(2) == 0 {
			wish = big.NewInt(int64(d.below(3)))
		}
		if fits := fitting(p.Type, []*big.Int{wish}); len(fits) > 0 {
			c.Values[i] = fits[0]
		}
	}
}
