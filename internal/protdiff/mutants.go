package protdiff

import (
	"cmp"
	"fmt"
	"path"
	"slices"
	"strings"

	"proctor/internal/gitrepo"
	"proctor/internal/model"
	"proctor/internal/strictyaml"
)

func mutantsPath(c *model.Config, configPath string) string {
	if c == nil || c.Mutation == nil || c.Mutation.Mutants == "" {
		return ""
	}
	return path.Dir(configPath) + "/" + c.Mutation.Mutants
}

type mutantSet struct {
	path    string
	list    []model.Mutant
	decoded bool
	problem string
	oid     string
}

const notThere = "it isn't there"

func sideProblems(what, base, baseProblem, head, headProblem string) string {
	var parts []string
	for _, side := range []struct{ name, path, problem string }{{"base", base, baseProblem}, {"head", head, headProblem}} {
		switch side.problem {
		case "":
		case notThere:
			parts = append(parts, fmt.Sprintf("the %s has no %s", side.name, side.path))
		default:
			parts = append(parts, fmt.Sprintf("the %s's %s doesn't decode as %s (%s)", side.name, side.path, what, side.problem))
		}
	}
	return strings.Join(parts, ", and ")
}

func decodeProblem(data []byte, root string, v any) string {
	if err := strictyaml.DecodeRoot(data, root, v); err != nil {
		return err.Error()
	}
	return ""
}

func readMutants(repo Source, tree map[string]gitrepo.Entry, c *model.Config, configPath string) (mutantSet, error) {
	p := mutantsPath(c, configPath)
	s := mutantSet{path: p}
	if p == "" {
		s.decoded = true
		return s, nil
	}
	e, ok := tree[p]
	if !ok || !e.Regular() {
		s.problem = notThere
		return s, nil
	}
	s.oid = e.OID
	data, err := repo.Blob(e.OID)
	if err != nil {
		return s, err
	}
	s.problem = decodeProblem(data, "mutants", &s.list)
	s.decoded = s.problem == ""
	return s, nil
}

func compareMutation(repo Source, bt, ht map[string]gitrepo.Entry, b, h *model.Config, configPath string) ([]Weakening, error) {
	var out []Weakening
	weaken := func(mutant, kind, format string, args ...any) {
		out = append(out, Weakening{Mutant: mutant, Kind: kind, Detail: fmt.Sprintf(format, args...)})
	}
	bm, hm := b.Mutation, h.Mutation
	switch {
	case bm == nil && hm == nil:
		return nil, nil
	case bm != nil && hm == nil:
		weaken("", "mutation_removed", "mutation was removed from %s; proctor mutate no longer has mutants to run", configPath)
	case bm != nil && hm != nil:
		if bm.Mutants != hm.Mutants {
			weaken("", "mutation_changed", "mutation.mutants %s became %s", orNone(bm.Mutants), orNone(hm.Mutants))
		}
	}
	bs, err := readMutants(repo, bt, b, configPath)
	if err != nil {
		return nil, err
	}
	hs, err := readMutants(repo, ht, h, configPath)
	if err != nil {
		return nil, err
	}
	if !bs.decoded || !hs.decoded {
		if bs.oid != hs.oid || bs.path != hs.path {
			out = append(out, Weakening{File: cmp.Or(hs.path, bs.path), Kind: "not_analysed", Detail: "the mutants file changed, but " + sideProblems("a list of mutants", bs.path, bs.problem, hs.path, hs.problem) + ", so its mutants weren't compared; read the file diff"})
		}
		return out, nil
	}
	head := map[string]model.Mutant{}
	for _, m := range hs.list {
		head[m.ID] = m
	}
	for _, was := range bs.list {
		now, ok := head[was.ID]
		if !ok && was.Harmless {
			weaken(was.ID, "mutant_removed", "the harmless edit (%s) was removed; proctor mutate no longer checks that the specifications accept it", was.Title)
			continue
		}
		if !ok {
			weaken(was.ID, "mutant_removed", "the mutant (%s) was removed; proctor mutate no longer checks that the specifications catch it", was.Title)
			continue
		}
		for _, d := range mutantChanges(was, now) {
			weaken(was.ID, "mutant_changed", "%s", d)
		}
	}
	return out, nil
}

func mutantChanges(b, h model.Mutant) []string {
	out := editChanges(b.Edits, h.Edits, b.Harmless && h.Harmless)
	if b.Harmless != h.Harmless {
		return append(out, harmlessChange(h.Harmless))
	}
	if !slices.Equal(b.KilledBy, h.KilledBy) {
		out = append(out, fmt.Sprintf("killed_by %s became %s; what must catch it changed", killedText(b.KilledBy), killedText(h.KilledBy)))
	}
	return out
}

func harmlessChange(now bool) string {
	if now {
		return "it became harmless; something had to catch it, and now nothing may"
	}
	return "it is no longer harmless; nothing was allowed to catch it, and now something must"
}

func editChanges(b, h []model.Edit, harmless bool) []string {
	var out []string
	changed := "the defect it plants changed"
	if harmless {
		changed = "the harmless edit changed"
	}
	if len(b) != len(h) {
		out = append(out, fmt.Sprintf("its edits went from %d to %d; %s", len(b), len(h), changed))
	}
	for i := 0; i < len(b) && i < len(h); i++ {
		be, he := b[i], h[i]
		var what []string
		if be.File != he.File {
			what = append(what, fmt.Sprintf("file %s became %s", be.File, he.File))
		}
		if be.Find != he.Find {
			what = append(what, "find changed")
		}
		if be.Replace != he.Replace {
			what = append(what, "replace changed")
		}
		if be.Times() != he.Times() {
			what = append(what, fmt.Sprintf("count %d became %d", be.Times(), he.Times()))
		}
		if lineText(be.Line) != lineText(he.Line) {
			what = append(what, fmt.Sprintf("line %s became %s", lineText(be.Line), lineText(he.Line)))
		}
		if len(what) > 0 {
			out = append(out, fmt.Sprintf("edits[%d]: %s; %s", i, strings.Join(what, ", "), changed))
		}
	}
	return out
}

func lineText(l *int) string {
	if l == nil {
		return "(none)"
	}
	return fmt.Sprint(*l)
}

func killedText(ks []model.Killer) string {
	if ks == nil {
		return "(any scenario)"
	}
	return "[" + model.KillerList(ks) + "]"
}

const ScenarioKillsNoMutant = "scenario_kills_no_mutant"

type Information struct {
	Kind     string `json:"kind"`
	Scenario string `json:"scenario,omitempty"`
	File     string `json:"file,omitempty"`
	Detail   string `json:"detail"`
}

func (in Information) Place() string {
	if in.Scenario != "" {
		return in.Scenario
	}
	return in.File
}

func uncaughtScenarios(repo Source, ht map[string]gitrepo.Entry, hc *model.Config, configPath string, changes []ScenarioChange, hs map[string]scenarioVersion) ([]Information, error) {
	if hc == nil {
		return nil, nil
	}
	ms, err := readMutants(repo, ht, hc, configPath)
	if err != nil || ms.path == "" || ms.oid == "" || !ms.decoded {
		return nil, err
	}
	named := map[string]bool{}
	for _, m := range ms.list {
		for _, k := range m.KilledBy {
			named[k.Scenario] = true
		}
	}
	var out []Information
	for _, c := range changes {
		if c.Change != "added" || named[c.ID] {
			continue
		}
		what := "scenario"
		if h := hs[c.ID].typed; h != nil && h.Case != nil {
			what = "table case"
		}
		out = append(out, Information{Kind: ScenarioKillsNoMutant, Scenario: c.ID,
			Detail: fmt.Sprintf("added %s %s isn't shown to catch any declared defect: no mutant in %s names it in killed_by; add a mutant it kills, with killed_by: [%s]", what, c.ID, ms.path, c.ID)})
	}
	return out, nil
}
