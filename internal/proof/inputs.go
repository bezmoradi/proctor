package proof

import (
	"math/big"
	"math/rand/v2"
	"slices"
	"strings"
)

const (
	everyInputBits = 9
	mostCombined   = 512
	mixedCases     = 256
	scatteredCases = 256
	seedHigh       = 0x70726f63746f72
	seedLow        = 0x70726f7665
)

type chooser struct {
	params []Variable
	pools  [][]*big.Int
	source *rand.PCG
	cases  []Case
	taken  map[string]bool
}

func fewInputs(params []Variable) bool {
	bits := 0
	for _, p := range params {
		bits += max(p.Type.Bits, 1)
	}
	return bits <= everyInputBits
}

func chooseCases(f Function, rules []rule) []Case {
	c := newChooser(f, rules)
	if fewInputs(f.Params) {
		c.everyInput(nil)
		return c.cases
	}
	edges, combined := make([][]*big.Int, len(f.Params)), 1
	for i, p := range f.Params {
		edges[i] = fitting(p.Type, edgeNumbers(p.Type))
		combined = min(combined*len(edges[i]), mostCombined+1)
	}
	if combined <= mostCombined {
		c.combine(edges, nil)
	}
	for i, pool := range c.pools {
		for _, n := range pool {
			input := c.mixed()
			input[i] = n
			c.add(Case{Values: input})
		}
	}
	for range mixedCases {
		c.add(Case{Values: c.mixed()})
	}
	for range scatteredCases {
		c.add(Case{Values: c.scattered()})
	}
	return c.cases
}

func newChooser(f Function, rules []rule) *chooser {
	c := &chooser{params: f.Params, source: rand.NewPCG(seedHigh, seedLow), taken: map[string]bool{}}
	var numbers []*big.Int
	for _, n := range occurring(f.Steps, rules) {
		numbers = append(numbers, n, plus(n, -1), plus(n, 1), new(big.Int).Neg(n))
	}
	for _, p := range f.Params {
		c.pools = append(c.pools, fitting(p.Type, slices.Concat(edgeNumbers(p.Type), numbers)))
	}
	return c
}

func plus(n *big.Int, by int64) *big.Int { return new(big.Int).Add(n, big.NewInt(by)) }

func edgeNumbers(t Type) []*big.Int {
	if t.IsBool() {
		return []*big.Int{new(big.Int), big.NewInt(1)}
	}
	lo, hi := limits(t)
	return []*big.Int{new(big.Int), big.NewInt(1), big.NewInt(-1), big.NewInt(2), lo, hi, plus(lo, 1), plus(hi, -1)}
}

func fitting(t Type, numbers []*big.Int) []*big.Int {
	lo, hi := new(big.Int), big.NewInt(1)
	if !t.IsBool() {
		lo, hi = limits(t)
	}
	var out []*big.Int
	seen := map[string]bool{}
	for _, n := range numbers {
		if n.Cmp(lo) < 0 || n.Cmp(hi) > 0 || seen[n.String()] {
			continue
		}
		seen[n.String()] = true
		out = append(out, n)
	}
	return out
}

func occurring(steps []Step, rules []rule) []*big.Int {
	var out []*big.Int
	power := func(bits int) {
		out = append(out, new(big.Int).Lsh(big.NewInt(1), uint(bits)))
	}
	var inExpr func(Expr)
	inExpr = func(e Expr) {
		switch e.Op {
		case OpPut:
			if e.isTextConstant() {
				inExpr(e.Args[0])
				return
			}
		case OpConst:
			out = append(out, e.Number)
		case OpShl, OpShr:
			out = append(out, big.NewInt(int64(e.Type.Bits)))
		case OpConvert:
			power(e.Type.Bits)
			power(e.Type.Bits - 1)
			power(e.Args[0].Type.Bits - 1)
		}
		for _, a := range e.Args {
			inExpr(a)
		}
	}
	var inSteps func([]Step)
	inSteps = func(list []Step) {
		for _, s := range list {
			inExpr(s.Condition)
			for _, v := range s.Values {
				inExpr(v)
			}
			for _, part := range s.parts() {
				inSteps(part)
			}
		}
	}
	inSteps(steps)
	var inTerm func(Term)
	inTerm = func(t Term) {
		if t.Number != nil {
			out = append(out, t.Number)
		}
		for _, a := range t.Args {
			inTerm(a)
		}
	}
	for _, r := range rules {
		inTerm(r.term)
	}
	return out
}

func (c *chooser) add(drawn Case) {
	input := slices.Clone(drawn.Values)
	var texts []string
	for i, p := range c.params {
		if at := pointerOf(p, c.params); at >= 0 && input[at].Sign() == 0 {
			input[i] = new(big.Int)
		}
	}
	for _, numbers := range append([]Memory{input}, drawn.Memories...) {
		for _, n := range numbers {
			texts = append(texts, n.String())
		}
	}
	if key := strings.Join(texts, " "); !c.taken[key] {
		c.taken[key] = true
		c.cases = append(c.cases, Case{Values: input, Memories: drawn.Memories})
	}
}

func (c *chooser) everyInput(input []*big.Int) {
	if len(input) == len(c.params) {
		c.add(Case{Values: input})
		return
	}
	lo, hi := new(big.Int), big.NewInt(1)
	if t := c.params[len(input)].Type; !t.IsBool() {
		lo, hi = limits(t)
	}
	for n := lo; n.Cmp(hi) <= 0; n = plus(n, 1) {
		c.everyInput(append(slices.Clip(input), n))
	}
}

func (c *chooser) combine(pools [][]*big.Int, input []*big.Int) {
	if len(input) == len(pools) {
		c.add(Case{Values: input})
		return
	}
	for _, n := range pools[len(input)] {
		c.combine(pools, append(slices.Clip(input), n))
	}
}

func (c *chooser) mixed() []*big.Int {
	input := make([]*big.Int, len(c.params))
	for i, pool := range c.pools {
		input[i] = pool[c.source.Uint64()%uint64(len(pool))]
	}
	return input
}

func (c *chooser) scattered() []*big.Int {
	input := make([]*big.Int, len(c.params))
	for i, p := range c.params {
		input[i] = c.number(p.Type)
		if i > 0 && c.source.Uint64()%4 == 0 {
			near := fitting(p.Type, []*big.Int{plus(input[i-1], int64(c.source.Uint64()%3)-1)})
			input[i] = append(near, input[i])[0]
		}
	}
	return input
}

func (c *chooser) number(t Type) *big.Int {
	if t.IsBool() {
		return new(big.Int).SetUint64(c.source.Uint64() % 2)
	}
	bits := 1 + c.source.Uint64()%uint64(t.Bits)
	n := new(big.Int).SetUint64(c.source.Uint64() >> (64 - bits))
	if !t.Signed {
		return n
	}
	lo, hi := limits(t)
	if n.Cmp(hi) > 0 {
		return n.Add(n, new(big.Int).Lsh(lo, 1))
	}
	if c.source.Uint64()%2 == 0 {
		return n.Neg(n)
	}
	return n
}
