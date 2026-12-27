package proof

import (
	"context"
	"fmt"
	"math/big"
	"slices"
)

const checkedItems = 4

func (q *inquiry) checkMemories(ctx context.Context, all []Expr) error {
	writes := func(e Expr) bool { return e.Op == OpPut || e.Op == OpCopy || e.Op == OpFill }
	var kinds []Type
	var gather func(Expr)
	gather = func(e Expr) {
		if writes(e) && !q.checked[writing(e.Type)] && !slices.Contains(kinds, e.Type) {
			kinds = append(kinds, e.Type)
		}
		for _, a := range e.Args {
			gather(a)
		}
	}
	for _, e := range all {
		gather(e)
	}
	for _, t := range kinds {
		for _, whole := range []bool{false, true} {
			if err := q.compareWrites(ctx, t, whole); err != nil {
				return err
			}
		}
		q.checked[writing(t)] = true
	}
	return nil
}

func writing(t Type) string { return "writing " + typeName(t) }

func (q *inquiry) compareWrites(ctx context.Context, of Type, whole bool) error {
	memory, source := Variable{Name: "memory", Type: of}, Variable{Name: "source", Type: of}
	inputs := []Variable{{Name: "to", Type: address}, {Name: "from", Type: address}, {Name: "count", Type: address}, {Name: "item", Type: of.item()}}
	to, from, count, item := Read(inputs[0]), Read(inputs[1]), Read(inputs[2]), Read(inputs[3])
	m := Read(memory)
	written := []Expr{
		Apply(OpPut, of, m, to, item), Apply(OpFill, of, m, to, count, item),
		Apply(OpCopy, of, m, to, m, from, count), Apply(OpCopy, of, m, to, Read(source), from, count),
	}
	t := Table{Inputs: inputs, Memories: []Variable{memory, source}, Cells: 2 * checkedItems, Whole: whole}
	for i, e := range written {
		changed := Variable{Name: fmt.Sprintf("written %d", i), Type: of}
		t.Definitions = append(t.Definitions, Definition{changed, e})
		for at := range int64(t.Cells) {
			read := Variable{Name: fmt.Sprintf("read %d of %d", at, i), Type: of.item()}
			t.Definitions = append(t.Definitions, Definition{read, Apply(OpItem, of.item(), Read(changed), numberOf(at))})
			t.Wanted = append(t.Wanted, read)
		}
	}
	numbered := func(from int64) Memory {
		out := make(Memory, t.Cells)
		for i := range out {
			out[i] = wrapped(big.NewInt(from+int64(i)), of.item())
			if of.item().IsBool() {
				out[i] = big.NewInt((from + int64(i)*int64(i)/3) % 2)
			}
		}
		return out
	}
	for _, to := range []int64{0, 1, 3} {
		for _, from := range []int64{0, 1, 3} {
			for _, count := range []int64{-1, 0, 2, checkedItems} {
				values := []*big.Int{big.NewInt(to), big.NewInt(from), big.NewInt(count), big.NewInt(1)}
				t.Cases = append(t.Cases, Case{Values: values, Memories: []Memory{numbered(20), numbered(50)}})
			}
		}
	}
	table, err := q.table(ctx, t)
	if err != nil {
		return err
	}
	for n, c := range t.Cases {
		env := environment{memory.Name: newMemory(c.Memories[0]), source.Name: newMemory(c.Memories[1])}
		for i, v := range inputs {
			env[v.Name] = exactValue{number: c.Values[i]}
		}
		for i, e := range written {
			own, err := (&exactRun{left: mostRun}).value(e, env)
			if err != nil {
				return err
			}
			for at := range t.Cells {
				if formula := table[n][i*t.Cells+at]; own.memory.item(int64(at)).Cmp(formula) != 0 {
					return fmt.Errorf("Z3 is told the wrong operator: %s of %s gives %s at %d in the formula, and %s by exact arithmetic; %s", e.Op, c.Values, formula, at, own.memory.item(int64(at)), ourMistake)
				}
			}
		}
	}
	return nil
}
