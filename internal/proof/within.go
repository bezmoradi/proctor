package proof

import (
	"maps"
	"math/big"
	"slices"
)

func (s scope) holds(pointer string) (is Expr, known bool) {
	at := slices.IndexFunc(s.known, func(v Variable) bool { return v.Name == pointer })
	if pointer == "" || at < 0 {
		return Expr{}, false
	}
	is = Read(s.known[at])
	if outer, inside := s.holds(s.known[at].Within); inside {
		is = Both(outer, is)
	}
	return is, true
}

func (s scope) ruled(v Variable, within string) Expr {
	there, inside := s.holds(within)
	switch {
	case !inside:
		return Read(v)
	case v.Type.IsBool():
		return Both(there, Read(v))
	}
	return Apply(OpChoose, v.Type, there, Read(v), zeroOf(v.Type))
}

type sight struct {
	vars    []Variable
	numbers map[string]*big.Int
}

func (s sight) hides(pointer string) bool {
	at := slices.IndexFunc(s.vars, func(v Variable) bool { return v.Name == pointer })
	if pointer == "" || at < 0 || s.numbers[pointer] == nil {
		return false
	}
	return s.numbers[pointer].Sign() == 0 || s.hides(s.vars[at].Within)
}

func (s sight) read(lists []List) map[string]*big.Int {
	out := maps.Clone(s.numbers)
	hide := func(name string) {
		if out[name] != nil {
			out[name] = new(big.Int)
		}
	}
	for _, v := range s.vars {
		if s.hides(v.Within) {
			hide(v.Name)
		}
	}
	for _, l := range lists {
		if s.hides(l.Within) {
			hide(l.Start)
			hide(l.Length)
			hide(l.Capacity)
			hide(l.Set)
		}
	}
	return out
}

func (s sight) seen(o Seen, vars []Variable, lists []List) Seen {
	numbers := s.read(lists)
	o.Values, o.Items = slices.Clone(o.Values), slices.Clone(o.Items)
	for i, v := range vars {
		o.Values[i] = numbers[v.Name]
	}
	at := 0
	for _, l := range lists {
		for range l.entries() {
			if s.hides(l.Within) {
				o.Items[at] = Memory{}
			}
			at++
		}
	}
	return o
}

func numbersOf(vars []Variable, values []*big.Int) map[string]*big.Int {
	out := map[string]*big.Int{}
	for i, v := range vars {
		out[v.Name] = values[i]
	}
	return out
}

func (f Function) lists() []List { return slices.Concat(f.Given, f.Returned) }

func (f Function) sees(c Case) sight { return sight{f.Params, f.numbers(c)} }

func (f Function) bare(c Case) (bare Case, differs bool) {
	numbers := f.sees(c).read(f.Given)
	out := Case{Memories: c.Memories}
	for i, p := range f.Params {
		out.Values = append(out.Values, numbers[p.Name])
		differs = differs || out.Values[i].Cmp(c.Values[i]) != 0
	}
	return out, differs
}

func (f Function) runnable(cases []Case) []Case {
	if f.By != "" {
		return cases
	}
	out := make([]Case, len(cases))
	for i, c := range cases {
		out[i], _ = f.bare(c)
	}
	return out
}

func (s sight) with(vars []Variable, values []*big.Int) sight {
	numbers := numbersOf(vars, values)
	for name, n := range s.numbers {
		if numbers[name] == nil {
			numbers[name] = n
		}
	}
	return sight{slices.Concat(vars, s.vars), numbers}
}

func (f Function) meets(rules []rule, c Case) (bool, error) {
	names, err := f.givenAmounts(c)
	if err != nil {
		return false, err
	}
	return allHold(rules, names)
}
