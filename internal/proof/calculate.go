package proof

import (
	"fmt"
	"maps"
	"math/big"
	"strconv"
)

type amount struct {
	truth  bool
	number *big.Int
}

func amountOf(t Type, n *big.Int) amount {
	if t.IsBool() {
		return amount{truth: n.Sign() != 0}
	}
	return amount{number: n}
}

func (a amount) equals(b amount) bool {
	if a.number == nil || b.number == nil {
		return a.number == b.number && a.truth == b.truth
	}
	return a.number.Cmp(b.number) == 0
}

func (a amount) String() string {
	if a.number == nil {
		return strconv.FormatBool(a.truth)
	}
	return a.number.String()
}

func withTruths(values map[string]amount) map[string]amount {
	known := map[string]amount{"true": {truth: true}, "false": {}}
	maps.Copy(known, values)
	return known
}

func named(params []Variable, values []*big.Int) map[string]amount {
	out := map[string]amount{}
	for i, p := range params {
		if !p.Unnamed {
			out[p.Name] = amountOf(p.Type, values[i])
		}
	}
	return out
}

func allHold(rules []rule, values map[string]amount) (bool, error) {
	for _, r := range rules {
		held, err := holds(r, values)
		if err != nil || !held {
			return false, err
		}
	}
	return true, nil
}

func holds(r rule, values map[string]amount) (bool, error) {
	v, err := calculate(r.term, withTruths(values))
	if err == nil && v.number != nil {
		err = fmt.Errorf("%s is a number", r.text)
	}
	if err != nil {
		return false, fmt.Errorf("the rule %s can't be calculated: %w", r.text, err)
	}
	return v.truth, nil
}

func calculate(t Term, values map[string]amount) (amount, error) {
	if t.Number != nil {
		return amount{number: t.Number}, nil
	}
	if t.Name != "" {
		v, ok := values[t.Name]
		if !ok {
			return amount{}, fmt.Errorf("%s has no value", t.Name)
		}
		return v, nil
	}
	args := make([]amount, len(t.Args))
	numbers := 0
	for i, a := range t.Args {
		v, err := calculate(a, values)
		if err != nil {
			return amount{}, err
		}
		if v.number != nil {
			numbers++
		}
		args[i] = v
	}
	switch {
	case len(args) == 1 && numbers == 0 && t.Op == "!":
		return amount{truth: !args[0].truth}, nil
	case len(args) == 1 && numbers == 1 && t.Op == "-":
		return amount{number: new(big.Int).Neg(args[0].number)}, nil
	case len(args) == 2 && numbers == 0:
		return onTruths(t.Op, args[0].truth, args[1].truth)
	case len(args) == 2 && numbers == 2:
		return onNumbers(t.Op, args[0].number, args[1].number)
	}
	return amount{}, fmt.Errorf("%s doesn't fit its values", t.Op)
}

func onTruths(op string, a, b bool) (amount, error) {
	switch op {
	case "&&":
		return amount{truth: a && b}, nil
	case "||":
		return amount{truth: a || b}, nil
	case "==":
		return amount{truth: a == b}, nil
	case "!=":
		return amount{truth: a != b}, nil
	}
	return amount{}, fmt.Errorf("%s doesn't take truth values", op)
}

func onNumbers(op string, a, b *big.Int) (amount, error) {
	switch op {
	case "+":
		return amount{number: new(big.Int).Add(a, b)}, nil
	case "-":
		return amount{number: new(big.Int).Sub(a, b)}, nil
	case "*":
		return amount{number: new(big.Int).Mul(a, b)}, nil
	case "==":
		return amount{truth: a.Cmp(b) == 0}, nil
	case "!=":
		return amount{truth: a.Cmp(b) != 0}, nil
	case "<":
		return amount{truth: a.Cmp(b) < 0}, nil
	case "<=":
		return amount{truth: a.Cmp(b) <= 0}, nil
	case ">":
		return amount{truth: a.Cmp(b) > 0}, nil
	case ">=":
		return amount{truth: a.Cmp(b) >= 0}, nil
	}
	return amount{}, fmt.Errorf("%s doesn't take numbers", op)
}
