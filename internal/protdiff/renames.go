package protdiff

import (
	"maps"
	"slices"

	"proctor/internal/model"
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

func pairRenames(bs, hs map[string]scenarioVersion) map[string]renameMatch {
	var matches []renameMatch
	for _, r := range slices.Sorted(maps.Keys(bs)) {
		if !renameCandidate(r, bs[r], hs) {
			continue
		}
		for _, a := range slices.Sorted(maps.Keys(hs)) {
			if !renameCandidate(a, hs[a], bs) || hs[a].file != bs[r].file {
				continue
			}
			if m, ok := renameScore(r, a, bs[r].typed, hs[a].typed); ok {
				matches = append(matches, m)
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

func renameScore(r, a string, b, h *model.Scenario) (renameMatch, bool) {
	m := renameMatch{base: r, head: a, claims: scenarioAssertions(b)}
	bm, border := indexSteps(b)
	hm, horder := indexSteps(h)
	m.steps = max(len(border), len(horder))
	for _, sid := range border {
		bl := bm[sid]
		hl, ok := hm[sid]
		if !ok || phaseName(bl) != phaseName(hl) || bl.step.Do != hl.step.Do {
			continue
		}
		m.shared++
		if phaseName(bl) == "verification" {
			m.kept += keptAssertions(assertionsOf(bl.step.Expect), assertionsOf(hl.step.Expect))
		}
	}
	return m, 2*m.shared > m.steps && 2*m.kept > m.claims
}

func keptAssertions(base, head []assertion) int {
	used := make([]bool, len(head))
	n := 0
	for _, x := range base {
		for j, y := range head {
			if !used[j] && sameAssertion(x, y) {
				used[j] = true
				n++
				break
			}
		}
	}
	return n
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
