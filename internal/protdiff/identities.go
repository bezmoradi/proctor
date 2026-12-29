package protdiff

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"proctor/internal/model"
)

const (
	whatIdentity        = "identity"
	whatCopyIdentity    = "identity of "
	stepIdentityChanged = "step_identity_changed"
)

func identityChange(e ExpectationChange) bool {
	return e.What == whatIdentity || strings.HasPrefix(e.What, whatCopyIdentity)
}

func identityTypesChanged(b, h *model.Config) []Weakening {
	var out []Weakening
	for _, name := range slices.Sorted(maps.Keys(h.Identities)) {
		was, had := b.Identities[name]
		now := h.Identities[name]
		if had && was.Type != now.Type {
			out = append(out, Weakening{Kind: "identity_type_changed",
				Detail: fmt.Sprintf("identity %s's type %s became %s: every step acting as %s now sends another kind of credential, or none, so a request the application refused may now pass for another reason, and one it allowed may now be refused before it reaches the check", name, orNone(was.Type), orNone(now.Type), name)})
		}
	}
	return out
}

func stepIdentitiesChanged(es []ExpectationChange, ws []Weakening, bc, hc *model.Config, bb, hb map[string]bindingDoc) ([]Weakening, []ExpectationChange) {
	from, to := map[string]map[string]bool{}, map[string]map[string]bool{}
	for _, e := range es {
		if !identityChange(e) {
			continue
		}
		if from[e.From] == nil {
			from[e.From] = map[string]bool{}
		}
		if to[e.To] == nil {
			to[e.To] = map[string]bool{}
		}
		from[e.From][e.To] = true
		to[e.To][e.From] = true
	}
	covered := map[string]bool{}
	for _, w := range ws {
		if w.Kind == credentialSourceChanged && w.Step != "" {
			covered[w.Scenario+"\x00"+w.Step] = true
		}
	}
	var out []Weakening
	kept := make([]ExpectationChange, 0, len(es))
	for _, e := range es {
		if !identityChange(e) {
			kept = append(kept, e)
			continue
		}
		if identityRenamed(e.From, e.To, from, to, bc, hc, bb, hb) {
			continue
		}
		if covered[e.Scenario+"\x00"+e.Step] && (bc.Identities[e.From].Minted || hc.Identities[e.To].Minted) {
			continue
		}
		who := "the step"
		if copied, isCopy := strings.CutPrefix(e.What, whatCopyIdentity); isCopy {
			who = copied
		}
		out = append(out, Weakening{Scenario: e.Scenario, Step: e.Step, Kind: stepIdentityChanged,
			Detail: fmt.Sprintf("identity %s became %s: %s now acts as another user, or as none, so a check that one user can't reach another's data may now test a user against their own; judge whether its expectations still prove what they did", e.From, e.To, who)})
	}
	return out, kept
}

func identityRenamed(was, now string, from, to map[string]map[string]bool, bc, hc *model.Config, bb, hb map[string]bindingDoc) bool {
	if len(from[was]) != 1 || len(to[now]) != 1 {
		return false
	}
	bi, inBase := bc.Identities[was]
	hi, inHead := hc.Identities[now]
	if !inBase || !inHead {
		return false
	}
	if _, kept := hc.Identities[was]; kept {
		return false
	}
	if _, existed := bc.Identities[now]; existed {
		return false
	}
	if bi.Type != hi.Type || bi.Minted != hi.Minted || !slices.Equal(slices.Sorted(slices.Values(bi.Variants)), slices.Sorted(slices.Values(hi.Variants))) {
		return false
	}
	for p, bd := range bb {
		hd, ok := hb[p]
		if !ok {
			continue
		}
		wi, _ := bd.raw[bindingIDs].(map[string]any)
		ni, _ := hd.raw[bindingIDs].(map[string]any)
		if canonical(wi[was]) != canonical(ni[now]) {
			return false
		}
	}
	return true
}
