package proof

import (
	"fmt"
	"maps"
	"math/big"
	"slices"
	"strings"
)

const maxRuleBits = 1024

type Term struct {
	Op     string
	Name   string
	Number *big.Int
	Args   []Term
	Text   string
	Column int
}

type bound struct {
	expr         Expr
	lo, hi       *big.Int
	null, orNull bool
	list         *listView
	item         *itemView
}

type scope struct {
	known    []Variable
	unread   []Unread
	lists    []List
	memories []Variable
	guards   []Expr
	bound    []Variable
	names    map[string]bound
	where    string
	met      *met
}

type met struct {
	accesses []access
	bound    int
}

type access struct {
	text    string
	wrong   misuse
	guards  []Expr
	bound   []Variable
	outside Expr
}

type misuse struct {
	list, divisor string
}

func (m misuse) is() string {
	if m.divisor != "" {
		return "divides by zero"
	}
	return "reads outside " + m.list
}

func (m misuse) isNot() string {
	if m.divisor != "" {
		return "doesn't divide by zero"
	}
	return "doesn't read outside " + m.list
}

func (m misuse) in(text, reads, divides string) string {
	if m.divisor != "" {
		return divides + " by zero in " + text
	}
	return reads + " " + text + " outside " + m.list
}

func (m misuse) guard() string {
	if m.divisor != "" {
		return m.divisor + " != 0 &&"
	}
	return "len(" + m.list + ") > 0 &&"
}

func bindRule(t Term, names scope) (Expr, []access, error) {
	return bindAs(t, names, truthKind, "a rule must be true or false")
}

func bindAs(t Term, names scope, wanted, must string) (Expr, []access, error) {
	names.met = &met{}
	b, err := bind(t, names)
	switch {
	case err != nil:
		return Expr{}, nil, err
	case b.kind() != wanted:
		return Expr{}, nil, fmt.Errorf("it is %s, but %s", b.kind(), must)
	}
	return b.expr, names.met.accesses, nil
}

func bind(t Term, names scope) (bound, error) {
	switch {
	case t.Number != nil:
		return number(t, t.Number, t.Number, func(w Type) Expr { return Const(w, t.Number) })
	case t.Name != "":
		return bindName(t, names)
	}
	if b, bindsItself, err := bindList(t, names); bindsItself || err != nil {
		return b, err
	}
	args := make([]bound, len(t.Args))
	for i, a := range t.Args {
		b, err := bind(a, names)
		if err != nil {
			return bound{}, err
		}
		if i == 0 && b.kind() == truthKind {
			names = names.behind(t.Op, b.expr)
		}
		args[i] = b
	}
	switch t.Op {
	case NoOverflow:
		return bound{}, at(t, "%s() stands alone in a rule of ensures", NoOverflow)
	case "len", "index", "slice", "sorted", "sameItems", "apart", "count":
		return bindOnLists(t, args, names)
	case "!":
		if err := want(t, args, true, "a value that is true or false"); err != nil {
			return bound{}, err
		}
		return bound{expr: Not(args[0].expr)}, nil
	case "&&", "||":
		if err := want(t, args, true, "values that are true or false"); err != nil {
			return bound{}, err
		}
		if t.Op == "&&" {
			return bound{expr: Both(args[0].expr, args[1].expr)}, nil
		}
		return bound{expr: Either(args[0].expr, args[1].expr)}, nil
	case "==", "!=", "<", "<=", ">", ">=":
		return compare(t, args, names)
	case "+", "-", "*":
		if err := want(t, args, false, "numbers"); err != nil {
			return bound{}, err
		}
		return arithmetic(t, args)
	case "/", "%":
		if err := want(t, args, false, "numbers"); err != nil {
			return bound{}, err
		}
		return divide(t, args, names)
	}
	return bound{}, at(t, "%s isn't an operator of a rule", t.Op)
}

func bindName(t Term, names scope) (bound, error) {
	if b, ok := names.names[t.Name]; ok {
		return b, nil
	}
	if holder := holderOf(t.Name); names.hides(holder) {
		return bound{}, at(t, "%s is the number that every or some counts here, so %s names nothing; give that number another name", holder, t.Name)
	}
	if l, ok := names.list(t.Name); ok {
		return names.view(l)
	}
	known := slices.Sorted(maps.Keys(names.names))
	for _, v := range names.known {
		if l, first, part := names.listOf(v.Name); part {
			if first && !l.Unnamed {
				known = append(known, l.Name)
			}
			continue
		}
		if v.Unnamed {
			continue
		}
		known = append(known, v.Name)
		if !v.answersTo(t.Name) {
			continue
		}
		if v.Nilable {
			return bound{expr: names.ruled(v, v.Within), orNull: true}, nil
		}
		if v.Type.IsBool() {
			return bound{expr: names.ruled(v, v.Within)}, nil
		}
		lo, hi := Limits(v.Type)
		return number(t, lo, hi, func(w Type) Expr { return widen(names.ruled(v, v.Within), w) })
	}
	switch t.Name {
	case "true", "false":
		return bound{expr: Truth(t.Name == "true")}, nil
	case "nil":
		return bound{expr: Truth(false), null: true}, nil
	}
	for _, u := range names.unread {
		if u.Name == t.Name {
			return bound{}, at(t, "%s is %s", t.Name, u.Is)
		}
	}
	return bound{}, at(t, "%s names nothing here; the names are %s", t.Name, strings.Join(known, ", "))
}

func compare(t Term, args []bound, names scope) (bound, error) {
	a, b := args[0], args[1]
	equality := t.Op == "==" || t.Op == "!="
	nils := []string{a.kind(), b.kind()}
	switch {
	case a.isList() || b.isList():
		return compareLists(t, a, b, names)
	case equality && (a.item != nil || b.item != nil):
		return compareItems(t, a, b, names)
	case equality && slices.Contains(nils, nilKind) && slices.Contains(nils, nilableKind):
	case slices.Contains(nils, nilKind) || slices.Contains(nils, nilableKind):
		return bound{}, at(t, "%s compares %s with %s, and a rule compares an error or a pointer only with nil, by == or !=", t.Op, nils[0], nils[1])
	case equality && a.expr.Type.IsBool() != b.expr.Type.IsBool():
		return bound{}, at(t, "%s takes two numbers or two values that are true or false, not one of each", t.Op)
	case !equality:
		if err := want(t, args, false, "numbers"); err != nil {
			return bound{}, err
		}
	}
	x, y := a.expr, b.expr
	if !x.Type.IsBool() {
		w := Type{Bits: max(x.Type.Bits, y.Type.Bits), Signed: true}
		x, y = widen(x, w), widen(y, w)
	}
	return bound{expr: related(t.Op, x, y)}, nil
}

func related(op string, x, y Expr) Expr {
	switch op {
	case "==":
		return Apply(OpEq, Bool, x, y)
	case "!=":
		return Not(Apply(OpEq, Bool, x, y))
	case "<":
		return Apply(OpLt, Bool, x, y)
	case "<=":
		return Apply(OpLe, Bool, x, y)
	case ">":
		return Apply(OpLt, Bool, y, x)
	}
	return Apply(OpLe, Bool, y, x)
}

func arithmetic(t Term, args []bound) (bound, error) {
	a := args[0]
	if len(args) == 1 {
		return exact(t, OpNeg, args, new(big.Int).Neg(a.hi), new(big.Int).Neg(a.lo))
	}
	b := args[1]
	switch t.Op {
	case "+":
		return exact(t, OpAdd, args, new(big.Int).Add(a.lo, b.lo), new(big.Int).Add(a.hi, b.hi))
	case "-":
		return exact(t, OpSub, args, new(big.Int).Sub(a.lo, b.hi), new(big.Int).Sub(a.hi, b.lo))
	}
	var lo, hi *big.Int
	for _, x := range []*big.Int{a.lo, a.hi} {
		for _, y := range []*big.Int{b.lo, b.hi} {
			p := new(big.Int).Mul(x, y)
			if lo == nil || p.Cmp(lo) < 0 {
				lo = p
			}
			if hi == nil || p.Cmp(hi) > 0 {
				hi = p
			}
		}
	}
	return exact(t, OpMul, args, lo, hi)
}

func exact(t Term, op Op, args []bound, lo, hi *big.Int) (bound, error) {
	return number(t, lo, hi, func(w Type) Expr {
		for _, a := range args {
			w.Bits = max(w.Bits, a.expr.Type.Bits)
		}
		wide := make([]Expr, len(args))
		for i, a := range args {
			wide[i] = widen(a.expr, w)
		}
		return Apply(op, w, wide...)
	})
}

func number(t Term, lo, hi *big.Int, build func(Type) Expr) (bound, error) {
	bits := max(signedBits(lo), signedBits(hi))
	if bits > maxRuleBits {
		return bound{}, at(t, "its value can need more than %d bits, the most a rule can hold", maxRuleBits)
	}
	return bound{expr: build(Type{Bits: bits, Signed: true}), lo: lo, hi: hi}, nil
}

const (
	numberKind  = "a number"
	truthKind   = "true or false"
	nilKind     = "nil"
	nilableKind = "an error or a pointer"
	listKind    = "a list"
	textKind    = "a text"
	itemKind    = "an item with fields"
)

func (b bound) kind() string {
	switch {
	case b.item != nil:
		return itemKind
	case b.list != nil && b.list.text:
		return textKind
	case b.list != nil:
		return listKind
	case b.null:
		return nilKind
	case b.orNull:
		return nilableKind
	case b.expr.Type.IsBool():
		return truthKind
	}
	return numberKind
}

func want(t Term, args []bound, truth bool, what string) error {
	wanted := numberKind
	if truth {
		wanted = truthKind
	}
	for i, a := range args {
		if a.kind() != wanted {
			return at(t.Args[i], "%s takes %s, but %s is %s", t.Op, what, t.Args[i].Text, a.kind())
		}
	}
	return nil
}

func at(t Term, format string, args ...any) error {
	return fmt.Errorf("character %d: %s", t.Column, fmt.Sprintf(format, args...))
}

func widen(e Expr, t Type) Expr {
	if e.Type == t {
		return e
	}
	return Apply(OpConvert, t, e)
}

func signedBits(n *big.Int) int {
	if n.Sign() < 0 {
		return new(big.Int).Not(n).BitLen() + 1
	}
	return n.BitLen() + 1
}

func Limits(t Type) (lo, hi *big.Int) {
	one := big.NewInt(1)
	if t.Signed {
		half := new(big.Int).Lsh(one, uint(t.Bits-1))
		return new(big.Int).Neg(half), new(big.Int).Sub(half, one)
	}
	return new(big.Int), new(big.Int).Sub(new(big.Int).Lsh(one, uint(t.Bits)), one)
}
