package golang

import (
	"errors"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"maps"
	"slices"
	"strings"

	"proctor/internal/proof"
)

const (
	mostSteps     = 2000
	resultName    = "result"
	afterWord     = "after"
	beforeWord    = "before"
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
	in, out []place
	lists   []place
	cells   []place
	loops   []loopCopy
	decl    *ast.FuncDecl

	loopCount int
	watching  watching
}

type givenPointer struct {
	name     string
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
	library     map[string]bool
	trusts      map[string]bool
	sets        map[string]bool
	frame       frame
	order       order
	given       *givenPointer
	takenLists  []takenList
	kept        []proof.List
	keptPlaces  []place
	givenErrors bool
	stopped     bool
	count       int
	steps       []proof.Step
	memories    map[string]*memory
	memoryOrder []*memory
	free        proof.Variable
	texts       constants
	loops       []loopCopy
	watching    watching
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
		src: s, watching: newWatching(s), start: at, vars: map[types.Object]value{}, taken: map[string]bool{}, checked: map[string]bool{},
		calls: []string{c.id()}, library: map[string]bool{}, trusts: map[string]bool{}, sets: map[string]bool{}, order: newOrder(), frame: frame{decl: decl, loops: map[ast.Stmt]bool{}},
		memories: map[string]*memory{}, texts: constants{at: map[string]int64{}},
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
	f.Steps, f.loops, f.decl = append(t.placeTexts(at), t.steps...), t.loops, decl
	f.loopCount = numberLoops(f.Steps, 0)
	f.watching = t.watching
	f.Library, f.Trusts, f.Sets = slices.Sorted(maps.Keys(t.library)), slices.Sorted(maps.Keys(t.trusts)), slices.Sorted(maps.Keys(t.sets))
	t.addMemories(&f)
	return f, nil
}

func (t *translator) signature(decl *ast.FuncDecl) (translation, error) {
	at := decl.Name.Pos()
	f := translation{}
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
	if t.pointsIntoList() {
		return f, t.unsupported("a pointer that could point to an item of a list", at)
	}
	for i := range sig.Results().Len() {
		if err := t.result(&f, sig.Results(), i, at); err != nil {
			return f, err
		}
	}
	if err := t.addAfter(&f, sig.Results().Len(), at); err != nil {
		return f, err
	}
	if len(f.Results)+len(f.Returned) == 0 {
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
	case !l.known:
		return t.unsupported("a "+strings.TrimRight(unnamed, " 0123456789")+" of type "+t.src.typeName(p.Type()), at)
	case pointed && t.given != nil:
		return t.unsupported("a second pointer, which could point to the same value,", at)
	}
	v := t.fresh(name, of)
	t.vars[p] = v
	if pointed {
		v.given = name
		set := proof.Variable{Name: name, Type: proof.Bool, Nilable: true, Unnamed: hidden}
		for i := range v.vars {
			v.vars[i].Within = name
		}
		t.given = &givenPointer{name: name, at: v, fields: l, position: position}
		t.vars[p] = value{of: p.Type(), to: &pointer{name: name, set: proof.Read(set), at: v}}
		f.Params, f.in = append(f.Params, set), append(f.in, place{path: []int{position}, kind: errorLeaf})
	}
	t.givenErrors = t.givenErrors || l.givesErrors()
	for i := range v.vars {
		v.vars[i].Unnamed = hidden
	}
	if !hidden {
		f.Unread = append(f.Unread, l.unread(t.src, called(name))...)
	}
	lists, err := t.lists(l, v.vars, called(name), at)
	if err != nil {
		return err
	}
	f.Given = append(f.Given, lists...)
	t.takes(l, lists)
	if !pointed {
		t.keepLists(l, lists, position)
	}
	f.Params, f.in = append(f.Params, v.vars...), append(f.in, t.places(l, position)...)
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
	lists, err := t.lists(l, v.vars, called(name), at)
	if err != nil {
		return err
	}
	f.Returned, f.lists = append(f.Returned, lists...), append(f.lists, t.listPlaces(l, i)...)
	f.Results, f.out = append(f.Results, v.vars...), append(f.out, t.places(l, i)...)
	f.Unread = append(f.Unread, l.unread(t.src, called(name))...)
	f.Hides = append(f.Hides, l.hides(t.src, name)...)
	return nil
}

func (t *translator) keepLists(l layout, lists []proof.List, position int) {
	places := t.listPlaces(l, position)
	for i, list := range lists {
		if l.lists[i].isText() {
			continue
		}
		list.Before, list.Name = list.Name, afterName(list.Name)
		list.Aliases = naming(afterName).all(list.Aliases)
		t.kept, t.keptPlaces = append(t.kept, list), append(t.keptPlaces, places[i])
	}
}

func (t *translator) addAfter(f *translation, results int, at token.Pos) error {
	for i, p := range t.keptPlaces {
		p.path = append([]int{results + p.path[0]}, p.path[1:]...)
		f.Returned, f.lists = append(f.Returned, t.kept[i]), append(f.lists, p)
	}
	if t.given == nil {
		return nil
	}
	t.frame.after = t.given.at.vars
	l, name, position := t.given.fields, calledAfter(t.given.name), results+t.given.position
	vars := l.variables(name)
	f.Unread = append(f.Unread, l.unread(t.src, name)...)
	for i, v := range t.given.at.vars {
		vars[i].Before, vars[i].Within, vars[i].Unnamed = v.Name, v.Within, v.Unnamed
	}
	lists, err := t.lists(l, vars, name, at)
	if err != nil {
		return err
	}
	for i := range lists {
		lists[i].Before = called(t.given.name)(l.lists[i].names[0])
	}
	f.Returned, f.lists = append(f.Returned, lists...), append(f.lists, t.listPlaces(l, position)...)
	f.Results, f.out = append(f.Results, vars...), append(f.out, t.places(l, position)...)
	return nil
}

func (t *translator) addMemories(f *translation) {
	f.Free = t.free
	for _, m := range t.memoryOrder {
		f.Memories = append(f.Memories, m.vars...)
		for i := range m.vars {
			leaf := m.item.leaves[i]
			if m.of == nil {
				leaf.kind = bytesLeaf
			}
			f.cells = append(f.cells, place{path: leaf.path, kind: leaf.kind, group: m.group})
		}
	}
}

func afterName(field string) string { return afterWord + "(" + field + ")" }

func goName(decl *ast.FuncDecl, name string) string {
	if decl.Recv == nil {
		return name
	}
	return "(" + types.ExprString(decl.Recv.List[0].Type) + ")." + name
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
	return stored(of, t.src.layoutOf(of).variables(called(t.unique(name))))
}

func (t *translator) temporary(at token.Pos, e proof.Expr) proof.Variable {
	return t.set("temporary", at, e)
}

func (t *translator) set(name string, at token.Pos, e proof.Expr) proof.Variable {
	v := t.variable(name, e.Type)
	t.assign(at, []proof.Variable{v}, []proof.Expr{e})
	return v
}
