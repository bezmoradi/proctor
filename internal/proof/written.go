package proof

import "context"

const writtenTurns = searchLength

func (q *inquiry) addWritten(ctx context.Context, v *view, learn func(Case) error) error {
	if fewInputs(q.function.Params) {
		return nil
	}
	rooms := v.rooms()
	if len(q.function.heldItems()) > 0 {
		rooms = rooms[:1]
	}
	var shown []*view
	for _, cells := range rooms {
		s, err := q.view(v.shape, v.how, cells)
		if err != nil {
			return err
		}
		shown = append(shown, s)
	}
	undecided := 0
	for _, l := range q.function.Given {
		if l.isText() {
			continue
		}
		for _, i := range l.Items {
			if undecided == mostUndecided {
				return nil
			}
			a, err := changedIn(ctx, shown, l, i)
			switch {
			case err != nil:
				return err
			case a.Undecided != "":
				undecided++
			case a.Found:
				if err := learn(a.Case); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (q *inquiry) addWrittenTurns(ctx context.Context) error {
	v, err := q.view(nil, following{each: writtenTurns, fixed: q.lengths(nil)}, 0)
	if err != nil {
		return err
	}
	return q.addWritten(ctx, v, q.learnShort)
}

func changedIn(ctx context.Context, shown []*view, l List, i Item) (Answer, error) {
	var a Answer
	for _, v := range shown {
		g, possible, err := v.changed(l, i)
		if err != nil || !possible {
			return Answer{}, err
		}
		if a = v.find(ctx, v.allowed(g), true); a.Found || a.Undecided != "" {
			break
		}
	}
	return a, nil
}

func (v *view) changed(l List, i Item) (g goal, possible bool, err error) {
	if !v.writesTo(i) {
		return goal{}, false, nil
	}
	at := Variable{Name: "one changed item", Type: address}
	values := v.how.given(v.q.function)
	for name, e := range v.ends {
		values[atTheEnd+name] = e
	}
	values[at.Name] = Read(at)
	inside := Both(Apply(OpLe, Bool, numberOf(0), Read(at)), Apply(OpLt, Bool, Read(at), number64(l.Length)))
	differs := v.q.function.differs(i, i.renamed(func(name string) string { return atTheEnd + name }), Apply(OpAdd, address, number64(l.Start), Read(at)))
	conditions, err := v.all([]Expr{inside, differs}, values)
	return goal{append(conditions, v.returned, Not(v.opened())), []Variable{at}}, true, err
}

func (v *view) writesTo(i Item) bool {
	for _, name := range i.parts() {
		if e, ends := v.ends[name]; ends && !sameValue(e, v.how.given(v.q.function)[name]) {
			return true
		}
	}
	return false
}

func (f Function) differs(before, after Item, at Expr) Expr {
	item := func(memory string, at Expr) Expr {
		of := f.memoryType(memory)
		return Apply(OpItem, of.item(), Read(Variable{Name: memory, Type: of}), at)
	}
	unlike := func(a, b Expr) Expr { return Not(Apply(OpEq, Bool, a, b)) }
	if !before.isText() {
		out := Truth(false)
		for k, memory := range before.parts() {
			out = Either(out, unlike(item(memory, at), item(after.parts()[k], at)))
		}
		return out
	}
	was, is := item(before.Length, at), item(after.Length, at)
	first := unlike(item(before.Text, item(before.Memory, at)), item(after.Text, item(after.Memory, at)))
	return Either(unlike(was, is), Both(Apply(OpLt, Bool, numberOf(0), was), first))
}

func (f Function) memoryType(name string) Type {
	for _, m := range f.Memories {
		if m.Name == memoryName(name) {
			return m.Type
		}
	}
	return Type{}
}
