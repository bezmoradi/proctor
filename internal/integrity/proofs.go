package integrity

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/model"
)

const (
	proofRule        = "PRF-01"
	proofsRefuseRule = "PRF-05"
)

func (r *Report) ProofsRefusal() string {
	if r.Manifest == nil || len(r.Manifest.Proofs) == 0 {
		return ""
	}
	return fmt.Sprintf("%s: %s/%s lists %s under proofs, and an authoritative run can't settle proofs, so it doesn't start rather than leave them out; run proctor prove in local mode, and list the proofs in the manifest of a project no authoritative run reads",
		proofsRefuseRule, r.ProtectedRoot, r.Config.Manifest, plural.Count(len(r.Manifest.Proofs), "proof file"))
}

func (r *Report) loadProofs(src Source, manifestPath string, manifestTop *yaml.Node) {
	if r.nullProofs(manifestPath, manifestTop) {
		return
	}
	list := r.Manifest.Proofs
	if list != nil && len(list) == 0 {
		r.add(Invalid, proofRule, manifestPath, "proofs lists no files; list each proof file with an id and a path, or leave proofs out")
	}
	files, proofs := map[string]bool{}, map[string]string{}
	for i, e := range list {
		where := fmt.Sprintf("proofs[%d]", i)
		if r.manifestPartial && (e.ID == "" || e.Path == "") {
			continue
		}
		if !idPattern.MatchString(e.ID) {
			r.add(Invalid, "INT-02", manifestPath, "%s: invalid id %q; an id is a letter or digit, then up to 127 letters, digits, '.', '_' or '-'", where, e.ID)
		} else if files[e.ID] {
			r.add(Invalid, "INT-02", manifestPath, "%s: duplicate proof file id %q; give each proof file an id of its own", where, e.ID)
		}
		files[e.ID] = true
		if err := checkRelPath(e.Path); err != nil {
			r.add(Violation, "INT-01", manifestPath, "%s: %v; give the path relative to %s/, in clean form", where, err, r.ProtectedRoot)
			continue
		}
		full := r.ProtectedRoot + "/" + e.Path
		if r.listed[full] || full == r.ConfigPath || full == manifestPath {
			r.add(Invalid, "INT-02", manifestPath, "%s: %s is already the configuration, the manifest or a listed file; give the proofs a file of their own", where, full)
			continue
		}
		r.listed[full] = true
		r.loadProofFile(src, full, proofs)
	}
}

func (r *Report) nullProofs(p string, m *yaml.Node) bool {
	if m.Kind != yaml.MappingNode {
		return false
	}
	mark := len(r.Findings)
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == "proofs" {
			r.checkNullValues(p, &yaml.Node{Kind: yaml.MappingNode, Content: m.Content[i : i+2]}, "")
		}
	}
	return len(r.Findings) > mark
}

func (r *Report) loadProofFile(src Source, full string, seen map[string]string) {
	var file model.ProofFile
	top, whole := r.decode(src, full, &file, false)
	if top == nil {
		return
	}
	if r.nullProofs(full, top) {
		return
	}
	if whole && len(file.Proofs) == 0 {
		r.add(Invalid, proofRule, full, "the file lists no proofs; list at least one under proofs")
	}
	for i, p := range file.Proofs {
		where := fmt.Sprintf("proofs[%d]", i)
		if idPattern.MatchString(p.ID) {
			where += " (" + p.ID + ")"
		}
		if whole {
			r.checkProof(full, where, p, seen)
		}
		p.File = full
		r.Proofs = append(r.Proofs, p)
	}
}

func (r *Report) checkProof(full, where string, p model.Proof, seen map[string]string) {
	if !idPattern.MatchString(p.ID) {
		r.add(Invalid, proofRule, full, "%s: invalid id %q; an id is a letter or digit, then up to 127 letters, digits, '.', '_' or '-'", where, p.ID)
	} else if first, dup := seen[p.ID]; dup {
		r.add(Invalid, proofRule, full, "%s: %s already holds a proof with this id; give each proof an id of its own", where, first)
	} else {
		seen[p.ID] = full
	}
	if strings.TrimSpace(p.Name) == "" {
		r.add(Invalid, proofRule, full, "%s: name is required; say in words what the proof shows", where)
	}
	if strings.TrimSpace(p.Function) == "" {
		r.add(Invalid, proofRule, full, "%s: function is required; give the function's folder from the repository's top level and its name, such as internal/billing.Charge", where)
	}
	if name, function, ok := LanguageOf(p.Function); ok {
		r.checkLanguage(full, where, name, function)
	}
	if len(p.Ensures) == 0 {
		r.add(Invalid, proofRule, full, "%s: ensures is required; list at least one rule the function must meet, such as \"result >= 0\"", where)
	}
	if p.Requires != nil && len(p.Requires) == 0 {
		r.add(Invalid, proofRule, full, "%s: requires lists no rules; leave it out when every input is allowed", where)
	}
	r.checkRules(full, where, "requires", p.Requires)
	r.checkRules(full, where, "ensures", p.Ensures)
	if p.Refuses != nil && len(p.Refuses) == 0 {
		r.add(Invalid, proofRule, full, "%s: refuses lists no wrong results; leave it out when there is none to name", where)
	}
	r.checkRules(full, where, "refuses", p.Refuses)
	if p.Loops != nil && len(p.Loops) == 0 {
		r.add(Invalid, proofRule, full, "%s: loops lists no loops; leave it out when no loop needs a rule", where)
	}
	for i, l := range p.Loops {
		r.checkProofLoop(full, where, fmt.Sprintf("loops[%d]", i), l)
	}
	if p.Mutants != nil && len(p.Mutants) == 0 {
		r.add(Invalid, proofRule, full, "%s: mutants lists no mutants; leave it out when there is none to plant", where)
	}
	r.checkProofMutants(full, where, p)
}

func (r *Report) checkProofMutants(full, where string, p model.Proof) {
	var g mutantFindings
	defer g.report(r, proofRule, full)
	seen := map[string]int{}
	for i, mu := range p.Mutants {
		at := fmt.Sprintf("%s: mutants[%d]", where, i)
		who := mutantRef{at, fmt.Sprintf("mutants[%d]", i)}
		first, dup := seen[mu.ID]
		switch {
		case !idPattern.MatchString(mu.ID):
			g.add(who, "invalid id %q; an id is a letter or digit, then up to 127 letters, digits, '.', '_' or '-'", mu.ID)
		case dup:
			g.add(who, "id %s is also used by mutants[%d]; give one of them another id", mu.ID, first)
		default:
			seen[mu.ID] = i
			who = mutantRef{where + ": mutant " + mu.ID, mu.ID}
		}
		r.checkPlanted(&g, who, mu.Title, mu.Edits)
		if mu.Harmless && mu.KilledBy != nil {
			g.add(who, harmlessOrKilled)
			continue
		}
		if mu.KilledBy != nil && len(mu.KilledBy) == 0 {
			g.add(who, "killed_by lists no rules; leave it out if any rule of ensures may kill the mutant")
		}
		for j, rule := range mu.KilledBy {
			switch {
			case slices.Index(mu.KilledBy, rule) < j:
				g.add(who, "killed_by names the rule %q twice; name it once", rule)
			case !slices.Contains(p.Ensures, rule):
				g.add(who, "killed_by names %q, which isn't a rule of the proof's ensures (%s); write the rule as ensures has it, or remove it", rule, quotedList(p.Ensures))
			}
		}
	}
}

func quotedList(texts []string) string {
	out := make([]string, len(texts))
	for i, t := range texts {
		out[i] = strconv.Quote(t)
	}
	return strings.Join(out, ", ")
}

func (r *Report) checkProofLoop(full, where, key string, l model.ProofLoop) {
	if strings.TrimSpace(l.Loop) == "" {
		r.add(Invalid, proofRule, full, "%s: %s: loop is required; give the first line of the loop as the code has it, from for to before the brace, such as \"for lo < hi\"", where, key)
	}
	switch {
	case l.Keeps == nil && l.Decreases == "":
		r.add(Invalid, proofRule, full, "%s: %s: keeps or decreases is required; keeps lists the rules every turn keeps, and decreases is a whole number that falls with every turn", where, key)
	case l.Keeps != nil && len(l.Keeps) == 0:
		r.add(Invalid, proofRule, full, "%s: %s: keeps lists no rules; leave it out when decreases is enough", where, key)
	}
	r.checkRules(full, where, key+".keeps", l.Keeps)
	if l.Decreases != "" && strings.TrimSpace(l.Decreases) == "" {
		r.add(Invalid, proofRule, full, "%s: %s: decreases is empty; write a whole number that falls with every turn, or leave it out", where, key)
	}
}

func (r *Report) checkRules(full, where, key string, rules []string) {
	for i, text := range rules {
		if strings.TrimSpace(text) == "" {
			r.add(Invalid, proofRule, full, "%s: %s[%d] is empty; write a rule, or remove the entry", where, key, i)
		}
	}
}

func LanguageOf(function string) (driver, name string, ok bool) {
	return strings.Cut(function, ":")
}

func (r *Report) checkLanguage(full, where, name, function string) {
	d, ok := r.Config.Drivers[name]
	switch {
	case !ok:
		r.add(Invalid, "INT-12", full, "%s: function names driver %q, which proctor.yaml doesn't configure; add the driver that reads the language under drivers, or name a Go function without a colon", where, name)
	case d.Official != "" || !d.Repository():
		r.add(Invalid, "INT-12", full, "%s: function names driver %q, an official driver, and none of those reads functions; name a repository driver with the operations translate and run", where, name)
	case d.Operations["translate"] != kindObserve || d.Operations["run"] != kindObserve:
		r.add(Invalid, "INT-12", full, "%s: function names driver %q, which doesn't read functions; that needs operations: { translate: observe, run: observe }", where, name)
	case len(d.Command) == 0:
		r.add(Invalid, "INT-12", full, "%s: function names driver %q, which has only an image; proctor prove runs it on this machine, where the source is, so give the driver a command", where, name)
	}
	if strings.TrimSpace(function) == "" {
		r.add(Invalid, proofRule, full, "%s: function names no function after %q; give what the driver finds it by, such as %s:shop/price.py:discount", where, name+":", name)
	}
}
