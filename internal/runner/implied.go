package runner

import (
	"fmt"

	"github.com/bezmoradi/proctor/protocol"
	"proctor/internal/expr"
	"proctor/internal/integrity"
	"proctor/internal/model"
)

type Implied struct {
	ID         string
	Applies    bool
	Assertions []Assertion
	Problem    string
}

const derivedUnjudged = integrity.StateCheckRule

func (r *Runner) implicationsFor(sc model.Scenario) []model.Implication {
	var out []model.Implication
	for _, im := range r.opt.Implications {
		if im.On == sc.ID || sc.Case != nil && sc.Case.Table == im.On {
			out = append(out, im)
		}
	}
	return out
}

func (r *Runner) imply(fact any, op protocol.Operation, vars expr.Vars) []Implied {
	out := make([]Implied, 0, len(r.implying))
	for _, im := range r.implying {
		res := Implied{ID: im.ID}
		var cond map[string]any
		if err := im.If.Decode(&cond); err != nil {
			res.Problem = fmt.Sprintf("if can't be read: %v", err)
			out = append(out, res)
			continue
		}
		when, err := r.prepare(&model.Expect{Equal: cond}, vars)
		if err != nil {
			res.Problem = fmt.Sprintf("if: %v", err)
			out = append(out, res)
			continue
		}
		res.Applies = true
		for _, c := range when {
			if r.judge(c, fact, op).Result != Pass {
				res.Applies = false
				break
			}
		}
		if res.Applies {
			then, err := r.prepare(im.Then, vars)
			if err != nil {
				res.Problem = fmt.Sprintf("then: %v", err)
				out = append(out, res)
				continue
			}
			for _, c := range then {
				res.Assertions = append(res.Assertions, r.judge(c, fact, op))
			}
		}
		out = append(out, res)
	}
	return out
}
