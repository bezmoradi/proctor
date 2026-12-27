package proof

import (
	"context"
	"fmt"
	"math/big"
	"slices"
	"strings"
)

const operatorsAtOnce = 16

func (q *inquiry) expressions() []Expr {
	all := conditions(q.requires)
	for _, d := range q.paths.definitions {
		all = append(all, d.Value)
	}
	for _, d := range q.doubts {
		all = append(all, d.reached)
		if d.rule != nil {
			all = append(all, d.broken)
		}
	}
	return all
}

func onMemory(e Expr) bool {
	return e.Op == OpEvery || e.Op == OpCount || e.Type.Memory || slices.ContainsFunc(e.Args, func(a Expr) bool { return a.Type.Memory })
}

func (q *inquiry) checkOperators(ctx context.Context, all []Expr) error {
	return q.checkOperatorsIn(ctx, all, false)
}

func (q *inquiry) checkBoth(ctx context.Context, all []Expr) error {
	for _, whole := range []bool{false, true} {
		if err := q.checkOperatorsIn(ctx, all, whole); err != nil {
			return err
		}
	}
	return q.checkMemories(ctx, all)
}

func (q *inquiry) checkOperatorsIn(ctx context.Context, all []Expr, whole bool) error {
	fresh := map[string]Expr{}
	var names []string
	var gather func(Expr)
	gather = func(e Expr) {
		for _, a := range e.Args {
			gather(a)
		}
		name := shapeOf(e)
		if whole {
			name = wholeShapeOf(e)
		}
		if _, met := fresh[name]; !met && len(e.Args) > 0 && !onMemory(e) && !q.checked[name] {
			fresh[name] = e
			names = append(names, name)
		}
	}
	for _, e := range all {
		gather(e)
	}
	for some := range slices.Chunk(names, operatorsAtOnce) {
		if err := q.compareOperators(ctx, some, fresh, whole); err != nil {
			return err
		}
		for _, name := range some {
			q.checked[name] = true
		}
	}
	return nil
}

func shapeOf(e Expr) string {
	words := []string{string(e.Op), typeName(e.Type)}
	for _, a := range e.Args {
		words = append(words, typeName(a.Type))
	}
	return strings.Join(words, " ")
}

func wholeShapeOf(e Expr) string {
	words := []string{"whole", shapeOf(e)}
	for i, a := range e.Args {
		if a.Op == OpConst {
			words = append(words, fmt.Sprintf("%d:%s", i, a.Number))
		}
	}
	return strings.Join(words, " ")
}

func typeName(t Type) string {
	switch {
	case t.Memory:
		return "memory of " + typeName(Type{Bits: t.Bits, Signed: t.Signed})
	case t.IsBool():
		return "bool"
	case t.Signed:
		return fmt.Sprintf("int%d", t.Bits)
	}
	return fmt.Sprintf("uint%d", t.Bits)
}

func (q *inquiry) compareOperators(ctx context.Context, names []string, operators map[string]Expr, whole bool) error {
	t := Table{Whole: whole}
	var inputs [][]Case
	most := 0
	for _, name := range names {
		e := operators[name]
		var params []Variable
		var reads []Expr
		for i, a := range e.Args {
			v := Variable{Name: fmt.Sprintf("%s/%d", name, i), Type: a.Type}
			params, reads = append(params, v), append(reads, Read(v))
			if whole && a.Op == OpConst {
				reads[i] = a
			}
		}
		tried := operatorInputs(e, params, whole)
		inputs, most = append(inputs, tried), max(most, len(tried))
		v := Variable{Name: name, Type: e.Type}
		t.Inputs = append(t.Inputs, params...)
		t.Definitions = append(t.Definitions, Definition{v, Apply(e.Op, e.Type, reads...)})
		t.Wanted = append(t.Wanted, v)
	}
	for n := range most {
		var row []*big.Int
		for _, tried := range inputs {
			row = append(row, tried[n%len(tried)].Values...)
		}
		t.Cases = append(t.Cases, Case{Values: row})
	}
	table, err := q.table(ctx, t)
	if err != nil {
		return err
	}
	for i, name := range names {
		for n, args := range inputs[i] {
			want, defined, err := meaning(operators[name], args.Values)
			if err != nil {
				return err
			}
			if defined && want.Cmp(table[n][i]) != 0 {
				return fmt.Errorf("Z3 is told the wrong operator: %s of %s gives %s in the formula, and %s by exact arithmetic; %s", name, args.Values, table[n][i], want, ourMistake)
			}
		}
	}
	return nil
}

func operatorInputs(e Expr, params []Variable, whole bool) []Case {
	c := &chooser{params: params, taken: map[string]bool{}}
	pools := make([][]*big.Int, len(params))
	for i, p := range params {
		numbers := append(edgeNumbers(p.Type), big.NewInt(3), big.NewInt(-3), big.NewInt(7), big.NewInt(-7))
		if i == 1 && (e.Op == OpShl || e.Op == OpShr) {
			width := big.NewInt(int64(e.Type.Bits))
			numbers = append(numbers, width, plus(width, 1), plus(width, -1))
		}
		if whole && e.Args[i].Op == OpConst {
			numbers = []*big.Int{e.Args[i].Number}
		}
		pools[i] = fitting(p.Type, numbers)
	}
	c.combine(pools, nil)
	return c.cases
}

func meaning(e Expr, args []*big.Int) (value *big.Int, defined bool, err error) {
	a, b := args[0], args[len(args)-1]
	truth := func(v bool) (*big.Int, bool, error) { return Truth(v).Number, true, nil }
	number := func(n *big.Int) (*big.Int, bool, error) { return wrapped(n, e.Type), true, nil }
	out := new(big.Int)
	switch e.Op {
	case OpEq:
		return truth(a.Cmp(b) == 0)
	case OpLt:
		return truth(a.Cmp(b) < 0)
	case OpLe:
		return truth(a.Cmp(b) <= 0)
	case OpChoose:
		if a.Sign() != 0 {
			return args[1], true, nil
		}
		return b, true, nil
	case OpNot:
		if e.Type.IsBool() {
			return truth(a.Sign() == 0)
		}
		return number(out.Not(a))
	case OpConvert:
		return number(a)
	case OpNeg:
		return number(out.Neg(a))
	case OpAdd:
		return number(out.Add(a, b))
	case OpSub:
		return number(out.Sub(a, b))
	case OpMul:
		return number(out.Mul(a, b))
	case OpAnd:
		return number(out.And(a, b))
	case OpOr:
		return number(out.Or(a, b))
	case OpXor:
		return number(out.Xor(a, b))
	case OpDiv, OpRem:
		if b.Sign() == 0 {
			return nil, false, nil
		}
		if e.Op == OpDiv {
			return number(out.Quo(a, b))
		}
		return number(out.Rem(a, b))
	case OpShl, OpShr:
		if b.Sign() < 0 {
			return nil, false, nil
		}
		by := uint(e.Type.Bits)
		if b.Cmp(big.NewInt(int64(by))) < 0 {
			by = uint(b.Uint64())
		}
		if e.Op == OpShl {
			return number(out.Lsh(a, by))
		}
		return number(out.Rsh(a, by))
	}
	return nil, false, fmt.Errorf("the operator %s has no meaning to compare with", e.Op)
}

func wrapped(n *big.Int, t Type) *big.Int {
	if t.IsBool() {
		return n
	}
	size := new(big.Int).Lsh(big.NewInt(1), uint(t.Bits))
	n = new(big.Int).Mod(n, size)
	if t.Signed && n.Bit(t.Bits-1) == 1 {
		n.Sub(n, size)
	}
	return n
}
