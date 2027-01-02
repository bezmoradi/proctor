package protdiff

import (
	"cmp"
	"maps"
	"slices"
	"strconv"

	"proctor/internal/model"
)

type claimAt struct {
	list, rest string
	position   int
}

func placesIn(path string) []claimAt {
	var out []claimAt
	for _, at := range listIndex.FindAllStringIndex(path, -1) {
		if n, err := strconv.Atoi(path[at[0]+1 : at[1]-1]); err == nil && n >= 0 {
			out = append(out, claimAt{list: path[:at[0]], rest: path[at[1]:], position: n})
		}
	}
	return out
}

type claimsOf map[string]map[int][]int

func claimsByItem(list []assertion) claimsOf {
	out := claimsOf{}
	for i, a := range list {
		for _, p := range placesIn(a.path) {
			if out[p.list] == nil {
				out[p.list] = map[int][]int{}
			}
			out[p.list][p.position] = append(out[p.list][p.position], i)
		}
	}
	return out
}

func insertedMoves(base, head []assertion, taken []bool) map[int]int {
	from, to := claimsByItem(base), claimsByItem(head)
	out, used := map[int]int{}, slices.Clone(taken)
	byDepth := func(a, b string) int { return cmp.Or(cmp.Compare(len(a), len(b)), cmp.Compare(a, b)) }
	for _, list := range slices.SortedFunc(maps.Keys(from), byDepth) {
		moves := shifted(list, base, head, from[list], to[list], used)
		if slices.ContainsFunc(slices.Collect(maps.Keys(moves)), func(i int) bool { _, already := out[i]; return already }) {
			continue
		}
		for i, j := range moves {
			if base[i].path != head[j].path {
				out[i], used[j] = j, true
			}
		}
	}
	return out
}

func shifted(list string, base, head []assertion, from, to map[int][]int, taken []bool) map[int]int {
	out := map[int]int{}
	moved, next := 0, 0
	positions := slices.Sorted(maps.Keys(to))
	for _, item := range slices.Sorted(maps.Keys(from)) {
		found := false
		_, stays := sameClaims(list, base, head, from[item], to[item], taken)
		for _, at := range positions {
			if at < max(item, next) || stays && at != item {
				continue
			}
			pairs, ok := sameClaims(list, base, head, from[item], to[at], taken)
			if !ok || at != item && !fixesValue(base, from[item]) {
				continue
			}
			maps.Copy(out, pairs)
			if at != item {
				moved += len(pairs)
			}
			next, found = at+1, true
			break
		}
		if !found {
			return nil
		}
	}
	if moved < leastMoved || boundLoosened(out, base, head, taken) {
		return nil
	}
	return out
}

func boundLoosened(moves map[int]int, base, head []assertion, taken []bool) bool {
	target := make([]bool, len(head))
	for _, j := range moves {
		target[j] = true
	}
	for i := range moves {
		for j, h := range head {
			if !target[j] && !taken[j] && h.label() == base[i].label() && looser(base[i], h, base) {
				return true
			}
		}
	}
	return false
}

func looser(b, h assertion, base []assertion) bool {
	if canonical(b.value) == canonical(h.value) {
		return false
	}
	switch b.matcher {
	case "at_least", "at_most", "length", "unordered", "any", "none":
		weaker := false
		(&stepDiff{}).compareValues(b, h, "", func(string, ...any) { weaker = true })
		return weaker
	case "contains":
		bt, _, bq, bok := model.ContainsTexts(b.value)
		ht, _, hq, hok := model.ContainsTexts(h.value)
		return bok && hok && containsQuantRank(hq) >= containsQuantRank(bq) && !slices.ContainsFunc(ht, func(t string) bool { return !containedBy(t, bt) })
	case "excludes":
		bt, _, bok := model.Exclusions(b.value)
		ht, _, hok := model.Exclusions(h.value)
		return bok && hok && !slices.ContainsFunc(ht, func(e model.Exclusion) bool { return !excludedBy(e, bt) })
	case "matches", "differs":
		return claimsElsewhere(b, base)
	}
	return false
}

func claimsElsewhere(b assertion, base []assertion) bool {
	return slices.ContainsFunc(base, func(a assertion) bool {
		if a.matcher != b.matcher || a.path == b.path || canonical(a.value) != canonical(b.value) {
			return false
		}
		return slices.ContainsFunc(placesIn(b.path), func(p claimAt) bool { return restIn(p.list, a.path) == p.rest && p.rest != "" })
	})
}

const leastMoved = 2

func sameClaims(list string, base, head []assertion, from, to []int, taken []bool) (map[int]int, bool) {
	out, used := map[int]int{}, map[int]bool{}
	for _, i := range from {
		k := slices.IndexFunc(to, func(j int) bool {
			a, h := base[i], head[j]
			return !used[j] && !taken[j] && a.matcher == h.matcher && a.valued == h.valued && canonical(a.value) == canonical(h.value) && restIn(list, a.path) == restIn(list, h.path)
		})
		if k < 0 {
			return nil, false
		}
		out[i], used[to[k]] = to[k], true
	}
	return out, true
}

func fixesValue(list []assertion, claims []int) bool {
	return slices.ContainsFunc(claims, func(i int) bool { return list[i].valued })
}

func restIn(list, path string) string {
	for _, p := range placesIn(path) {
		if p.list == list {
			return p.rest
		}
	}
	return ""
}
