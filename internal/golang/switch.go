package golang

import (
	"go/ast"
	"go/token"

	"proctor/internal/proof"
)

type switching struct {
	tag     *value
	clauses []*ast.CaseClause
}

func (t *translator) switches(s *ast.SwitchStmt) error {
	if s.Init != nil {
		if err := t.statement(s.Init); err != nil {
			return err
		}
		t.order = newOrder()
	}
	var w switching
	if s.Tag != nil {
		tag, err := t.expr(s.Tag)
		if err != nil {
			return err
		}
		if tag.to == nil && !tag.null {
			tag = t.snapshot(s.Tag.Pos(), tag)
		}
		w.tag = &tag
	}
	for _, c := range s.Body.List {
		w.clauses = append(w.clauses, c.(*ast.CaseClause))
	}
	defer t.within(t.newSwitch(s))()
	return t.clause(w, 0)
}

func (t *translator) clause(w switching, i int) error {
	for i < len(w.clauses) && w.clauses[i].List == nil {
		i++
	}
	if i == len(w.clauses) {
		for k, c := range w.clauses {
			if c.List == nil {
				t.clauseBody(w, k)
			}
		}
		return nil
	}
	c := w.clauses[i]
	met, err := t.matches(w.tag, c.List)
	if err != nil {
		return err
	}
	then := t.inside(func() { t.clauseBody(w, i) })
	other := t.inside(func() { err = t.clause(w, i+1) })
	t.emit(proof.Step{Kind: proof.StepBranch, Place: t.src.place(c.Pos()), Condition: met, Then: then, Else: other})
	return err
}

func (t *translator) clauseBody(w switching, i int) {
	body := w.clauses[i].Body
	if n := len(body); n > 0 {
		if last, ok := body[n-1].(*ast.BranchStmt); ok && last.Tok == token.FALLTHROUGH {
			t.sequence(body[:n-1], func() { t.clauseBody(w, i+1) })
			return
		}
	}
	t.block(body)
}

func (t *translator) matches(tag *value, list []ast.Expr) (proof.Expr, error) {
	t.order = newOrder()
	met, err := t.match(tag, list[0])
	for _, e := range list[1:] {
		if err != nil {
			return proof.Expr{}, err
		}
		met, err = t.lazily(token.LOR, e.Pos(), met, func() (proof.Expr, error) { return t.match(tag, e) })
	}
	return met, err
}

func (t *translator) match(tag *value, e ast.Expr) (proof.Expr, error) {
	if tag == nil {
		return t.scalar(e)
	}
	v, err := t.compared(e)
	if err != nil {
		return proof.Expr{}, err
	}
	return t.equal(*tag, v, e.Pos())
}
