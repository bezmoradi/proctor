package proof

import (
	"errors"
	"fmt"
	"math/big"
	"slices"
)

const (
	countedItems = 4
	countedKinds = 3
	mostCounted  = 200
	writtenItems = 3
)

func countFacts(memory, start, length, item Expr) []Expr {
	zero, one := numberOf(0), numberOf(1)
	count := func(from, items Expr) Expr { return Apply(OpCount, address, memory, from, items, item) }
	isItem := func(at Expr) Expr {
		same := Apply(OpEq, Bool, Apply(OpItem, item.Type, memory, at), item)
		return Apply(OpChoose, address, same, one, zero)
	}
	all, none := count(start, length), Apply(OpLe, Bool, length, zero)
	shorter := Apply(OpSub, address, length, one)
	last, first := Apply(OpAdd, address, start, shorter), Apply(OpAdd, address, start, one)
	sum := func(rest, at Expr) Expr {
		return Either(none, Apply(OpEq, Bool, all, Apply(OpAdd, address, rest, isItem(at))))
	}
	within := func(items, most Expr) Expr {
		return Both(Apply(OpLe, Bool, zero, count(start, items)), Apply(OpLe, Bool, count(start, items), most))
	}
	return []Expr{
		Either(Not(none), Apply(OpEq, Bool, all, zero)),
		Either(none, within(length, length)),
		Either(none, within(shorter, shorter)),
		sum(count(start, shorter), last),
		sum(count(first, shorter), start),
	}
}

func oneValue(e Expr, denied bool, q *Question) Expr {
	switch {
	case e.Op == OpNot && e.Type.IsBool():
		return Not(oneValue(e.Args[0], !denied, q))
	case (e.Op == OpAnd || e.Op == OpOr) && e.Type.IsBool():
		return Apply(e.Op, Bool, oneValue(e.Args[0], denied, q), oneValue(e.Args[1], denied, q))
	case denied && e.Op == OpEvery && len(e.Args) == 2:
		one := Variable{Name: fmt.Sprintf("value %d", len(q.Inputs)), Type: e.Args[0].Type}
		q.Inputs = append(q.Inputs, one)
		return replaced(e.Args[1], e.Args[0].Name, Read(one))
	}
	return e
}

func (v *view) counted(conditions []Expr) ([]Expr, error) {
	terms := countTerms(conditions, needed(v.definitions, conditions))
	met := map[string]bool{}
	var out []Expr
	for len(terms) > 0 && len(met) < mostCounted {
		if err := v.q.stopped(); err != nil {
			return nil, err
		}
		c := terms[0]
		terms = terms[1:]
		key := fmt.Sprint(c)
		if met[key] {
			continue
		}
		met[key] = true
		if err := v.q.checkCounting(c.Args[3].Type); err != nil {
			return nil, err
		}
		out = append(out, countFacts(c.Args[0], c.Args[1], c.Args[2], c.Args[3])...)
		facts, more := writtenFacts(c, v.stores)
		out, terms = append(out, facts...), append(terms, more...)
	}
	return out, nil
}

func countOver(memory, start, length, item Expr) Expr {
	return Apply(OpCount, address, memory, start, length, item)
}

func writtenFacts(c Expr, kept stores) (facts, terms []Expr) {
	memory, start, length, item := c.Args[0], c.Args[1], c.Args[2], c.Args[3]
	for memory.Op == OpVar && kept.memories[memory.Name].Op != "" {
		memory = kept.memories[memory.Name]
	}
	zero, far := numberOf(0), numberOf(farthest)
	equal := func(a, b Expr) Expr { return Apply(OpEq, Bool, a, b) }
	atMost := func(a, b Expr) Expr { return Apply(OpLe, Bool, a, b) }
	add := func(a, b Expr) Expr { return Apply(OpAdd, address, a, b) }
	sub := func(a, b Expr) Expr { return Apply(OpSub, address, a, b) }
	one := func(x Expr) Expr { return Apply(OpChoose, address, equal(x, item), numberOf(1), zero) }
	if memory.Op == OpChoose {
		a, b := countOver(memory.Args[1], start, length, item), countOver(memory.Args[2], start, length, item)
		return []Expr{equal(c, Apply(OpChoose, address, memory.Args[0], a, b))}, []Expr{a, b}
	}
	if memory.Op != OpPut && memory.Op != OpCopy && memory.Op != OpFill {
		return nil, nil
	}
	near := Truth(true)
	limit := func(e Expr) { near = Both(near, Both(atMost(zero, e), atMost(e, far))) }
	limit(start)
	limit(length)
	unless := func(met, then Expr) { facts = append(facts, Either(Not(Both(near, met)), then)) }
	before := countOver(memory.Args[0], start, length, item)
	terms = append(terms, before)
	to := memory.Args[1]
	if memory.Op == OpPut {
		inside := Both(atMost(start, to), Apply(OpLt, Bool, sub(to, start), length))
		was := Apply(OpItem, item.Type, memory.Args[0], to)
		unless(Truth(true), equal(c, Apply(OpChoose, address, inside, add(before, sub(one(memory.Args[2]), one(was))), before)))
		return facts, terms
	}
	count := memory.Args[2]
	if memory.Op == OpCopy {
		count = memory.Args[4]
	}
	limit(to)
	limit(count)
	unless(Either(atMost(add(to, count), start), atMost(add(start, length), to)), equal(c, before))
	rest := countOver(c.Args[0], add(start, count), sub(length, count), item)
	moved := Apply(OpChoose, address, equal(memory.Args[len(memory.Args)-1], item), count, zero)
	if memory.Op == OpCopy {
		limit(memory.Args[3])
		moved = countOver(memory.Args[2], memory.Args[3], count, item)
		terms = append(terms, moved)
	}
	unless(Both(equal(start, to), atMost(count, length)), equal(c, add(moved, rest)))
	facts = append(facts, countFacts(c.Args[0], rest.Args[1], rest.Args[2], item)...)
	return facts, terms
}

func countTerms(conditions []Expr, definitions []Definition) []Expr {
	var out []Expr
	met := map[string]bool{}
	var gather func(Expr, []string)
	gather = func(e Expr, bound []string) {
		if e.Op == OpEvery {
			bound = append(slices.Clip(bound), e.Args[0].Name)
		}
		if e.Op == OpCount && !readsAny(e, bound) {
			if key := fmt.Sprint(e); !met[key] {
				met[key] = true
				out = append(out, e)
			}
		}
		for _, a := range e.Args {
			gather(a, bound)
		}
	}
	for _, c := range conditions {
		gather(c, nil)
	}
	for _, d := range definitions {
		gather(d.Value, nil)
	}
	return out
}

func readsAny(e Expr, names []string) bool {
	return e.Op == OpVar && slices.Contains(names, e.Name) || slices.ContainsFunc(e.Args, func(a Expr) bool { return readsAny(a, names) })
}

func (q *inquiry) checkCounting(of Type) error {
	name := "counting " + typeName(of)
	if q.checked[name] {
		return nil
	}
	memory := Variable{Name: "items", Type: Type{Bits: of.Bits, Signed: of.Signed, Memory: true}}
	start, length, item := Variable{Name: "start", Type: address}, Variable{Name: "length", Type: address}, Variable{Name: "item", Type: of}
	facts := countFacts(Read(memory), Read(start), Read(length), Read(item))
	kinds := int64(countedKinds)
	if of.IsBool() {
		kinds = 2
	}
	all := int64(1)
	for range countedItems {
		all *= kinds
	}
	for code := range all {
		items, rest := make(Memory, countedItems), code
		for i := range items {
			items[i], rest = big.NewInt(rest%kinds), rest/kinds
		}
		for from := range int64(countedItems) {
			for n := int64(-1); from+n <= countedItems; n++ {
				for value := range kinds {
					env := environment{memory.Name: newMemory(items), start.Name: {number: big.NewInt(from)}, length.Name: {number: big.NewInt(n)}, item.Name: {number: big.NewInt(value)}}
					for _, fact := range facts {
						held, err := (&exactRun{left: mostRun}).value(fact, env)
						if err != nil {
							return err
						}
						if held.number.Sign() == 0 {
							return errors.New("a fact about count is wrong for a list; " + ourMistake)
						}
					}
				}
			}
		}
	}
	if err := checkWrittenCounts(memory, start, length, item); err != nil {
		return err
	}
	q.checked[name] = true
	return nil
}

type tried struct {
	name string
	ends int64
}

func checkWrittenCounts(memory, start, length, item Variable) error {
	to, from, count, put, kept := number64("to"), number64("from"), number64("count"), Variable{Name: "put", Type: item.Type}, Variable{Name: "kept", Type: Bool}
	always := []tried{{start.Name, writtenItems}, {length.Name, writtenItems + 1}, {to.Name, writtenItems}, {item.Name, 2}}
	source, amount, value, side := tried{from.Name, writtenItems}, tried{count.Name, writtenItems + 1}, tried{put.Name, 2}, tried{kept.Name, 2}
	m := Read(memory)
	filled := Apply(OpFill, memory.Type, m, to, count, Read(put))
	for _, w := range []struct {
		memory Expr
		reads  []tried
	}{
		{Apply(OpPut, memory.Type, m, to, Read(put)), []tried{value}},
		{Apply(OpCopy, memory.Type, m, to, m, from, count), []tried{source, amount}},
		{filled, []tried{amount, value}},
		{Apply(OpChoose, memory.Type, Read(kept), m, filled), []tried{amount, value, side}},
	} {
		facts, _ := writtenFacts(countOver(w.memory, Read(start), Read(length), Read(item)), stores{})
		if err := checkFacts(facts, memory, slices.Concat(always, w.reads)); err != nil {
			return err
		}
	}
	return nil
}

func checkFacts(facts []Expr, memory Variable, all []tried) error {
	numbers := make([]int64, len(all))
	for code := range int64(1) << writtenItems {
		items := make(Memory, 2*writtenItems)
		for i := range items {
			items[i] = big.NewInt(code >> (i % writtenItems) & 1)
		}
		given := newMemory(items)
		for at := 0; at >= 0; {
			env := environment{memory.Name: given}
			for i, v := range all {
				env[v.name] = exactValue{number: big.NewInt(numbers[i])}
			}
			for _, fact := range facts {
				held, err := (&exactRun{left: mostRun}).value(fact, env)
				if err != nil {
					return err
				}
				if held.number.Sign() == 0 {
					return errors.New("a fact about count is wrong for a list that is written; " + ourMistake)
				}
			}
			for at = len(all) - 1; at >= 0; at-- {
				if numbers[at]++; numbers[at] < all[at].ends {
					break
				}
				numbers[at] = 0
			}
		}
	}
	return nil
}
