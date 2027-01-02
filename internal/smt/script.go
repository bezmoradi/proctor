package smt

import (
	"context"
	"fmt"
	"math/big"
	"slices"
	"strings"

	"proctor/internal/proof"
)

const (
	plainLogic  = "QF_BV"
	memoryLogic = "QF_UFBV"
	wholeLogic  = "ALL"
)

type script struct {
	ctx       context.Context
	head      string
	text      strings.Builder
	names     map[string]symbol
	bound     map[string]symbol
	memories  map[string]proof.Expr
	noted     map[string]bool
	reads     []read
	scalars   []symbol
	witnesses []symbol
	open      []*every
	functions *functions
	made      int
	cells     int
	around    uint64
	table     bool
	near      bool
	dropped   bool
	whole     bool
	guessed   bool
	uncounted bool
}

type symbol struct {
	name string
	t    proof.Type
	sum  *linear
}

func newScript(ctx context.Context, cells int, whole bool) *script {
	return &script{ctx: ctx, names: map[string]symbol{}, bound: map[string]symbol{}, memories: map[string]proof.Expr{}, noted: map[string]bool{},
		functions: &functions{names: map[string]string{}}, cells: cells, whole: whole}
}

var integerOps = map[proof.Op]string{
	proof.OpAdd: "bvadd", proof.OpSub: "bvsub", proof.OpMul: "bvmul", proof.OpNeg: "bvneg",
	proof.OpAnd: "bvand", proof.OpOr: "bvor", proof.OpXor: "bvxor", proof.OpNot: "bvnot",
}

var signedOps = map[proof.Op][2]string{
	proof.OpDiv: {"bvudiv", "bvsdiv"}, proof.OpRem: {"bvurem", "bvsrem"},
	proof.OpLt: {"bvult", "bvslt"}, proof.OpLe: {"bvule", "bvsle"},
}

var truthOps = map[proof.Op]string{proof.OpAnd: "and", proof.OpOr: "or", proof.OpNot: "not"}

func check(inputs, memories []proof.Variable, cells int) error {
	if cells < 0 {
		return fmt.Errorf("the question asks for %d items of each memory", cells)
	}
	for i, v := range slices.Concat(inputs, memories) {
		if v.Type.Memory != (i >= len(inputs)) {
			return fmt.Errorf("the translated function mixes up memories and single values at %s", v.Name)
		}
	}
	return nil
}

func options(work int, logic string) string {
	return fmt.Sprintf("(set-option :rlimit %d)\n(set-logic %s)\n", work, logic)
}

func (s *script) question() string { return s.head + s.functions.declared.String() + s.text.String() }

func logic(memories []proof.Variable, whole bool) string {
	switch {
	case whole:
		return wholeLogic
	case len(memories) > 0:
		return memoryLogic
	}
	return plainLogic
}

func write(ctx context.Context, q proof.Question, near bool) (*script, error) {
	if err := check(q.Inputs, q.Memories, q.Cells); err != nil {
		return nil, err
	}
	s := newScript(ctx, q.Cells, q.Whole)
	s.near = near
	names, err := s.inputs(q.Inputs)
	if err != nil {
		return nil, err
	}
	for i, v := range q.Inputs {
		s.declare(names[i], v.Type)
		s.scalars = append(s.scalars, s.names[v.Name])
	}
	memories, err := s.inputs(q.Memories)
	if err != nil {
		return nil, err
	}
	for i, m := range q.Memories {
		s.memory(memories[i], item(m.Type))
	}
	if err := s.definitions(q.Definitions); err != nil {
		return nil, err
	}
	for _, c := range q.Conditions {
		if !c.Type.IsBool() {
			return nil, wrongTypes(c)
		}
		value, err := s.write(c, assumed)
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(&s.text, "(assert %s)\n", value)
	}
	if err := s.fits(); err != nil {
		return nil, err
	}
	if err := s.instances(); err != nil {
		return nil, err
	}
	work := workLimit
	if q.Quick || s.dropped {
		work = quickLimit
	}
	if q.Brief {
		work = briefLimit
	}
	s.head = options(work, logic(q.Memories, q.Whole))
	s.text.WriteString("(check-sat)\n")
	return s, nil
}

func (s *script) inputs(list []proof.Variable) ([]string, error) {
	names := make([]string, len(list))
	for i, v := range list {
		name, err := s.add(v)
		if err != nil {
			return nil, err
		}
		names[i] = name
	}
	return names, nil
}

func (s *script) definitions(list []proof.Definition) error {
	for _, d := range list {
		if d.Value.Type != d.Variable.Type {
			return wrongTypes(d.Value)
		}
		if d.Value.Type.Memory {
			if err := s.defineMemory(d); err != nil {
				return err
			}
			continue
		}
		value, err := s.expr(d.Value)
		if err != nil {
			return err
		}
		name, err := s.add(d.Variable)
		if err != nil {
			return err
		}
		fmt.Fprintf(&s.text, "(define-fun %s () %s %s)\n", name, s.sort(d.Variable.Type), value)
		if err := s.simplify(d, name); err != nil {
			return err
		}
	}
	return nil
}

func (s *script) add(v proof.Variable) (string, error) {
	if _, taken := s.names[v.Name]; taken {
		return "", fmt.Errorf("the translated function has two variables named %s", v.Name)
	}
	name := fmt.Sprintf("v%d", len(s.names))
	s.names[v.Name] = symbol{name: name, t: v.Type}
	return name, nil
}

func (s *script) simplify(d proof.Definition, name string) error {
	if d.Variable.Type != number {
		return nil
	}
	switch d.Value.Op {
	case proof.OpConst, proof.OpVar, proof.OpAdd, proof.OpSub, proof.OpNeg:
		sum, err := s.linear(d.Value)
		if err != nil {
			return err
		}
		s.names[d.Variable.Name] = symbol{name, number, &sum}
	}
	return nil
}

func (s *script) symbol(name string) (symbol, bool) {
	if v, ok := s.bound[name]; ok {
		return v, true
	}
	v, ok := s.names[name]
	return v, ok
}

func (s *script) variable(e proof.Expr) (string, error) {
	v, ok := s.symbol(e.Name)
	if !ok || v.t != e.Type {
		return "", fmt.Errorf("the translated function reads %s, which has no value of that type", e.Name)
	}
	return v.name, nil
}

func (s *script) sort(t proof.Type) string {
	switch {
	case t.IsBool():
		return "Bool"
	case s.whole:
		return "Int"
	}
	return fmt.Sprintf("(_ BitVec %d)", t.Bits)
}

func (s *script) expr(e proof.Expr) (string, error) { return s.write(e, either) }

func (s *script) write(e proof.Expr, at side) (string, error) {
	if err := proof.Stopped(s.ctx); err != nil {
		return "", err
	}
	switch {
	case e.Type.Memory:
		return "", errMemory
	case e.Op == proof.OpConst:
		return s.constant(e.Type, e.Number)
	case e.Op == proof.OpVar:
		return s.variable(e)
	case e.Op == proof.OpItem:
		return s.read(e)
	case e.Op == proof.OpEvery:
		return s.every(e, at)
	case e.Op == proof.OpCount:
		return s.count(e)
	}
	if err := checkTypes(e); err != nil {
		return "", err
	}
	if s.whole && e.Type == number && adds(e.Op) {
		sum, err := s.combined(e)
		return s.sum(sum), err
	}
	args := make([]string, len(e.Args))
	for i, a := range e.Args {
		text, err := s.write(a, at.argument(e, i))
		if err != nil {
			return "", err
		}
		args[i] = text
	}
	call := func(name string) (string, error) {
		return "(" + name + " " + strings.Join(args, " ") + ")", nil
	}
	switch e.Op {
	case proof.OpChoose:
		return call("ite")
	case proof.OpEq:
		return call("=")
	}
	if name, ok := truthOps[e.Op]; ok && e.Args[0].Type.IsBool() {
		return call(name)
	}
	if s.whole {
		return s.arithmetic(e, args)
	}
	return bits(e, args)
}

func bits(e proof.Expr, args []string) (string, error) {
	operand := e.Args[0].Type
	call := func(name string) (string, error) {
		return "(" + name + " " + strings.Join(args, " ") + ")", nil
	}
	switch e.Op {
	case proof.OpConvert:
		return resize(args[0], operand, e.Type.Bits), nil
	case proof.OpShl, proof.OpShr:
		return shift(e, args), nil
	}
	if name, ok := integerOps[e.Op]; ok && !operand.IsBool() {
		return call(name)
	}
	if pair, ok := signedOps[e.Op]; ok && !operand.IsBool() {
		if operand.Signed {
			return call(pair[1])
		}
		return call(pair[0])
	}
	return "", noMeaning(e)
}

func noMeaning(e proof.Expr) error {
	return fmt.Errorf("the translated function uses %s in a way that has no meaning", e.Op)
}

func wrongTypes(e proof.Expr) error {
	return fmt.Errorf("the translated function uses %s with values of the wrong types", e.Op)
}

func checkTypes(e proof.Expr) error {
	types := make([]proof.Type, len(e.Args))
	for i, a := range e.Args {
		types[i] = a.Type
	}
	ok := false
	switch e.Op {
	case proof.OpConvert:
		ok = len(types) == 1 && types[0].IsBool() == e.Type.IsBool()
	case proof.OpNeg, proof.OpNot:
		ok = len(types) == 1 && types[0] == e.Type
	case proof.OpChoose:
		ok = len(types) == 3 && types[0].IsBool() && types[1] == e.Type && types[2] == e.Type
	case proof.OpEq, proof.OpLt, proof.OpLe:
		ok = len(types) == 2 && types[0] == types[1] && e.Type.IsBool()
	case proof.OpShl, proof.OpShr:
		ok = len(types) == 2 && types[0] == e.Type && !e.Type.IsBool() && !types[1].IsBool()
	default:
		ok = len(types) == 2 && types[0] == e.Type && types[1] == e.Type
	}
	if !ok {
		return wrongTypes(e)
	}
	return nil
}

func (s *script) constant(t proof.Type, n *big.Int) (string, error) {
	switch {
	case n == nil:
		return "", fmt.Errorf("the translated function holds a constant without a value")
	case t.IsBool():
		return fmt.Sprint(n.Sign() != 0), nil
	case s.whole:
		return plain(wrapped(n, t)), nil
	}
	size := new(big.Int).Lsh(big.NewInt(1), uint(t.Bits))
	return fmt.Sprintf("(_ bv%s %d)", new(big.Int).Mod(n, size), t.Bits), nil
}

func resize(text string, from proof.Type, bits int) string {
	switch {
	case bits == from.Bits:
		return text
	case bits < from.Bits:
		return fmt.Sprintf("((_ extract %d 0) %s)", bits-1, text)
	case from.Signed:
		return fmt.Sprintf("((_ sign_extend %d) %s)", bits-from.Bits, text)
	}
	return fmt.Sprintf("((_ zero_extend %d) %s)", bits-from.Bits, text)
}

func shift(e proof.Expr, args []string) string {
	value, count := e.Args[0].Type, e.Args[1].Type
	wide := proof.Type{Bits: max(value.Bits, count.Bits), Signed: value.Signed}
	op := "bvshl"
	if e.Op == proof.OpShr {
		op = "bvlshr"
		if value.Signed {
			op = "bvashr"
		}
	}
	shifted := fmt.Sprintf("(%s %s %s)", op, resize(args[0], value, wide.Bits), resize(args[1], proof.Type{Bits: count.Bits}, wide.Bits))
	return resize(shifted, wide, value.Bits)
}
