package golang

import (
	"errors"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"math/big"
	"slices"

	"proctor/internal/proof"
)

var assignOperators = map[token.Token]token.Token{
	token.ADD_ASSIGN: token.ADD, token.SUB_ASSIGN: token.SUB, token.MUL_ASSIGN: token.MUL,
	token.QUO_ASSIGN: token.QUO, token.REM_ASSIGN: token.REM,
	token.AND_ASSIGN: token.AND, token.OR_ASSIGN: token.OR, token.XOR_ASSIGN: token.XOR, token.AND_NOT_ASSIGN: token.AND_NOT,
	token.SHL_ASSIGN: token.SHL, token.SHR_ASSIGN: token.SHR,
}

func (t *translator) block(list []ast.Stmt) { t.sequence(list, func() {}) }

func (t *translator) sequence(list []ast.Stmt, end func()) {
	for i, s := range list {
		if t.stopped {
			return
		}
		err := t.statement(s)
		if err == nil && t.count > mostSteps {
			err = &unsupported{fmt.Sprintf("a function that takes more than %d steps with the functions it calls", mostSteps), t.start}
		}
		if left := t.leftBy(s); err == nil && left != nil {
			t.unless(s.Pos(), *left, func() { t.sequence(list[i+1:], end) })
			return
		}
		if err == nil {
			continue
		}
		t.refuse(err, s.Pos())
	}
	if !t.stopped {
		end()
	}
}

func (t *translator) refuse(err error, at token.Pos) {
	u, ok := errors.AsType[*unsupported](err)
	if !ok {
		u = &unsupported{err.Error(), t.src.place(at)}
	}
	t.emit(proof.Step{Kind: proof.StepUnsupported, Place: u.at, What: u.what})
	t.stopped = true
}

func (t *translator) statement(s ast.Stmt) error {
	t.order = newOrder()
	switch s := s.(type) {
	case *ast.EmptyStmt:
		return nil
	case *ast.BlockStmt:
		t.block(s.List)
		return nil
	case *ast.IfStmt:
		return t.branch(s)
	case *ast.SwitchStmt:
		return t.switches(s)
	case *ast.ReturnStmt:
		return t.returns(s)
	case *ast.AssignStmt:
		return t.assignment(s)
	case *ast.IncDecStmt:
		return t.incDec(s)
	case *ast.DeclStmt:
		return t.declaration(s)
	case *ast.ExprStmt:
		return t.effect(s)
	case *ast.ForStmt:
		return t.forLoop(s)
	case *ast.RangeStmt:
		return t.rangeLoop(s)
	case *ast.BranchStmt:
		return t.jump(s)
	}
	return t.unsupported(describeStatement(s), s.Pos())
}

func (t *translator) effect(s *ast.ExprStmt) error {
	call, ok := ast.Unparen(s.X).(*ast.CallExpr)
	if !ok {
		return t.unsupported(t.describe(s.X), s.Pos())
	}
	switch t.builtin(call) {
	case "panic":
		return t.panics(call)
	case "copy":
		_, err := t.copied(call)
		return err
	case "clear":
		return t.cleared(call)
	}
	_, err := t.call(call)
	return err
}

func (t *translator) branch(s *ast.IfStmt) error {
	if s.Init != nil {
		if err := t.statement(s.Init); err != nil {
			return err
		}
		t.order = newOrder()
	}
	cond, err := t.scalar(s.Cond)
	if err != nil {
		return err
	}
	then := t.inside(func() { t.block(s.Body.List) })
	var other []proof.Step
	if s.Else != nil {
		other = t.inside(func() { t.block([]ast.Stmt{s.Else}) })
	}
	t.emit(proof.Step{Kind: proof.StepBranch, Place: t.src.place(s.Pos()), Condition: cond, Then: then, Else: other})
	return nil
}

func (t *translator) returns(s *ast.ReturnStmt) error {
	values := t.frame.named
	if len(s.Results) > 0 {
		var err error
		if values, err = t.list(s.Results, t.frame.results, true); err != nil {
			return err
		}
	}
	t.returnStep(s.Pos(), values)
	return nil
}

func (t *translator) returnStep(at token.Pos, values []value) {
	var parts []proof.Expr
	for _, v := range values {
		parts = append(parts, v.parts...)
	}
	t.emit(t.step(proof.StepReturn, at, nil, append(parts, reads(t.frame.after)...)))
}

func (t *translator) builtin(call *ast.CallExpr) string {
	if name, ok := ast.Unparen(call.Fun).(*ast.Ident); ok {
		if b, ok := t.src.info.Uses[name].(*types.Builtin); ok {
			return b.Name()
		}
	}
	return ""
}

func (t *translator) panics(call *ast.CallExpr) error {
	if arg := call.Args[0]; t.src.info.Types[arg].Value == nil {
		v, err := t.expr(arg)
		switch {
		case err != nil:
			return err
		case v.null || v.to != nil:
			return t.unsupported("a panic with nil or a pointer", call.Pos())
		case isError(v.of) && v.parts[0].Op != proof.OpConst:
			return t.unsupported("a panic with an error that can be nil", call.Pos())
		}
	}
	t.panicStep(call.Pos(), panicCalled)
	return nil
}

func (t *translator) panicStep(at token.Pos, what string) {
	t.emit(proof.Step{Kind: proof.StepPanic, Place: t.src.place(at), What: what})
}

func (t *translator) panicIf(at token.Pos, cond proof.Expr, what string) {
	t.panicIfEither(at, cond, what, "")
}

func (t *translator) panicIfEither(at token.Pos, cond proof.Expr, what, or string) {
	then := []proof.Step{{Kind: proof.StepPanic, Place: t.src.place(at), What: what, Or: or}}
	t.emit(proof.Step{Kind: proof.StepBranch, Place: t.src.place(at), Condition: cond, Then: then})
	t.order.panics++
	t.order.kinds[what] = true
}

func (t *translator) assignment(s *ast.AssignStmt) error {
	if op, compound := assignOperators[s.Tok]; compound {
		return t.compound(s, op)
	}
	if done, err := t.appendsTo(s); done || err != nil {
		return err
	}
	targets, spots := make([]types.Type, len(s.Lhs)), make([]*spot, len(s.Lhs))
	variables := false
	for i, l := range s.Lhs {
		if isBlank(l) {
			continue
		}
		targets[i] = t.wanted(l, t.src.info.TypeOf(l))
		var err error
		if spots[i], err = t.spot(l); err != nil {
			return err
		}
		variables = variables || spots[i] == nil
	}
	if variables && len(s.Lhs) > 1 {
		for _, target := range spots {
			if target != nil {
				t.pin(target)
			}
		}
	}
	values, err := t.list(s.Rhs, targets, variables)
	if err != nil {
		return err
	}
	if t.order.panicking > 1 && len(t.order.kinds) > 1 && t.changesRead(s.Lhs, spots) {
		return t.unsupported("values that can panic in an assignment that changes what they read, an order Go leaves open,", s.Pos())
	}
	for _, target := range spots {
		if target != nil {
			t.check(target)
		}
	}
	for i, l := range s.Lhs {
		if isBlank(l) || spots[i] != nil {
			continue
		}
		if err := t.store(l, values[i]); err != nil {
			return err
		}
	}
	return t.put(s.Pos(), spots, values)
}

func (t *translator) appendsTo(s *ast.AssignStmt) (bool, error) {
	if s.Tok != token.ASSIGN || len(s.Lhs) != 1 || isBlank(s.Lhs[0]) {
		return false, nil
	}
	call, ok := ast.Unparen(s.Rhs[0]).(*ast.CallExpr)
	if !ok || t.builtin(call) != "append" || types.ExprString(s.Lhs[0]) != types.ExprString(call.Args[0]) {
		return false, nil
	}
	if !namesVariable(s.Lhs[0]) {
		return false, nil
	}
	to, err := t.look(s.Lhs[0])
	if err != nil || !to.stored || to.to != nil || !t.src.layoutOf(to.of).known {
		return false, err
	}
	_, err = t.appended(call, to.of, to.vars)
	return true, err
}

func namesVariable(e ast.Expr) bool {
	switch e := ast.Unparen(e).(type) {
	case *ast.Ident:
		return true
	case *ast.SelectorExpr:
		return namesVariable(e.X)
	}
	return false
}

func (t *translator) compound(s *ast.AssignStmt, op token.Token) error {
	target, err := t.spot(s.Lhs[0])
	if err != nil {
		return err
	}
	of := t.src.info.TypeOf(s.Lhs[0])
	var x value
	if target != nil {
		t.check(target)
		x = t.held(target)
	} else if x, err = t.evaluate(s.Lhs[0]); err != nil {
		return err
	}
	if isText(of) {
		x, err = t.extended(x, s)
	} else if _, plain := typeOf(of); plain {
		var result proof.Expr
		result, err = t.binary(op, s, s.TokPos, x.parts[0], s.Rhs[0])
		x = known(of, result)
	} else {
		err = t.unsupported(t.describe(s.Lhs[0]), s.Pos())
	}
	if err != nil {
		return err
	}
	return t.keep(s.Pos(), s.Lhs[0], target, value{of: of, parts: x.parts})
}

func (t *translator) keep(at token.Pos, e ast.Expr, target *spot, v value) error {
	if target == nil {
		return t.store(e, v)
	}
	return t.put(at, []*spot{target}, []value{v})
}

func (t *translator) changesRead(targets []ast.Expr, spots []*spot) bool {
	read := func(part proof.Variable) bool { return t.order.reads[part.Name] }
	for i, l := range targets {
		if spots[i] != nil {
			if slices.ContainsFunc(spots[i].memory.vars, read) {
				return true
			}
			continue
		}
		if name, ok := ast.Unparen(l).(*ast.Ident); ok && (name.Name == "_" || t.src.info.Defs[name] != nil) {
			continue
		}
		v, err := t.look(l)
		if err != nil || slices.ContainsFunc(v.vars, read) {
			return true
		}
	}
	return false
}

func (t *translator) wanted(target ast.Expr, of types.Type) types.Type {
	_, pointer := pointedStruct(of)
	if _, name := ast.Unparen(target).(*ast.Ident); name && !pointer && !t.src.layoutOf(of).known {
		return nil
	}
	return of
}

func isBlank(e ast.Expr) bool {
	name, ok := e.(*ast.Ident)
	return ok && name.Name == "_"
}

func (t *translator) list(list []ast.Expr, targets []types.Type, apart bool) ([]value, error) {
	if len(list) == 1 && len(targets) > 1 {
		call, ok := ast.Unparen(list[0]).(*ast.CallExpr)
		if !ok {
			return nil, t.unsupported(t.describe(list[0]), list[0].Pos())
		}
		values, err := t.call(call)
		if err != nil {
			return nil, err
		}
		for i, to := range targets {
			if to == nil {
				continue
			}
			if values[i], err = t.fit(values[i], to, list[0].Pos()); err != nil {
				return nil, err
			}
		}
		return values, nil
	}
	out := make([]value, len(list))
	for i, e := range list {
		before := t.order.panics
		v, err := t.value(e, targets[i])
		if t.order.panics > before {
			t.order.panicking++
		}
		if err != nil {
			return nil, err
		}
		if apart && len(list) > 1 {
			v = t.snapshot(e.Pos(), v)
		}
		out[i] = v
	}
	return out, nil
}

func (t *translator) value(e ast.Expr, to types.Type) (value, error) {
	if to != nil {
		return t.give(e, to)
	}
	return t.expr(e)
}

func (t *translator) snapshot(at token.Pos, v value) value {
	if len(v.parts) == 0 {
		return v
	}
	vars := make([]proof.Variable, len(v.parts))
	for i, p := range v.parts {
		vars[i] = t.variable("temporary", p.Type)
	}
	t.emit(t.step(proof.StepAssign, at, vars, v.parts))
	return value{of: v.of, parts: reads(vars)}
}

func (t *translator) store(e ast.Expr, v value) error {
	if name, ok := ast.Unparen(e).(*ast.Ident); ok {
		if o := t.src.info.Defs[name]; o != nil {
			return t.declare(name, o, v)
		}
	}
	to, err := t.look(e)
	if err != nil {
		return err
	}
	if to.to != nil || !to.stored {
		return t.unsupported("an assignment to "+t.describe(e), e.Pos())
	}
	if to.given != "" {
		if err := t.overwrites(to.array, to.of, e.Pos()); err != nil {
			return err
		}
		t.setsUnread(to.given, to.of)
	}
	t.assign(e.Pos(), to.vars, v.parts)
	return nil
}

func (t *translator) declare(name *ast.Ident, o types.Object, v value) error {
	l := t.src.layoutOf(o.Type())
	if !l.known || v.to != nil {
		return t.unsupported("a variable of type "+t.src.typeName(o.Type()), name.Pos())
	}
	t.vars[o] = t.fresh(name.Name, o.Type())
	t.assign(name.Pos(), t.vars[o].vars, v.parts)
	return nil
}

func (t *translator) incDec(s *ast.IncDecStmt) error {
	target, err := t.spot(s.X)
	if err != nil {
		return err
	}
	var x proof.Expr
	if target != nil {
		t.check(target)
		x = t.held(target).parts[0]
	} else {
		v, err := t.evaluate(s.X)
		if err != nil {
			return err
		}
		if x, err = t.single(s.X, v); err != nil {
			return err
		}
	}
	op := proof.OpAdd
	if s.Tok == token.DEC {
		op = proof.OpSub
	}
	one := proof.Const(x.Type, big.NewInt(1))
	t.mayWrap(op, s, s.TokPos, x, one)
	next := proof.Apply(op, x.Type, x, one)
	return t.keep(s.Pos(), s.X, target, known(t.src.info.TypeOf(s.X), next))
}

func (t *translator) declaration(s *ast.DeclStmt) error {
	d, ok := s.Decl.(*ast.GenDecl)
	if !ok {
		return t.unsupported("a declaration", s.Pos())
	}
	switch d.Tok {
	case token.CONST, token.TYPE:
		return nil
	case token.VAR:
		for _, spec := range d.Specs {
			t.order = newOrder()
			if err := t.varSpec(spec.(*ast.ValueSpec)); err != nil {
				return err
			}
		}
		return nil
	}
	return t.unsupported(fmt.Sprintf("a declaration of %s", d.Tok), s.Pos())
}

func (t *translator) varSpec(s *ast.ValueSpec) error {
	targets := make([]types.Type, len(s.Names))
	for i, name := range s.Names {
		if o := t.src.info.Defs[name]; o != nil {
			targets[i] = t.wanted(name, o.Type())
		}
	}
	var values []value
	if len(s.Values) > 0 {
		var err error
		if values, err = t.list(s.Values, targets, true); err != nil {
			return err
		}
	}
	for i, name := range s.Names {
		if name.Name == "_" {
			continue
		}
		o := t.src.info.Defs[name]
		v := value{parts: zeros(t.src.layoutOf(o.Type()))}
		if len(values) > 0 {
			v = values[i]
		}
		if err := t.declare(name, o, v); err != nil {
			return err
		}
	}
	return nil
}
