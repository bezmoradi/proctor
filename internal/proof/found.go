package proof

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"slices"
)

func (p *plan) counts(v Variable) bool {
	after := p.loop.After
	return v.answersTo(turnsTold) && len(after) > 0 && slices.ContainsFunc(after[len(after)-1].Targets, func(t Variable) bool { return t.Name == v.Name })
}

func numbersIn(e Expr) []Variable {
	if e.Op == OpVar {
		return []Variable{{Name: e.Name, Type: e.Type}}
	}
	var out []Variable
	for _, a := range e.Args {
		out = append(out, numbersIn(a)...)
	}
	return out
}

func constantsIn(e Expr) []Expr {
	if e.Op == OpConst {
		return []Expr{e}
	}
	var out []Expr
	for _, a := range e.Args {
		out = append(out, constantsIn(a)...)
	}
	return out
}

func (q *inquiry) candidates(p *point) []Expr {
	var scope []Variable
	add := func(v Variable) {
		_, known := p.start[v.Name]
		isPart := slices.ContainsFunc(p.loop.Lists, func(l List) bool { return l.has(v.Name) && v.Name != l.Length })
		if known && !isPart && !v.Type.Memory && !v.Type.IsBool() && !slices.ContainsFunc(scope, func(s Variable) bool { return s.Name == v.Name }) {
			scope = append(scope, v)
		}
	}
	for _, v := range slices.Concat(p.loop.Variables, numbersIn(p.loop.Left), p.tested) {
		add(v)
	}
	isChanged := func(name string) bool {
		return slices.ContainsFunc(p.changed, func(v Variable) bool { return v.Name == name })
	}
	for _, v := range q.function.Params {
		if isChanged(v.Name) && slices.ContainsFunc(scope, func(s Variable) bool { return s.Name == v.Name }) {
			scope = append(scope, v.asGiven())
		}
	}
	zero := zeroOf(address)
	var out []Expr
	for i, a := range scope {
		if isChanged(a.Name) {
			if a.Type.Signed {
				out = append(out, compared(OpLe, zero, Read(a)))
			}
			out = append(out, compared(OpLt, zero, Read(a)), compared(OpLe, Read(a), zero))
			entry := Read(Variable{Name: atEntry + a.Name, Type: a.Type})
			out = append(out, compared(OpLe, entry, Read(a)), compared(OpLe, Read(a), entry))
		}
		for _, b := range scope[i+1:] {
			if isChanged(a.Name) || isChanged(b.Name) {
				for _, op := range []Op{OpLe, OpLt} {
					out = append(out, compared(op, Read(a), Read(b)), compared(op, Read(b), Read(a)))
				}
			}
		}
	}
	for _, a := range scope {
		for _, c := range p.limits {
			if isChanged(a.Name) && !c.Type.IsBool() {
				out = append(out, limited(Read(a), c.Number)...)
			}
		}
	}
	return append(out, q.memoryCandidates(p, isChanged)...)
}

func limited(a Expr, n *big.Int) []Expr {
	exactly := func(n *big.Int) Expr { return Const(Type{Bits: signedBits(n), Signed: true}, n) }
	return []Expr{
		compared(OpLe, a, exactly(plus(n, 1))), compared(OpLe, a, exactly(n)), compared(OpLt, a, exactly(n)),
		compared(OpLe, exactly(plus(n, -1)), a), compared(OpLe, exactly(n), a), compared(OpLt, exactly(n), a),
	}
}

func (q *inquiry) memoryCandidates(p *point, isChanged func(string) bool) []Expr {
	free := q.function.Free
	if free.Name == "" {
		return nil
	}
	given := number64(asGiven(free.Name))
	entry := func(v Variable) Expr { return Read(Variable{Name: atEntry + v.Name, Type: v.Type}) }
	atMost := func(a, b Expr) Expr { return Apply(OpLe, Bool, a, b) }
	var out []Expr
	if isChanged(free.Name) {
		out = append(out, atMost(entry(free), Read(free)), atMost(Read(free), numberOf(farthest)))
	}
	parts := func(l List) []string { return []string{l.Start, l.Length, l.Capacity, l.Set} }
	for _, l := range p.loop.Lists {
		if !slices.ContainsFunc(parts(l), isChanged) {
			continue
		}
		out = append(out, l.facts(free)...)
		if !l.isText() {
			if room := (Variable{Name: l.Capacity, Type: address}); isChanged(l.Capacity) {
				out = append(out, atMost(entry(room), Read(room)))
			}
			if left := p.loop.Left; left.Op != "" && isChanged(l.Length) {
				spare := Apply(OpSub, address, number64(l.Capacity), number64(l.Length))
				out = append(out, compared(OpLe, left, spare), compared(OpLt, left, spare))
			}
			out = append(out, Either(Apply(OpEq, Bool, number64(l.Capacity), numberOf(0)), atMost(given, number64(l.Start))))
		}
	}
	for _, l := range p.loop.Lists {
		for _, i := range l.Items {
			if i.isPlain() || !slices.ContainsFunc(i.parts(), isChanged) {
				continue
			}
			k := number64("an item of " + l.Name)
			out = append(out, Apply(OpEvery, Bool, k, numberOf(0), number64(l.Capacity), i.keptAt(Apply(OpAdd, address, number64(l.Start), k), free)))
		}
	}
	for _, l := range p.loop.Lists {
		for _, outer := range l.Items {
			for _, i := range heldIn([]List{{Items: outer.Items}}) {
				if slices.ContainsFunc(i.parts(), isChanged) {
					at := number64("an item of " + i.Memory)
					out = append(out, Apply(OpEvery, Bool, at, numberOf(0), Read(free), i.keptAt(at, free)))
				}
			}
		}
	}
	first := numberOf(q.function.firstAddress())
	for _, m := range p.changed {
		if !m.Type.Memory {
			continue
		}
		at := number64("an address in " + m.Name)
		same := func(from, to Expr) Expr {
			item := func(memory Expr) Expr { return Apply(OpItem, m.Type.item(), memory, at) }
			return Apply(OpEvery, Bool, at, from, to, Apply(OpEq, Bool, item(Read(m)), item(entry(m))))
		}
		out = append(out, same(first, given))
		if isChanged(free.Name) {
			out = append(out, same(first, entry(free)))
		}
		for _, l := range p.loop.Lists {
			holds := slices.ContainsFunc(l.Items, func(i Item) bool { return slices.Contains(i.parts(), m.Name) })
			if holds && !l.isText() && !slices.ContainsFunc(parts(l), isChanged) {
				start := number64(l.Start)
				out = append(out, same(start, Apply(OpAdd, address, start, number64(l.Capacity))))
			}
		}
	}
	return out
}

func (f Function) firstAddress() int64 {
	first := int64(0)
	for _, put := range constantPuts(f.Steps) {
		first = min(first, put.Args[1].Number.Int64())
	}
	return first
}

func compared(op Op, a, b Expr) Expr {
	bits := 0
	for _, e := range []Expr{a, b} {
		lo, hi := Limits(e.Type)
		bits = max(bits, signedBits(lo), signedBits(hi))
	}
	wide := Type{Bits: bits, Signed: true}
	return Apply(op, Bool, widen(a, wide), widen(b, wide))
}

func (q *inquiry) guessRules() error {
	v, err := q.byPlans()
	if err != nil {
		return err
	}
	for _, p := range v.points {
		p.own = q.candidates(p)
		for _, s := range q.studies {
			if !s.allowed || !s.ran {
				continue
			}
			for _, h := range s.run.heads {
				if h.loop != p.loop.Number {
					continue
				}
				if err := q.stopped(); err != nil {
					return err
				}
				env := q.function.withGiven(h.whole(), s.input)
				for name, v := range h.entry {
					env[atEntry+name] = v
				}
				p.own = slices.DeleteFunc(p.own, func(e Expr) bool {
					held, err := (&exactRun{left: mostRun}).value(e, env)
					return err != nil || held.number.Sign() == 0
				})
			}
		}
	}
	return nil
}

func (q *inquiry) byPlans() (*view, error) {
	return q.view(nil, following{fixed: q.lengths(nil), plans: q.plans}, 0)
}

func (q *inquiry) ownRules(ctx context.Context) (*view, error) {
	if err := q.guessRules(); err != nil {
		return nil, err
	}
	for {
		v, err := q.byPlans()
		if err != nil {
			return nil, err
		}
		dropped := false
		for _, p := range v.points {
			q.doing = "looking for facts that hold at " + p.named()
			for _, m := range v.moments(p) {
				kept, err := v.stillKept(ctx, m)
				if err != nil {
					return nil, err
				}
				if len(kept) < len(p.own) {
					p.own, dropped = kept, true
					break
				}
			}
		}
		if !dropped {
			return v, nil
		}
	}
}

func (v *view) stillKept(ctx context.Context, m moment) ([]Expr, error) {
	own := m.at.own
	held, err := v.all(own, m.at.withEntry(v.atLoop(m.vars)))
	if err != nil {
		return nil, err
	}
	asked := *v
	asked.definitions = slices.Clone(v.definitions)
	wanted, broken := make([]Variable, len(held)), Truth(false)
	for i, h := range held {
		wanted[i] = Variable{Name: fmt.Sprintf("held@%d", i), Type: Bool}
		asked.definitions = append(asked.definitions, Definition{wanted[i], h})
		broken = Either(broken, Not(Read(wanted[i])))
	}
	if len(own) == 0 {
		return own, nil
	}
	ask := func(broken Expr, wanted []Variable, whole bool) (Answer, error) {
		a, err := asked.ask(ctx, v.assuming(goal{conditions: []Expr{m.reached, broken}}, m.facts), wanted, whole, true)
		if err == nil && ctx.Err() != nil {
			err = errors.New(a.Undecided)
		}
		return a, err
	}
	a, err := ask(broken, wanted, true)
	if err != nil || a.none() {
		return own, err
	}
	var kept []Expr
	if a.metValues() {
		for i, e := range own {
			if a.Values[i].Sign() != 0 {
				kept = append(kept, e)
			}
		}
		if len(kept) < len(own) {
			return kept, nil
		}
	}
	kept = nil
	for i, e := range own {
		for _, whole := range []bool{true, false} {
			if a, err = ask(Not(Read(wanted[i])), nil, whole); err != nil {
				return nil, err
			}
			if a.none() {
				kept = append(kept, e)
				break
			}
		}
	}
	return kept, nil
}
