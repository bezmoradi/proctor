package protdiff

import (
	"fmt"
	"maps"
	"slices"

	"proctor/internal/model"
)

const credentialSourceChanged = "credential_source_changed"

func compareMinted(b, h *model.Config) []Weakening {
	var out []Weakening
	for _, name := range slices.Sorted(maps.Keys(h.Identities)) {
		was, had := b.Identities[name]
		now := h.Identities[name]
		switch {
		case !had || was.Minted == now.Minted:
		case now.Minted:
			out = append(out, Weakening{Kind: credentialSourceChanged, Detail: fmt.Sprintf("identity %s became minted: its credential now comes from a value a step of each scenario saves, not from the binding, so identity_check no longer checks whose it is (AUTH-08)", name)})
		default:
			out = append(out, Weakening{Kind: credentialSourceChanged, Detail: fmt.Sprintf("identity %s is no longer minted: its credential now comes from the binding, so the steps that use it no longer send the one their scenario obtained (AUTH-08)", name)})
		}
	}
	return out
}

func compareCredentialSources(id string, b, h *model.Scenario, bc, hc *model.Config) []Weakening {
	bs, hs := model.CredentialSources(b), model.CredentialSources(h)
	bm, border := indexSteps(b)
	hm, _ := indexSteps(h)
	var out []Weakening
	for _, sid := range border {
		hl, ok := hm[sid]
		if !ok {
			continue
		}
		for _, s := range sentCredentials(bm[sid].step, hl.step, bc, hc) {
			bt, bMinted := credentialSource(s.was, bs, bc)
			ht, hMinted := credentialSource(s.now, hs, hc)
			if !bMinted && !hMinted || bt == ht {
				continue
			}
			out = append(out, Weakening{Scenario: id, Step: sid, Kind: credentialSourceChanged,
				Detail: fmt.Sprintf("%s's credential came from %s; it now comes from %s, so the step may act as another user: judge whether its expectations still prove what they did (AUTH-08)", s.whose, bt, ht)})
		}
	}
	return out
}

type sentCredential struct {
	whose, was, now string
}

func sentCredentials(b, h model.Step, bc, hc *model.Config) []sentCredential {
	out := []sentCredential{{"the step", b.Identity, h.Identity}}
	now := map[string]string{}
	for _, id := range hc.IdentitiesOf(&h) {
		now[id.Copy] = id.Name
	}
	for _, id := range bc.IdentitiesOf(&b) {
		if name, kept := now[id.Copy]; kept && id.Copy != "" {
			out = append(out, sentCredential{id.Copy, id.Name, name})
		}
	}
	return out
}

func credentialSource(identity string, sources map[string]model.CredentialSource, c *model.Config) (string, bool) {
	if identity == "" {
		return "no identity", false
	}
	src, ok := sources[identity]
	if fs, fixture := c.FixtureCredentials()[identity]; !ok && fixture {
		save := fmt.Sprintf("%s = %s", fs.Save, fs.From.From)
		if fs.From.Capture != "" {
			save += fmt.Sprintf(" capture %q", fs.From.Capture)
		}
		return fmt.Sprintf("minted identity %s (%s, saved by fixture step %s)", identity, save, fs.Step), true
	}
	if !ok {
		if c != nil && c.Identities[identity].Type == "none" {
			return fmt.Sprintf("identity %s, which sends none", identity), false
		}
		return fmt.Sprintf("identity %s in the binding", identity), false
	}
	save := fmt.Sprintf("%s = %s", src.Save, src.From.From)
	if src.From.Capture != "" {
		save += fmt.Sprintf(" capture %q", src.From.Capture)
	}
	return fmt.Sprintf("minted identity %s (%s, saved by step %s)", identity, save, src.Step), true
}
