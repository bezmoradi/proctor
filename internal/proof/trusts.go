package proof

import (
	"strconv"
	"strings"
)

func (q *inquiry) trusts() []string {
	var out []string
	if len(q.requires) > 0 {
		rules := make([]string, len(q.requires))
		for i, r := range q.requires {
			rules[i] = strconv.Quote(r.text)
		}
		out = append(out, "callers keep to "+strings.Join(rules, " and "))
	}
	switch called := q.function.Library; len(called) {
	case 0:
	case 1:
		out = append(out, called[0]+" works as Go documents it")
	default:
		out = append(out, strings.Join(called, ", ")+" work as Go documents them")
	}
	out = append(out, q.function.Trusts...)
	if sets := q.function.Sets; len(sets) > 0 {
		out = append(out, "the function may set "+strings.Join(sets, " and ")+", which no rule can read yet")
	}
	return out
}
