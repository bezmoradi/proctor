package proof

import (
	"context"
	"fmt"
	"math/big"
	"slices"
)

const casesForEachSide = 4

func (q *inquiry) search(ctx context.Context, rows []row) ([][]*big.Int, error) {
	if fewInputs(q.function.Params) {
		return nil, nil
	}
	c := newChooser(q.function, slices.Concat(q.requires, q.ensures))
	var found [][]*big.Int
	for i, s := range q.paths.sides {
		reached := 0
		for _, r := range rows {
			if r.sides[i] {
				reached++
			}
		}
		more, err := q.inputsFor(ctx, s, c, casesForEachSide-reached)
		if err != nil {
			return nil, err
		}
		found = append(found, more...)
	}
	return found, nil
}

func (q *inquiry) inputsFor(ctx context.Context, s side, c *chooser, count int) ([][]*big.Int, error) {
	if count <= 0 {
		return nil, nil
	}
	ask := Question{Inputs: q.function.Params, Definitions: q.paths.definitions, Conditions: []Expr{s.taken}, Wanted: q.function.Params}
	first := q.solver.Find(ctx, ask)
	switch {
	case first.Undecided != "":
		return nil, fmt.Errorf("which input takes the branch at %s, to compare it with the compiled function: %s", s.place, first.Undecided)
	case !first.Found:
		return nil, nil
	}
	ask.Quick = true
	out := [][]*big.Int{first.Values}
	for len(out) < count {
		out = append(out, q.near(ctx, ask, first.Values, c))
	}
	return out, nil
}

func (q *inquiry) near(ctx context.Context, ask Question, input []*big.Int, c *chooser) []*big.Int {
	wish, op := c.mixed(), OpEq
	if c.source.Uint64()%2 == 0 {
		wish = c.scattered()
	}
	if len(wish) == 1 && !q.function.Params[0].Type.IsBool() {
		op = OpLe
	}
	for i, p := range q.function.Params {
		closer := ask
		closer.Conditions = append(slices.Clip(ask.Conditions), Apply(op, Bool, Const(p.Type, wish[i]), Read(p)))
		if a := q.solver.Find(ctx, closer); a.Found {
			ask, input = closer, a.Values
		}
	}
	return input
}
