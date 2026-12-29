package proof

import (
	"fmt"
	"slices"
	"strings"
)

type sharing struct {
	numbers map[string]int
	defined map[int]Variable
}

func newSharing() *sharing {
	return &sharing{numbers: map[string]int{}, defined: map[int]Variable{}}
}

func (s *sharing) number(e Expr) int {
	var key strings.Builder
	fmt.Fprintf(&key, "%s|%v|%q|%v", e.Op, e.Type, e.Name, e.Number)
	for _, a := range e.Args {
		fmt.Fprintf(&key, "|%d", s.number(a))
	}
	n, known := s.numbers[key.String()]
	if !known {
		n = len(s.numbers)
		s.numbers[key.String()] = n
	}
	return n
}

func (s *sharing) want(t *Table, e Expr) {
	short := e
	if len(e.Args) > 0 && e.Op != OpEvery {
		short.Args = slices.Clone(e.Args)
		for i, a := range e.Args {
			short.Args[i] = s.shortened(a)
		}
	}
	t.want(short)
	s.defined[s.number(e)] = t.Wanted[len(t.Wanted)-1]
}

func (s *sharing) shortened(e Expr) Expr {
	if len(e.Args) == 0 || e.Type.Memory {
		return e
	}
	if v, defined := s.defined[s.number(e)]; defined {
		return Read(v)
	}
	if e.Op == OpEvery {
		return e
	}
	args := make([]Expr, len(e.Args))
	for i, a := range e.Args {
		args[i] = s.shortened(a)
	}
	e.Args = args
	return e
}
