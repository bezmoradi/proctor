package language

import (
	"context"
	"encoding/json"
	"fmt"

	"proctor/internal/proof"
)

const (
	mostParts   = 100_000
	mostSeen    = 1_000_000
	translateOp = "translate"
	runOp       = "run"
	formBroken  = "driver %s: its answer to %s breaks the form: %w"
)

type Call func(ctx context.Context, op string, args any) (json.RawMessage, error)

type Program struct {
	name, root string
	call       Call
	functions  map[string]Translation
}

type Translation struct {
	proof.Function
	Assumes string
}

func NewProgram(name, root string, call Call) *Program {
	return &Program{name: name, root: root, call: call, functions: map[string]Translation{}}
}

func (p *Program) Function(ctx context.Context, name string) (Translation, error) {
	if f, ok := p.functions[name]; ok {
		return f, nil
	}
	fact, err := p.call(ctx, translateOp, translateArgs{Root: p.root, Function: name})
	if err != nil {
		return Translation{}, err
	}
	var answer translation
	if err := decode(fact, mostParts, &answer); err != nil {
		return Translation{}, fmt.Errorf(formBroken, p.name, translateOp, err)
	}
	if (answer.Function == nil) == (answer.Missing == nil) || answer.Missing != nil && *answer.Missing == "" {
		return Translation{}, fmt.Errorf("driver %s: its answer to %s breaks the form: it needs exactly one of function, and missing, which says why no such function exists", p.name, translateOp)
	}
	if answer.Missing != nil {
		return Translation{}, &proof.Refusal{Rule: proof.RuleFunction, Message: fmt.Sprintf("driver %s finds no function %s: %s", p.name, name, *answer.Missing)}
	}
	f, err := read(answer.Function)
	if err != nil {
		return Translation{}, fmt.Errorf(formBroken, p.name, translateOp, err)
	}
	f.By = "driver " + p.name
	t := Translation{Function: f, Assumes: answer.Function.Assumes}
	p.functions[name] = t
	return t, nil
}

func (p *Program) Run(ctx context.Context, name string, cases []proof.Case) ([]proof.Outcome, error) {
	f, err := p.Function(ctx, name)
	if err != nil {
		return nil, err
	}
	fact, err := p.call(ctx, runOp, runArgs{Root: p.root, Function: name, Cases: each(cases, writeCase)})
	if err != nil {
		return nil, err
	}
	var answer ran
	if err := decode(fact, mostSeen, &answer); err != nil {
		return nil, fmt.Errorf(formBroken, p.name, runOp, err)
	}
	out, err := readOutcomes(f.Function, cases, answer.Outcomes)
	if err != nil {
		return nil, fmt.Errorf(formBroken, p.name, runOp, err)
	}
	return out, nil
}
