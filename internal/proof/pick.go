package proof

import (
	"errors"
	"fmt"
	"maps"
	"math/big"
	"slices"
)

type picker func(offer) *big.Int

type pick struct {
	target string
	number *big.Int
	open   bool
}

func leastPick(o offer) *big.Int { return o.least }

func growing(step int64) picker {
	return func(o offer) *big.Int {
		by := big.NewInt(step)
		n := new(big.Int).Lsh(plus(o.least, -1), 1)
		if n.Cmp(o.least) < 0 {
			n = o.least
		}
		n = new(big.Int).Div(plus(n, step-1), by)
		return smaller(n.Mul(n, by), o.most)
	}
}

func roomyPick(o offer) *big.Int {
	return smaller(plus(raised(o.least, 1), 8), o.most)
}

func widestPick(o offer) *big.Int {
	return smaller(plus(raised(o.least, 2), 64), o.most)
}

func raised(least *big.Int, times int64) *big.Int {
	if least.Sign() < 0 {
		return least
	}
	return new(big.Int).Mul(least, big.NewInt(times+1))
}

func shownPick(n *big.Int) picker {
	return func(o offer) *big.Int {
		if n.Cmp(o.least) < 0 || n.Cmp(o.most) > 0 {
			return o.least
		}
		return n
	}
}

func smaller(a, b *big.Int) *big.Int {
	if a.Cmp(b) < 0 {
		return a
	}
	return b
}

func pickers(shown []*big.Int) []picker {
	out := []picker{leastPick, growing(1), growing(2), growing(4), growing(8), roomyPick, widestPick}
	for _, n := range shown {
		out = append(out, shownPick(n))
	}
	return out
}

func fewPickers() []picker { return []picker{growing(1), roomyPick} }

func (f followed) samePicks(o followed) bool {
	return slices.EqualFunc(f.picks, o.picks, func(a, b pick) bool { return a.number.Cmp(b.number) == 0 })
}

const (
	littleMemory = 1 << 31
	ofRoom       = "asks for room for fewer than no items, or for more than there is while its lists take little memory"
)

func (s Step) opened() (Variable, error) {
	switch {
	case len(s.Values) != 2:
	case s.Kind == StepAny && len(s.Targets) == 1:
		return s.Targets[0], nil
	case s.Kind == StepRoom && len(s.Targets) == 3:
		return s.Targets[1], nil
	}
	return Variable{}, flawed("the translated function lets another number of values than one be any")
}

func (s Step) firstFree() Expr {
	if s.Kind == StepRoom {
		return Read(s.Targets[2])
	}
	return Expr{}
}

func (s Step) ranged(free Expr) (Step, gap) {
	needed, most := s.Values[0], s.Values[1]
	below := func(a, b Expr) Expr { return Apply(OpLt, Bool, a, b) }
	if s.Kind == StepAny {
		return s, gap{below(most, needed), ofNone}
	}
	left := Apply(OpSub, address, numberOf(farthest), free)
	most = Apply(OpChoose, address, Apply(OpLe, Bool, most, left), most, left)
	s.Values = []Expr{needed, most}
	return s, gap{Either(below(needed, numberOf(0)), Both(below(most, needed), below(free, numberOf(littleMemory)))), ofRoom}
}

func (r *exactRun) any(s Step, env environment) error {
	target, err := s.opened()
	if err != nil {
		return err
	}
	limited, missing := s.ranged(s.firstFree())
	ends, err := r.values(append(slices.Clip(limited.Values), missing.when), env)
	if err != nil {
		return err
	}
	least, most := ends[0].number, ends[1].number
	switch {
	case least == nil || most == nil:
		return flawed("the translated function lets a memory be any")
	case ends[2].number.Sign() != 0:
		return undefinedAs(missing.what)
	case least.Cmp(big.NewInt(int64(r.left))) > 0:
		return errTooLarge
	}
	n := r.picker(offer{least, most, s.Place.Site, len(r.watched)})
	r.picks = append(r.picks, pick{target.Name, n, least.Cmp(most) < 0})
	if s.Kind == StepRoom {
		start, free := s.Targets[0].Name, s.Targets[2].Name
		from := env[free].number
		env[start], env[free] = exactValue{number: from}, exactValue{number: new(big.Int).Add(from, n)}
	}
	env[target.Name] = exactValue{number: n}
	return nil
}

func (s Step) sought() (target Variable, none Expr, err error) {
	if len(s.Targets) != 1 || s.Targets[0].Type != address || len(s.Values) != 1 || s.Values[0].Op != OpEvery || len(s.Values[0].Args) != 4 {
		return Variable{}, Expr{}, flawed("the translated function looks for the first of something other than places")
	}
	return s.Targets[0], s.Values[0], nil
}

func (r *exactRun) first(s Step, env environment) error {
	target, none, err := s.sought()
	if err != nil {
		return err
	}
	ends, err := r.values(none.Args[1:3], env)
	if err != nil {
		return err
	}
	inner, n := maps.Clone(env), ends[0].number
	for ; n.Cmp(ends[1].number) < 0; n = plus(n, 1) {
		inner[none.Args[0].Name] = exactValue{number: n}
		misses, err := r.value(none.Args[3], inner)
		if err != nil {
			return err
		}
		if misses.number.Sign() == 0 {
			break
		}
	}
	r.picks = append(r.picks, pick{target.Name, n, false})
	env[target.Name] = exactValue{number: n}
	return nil
}

func (f followed) open() bool {
	for _, p := range f.picks {
		if p.open {
			return true
		}
	}
	return false
}

type placedError struct {
	at  Place
	err error
}

func (e *placedError) Error() string { return fmt.Sprintf("%s: %v", e.at, e.err) }

func (e *placedError) Unwrap() error { return e.err }

func placed(at Place, err error) error {
	if _, already := errors.AsType[*placedError](err); already {
		return err
	}
	return &placedError{at, err}
}
