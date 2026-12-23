package discover

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"unicode/utf8"

	"proctor/internal/expr"
	"proctor/internal/runner"
)

const (
	maxObservedValues = 5
	observedBytes     = 200
	elementsNoun      = " (how many elements)"
)

type Observed struct {
	Step     string          `json:"step"`
	Path     string          `json:"path"`
	Rows     int             `json:"rows"`
	Distinct int             `json:"distinct"`
	Values   []ObservedValue `json:"values,omitempty"`
	Missing  int             `json:"missing,omitempty"`
}

type ObservedValue struct {
	Value string `json:"value"`
	Rows  int    `json:"rows"`
	whole string
	text  bool
}

type sight struct {
	step, path string
	missing    bool
	sum        [sha256.Size]byte
	whole      string
	text       bool
	unshown    bool
}

type sightCount struct {
	at      Observed
	unshown bool
	values  map[[sha256.Size]byte]int
	inOrder [][sha256.Size]byte
}

type sightLog []*sightCount

var alternativePrefix = regexp.MustCompile(`^expect_one_of\[[0-9]+\] `)

func (e *engine) sights(sc runner.ScenarioResult) []sight {
	var out []sight
	for _, st := range sc.Steps {
		if st.Phase != runner.PhaseVerification || st.AfterSkippedAct {
			continue
		}
		for _, a := range st.Assertions {
			if s, ok := e.wholeOf(st.ID, a); ok {
				out = append(out, s)
			}
			s, ok := e.sightOf(st.ID, a)
			if !ok {
				continue
			}
			i := slices.IndexFunc(out, func(o sight) bool { return !o.unshown && o.step == s.step && o.path == s.path })
			switch {
			case i < 0:
				out = append(out, s)
			case out[i].missing:
				out[i] = s
			}
		}
	}
	return out
}

func (e *engine) sightOf(step string, a runner.Assertion) (sight, bool) {
	s := sight{step: step, path: alternativePrefix.ReplaceAllString(a.Target, "")}
	if a.CutAt > 0 || a.Overflow || a.InnerActual {
		return s, false
	}
	switch a.Kind {
	case "any", "none", "count", "length", "unordered":
		s.path += elementsNoun
		if s.missing = a.Elements == nil; !s.missing {
			s.set(strconv.Itoa(*a.Elements), false)
		}
		return s, true
	case "equal", "differs", "matches", "contains", "excludes", "at_least", "at_most", "present", "absent":
	default:
		return s, false
	}
	if !a.Present {
		s.missing = true
		return s, true
	}
	switch v := a.Actual.(type) {
	case nil:
		if a.Kind != "equal" && a.Kind != "differs" {
			return s, false
		}
	case map[string]any, []any:
		return s, false
	case string:
		s.set(e.p.Show(v), true)
		return s, true
	}
	s.set(e.p.Show(expr.ToText(a.Actual)), false)
	return s, true
}

func (e *engine) wholeOf(step string, a runner.Assertion) (sight, bool) {
	if a.CutAt > 0 || a.Overflow || !a.Present {
		return sight{}, false
	}
	seen := a.Actual
	switch a.Kind {
	case "equal", "differs", "unordered", "keys":
		switch seen.(type) {
		case map[string]any, []any, []string:
		default:
			return sight{}, false
		}
	case "any", "count":
		if a.Result != runner.Pass {
			return sight{}, false
		}
		seen = a.Expected
	default:
		return sight{}, false
	}
	s := sight{step: step, path: e.assertion(step, a).Label(), unshown: true}
	s.set(e.p.Show(expr.ToText(seen)), false)
	return s, true
}

func (s *sight) set(whole string, text bool) {
	s.whole, s.text = whole, text
	if text {
		s.sum = sha256.Sum256([]byte("text\x00" + whole))
		return
	}
	s.sum = sha256.Sum256([]byte(whole))
}

func (s *sightLog) add(list []sight) {
	for _, x := range list {
		i := slices.IndexFunc(*s, func(c *sightCount) bool {
			return c.unshown == x.unshown && c.at.Step == x.step && c.at.Path == x.path
		})
		if i < 0 {
			i = len(*s)
			*s = append(*s, &sightCount{at: Observed{Step: x.step, Path: x.path}, unshown: x.unshown, values: map[[sha256.Size]byte]int{}})
		}
		c := (*s)[i]
		if x.missing {
			c.at.Missing++
			continue
		}
		c.at.Rows++
		if c.values[x.sum] == 0 {
			c.inOrder = append(c.inOrder, x.sum)
			if len(c.at.Values) < maxObservedValues {
				c.at.Values = append(c.at.Values, ObservedValue{whole: x.whole, text: x.text})
			}
		}
		c.values[x.sum]++
	}
}

func (s sightLog) report() []Observed {
	var varied, steady []Observed
	for _, c := range s {
		if c.unshown {
			continue
		}
		if o := c.report(); o.varied() {
			varied = append(varied, o)
		} else {
			steady = append(steady, o)
		}
	}
	return append(varied, steady...)
}

func (s sightLog) varied() bool {
	return slices.ContainsFunc(s, func(c *sightCount) bool { return c.report().varied() })
}

func (o Observed) varied() bool {
	return o.Distinct > 1 || o.Distinct == 1 && o.Missing > 0
}

func (c *sightCount) report() Observed {
	out := c.at
	out.Distinct = len(c.inOrder)
	if out.Distinct > maxObservedValues {
		out.Values = nil
		return out
	}
	out.Values = slices.Clone(out.Values)
	for i := range out.Values {
		out.Values[i].Rows = c.values[c.inOrder[i]]
	}
	slices.SortStableFunc(out.Values, func(a, b ObservedValue) int { return b.Rows - a.Rows })
	for i, text := range out.Shown(observedBytes) {
		out.Values[i].Value = text
	}
	return out
}

func (o Observed) Shown(limit int) []string {
	same := 0
	for i, v := range o.Values {
		if i == 0 {
			same = len(v.whole)
			continue
		}
		same = min(same, commonStart(v.whole, o.Values[0].whole))
	}
	out := make([]string, len(o.Values))
	for i, v := range o.Values {
		out[i] = v.shown(same, limit)
	}
	return out
}

func (v ObservedValue) shown(same, limit int) string {
	quote := func(text string) string {
		if v.text {
			return runner.CompactJSON(text)
		}
		return text
	}
	if len(quote(v.whole)) <= limit {
		return quote(v.whole)
	}
	from := 0
	if same < len(v.whole) && same+limit/4 > limit {
		from = same - limit/4
	}
	for from > 0 && !utf8.RuneStart(v.whole[from]) {
		from--
	}
	to := min(from+limit, len(v.whole))
	for to < len(v.whole) && !utf8.RuneStart(v.whole[to]) {
		to--
	}
	text := quote(v.whole[from:to])
	if from > 0 {
		text = "…" + text
	}
	if to < len(v.whole) {
		text += "…"
	}
	if from > 0 {
		return fmt.Sprintf("%s (from byte %d of %d)", text, from, len(v.whole))
	}
	return fmt.Sprintf("%s (%d bytes)", text, len(v.whole))
}

func commonStart(a, b string) int {
	n := min(len(a), len(b))
	for i := range n {
		if a[i] != b[i] {
			return i
		}
	}
	return n
}
