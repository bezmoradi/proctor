package proof

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"
)

const mostCalculated = 100_000

var errTooMuch = errors.New("it reads more items than Proctor calculates for one rule")

type amount struct {
	truth   bool
	nilable bool
	number  *big.Int
	list    *listed
	item    *picked
}

type listed struct {
	text     bool
	start    *big.Int
	room     *big.Int
	fields   []Item
	truths   []bool
	items    []leaf
	length   int64
	memories []string
}

type picked struct {
	list *listed
	at   int64
	path string
}

type values struct {
	names map[string]amount
	left  *int
	reach *int64
}

type misuseError struct {
	text  string
	wrong misuse
}

func (e *misuseError) Error() string { return e.text + " " + e.wrong.is() }

func amountOf(v Variable, n *big.Int) amount {
	if v.Type.IsBool() {
		return amount{truth: n.Sign() != 0, nilable: v.Nilable}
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
	switch {
	case a.list != nil && a.list.text:
		return a.list.quoted()
	case a.list != nil && !a.truth:
		return "nil"
	case a.list != nil:
		return a.list.shownItems()
	}
	if a.number == nil {
		return strconv.FormatBool(a.truth)
	}
	return a.number.String()
}

func known(names map[string]amount) values {
	all := map[string]amount{"true": {truth: true}, "false": {}, "nil": {nilable: true}}
	maps.Copy(all, names)
	left := mostCalculated
	return values{all, &left, new(int64)}
}

func named(params []Variable, numbers []*big.Int) map[string]amount {
	out := map[string]amount{}
	for i, p := range params {
		if p.Unnamed {
			continue
		}
		for _, name := range append([]string{p.Name}, p.Aliases...) {
			out[name] = amountOf(p, numbers[i])
		}
	}
	return out
}

func (r rule) unknown(err error) error {
	return fmt.Errorf("the rule %s can't be calculated: %w", r.text, err)
}

func allHold(rules []rule, names map[string]amount) (bool, error) {
	for _, r := range rules {
		held, err := holds(r, names)
		if err != nil || !held {
			return false, err
		}
	}
	return true, nil
}

func holds(r rule, names map[string]amount) (bool, error) {
	v, err := known(names).calculate(r.term)
	if err == nil && (v.number != nil || v.nilable || v.list != nil || v.item != nil) {
		err = fmt.Errorf("%s isn't true or false", r.text)
	}
	if err != nil {
		return false, r.unknown(err)
	}
	return v.truth, nil
}

func (vs values) calculate(t Term) (amount, error) {
	if *vs.left--; *vs.left < 0 {
		return amount{}, errTooMuch
	}
	switch {
	case t.Number != nil:
		return amount{number: t.Number}, nil
	case t.Name != "":
		v, ok := vs.names[t.Name]
		if !ok {
			return amount{}, fmt.Errorf("%s has no value", t.Name)
		}
		return v, nil
	}
	switch t.Op {
	case "every", "some":
		return vs.every(t)
	case "text":
		return textAmount(t), nil
	case "field":
		return vs.field(t)
	}
	args := make([]amount, len(t.Args))
	for i, a := range t.Args {
		v, err := vs.calculate(a)
		if err != nil {
			return amount{}, err
		}
		if i == 0 && len(t.Args) == 2 && v.isTruth() && v.truth == (t.Op == "||") && (t.Op == "&&" || t.Op == "||") {
			return amount{truth: v.truth}, nil
		}
		args[i] = v
	}
	if slices.ContainsFunc(args, func(a amount) bool { return a.list != nil }) {
		return vs.onLists(t, args)
	}
	return onPlain(t, args)
}

func (a amount) isTruth() bool {
	return a.number == nil && !a.nilable && a.list == nil && a.item == nil
}

func onPlain(t Term, args []amount) (amount, error) {
	numbers, nilables := 0, 0
	for _, v := range args {
		if v.number != nil {
			numbers++
		}
		if v.nilable {
			nilables++
		}
	}
	switch {
	case nilables > 0:
		return onNil(t, args)
	case len(args) == 1 && numbers == 0 && t.Op == "!":
		return amount{truth: !args[0].truth}, nil
	case len(args) == 1 && numbers == 1 && t.Op == "-":
		return amount{number: new(big.Int).Neg(args[0].number)}, nil
	case len(args) == 2 && numbers == 0:
		return onTruths(t.Op, args[0].truth, args[1].truth)
	case len(args) == 2 && numbers == 2 && (t.Op == "/" || t.Op == "%"):
		return onDivision(t, args[0].number, args[1].number)
	case len(args) == 2 && numbers == 2:
		return onNumbers(t.Op, args[0].number, args[1].number)
	}
	return amount{}, unfit(t)
}

func unfit(t Term) error { return fmt.Errorf("%s doesn't fit its values", t.Op) }

func onNil(t Term, args []amount) (amount, error) {
	if len(args) != 2 || !args[0].nilable || !args[1].nilable || (t.Args[0].Name == "nil") == (t.Args[1].Name == "nil") {
		return amount{}, unfit(t)
	}
	return onTruths(t.Op, args[0].truth, args[1].truth)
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

func onDivision(t Term, a, b *big.Int) (amount, error) {
	switch {
	case b.Sign() == 0:
		return amount{}, &misuseError{t.Text, misuse{divisor: t.Args[1].Text}}
	case t.Op == "/":
		return amount{number: new(big.Int).Quo(a, b)}, nil
	}
	return amount{number: new(big.Int).Rem(a, b)}, nil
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

func countOf(n int64) amount { return amount{number: big.NewInt(n)} }

func textAmount(t Term) amount {
	bytes := make(Memory, len(t.Args))
	for i, a := range t.Args {
		bytes[i] = a.Number
	}
	return amount{list: textOf(bytes)}
}

func (vs values) every(t Term) (amount, error) {
	from, err := vs.calculate(t.Args[1])
	if err != nil {
		return amount{}, err
	}
	to, err := vs.calculate(t.Args[2])
	switch {
	case err != nil:
		return amount{}, err
	case from.number == nil || to.number == nil:
		return amount{}, unfit(t)
	}
	inner, out := vs, t.Op == "every"
	inner.names = maps.Clone(vs.names)
	for n := from.number; n.Cmp(to.number) < 0; n = plus(n, 1) {
		*vs.reach = max(*vs.reach, reachOf(n))
		inner.names[t.Args[0].Name] = amount{number: n}
		held, err := inner.calculate(t.Args[3])
		switch {
		case err != nil:
			return amount{}, err
		case !held.isTruth():
			return amount{}, unfit(t)
		case held.truth != (t.Op == "every"):
			out = held.truth
		}
	}
	return amount{truth: out}, nil
}

func reachOf(n *big.Int) int64 {
	if n.Sign() < 0 || n.BitLen() > 62 {
		return math.MaxInt64
	}
	return n.Int64() + 1
}

func (vs values) field(t Term) (amount, error) {
	v, err := vs.calculate(t.Args[0])
	if err != nil {
		return amount{}, err
	}
	if v.item == nil {
		return amount{}, unfit(t)
	}
	return v.item.list.pick(t, v.item.at, v.item.path+"."+strings.TrimPrefix(t.Args[1].Name, "."))
}

func (l *listed) pick(t Term, i int64, path string) (amount, error) {
	for k, f := range l.fields {
		if f.isField(path) {
			return l.at(k, i), nil
		}
	}
	if path == "" || slices.ContainsFunc(l.fields, func(f Item) bool { return f.isWithin(path) }) {
		return amount{item: &picked{l, i, path}}, nil
	}
	return amount{}, unfit(t)
}

func (l *listed) at(k int, i int64) amount {
	x := l.items[k]
	switch {
	case x.isText:
		return amount{list: textOf(x.texts[i])}
	case l.truths[k]:
		return amount{truth: x.numbers[i].Sign() != 0}
	}
	return amount{number: x.numbers[i]}
}

func (vs values) onLists(t Term, args []amount) (amount, error) {
	x := args[0].list
	switch t.Op {
	case "==", "!=":
		return onListEquality(t, args)
	case "sameItems", "apart":
		if len(args) != 2 || x == nil || args[1].list == nil {
			return amount{}, unfit(t)
		}
	}
	if x == nil {
		return amount{}, unfit(t)
	}
	if *vs.left -= int(x.length); *vs.left < 0 {
		return amount{}, errTooMuch
	}
	switch t.Op {
	case "len":
		return countOf(x.length), nil
	case "index":
		i := args[1].number
		if i == nil {
			return amount{}, unfit(t)
		}
		if i.Sign() < 0 || i.Cmp(big.NewInt(x.length)) >= 0 {
			return amount{}, &misuseError{t.Text, misuse{list: t.Args[0].Text}}
		}
		return x.pick(t, i.Int64(), "")
	case "slice":
		return x.slice(t, args[1].number, args[2].number)
	case "sorted":
		return amount{truth: slices.IsSortedFunc(x.items[0].numbers, (*big.Int).Cmp)}, nil
	case "sameItems":
		return amount{truth: sameItems(x.items[0].numbers, args[1].list.items[0].numbers)}, nil
	case "count":
		n := int64(0)
		for i := range x.length {
			if x.at(0, i).equals(args[1]) {
				n++
			}
		}
		return countOf(n), nil
	case "apart":
		return amount{truth: x.apart(args[1].list)}, nil
	}
	return amount{}, unfit(t)
}

func onListEquality(t Term, args []amount) (amount, error) {
	a, b := args[0], args[1]
	switch {
	case a.nilable && b.nilable && (a.list == nil) != (b.list == nil):
		return onNil(t, args)
	case a.list == nil || b.list == nil || !a.list.text || !b.list.text:
		return amount{}, unfit(t)
	}
	same := slices.EqualFunc(a.list.items[0].numbers, b.list.items[0].numbers, func(m, n *big.Int) bool { return m.Cmp(n) == 0 })
	return amount{truth: same == (t.Op == "==")}, nil
}

func (l *listed) slice(t Term, from, to *big.Int) (amount, error) {
	switch {
	case from == nil || to == nil:
		return amount{}, unfit(t)
	case from.Sign() < 0 || from.Cmp(to) > 0 || to.Cmp(big.NewInt(l.length)) > 0:
		return amount{}, &misuseError{t.Text, misuse{list: t.Args[0].Text}}
	}
	out := *l
	out.start, out.room = new(big.Int).Add(l.start, from), new(big.Int).Sub(to, from)
	out.length, out.items = out.room.Int64(), nil
	for _, x := range l.items {
		if x.isText {
			x.texts = x.texts[from.Int64():to.Int64()]
		} else {
			x.numbers = x.numbers[from.Int64():to.Int64()]
		}
		out.items = append(out.items, x)
	}
	return amount{list: &out}, nil
}

func sameItems(x, y Memory) bool {
	a, b := slices.SortedFunc(slices.Values(x), (*big.Int).Cmp), slices.SortedFunc(slices.Values(y), (*big.Int).Cmp)
	return slices.EqualFunc(a, b, func(m, n *big.Int) bool { return m.Cmp(n) == 0 })
}

func (l *listed) apart(other *listed) bool {
	sameMemory := func(a, b string) bool { return memoryName(a) == memoryName(b) }
	if l.room.Sign() == 0 || other.room.Sign() == 0 || !slices.EqualFunc(l.memories, other.memories, sameMemory) {
		return true
	}
	end := func(o *listed) *big.Int { return new(big.Int).Add(o.start, o.room) }
	return end(l).Cmp(other.start) <= 0 || end(other).Cmp(l.start) <= 0
}
