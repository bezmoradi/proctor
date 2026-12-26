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
	Quick       bool
}

type Answer struct {
	Found     bool
	Values    []*big.Int
	Undecided string
}

type Table struct {
	Inputs      []Variable
	Definitions []Definition
	Wanted      []Variable
	Cases       [][]*big.Int
}

type Solver interface {
	Find(ctx context.Context, q Question) Answer
	Evaluate(ctx context.Context, t Table) ([][]*big.Int, error)
}

type Outcome struct {
	Value *big.Int
	Panic string
}

type Runner interface {
	Run(ctx context.Context, function string, cases [][]*big.Int) ([]Outcome, error)
}

type Verdict struct {
	Result Result
	Why    string
	Breaks string
	With   []string
	Gives  string
	Cases  int
	Input  []Input
	Rule   string
}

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
	edges   map[string][][]*big.Int
	checked map[string]bool
}

func NewEngine(reader Reader, solver Solver, runner Runner) *Engine {
	return &Engine{reader, solver, runner, map[string][][]*big.Int{}, map[string]bool{}}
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
	if err := bindRules(requires, f.Params); err != nil {
		return Verdict{}, err
	}
	if err := bindRules(ensures, append(slices.Clip(f.Params), f.Result)); err != nil {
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

func bindRules(rules []rule, names []Variable) error {
	for i := range rules {
		var err error
		if rules[i].expr, err = bindRule(rules[i].term, names); err != nil {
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
	a := solver.Find(ctx, Question{Inputs: f.Params, Conditions: conditions(requires)})
	if a.Undecided != "" {
		return fmt.Errorf("whether an input meets requires: %s", a.Undecided)
	}
	if a.Found {
		return nil
	}
	for _, c := range chooseCases(f, requires) {
		met, err := allHold(requires, named(f.Params, c))
		if err != nil {
			return err
		}
		if met {
			return fmt.Errorf("Z3 found no input that meets requires, but by exact arithmetic one does: %s; %s", given(f.Params, c), ourMistake)
		}
	}
	return &Refusal{RuleNoInput, "no input meets requires, so any rule would hold; correct requires"}
}

func given(params []Variable, values []*big.Int) string {
	if len(params) == 0 {
		return "a call without parameters"
	}
	return strings.Join(allShown(params, values), ", ")
}

func allShown(params []Variable, values []*big.Int) []string {
	out := make([]string, len(params))
	for i, p := range params {
		out[i] = shown(p, values[i])
	}
	return out
}

func inputOf(params []Variable, values []*big.Int) []Input {
	out := make([]Input, len(params))
	for i, p := range params {
		out[i] = Input{Name: p.Name, Value: values[i].String()}
		if p.Type.IsBool() {
			out[i].Value = strconv.FormatBool(values[i].Sign() != 0)
		}
	}
	return out
}

func shown(v Variable, n *big.Int) string {
	if v.Type.IsBool() {
		return fmt.Sprintf("%s = %t", v.Name, n.Sign() != 0)
	}
	return fmt.Sprintf("%s = %s", v.Name, n)
}
