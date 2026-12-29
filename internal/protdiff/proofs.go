package protdiff

import (
	"fmt"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/gitrepo"
	"proctor/internal/model"
	"proctor/internal/strictyaml"
)

const (
	proofPlace       = "proof"
	rulesAreCompared = "Proctor compares rules as text and can't tell whether"
)

type proofSide struct {
	name     string
	tree     map[string]gitrepo.Entry
	manifest *model.Manifest
	found    bool
}

func (s proofSide) unknown() bool { return s.found && s.manifest == nil }

type proofVersion struct {
	file  string
	proof model.Proof
}

type proofSet struct {
	byID     map[string]proofVersion
	listed   map[string]bool
	unparsed map[string]bool
	dups     []duplicate
}

func compareProofs(repo Source, configPath string, base, head proofSide) ([]Weakening, []ExpectationChange, error) {
	root := path.Dir(configPath)
	if base.unknown() || head.unknown() {
		ws, err := proofsUnknown(repo, configPath, base, head)
		return ws, nil, err
	}
	bs, err := readProofs(repo, base, root)
	if err != nil {
		return nil, nil, err
	}
	hs, err := readProofs(repo, head, root)
	if err != nil {
		return nil, nil, err
	}
	var ws []Weakening
	var es []ExpectationChange
	for _, d := range []struct {
		side string
		set  proofSet
	}{{base.name, bs}, {head.name, hs}} {
		for _, x := range d.set.dups {
			ws = append(ws, Weakening{Proof: x.id, Kind: "not_analysed",
				Detail: fmt.Sprintf("the %s holds proof id %s more than once, in %s and %s, so only one of them was compared and a weakening in another may not be listed; validation refuses it (PRF-01); read the file diff", d.side, x.id, x.first, x.again)})
		}
		for _, p := range slices.Sorted(maps.Keys(d.set.unparsed)) {
			if be, he := base.tree[p], head.tree[p]; bs.listed[p] && hs.listed[p] && be.OID == he.OID && be.Mode == he.Mode {
				continue
			}
			ws = append(ws, Weakening{File: p, Kind: "not_analysed",
				Detail: fmt.Sprintf("the %s's copy doesn't decode as a proof file, so its proofs weren't compared or listed as removed or added; read the file diff", d.side)})
		}
	}
	renamed := pairProofIDs(bs.byID, hs.byID)
	for _, id := range slices.Sorted(maps.Keys(bs.byID)) {
		b := bs.byID[id]
		now := id
		if to, ok := renamed[id]; ok {
			now = to
			es = append(es, proofChange(now, "id", id, now))
		}
		h, ok := hs.byID[now]
		switch {
		case ok:
			w, e := compareProof(now, b, h)
			ws, es = append(ws, w...), append(es, e...)
		case !hs.unparsed[b.file]:
			ws = append(ws, Weakening{Proof: id, Kind: "proof_removed",
				Detail: fmt.Sprintf("the proof of %s and its %s were removed%s", b.proof.Function, plural.Count(len(b.proof.Ensures), "rule"), unlistedProofNote(b.file, head.tree, hs.listed))})
		}
	}
	kept := map[string]bool{}
	for _, to := range renamed {
		kept[to] = true
	}
	for _, id := range slices.Sorted(maps.Keys(hs.byID)) {
		h := hs.byID[id]
		if _, ok := bs.byID[id]; !ok && !kept[id] && !bs.unparsed[h.file] {
			es = append(es, proofChange(id, "proof", "(none)", proofText(h.proof)))
		}
	}
	return ws, es, nil
}

func readProofs(repo Source, side proofSide, root string) (proofSet, error) {
	set := proofSet{byID: map[string]proofVersion{}, listed: map[string]bool{}, unparsed: map[string]bool{}}
	if side.manifest == nil {
		return set, nil
	}
	for _, entry := range side.manifest.Proofs {
		p := root + "/" + entry.Path
		if set.listed[p] {
			continue
		}
		set.listed[p] = true
		e, ok := side.tree[p]
		if !ok || !e.Regular() {
			continue
		}
		data, err := repo.Blob(e.OID)
		if err != nil {
			return proofSet{}, err
		}
		var file model.ProofFile
		if strictyaml.Decode(data, &file) != nil {
			set.unparsed[p] = true
			continue
		}
		for _, proof := range file.Proofs {
			if first, dup := set.byID[proof.ID]; dup {
				set.dups = append(set.dups, duplicate{id: proof.ID, first: first.file, again: p})
				continue
			}
			set.byID[proof.ID] = proofVersion{file: p, proof: proof}
		}
	}
	return set, nil
}

func proofsUnknown(repo Source, configPath string, sides ...proofSide) ([]Weakening, error) {
	var unknown []string
	possible := false
	for _, s := range sides {
		if s.unknown() {
			unknown = append(unknown, s.name)
		}
		may, err := mayHoldProofs(repo, s.tree, configPath)
		if err != nil {
			return nil, err
		}
		possible = possible || may
	}
	if !possible {
		return nil, nil
	}
	return []Weakening{{Kind: "not_analysed",
		Detail: fmt.Sprintf("which proof files the %s %s is unknown, since %s configuration or manifest can't be read, so no proof was compared; read the file diff",
			strings.Join(unknown, " and the "), plural.Word(len(unknown), "lists", "list"), plural.Word(len(unknown), "its", "their"))}}, nil
}

func mayHoldProofs(repo Source, tree map[string]gitrepo.Entry, configPath string) (bool, error) {
	for _, p := range slices.Sorted(maps.Keys(tree)) {
		if !scenarioFile(p, tree[p], path.Dir(configPath), configPath, "", nil) {
			continue
		}
		data, err := repo.Blob(tree[p].OID)
		if err != nil {
			return false, err
		}
		var doc yaml.Node
		if yaml.Unmarshal(data, &doc) != nil || mappingValue(&doc, "proofs") != nil {
			return true, nil
		}
	}
	return false, nil
}

func pairProofIDs(base, head map[string]proofVersion) map[string]string {
	added := map[string][]string{}
	for _, id := range slices.Sorted(maps.Keys(head)) {
		if _, ok := base[id]; !ok {
			claim := proofClaim(head[id].proof)
			added[claim] = append(added[claim], id)
		}
	}
	out := map[string]string{}
	for _, id := range slices.Sorted(maps.Keys(base)) {
		if _, ok := head[id]; ok {
			continue
		}
		claim := proofClaim(base[id].proof)
		if same := added[claim]; len(same) > 0 {
			out[id], added[claim] = same[0], same[1:]
		}
	}
	return out
}

func proofClaim(p model.Proof) string {
	rules := func(list []string) []string { return slices.Compact(slices.Sorted(slices.Values(list))) }
	return canonical([]any{p.Function, rules(p.Requires), rules(p.Ensures), rules(p.Refuses)})
}

func compareProof(id string, b, h proofVersion) ([]Weakening, []ExpectationChange) {
	var ws []Weakening
	var es []ExpectationChange
	weaken := func(kind, format string, args ...any) {
		ws = append(ws, Weakening{Proof: id, Kind: kind, Detail: fmt.Sprintf(format, args...)})
	}
	if b.proof.Function != h.proof.Function {
		weaken("proof_function_changed", "function %s became %s, so the proof no longer shows anything about %s", b.proof.Function, h.proof.Function, b.proof.Function)
	}
	lost, gained := ruleChanges(b.proof.Requires, h.proof.Requires)
	if len(lost) == len(gained) {
		for i := range lost {
			weaken("proof_requires_changed", "requires %q became %q; %s the proof still covers every input it did, so judge it", lost[i], gained[i], rulesAreCompared)
		}
	} else {
		for _, rule := range gained {
			weaken("proof_requires_added", "requires gained %q, so the proof no longer covers an input that breaks it", rule)
		}
		for _, rule := range lost {
			es = append(es, proofChange(id, "requires", strconv.Quote(rule), "(none)"))
		}
	}
	lost, gained = ruleChanges(b.proof.Ensures, h.proof.Ensures)
	if len(lost) == len(gained) {
		for i := range lost {
			weaken("proof_ensures_changed", "ensures %q became %q; %s the new one asks for as much, so judge it", lost[i], gained[i], rulesAreCompared)
		}
	} else {
		for _, rule := range lost {
			weaken("proof_ensures_removed", "ensures lost %q, so this proof no longer shows that it holds", rule)
		}
		for _, rule := range gained {
			es = append(es, proofChange(id, "ensures", "(none)", strconv.Quote(rule)))
		}
	}
	lost, gained = ruleChanges(b.proof.Refuses, h.proof.Refuses)
	if len(lost) == len(gained) {
		for i := range lost {
			weaken("proof_refuses_changed", "refuses %q became %q; %s the new one describes the same wrong results, so judge it", lost[i], gained[i], rulesAreCompared)
		}
	} else {
		for _, rule := range lost {
			weaken("proof_refuses_removed", "refuses lost %q, so nothing checks any longer that ensures refuses this wrong result", rule)
		}
		for _, rule := range gained {
			es = append(es, proofChange(id, "refuses", "(none)", strconv.Quote(rule)))
		}
	}
	for _, was := range b.proof.Mutants {
		i := slices.IndexFunc(h.proof.Mutants, func(m model.ProofMutant) bool { return m.ID == was.ID })
		if i < 0 {
			gone := "the mutant (%s) was removed; proctor prove --mutate no longer shows whether the proof notices it"
			if was.Harmless {
				gone = "the harmless edit (%s) was removed; proctor prove --mutate no longer shows whether the proof accepts it"
			}
			ws = append(ws, Weakening{Proof: id, Mutant: was.ID, Kind: "proof_mutant_removed", Detail: fmt.Sprintf(gone, was.Title)})
			continue
		}
		for _, d := range proofMutantChanges(was, h.proof.Mutants[i]) {
			ws = append(ws, Weakening{Proof: id, Mutant: was.ID, Kind: "proof_mutant_changed", Detail: d})
		}
	}
	for _, now := range h.proof.Mutants {
		if !slices.ContainsFunc(b.proof.Mutants, func(m model.ProofMutant) bool { return m.ID == now.ID }) {
			es = append(es, proofChange(id, "mutants", "(none)", mutantText(now)))
		}
	}
	if b.proof.Name != h.proof.Name {
		es = append(es, proofChange(id, "name", strconv.Quote(b.proof.Name), strconv.Quote(h.proof.Name)))
	}
	if b.file != h.file {
		es = append(es, proofChange(id, "file", b.file, h.file))
	}
	return ws, es
}

func proofMutantChanges(b, h model.ProofMutant) []string {
	out := editChanges(b.Edits, h.Edits, b.Harmless && h.Harmless)
	if b.Harmless != h.Harmless {
		return append(out, harmlessChange(h.Harmless))
	}
	if !slices.Equal(b.KilledBy, h.KilledBy) {
		out = append(out, fmt.Sprintf("killed_by %s became %s; what must catch it changed", rulesText(b.KilledBy), rulesText(h.KilledBy)))
	}
	return out
}

func rulesText(rules []string) string {
	if rules == nil {
		return "(any rule)"
	}
	return `["` + strings.Join(rules, `", "`) + `"]`
}

func ruleChanges(base, head []string) (lost, gained []string) {
	without := func(list, other []string) []string {
		var out []string
		for _, rule := range list {
			if !slices.Contains(other, rule) && !slices.Contains(out, rule) {
				out = append(out, rule)
			}
		}
		return out
	}
	return without(base, head), without(head, base)
}

func proofChange(id, what, from, to string) ExpectationChange {
	return ExpectationChange{Scenario: proofPlace, Step: id, What: what, From: from, To: to}
}

func proofText(p model.Proof) string {
	quoted := func(rules []string) string {
		out := make([]string, len(rules))
		for i, rule := range rules {
			out[i] = strconv.Quote(rule)
		}
		return strings.Join(out, " and ")
	}
	text := p.Function
	if len(p.Requires) > 0 {
		text += " requires " + quoted(p.Requires) + ","
	}
	text += " ensures " + quoted(p.Ensures)
	if len(p.Refuses) > 0 {
		text += ", refuses " + quoted(p.Refuses)
	}
	if len(p.Mutants) > 0 {
		planted := make([]string, len(p.Mutants))
		for i, m := range p.Mutants {
			planted[i] = mutantText(m)
		}
		text += ", mutants " + strings.Join(planted, " and ")
	}
	return text
}

func mutantText(m model.ProofMutant) string {
	if m.Harmless {
		return fmt.Sprintf("%s (%s, harmless)", m.ID, m.Title)
	}
	return fmt.Sprintf("%s (%s)", m.ID, m.Title)
}

func unlistedProofNote(p string, tree map[string]gitrepo.Entry, listed map[string]bool) string {
	if e, ok := tree[p]; !ok || !e.Regular() || listed[p] {
		return ""
	}
	return ": the manifest no longer lists " + p + ", which is still there, so proctor prove no longer reads it; validation refuses a YAML file the manifest doesn't list (INT-05)"
}
