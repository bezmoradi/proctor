package golang

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"math/big"
	"strings"
	"unicode/utf8"

	"proctor/internal/proof"
)

const allowedInRules = "a rule takes parameters, results, their fields, after(a field) in ensures, nil, whole numbers, true, false, + - *, == != < <= > >=, && || ! and parentheses"

var ruleOperators = map[token.Token]bool{
	token.ADD: true, token.SUB: true, token.MUL: true,
	token.EQL: true, token.NEQ: true, token.LSS: true, token.LEQ: true, token.GTR: true, token.GEQ: true,
	token.LAND: true, token.LOR: true,
}

type ruleText struct {
	text string
	file *token.File
}

func (r *Reader) Rule(text string) (proof.Term, error) {
	for _, mark := range []string{"//", "/*"} {
		if i := strings.Index(text, mark); i >= 0 {
			return proof.Term{}, fmt.Errorf("character %d: a rule can't hold a comment", column(text, i))
		}
	}
	files := token.NewFileSet()
	e, err := parser.ParseExprFrom(files, "", text, parser.SkipObjectResolution)
	if err != nil {
		if list, ok := errors.AsType[scanner.ErrorList](err); ok && len(list) > 0 {
			return proof.Term{}, fmt.Errorf("it isn't one expression in Go's syntax: %s", list[0].Msg)
		}
		return proof.Term{}, fmt.Errorf("it isn't one expression in Go's syntax: %w", err)
	}
	return ruleText{text, files.File(e.Pos())}.term(e)
}

func column(text string, offset int) int { return utf8.RuneCountInString(text[:offset]) + 1 }

func (r ruleText) term(e ast.Expr) (proof.Term, error) {
	from, to := r.file.Offset(e.Pos()), r.file.Offset(e.End())
	t := proof.Term{Text: r.text[from:to], Column: column(r.text, from)}
	switch e := e.(type) {
	case *ast.ParenExpr:
		inner, err := r.term(e.X)
		inner.Text, inner.Column = t.Text, t.Column
		return inner, err
	case *ast.Ident:
		t.Name = e.Name
		return t, nil
	case *ast.BasicLit:
		if n, ok := new(big.Int).SetString(e.Value, 0); ok && e.Kind == token.INT {
			t.Number = n
			return t, nil
		}
	case *ast.SelectorExpr:
		if name, ok := fieldName(e); ok {
			t.Name = name
			return t, nil
		}
	case *ast.CallExpr:
		if name, ok := afterCall(e); ok {
			t.Name = name
			return t, nil
		}
	case *ast.UnaryExpr:
		if e.Op == token.SUB || e.Op == token.NOT {
			return r.operation(t, e.Op, e.X)
		}
	case *ast.BinaryExpr:
		if ruleOperators[e.Op] {
			return r.operation(t, e.Op, e.X, e.Y)
		}
		return t, fmt.Errorf("character %d: %s isn't allowed; %s", column(r.text, r.file.Offset(e.OpPos)), e.Op, allowedInRules)
	}
	return t, fmt.Errorf("character %d: %s isn't allowed; %s", t.Column, t.Text, allowedInRules)
}

func fieldName(e ast.Expr) (string, bool) {
	switch e := e.(type) {
	case *ast.Ident:
		return e.Name, true
	case *ast.SelectorExpr:
		of, ok := fieldName(e.X)
		return of + "." + e.Sel.Name, ok
	}
	return "", false
}

func afterCall(e *ast.CallExpr) (string, bool) {
	if name, ok := e.Fun.(*ast.Ident); !ok || name.Name != afterWord || len(e.Args) != 1 || e.Ellipsis.IsValid() {
		return "", false
	}
	field, ok := fieldName(e.Args[0])
	return afterName(field), ok
}

func (r ruleText) operation(t proof.Term, op token.Token, args ...ast.Expr) (proof.Term, error) {
	t.Op = op.String()
	for _, a := range args {
		arg, err := r.term(a)
		if err != nil {
			return t, err
		}
		t.Args = append(t.Args, arg)
	}
	return t, nil
}
