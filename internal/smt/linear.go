package smt

import (
	"fmt"
	"maps"
	"math/big"
	"slices"

	"proctor/internal/proof"
)

const (
	addressBits = 64
	minus       = ^uint64(0)
)

var number = proof.Type{Bits: addressBits, Signed: true}

type linear struct {
	times map[string]uint64
	plus  uint64
}

func atom(text string) linear { return linear{times: map[string]uint64{text: 1}} }

func (v symbol) linear() linear {
	if v.sum != nil {
		return *v.sum
	}
	return atom(v.name)
}

func (l linear) add(other linear, times uint64) linear {
	out := linear{times: map[string]uint64{}, plus: l.plus + other.plus*times}
	maps.Copy(out.times, l.times)
	for name, n := range other.times {
		if out.times[name] += n * times; out.times[name] == 0 {
			delete(out.times, name)
		}
	}
	return out
}

func (l linear) holds(part linear) bool {
	for name, n := range part.times {
		if l.times[name] != n {
			return false
		}
	}
	return true
}

func (s *script) sum(l linear) string {
	names := slices.Sorted(maps.Keys(l.times))
	if s.whole {
		return l.whole(names)
	}
	var parts []string
	for _, name := range names {
		if n := l.times[name]; n != 1 {
			name = fmt.Sprintf("(bvmul %s %s)", name, address(n))
		}
		parts = append(parts, name)
	}
	if l.plus != 0 || len(parts) == 0 {
		parts = append(parts, address(l.plus))
	}
	out := parts[0]
	for _, part := range parts[1:] {
		out = fmt.Sprintf("(bvadd %s %s)", out, part)
	}
	return out
}

func address(n uint64) string { return fmt.Sprintf("(_ bv%d %d)", n, addressBits) }

func (s *script) linear(e proof.Expr) (linear, error) {
	if e.Type == number {
		switch e.Op {
		case proof.OpConst:
			if e.Number != nil {
				return s.known(e.Type, e.Number)
			}
		case proof.OpConvert:
			if n := e.Args[0]; n.Op == proof.OpConst && n.Number != nil && fitsIn(n.Number, n.Type) && fitsIn(n.Number, e.Type) {
				return s.known(e.Type, n.Number)
			}
		case proof.OpVar:
			if v, ok := s.symbol(e.Name); ok && v.t == e.Type {
				return v.linear(), nil
			}
		}
		if adds(e.Op) {
			return s.combined(e)
		}
	}
	text, err := s.expr(e)
	return atom(text), err
}

func fitsIn(n *big.Int, t proof.Type) bool {
	lo, hi := proof.Limits(t)
	return lo.Cmp(n) <= 0 && n.Cmp(hi) <= 0
}

func adds(op proof.Op) bool { return op == proof.OpAdd || op == proof.OpSub || op == proof.OpNeg }

func (s *script) combined(e proof.Expr) (linear, error) {
	if err := checkTypes(e); err != nil {
		return linear{}, err
	}
	var out linear
	for i, a := range e.Args {
		part, err := s.linear(a)
		if err != nil {
			return linear{}, err
		}
		times := uint64(1)
		if e.Op == proof.OpNeg || e.Op == proof.OpSub && i == 1 {
			times = minus
		}
		out = out.add(part, times)
	}
	return out, nil
}

func (l linear) constant() (int64, bool) { return int64(l.plus), len(l.times) == 0 }
