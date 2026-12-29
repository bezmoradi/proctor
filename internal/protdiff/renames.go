package protdiff

import (
	"maps"
	"slices"
)

type renameMatch struct {
	base, head    string
	shared, kept  int
	steps, claims int
}

func (m renameMatch) better(o renameMatch) int {
	switch {
	case m.kept != o.kept:
		return m.kept - o.kept
	default:
		return m.shared - o.shared
	}
}

func renameCandidate(id string, v scenarioVersion, other map[string]scenarioVersion) bool {
	_, both := other[id]
	return !both && v.typed != nil && v.typed.Case == nil
}

type renameSide struct {
	id     string
	steps  []renameStep
	at     map[string]int
	claims int
}

type renameStep struct {
	id, phase, do string
	claims        map[string]int
}

func renameSides(side, other map[string]scenarioVersion) map[string][]renameSide {
	byFile := map[string][]renameSide{}
	for _, id := range slices.Sorted(maps.Keys(side)) {
		v := side[id]
		if !renameCandidate(id, v, other) {
			continue
		}
		steps, order := indexSteps(v.typed)
		s := renameSide{id: id, at: map[string]int{}, claims: scenarioAssertions(v.typed)}
		for _, sid := range order {
			st := renameStep{id: sid, phase: phaseName(steps[sid]), do: steps[sid].step.Do, claims: map[string]int{}}
			if st.phase == "verification" {
				for _, a := range assertionsOf(steps[sid].step.Expect) {
					st.claims[assertionKey(a)]++
				}
			}
			s.at[sid] = len(s.steps)
			s.steps = append(s.steps, st)
		}
		byFile[v.file] = append(byFile[v.file], s)
	}
	return byFile
}

func pairRenames(bs, hs map[string]scenarioVersion) map[string]renameMatch {
	var matches []renameMatch
	added := renameSides(hs, bs)
	for file, removed := range renameSides(bs, hs) {
		for _, r := range removed {
			for _, a := range added[file] {
				if m, ok := renameScore(r, a); ok {
					matches = append(matches, m)
				}
			}
		}
	}
	best := func(key func(renameMatch) string) map[string]renameMatch {
		out := map[string]renameMatch{}
		tied := map[string]bool{}
		for _, m := range matches {
			k := key(m)
			cur, seen := out[k]
			switch {
			case !seen || m.better(cur) > 0:
				out[k], tied[k] = m, false
			case m.better(cur) == 0:
				tied[k] = true
			}
		}
		for k := range tied {
			if tied[k] {
				delete(out, k)
			}
		}
		return out
	}
	byBase := best(func(m renameMatch) string { return m.base })
	byHead := best(func(m renameMatch) string { return m.head })
	out := map[string]renameMatch{}
	for head, m := range byHead {
		if b, ok := byBase[m.base]; ok && b.head == head {
			out[head] = m
		}
	}
	return out
}

func renameScore(b, h renameSide) (renameMatch, bool) {
	m := renameMatch{base: b.id, head: h.id, claims: b.claims, steps: max(len(b.steps), len(h.steps))}
	for _, was := range b.steps {
		i, ok := h.at[was.id]
		if !ok || was.phase != h.steps[i].phase || was.do != h.steps[i].do {
			continue
		}
		m.shared++
		for claim, n := range was.claims {
			m.kept += min(n, h.steps[i].claims[claim])
		}
	}
	return m, 2*m.shared > m.steps && 2*m.kept > m.claims
}

func renamedOrder(order map[string][]string, renames map[string]renameMatch) map[string][]string {
	to := map[string]string{}
	for head, m := range renames {
		to[m.base] = head
	}
	out := make(map[string][]string, len(order))
	for file, ids := range order {
		mapped := make([]string, len(ids))
		for i, id := range ids {
			mapped[i] = id
			if head, ok := to[id]; ok {
				mapped[i] = head
			}
		}
		out[file] = mapped
	}
	return out
}
