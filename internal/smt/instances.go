package smt

import (
	"fmt"
	"maps"
	"strings"

	"proctor/internal/proof"
)

const (
	passes        = 2
	mostInstances = 4000
	longestScript = 8 << 20
	unknownValue  = "?"
)

type every struct {
	name  string
	expr  proof.Expr
	bound map[string]symbol
	tried map[string]bool
	reads []read
	ends  []linear
}

func (s *script) instances() error {
	made := 0
	for range passes {
		reads, witnesses := s.reads, s.witnesses
		for _, q := range s.open {
			if q.tried == nil {
				q.tried = map[string]bool{}
				if err := s.findReads(q); err != nil {
					return err
				}
			}
			for _, value := range s.candidates(q, reads, witnesses) {
				text := s.sum(value)
				if q.tried[text] || made == mostInstances {
					continue
				}
				q.tried[text] = true
				made++
				if err := s.assume(q, value); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (s *script) assume(q *every, value linear) error {
	rule, err := s.instance(q.expr, q.bound, value, assumed, true)
	if err != nil {
		return err
	}
	fmt.Fprintf(&s.text, "(assert (or (not %s) %s))\n", q.name, rule)
	return s.fits()
}

func (s *script) fits() error {
	if s.text.Len() > longestScript {
		return fmt.Errorf("the question is longer than the %d MB Proctor gives Z3; split the function, or use simpler rules", longestScript>>20)
	}
	return nil
}

func (s *script) candidates(q *every, reads []read, witnesses []symbol) []linear {
	t := q.expr.Args[0].Type
	var out []linear
	for _, own := range q.reads {
		for _, met := range reads {
			if met.item == own.item {
				out = append(out, met.at.add(own.at, minus))
			}
		}
	}
	if len(q.reads) == 0 {
		out = append(out, q.ends...)
		witnesses = append(s.scalars, witnesses...)
	}
	for _, w := range witnesses {
		if w.t == t {
			out = append(out, w.linear())
		}
	}
	return out
}

func (s *script) findReads(q *every) error {
	probe := newScript(s.cells, s.whole)
	probe.names, probe.memories, probe.functions, probe.bound = s.names, s.memories, s.functions, maps.Clone(q.bound)
	v := q.expr.Args[0]
	probe.bound[v.Name] = symbol{name: unknownValue, t: v.Type}
	if len(q.expr.Args) == 4 && v.Type == number {
		from, to, err := probe.ends(q.expr)
		if err != nil {
			return err
		}
		q.ends = []linear{from, to.add(linear{plus: 1}, minus)}
	}
	var walk func(proof.Expr) error
	walk = func(e proof.Expr) error {
		if e.Op == proof.OpEvery {
			probe.bound[e.Args[0].Name] = symbol{name: unknownValue + e.Args[0].Name, t: e.Args[0].Type}
		}
		if e.Op == proof.OpItem {
			at, err := probe.linear(e.Args[1])
			if err != nil {
				return err
			}
			places, err := probe.places(e.Args[0], at)
			if err != nil {
				return err
			}
			for _, at := range places {
				if at.times[unknownValue] != 1 {
					continue
				}
				if rest := at.add(atom(unknownValue), minus); !strings.Contains(s.sum(rest), unknownValue) {
					q.reads = append(q.reads, read{e.Type, rest})
				}
			}
		}
		for _, a := range e.Args {
			if err := walk(a); err != nil {
				return err
			}
		}
		return nil
	}
	return walk(q.expr.Args[len(q.expr.Args)-1])
}
