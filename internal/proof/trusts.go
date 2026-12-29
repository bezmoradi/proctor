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
	return append(out, q.function.Trusts...)
}
