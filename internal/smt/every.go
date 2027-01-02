package smt

import (
	"errors"
	"fmt"
	"maps"
	"math/big"
	"slices"
	"strings"

	"proctor/internal/proof"
)

const (
	writtenOut  = 64
	mostWritten = writtenOut * writtenOut
)

type side int

const (
	asked   side = -1
	either  side = 0
	assumed side = 1
)

func (at side) argument(e proof.Expr, i int) side {
	switch e.Op {
	case proof.OpAnd, proof.OpOr:
		return at
	case proof.OpNot:
		return -at
	case proof.OpChoose:
		if i > 0 {
			return at
		}
	}
	return either
}

func (s *script) every(e proof.Expr, at side) (string, error) {
	if len(e.Args) != 2 && len(e.Args) != 4 {
		return "", wrongTypes(e)
	}
	v, rule := e.Args[0], e.Args[len(e.Args)-1]
	if v.Op != proof.OpVar || v.Type.Memory || !rule.Type.IsBool() || !e.Type.IsBool() {
		return "", wrongTypes(e)
	}
	if _, taken := s.symbol(v.Name); taken {
		return "", fmt.Errorf("the translated function has two variables named %s", v.Name)
	}
	if rule.Op == proof.OpEq && s.alike(rule.Args[0], rule.Args[1]) {
		return "true", nil
	}
	if len(e.Args) == 2 {
		if s.table {
			return "", errors.New("a rule about every value of a type can't be calculated")
		}
		return s.chosen(e, at)
	}
	if v.Type.IsBool() || e.Args[1].Type != v.Type || e.Args[2].Type != v.Type {
		return "", wrongTypes(e)
	}
	if v.Type == number {
		from, to, err := s.ends(e)
		if err != nil {
			return "", err
		}
		first, fixed := from.constant()
		end, alsoFixed := to.constant()
		if fixed && alsoFixed && (first >= end || s.fewTurns(uint64(end)-uint64(first))) {
			return s.written(e, at, first, end, false)
		}
	}
	if s.table {
		return s.written(e, at, 0, int64(s.cells), true)
	}
	if v.Type == number && s.cells > 0 && at != asked && s.fewTurns(uint64(s.cells)) {
		return s.shown(e, at)
	}
	return s.chosen(e, at)
}

func (s *script) fewTurns(n uint64) bool {
	return n <= uint64(max(writtenOut, s.cells)) && (s.table || s.around <= 1 || n*s.around <= mostWritten)
}

func (s *script) alike(a, b proof.Expr) bool {
	a, b = s.renamed(a), s.renamed(b)
	if a.Op == "" || a.Op != b.Op || a.Type != b.Type || a.Name != b.Name || a.Op == proof.OpConst && (a.Number == nil || b.Number == nil || a.Number.Cmp(b.Number) != 0) {
		return false
	}
	return slices.EqualFunc(a.Args, b.Args, s.alike)
}

func (s *script) renamed(memory proof.Expr) proof.Expr {
	for memory.Op == proof.OpVar && s.memories[memory.Name].Op == proof.OpVar {
		memory = s.memories[memory.Name]
	}
	return memory
}

func (s *script) shown(e proof.Expr, at side) (string, error) {
	from, err := s.expr(e.Args[1])
	if err != nil {
		return "", err
	}
	to, err := s.expr(e.Args[2])
	if err != nil {
		return "", err
	}
	le, _ := s.order(number)
	fmt.Fprintf(&s.text, "(assert (or (%s %s %s) (and (%s %s %s) (%s %s %s))))\n", le, to, from, le, s.sum(linear{}), from, le, to, s.sum(linear{plus: uint64(s.cells)}))
	return s.written(e, at, 0, int64(s.cells), true)
}

func (s *script) ends(e proof.Expr) (from, to linear, err error) {
	if from, err = s.linear(e.Args[1]); err != nil {
		return from, to, err
	}
	to, err = s.linear(e.Args[2])
	return from, to, err
}

func (s *script) written(e proof.Expr, at side, first, end int64, guarded bool) (string, error) {
	parts, around := []string{"(and true"}, s.around
	defer func() { s.around = around }()
	s.around = max(around, 1) * uint64(max(end-first, 1))
	for k := first; k < end; k++ {
		value, err := s.known(e.Args[0].Type, big.NewInt(k))
		if err != nil {
			return "", err
		}
		text, err := s.instance(e, s.bound, value, at, guarded)
		if err != nil {
			return "", err
		}
		parts = append(parts, text)
	}
	return strings.Join(parts, " ") + ")", nil
}

func (s *script) known(t proof.Type, n *big.Int) (linear, error) {
	if t == number {
		return linear{plus: new(big.Int).And(n, new(big.Int).SetUint64(minus)).Uint64()}, nil
	}
	text, err := s.constant(t, n)
	return atom(text), err
}

func (s *script) instance(e proof.Expr, bound map[string]symbol, value linear, at side, guarded bool) (string, error) {
	v := e.Args[0]
	outer := s.bound
	defer func() { s.bound = outer }()
	s.bound = maps.Clone(bound)
	s.bound[v.Name] = symbol{name: s.sum(value), t: v.Type, sum: &value}
	rule, err := s.write(e.Args[len(e.Args)-1], at)
	if err != nil || !guarded {
		return rule, err
	}
	inside, err := s.inside(e, s.sum(value))
	if s.table {
		return fmt.Sprintf("(ite %s %s true)", inside, rule), err
	}
	return fmt.Sprintf("(or (not %s) %s)", inside, rule), err
}

func (s *script) inside(e proof.Expr, value string) (string, error) {
	if len(e.Args) == 2 {
		return "true", nil
	}
	from, err := s.expr(e.Args[1])
	if err != nil {
		return "", err
	}
	to, err := s.expr(e.Args[2])
	if err != nil {
		return "", err
	}
	le, lt := s.order(e.Args[0].Type)
	return fmt.Sprintf("(and (%s %s %s) (%s %s %s))", le, from, value, lt, value, to), nil
}

func (s *script) order(t proof.Type) (le, lt string) {
	switch {
	case s.whole:
		return "<=", "<"
	case t.Signed:
		return "bvsle", "bvslt"
	}
	return "bvule", "bvult"
}

func (s *script) sameItems(e proof.Expr) (string, bool, error) {
	v, rule := e.Args[0], e.Args[len(e.Args)-1]
	if len(e.Args) != 4 || v.Type != number || !isZero(e.Args[1]) || rule.Op != proof.OpEq || rule.Args[0].Op != proof.OpItem || rule.Args[1].Op != proof.OpItem {
		return "", false, nil
	}
	count, err := s.expr(e.Args[2])
	if err != nil {
		return "", false, err
	}
	var runs [2]string
	for i, item := range rule.Args {
		start, ok, err := s.start(item.Args[1], v)
		if err != nil || !ok {
			return "", false, err
		}
		if runs[i], err = s.run(item.Args[0], start, count); err != nil {
			return "", false, err
		}
	}
	return "(= " + runs[0] + " " + runs[1] + ")", true, nil
}

func isZero(e proof.Expr) bool {
	return e.Op == proof.OpConst && e.Number != nil && e.Number.Sign() == 0
}

func (s *script) start(address, v proof.Expr) (text string, ok bool, err error) {
	at, err := s.probe(s.bound, v).linear(address)
	if err != nil || at.times[unknownValue] != 1 {
		return "", false, err
	}
	text = s.sum(at.add(atom(unknownValue), minus))
	return text, !strings.Contains(text, unknownValue), nil
}

func (s *script) run(memory proof.Expr, start, count string) (string, error) {
	in, err := s.item(s.renamed(memory), "a")
	if err != nil {
		return "", err
	}
	sort := s.function("runs of items", func(name string) string { return fmt.Sprintf("(declare-sort %s 0)", name) })
	name := s.function("a run of "+in, func(name string) string {
		return fmt.Sprintf("(declare-fun %s (%s %s) %s)", name, s.sort(number), s.sort(number), sort)
	})
	return fmt.Sprintf("(%s %s %s)", name, start, count), nil
}

func (s *script) chosen(e proof.Expr, at side) (string, error) {
	name, known, err := s.sameItems(e)
	if err != nil {
		return "", err
	}
	if !known {
		name = s.fresh("p", proof.Bool)
	}
	if at != asked {
		s.open = append(s.open, &every{name: name, expr: e, bound: s.bound})
	}
	if at != assumed {
		k := s.fresh("k", e.Args[0].Type)
		s.witnesses = append(s.witnesses, symbol{name: k, t: e.Args[0].Type})
		broken, err := s.instance(e, s.bound, atom(k), asked, true)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&s.text, "(assert (or %s (not %s)))\n", name, broken)
	}
	return name, nil
}

func (s *script) fresh(kind string, t proof.Type) string {
	s.made++
	name := fmt.Sprintf("%s%d", kind, s.made)
	s.declare(name, t)
	return name
}
