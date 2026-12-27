package smt

import (
	"errors"
	"fmt"
	"math/big"

	"proctor/internal/proof"
)

const mostReads = 64

var errMemory = errors.New("the translated function uses a list's memory as a single value")

type read struct {
	item proof.Type
	at   linear
}

func item(memory proof.Type) proof.Type {
	return proof.Type{Bits: memory.Bits, Signed: memory.Signed}
}

func (s *script) memory(name string, item proof.Type) {
	if !s.whole || item.IsBool() {
		fmt.Fprintf(&s.text, "(declare-fun %s (%s) %s)\n", name, s.sort(number), s.sort(item))
		return
	}
	given := "given" + name
	fmt.Fprintf(&s.text, "(declare-fun %s (Int) Int)\n(define-fun %s ((a Int)) Int %s)\n", given, name, kept("("+given+" a)", item))
}

func (s *script) defineMemory(d proof.Definition) error {
	body, err := s.item(d.Value, "a")
	if err != nil {
		return err
	}
	name, err := s.add(d.Variable)
	if err != nil {
		return err
	}
	s.memories[d.Variable.Name] = d.Value
	fmt.Fprintf(&s.text, "(define-fun %s ((a %s)) %s %s)\n", name, s.sort(number), s.sort(item(d.Variable.Type)), body)
	return nil
}

func (s *script) read(e proof.Expr) (string, error) {
	if len(e.Args) != 2 || !e.Args[0].Type.Memory || e.Args[1].Type != number || e.Type != item(e.Args[0].Type) {
		return "", wrongTypes(e)
	}
	at, err := s.expr(e.Args[1])
	if err != nil {
		return "", err
	}
	if err := s.note(e.Args[0], e.Args[1]); err != nil {
		return "", err
	}
	return s.item(e.Args[0], at)
}

func (s *script) item(memory proof.Expr, at string) (string, error) {
	if !memory.Type.Memory {
		return "", wrongTypes(memory)
	}
	if err := proof.Stopped(s.ctx); err != nil {
		return "", err
	}
	if memory.Op == proof.OpVar {
		name, err := s.variable(memory)
		return fmt.Sprintf("(%s %s)", name, at), err
	}
	if err := checkMemory(memory); err != nil {
		return "", err
	}
	if at != "a" {
		body, err := s.item(memory, "a")
		return fmt.Sprintf("(let ((a %s)) %s)", at, body), err
	}
	if rest, c, long := longConstants(memory); long {
		old, err := s.item(rest, at)
		if err != nil {
			return "", err
		}
		return s.constantItem(c, old)
	}
	args := make([]string, len(memory.Args))
	for i, a := range memory.Args {
		if a.Type.Memory {
			continue
		}
		var err error
		if args[i], err = s.expr(a); err != nil {
			return "", err
		}
	}
	first := memory.Args[0]
	if memory.Op == proof.OpChoose {
		first = memory.Args[2]
	}
	old, err := s.item(first, at)
	if err != nil {
		return "", err
	}
	inside, changed := "", ""
	switch memory.Op {
	case proof.OpPut:
		err = s.note(first, memory.Args[1])
		inside, changed = fmt.Sprintf("(= a %s)", args[1]), args[2]
	case proof.OpFill:
		inside, changed = s.within(args[1], args[2]), args[3]
	case proof.OpCopy:
		inside = s.within(args[1], args[4])
		changed, err = s.item(memory.Args[2], s.source(args[1], args[3]))
	case proof.OpChoose:
		inside = args[0]
		changed, err = s.item(memory.Args[1], at)
	}
	return fmt.Sprintf("(ite %s %s %s)", inside, changed, old), err
}

func (s *script) source(to, from string) string {
	if s.whole {
		return fitted(fmt.Sprintf("(+ (- a %s) %s)", to, from), number, lowest(number), new(big.Int).Lsh(one, addressBits))
	}
	return fmt.Sprintf("(bvadd (bvsub a %s) %s)", to, from)
}

func (s *script) within(from, count string) string {
	if s.whole {
		return fmt.Sprintf("(and (< 0 %s) (<= %s a) (< (- a %s) %s))", count, from, from, count)
	}
	return fmt.Sprintf("(and (bvslt %s %s) (bvsle %s a) (bvult (bvsub a %s) %s))", address(0), count, from, from, count)
}

func checkMemory(e proof.Expr) error {
	var want []proof.Type
	switch e.Op {
	case proof.OpPut:
		want = []proof.Type{e.Type, number, item(e.Type)}
	case proof.OpFill:
		want = []proof.Type{e.Type, number, number, item(e.Type)}
	case proof.OpCopy:
		want = []proof.Type{e.Type, number, e.Type, number, number}
	case proof.OpChoose:
		want = []proof.Type{proof.Bool, e.Type, e.Type}
	default:
		return errMemory
	}
	if len(e.Args) != len(want) {
		return wrongTypes(e)
	}
	for i, a := range e.Args {
		if a.Type != want[i] {
			return wrongTypes(e)
		}
	}
	return nil
}

func (s *script) note(memory, address proof.Expr) error {
	if s.table {
		return nil
	}
	at, err := s.linear(address)
	if err != nil {
		return err
	}
	places, err := s.places(memory, at)
	if err != nil {
		return err
	}
	for _, at := range places {
		key := fmt.Sprint(item(memory.Type), s.sum(at))
		if !s.noted[key] {
			s.noted[key] = true
			s.reads = append(s.reads, read{item(memory.Type), at})
		}
	}
	return nil
}

func (s *script) places(memory proof.Expr, at linear) ([]linear, error) {
	type visit struct{ memory, at string }
	first := s.sum(at)
	out, met, followed := []linear{at}, map[string]bool{first: true}, map[visit]bool{}
	var follow func(proof.Expr, linear, string) error
	follow = func(m proof.Expr, at linear, text string) error {
		if err := proof.Stopped(s.ctx); err != nil {
			return err
		}
		for m.Op == proof.OpVar {
			value, defined := s.memories[m.Name]
			if !defined || followed[visit{m.Name, text}] {
				return nil
			}
			followed[visit{m.Name, text}] = true
			m = value
		}
		if m.Op != proof.OpCopy {
			for _, a := range m.Args {
				if a.Type.Memory {
					if err := follow(a, at, text); err != nil {
						return err
					}
				}
			}
			return nil
		}
		to, err := s.linear(m.Args[1])
		if err != nil {
			return err
		}
		from, err := s.linear(m.Args[3])
		if err != nil {
			return err
		}
		source := at.add(to, minus).add(from, 1)
		if read := s.sum(source); !met[read] && len(out) < mostReads {
			met[read] = true
			out = append(out, source)
			if err := follow(m.Args[2], source, read); err != nil {
				return err
			}
		}
		return follow(m.Args[0], at, text)
	}
	return out, follow(memory, at, first)
}
