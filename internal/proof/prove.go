package proof

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strconv"
	"strings"
)

type Result string

const (
	Proven  Result = "PROVEN"
	Broken  Result = "BROKEN"
	Unknown Result = "UNKNOWN"
	Invalid Result = "INVALID"
)

const (
	RuleFunction = "PRF-02"
	RuleText     = "PRF-03"
	RuleNoInput  = "PRF-04"
)

type Refusal struct {
	Rule, Message string
}

func (r *Refusal) Error() string { return r.Rule + ": " + r.Message }

type Claim struct {
	Function          string
	Requires, Ensures []string
	Loops             []LoopRules
}

type Reader interface {
	Function(ctx context.Context, name string) (Function, error)
	Rule(text string) (Term, error)
}

type Question struct {
	Inputs      []Variable
	Definitions []Definition
	Conditions  []Expr
	Wanted      []Variable
	Memories    []Variable
	Cells       int
	Whole       bool
	Quick       bool
}

type Answer struct {
	Found bool
	Case
	Undecided string
}

type Table struct {
	Inputs      []Variable
	Definitions []Definition
	Wanted      []Variable
	Memories    []Variable
	Cells       int
	Whole       bool
	Cases       []Case
}

type Solver interface {
	Find(ctx context.Context, q Question) Answer
	Evaluate(ctx context.Context, t Table) ([][]*big.Int, error)
}

type Outcome struct {
	Seen
	Panic string
	Turns []Turn
}

type Runner interface {
	Run(ctx context.Context, function string, cases []Case) ([]Outcome, error)
}

type Verdict struct {
	Result Result
	Why    string
	Breaks string
	Gives  string
	Cases  int
	Input  []Input
	Rule   string
}

const notNil = "not nil"

type Input struct {
	Name, Value string
}

type rule struct {
	where, text string
	term        Term
	expr        Expr
}

type doubt struct {
	breaks, asks string
	panics       string
	reached      Expr
	rule         *rule
	broken       Expr
}

type Engine struct {
	reader  Reader
	solver  Solver
	runner  Runner
	edges   map[string][]Case
	checked map[string]bool
}

func NewEngine(reader Reader, solver Solver, runner Runner) *Engine {
	return &Engine{reader, solver, runner, map[string][]Case{}, map[string]bool{}}
}

func (e *Engine) Prove(ctx context.Context, c Claim) Verdict {
	v, err := e.prove(ctx, c)
	if r, refused := errors.AsType[*Refusal](err); refused {
		return Verdict{Result: Invalid, Why: err.Error(), Rule: r.Rule}
	}
	if err != nil {
		return Verdict{Result: Unknown, Why: err.Error()}
	}
	return v
}

func (e *Engine) prove(ctx context.Context, c Claim) (Verdict, error) {
	requires, err := parseRules("requires", c.Requires, e.reader)
	if err != nil {
		return Verdict{}, err
	}
	if len(c.Loops) > 0 {
		return Verdict{}, errors.New("rules at a loop aren't supported yet")
	}
	ensures, err := parseRules("ensures", c.Ensures, e.reader)
	if err != nil {
		return Verdict{}, err
	}
	if len(ensures) == 0 {
		return Verdict{}, &Refusal{RuleText, "ensures holds no rule"}
	}
	f, err := e.reader.Function(ctx, c.Function)
	if err != nil {
		return Verdict{}, err
	}
	if err := bindRules(requires, f.Params, f.Unread); err != nil {
		return Verdict{}, err
	}
	if err := bindRules(ensures, f.outcomes(), f.Unread); err != nil {
		return Verdict{}, err
	}
	if err := checkInputs(ctx, f, requires, e.solver); err != nil {
		return Verdict{}, err
	}
	if u := Unsupported(f.Steps); u != nil {
		return Verdict{}, fmt.Errorf("%s: %s isn't supported yet", u.Place, u.What)
	}
	p, err := walk(f)
	if err != nil {
		return Verdict{}, err
	}
	q := &inquiry{Engine: e, name: c.Function, function: f, paths: p, requires: requires, ensures: ensures}
	return q.settle(ctx)
}

func parseRules(where string, texts []string, reader Reader) ([]rule, error) {
	out := make([]rule, len(texts))
	for i, text := range texts {
		r := rule{where: fmt.Sprintf("%s[%d]", where, i), text: text}
		var err error
		if r.term, err = reader.Rule(text); err != nil {
			return nil, r.refusal(err)
		}
		out[i] = r
	}
	return out, nil
}

func bindRules(rules []rule, names []Variable, unread []Unread) error {
	for i := range rules {
		var err error
		if rules[i].expr, err = bindRule(rules[i].term, scope{names, unread}); err != nil {
			return rules[i].refusal(err)
		}
	}
	return nil
}

func (r rule) refusal(err error) error {
	return &Refusal{RuleText, fmt.Sprintf("%s %q: %v", r.where, r.text, err)}
}

func conditions(rules []rule) []Expr {
	out := make([]Expr, len(rules))
	for i, r := range rules {
		out[i] = r.expr
	}
	return out
}

func checkInputs(ctx context.Context, f Function, requires []rule, solver Solver) error {
	if len(requires) == 0 {
		return nil
	}
	a := solver.Find(ctx, Question{Inputs: f.Params, Conditions: slices.Concat(assumptions(f.Params), conditions(requires))})
	if a.Undecided != "" {
		return fmt.Errorf("whether an input meets requires: %s", a.Undecided)
	}
	if a.Found {
		return nil
	}
	for _, c := range chooseCases(f, requires) {
		met, err := allHold(requires, named(f.Params, c.Values))
		if err != nil {
			return err
		}
		if met {
			return fmt.Errorf("Z3 found no input that meets requires, but by exact arithmetic one does: %s; %s", given(f.Params, c.Values), ourMistake)
		}
	}
	return &Refusal{RuleNoInput, "no input meets requires, so any rule would hold; correct requires"}
}

func given(params []Variable, values []*big.Int) string {
	told := allShown(params, values)
	if len(told) == 0 {
		return "a call without parameters"
	}
	return strings.Join(told, ", ")
}

func allShown(params []Variable, values []*big.Int) []string {
	var out []string
	for _, in := range inputOf(params, values) {
		out = append(out, in.String())
	}
	return out
}

func inputOf(params []Variable, values []*big.Int) []Input {
	var out []Input
	for i, p := range params {
		if at := pointerOf(p, params); at < 0 || values[at].Sign() != 0 {
			out = append(out, Input{p.Name, valueText(p, values[i])})
		}
	}
	return out
}

func (in Input) String() string {
	if in.Value == notNil {
		return in.Name + " != nil"
	}
	return in.Name + " = " + in.Value
}

func valueText(v Variable, n *big.Int) string {
	switch {
	case v.Nilable && n.Sign() == 0:
		return "nil"
	case v.Nilable:
		return notNil
	case v.Type.IsBool():
		return strconv.FormatBool(n.Sign() != 0)
	}
	return n.String()
}
