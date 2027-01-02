package golang

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"slices"
	"strings"

	"proctor/internal/proof"
)

const (
	turnsName  = "turns"
	rangedName = "range"
)

type exit struct {
	isSwitch bool
	left     *proof.Variable
}

type loopCopy struct {
	*proof.Loop
	stmt             ast.Stmt
	seen             []*types.Var
	variables, lists []place
}

func (t *translator) within(e exit) func() {
	t.frame.exits = append(t.frame.exits, e)
	return func() { t.frame.exits = t.frame.exits[:len(t.frame.exits)-1] }
}

func (t *translator) newSwitch(s *ast.SwitchStmt) exit {
	for _, c := range s.Body.List {
		if slices.ContainsFunc(c.(*ast.CaseClause).Body, breaksOut) {
			left := t.temporary(s.Pos(), proof.Truth(false))
			return exit{isSwitch: true, left: &left}
		}
	}
	return exit{isSwitch: true}
}

func breaksOut(s ast.Stmt) bool {
	found := false
	ast.Inspect(s, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.BranchStmt:
			found = found || n.Tok == token.BREAK && n.Label == nil
		case *ast.ForStmt, *ast.RangeStmt, *ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.SelectStmt, *ast.FuncLit:
			return false
		}
		return true
	})
	return found
}

func (t *translator) leftBy(s ast.Stmt) *proof.Variable {
	n := len(t.frame.exits)
	if n == 0 || t.frame.exits[n-1].left == nil || !breaksOut(s) {
		return nil
	}
	return t.frame.exits[n-1].left
}

func (t *translator) unless(at token.Pos, left proof.Variable, do func()) {
	if then := t.inside(do); len(then) > 0 {
		t.emit(proof.Step{Kind: proof.StepBranch, Place: t.src.place(at), Condition: proof.Not(proof.Read(left)), Then: then})
	}
}

func (t *translator) jump(s *ast.BranchStmt) error {
	inLoop := slices.ContainsFunc(t.frame.exits, func(e exit) bool { return !e.isSwitch })
	n := len(t.frame.exits)
	switch {
	case s.Label != nil || n == 0:
	case s.Tok == token.CONTINUE && inLoop:
		t.emit(proof.Step{Kind: proof.StepContinue, Place: t.src.place(s.Pos())})
		return nil
	case s.Tok == token.BREAK && !t.frame.exits[n-1].isSwitch:
		t.emit(proof.Step{Kind: proof.StepBreak, Place: t.src.place(s.Pos())})
		return nil
	case s.Tok == token.BREAK:
		t.assign(s.Pos(), []proof.Variable{*t.frame.exits[n-1].left}, []proof.Expr{proof.Truth(true)})
		return nil
	}
	return t.unsupported(describeStatement(s), s.Pos())
}

func (t *translator) forLoop(s *ast.ForStmt) error {
	if s.Init != nil {
		if err := t.statement(s.Init); err != nil {
			return err
		}
	}
	l, turns, err := t.newLoop(s, s.Body, nil)
	if err != nil {
		return err
	}
	cond := proof.Truth(true)
	l.Test = t.inside(func() {
		t.order = newOrder()
		if s.Cond != nil {
			cond, err = t.scalar(s.Cond)
		}
	})
	if err != nil {
		return err
	}
	l.Left = t.falling(s)
	return t.loop(s, l, turns, cond, func() { t.block(s.Body.List) }, s.Post)
}

func (t *translator) loop(s ast.Stmt, l *proof.Loop, turns proof.Variable, cond proof.Expr, do func(), post ast.Stmt) error {
	body := t.inside(func() {
		defer t.within(exit{})()
		do()
	})
	var err error
	l.After = t.inside(func() {
		if post != nil && !t.stopped {
			err = t.statement(post)
		}
		t.assign(s.Pos(), []proof.Variable{turns}, []proof.Expr{proof.Apply(proof.OpAdd, number, proof.Read(turns), numberOf(1))})
	})
	t.emit(proof.Step{Kind: proof.StepLoop, Place: t.src.place(s.Pos()), Condition: cond, Body: body, Loop: l})
	return err
}

func (t *translator) newLoop(s ast.Stmt, body *ast.BlockStmt, ranged *ast.RangeStmt) (*proof.Loop, proof.Variable, error) {
	if t.frame.loops[s] {
		return nil, proof.Variable{}, t.unsupported("a loop in a case that another case falls into", s.Pos())
	}
	t.frame.loops[s] = true
	l := &proof.Loop{Line: t.src.line(s.Pos(), body.Lbrace), Called: t.frame.called}
	turns := t.set(turnsName, s.Pos(), numberOf(0))
	if err := t.nameable(l, s, body, ranged, turns); err != nil {
		return nil, turns, err
	}
	return l, turns, nil
}

func numberLoops(steps []proof.Step, from int) int {
	for _, s := range steps {
		parts := [][]proof.Step{s.Then, s.Else, s.Body}
		if s.Loop != nil {
			s.Loop.Number = from
			from++
			parts = [][]proof.Step{s.Loop.Test, s.Body, s.Loop.After}
		}
		for _, part := range parts {
			from = numberLoops(part, from)
		}
	}
	return from
}

func (s *source) line(from, to token.Pos) string {
	start, end := s.files.PositionFor(from, false), s.files.PositionFor(to, false)
	return strings.Join(strings.Fields(string(s.texts[start.Filename][start.Offset:end.Offset])), " ")
}

func (t *translator) nameable(l *proof.Loop, s ast.Stmt, body *ast.BlockStmt, ranged *ast.RangeStmt, turns proof.Variable) error {
	scope, at := t.src.info.Scopes[s], body.Lbrace
	hidden, named := map[string]bool{}, false
	if ranged != nil {
		if ranged.Tok == token.DEFINE {
			for _, e := range []ast.Expr{ranged.Key, ranged.Value} {
				if name, ok := e.(*ast.Ident); ok && name.Name != "_" {
					hidden[name.Name] = true
				}
			}
			if item, ok := ranged.Value.(*ast.Ident); ok {
				named = item.Name == turnsName
			}
			if key := ranged.Key.(*ast.Ident).Name; key != "_" && key != turns.Name {
				turns.Aliases = []string{key}
			}
		}
	}
	c := loopCopy{Loop: l, stmt: s, variables: []place{{kind: turnsPlace}}}
	for _, o := range t.visible(scope, at, hidden) {
		named = named || o.Name() == turnsName
		c.seen = append(c.seen, o)
	}
	switch {
	case named && len(turns.Aliases) == 0:
		turns.Unnamed = true
	case !named && turns.Name != turnsName && !slices.Contains(turns.Aliases, turnsName):
		turns.Aliases = append(turns.Aliases, turnsName)
	}
	l.Variables = []proof.Variable{turns}
	for i, o := range c.seen {
		if err := t.see(l, &c, o, i); err != nil {
			return err
		}
	}
	if t.frame.called == "" {
		t.loops = append(t.loops, c)
	}
	return nil
}

func (t *translator) visible(scope *types.Scope, at token.Pos, hidden map[string]bool) []*types.Var {
	var out []*types.Var
	for from := scope; scope != nil && scope != t.src.types.Scope(); scope = scope.Parent() {
		for _, name := range scope.Names() {
			_, o := from.LookupParent(name, at)
			v, ok := o.(*types.Var)
			if _, held := t.vars[v]; ok && held && !hidden[name] && !slices.Contains(out, v) {
				out = append(out, v)
			}
		}
	}
	slices.SortFunc(out, func(a, b *types.Var) int { return int(a.Pos() - b.Pos()) })
	return out
}

func (t *translator) see(l *proof.Loop, c *loopCopy, o *types.Var, i int) error {
	v, name := t.vars[o], called(o.Name())
	if v.to != nil {
		if v.to.set.Op == proof.OpVar {
			set := proof.Variable{Name: v.to.set.Name, Type: proof.Bool, Nilable: true}
			addNames(l, set, proof.Variable{Name: o.Name()})
			c.variables = append(c.variables, place{path: []int{i}, kind: errorLeaf})
		}
		v = v.to.at
	}
	of := t.src.layoutOf(v.of)
	lists, err := t.lists(of, v.vars, name, o.Pos())
	if err != nil {
		return err
	}
	for k, shown := range of.variables(name) {
		if addNames(l, v.vars[k], shown) {
			c.variables = append(c.variables, t.places(of, i)[k])
		}
	}
	l.Lists, c.lists = append(l.Lists, lists...), append(c.lists, t.listPlaces(of, i)...)
	return nil
}

func addNames(l *proof.Loop, v, shown proof.Variable) bool {
	names := append([]string{shown.Name}, shown.Aliases...)
	i := slices.IndexFunc(l.Variables, func(have proof.Variable) bool { return have.Name == v.Name })
	fresh := i < 0
	if fresh {
		v.Unnamed, v.Aliases = false, nil
		l.Variables = append(l.Variables, v)
		i = len(l.Variables) - 1
	}
	have := &l.Variables[i]
	for _, name := range names {
		if name != have.Name && !slices.Contains(have.Aliases, name) {
			have.Aliases = append(slices.Clip(have.Aliases), name)
		}
	}
	return fresh
}

func (t *translator) rangeLoop(s *ast.RangeStmt) error {
	of := t.src.info.TypeOf(s.X)
	count, whole := typeOf(of)
	whole = whole && !count.IsBool()
	switch {
	case isText(of):
		return t.unsupported("a range loop over text", s.Pos())
	case !whole && !isList(of) && !isArray(of):
		return t.unsupported("a range loop over a value of type "+t.src.typeName(of), s.Pos())
	}
	for _, e := range []ast.Expr{s.Key, s.Value} {
		if _, name := e.(*ast.Ident); e != nil && !name {
			return t.unsupported("a range loop that sets something other than a variable", e.Pos())
		}
	}
	var once value
	if !isArray(of) || s.Value != nil || t.src.calls(s.X) {
		x, err := t.expr(s.X)
		if err != nil {
			return err
		}
		once = t.fresh(rangedName, of)
		t.assign(s.X.Pos(), once.vars, x.parts)
	}
	l, turns, err := t.newLoop(s, s.Body, s)
	if err != nil {
		return err
	}
	index, end := proof.Read(turns), proof.Expr{}
	switch {
	case isList(of):
		end = listOf(once.parts).length
	case isArray(of):
		end = numberOf(of.Underlying().(*types.Array).Len())
	default:
		end = once.parts[0]
	}
	cond := proof.Apply(proof.OpLt, proof.Bool, index, end)
	switch {
	case !end.Type.Signed && end.Type.Bits == number.Bits:
		cond = proof.Apply(proof.OpLt, proof.Bool, proof.Apply(proof.OpConvert, end.Type, index), end)
	case end.Type != number:
		cond = proof.Apply(proof.OpLt, proof.Bool, index, asNumber(end))
	}
	l.Left = difference(end, index)
	return t.loop(s, l, turns, cond, func() {
		if err := t.nextItem(s, once, index); err != nil {
			t.refuse(err, s.Pos())
			return
		}
		t.block(s.Body.List)
	}, nil)
}

func (s *source) calls(e ast.Expr) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		found = found || ok && !s.info.Types[call.Fun].IsType() && s.info.Types[call].Value == nil
		return !found
	})
	return found
}

func (t *translator) nextItem(s *ast.RangeStmt, once value, turns proof.Expr) error {
	if s.Key != nil && !isBlank(s.Key) {
		of := t.src.info.TypeOf(s.Key)
		ty, plain := typeOf(of)
		if !plain {
			return t.unsupported("a variable of type "+t.src.typeName(of), s.Key.Pos())
		}
		index := turns
		if ty != number {
			index = proof.Apply(proof.OpConvert, ty, index)
		}
		if err := t.store(s.Key, known(of, index)); err != nil {
			return err
		}
	}
	if s.Value == nil || isBlank(s.Value) {
		return nil
	}
	if isArray(once.of) {
		return t.store(s.Value, t.anyOfArray(once, turns))
	}
	v, err := t.item(listOf(once.parts), itemOf(once.of), turns, s.Value.Pos())
	if err != nil {
		return err
	}
	return t.store(s.Value, v)
}

func (t *translator) falling(s *ast.ForStmt) proof.Expr {
	counter, up := t.counter(s.Post)
	if counter == nil {
		return proof.Expr{}
	}
	return t.fallingIn(s.Cond, counter, up)
}

func (t *translator) counter(post ast.Stmt) (o types.Object, up bool) {
	var target ast.Expr
	switch p := post.(type) {
	case *ast.IncDecStmt:
		target, up = p.X, p.Tok == token.INC
	case *ast.AssignStmt:
		if p.Tok != token.ADD_ASSIGN && p.Tok != token.SUB_ASSIGN {
			return nil, false
		}
		step := t.src.info.Types[p.Rhs[0]].Value
		if step == nil || step.Kind() != constant.Int || constant.Sign(step) <= 0 {
			return nil, false
		}
		target, up = p.Lhs[0], p.Tok == token.ADD_ASSIGN
	}
	name, ok := target.(*ast.Ident)
	if !ok {
		return nil, false
	}
	return t.src.info.Uses[name], up
}

func (t *translator) fallingIn(cond ast.Expr, counter types.Object, up bool) proof.Expr {
	e, ok := ast.Unparen(cond).(*ast.BinaryExpr)
	if !ok {
		return proof.Expr{}
	}
	small, large := e.X, e.Y
	switch e.Op {
	case token.LAND:
		if left := t.fallingIn(e.X, counter, up); left.Op != "" {
			return left
		}
		return t.fallingIn(e.Y, counter, up)
	case token.GTR, token.GEQ:
		small, large = large, small
	case token.LSS, token.LEQ:
	default:
		return proof.Expr{}
	}
	moving := large
	if up {
		moving = small
	}
	if name, ok := ast.Unparen(moving).(*ast.Ident); !ok || t.src.info.Uses[name] != counter {
		return proof.Expr{}
	}
	var out proof.Expr
	order, count := t.order, t.count
	steps := t.inside(func() {
		t.unwatched(func() {
			low, lowErr := t.scalar(small)
			high, highErr := t.scalar(large)
			if lowErr == nil && highErr == nil {
				out = difference(high, low)
			}
		})
	})
	t.order, t.count = order, count
	if len(steps) > 0 {
		return proof.Expr{}
	}
	return out
}

func difference(high, low proof.Expr) proof.Expr {
	wide := proof.Type{Bits: max(high.Type.Bits, low.Type.Bits) + 2, Signed: true}
	return proof.Apply(proof.OpSub, wide, proof.Apply(proof.OpConvert, wide, high), proof.Apply(proof.OpConvert, wide, low))
}
