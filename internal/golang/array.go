package golang

import (
	"go/ast"
	"go/types"

	"proctor/internal/proof"
)

func (s *source) constantIndex(e ast.Expr) (int, bool) {
	tv := s.info.Types[e]
	if tv.Value == nil {
		return 0, false
	}
	n, whole := integer(tv.Value)
	if !whole || !n.IsInt64() {
		return 0, false
	}
	return int(n.Int64()), true
}

func (t *translator) indexedArray(e *ast.IndexExpr) (value, error) {
	x, err := t.look(e.X)
	if err != nil {
		return value{}, err
	}
	if !t.src.layoutOf(x.of).known {
		return value{}, t.unsupported("a value of type "+t.src.typeName(x.of), e.Pos())
	}
	if i, known := t.src.constantIndex(e.Index); known {
		return t.itemOfArray(x, i), nil
	}
	for _, part := range x.vars {
		t.order.reads[part.Name] = true
	}
	i, err := t.scalar(e.Index)
	if err != nil {
		return value{}, err
	}
	array := x.of.Underlying().(*types.Array)
	t.panicIf(e.Lbrack, proof.Not(within(i, numberOf(array.Len()), proof.OpLt)), indexRange)
	return t.anyOfArray(x, asNumber(i)), nil
}

func (t *translator) itemOfArray(x value, i int) value {
	at := t.src.layoutOf(x.of).fields[i]
	out := value{of: x.of.Underlying().(*types.Array).Elem(), parts: x.parts[at.from:at.to], stored: x.stored, array: x.array}
	if out.array == nil {
		out.array = x.of
	}
	if x.given != "" {
		out.given = x.given + indexName(i)
	}
	if x.stored {
		out.vars = x.vars[at.from:at.to]
	}
	return out
}

func (t *translator) anyOfArray(x value, i proof.Expr) value {
	items := t.src.layoutOf(x.of).fields
	out := value{of: x.of.Underlying().(*types.Array).Elem()}
	if len(items) == 0 {
		out.parts = zeros(t.src.layoutOf(out.of))
		return out
	}
	out.parts = append(out.parts, x.parts[items[0].from:items[0].to]...)
	for k, at := range items[1:] {
		here := proof.Apply(proof.OpEq, proof.Bool, i, numberOf(int64(k+1)))
		for n, part := range x.parts[at.from:at.to] {
			out.parts[n] = proof.Apply(proof.OpChoose, part.Type, here, part, out.parts[n])
		}
	}
	return out
}

func (t *translator) arrayLiteral(e *ast.CompositeLit, of types.Type) (value, error) {
	l, array := t.src.layoutOf(of), of.Underlying().(*types.Array)
	if !l.known {
		return value{}, t.unsupported("a composite literal of type "+t.src.typeName(of), e.Pos())
	}
	items, err := t.itemsOf(e, array.Elem())
	if err != nil {
		return value{}, err
	}
	out := value{of: of, parts: zeros(l)}
	for i, item := range items {
		copy(out.parts[l.fields[i].from:], item.parts)
	}
	return out, nil
}
