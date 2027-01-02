package proof

import (
	"errors"
	"fmt"
)

const (
	inTranslation = "%[2]s translated the function, so correct its translation"
	inEither      = "%[2]s gave both, so correct how it translates the function, or how it runs it"
	noOutcome     = "%[2]s translated the function, so put a branch with a panic before this step"
)

const (
	noResult = "the translated function can end without a result after this step"
	noReturn = "the called function can end without a return after this step"
)

type flaw struct {
	error
	advice string
}

func (e *flaw) Unwrap() error { return e.error }

func flawed(format string, args ...any) error {
	return &flaw{error: fmt.Errorf(format, args...), advice: inTranslation}
}

func (f Function) blamed(err error) error {
	found, ok := errors.AsType[*flaw](err)
	switch {
	case !ok:
		return err
	case f.By == "":
		return fmt.Errorf("%w; %s", err, ourMistake)
	}
	return fmt.Errorf("%w; "+found.advice, err, f.By)
}

func (f Function) real() string {
	if f.By == "" {
		return "compiled function"
	}
	return "running function"
}

func unended(steps []Step, what string) error {
	err := flawed("%s", what)
	if len(steps) == 0 {
		return err
	}
	return placed(steps[len(steps)-1].Place, err)
}

func (f Function) disagree(ours, where, gets string, c Case, own, real string) error {
	if where == "" && own == real {
		where = " on a list's capacity or memory, which the results don't show"
	}
	return &flaw{error: fmt.Errorf("%s and the %s disagree%s: for %s %s %s, and the function gives %s", ours, f.real(), where, f.shown(c), gets, shortened(own), shortened(real)), advice: inEither}
}

func (f Function) unfinished(why string) error {
	return fmt.Errorf("not proven: the rules hold in Proctor's formulas, but it couldn't finish comparing the formulas with the %s, and without that they show nothing: %s", f.real(), why)
}

func tooManySteps() string {
	return fmt.Sprintf("takes more than %d steps, where every item written counts as one; let requires allow shorter lists or smaller numbers, or split the function", mostRun)
}

func (f Function) uncompared() error {
	return fmt.Errorf("no input that meets requires could be compared with the %s: each one that Proctor tried %s", f.real(), tooManySteps())
}

func (f Function) unconfirmed(c Case) error {
	return fmt.Errorf("Z3 found that %s may break a rule or panic, but Proctor can't check it: it %s", f.shown(c), tooManySteps())
}

func (f Function) unmatched(input, real string) error {
	if f.By == "" {
		return fmt.Errorf("what it gives depends on the capacity Go picks for a longer list, and for %s Proctor can't see every capacity Go picked, and none that it tried gives what the function gives: %s", input, real)
	}
	return fmt.Errorf("what it gives depends on the number of an any or room step, and for %s no number that Proctor tried gives what the function gives: %s; if none that the step allows does, correct how %s translates the function, or how it runs it", input, real, f.By)
}

func (f Function) unpromised(input string) error {
	if f.By == "" {
		return fmt.Errorf("for %s it depends on the capacity Go picks for a longer list, which Go doesn't promise, so a rule may hold today and break with another Go release; let the rules hold for every capacity that is large enough", input)
	}
	return fmt.Errorf("for %s it depends on the number of an any or room step, which nothing promises, so a rule may hold in one run and break in another; let the rules hold for every number the step allows", input)
}

func (p *plan) wrongLeft(what string) string {
	advice := "correct it there, or give decreases"
	if p.loop.Called != "" {
		advice = "correct it there"
	}
	return p.line("left, which %s gives for this loop, %s; %s", p.by, what, advice)
}
