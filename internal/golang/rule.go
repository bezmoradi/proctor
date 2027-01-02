package golang

import (
	"errors"
	"fmt"
	"go/ast"
	"go/constant"
	"go/parser"
	"go/scanner"
	"go/token"
	"math/big"
	"strconv"
	"unicode/utf8"

	"proctor/internal/proof"
)

const allowedInRules = "a rule takes parameters, results, their fields and items, after(a name) in ensures, nil, whole numbers, characters, text, true, false, + - * / %, == != < <= > >=, && || !, len, every, some, sorted, count, sameItems, apart, x[i], x[a:b], parentheses and, alone in ensures, noOverflow()"

var ruleOperators = map[token.Token]bool{
	token.ADD: true, token.SUB: true, token.MUL: true, token.QUO: true, token.REM: true,
	token.EQL: true, token.NEQ: true, token.LSS: true, token.LEQ: true, token.GTR: true, token.GEQ: true,
	token.LAND: true, token.LOR: true,
}

var ruleWords = map[string]int{"len": 1, "sorted": 1, "sameItems": 2, "apart": 2, "count": 2, "every": 4, "some": 4, proof.NoOverflow: 0}

type ruleText struct {
	text string
	file *token.File
}

func (r *Reader) Rule(text string) (proof.Term, error) {
	if at, found := commentIn(text); found {
		return proof.Term{}, fmt.Errorf("character %d: a rule can't hold a comment", column(text, at))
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

func commentIn(text string) (at int, found bool) {
	file := token.NewFileSet().AddFile("", -1, len(text))
	var s scanner.Scanner
	s.Init(file, []byte(text), nil, scanner.ScanComments)
	for {
		pos, tok, _ := s.Scan()
		if tok == token.COMMENT || tok == token.EOF {
			return file.Offset(pos), tok == token.COMMENT
		}
	}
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
		if literal(&t, e) {
			return t, nil
		}
	case *ast.SelectorExpr:
		if name, ok := fieldName(e); ok {
			t.Name = name
			return t, nil
		}
		return r.field(t, e)
	case *ast.CallExpr:
		if word, ok := namedCall(e); ok {
			return r.within(word, e.Args[0], t)
		}
		if word, ok := e.Fun.(*ast.Ident); ok && !e.Ellipsis.IsValid() && takes(word.Name, len(e.Args)) {
			return r.call(t, word.Name, e.Args)
		}
	case *ast.IndexExpr:
		return r.apply(t, "index", e.X, e.Index)
	case *ast.SliceExpr:
		if !e.Slice3 {
			return r.slice(t, e)
		}
	case *ast.UnaryExpr:
		if e.Op == token.SUB || e.Op == token.NOT {
			return r.apply(t, e.Op.String(), e.X)
		}
	case *ast.BinaryExpr:
		if ruleOperators[e.Op] {
			return r.apply(t, e.Op.String(), e.X, e.Y)
		}
		return t, fmt.Errorf("character %d: %s isn't allowed; %s", column(r.text, r.file.Offset(e.OpPos)), e.Op, allowedInRules)
	}
	return t, r.refused(t)
}

func takes(word string, args int) bool {
	most, known := ruleWords[word]
	return known && args == most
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

func namedCall(e *ast.CallExpr) (word string, ok bool) {
	name, ok := e.Fun.(*ast.Ident)
	if !ok || name.Name != afterWord && name.Name != beforeWord || len(e.Args) != 1 || e.Ellipsis.IsValid() {
		return "", false
	}
	return name.Name, isPath(e.Args[0])
}

func isPath(e ast.Expr) bool {
	switch e := e.(type) {
	case *ast.Ident:
		return true
	case *ast.SelectorExpr:
		return isPath(e.X)
	case *ast.IndexExpr:
		at, ok := e.Index.(*ast.BasicLit)
		return ok && at.Kind == token.INT && isPath(e.X)
	}
	return false
}

func (r ruleText) within(word string, e ast.Expr, whole proof.Term) (proof.Term, error) {
	t, err := r.term(e)
	if err != nil {
		return t, err
	}
	var wrap func(*proof.Term)
	wrap = func(t *proof.Term) {
		t.Column = whole.Column
		if t.Name == "" {
			wrap(&t.Args[0])
			t.Text = word + "(" + t.Text + ")"
			return
		}
		t.Name = word + "(" + t.Name + ")"
		t.Text = t.Name
	}
	wrap(&t)
	t.Text = whole.Text
	return t, nil
}

func literal(t *proof.Term, e *ast.BasicLit) bool {
	switch e.Kind {
	case token.INT:
		n, ok := new(big.Int).SetString(e.Value, 0)
		t.Number = n
		return ok
	case token.CHAR:
		n, ok := integer(constant.MakeFromLiteral(e.Value, e.Kind, 0))
		t.Number = n
		return ok
	case token.STRING:
		text, err := strconv.Unquote(e.Value)
		t.Op = "text"
		for i := range len(text) {
			t.Args = append(t.Args, proof.Term{Number: big.NewInt(int64(text[i])), Text: t.Text, Column: t.Column})
		}
		return err == nil
	}
	return false
}

func (r ruleText) apply(t proof.Term, op string, args ...ast.Expr) (proof.Term, error) {
	t.Op = op
	for _, a := range args {
		arg, err := r.term(a)
		if err != nil {
			return t, err
		}
		t.Args = append(t.Args, arg)
	}
	return t, nil
}

func (r ruleText) call(t proof.Term, word string, args []ast.Expr) (proof.Term, error) {
	if word == "every" || word == "some" {
		if name, ok := args[0].(*ast.Ident); !ok || name.Name == "_" {
			at := r.file.Offset(args[0].Pos())
			return t, fmt.Errorf("character %d: %s begins with a name for the index, such as i", column(r.text, at), word)
		}
	}
	return r.apply(t, word, args...)
}

func (r ruleText) slice(t proof.Term, e *ast.SliceExpr) (proof.Term, error) {
	of, err := r.term(e.X)
	if err != nil {
		return t, err
	}
	from := proof.Term{Number: new(big.Int), Text: t.Text, Column: t.Column}
	to := proof.Term{Op: "len", Args: []proof.Term{of}, Text: t.Text, Column: t.Column}
	if e.Low != nil {
		if from, err = r.term(e.Low); err != nil {
			return t, err
		}
	}
	if e.High != nil {
		if to, err = r.term(e.High); err != nil {
			return t, err
		}
	}
	t.Op, t.Args = "slice", []proof.Term{of, from, to}
	return t, nil
}

func (r ruleText) field(t proof.Term, e *ast.SelectorExpr) (proof.Term, error) {
	name := "." + e.Sel.Name
	of := ast.Unparen(e.X)
	for {
		outer, ok := of.(*ast.SelectorExpr)
		if !ok {
			break
		}
		name, of = "."+outer.Sel.Name+name, ast.Unparen(outer.X)
	}
	item, err := r.term(of)
	if err != nil {
		return t, err
	}
	if item.Op != "index" {
		return t, r.refused(t)
	}
	t.Op, t.Args = "field", []proof.Term{item, {Name: name, Text: t.Text, Column: t.Column}}
	return t, nil
}

func (r ruleText) refused(t proof.Term) error {
	return fmt.Errorf("character %d: %s isn't allowed; %s", t.Column, t.Text, allowedInRules)
}
