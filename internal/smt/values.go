package smt

import (
	"fmt"
	"math/big"
	"regexp"
	"strings"

	"proctor/internal/proof"
)

var (
	valueLine = regexp.MustCompile(`^\((v\d+) (true|false|#x[0-9a-f]+|#b[01]+)\)$`)
	literal   = regexp.MustCompile(`^#(x[0-9a-f]+|b[01]+)$`)
)

func (s *script) valuesQuestion(wanted []proof.Variable) string {
	if len(wanted) == 0 {
		return ""
	}
	names := make([]string, len(wanted))
	for i, v := range wanted {
		names[i] = s.names[v.Name].name
	}
	return "(get-value (" + strings.Join(names, " ") + "))\n"
}

func (s *script) values(text string, wanted []proof.Variable) ([]*big.Int, error) {
	unreadable := fmt.Errorf("Z3 gave values that can't be read: %q", cut(text))
	if len(wanted) == 0 {
		if text != "" {
			return nil, unreadable
		}
		return nil, nil
	}
	body, opened := strings.CutPrefix(text, "(")
	body, closed := strings.CutSuffix(body, ")\n")
	lines := strings.Split(body, "\n ")
	if !opened || !closed || len(lines) != len(wanted) {
		return nil, unreadable
	}
	out := make([]*big.Int, len(wanted))
	for i, v := range wanted {
		m := valueLine.FindStringSubmatch(lines[i])
		if m == nil || m[1] != s.names[v.Name].name {
			return nil, unreadable
		}
		n, ok := value(m[2], v.Type)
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
