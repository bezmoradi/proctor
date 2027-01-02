package proof

import (
	"fmt"
	"slices"
	"strings"
)

func (q *inquiry) unruledChanges() []string {
	names := q.namedInEnsures()
	for _, text := range q.beside {
		if t, err := q.reader.Rule(text); err == nil {
			names = append(names, q.function.resultsIn(q.function.afterwards().settled(t))...)
		}
	}
	var changed, named []string
	look := func(before, name string, aliases []string) {
		if before == "" || namedBy(names, name, aliases) || !q.seenToChange(before, name) {
			return
		}
		changed, named = append(changed, before), append(named, name)
	}
	for _, v := range q.function.Results {
		if !v.Unnamed && !q.function.partOfList(v.Name) {
			look(v.Before, v.Name, v.Aliases)
		}
	}
	for _, l := range q.function.Returned {
		if !l.Unnamed {
			look(l.Before, l.Name, l.Aliases)
		}
	}
	if len(changed) == 0 {
		return nil
	}
	return []string{fmt.Sprintf("the function can change %s, and no ensures of a proof of it names %s; say there what may become of it", strings.Join(changed, " and "), strings.Join(named, " or "))}
}

func (q *inquiry) namedInEnsures() []string {
	var names []string
	for _, r := range q.ensures {
		names = append(names, q.function.resultsIn(r.term)...)
	}
	return names
}

func (f Function) partOfList(name string) bool {
	return slices.ContainsFunc(f.lists(), func(l List) bool { return l.has(name) })
}

func namedBy(names []string, name string, aliases []string) bool {
	return slices.ContainsFunc(names, func(n string) bool { return n == name || slices.Contains(aliases, n) })
}

func (q *inquiry) seenToChange(before, after string) bool {
	return slices.ContainsFunc(q.samples, func(s sample) bool {
		was, known := s.given[before]
		is, kept := s.after[after]
		if !known || !kept || (told{before, was}).same() == (told{before, is}).same() {
			return false
		}
		allowed, err := allHold(q.requires, s.given)
		return err == nil && allowed
	})
}
