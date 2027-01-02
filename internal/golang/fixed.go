package golang

import (
	"fmt"
	"go/ast"
	"go/types"
	"path/filepath"
	"slices"
)

var onlyReading = map[string]bool{
	"slices.BinarySearch": true, "slices.Clone": true, "slices.Compare": true, "slices.Concat": true, "slices.Index": true,
	"slices.IsSorted": true, "slices.Max": true, "slices.Min": true, "slices.Repeat": true, "strings.Join": true,
}

func (s *source) fixed(o *types.Var) (first ast.Expr, why string) {
	if o.Exported() {
		return nil, "exported, so any package can write it"
	}
	if s.owner(o.Pkg()) != s {
		return nil, "in another package"
	}
	first = s.firstValue(o)
	list, listed := o.Type().Underlying().(*types.Slice)
	switch {
	case isError(o.Type()) && (first == nil || s.madeBy(first) == nil):
		return nil, "its first value isn't an error made of constants"
	case isError(o.Type()):
	case !s.layoutOf(o.Type()).known || shares(o.Type()) && (!listed || shares(list.Elem())):
		return nil, "of type " + s.typeName(o.Type())
	case first == nil || !s.writtenOut(first):
		return nil, "its first value isn't written out with constants"
	}
	var files []ast.Node
	for _, f := range s.syntax {
		files = append(files, f)
	}
	return first, s.kept(o, files)
}

func (s *source) firstValue(o *types.Var) ast.Expr {
	for _, i := range s.info.InitOrder {
		if len(i.Lhs) == 1 && i.Lhs[0] == o {
			return i.Rhs
		}
	}
	return nil
}

func (s *source) writtenOut(e ast.Expr) bool {
	if s.info.Types[e].Value != nil {
		return true
	}
	list, ok := ast.Unparen(e).(*ast.CompositeLit)
	return ok && !slices.ContainsFunc(list.Elts, func(e ast.Expr) bool {
		if pair, keyed := e.(*ast.KeyValueExpr); keyed {
			e = pair.Value
		}
		return !s.writtenOut(e)
	})
}

func (s *source) kept(o types.Object, within []ast.Node) string {
	if why, known := s.keeps[o]; known {
		return why
	}
	if s.keeps == nil {
		s.keeps = map[types.Object]string{}
	}
	s.keeps[o] = "a function that calls itself is given it"
	why := ""
	for _, n := range within {
		var above []ast.Node
		ast.Inspect(n, func(n ast.Node) bool {
			if n == nil {
				above = above[:len(above)-1]
				return true
			}
			above = append(above, n)
			if name, ok := n.(*ast.Ident); ok && why == "" && s.info.Uses[name] == o && !s.onlyRead(above) {
				at := s.place(name.Pos())
				why = fmt.Sprintf("%s:%d could change it", filepath.Base(at.File), at.Line)
			}
			return true
		})
	}
	s.keeps[o] = why
	return why
}

func (s *source) onlyRead(above []ast.Node) bool {
	e := above[len(above)-1].(ast.Expr)
	above = above[:len(above)-1]
	for {
		n := above[len(above)-1]
		switch n := n.(type) {
		case *ast.ParenExpr:
			e = n
		case *ast.SliceExpr:
			return n.X != e || isText(s.info.TypeOf(e))
		case *ast.IndexExpr:
			if n.X != e {
				return true
			}
			e = n
		case *ast.SelectorExpr:
			selection := s.info.Selections[n]
			if selection == nil || selection.Kind() == types.MethodVal && byPointer(selection) {
				return false
			}
			if selection.Kind() == types.MethodVal {
				return !shares(s.info.TypeOf(e))
			}
			e = n
		default:
			return !slices.Contains(changedBy(n), e) && (!shares(s.info.TypeOf(e)) || s.leaves(n, e))
		}
		above = above[:len(above)-1]
	}
}

func shares(t types.Type) bool {
	if isError(t) {
		return false
	}
	switch t := t.Underlying().(type) {
	case *types.Basic:
		return false
	case *types.Struct:
		for f := range t.Fields() {
			if shares(f.Type()) {
				return true
			}
		}
		return false
	case *types.Array:
		return shares(t.Elem())
	}
	return true
}

func (s *source) leaves(n ast.Node, e ast.Expr) bool {
	switch n := n.(type) {
	case *ast.RangeStmt:
		return n.X == e
	case *ast.BinaryExpr:
		return true
	case *ast.CallExpr:
		return s.takes(n, slices.Index(n.Args, e))
	}
	return false
}

func (s *source) takes(call *ast.CallExpr, i int) bool {
	if i < 0 || s.info.Types[call.Fun].IsType() {
		return false
	}
	t := &translator{src: s, order: newOrder()}
	switch t.builtin(call) {
	case "len", "cap":
		return true
	case "append":
		return i > 0 && call.Ellipsis.IsValid()
	case "copy":
		return i > 0
	case "":
	default:
		return false
	}
	if _, library := t.libraryCall(call.Fun); library != nil {
		return true
	}
	fn, _ := t.function(withoutTypes(call.Fun))
	if fn != nil && onlyReading[fn.FullName()] {
		return true
	}
	if fn == nil || fn.Signature().Variadic() || i >= fn.Signature().Params().Len() {
		return false
	}
	owner := s.owner(fn.Pkg())
	if owner == nil {
		return false
	}
	decl := owner.declared[funcKey(fn)]
	if decl == nil || decl.Body == nil {
		return false
	}
	of := owner.info.Defs[decl.Name].Type().(*types.Signature)
	return owner.kept(of.Params().At(i), []ast.Node{decl.Body}) == ""
}

func byPointer(method *types.Selection) bool {
	_, pointer := method.Obj().(*types.Func).Signature().Recv().Type().(*types.Pointer)
	return pointer
}
