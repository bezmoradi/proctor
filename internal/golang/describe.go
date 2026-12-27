package golang

import (
	"go/ast"
	"go/token"
	"go/types"
	"strings"
)

func describeStatement(s ast.Stmt) string {
	switch s := s.(type) {
	case *ast.TypeSwitchStmt:
		return "a type switch"
	case *ast.SelectStmt:
		return "a select statement"
	case *ast.DeferStmt:
		return "a defer statement"
	case *ast.GoStmt:
		return "a go statement"
	case *ast.SendStmt:
		return "a send on a channel"
	case *ast.LabeledStmt:
		return "a label"
	case *ast.BranchStmt:
		return "a " + s.Tok.String() + " statement"
	}
	return "this statement"
}

func (t *translator) describe(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.ParenExpr:
		return t.describe(e.X)
	case *ast.CallExpr:
		return t.describeCall(e)
	case *ast.FuncLit:
		return "a function literal"
	case *ast.CompositeLit:
		return "a composite literal of type " + t.src.typeName(t.src.info.TypeOf(e))
	case *ast.SelectorExpr:
		if s := t.src.info.Selections[e]; s != nil && s.Kind() != types.FieldVal {
			return "the method value " + oneLine(e)
		}
		return "the field " + oneLine(e)
	case *ast.IndexExpr:
		return "an index into " + t.describeWhole(e.X)
	case *ast.SliceExpr:
		return "a slice of " + t.describeWhole(e.X)
	case *ast.TypeAssertExpr:
		return "a type assertion"
	case *ast.UnaryExpr:
		switch e.Op {
		case token.AND:
			if _, literal := ast.Unparen(e.X).(*ast.CompositeLit); literal {
				return "the address of a composite literal"
			}
			switch ast.Unparen(e.X).(type) {
			case *ast.IndexExpr:
				return "the address of an item"
			case *ast.SelectorExpr:
				return "the address of a field"
			}
			return "the address of a variable"
		case token.ARROW:
			return "a receive from a channel"
		}
		return "the operator " + e.Op.String() + " before a value"
	}
	return "the expression " + oneLine(e)
}

func (t *translator) describeCall(e *ast.CallExpr) string {
	fun := ast.Unparen(e.Fun)
	switch f := fun.(type) {
	case *ast.FuncLit:
		return "a call of a function literal"
	case *ast.SelectorExpr:
		if s := t.src.info.Selections[f]; s != nil && s.Kind() == types.MethodVal && types.IsInterface(s.Recv()) {
			return "a call of " + oneLine(fun) + " through an interface"
		}
	}
	fn, _ := t.function(withoutTypes(fun))
	switch {
	case fn != nil && withoutTypes(fun) != fun:
		return "a call of the generic function " + oneLine(e.Fun)
	case fn != nil || t.builtin(e) != "":
		return "a call of " + oneLine(e.Fun)
	}
	return "a call of the function value " + oneLine(e.Fun)
}

func (t *translator) describeWhole(e ast.Expr) string {
	of := t.src.info.TypeOf(e)
	kind := "a value"
	switch u := of.Underlying().(type) {
	case *types.Map:
		kind = "a map"
	case *types.Array:
		kind = "an array"
	case *types.Pointer:
		if _, array := u.Elem().Underlying().(*types.Array); array {
			kind = "an array"
		}
	}
	return kind + ", " + oneLine(e) + " of type " + t.src.typeName(of) + ","
}

func oneLine(e ast.Expr) string { return strings.Join(strings.Fields(types.ExprString(e)), " ") }

func withoutTypes(fun ast.Expr) ast.Expr {
	switch f := ast.Unparen(fun).(type) {
	case *ast.IndexExpr:
		return f.X
	case *ast.IndexListExpr:
		return f.X
	default:
		return f
	}
}
