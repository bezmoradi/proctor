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
	*script
	round, wanted, inRange string
	names, memories        []string
	table                  proof.Table
}

func (z Z3) Evaluate(ctx context.Context, t proof.Table) (rows [][]*big.Int, work int64, err error) {
	r, err := newRounds(ctx, t)
	if err != nil {
		return nil, 0, err
	}
	for i, c := range t.Cases {
		if err := r.fits(c); err != nil {
			return nil, 0, fmt.Errorf("case %d: %w", i, err)
		}
	}
	for cases := range slices.Chunk(t.Cases, max(longestScript/max(len(r.round), 1), 1)) {
		r.table.Cases = cases
		some, more, err := z.calculate(ctx, r)
		work += more
		if err != nil {
			return nil, work, err
		}
		rows = append(rows, some...)
	}
	return rows, work, nil
}

func (z Z3) calculate(ctx context.Context, r *rounds) (rows [][]*big.Int, work int64, err error) {
	most := int64(longestLine)
	for _, c := range r.table.Cases {
		packs, _ := r.packs(c)
		most += int64(total(r.types()) + total(packs) + longestLine*(1+len(packs)))
	}
	work, err = z.converse(ctx, most, func(in io.WriteCloser, out *bufio.Reader) (work int64, err error) {
		sent := make(chan error, 1)
		go func() { sent <- errors.Join(r.ask(in), in.Close()) }()
		if rows, work, err = r.read(out); err != nil {
			return work, err
		}
		return work, <-sent
	})
	return rows, work, err
}

func newRounds(ctx context.Context, t proof.Table) (*rounds, error) {
	if err := check(t.Inputs, t.Memories, t.Cells); err != nil {
		return nil, err
	}
	s := newScript(ctx, t.Cells, t.Whole)
	s.table = true
	s.head = options(workLimit, logic(t.Memories, t.Whole))
	names, err := s.inputs(t.Inputs)
	if err != nil {
		return nil, err
	}
	memories, err := s.inputs(t.Memories)
	if err != nil {
		return nil, err
	}
	if err := s.definitions(t.Definitions); err != nil {
		return nil, err
	}
	r := &rounds{script: s, names: names, memories: memories, table: t}
	ranges := []string{"(and true"}
	for _, v := range t.Wanted {
		name, err := s.expr(proof.Read(v))
		if err != nil {
			return nil, err
		}
		r.wanted += " " + s.asBits(name, v.Type)
		if t.Whole && !v.Type.IsBool() {
			ranges = append(ranges, fits(name, v.Type))
		}
	}
	r.head += s.functions.declared.String()
	r.inRange = strings.Join(ranges, " ") + ")"
	r.round = s.text.String()
	return r, nil
}

func (r *rounds) fits(c proof.Case) error {
	if len(c.Values) != len(r.table.Inputs) || len(c.Memories) != len(r.table.Memories) {
		return fmt.Errorf("it gives %d values and %d memories, not %d and %d", len(c.Values), len(c.Memories), len(r.table.Inputs), len(r.table.Memories))
	}
	for _, m := range c.Memories {
		if len(m) > r.table.Cells {
			return fmt.Errorf("a memory holds %d items, more than %d", len(m), r.table.Cells)
		}
		if slices.Contains(m, nil) {
			return errors.New("a memory holds an item without a value")
		}
	}
	return nil
}

func (r *rounds) types() []proof.Type {
	var out []proof.Type
	for _, v := range slices.Concat(r.table.Inputs, r.table.Wanted) {
		out = append(out, v.Type)
	}
	return out
}

func (r *rounds) packs(c proof.Case) (types []proof.Type, values []*big.Int) {
	for i, m := range r.table.Memories {
		if one := width(item(m.Type)); len(c.Memories[i]) > 0 {
			types, values = append(types, proof.Type{Bits: one * len(c.Memories[i])}), append(values, packed(c.Memories[i], one))
		}
	}
	return types, values
}

func total(types []proof.Type) int {
	bits := 0
	for _, t := range types {
		bits += width(t)
	}
	return bits
}

func (s *script) asBits(text string, t proof.Type) string {
	switch {
	case t.IsBool():
		return "(ite " + text + " #b1 #b0)"
	case s.whole:
		return toBits(text, t)
	}
	return text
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
		var shown, packs []string
		for k, v := range r.table.Inputs {
			value, err := r.constant(v.Type, c.Values[k])
			if err != nil {
				return err
			}
			fmt.Fprintf(out, "(define-fun %s () %s %s)\n", r.names[k], r.sort(v.Type), value)
			shown = append(shown, r.asBits(r.names[k], v.Type))
		}
		for k, m := range r.table.Memories {
			t, name := item(m.Type), r.memories[k]
			body, err := r.constant(t, new(big.Int))
			if err != nil {
				return err
			}
			if count := len(c.Memories[k]); count > 0 {
				items := "items" + name
				fmt.Fprintf(out, "(define-fun %s () (_ BitVec %d) (_ bv%s %[2]d))\n", items, width(t)*count, packed(c.Memories[k], width(t)))
				packs = append(packs, fmt.Sprintf("(simplify %s)\n", items))
				body = fmt.Sprintf("(ite %s %s %s)", r.below(count), r.unpacked(items, t, count), body)
			}
			fmt.Fprintf(out, "(define-fun %s ((a %s)) %s %s)\n", name, r.sort(number), r.sort(t), body)
		}
		fmt.Fprintf(out, "%s(simplify (concat (ite %s #b1 #b0) %s%s))\n%s(pop)\n", r.round, r.inRange, strings.Join(shown, " "), r.wanted, strings.Join(packs, ""))
	}
	fmt.Fprint(out, askWork)
	return out.Flush()
}

func packed(memory proof.Memory, one int) *big.Int {
	all, size := new(big.Int), new(big.Int).Lsh(big.NewInt(1), uint(one))
	for i, n := range memory {
		low := new(big.Int).Mod(n, size)
		all.Or(all, low.Lsh(low, uint(i*one)))
	}
	return all
}

func (s *script) below(count int) string {
	if s.whole {
		return fmt.Sprintf("(and (<= 0 a) (< a %d))", count)
	}
	return fmt.Sprintf("(bvult a %s)", address(uint64(count)))
}

func (s *script) unpacked(items string, t proof.Type, count int) string {
	one := width(t)
	bits := one * count
	at := "a"
	if s.whole {
		at = toBits(at, number)
	}
	first := resize(fmt.Sprintf("(bvmul %s %s)", at, address(uint64(one))), proof.Type{Bits: addressBits}, bits)
	item := fmt.Sprintf("((_ extract %d 0) (bvlshr %s %s))", one-1, items, first)
	switch {
	case t.IsBool():
		return "(= " + item + " #b1)"
	case s.whole:
		return fromBits(item, t)
	}
	return item
}

func (r *rounds) read(out *bufio.Reader) (rows [][]*big.Int, work int64, err error) {
	rows = make([][]*big.Int, len(r.table.Cases))
	for i, c := range r.table.Cases {
		line, err := out.ReadString('\n')
		if err != nil || line != fmt.Sprintf("case %d\n", i) {
			return nil, 0, fmt.Errorf("Z3 gave %q where the values of case %d begin", cut(line), i)
		}
		line, err = readLine(out, i)
		if err != nil {
			return nil, 0, err
		}
		values, err := unpack(line, r.types())
		if err != nil {
			return nil, 0, err
		}
		given := len(r.table.Inputs)
		if err := same(i, values[:given], c.Values); err != nil {
			return nil, 0, err
		}
		rows[i] = values[given:]
		types, sent := r.packs(c)
		for k, t := range types {
			line, err := readLine(out, i)
			if err != nil {
				return nil, 0, err
			}
			items, ok := new(big.Int), literal.MatchString(line)
			if ok {
				items, ok = value(line, t)
			}
			if !ok {
				return nil, 0, fmt.Errorf("Z3 gave items that can't be read: %q", cut(line))
			}
			if err := same(i, []*big.Int{items}, sent[k:k+1]); err != nil {
				return nil, 0, err
			}
		}
	}
	rest, err := io.ReadAll(out)
	if err != nil {
		return nil, 0, fmt.Errorf("reading Z3's values: %w", err)
	}
	said, work, err := readWork(string(rest))
	if err != nil {
		return nil, 0, err
	}
	if said != "" {
		return nil, work, fmt.Errorf("Z3 said more than the values: %q", cut(said))
	}
	return rows, work, nil
}

func readLine(out *bufio.Reader, i int) (string, error) {
	line, err := out.ReadString('\n')
	if err != nil {
		return "", fmt.Errorf("Z3 ended without the values of case %d: %q", i, cut(line))
	}
	return strings.TrimSuffix(line, "\n"), nil
}

func same(i int, read, sent []*big.Int) error {
	for k, n := range sent {
		if read[k].Cmp(n) != 0 {
			return fmt.Errorf("Z3 read %s as %s in case %d", n, read[k], i)
		}
	}
	return nil
}

func unpack(text string, types []proof.Type) ([]*big.Int, error) {
	left := total(types)
	all, ok := new(big.Int), literal.MatchString(text)
	if ok {
		all, ok = value(text, proof.Type{Bits: left + 1})
	}
	if !ok || all.BitLen() != left+1 {
		return nil, fmt.Errorf("Z3 gave values that can't be read: %q", cut(text))
	}
	out := make([]*big.Int, len(types))
	for i, t := range types {
		left -= width(t)
		mask := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), uint(width(t))), big.NewInt(1))
		out[i] = signed(mask.And(mask, new(big.Int).Rsh(all, uint(left))), t)
	}
	return out, nil
}
