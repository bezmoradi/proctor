package proof

import (
	"fmt"
	"math/big"
	"slices"
)

type Type struct {
	Bits   int
	Signed bool
	Memory bool
}

var Bool = Type{}

func (t Type) IsBool() bool { return t == Bool }

type Op string

const (
	OpConst   Op = "const"
	OpVar     Op = "var"
	OpAdd     Op = "add"
	OpSub     Op = "sub"
	OpMul     Op = "mul"
	OpDiv     Op = "div"
	OpRem     Op = "rem"
	OpNeg     Op = "neg"
	OpAnd     Op = "and"
	OpOr      Op = "or"
	OpXor     Op = "xor"
	OpNot     Op = "not"
	OpShl     Op = "shl"
	OpShr     Op = "shr"
	OpConvert Op = "convert"
	OpEq      Op = "eq"
	OpLt      Op = "lt"
	OpLe      Op = "le"
	OpChoose  Op = "choose"
	OpItem    Op = "item"
	OpPut     Op = "put"
	OpCopy    Op = "copy"
	OpFill    Op = "fill"
	OpEvery   Op = "every"
	OpCount   Op = "count"
)

type Expr struct {
	Op     Op
	Type   Type
	Name   string
	Number *big.Int
	Args   []Expr
}

type Variable struct {
	Name    string
	Type    Type
	Unnamed bool
	Nilable bool
	Within  string
	Aliases []string
}

type Unread struct {
	Name, Is string
}

type Place struct {
	File string
	Line int
	Spot int
	Site int
}

func (p Place) String() string { return fmt.Sprintf("%s:%d", p.File, p.Line) }

type StepKind string

const (
	StepAssign      StepKind = "assign"
	StepBranch      StepKind = "branch"
	StepReturn      StepKind = "return"
	StepCall        StepKind = "call"
	StepPanic       StepKind = "panic"
	StepAny         StepKind = "any"
	StepLoop        StepKind = "loop"
	StepBreak       StepKind = "break"
	StepContinue    StepKind = "continue"
	StepUnsupported StepKind = "unsupported"
	StepWatch       StepKind = "watch"
	StepWatchBranch StepKind = "watch branch"
)

type Step struct {
	Kind      StepKind
	Place     Place
	Targets   []Variable
	Values    []Expr
	Condition Expr
	Then      []Step
	Else      []Step
	Body      []Step
	Loop      *Loop
	What      string
}

type Function struct {
	Params   []Variable
	Results  []Variable
	Unread   []Unread
	Memories []Variable
	Free     Variable
	Given    []List
	Returned []List
	Steps    []Step
}

func (v Variable) answersTo(name string) bool {
	return !v.Unnamed && (v.Name == name || slices.Contains(v.Aliases, name))
}

func (f Function) outcomes() []Variable { return slices.Concat(f.Params, f.Results) }

func assumptions(params []Variable) []Expr {
	var out []Expr
	for _, p := range params {
		if i := pointerOf(p, params); i >= 0 {
			out = append(out, Either(Read(params[i]), Apply(OpEq, Bool, Read(p), Const(p.Type, new(big.Int)))))
		}
	}
	return out
}

func pointerOf(v Variable, params []Variable) int {
	if v.Within == "" {
		return -1
	}
	return slices.IndexFunc(params, func(p Variable) bool { return p.Name == v.Within })
}

func Const(t Type, n *big.Int) Expr { return Expr{Op: OpConst, Type: t, Number: n} }

func Truth(v bool) Expr {
	n := new(big.Int)
	if v {
		n.SetInt64(1)
	}
	return Const(Bool, n)
}

func Read(v Variable) Expr { return Expr{Op: OpVar, Type: v.Type, Name: v.Name} }

func Apply(op Op, t Type, args ...Expr) Expr { return Expr{Op: op, Type: t, Args: args} }

func Not(e Expr) Expr { return Apply(OpNot, Bool, e) }

func Both(a, b Expr) Expr { return Apply(OpAnd, Bool, a, b) }

func Either(a, b Expr) Expr { return Apply(OpOr, Bool, a, b) }

func zeroOf(t Type) Expr { return Const(t, new(big.Int)) }
