package golang

import (
	"errors"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"math/big"

	"proctor/internal/proof"
)

var assignOperators = map[token.Token]token.Token{
	token.ADD_ASSIGN: token.ADD, token.SUB_ASSIGN: token.SUB, token.MUL_ASSIGN: token.MUL,
	token.QUO_ASSIGN: token.QUO, token.REM_ASSIGN: token.REM,
	token.AND_ASSIGN: token.AND, token.OR_ASSIGN: token.OR, token.XOR_ASSIGN: token.XOR, token.AND_NOT_ASSIGN: token.AND_NOT,
	token.SHL_ASSIGN: token.SHL, token.SHR_ASSIGN: token.SHR,
}

func (t *translator) block(list []ast.Stmt) {
	for _, s := range list {
		err := t.statement(s)
		if err == nil {
			continue
		}
		u, ok := errors.AsType[*unsupported](err)
		if !ok {
			u = &unsupported{err.Error(), s.Pos()}
		}
		t.emit(proof.Step{Kind: proof.StepUnsupported, Place: t.src.place(u.at), What: u.what})
	}
}

func (t *translator) statement(s ast.Stmt) error {
	switch s := s.(type) {
	case *ast.EmptyStmt:
		return nil
	case *ast.BlockStmt:
		t.block(s.List)
		return nil
	case *ast.IfStmt:
		return t.branch(s)
	case *ast.ReturnStmt:
		return t.returns(s)
	case *ast.AssignStmt:
		return t.assignment(s)
	case *ast.IncDecStmt:
		return t.incDec(s)
	case *ast.DeclStmt:
		return t.declaration(s)
	case *ast.ExprStmt:
		if call, ok := s.X.(*ast.CallExpr); ok && t.isPanic(call) {
			return t.panics(call)
		}
		return &unsupported{describeExpr(s.X), s.Pos()}
	}
	return &unsupported{describeStatement(s), s.Pos()}
}

func (t *translator) branch(s *ast.IfStmt) error {
	if s.Init != nil {
		if err := t.statement(s.Init); err != nil {
			return err
		}
	}
	cond, err := t.expr(s.Cond)
	if err != nil {
		return err
	}
	then := t.inside(func() { t.block(s.Body.List) })
	var other []proof.Step
	if s.Else != nil {
		other = t.inside(func() { t.block([]ast.Stmt{s.Else}) })
	}
	t.emit(proof.Step{Kind: proof.StepBranch, Place: t.src.place(s.Pos()), Value: cond, Then: then, Else: other})
	return nil
}

func (t *translator) returns(s *ast.ReturnStmt) error {
	var value proof.Expr
	switch len(s.Results) {
	case 0:
		value = proof.Read(t.vars[t.result])
	case 1:
		var err error
		if value, err = t.expr(s.Results[0]); err != nil {
			return err
		}
	default:
		return &unsupported{"a return of several values", s.Pos()}
	}
	t.emit(proof.Step{Kind: proof.StepReturn, Place: t.src.place(s.Pos()), Value: value})
	return nil
}

func (t *translator) isPanic(call *ast.CallExpr) bool {
	name, ok := ast.Unparen(call.Fun).(*ast.Ident)
	if !ok {
		return false
	}
	b, ok := t.src.info.Uses[name].(*types.Builtin)
	return ok && b.Name() == "panic"
}

func (t *translator) panics(call *ast.CallExpr) error {
	if t.src.info.Types[call.Args[0]].Value == nil {
		if _, err := t.expr(call.Args[0]); err != nil {
			return err
		}
	}
	t.panicStep(call.Pos(), "panic is called")
	return nil
}

func (t *translator) panicStep(at token.Pos, what string) {
	t.emit(proof.Step{Kind: proof.StepPanic, Place: t.src.place(at), What: what})
}

func (t *translator) panicIf(at token.Pos, cond proof.Expr, what string) {
	then := t.inside(func() { t.panicStep(at, what) })
	t.emit(proof.Step{Kind: proof.StepBranch, Place: t.src.place(at), Value: cond, Then: then})
}

func (t *translator) assignment(s *ast.AssignStmt) error {
	if op, compound := assignOperators[s.Tok]; compound {
		v, err := t.target(s.Lhs[0])
		if err != nil {
			return err
		}
		value, err := t.binary(op, s.TokPos, proof.Read(v), s.Rhs[0])
		if err != nil {
			return err
		}
		t.assign(s.Pos(), v, value)
		return nil
	}
	if len(s.Lhs) != len(s.Rhs) {
		return &unsupported{describeExpr(s.Rhs[0]), s.Rhs[0].Pos()}
	}
	values, err := t.values(s.Rhs)
	if err != nil {
		return err
	}
	for i, l := range s.Lhs {
		if name, ok := l.(*ast.Ident); ok && name.Name == "_" {
			continue
		}
		v, err := t.target(l)
		if err != nil {
			return err
		}
		t.assign(l.Pos(), v, values[i])
	}
	return nil
}

func (t *translator) values(list []ast.Expr) ([]proof.Expr, error) {
	out := make([]proof.Expr, len(list))
	for i, e := range list {
		value, err := t.expr(e)
		if err != nil {
			return nil, err
		}
		if len(list) > 1 {
			value = proof.Read(t.temporary(e.Pos(), value))
		}
		out[i] = value
	}
	return out, nil
}

func (t *translator) target(e ast.Expr) (proof.Variable, error) {
	name, ok := ast.Unparen(e).(*ast.Ident)
	if !ok {
		return proof.Variable{}, &unsupported{"an assignment to " + describeExpr(e), e.Pos()}
	}
	if o := t.src.info.Defs[name]; o != nil {
		return t.declare(name, o)
	}
	return t.known(name)
}

func (t *translator) declare(name *ast.Ident, o types.Object) (proof.Variable, error) {
	ty, ok := typeOf(o.Type())
	if !ok {
		return proof.Variable{}, &unsupported{"a variable of type " + t.typeName(o.Type()), name.Pos()}
	}
	v := t.variable(name.Name, ty)
	t.vars[o] = v
	return v, nil
}

func (t *translator) known(name *ast.Ident) (proof.Variable, error) {
	o := t.src.info.Uses[name]
	if v, ok := t.vars[o]; ok {
		return v, nil
	}
	if o != nil && o.Parent() == t.src.types.Scope() {
		return proof.Variable{}, &unsupported{"the package-level variable " + name.Name, name.Pos()}
	}
	return proof.Variable{}, &unsupported{"the name " + name.Name, name.Pos()}
}

func (t *translator) incDec(s *ast.IncDecStmt) error {
	v, err := t.target(s.X)
	if err != nil {
		return err
	}
	op := proof.OpAdd
	if s.Tok == token.DEC {
		op = proof.OpSub
	}
	t.assign(s.Pos(), v, proof.Apply(op, v.Type, proof.Read(v), proof.Const(v.Type, big.NewInt(1))))
	return nil
}

func (t *translator) declaration(s *ast.DeclStmt) error {
	d, ok := s.Decl.(*ast.GenDecl)
	if !ok {
		return &unsupported{"a declaration", s.Pos()}
	}
	switch d.Tok {
	case token.CONST, token.TYPE:
		return nil
	case token.VAR:
		for _, spec := range d.Specs {
			if err := t.varSpec(spec.(*ast.ValueSpec)); err != nil {
				return err
			}
		}
		return nil
	}
	return &unsupported{fmt.Sprintf("a declaration of %s", d.Tok), s.Pos()}
}

func (t *translator) varSpec(s *ast.ValueSpec) error {
	if len(s.Values) > 0 && len(s.Values) != len(s.Names) {
		return &unsupported{describeExpr(s.Values[0]), s.Values[0].Pos()}
	}
	values, err := t.values(s.Values)
	if err != nil {
		return err
	}
	for i, name := range s.Names {
		if name.Name == "_" {
			continue
		}
		v, err := t.declare(name, t.src.info.Defs[name])
		if err != nil {
			return err
		}
		value := zero(v.Type)
		if len(values) > 0 {
			value = values[i]
		}
		t.assign(name.Pos(), v, value)
	}
	return nil
}
