package smt

import (
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"

	"proctor/internal/proof"
)

const mostRounds = 2

var one = big.NewInt(1)

func size(t proof.Type) *big.Int { return new(big.Int).Lsh(one, uint(t.Bits)) }

func lowest(t proof.Type) *big.Int {
	if t.Signed {
		return new(big.Int).Neg(new(big.Int).Rsh(size(t), 1))
	}
	return new(big.Int)
}

func highest(t proof.Type) *big.Int {
	n := new(big.Int).Add(lowest(t), size(t))
	return n.Sub(n, one)
}

func holds(t proof.Type, low, high *big.Int) bool {
	return lowest(t).Cmp(low) <= 0 && high.Cmp(highest(t)) <= 0
}

func wrapped(n *big.Int, t proof.Type) *big.Int {
	return signed(new(big.Int).Mod(n, size(t)), t)
}

func plain(n *big.Int) string {
	if n.Sign() < 0 {
		return "(- " + new(big.Int).Neg(n).String() + ")"
	}
	return n.String()
}

func fits(text string, t proof.Type) string {
	return fmt.Sprintf("(<= %s %s %s)", plain(lowest(t)), text, plain(highest(t)))
}

func kept(text string, t proof.Type) string {
	return fmt.Sprintf("(let ((w %s)) (ite %s w 0))", text, fits("w", t))
}

func (s *script) declare(name string, t proof.Type) {
	fmt.Fprintf(&s.text, "(declare-const %s %s)\n", name, s.sort(t))
	if s.whole && !t.IsBool() {
		fmt.Fprintf(&s.text, "(assert %s)\n", fits(name, t))
	}
}

func fitted(text string, t proof.Type, low, high *big.Int) string {
	if holds(t, low, high) {
		return text
	}
	turns := func(over *big.Int) int64 {
		if over.Sign() <= 0 {
			return 0
		}
		n := over.Add(over, new(big.Int).Sub(size(t), one))
		if n.Div(n, size(t)); n.Cmp(big.NewInt(mostRounds)) > 0 {
			return mostRounds + 1
		}
		return n.Int64()
	}
	down, up := turns(new(big.Int).Sub(high, highest(t))), turns(new(big.Int).Sub(lowest(t), low))
	if max(down, up) > mostRounds {
		half := plain(new(big.Int).Neg(lowest(t)))
		return fmt.Sprintf("(let ((w %s)) (ite %s w (- (mod (+ w %s) %s) %s)))", text, fits("w", t), half, size(t), half)
	}
	for ; down > 0 || up > 0; down, up = down-1, up-1 {
		next := "w"
		if up > 0 {
			next = fmt.Sprintf("(ite (< w %s) (+ w %s) w)", plain(lowest(t)), size(t))
		}
		if down > 0 {
			next = fmt.Sprintf("(ite (< %s w) (- w %s) %s)", highest(t), size(t), next)
		}
		text = fmt.Sprintf("(let ((w %s)) %s)", text, next)
	}
	return text
}

func (l linear) whole(names []string) string {
	low, high := new(big.Int), new(big.Int)
	var parts []string
	add := func(text string, a, b *big.Int) {
		parts = append(parts, text)
		low.Add(low, least(a, b))
		high.Add(high, most(a, b))
	}
	for _, name := range names {
		n := big.NewInt(int64(l.times[name]))
		if n.Cmp(one) != 0 {
			name = fmt.Sprintf("(* %s %s)", plain(n), name)
		}
		add(name, new(big.Int).Mul(n, lowest(number)), new(big.Int).Mul(n, highest(number)))
	}
	if l.plus != 0 || len(parts) == 0 {
		n := big.NewInt(int64(l.plus))
		add(plain(n), n, n)
	}
	text := parts[0]
	if len(parts) > 1 {
		text = "(+ " + strings.Join(parts, " ") + ")"
	}
	return fitted(text, number, low, high)
}

func least(all ...*big.Int) *big.Int { return slices.MinFunc(all, (*big.Int).Cmp) }

func most(all ...*big.Int) *big.Int { return slices.MaxFunc(all, (*big.Int).Cmp) }

func exact(e proof.Expr) (low, high *big.Int) {
	a, b := reach(e.Args[0])
	c, d := a, b
	if len(e.Args) > 1 {
		c, d = reach(e.Args[1])
	}
	n := func() *big.Int { return new(big.Int) }
	switch e.Op {
	case proof.OpAdd:
		return n().Add(a, c), n().Add(b, d)
	case proof.OpSub:
		return n().Sub(a, d), n().Sub(b, c)
	case proof.OpNeg:
		return n().Neg(b), n().Neg(a)
	case proof.OpMul:
		corners := []*big.Int{n().Mul(a, c), n().Mul(a, d), n().Mul(b, c), n().Mul(b, d)}
		return least(corners...), most(corners...)
	}
	return a, b
}

func reach(e proof.Expr) (low, high *big.Int) {
	switch e.Op {
	case proof.OpConst:
		if e.Number != nil {
			n := wrapped(e.Number, e.Type)
			return n, n
		}
	case proof.OpAdd, proof.OpSub, proof.OpNeg, proof.OpMul, proof.OpConvert:
		if low, high = exact(e); holds(e.Type, low, high) {
			return low, high
		}
	}
	return lowest(e.Type), highest(e.Type)
}

func (s *script) arithmetic(e proof.Expr, args []string) (string, error) {
	t := e.Args[0].Type
	if t.IsBool() {
		if e.Op == proof.OpConvert {
			return args[0], nil
		}
		return "", noMeaning(e)
	}
	joined := strings.Join(args, " ")
	switch e.Op {
	case proof.OpLt:
		return "(< " + joined + ")", nil
	case proof.OpLe:
		return "(<= " + joined + ")", nil
	case proof.OpAdd, proof.OpSub, proof.OpNeg, proof.OpMul, proof.OpConvert:
		text := joined
		if name := map[proof.Op]string{proof.OpAdd: "+", proof.OpSub: "-", proof.OpNeg: "-", proof.OpMul: "*"}[e.Op]; name != "" {
			text = "(" + name + " " + joined + ")"
		}
		low, high := exact(e)
		return fitted(text, e.Type, low, high), nil
	case proof.OpNot:
		return fmt.Sprintf("(- %s %s)", plain(new(big.Int).Add(lowest(t), highest(t))), args[0]), nil
	case proof.OpDiv, proof.OpRem:
		return divided(e, args), nil
	case proof.OpAnd:
		for i, a := range e.Args {
			if low, high := reach(a); low.Cmp(high) == 0 && ones(low) {
				return fmt.Sprintf("(mod %s %s)", args[1-i], new(big.Int).Add(low, one)), nil
			}
		}
	case proof.OpShl, proof.OpShr:
		if low, high := reach(e.Args[1]); low.Cmp(high) == 0 {
			return shifted(e, args[0], low), nil
		}
	}
	return s.guess(e, args)
}

func ones(n *big.Int) bool {
	next := new(big.Int).Add(n, one)
	return n.Sign() >= 0 && new(big.Int).And(n, next).Sign() == 0
}

func divided(e proof.Expr, args []string) string {
	t := e.Type
	name, byZero := "div", plain(highest(t))
	if t.Signed {
		byZero = "(ite (<= 0 n) (- 1) 1)"
	}
	if e.Op == proof.OpRem {
		name, byZero = "mod", "n"
	}
	text := fmt.Sprintf("(ite (<= 0 n) (%s n d) (- (%s (- n) d)))", name, name)
	low, _ := reach(e.Args[0])
	if low.Sign() >= 0 {
		text = fmt.Sprintf("(%s n d)", name)
	}
	low, high := reach(e.Args[1])
	if t.Signed && e.Op == proof.OpDiv && low.Sign() < 0 {
		text = fitted(text, t, lowest(t), new(big.Int).Neg(lowest(t)))
	}
	if low.Sign() <= 0 && high.Sign() >= 0 {
		text = fmt.Sprintf("(ite (= d 0) %s %s)", byZero, text)
	}
	return fmt.Sprintf("(let ((n %s) (d %s)) %s)", args[0], args[1], text)
}

func shifted(e proof.Expr, value string, by *big.Int) string {
	t := e.Type
	by = new(big.Int).Mod(by, size(e.Args[1].Type))
	width := int64(t.Bits)
	if e.Op == proof.OpShr && t.Signed {
		width--
	}
	times := new(big.Int).Lsh(one, uint(least(by, big.NewInt(width)).Uint64()))
	if e.Op == proof.OpShr {
		return fmt.Sprintf("(div %s %s)", value, times)
	}
	low, high := reach(e.Args[0])
	return fitted(fmt.Sprintf("(* %s %s)", value, times), t, new(big.Int).Mul(low, times), new(big.Int).Mul(high, times))
}

func (s *script) guess(e proof.Expr, args []string) (string, error) {
	if s.table {
		inBits := make([]string, len(args))
		for i, a := range args {
			inBits[i] = toBits(a, e.Args[i].Type)
		}
		text, err := bits(e, inBits)
		return fromBits(text, e.Type), err
	}
	s.guessed = true
	name := s.function(fmt.Sprint(e.Op, e.Args[0].Type, e.Args[1].Type), func(name string) string {
		return fmt.Sprintf("(declare-fun %s (Int Int) Int)", name)
	})
	return kept(fmt.Sprintf("(%s %s)", name, strings.Join(args, " ")), e.Type), nil
}

type functions struct {
	names    map[string]string
	declared strings.Builder
}

func (s *script) function(key string, declared func(name string) string) string {
	name, ok := s.functions.names[key]
	if !ok {
		name = fmt.Sprintf("f%d", len(s.functions.names))
		s.functions.names[key] = name
		s.functions.declared.WriteString(declared(name) + "\n")
	}
	return name
}

func toBits(text string, t proof.Type) string { return fmt.Sprintf("((_ int2bv %d) %s)", t.Bits, text) }

func fromBits(text string, t proof.Type) string {
	return fitted("(bv2nat "+text+")", t, new(big.Int), new(big.Int).Sub(size(t), one))
}

func (s *script) count(e proof.Expr) (string, error) {
	if len(e.Args) != 4 || !e.Args[0].Type.Memory || e.Args[1].Type != number || e.Args[2].Type != number || e.Args[3].Type != item(e.Args[0].Type) || e.Type != number {
		return "", wrongTypes(e)
	}
	memory := e.Args[0]
	for memory.Op == proof.OpVar && s.memories[memory.Name].Op == proof.OpVar {
		memory = s.memories[memory.Name]
	}
	in, err := s.item(memory, "a")
	if err != nil {
		return "", err
	}
	args := make([]string, 3)
	for i, a := range e.Args[1:] {
		if args[i], err = s.expr(a); err != nil {
			return "", err
		}
	}
	if s.table {
		return "", errors.New("the items of a list that equal a value can't be counted in a table")
	}
	s.uncounted = true
	name := s.function(in, func(name string) string {
		return fmt.Sprintf("(declare-fun %s (%s %s %s) %s)", name, s.sort(number), s.sort(number), s.sort(e.Args[3].Type), s.sort(number))
	})
	text := fmt.Sprintf("(%s %s)", name, strings.Join(args, " "))
	if s.whole {
		text = kept(text, number)
	}
	return text, nil
}
