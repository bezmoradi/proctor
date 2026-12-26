package golang

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"math/big"
	"slices"

	"proctor/internal/proof"
)

const mostTextBytes = 1024

var (
	byteType = proof.Type{Bits: 8}
	bytes8   = layout{known: true, leaves: []leaf{{names: []string{""}, of: byteType}}}
)

type constants struct {
	at    map[string]int64
	order []string
	size  int64
}

func (t *translator) constantText(of types.Type, text string, at token.Pos) (value, error) {
	start, placed := t.texts.at[text]
	if !placed && text != "" {
		t.texts.size += int64(len(text))
		if t.texts.size > mostTextBytes {
			return value{}, t.unsupported(fmt.Sprintf("a function with more than %d bytes of constant text", mostTextBytes), at)
		}
		start = -t.texts.size
		t.texts.at[text], t.texts.order = start, append(t.texts.order, text)
	}
	if _, err := t.memory(nil, at); err != nil {
		return value{}, err
	}
	return value{of: of, text: &text, parts: []proof.Expr{numberOf(start), numberOf(int64(len(text)))}}, nil
}

func numberOf(n int64) proof.Expr { return proof.Const(number, big.NewInt(n)) }

func (t *translator) placeTexts(at proof.Place) []proof.Step {
	if len(t.texts.order) == 0 {
		return nil
	}
	bytes := t.memories[""].vars[0]
	written := proof.Read(bytes)
	for _, text := range t.texts.order {
		for i := range len(text) {
			written = proof.Apply(proof.OpPut, bytes.Type, written, numberOf(t.texts.at[text]+int64(i)), proof.Const(byteType, big.NewInt(int64(text[i]))))
		}
	}
	return []proof.Step{{Kind: proof.StepAssign, Place: at, Targets: []proof.Variable{bytes}, Values: []proof.Expr{written}}}
}

func (t *translator) compared(e ast.Expr) (value, error) {
	if tv := t.src.info.Types[e]; tv.Value != nil && isText(tv.Type) {
		text := constant.StringVal(tv.Value)
		return value{of: tv.Type, text: &text}, nil
	}
	return t.expr(e)
}

func textByte(bytes *memory, x list, i proof.Expr) proof.Expr {
	return itemAt(bytes.vars[0], proof.Apply(proof.OpAdd, number, x.start, i))
}

func sameAsConstant(bytes *memory, x value, text string) proof.Expr {
	of := listOf(x.parts)
	same := []proof.Expr{proof.Apply(proof.OpEq, proof.Bool, of.length, numberOf(int64(len(text))))}
	for i := range len(text) {
		same = append(same, proof.Apply(proof.OpEq, proof.Bool, textByte(bytes, of, numberOf(int64(i))), proof.Const(byteType, big.NewInt(int64(text[i])))))
	}
	return allOf(same)
}

func (t *translator) sameText(bytes *memory, x, y list) proof.Expr {
	i := proof.Read(t.variable("position", number))
	each := proof.Apply(proof.OpEvery, proof.Bool, i, zero(number), x.length,
		proof.Apply(proof.OpEq, proof.Bool, textByte(bytes, x, i), textByte(bytes, y, i)))
	return proof.Both(proof.Apply(proof.OpEq, proof.Bool, x.length, y.length), each)
}

func (t *translator) places(l layout, from ...int) []place {
	out := make([]place, len(l.leaves))
	for i, leaf := range l.leaves {
		out[i] = place{path: slices.Concat(from, leaf.path), kind: leaf.kind}
	}
	for _, f := range l.lists {
		for i := f.first; i < f.end(); i++ {
			out[i].group = t.memories[f.key()].group
		}
	}
	return out
}

func (t *translator) listPlaces(l layout, from ...int) []place {
	var out []place
	for _, f := range l.lists {
		out = append(out, place{path: slices.Concat(from, f.path), kind: listLeaf, group: t.memories[f.key()].group})
	}
	return out
}
