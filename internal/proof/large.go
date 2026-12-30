package proof

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

const fewGivenItems = 1 << 20

func (w *walker) makesLarge(s Step, st state) error {
	large, err := typed(s.Condition, Bool, st.vars)
	if err != nil {
		return err
	}
	if reached := simplify(Both(*st.live, large), w.stores); !isZero(reached) {
		w.large = append(w.large, panicPoint{reached: reached, place: s.Place, facts: len(w.assumed)})
	}
	return nil
}

func (q *inquiry) mayMakeLarge(ctx context.Context) []string {
	q.doing = "finding out how large its lists can grow"
	var places []string
	q.reached(ctx, func(p paths) []panicPoint { return p.large }, q.givenFewItems(), func(x panicPoint) bool {
		return slices.Contains(places, x.place.String())
	}, func(x panicPoint, a Answer) {
		if !a.none() {
			places = append(places, x.place.String())
		}
	})
	if len(places) == 0 {
		return nil
	}
	return []string{fmt.Sprintf("there is memory for the list made at %s, which may take more than 1 GB", strings.Join(places, " and at "))}
}

func (q *inquiry) givenFewItems() Expr {
	few := Truth(true)
	for _, l := range q.function.Given {
		few = Both(few, Apply(OpLe, Bool, number64(l.Length), numberOf(fewGivenItems)))
	}
	return few
}

func (q *inquiry) reached(ctx context.Context, points func(paths) []panicPoint, also Expr, told func(panicPoint) bool, tell func(panicPoint, Answer)) {
	for _, x := range points(q.paths) {
		if !told(x) {
			question := q.ask(slices.Concat(conditions(q.requires), []Expr{x.reached, also})...)
			question.Quick = true
			tell(x, q.meter.Find(ctx, question))
		}
	}
	views := q.views
	if q.byRule != nil {
		views = []*view{q.byRule}
	}
	for _, v := range views {
		for _, x := range points(v.paths) {
			if !told(x) {
				tell(x, v.find(ctx, v.assuming(goal{conditions: []Expr{x.reached, also}}, x.facts), true))
			}
		}
	}
}
