package smt

import (
	"fmt"
	"math/big"
	"regexp"
	"strings"

	"proctor/internal/proof"
)

var (
	valueLine  = regexp.MustCompile(`^\(([vc]\d+) (true|false|#x[0-9a-f]+|#b[01]+|\d+|\(- \d+\))\)$`)
	wholeValue = regexp.MustCompile(`^(\d+)$|^\(- (\d+)\)$`)
	literal    = regexp.MustCompile(`^#(x[0-9a-f]+|b[01]+)$`)
)

type wanted struct {
	name string
	t    proof.Type
}

func (s *script) wants(q proof.Question) ([]wanted, string, error) {
	var out []wanted
	for _, v := range q.Wanted {
		name, err := s.expr(proof.Read(v))
		if err != nil {
			return nil, "", err
		}
		out = append(out, wanted{name, v.Type})
	}
	var ask strings.Builder
	for _, m := range q.Memories {
		for at := range q.Cells {
			c := wanted{fmt.Sprintf("c%d", len(out)), item(m.Type)}
			fmt.Fprintf(&ask, "(define-fun %s () %s (%s %s))\n", c.name, s.sort(c.t), s.names[m.Name].name, s.sum(linear{plus: uint64(at)}))
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		return nil, "", nil
	}
	names := make([]string, len(out))
	for i, w := range out {
		names[i] = w.name
	}
	fmt.Fprintf(&ask, "(get-value (%s))\n", strings.Join(names, " "))
	return out, ask.String(), nil
}

func readCase(text string, list []wanted, q proof.Question) (proof.Case, error) {
	values, err := readValues(text, list)
	if err != nil {
		return proof.Case{}, err
	}
	scalars := len(q.Wanted)
	c := proof.Case{Values: values[:scalars:scalars]}
	if q.Cells > 0 {
		for i := range q.Memories {
			first := scalars + i*q.Cells
			c.Memories = append(c.Memories, proof.Memory(values[first:first+q.Cells:first+q.Cells]))
		}
	}
	return c, nil
}

func readValues(text string, list []wanted) ([]*big.Int, error) {
	unreadable := fmt.Errorf("Z3 gave values that can't be read: %q", cut(text))
	if len(list) == 0 {
		if text != "" {
			return nil, unreadable
		}
		return nil, nil
	}
	body, opened := strings.CutPrefix(text, "(")
	body, closed := strings.CutSuffix(body, ")\n")
	lines := strings.Split(body, "\n ")
	if !opened || !closed || len(lines) != len(list) {
		return nil, unreadable
	}
	out := make([]*big.Int, len(list))
	for i, v := range list {
		m := valueLine.FindStringSubmatch(lines[i])
		if m == nil || m[1] != v.name {
			return nil, unreadable
		}
		n, ok := value(m[2], v.t)
		if !ok {
			return nil, unreadable
		}
		out[i] = n
	}
	return out, nil
}

func value(text string, t proof.Type) (*big.Int, bool) {
	switch {
	case text == "true" || text == "false":
		n := new(big.Int)
		if text == "true" {
			n.SetInt64(1)
		}
		return n, t.IsBool()
	case t.IsBool():
		return nil, false
	}
	if m := wholeValue.FindStringSubmatch(text); m != nil {
		n, ok := new(big.Int).SetString(m[1]+m[2], 10)
		if m[2] != "" {
			n.Neg(n)
		}
		return n, ok && holds(t, n, n)
	}
	base, bits := 2, len(text)-2
	if text[1] == 'x' {
		base, bits = 16, bits*4
	}
	n, ok := new(big.Int).SetString(text[2:], base)
	if !ok || bits != t.Bits {
		return nil, false
	}
	return signed(n, t), true
}

func signed(n *big.Int, t proof.Type) *big.Int {
	if t.Signed && n.Bit(t.Bits-1) == 1 {
		return n.Sub(n, new(big.Int).Lsh(big.NewInt(1), uint(t.Bits)))
	}
	return n
}
