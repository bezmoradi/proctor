package golang

import (
	"go/ast"
	"go/types"

	"proctor/internal/proof"
)

func (t *translator) libraryCall(fun ast.Expr) (name string, call func(*translator, *ast.CallExpr) ([]value, error)) {
	fn, _ := t.function(withoutTypes(fun))
	if fn == nil {
		return "", nil
	}
	name = fn.FullName()
	switch name {
	case "strings.HasPrefix":
		return name, (*translator).hasPrefix
	case "strings.CutPrefix":
		return name, (*translator).cutPrefix
	case "strings.TrimPrefix":
		return name, (*translator).trimPrefix
	case "strings.HasSuffix":
		return name, (*translator).hasSuffix
	case "strings.TrimSuffix":
		return name, (*translator).trimSuffix
	case "strings.Contains":
		return name, (*translator).containsText
	case "strings.Cut":
		return name, (*translator).cut
	case "slices.Contains":
		return name, (*translator).containsItem
	case "slices.Equal":
		return name, (*translator).equalLists
	}
	return "", nil
}

type sought struct {
	value
	count proof.Expr
}

func (t *translator) hasPrefix(e *ast.CallExpr) ([]value, error) {
	_, _, found, err := t.prefixed(e)
	return []value{found}, err
}

func (t *translator) cutPrefix(e *ast.CallExpr) ([]value, error) {
	from, prefix, found, err := t.prefixed(e)
	if err != nil {
		return nil, err
	}
	cut := chosen(found, prefix.count, zero(number))
	return []value{textFrom(from, cut, minus(from.length, cut)), found}, nil
}

func (t *translator) trimPrefix(e *ast.CallExpr) ([]value, error) {
	out, err := t.cutPrefix(e)
	if err != nil {
		return nil, err
	}
	return out[:1], nil
}

func (t *translator) hasSuffix(e *ast.CallExpr) ([]value, error) {
	_, _, found, err := t.suffixed(e)
	return []value{found}, err
}

func (t *translator) trimSuffix(e *ast.CallExpr) ([]value, error) {
	from, suffix, found, err := t.suffixed(e)
	if err != nil {
		return nil, err
	}
	return []value{textFrom(from, zero(number), chosen(found, minus(from.length, suffix.count), from.length))}, nil
}

func (t *translator) suffixed(e *ast.CallExpr) (from list, suffix sought, found value, err error) {
	from, suffix, bytes, err := t.searched(e)
	if err != nil {
		return list{}, sought{}, value{}, err
	}
	fits := proof.Apply(proof.OpLe, proof.Bool, suffix.count, from.length)
	return from, suffix, t.answer(e, proof.Both(fits, t.lies(bytes, from, minus(from.length, suffix.count), suffix))), nil
}

func (t *translator) prefixed(e *ast.CallExpr) (from list, prefix sought, found value, err error) {
	from, prefix, bytes, err := t.searched(e)
	if err != nil {
		return list{}, sought{}, value{}, err
	}
	fits := proof.Apply(proof.OpLe, proof.Bool, prefix.count, from.length)
	return from, prefix, t.answer(e, proof.Both(fits, t.lies(bytes, from, zero(number), prefix))), nil
}

func (t *translator) containsText(e *ast.CallExpr) ([]value, error) {
	_, _, _, found, err := t.search(e)
	return []value{found}, err
}

func (t *translator) cut(e *ast.CallExpr) ([]value, error) {
	from, separator, at, found, err := t.search(e)
	if err != nil {
		return nil, err
	}
	behind := plus(at, separator.count)
	after := textFrom(from, chosen(found, behind, zero(number)), chosen(found, minus(from.length, behind), zero(number)))
	return []value{textFrom(from, zero(number), chosen(found, at, from.length)), after, found}, nil
}

func (t *translator) search(e *ast.CallExpr) (from list, part sought, at proof.Expr, found value, err error) {
	from, part, bytes, err := t.searched(e)
	if err != nil {
		return list{}, sought{}, proof.Expr{}, value{}, err
	}
	fits := proof.Apply(proof.OpLe, proof.Bool, part.count, from.length)
	places := proof.Apply(proof.OpChoose, number, fits, plus(minus(from.length, part.count), numberOf(1)), zero(number))
	at, found = t.first(e, places, func(i proof.Expr) proof.Expr { return t.lies(bytes, from, i, part) })
	return from, part, at, found, nil
}

func (t *translator) containsItem(e *ast.CallExpr) ([]value, error) {
	if len(e.Args) == 2 {
		if list, named := t.writtenList(e.Args[0]); list != nil {
			return t.containsWritten(e, list, named)
		}
	}
	args, of, err := t.listArguments(e)
	if err != nil {
		return nil, err
	}
	x := listOf(args[0].parts)
	var wrong error
	_, found := t.first(e, x.length, func(i proof.Expr) proof.Expr {
		item, err := t.item(x, itemOf(of), i, e.Pos())
		if err != nil {
			wrong = err
			return proof.Truth(false)
		}
		same, err := t.equal(item, args[1], e.Pos())
		if err != nil {
			wrong = err
		}
		return same
	})
	return []value{found}, wrong
}

func (t *translator) writtenList(e ast.Expr) (list *ast.CompositeLit, named bool) {
	e = ast.Unparen(e)
	if name, ok := e.(*ast.Ident); ok {
		o, _ := t.src.info.Uses[name].(*types.Var)
		if o == nil || o.Pkg() != t.src.types || o.Parent() != t.src.types.Scope() {
			return nil, false
		}
		first, why := t.firstValue(o)
		if why != "" {
			return nil, false
		}
		e, named = ast.Unparen(first), true
	}
	list, _ = e.(*ast.CompositeLit)
	if list == nil || !isList(t.src.info.TypeOf(list)) || !t.src.layoutOf(t.src.info.TypeOf(list)).known {
		return nil, false
	}
	return list, named
}

func (t *translator) containsWritten(e *ast.CallExpr, list *ast.CompositeLit, named bool) ([]value, error) {
	var items []value
	var err error
	of := itemOf(t.src.info.TypeOf(list))
	give := func() { items, err = t.itemsOf(list, of) }
	if named {
		t.unwatched(give)
	} else {
		give()
	}
	if err != nil {
		return nil, err
	}
	given, err := t.give(e.Args[1], of)
	if err != nil {
		return nil, err
	}
	v := t.fresh("argument", of)
	t.assign(e.Pos(), v.vars, given.parts)
	found := proof.Truth(false)
	for _, item := range items {
		same, err := t.equal(item, v, e.Pos())
		if err != nil {
			return nil, err
		}
		found = proof.Either(found, same)
	}
	return []value{t.answer(e, found)}, nil
}

func (t *translator) equalLists(e *ast.CallExpr) ([]value, error) {
	args, of, err := t.listArguments(e)
	if err != nil {
		return nil, err
	}
	x, y := listOf(args[0].parts), listOf(args[1].parts)
	i := proof.Read(t.variable("position", number))
	first, err := t.item(x, itemOf(of), i, e.Pos())
	if err != nil {
		return nil, err
	}
	second, err := t.item(y, itemOf(of), i, e.Pos())
	if err != nil {
		return nil, err
	}
	same, err := t.equal(first, second, e.Pos())
	if err != nil {
		return nil, err
	}
	each := proof.Apply(proof.OpEvery, proof.Bool, i, zero(number), x.length, same)
	return []value{t.answer(e, proof.Both(proof.Apply(proof.OpEq, proof.Bool, x.length, y.length), each))}, nil
}

func (t *translator) listArguments(e *ast.CallExpr) ([]value, types.Type, error) {
	params := t.src.info.TypeOf(e.Fun).(*types.Signature).Params()
	of := params.At(0).Type()
	if !t.src.layoutOf(of).known {
		return nil, nil, t.unsupported(t.describe(e)+" (a list of type "+t.src.typeName(of)+")", e.Pos())
	}
	args, err := t.bound(e, []types.Type{of, params.At(1).Type()})
	return args, of, err
}

func (t *translator) bound(e *ast.CallExpr, wanted []types.Type) ([]value, error) {
	given, err := t.arguments(e, wanted)
	if err != nil {
		return nil, err
	}
	out := make([]value, len(given))
	for i, v := range given {
		out[i] = t.fresh("argument", wanted[i])
		t.assign(e.Pos(), out[i].vars, v.parts)
	}
	return out, nil
}

func (t *translator) searched(e *ast.CallExpr) (from list, part sought, bytes *memory, err error) {
	text := types.Typ[types.String]
	if last := e.Args[len(e.Args)-1]; len(e.Args) == 2 && t.src.info.Types[last].Value != nil {
		v, err := t.compared(last)
		if err != nil {
			return list{}, sought{}, nil, err
		}
		part = sought{value: v, count: numberOf(int64(len(*v.text)))}
		v, err = t.give(e.Args[0], text)
		if err != nil {
			return list{}, sought{}, nil, err
		}
		whole := t.fresh("argument", text)
		t.assign(e.Pos(), whole.vars, v.parts)
		from = listOf(whole.parts)
	} else {
		args, err := t.bound(e, []types.Type{text, text})
		if err != nil {
			return list{}, sought{}, nil, err
		}
		from, part = listOf(args[0].parts), sought{value: args[1], count: listOf(args[1].parts).length}
	}
	bytes, err = t.memory(nil, e.Pos())
	return from, part, bytes, err
}

func (t *translator) lies(bytes *memory, from list, at proof.Expr, part sought) proof.Expr {
	here := list{start: plus(from.start, at), length: part.count}
	if part.text != nil {
		return sameAsConstant(bytes, value{parts: []proof.Expr{here.start, here.length}}, *part.text)
	}
	return t.sameText(bytes, listOf(part.parts), here)
}

func (t *translator) first(e *ast.CallExpr, places proof.Expr, is func(at proof.Expr) proof.Expr) (at proof.Expr, found value) {
	i, first := t.variable("position", number), t.variable("first place", number)
	none := proof.Apply(proof.OpEvery, proof.Bool, proof.Read(i), zero(number), places, proof.Not(is(proof.Read(i))))
	t.emit(t.step(proof.StepFirst, e.Lparen, []proof.Variable{first}, []proof.Expr{none}))
	return proof.Read(first), t.answer(e, proof.Apply(proof.OpLt, proof.Bool, proof.Read(first), places))
}

func (t *translator) answer(e *ast.CallExpr, is proof.Expr) value {
	out := t.fresh("found", types.Typ[types.Bool])
	set := func(v bool) []proof.Step {
		return []proof.Step{t.step(proof.StepAssign, e.Lparen, out.vars, []proof.Expr{proof.Truth(v)})}
	}
	t.emit(proof.Step{Kind: proof.StepBranch, Place: t.src.place(e.Lparen), Condition: is, Then: set(true), Else: set(false)})
	return out
}

func chosen(when value, yes, no proof.Expr) proof.Expr {
	return proof.Apply(proof.OpChoose, yes.Type, when.parts[0], yes, no)
}

func minus(a, b proof.Expr) proof.Expr { return proof.Apply(proof.OpSub, number, a, b) }

func textFrom(from list, at, length proof.Expr) value {
	return value{of: types.Typ[types.String], parts: []proof.Expr{plus(from.start, at), length}}
}
