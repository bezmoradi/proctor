package golang

import (
	"errors"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"maps"
	"strings"

	"proctor/internal/proof"
)

const (
	mostSteps     = 2000
	resultName    = "result"
	afterWord     = "after"
	divideByZero  = "integer divide by zero"
	negativeShift = "negative shift amount"
	nilPointer    = "invalid memory address or nil pointer dereference"
	panicCalled   = "panic is called"
)

type unsupported struct {
	what string
	at   proof.Place
}

func (u *unsupported) Error() string { return u.what + " isn't supported yet" }

type translation struct {
	proof.Function
	goName  string
	in, out [][]int
}

type givenPointer struct {
	at       value
	fields   layout
	position int
}

type translator struct {
	src         *source
	start       proof.Place
	vars        map[types.Object]value
	taken       map[string]bool
	checked     map[string]bool
	calls       []string
	frame       frame
	order       order
	given       *givenPointer
	givenErrors bool
	stopped     bool
	count       int
	steps       []proof.Step
}

func (t *translator) unsupported(what string, at token.Pos) error {
	return &unsupported{what, t.src.place(at)}
}

func (s *source) translateAll() {
	s.translated = map[string]translation{}
	for name, decl := range s.declared {
		f, err := s.translate(decl)
		if err == nil && proof.Unsupported(f.Steps) == nil {
			s.translated[name] = f
		}
	}
}

func (s *source) translate(decl *ast.FuncDecl) (translation, error) {
	at := s.place(decl.Name.Pos())
	c := callee{src: s, decl: decl}
	t := &translator{
		src: s, start: at, vars: map[types.Object]value{}, taken: map[string]bool{}, checked: map[string]bool{},
		calls: []string{c.id()}, order: newOrder(),
	}
	f, err := t.signature(decl)
	if u, ok := errors.AsType[*unsupported](err); ok {
		return translation{}, fmt.Errorf("%s: %w", u.at, u)
	}
	if err != nil {
		return translation{}, err
	}
	t.block(decl.Body.List)
	if len(t.frame.results) == 0 {
		t.returnStep(decl.Body.Rbrace, nil)
	}
	f.Steps = t.steps
	return f, nil
}

func (t *translator) signature(decl *ast.FuncDecl) (translation, error) {
	at := decl.Name.Pos()
	f := translation{goName: goName(decl)}
	sig := t.src.info.Defs[decl.Name].Type().(*types.Signature)
	switch {
	case sig.TypeParams().Len() > 0 || sig.RecvTypeParams().Len() > 0:
		return f, t.unsupported("a generic function", at)
	case sig.Variadic():
		return f, t.unsupported("a variadic parameter", at)
	case decl.Body == nil:
		return f, t.unsupported("a function without a body in Go", at)
	}
	if r := sig.Recv(); r != nil {
		if err := t.parameter(&f, r, "receiver", at); err != nil {
			return f, err
		}
	}
	for i := range sig.Params().Len() {
		if err := t.parameter(&f, sig.Params().At(i), fmt.Sprintf("parameter %d", i+1), at); err != nil {
			return f, err
		}
	}
	for i := range sig.Results().Len() {
		if err := t.result(&f, sig.Results(), i, at); err != nil {
			return f, err
		}
	}
	t.addAfter(&f, sig.Results().Len())
	if len(f.Results) == 0 {
		return f, t.unsupported("a function without a result", at)
	}
	return f, nil
}

func (t *translator) parameter(f *translation, p *types.Var, unnamed string, at token.Pos) error {
	position := len(t.vars)
	name, hidden := p.Name(), p.Name() == "" || p.Name() == "_"
	if hidden {
		name = unnamed
	}
	of, pointed := pointedStruct(p.Type())
	if !pointed {
		of = p.Type()
	}
	l := t.src.layoutOf(of)
	switch {
	case !pointed && isText(of):
		t.vars[p] = value{of: of, stored: true}
		if !hidden {
			f.Unread = append(f.Unread, proof.Unread{Name: name, Is: unreadType(t.src, of)})
		}
		return nil
	case !l.known:
		return t.unsupported("a "+strings.TrimRight(unnamed, " 0123456789")+" of type "+t.src.typeName(p.Type()), at)
	case pointed && t.given != nil:
		return t.unsupported("a second pointer, which could point to the same value,", at)
	}
	v := t.fresh(name, of)
	t.vars[p] = v
	if pointed {
		set := proof.Variable{Name: name, Type: proof.Bool, Nilable: true, Unnamed: hidden}
		for i := range v.vars {
			v.vars[i].Within = name
		}
		t.given = &givenPointer{at: v, fields: l, position: position}
		t.vars[p] = value{of: p.Type(), to: &pointer{name: name, set: proof.Read(set), at: v}}
		f.Params, f.in = append(f.Params, set), append(f.in, []int{position})
	}
	t.givenErrors = t.givenErrors || l.givesErrors()
	for i := range v.vars {
		v.vars[i].Unnamed = hidden
	}
	if !hidden {
		f.Unread = append(f.Unread, l.unread(t.src, name)...)
	}
	f.Params, f.in = append(f.Params, v.vars...), append(f.in, l.paths(position)...)
	return nil
}

func (t *translator) result(f *translation, results *types.Tuple, i int, at token.Pos) error {
	r := results.At(i)
	l := t.src.layoutOf(r.Type())
	if !l.known {
		return t.unsupported("a result of type "+t.src.typeName(r.Type()), at)
	}
	name := r.Name()
	if name == "" || name == "_" {
		name = resultName
		if results.Len() > 1 {
			name = fmt.Sprintf("%s%d", resultName, i+1)
		}
		if t.taken[name] {
			return t.unsupported("a parameter named "+name+" beside a result without a name", at)
		}
		for other := range results.Variables() {
			if other.Name() == name {
				return t.unsupported("a result named "+name+" beside one without a name", at)
			}
		}
	}
	v := t.fresh(name, r.Type())
	t.frame.results = append(t.frame.results, r.Type())
	if r.Name() != "" {
		t.vars[r] = v
		t.frame.named = append(t.frame.named, v)
		t.assign(at, v.vars, zeros(l))
	}
	f.Results, f.out = append(f.Results, v.vars...), append(f.out, l.paths(i)...)
	f.Unread = append(f.Unread, l.unread(t.src, name)...)
	return nil
}

func (t *translator) addAfter(f *translation, results int) {
	if t.given == nil {
		return
	}
	t.frame.after = t.given.at.vars
	for _, v := range t.given.at.vars {
		aliases := make([]string, len(v.Aliases))
		for i, a := range v.Aliases {
			aliases[i] = afterName(a)
		}
		v.Name, v.Aliases = afterName(v.Name), aliases
		f.Results = append(f.Results, v)
	}
	f.out = append(f.out, t.given.fields.paths(results+t.given.position)...)
}

func afterName(field string) string { return afterWord + "(" + field + ")" }

func goName(decl *ast.FuncDecl) string {
	if decl.Recv == nil {
		return decl.Name.Name
	}
	return "(" + types.ExprString(decl.Recv.List[0].Type) + ")." + decl.Name.Name
}

func declKey(decl *ast.FuncDecl) string {
	if decl.Recv == nil {
		return decl.Name.Name
	}
	of := ast.Unparen(decl.Recv.List[0].Type)
	if p, ok := of.(*ast.StarExpr); ok {
		of = ast.Unparen(p.X)
	}
	switch generic := of.(type) {
	case *ast.IndexExpr:
		of = generic.X
	case *ast.IndexListExpr:
		of = generic.X
	}
	return types.ExprString(of) + "." + decl.Name.Name
}

func funcKey(fn *types.Func) string {
	r := fn.Signature().Recv()
	if r == nil {
		return fn.Name()
	}
	of := types.Unalias(r.Type())
	if p, ok := of.(*types.Pointer); ok {
		of = types.Unalias(p.Elem())
	}
	if n, ok := of.(*types.Named); ok {
		return n.Obj().Name() + "." + fn.Name()
	}
	return ""
}

func (s *source) typeName(ty types.Type) string {
	return types.TypeString(ty, func(p *types.Package) string {
		if p.Path() == s.types.Path() {
			return ""
		}
		return p.Name()
	})
}

func (t *translator) emit(s proof.Step) {
	t.count++
	t.steps = append(t.steps, s)
}

func (t *translator) step(kind proof.StepKind, at token.Pos, targets []proof.Variable, values []proof.Expr) proof.Step {
	return proof.Step{Kind: kind, Place: t.src.place(at), Targets: targets, Values: values}
}

func (t *translator) assign(at token.Pos, targets []proof.Variable, values []proof.Expr) {
	if len(targets) > 0 {
		t.emit(t.step(proof.StepAssign, at, targets, values))
	}
}

func (t *translator) inside(do func()) []proof.Step {
	outer, checked := t.steps, t.checked
	t.steps, t.checked = nil, maps.Clone(checked)
	do()
	inner := t.steps
	t.steps, t.checked = outer, checked
	return inner
}

func (t *translator) unique(name string) string {
	unique := name
	for n := 2; t.taken[unique]; n++ {
		unique = fmt.Sprintf("%s~%d", name, n)
	}
	t.taken[unique] = true
	return unique
}

func (t *translator) variable(name string, ty proof.Type) proof.Variable {
	return proof.Variable{Name: t.unique(name), Type: ty}
}

func (t *translator) fresh(name string, of types.Type) value {
	return stored(of, t.src.layoutOf(of).variables(t.unique(name)))
}

func (t *translator) temporary(at token.Pos, e proof.Expr) proof.Variable {
	v := t.variable("temporary", e.Type)
	t.assign(at, []proof.Variable{v}, []proof.Expr{e})
	return v
}
