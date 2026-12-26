package golang

import (
	"go/ast"
	"go/token"
	"go/types"
)

func errorMaker(fn *types.Func) func(*translator, *ast.CallExpr) error {
	switch fn.FullName() {
	case "errors.New":
		return (*translator).plainError
	case "fmt.Errorf":
		return (*translator).formattedError
	}
	return nil
}

func (t *translator) plainError(e *ast.CallExpr) error { return t.unused(e.Args[0]) }

func (t *translator) formattedError(e *ast.CallExpr) error {
	if e.Ellipsis.IsValid() || t.src.info.Types[e.Args[0]].Value == nil {
		return t.unsupported("a call of fmt.Errorf whose format or list of values isn't written out", e.Pos())
	}
	for _, a := range e.Args[1:] {
		if err := t.formatted(a); err != nil {
			return err
		}
	}
	return nil
}

func (t *translator) formatted(e ast.Expr) error {
	tv := t.src.info.Types[e]
	if tv.IsNil() {
		return nil
	}
	_, plain := typeOf(tv.Type)
	switch {
	case isError(tv.Type) && t.givenErrors:
		return t.unsupported("an error the caller may have given, as a value of fmt.Errorf, which runs its Error method,", e.Pos())
	case !isError(tv.Type) && types.NewMethodSet(tv.Type).Len() > 0:
		return t.unsupported("a value of type "+t.src.typeName(tv.Type)+", which has methods fmt.Errorf can run,", e.Pos())
	case tv.Value == nil && !plain && !isText(tv.Type) && !isError(tv.Type):
		return t.unsupported("a value of type "+t.src.typeName(tv.Type)+" in fmt.Errorf", e.Pos())
	}
	return t.unused(e)
}

func (t *translator) unused(e ast.Expr) error {
	if t.src.info.Types[e].Value != nil {
		return nil
	}
	_, err := t.expr(e)
	return err
}

func (s *source) fixedErrors() map[string]bool {
	if s.errors != nil {
		return s.errors
	}
	s.errors = map[string]bool{}
	for _, f := range s.syntax {
		for _, d := range f.Decls {
			if g, ok := d.(*ast.GenDecl); ok && g.Tok == token.VAR {
				s.addErrors(g)
			}
		}
	}
	for _, f := range s.syntax {
		ast.Inspect(f, func(n ast.Node) bool {
			for _, e := range changedBy(n) {
				if name, ok := ast.Unparen(e).(*ast.Ident); ok {
					if o := s.info.Uses[name]; o != nil && o.Parent() == s.types.Scope() {
						delete(s.errors, o.Name())
					}
				}
			}
			return true
		})
	}
	return s.errors
}

func (s *source) addErrors(g *ast.GenDecl) {
	for _, spec := range g.Specs {
		v := spec.(*ast.ValueSpec)
		if len(v.Names) != len(v.Values) {
			continue
		}
		for i, name := range v.Names {
			o := s.info.Defs[name]
			if o != nil && !o.Exported() && isError(o.Type()) && s.makesError(v.Values[i]) {
				s.errors[name.Name] = true
			}
		}
	}
}

func (s *source) makesError(e ast.Expr) bool {
	call, ok := ast.Unparen(e).(*ast.CallExpr)
	if !ok {
		return false
	}
	t := &translator{src: s, order: newOrder()}
	fn, _ := t.function(call.Fun)
	if fn == nil || errorMaker(fn) == nil {
		return false
	}
	for _, a := range call.Args {
		if s.info.Types[a].Value == nil {
			return false
		}
	}
	return errorMaker(fn)(t, call) == nil
}

func changedBy(n ast.Node) []ast.Expr {
	switch n := n.(type) {
	case *ast.AssignStmt:
		return n.Lhs
	case *ast.RangeStmt:
		return []ast.Expr{n.Key, n.Value}
	case *ast.UnaryExpr:
		if n.Op == token.AND {
			return []ast.Expr{n.X}
		}
	}
	return nil
}

func (l layout) givesErrors() bool {
	for _, leaf := range l.leaves {
		if leaf.kind == errorLeaf {
			return true
		}
	}
	return false
}
