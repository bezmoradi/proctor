package golang

import (
	"go/ast"
	"go/types"

	"proctor/internal/proof"
)

func (t *translator) libraryCall(fun ast.Expr) func(*translator, *ast.CallExpr) ([]value, error) {
	fn, _ := t.function(withoutTypes(fun))
	if fn == nil {
		return nil
	}
	switch fn.FullName() {
	case "strings.HasPrefix":
		return (*translator).hasPrefix
	case "strings.CutPrefix":
		return (*translator).cutPrefix
	case "strings.Contains":
		return (*translator).containsText
	case "strings.Cut":
		return (*translator).cut
	case "slices.Contains":
		return (*translator).containsItem
	}
	return nil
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
	params := t.src.info.TypeOf(e.Fun).(*types.Signature).Params()
	of := params.At(0).Type()
	if !t.src.layoutOf(of).known {
		return nil, t.unsupported(t.describe(e)+" (a list of type "+t.src.typeName(of)+")", e.Pos())
	}
	args, err := t.bound(e, []types.Type{of, params.At(1).Type()})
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
