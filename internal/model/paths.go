package model

import (
	"fmt"
	"maps"
	"slices"

	"proctor/internal/expr"
)

const pathSpellingRule = "EXE-13"

func (s *Spec) CanonicalPaths() []Problem {
	var probs []Problem
	for i := range s.Scenarios {
		sc := &s.Scenarios[i]
		quiet := sc.Case != nil && !sc.Case.FirstRow
		for j := range sc.Setup {
			where := fmt.Sprintf("scenario %s setup[%d] (%s)", sc.ID, j, sc.Setup[j].ID)
			if sc.Case != nil {
				where = fmt.Sprintf("table %s setup[%d] (%s)", sc.Case.Group, j, sc.Setup[j].ID)
			}
			probs = append(probs, canonicalStep(&sc.Setup[j], where)...)
		}
		for j := range sc.Steps {
			where := fmt.Sprintf("scenario %s steps[%d] (%s)", sc.ID, j, sc.Steps[j].ID)
			switch {
			case sc.Case != nil && sc.Case.Multi:
				where = fmt.Sprintf("table %s steps[%d] (%s)", sc.Case.Label(), j, sc.Steps[j].ID)
			case sc.Case != nil:
				where = fmt.Sprintf("table %s step", sc.Case.Label())
			}
			if p := canonicalStep(&sc.Steps[j], where); !quiet {
				probs = append(probs, p...)
			}
		}
		for j := range sc.Cleanup {
			where := fmt.Sprintf("scenario %s cleanup[%d] (%s)", sc.ID, j, sc.Cleanup[j].ID)
			if sc.Case != nil {
				where = fmt.Sprintf("table %s cleanup[%d] (%s)", sc.Case.Label(), j, sc.Cleanup[j].ID)
			}
			if p := canonicalStep(&sc.Cleanup[j], where); !quiet {
				probs = append(probs, p...)
			}
		}
		for j := range sc.Teardown {
			where := fmt.Sprintf("table %s teardown[%d] (%s)", sc.Case.Group, j, sc.Teardown[j].ID)
			if p := canonicalStep(&sc.Teardown[j], where); sc.Case.Last {
				probs = append(probs, p...)
			}
		}
	}
	return probs
}

func (c *Config) CanonicalPaths() []Problem {
	var probs []Problem
	for i := range c.Invariants {
		probs = append(probs, canonicalStep(&c.Invariants[i], fmt.Sprintf("invariants[%d] (%s)", i, c.Invariants[i].ID))...)
	}
	for i := range c.Fixtures.List() {
		probs = append(probs, canonicalStep(&c.Fixtures.Steps[i], fmt.Sprintf("fixtures.steps[%d] (%s)", i, c.Fixtures.Steps[i].ID))...)
	}
	return probs
}

func (d *Discovery) CanonicalPaths() []Problem {
	var probs []Problem
	for i, sq := range d.Sequences {
		if sq.Model == nil {
			continue
		}
		canonicalExpect(sq.Model.Refused, "", func(format string, args ...any) {
			probs = append(probs, Problem{Rule: pathSpellingRule, Message: fmt.Sprintf("sequences[%d] (%s): model.refused: ", i, sq.ID) + fmt.Sprintf(format, args...)})
		})
	}
	return probs
}

func canonicalStep(st *Step, where string) []Problem {
	var probs []Problem
	add := func(format string, args ...any) {
		probs = append(probs, Problem{Rule: pathSpellingRule, Message: where + ": " + fmt.Sprintf(format, args...)})
	}
	for name, p := range st.Save {
		if c, ok := expr.CanonicalQuery(p.From); ok {
			p.From = c
			st.Save[name] = p
		}
	}
	canonicalExpect(st.Expect, "", add)
	for i := range st.ExpectOneOf {
		canonicalExpect(&st.ExpectOneOf[i], fmt.Sprintf("expect_one_of[%d] ", i), add)
	}
	if st.Retry != nil {
		canonicalExpect(st.Retry.While, "retry.while ", add)
	}
	return probs
}

func canonicalExpect(ex *Expect, in string, add func(string, ...any)) {
	if ex == nil {
		return
	}
	ex.Equal = canonicalKeys(ex.Equal, in+"equal", expr.CanonicalQuery, add)
	ex.Keys = canonicalKeys(ex.Keys, in+"keys", expr.CanonicalQuery, add)
	ex.Length = canonicalKeys(ex.Length, in+"length", expr.CanonicalQuery, add)
	ex.Unordered = canonicalKeys(ex.Unordered, in+"unordered", expr.CanonicalQuery, add)
	ex.Contains = canonicalKeys(ex.Contains, in+"contains", expr.CanonicalQuery, add)
	ex.Matches = canonicalKeys(ex.Matches, in+"matches", expr.CanonicalQuery, add)
	ex.Excludes = canonicalKeys(ex.Excludes, in+"excludes", expr.CanonicalQuery, add)
	ex.Differs = canonicalKeys(ex.Differs, in+"differs", expr.CanonicalQuery, add)
	ex.AtLeast = canonicalKeys(ex.AtLeast, in+"at_least", expr.CanonicalQuery, add)
	ex.AtMost = canonicalKeys(ex.AtMost, in+"at_most", expr.CanonicalQuery, add)
	for _, list := range []*[]string{&ex.Present, &ex.Absent} {
		for i, p := range *list {
			if c, ok := expr.CanonicalQuery(p); ok {
				(*list)[i] = c
			}
		}
	}
	for _, m := range []struct {
		name   string
		claims *map[string]Claims[map[string]any]
	}{{"any", &ex.Any}, {"none", &ex.None}} {
		*m.claims = canonicalKeys(*m.claims, in+m.name, expr.CanonicalQuery, add)
		for _, k := range slices.Sorted(maps.Keys(*m.claims)) {
			list := (*m.claims)[k].List
			for i := range list {
				list[i] = canonicalKeys(list[i], fmt.Sprintf("%s%s of %s%s", in, m.name, k, claimText((*m.claims)[k].Multi, i)), expr.CanonicalRelativeQuery, add)
			}
		}
	}
	ex.Counts = canonicalKeys(ex.Counts, in+"count", expr.CanonicalQuery, add)
	for _, k := range slices.Sorted(maps.Keys(ex.Counts)) {
		list := ex.Counts[k].List
		for i := range list {
			list[i].Where = canonicalKeys(list[i].Where, fmt.Sprintf("%scount of %s%s where", in, k, claimText(ex.Counts[k].Multi, i)), expr.CanonicalRelativeQuery, add)
		}
	}
}

func canonicalKeys[V any](m map[string]V, what string, canon func(string) (string, bool), add func(string, ...any)) map[string]V {
	if m == nil {
		return nil
	}
	out := make(map[string]V, len(m))
	from := map[string]string{}
	for _, k := range slices.Sorted(maps.Keys(m)) {
		c, ok := canon(k)
		if !ok {
			c = k
		}
		if first, dup := from[c]; dup {
			add("%s names the path %s twice, as %s and as %s", what, c, first, k)
			continue
		}
		from[c] = k
		out[c] = m[k]
	}
	return out
}

func claimText(multi bool, i int) string {
	if !multi {
		return ""
	}
	return fmt.Sprintf(" claim[%d]", i)
}
