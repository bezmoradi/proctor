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

func countTerms(conditions []Expr, definitions []Definition) []Expr {
	var out []Expr
	met := map[string]bool{}
	var gather func(Expr, []string)
	gather = func(e Expr, bound []string) {
		if e.Op == OpEvery {
			bound = append(slices.Clip(bound), e.Args[0].Name)
		}
		if key := fmt.Sprint(e); e.Op == OpCount && !readsAny(e, bound) && !met[key] {
			met[key] = true
			out = append(out, e)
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
	q.checked[name] = true
	return nil
}
