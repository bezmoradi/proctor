package integrity

import (
	"fmt"
	"maps"
	"slices"

	"proctor/internal/model"
)

const mintedRule = "AUTH-08"

func (r *Report) checkMintedIdentity(p, name string, id model.IdentityType) {
	if !id.Minted {
		return
	}
	if id.Type != "bearer" {
		r.add(Invalid, mintedRule, p, "identity %q is minted, which needs type bearer: the credential a step saves for it is sent as a bearer token; give it type: bearer", name)
	}
	if len(id.Variants) > 0 || len(id.AcceptedVariants) > 0 {
		r.add(Invalid, "AUTH-06", p, "identity %q is minted, so the binding gives it no credential to vary; to check that the application refuses a credential it issued, such as a revoked one, send it with the minted identity and expect 401 or 403", name)
	}
}

func (r *Report) checkMinted(p string, sc *model.Scenario, c *model.Config) {
	minted := map[string]string{}
	for _, at := range stepsOf(p, sc) {
		st := at.step
		where := fmt.Sprintf("%s (%s)", at.label, st.ID)
		shared := sc.Case != nil && (at.setup || at.teardown)
		r.quietly(at.quiet, func() {
			for _, id := range c.IdentitiesOf(st) {
				if !c.Identities[id.Name].Minted || c.FixtureFed(id.Name) {
					continue
				}
				where := id.In(where)
				switch {
				case shared && at.setup:
					r.add(Invalid, mintedRule, p, "%s: identity %q is minted, and a table's setup runs once for all its rows, so its credential would cross rows; use it in each row's steps, after the step that saves it", where, id.Name)
				case shared:
					r.add(Invalid, mintedRule, p, "%s: identity %q is minted, and a table's teardown runs once after the last row, outside every row whose step saved its credential; use an identity whose credential comes from the binding, or one a fixture step saves", where, id.Name)
				case minted[id.Name] == "":
					r.add(Invalid, mintedRule, p, "%s: identity %q is minted, but no earlier step of this %s saves its credential; give the step that obtains it a save with secret: true and credential_for: %s, since a minted credential lasts only for the scenario or table row whose step saved it", where, id.Name, scopeName(sc), id.Name)
				}
			}
			for _, name := range slices.Sorted(maps.Keys(st.Save)) {
				sv := st.Save[name]
				if sv.CredentialFor == "" {
					continue
				}
				if r.checkScenarioSavesFixtureCredential(p, where, name, sv.CredentialFor, c) {
					continue
				}
				id, declared := c.Identities[sv.CredentialFor]
				switch {
				case !declared:
					r.add(Invalid, mintedRule, p, "%s: save %s: credential_for names identity %q, which proctor.yaml doesn't declare; declare it under identities with minted: true, or name a declared one", where, name, sv.CredentialFor)
				case !id.Minted:
					r.add(Invalid, mintedRule, p, "%s: save %s: identity %q isn't minted, so its credential comes from the binding; declare it with minted: true in proctor.yaml to take its credential from this save", where, name, sv.CredentialFor)
				}
				if !sv.Secret {
					r.add(Invalid, mintedRule, p, "%s: save %s: a credential must be saved with secret: true, so that Proctor hides it everywhere it writes", where, name)
				}
				switch prev := minted[sv.CredentialFor]; {
				case shared:
					r.add(Invalid, mintedRule, p, "%s: save %s: a table's setup and teardown run once for all its rows, so a credential saved there would cross rows; save it in each row's steps", where, name)
				case prev != "":
					r.add(Invalid, mintedRule, p, "%s: save %s: identity %q's credential is already saved %s; save it once in each %s, and declare another minted identity for a second credential", where, name, sv.CredentialFor, prev, scopeName(sc))
				default:
					minted[sv.CredentialFor] = fmt.Sprintf("as %s by %s", name, where)
				}
			}
		})
	}
}

func scopeName(sc *model.Scenario) string {
	if sc.Case != nil {
		return "table row"
	}
	return "scenario"
}
