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
				if err := proof.Stopped(s.ctx); err != nil {
					return err
				}
				text := s.sum(value)
				if q.tried[text] {
					continue
				}
				if made == mostInstances {
					return nil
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
			if met.item != own.item {
				continue
			}
			if s.near && !met.at.holds(own.at) {
				s.dropped = true
				continue
			}
			out = append(out, s.converted(met.at.add(own.at, minus), number, t))
		}
	}
	if len(q.reads) == 0 {
		out = append(out, q.ends...)
		witnesses = append(s.scalars, witnesses...)
	}
	for _, w := range witnesses {
		if w.t.IsBool() == t.IsBool() {
			out = append(out, s.converted(w.linear(), w.t, t))
		}
	}
	return out
}

func (s *script) converted(value linear, from, to proof.Type) linear {
	switch {
	case from == to:
		return value
	case s.whole:
		return atom(fitted(s.sum(value), to, lowest(from), highest(from)))
	}
	return atom(resize(s.sum(value), from, to.Bits))
}

func (s *script) probe(bound map[string]symbol, v proof.Expr) *script {
	out := newScript(s.ctx, s.cells, s.whole)
	out.names, out.memories, out.functions, out.bound = s.names, s.memories, s.functions, maps.Clone(bound)
	out.bound[v.Name] = symbol{name: unknownValue, t: v.Type}
	return out
}

func (s *script) findReads(q *every) error {
	v := q.expr.Args[0]
	probe := s.probe(q.bound, v)
	if len(q.expr.Args) == 4 && v.Type == number {
		from, to, err := probe.ends(q.expr)
		if err != nil {
			return err
		}
		q.ends = []linear{from, to.add(linear{plus: 1}, minus)}
	}
	bound := unknownValue
	if v.Type != number && !v.Type.IsBool() {
		bound = s.sum(probe.converted(atom(unknownValue), v.Type, number))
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
				if at.times[bound] != 1 {
					continue
				}
				if rest := at.add(atom(bound), minus); !strings.Contains(s.sum(rest), unknownValue) {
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
