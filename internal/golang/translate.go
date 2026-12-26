package golang

import (
	"errors"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"

	"proctor/internal/proof"
)

const (
	resultName    = "result"
	divideByZero  = "integer divide by zero"
	negativeShift = "negative shift amount"
	panicCalled   = "panic is called"
)

type unsupported struct {
	what string
	at   token.Pos
}

func (u *unsupported) Error() string { return u.what + " isn't supported yet" }

type translator struct {
	src    *source
	vars   map[types.Object]proof.Variable
	taken  map[string]bool
	result types.Object
	steps  []proof.Step
}

func (s *source) translateAll() {
	s.translated = map[string]proof.Function{}
	for _, file := range s.syntax {
		for _, d := range file.Decls {
			decl, ok := d.(*ast.FuncDecl)
			if !ok || decl.Recv != nil || decl.Name.Name == "init" || decl.Name.Name == "_" {
				continue
			}
			f, err := s.translate(decl)
			if err == nil && proof.Unsupported(f.Steps) == nil {
				s.translated[decl.Name.Name] = f
			}
		}
	}
}

func (s *source) translate(decl *ast.FuncDecl) (proof.Function, error) {
	t := &translator{src: s, vars: map[types.Object]proof.Variable{}, taken: map[string]bool{}}
	f, err := t.signature(decl)
	if u, ok := errors.AsType[*unsupported](err); ok {
		return proof.Function{}, fmt.Errorf("%s: %w", s.place(u.at), u)
	}
	if err != nil {
		return proof.Function{}, err
	}
	t.block(decl.Body.List)
	f.Steps = t.steps
	return f, nil
}

func (t *translator) signature(decl *ast.FuncDecl) (proof.Function, error) {
	at := decl.Name.Pos()
	var f proof.Function
	sig := t.src.info.Defs[decl.Name].Type().(*types.Signature)
	switch {
	case sig.TypeParams().Len() > 0:
		return f, &unsupported{"a generic function", at}
	case sig.Variadic():
		return f, &unsupported{"a variadic parameter", at}
	case decl.Body == nil:
		return f, &unsupported{"a function without a body in Go", at}
	case sig.Results().Len() == 0:
		return f, &unsupported{"a function without a result", at}
	case sig.Results().Len() > 1:
		return f, &unsupported{fmt.Sprintf("a function with %d results", sig.Results().Len()), at}
	}
	for i := range sig.Params().Len() {
		p := sig.Params().At(i)
		pt, ok := typeOf(p.Type())
		if !ok {
			return f, &unsupported{"a parameter of type " + t.typeName(p.Type()), at}
		}
		v := proof.Variable{Name: p.Name(), Type: pt}
		if v.Name == "" || v.Name == "_" {
			v.Name, v.Unnamed = fmt.Sprintf("parameter %d", i+1), true
		}
		t.vars[p], t.taken[v.Name] = v, true
		f.Params = append(f.Params, v)
	}
	r := sig.Results().At(0)
	rt, ok := typeOf(r.Type())
	if !ok {
		return f, &unsupported{"a result of type " + t.typeName(r.Type()), at}
	}
	f.Result = proof.Variable{Name: r.Name(), Type: rt}
	if f.Result.Name == "" || f.Result.Name == "_" {
		if t.taken[resultName] {
			return f, &unsupported{"a parameter named result beside a result without a name", at}
		}
		f.Result.Name = resultName
	}
	t.taken[f.Result.Name] = true
	if r.Name() != "" {
		t.result, t.vars[r] = r, f.Result
		t.assign(decl.Name.Pos(), f.Result, zero(rt))
	}
	return f, nil
}

func (t *translator) typeName(ty types.Type) string {
	return types.TypeString(ty, types.RelativeTo(t.src.types))
}

func (t *translator) emit(s proof.Step) { t.steps = append(t.steps, s) }

func (t *translator) assign(at token.Pos, v proof.Variable, e proof.Expr) {
	t.emit(proof.Step{Kind: proof.StepAssign, Place: t.src.place(at), Target: v, Value: e})
}

func (t *translator) inside(do func()) []proof.Step {
	outer := t.steps
	t.steps = nil
	do()
	inner := t.steps
	t.steps = outer
	return inner
}

func (t *translator) variable(name string, ty proof.Type) proof.Variable {
	unique := name
	for n := 2; t.taken[unique]; n++ {
		unique = fmt.Sprintf("%s~%d", name, n)
	}
	t.taken[unique] = true
	return proof.Variable{Name: unique, Type: ty}
}

func (t *translator) temporary(at token.Pos, e proof.Expr) proof.Variable {
	v := t.variable("temporary", e.Type)
	t.assign(at, v, e)
	return v
}
