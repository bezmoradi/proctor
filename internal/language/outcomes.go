package language

import (
	"maps"
	"math/big"

	"proctor/internal/proof"
)

func loopsOf(steps []proof.Step, found map[int]*proof.Loop) map[int]*proof.Loop {
	for _, s := range steps {
		for _, inner := range [][]proof.Step{s.Then, s.Else, s.Body} {
			loopsOf(inner, found)
		}
		if s.Loop != nil {
			found[s.Loop.Number] = s.Loop
			loopsOf(s.Loop.Test, found)
			loopsOf(s.Loop.After, found)
		}
	}
	return found
}

func readOutcomes(f proof.Function, cases []proof.Case, list []outcome) (out []proof.Outcome, err error) {
	defer guard(&err)
	if len(list) != len(cases) {
		fail("outcomes", "%d outcomes answer %d cases", len(list), len(cases))
	}
	loops := loopsOf(f.Steps, map[int]*proof.Loop{})
	for i, o := range list {
		out = append(out, readOutcome(index("outcomes", i), f, loops, cases[i], o))
	}
	return out, nil
}

func readOutcome(at string, f proof.Function, loops map[int]*proof.Loop, c proof.Case, o outcome) proof.Outcome {
	var out proof.Outcome
	for i, t := range o.Turns {
		at := index(at+".turns", i)
		if t.Loop == nil {
			fail(at+".loop", "it is missing")
		}
		l := loops[*t.Loop]
		if l == nil || l.Called != "" {
			fail(at+".loop", "the function has no loop %d of its own", *t.Loop)
		}
		out.Turns = append(out.Turns, proof.Turn{Loop: *t.Loop, Seen: readSeen(at, f, c, l.Variables, l.Lists, nil, t.seen)})
	}
	if o.Panic != nil {
		if *o.Panic == "" {
			fail(at+".panic", "it is empty; give the text of the step that panics")
		}
		if o.Values != nil || o.Items != nil || o.Memories != nil {
			fail(at, "a function that panics has no values, items or memories")
		}
		out.Panic = *o.Panic
		return out
	}
	given := map[string]*big.Int{}
	for i, p := range f.Params {
		given[p.Name] = c.Values[i]
	}
	out.Seen = readSeen(at, f, c, f.Results, f.Returned, given, o.seen)
	return out
}

func readSeen(at string, f proof.Function, c proof.Case, variables []proof.Variable, lists []proof.List, known map[string]*big.Int, s seen) proof.Seen {
	var out proof.Seen
	values := map[string]*big.Int{}
	maps.Copy(values, known)
	exactly(at+".values", len(s.Values), len(variables))
	for i, v := range variables {
		n := readNumber(index(at+".values", i), s.Values[i], v.Type)
		values[v.Name] = n
		out.Values = append(out.Values, n)
	}
	memories := map[string]proof.Type{}
	for _, m := range f.Memories {
		memories[m.Name] = m.Type
	}
	next := func() (string, []string) {
		where := index(at+".items", len(out.Items))
		if len(out.Items) >= len(s.Items) {
			fail(at+".items", "it has %d entries, and there is one for each item of each list, two for a text, and two more than its own items have for a list", len(s.Items))
		}
		return where, s.Items[len(out.Items)]
	}
	sum := func(where string, lengths proof.Memory) *big.Int {
		total := new(big.Int)
		for _, n := range lengths {
			if n.Sign() < 0 {
				fail(where, "an item has the length %s", n)
			}
			total.Add(total, n)
		}
		return total
	}
	var readItems func([]proof.Item, *big.Int)
	readItems = func(items []proof.Item, count *big.Int) {
		for _, i := range items {
			where, texts := next()
			if i.Length == "" {
				out.Items = append(out.Items, readMemory(where, texts, itemOf(memories[i.Memory]), count))
				continue
			}
			lengths := readMemory(where, texts, address, count)
			out.Items = append(out.Items, lengths)
			total := sum(where, lengths)
			where, texts = next()
			if i.Text != "" {
				out.Items = append(out.Items, readMemory(where, texts, proof.Type{Bits: 8}, total))
				continue
			}
			out.Items = append(out.Items, readMemory(where, texts, proof.Bool, count))
			readItems(i.Items, total)
		}
	}
	for _, l := range lists {
		length, ok := values[l.Length]
		if !ok || !length.IsInt64() {
			fail(at, "the length %q of the list %q isn't among its values", l.Length, l.Name)
		}
		readItems(l.Items, length)
	}
	exactly(at+".items", len(s.Items), len(out.Items))
	exactly(at+".memories", len(s.Memories), len(f.Memories))
	for i, m := range f.Memories {
		out.Memories = append(out.Memories, readMemory(index(at+".memories", i), s.Memories[i], itemOf(m.Type), big.NewInt(int64(len(c.Memories[i])))))
	}
	return out
}

func readMemory(at string, texts []string, t proof.Type, length *big.Int) proof.Memory {
	if length.Cmp(big.NewInt(int64(len(texts)))) != 0 {
		fail(at, "it holds %d numbers, and %s belong here", len(texts), length)
	}
	out := make(proof.Memory, len(texts))
	for i, text := range texts {
		out[i] = readNumber(index(at, i), text, t)
	}
	return out
}

func exactly(at string, got, want int) {
	if got != want {
		fail(at, "it holds %d, and %d belong here", got, want)
	}
}
