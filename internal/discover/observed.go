package discover

import (
	"crypto/sha256"
	"regexp"
	"slices"
	"strings"

	"proctor/internal/expr"
	"proctor/internal/runner"
)

const (
	maxObservedValues = 5
	observedBytes     = 200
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
}

type sight struct {
	step, path string
	missing    bool
	sum        [sha256.Size]byte
	text       string
}

type sightCount struct {
	at      Observed
	values  map[[sha256.Size]byte]int
	inOrder [][sha256.Size]byte
}

var alternativePrefix = regexp.MustCompile(`^expect_one_of\[[0-9]+\] `)

func (e *engine) sights(sc runner.ScenarioResult) []sight {
	var out []sight
	for _, st := range sc.Steps {
		if st.Phase != runner.PhaseVerification || st.AfterSkippedAct {
			continue
		}
		for _, a := range st.Assertions {
			s, ok := e.sightOf(st.ID, a)
			if !ok {
				continue
			}
			i := slices.IndexFunc(out, func(o sight) bool { return o.step == s.step && o.path == s.path })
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
		cleaned := e.p.Show(v)
		text := runner.CompactJSON(cleaned)
		s.sum = sha256.Sum256([]byte(text))
		s.text = shortValue(text, len(cleaned))
		return s, true
	}
	text := e.p.Show(expr.ToText(a.Actual))
	s.sum = sha256.Sum256([]byte(text))
	s.text = shortValue(text, len(text))
	return s, true
}

func shortValue(text string, size int) string {
	if len(text) <= observedBytes {
		return text
	}
	return runner.ShortCut(strings.TrimSuffix(text, `"`), size, observedBytes)
}

func (f *family) saw(list []sight) {
	for _, s := range list {
		i := slices.IndexFunc(f.observed, func(c *sightCount) bool { return c.at.Step == s.step && c.at.Path == s.path })
		if i < 0 {
			i = len(f.observed)
			f.observed = append(f.observed, &sightCount{at: Observed{Step: s.step, Path: s.path}, values: map[[sha256.Size]byte]int{}})
		}
		c := f.observed[i]
		if s.missing {
			c.at.Missing++
			continue
		}
		c.at.Rows++
		if c.values[s.sum] == 0 {
			c.inOrder = append(c.inOrder, s.sum)
			if len(c.at.Values) < maxObservedValues {
				c.at.Values = append(c.at.Values, ObservedValue{Value: s.text})
			}
		}
		c.values[s.sum]++
	}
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
	return out
}
