package language

import (
	"fmt"
	"math/big"

	"proctor/internal/proof"
)

func written(f proof.Function, assumes string) function {
	return function{
		Assumes: assumes, Params: each(f.Params, writeVariable), Results: each(f.Results, writeVariable),
		Unread:   each(f.Unread, func(u proof.Unread) unread { return unread(u) }),
		Memories: each(f.Memories, writeVariable), Free: f.Free.Name,
		Given: each(f.Given, writeList), Returned: each(f.Returned, writeList), Steps: each(f.Steps, writeStep),
	}
}

func each[A, B any](list []A, one func(A) B) []B {
	out := make([]B, len(list))
	for i, a := range list {
		out[i] = one(a)
	}
	return out
}

func writeType(t proof.Type) string {
	name := "bool"
	switch {
	case t.Bits != 0 && t.Signed:
		name = fmt.Sprintf("int%d", t.Bits)
	case t.Bits != 0:
		name = fmt.Sprintf("uint%d", t.Bits)
	}
	if t.Memory {
		name += "[]"
	}
	return name
}

func writeVariable(v proof.Variable) variable {
	return variable{Name: v.Name, Type: writeType(v.Type), Aliases: v.Aliases, Unnamed: v.Unnamed, Nilable: v.Nilable, Within: v.Within}
}

func writeList(l proof.List) list {
	return list{
		Name: l.Name, Aliases: l.Aliases, Unnamed: l.Unnamed, Within: l.Within, Start: l.Start, Length: l.Length,
		Capacity: l.Capacity, Set: l.Set, Most: l.Most, Items: each(l.Items, func(i proof.Item) item { return item(i) }),
	}
}

func writeStep(s proof.Step) step {
	out := step{
		Kind: string(s.Kind), File: s.Place.File, Line: s.Place.Line, Targets: each(s.Targets, writeVariable),
		Values: each(s.Values, writeExpr), Condition: writeOptional(s.Condition),
		Then: each(s.Then, writeStep), Else: each(s.Else, writeStep), Body: each(s.Body, writeStep),
	}
	if s.What != "" {
		out.What = &s.What
	}
	if l := s.Loop; l != nil {
		out.Loop = &loop{
			Line: l.Line, Called: l.Called, Test: each(l.Test, writeStep), After: each(l.After, writeStep),
			Left: writeOptional(l.Left), Variables: each(l.Variables, writeVariable), Lists: each(l.Lists, writeList),
		}
	}
	return out
}

func writeOptional(e proof.Expr) *expr {
	if e.Op == "" {
		return nil
	}
	out := writeExpr(e)
	return &out
}

func writeExpr(e proof.Expr) expr {
	out := expr{Op: string(e.Op), Args: each(e.Args, writeExpr)}
	if e.Op == proof.OpConst || e.Op == proof.OpConvert {
		name := writeType(e.Type)
		out.Type = &name
	}
	switch e.Op {
	case proof.OpConst:
		number := e.Number.String()
		out.Number = &number
	case proof.OpVar:
		out.Name = &e.Name
	case proof.OpEvery:
		name := writeType(e.Args[0].Type)
		out.Args[0].Type = &name
	}
	return out
}

func writeNumbers(list []*big.Int) []string {
	return each(list, (*big.Int).String)
}

func writeCase(c proof.Case) given {
	return given{Values: writeNumbers(c.Values), Memories: each(c.Memories, func(m proof.Memory) []string { return writeNumbers(m) })}
}

func writeSeen(s proof.Seen) seen {
	cells := func(m proof.Memory) []string { return writeNumbers(m) }
	return seen{Values: writeNumbers(s.Values), Items: each(s.Items, cells), Memories: each(s.Memories, cells)}
}

func TranslateFact(f proof.Function, assumes string) any {
	out := written(f, assumes)
	return translation{Function: &out}
}

func RunFact(outcomes []proof.Outcome) any {
	return ran{Outcomes: each(outcomes, func(o proof.Outcome) outcome {
		out := outcome{Turns: each(o.Turns, func(t proof.Turn) turn { return turn{Loop: &t.Loop, seen: writeSeen(t.Seen)} })}
		if o.Panic != "" {
			out.Panic = &o.Panic
			return out
		}
		out.seen = writeSeen(o.Seen)
		return out
	})}
}
