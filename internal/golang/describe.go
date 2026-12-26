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

func describeExpr(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.ParenExpr:
		return describeExpr(e.X)
	case *ast.CallExpr:
		if _, ok := ast.Unparen(e.Fun).(*ast.FuncLit); ok {
			return "a call of a function literal"
		}
		return "a call of " + oneLine(e.Fun)
	case *ast.FuncLit:
		return "a function literal"
	case *ast.CompositeLit:
		return "a composite literal"
	case *ast.SelectorExpr:
		return "the selector " + oneLine(e)
	case *ast.IndexExpr, *ast.IndexListExpr:
		return "an index expression"
	case *ast.SliceExpr:
		return "a slice expression"
	case *ast.StarExpr:
		return "a pointer read"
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

func oneLine(e ast.Expr) string { return strings.Join(strings.Fields(types.ExprString(e)), " ") }
