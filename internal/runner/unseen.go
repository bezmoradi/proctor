package runner

import (
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/bezmoradi/proctor/protocol/refs"
	"proctor/internal/model"
)

type Unseen struct {
	Excludes any      `json:"excludes"`
	Steps    []string `json:"steps"`
}

type sought struct {
	text    string
	pattern *regexp.Regexp
}

func (s sought) in(text string) bool {
	if s.pattern != nil {
		return s.pattern.MatchString(text)
	}
	return strings.Contains(text, s.text)
}

type sightings map[model.Exclusion]sought

func (left sightings) read(v any) {
	if len(left) == 0 {
		return
	}
	switch x := v.(type) {
	case string:
		left.strike(x)
	case json.Number:
		left.strike(x.String())
	case []any:
		for _, e := range x {
			left.read(e)
		}
	case map[string]any:
		for k, e := range x {
			left.strike(k)
			left.read(e)
		}
	}
}

func (left sightings) strike(text string) {
	for e, s := range left {
		if s.in(text) {
			delete(left, e)
		}
	}
}

func excludedIn(cfg *model.Config, specs []SpecFile) []Unseen {
	var out []Unseen
	at := map[model.Exclusion]int{}
	add := func(where string, steps []model.Step) {
		for _, st := range steps {
			for _, e := range exclusionsOf(&st) {
				k, known := at[e]
				if !known {
					k = len(out)
					at[e] = k
					out = append(out, Unseen{Excludes: e.Value()})
				}
				if step := where + " " + st.ID; !slices.Contains(out[k].Steps, step) {
					out[k].Steps = append(out[k].Steps, step)
				}
			}
		}
	}
	if cfg.Fixtures != nil {
		add("fixture", cfg.Fixtures.Steps)
	}
	add("invariant", cfg.Invariants)
	for _, f := range specs {
		if f.Spec == nil {
			continue
		}
		for _, sc := range f.Spec.Scenarios {
			id := sc.ID
			if sc.Case != nil {
				id = sc.Case.Table
			}
			add(id, slices.Concat(sc.Setup, sc.Steps, sc.Cleanup, sc.Teardown))
		}
	}
	return out
}

func exclusionsOf(st *model.Step) []model.Exclusion {
	if st.Never != nil {
		return nil
	}
	var out []model.Exclusion
	expects := []*model.Expect{st.Expect}
	for i := range st.ExpectOneOf {
		expects = append(expects, &st.ExpectOneOf[i])
	}
	for _, ex := range expects {
		if ex == nil {
			continue
		}
		for _, path := range slices.Sorted(maps.Keys(ex.Excludes)) {
			list, _, _ := model.Exclusions(ex.Excludes[path])
			for _, e := range list {
				if !refs.Has(e.Text) {
					out = append(out, e)
				}
			}
		}
	}
	return out
}

func soughtIn(cfg *model.Config, specs []SpecFile) sightings {
	left := sightings{}
	for _, u := range excludedIn(cfg, specs) {
		list, _, _ := model.Exclusions(u.Excludes)
		for _, e := range list {
			s := sought{text: refs.Literal(e.Text)}
			if e.Pattern {
				re, err := model.CompileExcluded(e.Text, s.text)
				if err != nil {
					continue
				}
				s.pattern = re
			}
			left[e] = s
		}
	}
	return left
}

func unseenBy(runners []*Runner, want []SpecFile) []Unseen {
	k := slices.IndexFunc(runners, func(r *Runner) bool { return r != nil })
	if k < 0 {
		return nil
	}
	return slices.DeleteFunc(excludedIn(runners[k].cfg, want), func(u Unseen) bool {
		list, _, _ := model.Exclusions(u.Excludes)
		return slices.ContainsFunc(runners, func(r *Runner) bool {
			if r == nil {
				return false
			}
			_, left := r.unseen[list[0]]
			return !left
		})
	})
}
