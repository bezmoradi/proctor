package smt

import (
	"errors"
	"fmt"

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

func (s *script) memory(name, item string) {
	fmt.Fprintf(&s.text, "(declare-fun %s (%s) %s)\n", name, sort(number), item)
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
	fmt.Fprintf(&s.text, "(define-fun %s ((a %s)) %s %s)\n", name, sort(number), sort(item(d.Variable.Type)), body)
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
	if !s.table {
		sum, err := s.linear(e.Args[1])
		if err != nil {
			return "", err
		}
		if err := s.note(e.Args[0], sum); err != nil {
			return "", err
		}
	}
	return s.item(e.Args[0], at)
}

func (s *script) item(memory proof.Expr, at string) (string, error) {
	if !memory.Type.Memory {
		return "", wrongTypes(memory)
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
		inside, changed = fmt.Sprintf("(= a %s)", args[1]), args[2]
	case proof.OpFill:
		inside, changed = within(args[1], args[2]), args[3]
	case proof.OpCopy:
		inside = within(args[1], args[4])
		changed, err = s.item(memory.Args[2], fmt.Sprintf("(bvadd (bvsub a %s) %s)", args[1], args[3]))
	case proof.OpChoose:
		inside = args[0]
		changed, err = s.item(memory.Args[1], at)
	}
	return fmt.Sprintf("(ite %s %s %s)", inside, changed, old), err
}

func within(from, count string) string {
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

func (s *script) note(memory proof.Expr, at linear) error {
	places, err := s.places(memory, at)
	if err != nil {
		return err
	}
	for _, at := range places {
		key := fmt.Sprint(item(memory.Type), at.text())
		if !s.noted[key] {
			s.noted[key] = true
			s.reads = append(s.reads, read{item(memory.Type), at})
		}
	}
	return nil
}

func (s *script) places(memory proof.Expr, at linear) ([]linear, error) {
	out, met := []linear{at}, map[string]bool{at.text(): true}
	var follow func(proof.Expr, linear) error
	follow = func(m proof.Expr, at linear) error {
		for m.Op == proof.OpVar {
			value, defined := s.memories[m.Name]
			if !defined {
				return nil
			}
			m = value
		}
		if m.Op != proof.OpCopy {
			for _, a := range m.Args {
				if a.Type.Memory {
					if err := follow(a, at); err != nil {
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
		if text := source.text(); !met[text] && len(out) < mostReads {
			met[text] = true
			out = append(out, source)
			if err := follow(m.Args[2], source); err != nil {
				return err
			}
		}
		return follow(m.Args[0], at)
	}
	return out, follow(memory, at)
}
