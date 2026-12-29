package golang

import (
	"go/ast"
	"go/types"
	"slices"
	"strings"

	"proctor/internal/proof"
)

type frame struct {
	decl    *ast.FuncDecl
	results []types.Type
	named   []value
	after   []proof.Variable
	called  string
	exits   []exit
	loops   map[ast.Stmt]bool
}

type callee struct {
	src      *source
	decl     *ast.FuncDecl
	of       *types.Signature
	receiver ast.Expr
	path     []int
}

func (t *translator) call(e *ast.CallExpr) ([]value, error) {
	var out []value
	if name, library := t.libraryCall(e.Fun); library != nil {
		t.library[name] = true
		err := t.ordered(e.Pos(), func() (err error) {
			out, err = library(t, e)
			return err
		})
		return out, err
	}
	fn, selection := t.function(e.Fun)
	if fn == nil {
		return nil, t.unsupported(t.describe(e), e.Pos())
	}
	if maker := errorMaker(fn); maker != nil {
		t.library[fn.FullName()] = true
		err := t.ordered(e.Pos(), func() error { return maker(t, e) })
		return []value{known(errorType, proof.Truth(true))}, err
	}
	c := callee{src: t.src.owner(fn.Pkg())}
	if c.src != nil {
		c.decl = c.src.declared[funcKey(fn)]
	}
	if c.decl == nil {
		return nil, t.unsupported(t.describe(e), e.Pos())
	}
	c.of = c.src.info.Defs[c.decl.Name].Type().(*types.Signature)
	if selection != nil {
		c.receiver, c.path = ast.Unparen(e.Fun).(*ast.SelectorExpr).X, selection.Index()
	}
	if why := t.unfit(c); why != "" {
		return nil, t.unsupported(t.describe(e)+" ("+why+")", e.Pos())
	}
	if cycle := t.cycle(c); cycle != "" {
		return nil, t.unsupported(t.describe(e)+", which is recursive ("+cycle+"),", e.Pos())
	}
	err := t.ordered(e.Pos(), func() error {
		var err error
		out, err = t.inline(c, e)
		return err
	})
	return out, err
}

func (t *translator) function(e ast.Expr) (*types.Func, *types.Selection) {
	switch e := ast.Unparen(e).(type) {
	case *ast.Ident:
		fn, _ := t.src.info.Uses[e].(*types.Func)
		return fn, nil
	case *ast.SelectorExpr:
		selection := t.src.info.Selections[e]
		if selection == nil {
			fn, _ := t.src.info.Uses[e.Sel].(*types.Func)
			return fn, nil
		}
		fn, _ := selection.Obj().(*types.Func)
		if selection.Kind() != types.MethodVal || types.IsInterface(selection.Recv()) {
			return nil, nil
		}
		return fn, selection
	}
	return nil, nil
}

func (t *translator) unfit(c callee) string {
	switch {
	case c.of.TypeParams().Len() > 0 || c.of.RecvTypeParams().Len() > 0:
		return "a generic function"
	case c.of.Variadic():
		return "a variadic parameter"
	case c.decl.Body == nil:
		return "a function without a body in Go"
	}
	for p := range c.of.Params().Variables() {
		if _, pointer := pointedStruct(p.Type()); !pointer && !c.src.layoutOf(p.Type()).known {
			return "a parameter of type " + c.src.typeName(p.Type())
		}
	}
	for r := range c.of.Results().Variables() {
		if !c.src.layoutOf(r.Type()).known {
			return "a result of type " + c.src.typeName(r.Type())
		}
	}
	return ""
}

func (c callee) id() string { return c.src.listed.ImportPath + "." + declKey(c.decl) }

func (c callee) name() string { return c.src.folder + "." + declKey(c.decl) }

func (t *translator) cycle(c callee) string {
	i := slices.Index(t.calls, c.id())
	if i < 0 {
		return ""
	}
	var names []string
	for _, id := range append(slices.Clip(t.calls[i:]), c.id()) {
		names = append(names, id[strings.LastIndex(id, "/")+1:])
	}
	return strings.Join(names, " calls ")
}

func (t *translator) inline(c callee, e *ast.CallExpr) ([]value, error) {
	var args []value
	if c.receiver != nil {
		v, err := t.receive(c, e)
		if err != nil {
			return nil, err
		}
		args = append(args, v)
	}
	var wanted []types.Type
	for p := range c.of.Params().Variables() {
		wanted = append(wanted, p.Type())
	}
	if len(wanted) > 0 {
		given, err := t.arguments(e, wanted)
		if err != nil {
			return nil, err
		}
		args = append(args, given...)
	}
	var targets []proof.Variable
	var out []value
	inner := frame{decl: c.decl, called: c.name(), loops: map[ast.Stmt]bool{}}
	for r := range c.of.Results().Variables() {
		v := t.fresh(c.decl.Name.Name+"()", r.Type())
		targets, out = append(targets, v.vars...), append(out, v)
		inner.results = append(inner.results, r.Type())
	}
	t.watchCall(c, e)
	outerSrc, outerFrame := t.src, t.frame
	t.calls = append(t.calls, c.id())
	place := outerSrc.place(e.Pos())
	body := t.inside(func() {
		t.src, t.frame = c.src, inner
		t.bind(c, args, place)
		t.steps = append(t.steps, t.called(c, place))
		t.zeroResults(c.of)
		t.block(c.decl.Body.List)
		if c.of.Results().Len() == 0 {
			t.returnStep(c.decl.Body.Rbrace, nil)
		}
	})
	t.src, t.frame, t.calls = outerSrc, outerFrame, t.calls[:len(t.calls)-1]
	t.emit(proof.Step{Kind: proof.StepCall, Place: place, Targets: targets, Body: body})
	return out, nil
}

func (t *translator) arguments(e *ast.CallExpr, wanted []types.Type) ([]value, error) {
	if len(e.Args) == 1 && len(wanted) > 1 {
		return t.list(e.Args, wanted, true)
	}
	out := make([]value, len(wanted))
	for i, to := range wanted {
		var err error
		if out[i], err = t.give(e.Args[i], to); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (t *translator) receive(c callee, e *ast.CallExpr) (value, error) {
	of := c.of.Recv().Type()
	v, err := t.look(c.receiver)
	if err != nil {
		return value{}, err
	}
	if v, err = t.follow(v, c.path[:len(c.path)-1], c.receiver); err != nil {
		return value{}, err
	}
	if _, toPointer := pointedStruct(of); toPointer {
		if v.to == nil && v.stored && t.src.layoutOf(v.of).known {
			v = value{of: of, to: &pointer{set: proof.Truth(true), at: v}}
		}
		if v.to == nil {
			return value{}, t.unsupported(t.describe(e)+" (a receiver of type "+c.src.typeName(of)+" that isn't followed)", e.Pos())
		}
		return v, nil
	}
	if v.to != nil {
		if v, err = t.pointed(v, c.receiver); err != nil {
			return value{}, err
		}
	}
	if !c.src.layoutOf(of).known || !t.src.layoutOf(v.of).known {
		return value{}, t.unsupported(t.describe(e)+" (a receiver of type "+c.src.typeName(of)+")", e.Pos())
	}
	for _, part := range v.vars {
		t.order.reads[part.Name] = true
	}
	return t.fit(v, of, e.Pos())
}

func (c callee) parameters() []*types.Var {
	var out []*types.Var
	if c.of.Recv() != nil {
		out = append(out, c.of.Recv())
	}
	return slices.AppendSeq(out, c.of.Params().Variables())
}

func (t *translator) bind(c callee, args []value, place proof.Place) {
	for i, p := range c.parameters() {
		if args[i].to != nil {
			t.vars[p] = args[i]
			continue
		}
		v := t.fresh(p.Name(), p.Type())
		t.vars[p] = v
		if len(v.vars) > 0 {
			t.emit(proof.Step{Kind: proof.StepAssign, Place: place, Targets: v.vars, Values: args[i].parts})
		}
	}
}

func (t *translator) called(c callee, place proof.Place) proof.Step {
	var given []proof.Expr
	for _, p := range c.parameters() {
		v := t.vars[p]
		if v.to != nil {
			given = append(given, v.to.set)
			v = v.to.at
		}
		for _, part := range v.vars {
			given = append(given, proof.Read(part))
		}
	}
	return proof.Step{Kind: proof.StepCalled, Place: place, What: c.name(), Values: given}
}

func (t *translator) zeroResults(of *types.Signature) {
	for r := range of.Results().Variables() {
		if r.Name() == "" {
			return
		}
		v := t.fresh(r.Name(), r.Type())
		t.vars[r] = v
		t.frame.named = append(t.frame.named, v)
		t.assign(r.Pos(), v.vars, zeros(t.src.layoutOf(r.Type())))
	}
}
