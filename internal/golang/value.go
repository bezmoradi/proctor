package golang

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"math/big"

	"proctor/internal/proof"
)

type value struct {
	of     types.Type
	parts  []proof.Expr
	vars   []proof.Variable
	stored bool
	given  string
	array  types.Type
	null   bool
	text   *string
	to     *pointer
}

type pointer struct {
	name string
	set  proof.Expr
	at   value
}

func reads(vars []proof.Variable) []proof.Expr {
	out := make([]proof.Expr, len(vars))
	for i, v := range vars {
		out[i] = proof.Read(v)
	}
	return out
}

func stored(of types.Type, vars []proof.Variable) value {
	return value{of: of, parts: reads(vars), vars: vars, stored: true}
}

func known(of types.Type, e proof.Expr) value { return value{of: of, parts: []proof.Expr{e}} }

func (t *translator) expr(e ast.Expr) (value, error) {
	v, err := t.evaluate(e)
	if err == nil {
		t.watch(e, v)
	}
	return v, err
}

func (t *translator) evaluate(e ast.Expr) (value, error) {
	v, err := t.look(e)
	if err != nil || v.null || v.to != nil {
		return v, err
	}
	if !t.src.layoutOf(v.of).known {
		return value{}, t.unsupported("a value of type "+t.src.typeName(v.of), e.Pos())
	}
	for _, part := range v.vars {
		t.order.reads[part.Name] = true
	}
	return v, nil
}

func (t *translator) scalar(e ast.Expr) (proof.Expr, error) {
	v, err := t.expr(e)
	if err != nil {
		return proof.Expr{}, err
	}
	return t.single(e, v)
}

func (t *translator) single(e ast.Expr, v value) (proof.Expr, error) {
	if v.null || v.to != nil || len(v.parts) != 1 || isError(v.of) {
		return proof.Expr{}, t.unsupported(t.describe(e), e.Pos())
	}
	if _, plain := typeOf(v.of); !plain {
		return proof.Expr{}, t.unsupported(t.describe(e), e.Pos())
	}
	return v.parts[0], nil
}

func (t *translator) look(e ast.Expr) (value, error) {
	tv := t.src.info.Types[e]
	switch {
	case tv.Value != nil && isText(tv.Type):
		return t.constantText(tv.Type, constant.StringVal(tv.Value), e.Pos())
	case tv.Value != nil:
		c, err := t.constant(e, tv)
		return known(tv.Type, c), err
	case tv.IsNil():
		return value{null: true}, nil
	}
	switch e := e.(type) {
	case *ast.ParenExpr:
		return t.look(e.X)
	case *ast.Ident:
		return t.named(e, e)
	case *ast.SelectorExpr:
		return t.selected(e)
	case *ast.StarExpr:
		v, err := t.look(e.X)
		if err != nil {
			return value{}, err
		}
		return t.pointed(v, e)
	case *ast.UnaryExpr:
		if e.Op == token.AND {
			return t.address(e, tv.Type)
		}
		x, err := t.unary(e)
		return known(tv.Type, x), err
	case *ast.BinaryExpr:
		if e.Op == token.ADD && isText(tv.Type) {
			return t.joined(e, tv.Type)
		}
		x, err := t.operation(e)
		return known(tv.Type, x), err
	case *ast.IndexExpr:
		return t.indexed(e)
	case *ast.SliceExpr:
		return t.sliced(e)
	case *ast.CompositeLit:
		return t.literal(e, tv.Type)
	case *ast.CallExpr:
		if t.src.info.Types[e.Fun].IsType() {
			return t.conversion(e, tv.Type)
		}
		switch t.builtin(e) {
		case "len":
			return t.measured(e, tv.Type, func(x list) proof.Expr { return x.length })
		case "cap":
			return t.measured(e, tv.Type, func(x list) proof.Expr { return x.capacity })
		case "append":
			return t.appended(e, tv.Type, nil)
		case "make":
			return t.made(e, tv.Type)
		case "copy":
			count, err := t.copied(e)
			return known(tv.Type, count), err
		case "max":
			return t.outermost(e, tv.Type, func(x, best proof.Expr) proof.Expr { return proof.Apply(proof.OpLt, proof.Bool, best, x) })
		case "min":
			return t.outermost(e, tv.Type, func(x, best proof.Expr) proof.Expr { return proof.Apply(proof.OpLt, proof.Bool, x, best) })
		}
		values, err := t.call(e)
		if err != nil {
			return value{}, err
		}
		if len(values) != 1 {
			return value{}, t.unsupported(t.describe(e), e.Pos())
		}
		return values[0], nil
	}
	return value{}, t.unsupported(t.describe(e), e.Pos())
}

func (t *translator) named(name *ast.Ident, whole ast.Expr) (value, error) {
	o := t.src.info.Uses[name]
	if v, ok := t.vars[o]; ok {
		return v, nil
	}
	global, ok := o.(*types.Var)
	if !ok || global.Pkg() == nil || global.Parent() != global.Pkg().Scope() {
		return value{}, t.unsupported("the name "+types.ExprString(whole), name.Pos())
	}
	first, why := t.firstValue(global)
	if why != "" {
		return value{}, t.unsupported("the package-level variable "+types.ExprString(whole)+" ("+why+")", whole.Pos())
	}
	if isError(global.Type()) {
		t.library[t.src.madeBy(first).FullName()] = true
		return known(errorType, proof.Truth(true)), nil
	}
	var v value
	var err error
	t.unwatched(func() { v, err = t.give(first, global.Type()) })
	return v, err
}

func (t *translator) selected(e *ast.SelectorExpr) (value, error) {
	selection := t.src.info.Selections[e]
	switch {
	case selection == nil:
		return t.named(e.Sel, e)
	case selection.Kind() != types.FieldVal:
		return value{}, t.unsupported(t.describe(e), e.Pos())
	}
	v, err := t.look(e.X)
	if err != nil {
		return value{}, err
	}
	return t.follow(v, selection.Index(), e)
}

func (t *translator) follow(v value, path []int, e ast.Expr) (value, error) {
	for _, i := range path {
		if _, pointer := v.of.Underlying().(*types.Pointer); pointer {
			var err error
			if v, err = t.pointed(v, e); err != nil {
				return value{}, err
			}
		}
		fields, ok := v.of.Underlying().(*types.Struct)
		l := t.src.layoutOf(v.of)
		if !ok || !l.known {
			return value{}, t.unsupported("a value of type "+t.src.typeName(v.of), e.Pos())
		}
		at := l.fields[i]
		out := value{of: fields.Field(i).Type(), parts: v.parts[at.from:at.to], stored: v.stored, array: v.array}
		if v.given != "" {
			out.given = v.given + "." + fields.Field(i).Name()
		}
		if v.stored {
			out.vars = v.vars[at.from:at.to]
		}
		v = out
	}
	return v, nil
}

func (t *translator) pointed(v value, e ast.Expr) (value, error) {
	if v.to == nil {
		return value{}, t.unsupported("a read of "+oneLine(e)+" through a pointer of type "+t.src.typeName(v.of), e.Pos())
	}
	if v.to.set.Op != proof.OpConst && !t.checked[v.to.name] {
		t.panicIf(e.Pos(), proof.Not(v.to.set), nilPointer)
		t.checked[v.to.name] = true
	}
	return v.to.at, nil
}

func (t *translator) address(e *ast.UnaryExpr, of types.Type) (value, error) {
	if _, ok := pointedStruct(of); !ok {
		return value{}, t.unsupported(t.describe(e), e.Pos())
	}
	v, err := t.look(e.X)
	if err != nil {
		return value{}, err
	}
	if !v.stored || !t.src.layoutOf(v.of).known {
		return value{}, t.unsupported(t.describe(e), e.Pos())
	}
	return value{of: of, to: &pointer{set: proof.Truth(true), at: v}}, nil
}

func (t *translator) literal(e *ast.CompositeLit, of types.Type) (value, error) {
	if isList(of) {
		return t.listed(e, of)
	}
	if isArray(of) {
		return t.arrayLiteral(e, of)
	}
	fields, ok := of.Underlying().(*types.Struct)
	l := t.src.layoutOf(of)
	if !ok || !l.known {
		return value{}, t.unsupported(t.describe(e), e.Pos())
	}
	out := value{of: of, parts: zeros(l)}
	for i, element := range e.Elts {
		if pair, keyed := element.(*ast.KeyValueExpr); keyed {
			o := t.src.info.Uses[pair.Key.(*ast.Ident)]
			for i = 0; fields.Field(i) != o; i++ {
				if i+1 == fields.NumFields() {
					return value{}, t.unsupported(t.describe(e), e.Pos())
				}
			}
			element = pair.Value
		}
		v, err := t.give(element, fields.Field(i).Type())
		if err != nil {
			return value{}, err
		}
		at := l.fields[i]
		copy(out.parts[at.from:at.to], v.parts)
	}
	return out, nil
}

func zero(t proof.Type) proof.Expr { return proof.Const(t, new(big.Int)) }

func zeros(l layout) []proof.Expr {
	out := make([]proof.Expr, len(l.leaves))
	for i, leaf := range l.leaves {
		out[i] = zero(leaf.of)
	}
	return out
}

func (t *translator) give(e ast.Expr, to types.Type) (value, error) {
	if _, pointer := pointedStruct(to); !pointer && !t.src.layoutOf(to).known {
		return value{of: to}, t.ignore(e)
	}
	v, err := t.expr(e)
	if err != nil {
		return value{}, err
	}
	return t.fit(v, to, e.Pos())
}

func (t *translator) ignore(e ast.Expr) error {
	tv := t.src.info.Types[e]
	if tv.Value != nil || tv.IsNil() {
		return nil
	}
	return t.unsupported("a value of type "+t.src.typeName(tv.Type), e.Pos())
}

func (t *translator) fit(v value, to types.Type, at token.Pos) (value, error) {
	_, toPointer := pointedStruct(to)
	switch {
	case v.null && isError(to):
		return known(to, proof.Truth(false)), nil
	case v.null && isList(to) && t.src.layoutOf(to).known:
		return value{of: to, parts: zeros(t.src.layoutOf(to))}, nil
	case v.null:
		return value{}, t.unsupported("nil as a value of type "+t.src.typeName(to), at)
	case toPointer && v.to != nil:
		return v, nil
	case v.to != nil || toPointer:
		return value{}, t.unsupported("a pointer as a value of type "+t.src.typeName(to), at)
	case isError(to) != isError(v.of) || !t.src.layoutOf(v.of).sameShape(t.src.layoutOf(to)):
		return value{}, t.unsupported("a value of type "+t.src.typeName(v.of)+" as one of type "+t.src.typeName(to), at)
	}
	v.of = to
	return v, nil
}

func (t *translator) conversion(e *ast.CallExpr, to types.Type) (value, error) {
	ty, plain := typeOf(to)
	from := t.src.info.TypeOf(e.Args[0])
	switch {
	case t.src.info.Types[e.Args[0]].IsNil() && isList(to):
		return t.fit(value{null: true}, to, e.Pos())
	case isText(from) && isBytes(to):
		return t.asBytes(e, to)
	case isBytes(from) && isText(to):
		p, err := t.piece(e.Args[0])
		if err != nil {
			return value{}, err
		}
		return t.asText(e.Pos(), to, p)
	}
	if !plain {
		if !sameKind(from, to) {
			return value{}, t.unsupported("a conversion to "+t.src.typeName(to), e.Pos())
		}
		v, err := t.expr(e.Args[0])
		if err != nil {
			return value{}, err
		}
		v, err = t.fit(v, to, e.Pos())
		v.vars, v.stored = nil, false
		return v, err
	}
	x, err := t.scalar(e.Args[0])
	if err != nil {
		return value{}, err
	}
	if x.Type != ty {
		x = proof.Apply(proof.OpConvert, ty, x)
	}
	return known(to, x), nil
}

func (t *translator) constant(e ast.Expr, tv types.TypeAndValue) (proof.Expr, error) {
	ty, ok := typeOf(tv.Type)
	if !ok {
		return proof.Expr{}, t.unsupported("a value of type "+t.src.typeName(tv.Type), e.Pos())
	}
	if ty.IsBool() {
		return proof.Truth(constant.BoolVal(tv.Value)), nil
	}
	n, ok := integer(tv.Value)
	if !ok {
		return proof.Expr{}, t.unsupported("a constant that isn't a whole number", e.Pos())
	}
	return proof.Const(ty, n), nil
}

func integer(v constant.Value) (*big.Int, bool) {
	whole := constant.ToInt(v)
	if whole.Kind() != constant.Int {
		return nil, false
	}
	return new(big.Int).SetString(whole.ExactString(), 10)
}
