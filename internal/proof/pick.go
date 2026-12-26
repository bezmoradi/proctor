package proof

import (
	"errors"
	"fmt"
	"math/big"
	"slices"
)

type picker func(least, most *big.Int) *big.Int

type pick struct {
	target string
	number *big.Int
	open   bool
}

func leastPick(least, _ *big.Int) *big.Int { return least }

func growing(step int64) picker {
	return func(least, most *big.Int) *big.Int {
		by := big.NewInt(step)
		n := new(big.Int).Lsh(plus(least, -1), 1)
		if n.Cmp(least) < 0 {
			n = least
		}
		n = new(big.Int).Div(plus(n, step-1), by)
		return smaller(n.Mul(n, by), most)
	}
}

func roomyPick(least, most *big.Int) *big.Int {
	return smaller(plus(raised(least, 1), 8), most)
}

func widestPick(least, most *big.Int) *big.Int {
	return smaller(plus(raised(least, 2), 64), most)
}

func raised(least *big.Int, times int64) *big.Int {
	if least.Sign() < 0 {
		return least
	}
	return new(big.Int).Mul(least, big.NewInt(times+1))
}

func shownPick(n *big.Int) picker {
	return func(least, most *big.Int) *big.Int {
		if n.Cmp(least) < 0 || n.Cmp(most) > 0 {
			return least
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

func (r *exactRun) any(s Step, env environment) error {
	if len(s.Targets) != 1 || len(s.Values) != 2 {
		return flawed("the translated function lets another number of values than one be any")
	}
	ends, err := r.values(s.Values, env)
	if err != nil {
		return err
	}
	least, most := ends[0].number, ends[1].number
	switch {
	case least == nil || most == nil:
		return flawed("the translated function lets a memory be any")
	case least.Cmp(most) > 0 && r.by != "":
		return undefinedAs(ofNone)
	case least.Cmp(most) > 0:
		return errors.New("the translated function needs more memory than a program can have")
	case least.Cmp(big.NewInt(int64(r.left))) > 0:
		return errTooLarge
	}
	n := r.picker(least, most)
	r.picks = append(r.picks, pick{s.Targets[0].Name, n, least.Cmp(most) < 0})
	env[s.Targets[0].Name] = exactValue{number: n}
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
