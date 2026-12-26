package proof

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"slices"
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
}

type Answer struct {
	Found     bool
	Values    []*big.Int
	Undecided string
}

type Solver interface {
	Find(ctx context.Context, q Question) Answer
}

type Verdict struct {
	Result Result
	Why    string
	Breaks string
	With   []string
	Gives  string
}

type rule struct {
	where, text string
	term        Term
	expr        Expr
}

type doubt struct {
	breaks, asks string
	unmet        []Expr
	returns      bool
}

func Prove(ctx context.Context, c Claim, reader Reader, solver Solver) Verdict {
	v, err := prove(ctx, c, reader, solver)
	if _, refused := errors.AsType[*Refusal](err); refused {
		return Verdict{Result: Invalid, Why: err.Error()}
	}
	if err != nil {
		return Verdict{Result: Unknown, Why: err.Error()}
	}
	return v
}

func prove(ctx context.Context, c Claim, reader Reader, solver Solver) (Verdict, error) {
	requires, err := parseRules("requires", c.Requires, reader)
	if err != nil {
		return Verdict{}, err
	}
	ensures, err := parseRules("ensures", c.Ensures, reader)
	if err != nil {
		return Verdict{}, err
	}
	if len(ensures) == 0 {
		return Verdict{}, &Refusal{RuleText, "ensures holds no rule"}
	}
	f, err := reader.Function(ctx, c.Function)
	if err != nil {
		return Verdict{}, err
	}
	if err := bindRules(requires, f.Params); err != nil {
		return Verdict{}, err
	}
	if err := bindRules(ensures, append(slices.Clip(f.Params), f.Result)); err != nil {
		return Verdict{}, err
	}
	if err := checkInputs(ctx, f, requires, solver); err != nil {
		return Verdict{}, err
	}
	if u := firstUnsupported(f.Steps); u != nil {
		return Verdict{}, fmt.Errorf("%s: %s isn't supported yet", u.Place, u.What)
	}
	p, err := walk(f)
	if err != nil {
		return Verdict{}, err
	}
	return settle(ctx, f, p, requires, ensures, solver)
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
	switch {
	case a.Undecided != "":
		return fmt.Errorf("whether an input meets requires: %s", a.Undecided)
	case !a.Found:
		return &Refusal{RuleNoInput, "no input meets requires, so any rule would hold; correct requires"}
	}
	return nil
}

func settle(ctx context.Context, f Function, p paths, requires, ensures []rule, solver Solver) (Verdict, error) {
	var doubts []doubt
	for _, x := range p.panics {
		doubts = append(doubts, doubt{breaks: fmt.Sprintf("it panics: %s, at %s", x.what, x.place), asks: fmt.Sprintf("whether it panics (%s, at %s)", x.what, x.place), unmet: []Expr{x.reached}})
	}
	if p.result.Name != "" {
		result := map[string]Expr{f.Result.Name: Read(p.result)}
		for _, v := range f.Params {
			result[v.Name] = Read(v)
		}
		for _, r := range ensures {
			held, err := resolve(r.expr, result)
			if err != nil {
				return Verdict{}, err
			}
			doubts = append(doubts, doubt{breaks: r.text, asks: fmt.Sprintf("whether %s holds", r.text), unmet: []Expr{p.returned, Not(held)}, returns: true})
		}
	}
	if len(doubts) == 0 {
		return Verdict{}, errors.New("the translated function neither returns nor panics")
	}
	var undecided error
	for _, d := range doubts {
		q := Question{Inputs: f.Params, Definitions: p.definitions, Conditions: append(conditions(requires), d.unmet...), Wanted: f.Params}
		if d.returns {
			q.Wanted = append(slices.Clip(f.Params), p.result)
		}
		a := solver.Find(ctx, q)
		switch {
		case a.Undecided != "":
			if undecided == nil {
				undecided = fmt.Errorf("%s: %s", d.asks, a.Undecided)
			}
		case a.Found:
			return broken(f, d, a.Values), nil
		}
	}
	if undecided != nil {
		return Verdict{}, undecided
	}
	return Verdict{Result: Proven}, nil
}

func broken(f Function, d doubt, values []*big.Int) Verdict {
	v := Verdict{Result: Broken, Breaks: d.breaks}
	for i, p := range f.Params {
		v.With = append(v.With, shown(p, values[i]))
	}
	if d.returns {
		v.Gives = shown(f.Result, values[len(f.Params)])
	}
	return v
}

func shown(v Variable, n *big.Int) string {
	if v.Type.IsBool() {
		return fmt.Sprintf("%s = %t", v.Name, n.Sign() != 0)
	}
	return fmt.Sprintf("%s = %s", v.Name, n)
}
