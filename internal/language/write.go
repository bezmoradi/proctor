package language

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"slices"

	"proctor/internal/proof"
)

func written(f proof.Function, assumes string) function {
	return function{
		Assumes: assumes, Params: each(f.Params, writeVariable), Results: each(f.Results, writeVariable),
		Unread:   each(f.Unread, func(u proof.Unread) unread { return unread(u) }),
		Memories: each(f.Memories, writeVariable), Free: f.Free.Name,
		Given: each(f.Given, writeList), Returned: each(f.Returned, writeList), Steps: writeSteps(f.Steps),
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
		Capacity: l.Capacity, Set: l.Set, Most: l.Most, Items: each(l.Items, writeItem), Unread: l.Unread,
	}
}

func writeItem(i proof.Item) item {
	return item{
		Name: i.Name, Aliases: i.Aliases, Memory: i.Memory, Length: i.Length, Text: i.Text,
		Capacity: i.Capacity, Set: i.Set, Most: i.Most, Items: each(i.Items, writeItem), Unread: i.Unread,
	}
}

func writeSteps(list []proof.Step) []step {
	var out []step
	for _, s := range list {
		if !s.Kind.Watches() {
			out = append(out, writeStep(s))
		}
	}
	return out
}

func writeStep(s proof.Step) step {
	targets := s.Targets
	if s.Kind == proof.StepRoom {
		targets = targets[:2]
	}
	out := step{
		Kind: string(s.Kind), File: s.Place.File, Line: s.Place.Line, Targets: each(targets, writeVariable),
		Values: each(s.Values, writeExpr), Condition: writeOptional(s.Condition),
		Then: writeSteps(s.Then), Else: writeSteps(s.Else), Body: writeSteps(s.Body),
	}
	if s.What != "" {
		out.What = &s.What
	}
	if l := s.Loop; l != nil {
		out.Loop = &loop{
			Line: l.Line, Called: l.Called, Test: writeSteps(l.Test), After: writeSteps(l.After),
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

type Source interface {
	Function(ctx context.Context, name string) (proof.Function, error)
	Run(ctx context.Context, name string, cases []proof.Case) ([]proof.Outcome, error)
}

var Operations = []string{translateOp, runOp}

func Answer(ctx context.Context, op string, args []byte, assumes string, at func(root string) (Source, error)) (any, error) {
	var a runArgs
	if err := decode(args, mostSeen, &a); err != nil {
		return nil, err
	}
	source, err := at(a.Root)
	if err != nil {
		return nil, err
	}
	f, err := source.Function(ctx, a.Function)
	if missing, ok := errors.AsType[*proof.Refusal](err); ok && missing.Rule == proof.RuleFunction {
		return translation{Missing: &missing.Message}, nil
	}
	if err != nil {
		return nil, err
	}
	if op == translateOp {
		out := written(f, assumes)
		return translation{Function: &out}, nil
	}
	cases, err := readCases(f, a.Cases)
	if err != nil {
		return nil, err
	}
	outcomes, err := source.Run(ctx, a.Function, cases)
	if err != nil {
		return nil, err
	}
	return ranFact(outcomes), nil
}

func existing(params []proof.Variable, values []*big.Int) []*big.Int {
	missing := func(pointer string) bool {
		for pointer != "" {
			at := slices.IndexFunc(params, func(v proof.Variable) bool { return v.Name == pointer })
			if values[at].Sign() == 0 {
				return true
			}
			pointer = params[at].Within
		}
		return false
	}
	out := slices.Clone(values)
	for i, p := range params {
		if missing(p.Within) {
			out[i] = new(big.Int)
		}
	}
	return out
}

func readCases(f proof.Function, list []given) (out []proof.Case, err error) {
	defer guard(&err)
	for i, g := range list {
		at := index("cases", i)
		exactly(at+".values", len(g.Values), len(f.Params))
		exactly(at+".memories", len(g.Memories), len(f.Memories))
		var c proof.Case
		for k, p := range f.Params {
			c.Values = append(c.Values, readNumber(index(at+".values", k), g.Values[k], p.Type))
		}
		c.Values = existing(f.Params, c.Values)
		for k, m := range f.Memories {
			c.Memories = append(c.Memories, readMemory(index(at+".memories", k), g.Memories[k], itemOf(m.Type), big.NewInt(int64(len(g.Memories[k])))))
		}
		out = append(out, c)
	}
	return out, nil
}

func ranFact(outcomes []proof.Outcome) ran {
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
