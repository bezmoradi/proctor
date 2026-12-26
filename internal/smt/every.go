package smt

import (
	"errors"
	"fmt"
	"maps"
	"math/big"
	"strings"

	"proctor/internal/proof"
)

const writtenOut = 64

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
		if fixed && alsoFixed && (first >= end || uint64(end)-uint64(first) <= uint64(max(writtenOut, s.cells))) {
			return s.written(e, at, first, end, false)
		}
	}
	if s.table {
		return s.written(e, at, 0, int64(s.cells), true)
	}
	return s.chosen(e, at)
}

func (s *script) ends(e proof.Expr) (from, to linear, err error) {
	if from, err = s.linear(e.Args[1]); err != nil {
		return from, to, err
	}
	to, err = s.linear(e.Args[2])
	return from, to, err
}

func (s *script) written(e proof.Expr, at side, first, end int64, guarded bool) (string, error) {
	parts := []string{"(and true"}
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
	le, lt := "bvule", "bvult"
	switch {
	case s.whole:
		le, lt = "<=", "<"
	case e.Args[0].Type.Signed:
		le, lt = "bvsle", "bvslt"
	}
	return fmt.Sprintf("(and (%s %s %s) (%s %s %s))", le, from, value, lt, value, to), nil
}

func (s *script) chosen(e proof.Expr, at side) (string, error) {
	name := s.fresh("p", proof.Bool)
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
