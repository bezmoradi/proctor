package integrity

import (
	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/model"
)

const (
	retryRule = "EXE-15"
	oneOfRule = "EXE-16"
)

func (r *Report) checkRetry(p, where string, st *model.Step) {
	rt := st.Retry
	if rt == nil {
		return
	}
	if hasTime(st) {
		r.add(Invalid, retryRule, p, "%s: a step can't have both retry and eventually; retry sends an act again while it answers busy, eventually samples a read; remove eventually", where)
	}
	if rt.While.Count() == 0 {
		r.add(Invalid, retryRule, p, "%s: retry.while is required: the expectations of the busy answer to send the act again on, such as equal: { $.status: 429 }", where)
	}
	if st.ExpectCount() == 0 {
		r.add(Invalid, retryRule, p, "%s: retry needs expect or expect_one_of, the answer the act must give once it isn't busy", where)
	}
	r.checkWindow(p, where, "retry", "within", rt.Within, rt.Every)
}

func (r *Report) checkOneOf(p, where string, st *model.Step) {
	if st.ExpectOneOf == nil {
		return
	}
	switch {
	case st.Expect != nil:
		r.add(Invalid, oneOfRule, p, "%s: give expect or expect_one_of, not both", where)
	case len(st.ExpectOneOf) < 2:
		r.add(Invalid, oneOfRule, p, "%s: expect_one_of lists %s; list at least two, or use expect", where, plural.Count(len(st.ExpectOneOf), "expectation"))
	}
	for i := range st.ExpectOneOf {
		if st.ExpectOneOf[i].Count() == 0 {
			r.add(Invalid, oneOfRule, p, "%s: expect_one_of[%d] states no expectation; give it one, or remove it", where, i)
		}
	}
}
