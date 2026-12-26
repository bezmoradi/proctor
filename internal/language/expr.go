package language

import (
	"slices"
	"strconv"

	"proctor/internal/proof"
)

func (r *reader) exprs(at string, list []expr, deep int) []proof.Expr {
	var out []proof.Expr
	for i, e := range list {
		out = append(out, r.expr(index(at, i), e, deep))
	}
	return out
}

func (r *reader) expr(at string, e expr, deep int) proof.Expr {
	if deep > mostDeep {
		fail("", "an expression is more than %d operators deep, the deepest Proctor reads", mostDeep)
	}
	op := proof.Op(e.Op)
	carries(at, op, "type", e.Type, op == proof.OpConst || op == proof.OpConvert)
	carries(at, op, "name", e.Name, op == proof.OpVar)
	carries(at, op, "number", e.Number, op == proof.OpConst)
	switch op {
	case proof.OpConst:
		none(at, op, e.Args)
		t := readType(at+".type", *e.Type)
		if t.Memory {
			fail(at+".type", "a constant is no memory")
		}
		return proof.Const(t, readNumber(at+".number", *e.Number, t))
	case proof.OpVar:
		none(at, op, e.Args)
		return proof.Expr{Op: op, Name: *e.Name, Type: r.known(at, *e.Name)}
	case proof.OpEvery:
		return r.every(at, e, deep)
	}
	args := r.exprs(at+".args", e.Args, deep+1)
	types := make([]proof.Type, len(args))
	for i, a := range args {
		types[i] = a.Type
	}
	var t proof.Type
	ok := false
	if op == proof.OpConvert {
		t = readType(at+".type", *e.Type)
		ok = len(types) == 1 && number(types[0]) && number(t)
	} else {
		meaning, known := operators[op]
		if !known {
			fail(at+".op", "%q isn't an operator", e.Op)
		}
		t, ok = meaning(types)
	}
	if !ok {
		fail(at, "%s doesn't take %s", op, shown(types))
	}
	return proof.Expr{Op: op, Type: t, Args: args}
}

func shown(types []proof.Type) string {
	if len(types) == 0 {
		return "no arguments"
	}
	text := ""
	for i, t := range types {
		if i > 0 {
			text += ", "
		}
		if i == 6 {
			return text + "… (" + strconv.Itoa(len(types)) + " arguments)"
		}
		text += writeType(t)
	}
	return text
}

func carries(at string, op proof.Op, name string, given *string, wanted bool) {
	switch {
	case wanted && given == nil:
		fail(at, "%s needs the member %q", op, name)
	case !wanted && given != nil:
		fail(at, "%q has no member %q", op, name)
	}
}

func none(at string, op proof.Op, args []expr) {
	if args != nil {
		fail(at, "%q has no member \"args\"", op)
	}
}

func (r *reader) every(at string, e expr, deep int) proof.Expr {
	if len(e.Args) != 4 {
		fail(at, "every takes a variable, from, to and a rule")
	}
	v := e.Args[0]
	if v.Op != string(proof.OpVar) || v.Name == nil || *v.Name == "" || v.Type == nil || v.Number != nil || v.Args != nil {
		fail(at+".args[0]", "it is a var with its name and its type")
	}
	bound := proof.Variable{Name: *v.Name, Type: readType(at+".args[0].type", *v.Type)}
	args := []proof.Expr{proof.Read(bound), r.expr(at+".args[1]", e.Args[1], deep+1), r.expr(at+".args[2]", e.Args[2], deep+1)}
	r.declare(at+".args[0]", bound)
	args = append(args, r.expr(at+".args[3]", e.Args[3], deep+1))
	delete(r.types, bound.Name)
	if !number(bound.Type) || args[1].Type != bound.Type || args[2].Type != bound.Type || !args[3].Type.IsBool() {
		fail(at, "every doesn't take %s", shown([]proof.Type{bound.Type, args[1].Type, args[2].Type, args[3].Type}))
	}
	return proof.Apply(proof.OpEvery, proof.Bool, args...)
}

func number(t proof.Type) bool { return !t.Memory && !t.IsBool() }

func same(types []proof.Type, count int) bool {
	return len(types) == count && !slices.ContainsFunc(types, func(t proof.Type) bool { return t != types[0] })
}

func numbers(count int) func([]proof.Type) (proof.Type, bool) {
	return func(types []proof.Type) (proof.Type, bool) {
		if same(types, count) && number(types[0]) {
			return types[0], true
		}
		return proof.Type{}, false
	}
}

func bitwise(count int) func([]proof.Type) (proof.Type, bool) {
	return func(types []proof.Type) (proof.Type, bool) {
		if same(types, count) && !types[0].Memory {
			return types[0], true
		}
		return proof.Type{}, false
	}
}

func shifted(types []proof.Type) (proof.Type, bool) {
	if len(types) == 2 && number(types[0]) && number(types[1]) {
		return types[0], true
	}
	return proof.Type{}, false
}

func compared(types []proof.Type) (proof.Type, bool) {
	return proof.Bool, same(types, 2) && !types[0].Memory
}

func ordered(types []proof.Type) (proof.Type, bool) {
	return proof.Bool, same(types, 2) && number(types[0])
}

func onMemory(after ...func(memory proof.Type) proof.Type) func([]proof.Type) (proof.Type, bool) {
	return func(types []proof.Type) (proof.Type, bool) {
		if len(types) != len(after)+1 || !types[0].Memory {
			return proof.Type{}, false
		}
		for i, want := range after {
			if types[i+1] != want(types[0]) {
				return proof.Type{}, false
			}
		}
		return types[0], true
	}
}

func place(proof.Type) proof.Type { return address }

func itself(t proof.Type) proof.Type { return t }

var operators = map[proof.Op]func([]proof.Type) (proof.Type, bool){
	proof.OpAdd: numbers(2),
	proof.OpSub: numbers(2),
	proof.OpMul: numbers(2),
	proof.OpDiv: numbers(2),
	proof.OpRem: numbers(2),
	proof.OpNeg: numbers(1),
	proof.OpXor: numbers(2),
	proof.OpAnd: bitwise(2),
	proof.OpOr:  bitwise(2),
	proof.OpNot: bitwise(1),
	proof.OpShl: shifted,
	proof.OpShr: shifted,
	proof.OpEq:  compared,
	proof.OpLt:  ordered,
	proof.OpLe:  ordered,
	proof.OpChoose: func(types []proof.Type) (proof.Type, bool) {
		if len(types) == 3 && types[0].IsBool() && types[1] == types[2] {
			return types[1], true
		}
		return proof.Type{}, false
	},
	proof.OpItem: func(types []proof.Type) (proof.Type, bool) {
		if len(types) == 2 && types[0].Memory && types[1] == address {
			return itemOf(types[0]), true
		}
		return proof.Type{}, false
	},
	proof.OpPut:  onMemory(place, itemOf),
	proof.OpCopy: onMemory(place, itself, place, place),
	proof.OpFill: onMemory(place, place, itemOf),
}
