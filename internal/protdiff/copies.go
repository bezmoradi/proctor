package protdiff

import (
	"maps"
	"slices"

	"proctor/internal/model"
)

const (
	copiesArg    = "copies"
	copyIdentity = "identity"
)

type burstChange struct {
	senders    []sentCredential
	removed    []model.Named
	onlyPeople bool
}

func compareCopies(b, h model.Step, bc, hc *model.Config) burstChange {
	was, now := bc.BurstCopies(&b), hc.BurstCopies(&h)
	bothListed := len(was) > 0 && len(now) > 0
	if len(was) == 0 {
		was = slices.Repeat([]map[string]any{{}}, len(now))
	}
	if len(now) == 0 {
		now = slices.Repeat([]map[string]any{{}}, len(was))
	}
	at := pairCopies(was, now)
	var c burstChange
	inPlace, changed := len(was) == len(now), false
	still := map[string]bool{}
	for i, j := range at {
		if j < 0 {
			continue
		}
		who := senderOf(b, was[i])
		still[who] = true
		inPlace = inPlace && i == j
		if was[i][copyIdentity] == nil && now[j][copyIdentity] == nil {
			continue
		}
		s := sentCredential{whose: model.CopyName(j), was: who, now: senderOf(h, now[j])}
		if i != j {
			s.whose += " (" + model.CopyName(i) + " before)"
		}
		changed = changed || s.was != s.now
		c.senders = append(c.senders, s)
	}
	for i, j := range at {
		if who := senderOf(b, was[i]); j < 0 && who != "" && !still[who] {
			still[who] = true
			c.removed = append(c.removed, model.Named{Copy: model.CopyName(i), Name: who})
		}
	}
	c.onlyPeople = bothListed && inPlace && changed && canonical(withoutPeople(b.With)) == canonical(withoutPeople(h.With))
	return c
}

func pairCopies(was, now []map[string]any) []int {
	at := slices.Repeat([]int{-1}, len(was))
	taken := make([]bool, len(now))
	whole := func(m map[string]any) string { return canonical(m) }
	request := func(m map[string]any) string { return canonical(withoutPerson(m)) }
	anything := func(map[string]any) string { return "" }
	for _, key := range []func(map[string]any) string{whole, request, anything} {
		before, after := copyKeys(was, key), copyKeys(now, key)
		for _, anywhere := range []bool{false, true} {
			for i := range was {
				if at[i] >= 0 {
					continue
				}
				for j := range now {
					if !taken[j] && (anywhere || i == j) && before[i] == after[j] {
						at[i], taken[j] = j, true
						break
					}
				}
			}
		}
	}
	return at
}

func copyKeys(copies []map[string]any, key func(map[string]any) string) []string {
	out := make([]string, len(copies))
	for i, m := range copies {
		out[i] = key(m)
	}
	return out
}

func senderOf(st model.Step, copied map[string]any) string {
	if own, named := copied[copyIdentity].(string); named {
		return own
	}
	return st.Identity
}

func withoutPerson(copied map[string]any) map[string]any {
	out := map[string]any{}
	maps.Copy(out, copied)
	delete(out, copyIdentity)
	return out
}

func withoutPeople(with any) any {
	args, _ := with.(map[string]any)
	list, _ := args[copiesArg].([]any)
	out := maps.Clone(args)
	stripped := make([]any, len(list))
	for i, e := range list {
		stripped[i] = e
		if copied, isObject := e.(map[string]any); isObject {
			stripped[i] = withoutPerson(copied)
		}
	}
	out[copiesArg] = stripped
	return out
}
