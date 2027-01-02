package proof

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strconv"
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
	Function                   string
	Requires, Ensures, Refuses []string
	Loops                      []LoopRules
	Beside                     []string
	Required                   map[string][][]string
	PastPanics, Another        bool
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
	Brief       bool
}

type Answer struct {
	Found bool
	Case
	Undecided string
	Work      int64
	Hung      bool
	Scarce    bool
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
	Evaluate(ctx context.Context, t Table) (rows [][]*big.Int, work int64, err error)
}

type Outcome struct {
	Seen
	Panic   string
	Turns   []Turn
	Watched []Watch
}

type Runner interface {
	Run(ctx context.Context, function string, cases []Case) ([]Outcome, error)
}

type Verdict struct {
	Result  Result
	Why     string
	Breaks  string
	Gives   string
	Cases   int
	Input   []Input
	Rule    string
	Panics  bool
	Unbuilt bool
	Scarce  bool
	Trusts  []string
	Notes   []string
	Another *Another
}

type Unbuilt struct{ Err error }

func (u Unbuilt) Error() string { return u.Err.Error() }

func (u Unbuilt) Unwrap() error { return u.Err }

const notNil = "not nil"

type Input struct {
	Name, Value string
}

type rule struct {
	where, text string
	term        Term
	expr        Expr
	accesses    []access
	overflow    bool
}

type doubt struct {
	breaks, asks string
	panics       string
	reached      Expr
	rule         *rule
	access       *access
	broken       Expr
	bound        []Variable
	split        bool
}

type Engine struct {
	reader  Reader
	solver  Solver
	runner  Runner
	meter   *meter
	edges   map[string][]Case
	checked map[string]bool
	doing   string
}

func NewEngine(reader Reader, solver Solver, runner Runner) *Engine {
	return &Engine{reader: reader, solver: solver, runner: runner, edges: map[string][]Case{}, checked: map[string]bool{}}
}

func (e *Engine) Prove(ctx context.Context, c Claim) Verdict {
	v := e.judge(ctx, c)
	v.Scarce = e.meter.scarce
	return v
}

func (e *Engine) judge(ctx context.Context, c Claim) Verdict {
	limited := e.startMeter(ctx)
	defer e.meter.end()
	e.doing = "translating the function"
	q, v, err := e.prove(limited, c)
	if r, refused := errors.AsType[*Refusal](err); refused {
		return Verdict{Result: Invalid, Why: err.Error(), Rule: r.Rule}
	}
	if limited.Err() != nil && (err != nil || v.Result == Proven) {
		err = e.unfinished(limited)
	}
	if err != nil {
		_, unbuilt := errors.AsType[Unbuilt](err)
		return Verdict{Result: Unknown, Why: err.Error(), Unbuilt: unbuilt && !IsScarcity(err)}
	}
	if v.Result == Proven && !c.PastPanics {
		v.Trusts = append(q.trusts(), q.mayMakeLarge(limited)...)
		if c.Another {
			v.Another = q.another(limited)
		}
		e.meter.allowNotes(q.settled)
		notes := q.notes(limited)
		if cause := context.Cause(limited); cause == nil || errors.Is(cause, errSolverLimit) {
			v.Notes = notes
		}
	}
	return v
}

func (e *Engine) prove(ctx context.Context, c Claim) (*inquiry, Verdict, error) {
	requires, err := parseRules("requires", c.Requires, e.reader)
	if err != nil {
		return nil, Verdict{}, err
	}
	ensures, err := parseRules("ensures", c.Ensures, e.reader)
	if err != nil {
		return nil, Verdict{}, err
	}
	if len(ensures) == 0 {
		return nil, Verdict{}, &Refusal{RuleText, "ensures holds no rule"}
	}
	refuses, err := parseRules("refuses", c.Refuses, e.reader)
	if err != nil {
		return nil, Verdict{}, err
	}
	loops, err := parseLoops(c.Loops, e.reader)
	if err != nil {
		return nil, Verdict{}, err
	}
	f, err := e.meter.read(ctx, e.reader, c.Function)
	if err != nil {
		return nil, Verdict{}, err
	}
	if f, err = e.withCalls(ctx, f, c.Required); err != nil {
		return nil, Verdict{}, err
	}
	asked, err := readNoOverflow(ensures, f)
	if err != nil {
		return nil, Verdict{}, err
	}
	if f, err = f.withOverflows(asked); err != nil {
		return nil, Verdict{}, err
	}
	if err := bindRules(refuses, f.afterwards()); err != nil {
		return nil, Verdict{}, err
	}
	q, v, err := e.settle(ctx, c, f, requires, ensures, loops)
	if err == nil && v.Result == Proven && len(refuses) > 0 {
		v, err = q.refuseAll(ctx, refuses, v)
	}
	return q, v, f.blamed(err)
}

func (e *Engine) settle(ctx context.Context, c Claim, f Function, requires, ensures []rule, loops []plan) (*inquiry, Verdict, error) {
	if err := bindRules(requires, f.before()); err != nil {
		return nil, Verdict{}, err
	}
	if err := bindRules(ensures, f.afterwards()); err != nil {
		return nil, Verdict{}, err
	}
	q := &inquiry{Engine: e, name: c.Function, function: f, requires: requires, ensures: ensures, beside: c.Beside, pastPanics: c.PastPanics, stopped: func() error { return Stopped(ctx) }}
	if err := q.matchLoops(c.Loops, loops); err != nil {
		return nil, Verdict{}, err
	}
	q.followed = !f.plain() || slices.ContainsFunc(slices.Concat(requires, ensures), func(r rule) bool { return len(r.accesses) > 0 })
	if q.followed {
		v, err := q.follow(ctx)
		return q, v, err
	}
	e.doing = "looking for inputs that meet requires"
	if err := checkInputs(ctx, f, requires, e.meter); err != nil {
		return nil, Verdict{}, err
	}
	if err := q.supported(); err != nil {
		return nil, Verdict{}, err
	}
	var err error
	if q.paths, err = walk(f, following{stopped: q.stopped}); err != nil {
		return nil, Verdict{}, err
	}
	v, err := q.settle(ctx)
	return q, v, err
}

const (
	mostInRule = 1000
	mostQuoted = 120
)

func (t Term) size() int {
	n := 1
	for _, a := range t.Args {
		n += a.size()
	}
	return n
}

func readTerm(text string, reader Reader) (Term, error) {
	t, err := reader.Rule(text)
	if err != nil {
		return Term{}, err
	}
	if n := t.size(); n > mostInRule {
		return Term{}, fmt.Errorf("it holds %d names, numbers and operators, and a rule can hold %d; split it into several rules, which all have to hold", n, mostInRule)
	}
	return t, nil
}

func parseRules(where string, texts []string, reader Reader) ([]rule, error) {
	out := make([]rule, len(texts))
	for i, text := range texts {
		r := rule{where: fmt.Sprintf("%s[%d]", where, i), text: text}
		var err error
		if r.term, err = readTerm(text, reader); err != nil {
			return nil, r.refusal(err)
		}
		out[i] = r
	}
	return out, nil
}

func bindRules(rules []rule, names scope) error {
	for i := range rules {
		var err error
		names.where, rules[i].term = rules[i].where, names.settled(rules[i].term)
		if rules[i].expr, rules[i].accesses, err = bindRule(rules[i].term, names); err != nil {
			return rules[i].refusal(err)
		}
	}
	return nil
}

func (r rule) refusal(err error) error {
	text := []rune(r.text)
	if len(text) > mostQuoted {
		text = append(slices.Clip(text[:mostQuoted]), []rune(" …")...)
	}
	return &Refusal{RuleText, fmt.Sprintf("%s %q: %v", r.where, string(text), err)}
}

func conditions(rules []rule) []Expr {
	out := make([]Expr, len(rules))
	for i, r := range rules {
		out[i] = r.expr
	}
	return out
}

func checkInputs(ctx context.Context, f Function, requires []rule, solver *meter) error {
	if len(requires) == 0 {
		return nil
	}
	a := solver.Find(ctx, Question{Inputs: f.Params, Conditions: conditions(requires), Wanted: f.Params})
	if a.Undecided != "" {
		return fmt.Errorf("whether an input meets requires: %s", a.Undecided)
	}
	if a.Found {
		met, err := f.meets(requires, a.Case)
		if err == nil && !met {
			err = fmt.Errorf("Z3 found that %s meets requires, but by exact arithmetic it doesn't; %s", f.shown(a.Case), ourMistake)
		}
		return err
	}
	for _, c := range chooseCases(f, requires) {
		met, err := f.meets(requires, c)
		if err != nil {
			return err
		}
		if met {
			return fmt.Errorf("Z3 found no input that meets requires, but by exact arithmetic one does: %s; %s", f.shown(c), ourMistake)
		}
	}
	return &Refusal{RuleNoInput, "no input meets requires, so any rule would hold; correct requires"}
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
