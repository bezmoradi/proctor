package discover

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"proctor/internal/model"
)

var wholeNumber = regexp.MustCompile(`-?\d+`)

func (e *engine) hints(t *model.Table, at int) []int64 {
	var out []int64
	add := func(n int64, ok bool) {
		if ok && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	number := func(text string) (int64, bool) {
		n, err := strconv.ParseInt(strings.TrimSpace(text), 10, 64)
		return n, err == nil
	}
	for i := range t.Rows {
		if r := &t.Rows[i]; r.Kind == yaml.SequenceNode && at < len(r.Content) && r.Content[at].Kind == yaml.ScalarNode {
			if n, ok := number(r.Content[at].Value); ok {
				add(n-1, n > minInt64)
				add(n+1, n < maxInt64)
			}
		}
	}
	for _, entry := range e.p.Campaign.Catalogue {
		if slices.ContainsFunc(entry.CheckedBy, func(by string) bool { return by == t.ID || strings.HasPrefix(by, t.ID+"/") }) {
			for _, m := range wholeNumber.FindAllString(entry.Requirement, -1) {
				if n, ok := number(m); ok {
					add(n, true)
					add(n-1, n > minInt64)
					add(n+1, n < maxInt64)
				}
			}
		}
	}
	return out
}
