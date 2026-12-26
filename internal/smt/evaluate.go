package smt

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"math/big"
	"slices"
	"strings"

	"proctor/internal/proof"
)

const longestLine = 1024

type rounds struct {
	head, round string
	names       []string
	table       proof.Table
	values      []proof.Variable
	bits        int
}

func (z Z3) Evaluate(ctx context.Context, t proof.Table) ([][]*big.Int, error) {
	r, err := newRounds(t)
	if err != nil {
		return nil, err
	}
	var rows [][]*big.Int
	most := int64(len(t.Cases)+1) * int64(r.bits+longestLine)
	err = z.converse(ctx, most, func(in io.WriteCloser, out *bufio.Reader) error {
		sent := make(chan error, 1)
		go func() { sent <- errors.Join(r.ask(in), in.Close()) }()
		var err error
		if rows, err = r.read(out); err != nil {
			return err
		}
		return <-sent
	})
	return rows, err
}

func newRounds(t proof.Table) (*rounds, error) {
	if err := plain(t.Memories, t.Cells, t.Whole); err != nil {
		return nil, err
	}
	head := &script{}
	head.options(workLimit)
	s := &script{names: map[string]symbol{}}
	names, err := s.inputs(t.Inputs)
	if err != nil {
		return nil, err
	}
	if err := s.definitions(t.Definitions); err != nil {
		return nil, err
	}
	r := &rounds{names: names, table: t, values: slices.Concat(t.Inputs, t.Wanted)}
	s.text.WriteString("(simplify (concat #b1")
	for _, v := range r.values {
		name, err := s.expr(proof.Read(v))
		if err != nil {
			return nil, err
		}
		if v.Type.IsBool() {
			name = "(ite " + name + " #b1 #b0)"
		}
		s.text.WriteString(" " + name)
		r.bits += width(v.Type)
	}
	s.text.WriteString("))\n")
	r.head, r.round = head.text.String(), s.text.String()
	return r, nil
}

func width(t proof.Type) int {
	if t.IsBool() {
		return 1
	}
	return t.Bits
}

func (r *rounds) ask(in io.Writer) error {
	out := bufio.NewWriter(in)
	fmt.Fprint(out, r.head)
	for i, c := range r.table.Cases {
		fmt.Fprintf(out, "(push)\n(echo \"case %d\")\n", i)
		for k, v := range r.table.Inputs {
			value, err := constant(v.Type, c.Values[k])
			if err != nil {
				return err
			}
			fmt.Fprintf(out, "(define-fun %s () %s %s)\n", r.names[k], sort(v.Type), value)
		}
		fmt.Fprint(out, r.round, "(pop)\n")
	}
	return out.Flush()
}

func (r *rounds) read(out *bufio.Reader) ([][]*big.Int, error) {
	rows := make([][]*big.Int, len(r.table.Cases))
	for i, c := range r.table.Cases {
		line, err := out.ReadString('\n')
		if err != nil || line != fmt.Sprintf("case %d\n", i) {
			return nil, fmt.Errorf("Z3 gave %q where the values of case %d begin", cut(line), i)
		}
		if line, err = out.ReadString('\n'); err != nil {
			return nil, fmt.Errorf("Z3 ended without the values of case %d: %q", i, cut(line))
		}
		values, err := r.unpack(strings.TrimSuffix(line, "\n"))
		if err != nil {
			return nil, err
		}
		for k, n := range c.Values {
			if values[k].Cmp(n) != 0 {
				return nil, fmt.Errorf("Z3 read %s as %s in case %d", n, values[k], i)
			}
		}
		rows[i] = values[len(c.Values):]
	}
	rest, err := io.ReadAll(out)
	if err != nil {
		return nil, fmt.Errorf("reading Z3's values: %w", err)
	}
	if len(rest) > 0 {
		return nil, fmt.Errorf("Z3 said more than the values: %q", cut(string(rest)))
	}
	return rows, nil
}

func (r *rounds) unpack(text string) ([]*big.Int, error) {
	packed, ok := new(big.Int), literal.MatchString(text)
	if ok {
		packed, ok = value(text, proof.Type{Bits: r.bits + 1})
	}
	if !ok || packed.BitLen() != r.bits+1 {
		return nil, fmt.Errorf("Z3 gave values that can't be read: %q", cut(text))
	}
	out, left := make([]*big.Int, len(r.values)), r.bits
	for i, v := range r.values {
		left -= width(v.Type)
		mask := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), uint(width(v.Type))), big.NewInt(1))
		out[i] = signed(mask.And(mask, new(big.Int).Rsh(packed, uint(left))), v.Type)
	}
	return out, nil
}
