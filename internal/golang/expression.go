package golang

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"math/big"

	"proctor/internal/proof"
)

const intBits = 64

var basicTypes = map[types.BasicKind]proof.Type{
	types.Bool: proof.Bool, types.UntypedBool: proof.Bool,
	types.Int: {Bits: intBits, Signed: true}, types.Uint: {Bits: intBits},
	types.Int8: {Bits: 8, Signed: true}, types.Uint8: {Bits: 8},
	types.Int16: {Bits: 16, Signed: true}, types.Uint16: {Bits: 16},
	types.Int32: {Bits: 32, Signed: true}, types.Uint32: {Bits: 32},
	types.Int64: {Bits: 64, Signed: true}, types.Uint64: {Bits: 64},
}

var integerOperators = map[token.Token]proof.Op{
	token.ADD: proof.OpAdd, token.SUB: proof.OpSub, token.MUL: proof.OpMul,
	token.AND: proof.OpAnd, token.OR: proof.OpOr, token.XOR: proof.OpXor,
}

func typeOf(t types.Type) (proof.Type, bool) {
	b, ok := t.Underlying().(*types.Basic)
	if !ok {
		return proof.Type{}, false
	}
	out, ok := basicTypes[b.Kind()]
	return out, ok
}

func zero(t proof.Type) proof.Expr { return proof.Const(t, new(big.Int)) }

func (t *translator) expr(e ast.Expr) (proof.Expr, error) {
	tv := t.src.info.Types[e]
	if tv.Value != nil {
		return t.constant(e, tv)
	}
	switch e := e.(type) {
	case *ast.ParenExpr:
		return t.expr(e.X)
	case *ast.Ident:
		v, err := t.known(e)
		return proof.Read(v), err
	case *ast.UnaryExpr:
		return t.unary(e)
	case *ast.BinaryExpr:
		if e.Op == token.LAND || e.Op == token.LOR {
			return t.shortCircuit(e)
		}
		x, err := t.expr(e.X)
		if err != nil {
			return proof.Expr{}, err
		}
		return t.binary(e.Op, e.OpPos, x, e.Y)
	case *ast.CallExpr:
		if t.src.info.Types[e.Fun].IsType() {
			return t.conversion(e, tv.Type)
		}
	}
	return proof.Expr{}, &unsupported{describeExpr(e), e.Pos()}
}

func (t *translator) constant(e ast.Expr, tv types.TypeAndValue) (proof.Expr, error) {
	ty, ok := typeOf(tv.Type)
	if !ok {
		return proof.Expr{}, &unsupported{"a value of type " + t.typeName(tv.Type), e.Pos()}
	}
	if ty.IsBool() {
		return proof.Truth(constant.BoolVal(tv.Value)), nil
	}
	n, ok := integer(tv.Value)
	if !ok {
		return proof.Expr{}, &unsupported{"a constant that isn't a whole number", e.Pos()}
	}
	return proof.Const(ty, n), nil
}

func integer(v constant.Value) (*big.Int, bool) {
	whole := constant.ToInt(v)
	if whole.Kind() != constant.Int {
		return nil, false
	}
	return new(big.Int).SetString(whole.ExactString(), 10)
}

func (t *translator) unary(e *ast.UnaryExpr) (proof.Expr, error) {
	var op proof.Op
	switch e.Op {
	case token.SUB:
		op = proof.OpNeg
	case token.XOR, token.NOT:
		op = proof.OpNot
	default:
		return proof.Expr{}, &unsupported{describeExpr(e), e.Pos()}
	}
	x, err := t.expr(e.X)
	if err != nil {
		return proof.Expr{}, err
	}
	return proof.Apply(op, x.Type, x), nil
}

func (t *translator) shortCircuit(e *ast.BinaryExpr) (proof.Expr, error) {
	x, err := t.expr(e.X)
	if err != nil {
		return proof.Expr{}, err
	}
	var y proof.Expr
	steps := t.inside(func() { y, err = t.expr(e.Y) })
	if err != nil {
		return proof.Expr{}, err
	}
	op, needed := proof.OpAnd, x
	if e.Op == token.LOR {
		op, needed = proof.OpOr, proof.Not(x)
	}
	if len(steps) == 0 {
		return proof.Apply(op, proof.Bool, x, y), nil
	}
	v := t.temporary(e.Pos(), x)
	steps = append(steps, proof.Step{Kind: proof.StepAssign, Place: t.src.place(e.OpPos), Target: v, Value: y})
	t.emit(proof.Step{Kind: proof.StepBranch, Place: t.src.place(e.OpPos), Value: needed, Then: steps})
	return proof.Read(v), nil
}

func (t *translator) binary(op token.Token, at token.Pos, x proof.Expr, right ast.Expr) (proof.Expr, error) {
	y, err := t.operand(op, right)
	if err != nil {
		return proof.Expr{}, err
	}
	switch op {
	case token.SHL, token.SHR:
		return t.shift(op, at, x, y), nil
	case token.EQL:
		return proof.Apply(proof.OpEq, proof.Bool, x, y), nil
	case token.NEQ:
		return proof.Not(proof.Apply(proof.OpEq, proof.Bool, x, y)), nil
	case token.LSS:
		return proof.Apply(proof.OpLt, proof.Bool, x, y), nil
	case token.LEQ:
		return proof.Apply(proof.OpLe, proof.Bool, x, y), nil
	case token.GTR:
		return proof.Apply(proof.OpLt, proof.Bool, y, x), nil
	case token.GEQ:
		return proof.Apply(proof.OpLe, proof.Bool, y, x), nil
	case token.QUO:
		return t.division(proof.OpDiv, at, x, y), nil
	case token.REM:
		return t.division(proof.OpRem, at, x, y), nil
	case token.AND_NOT:
		return proof.Apply(proof.OpAnd, x.Type, x, proof.Apply(proof.OpNot, y.Type, y)), nil
	}
	if known, ok := integerOperators[op]; ok {
		return proof.Apply(known, x.Type, x, y), nil
	}
	return proof.Expr{}, &unsupported{"the operator " + op.String(), at}
}

func (t *translator) operand(op token.Token, e ast.Expr) (proof.Expr, error) {
	tv := t.src.info.Types[e]
	if tv.Value == nil || op != token.SHL && op != token.SHR {
		return t.expr(e)
	}
	n, ok := integer(tv.Value)
	if !ok || !n.IsUint64() {
		return proof.Expr{}, &unsupported{"this shift count", e.Pos()}
	}
	return proof.Const(basicTypes[types.Uint64], n), nil
}

func (t *translator) division(op proof.Op, at token.Pos, x, y proof.Expr) proof.Expr {
	if y.Op != proof.OpConst || y.Number.Sign() == 0 {
		t.panicIf(at, proof.Apply(proof.OpEq, proof.Bool, y, zero(y.Type)), "integer divide by zero")
	}
	return proof.Apply(op, x.Type, x, y)
}

func (t *translator) shift(op token.Token, at token.Pos, x, count proof.Expr) proof.Expr {
	if count.Type.Signed {
		t.panicIf(at, proof.Apply(proof.OpLt, proof.Bool, count, zero(count.Type)), "negative shift amount")
	}
	kind := proof.OpShl
	if op == token.SHR {
		kind = proof.OpShr
	}
	return proof.Apply(kind, x.Type, x, count)
}

func (t *translator) conversion(e *ast.CallExpr, to types.Type) (proof.Expr, error) {
	ty, ok := typeOf(to)
	if !ok {
		return proof.Expr{}, &unsupported{"a conversion to " + t.typeName(to), e.Pos()}
	}
	x, err := t.expr(e.Args[0])
	if err != nil || x.Type == ty {
		return x, err
	}
	return proof.Apply(proof.OpConvert, ty, x), nil
}
