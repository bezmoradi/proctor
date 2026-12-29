package integrity

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"proctor/internal/gitrepo"
	"proctor/internal/model"
	"proctor/internal/strictyaml"
)

const (
	mutantRule       = "MUT-01"
	harmlessOrKilled = "harmless and killed_by contradict each other, since nothing may catch a harmless edit; keep one of them"
)

type FileState struct {
	Listed  bool
	Regular bool
	Exec    bool
	Kind    string
}

func (r *Report) loadMutation(src Source, c *model.Config) {
	m := c.Mutation
	if m == nil {
		return
	}
	p := r.ConfigPath
	switch {
	case m.Mutants == "":
		r.add(Invalid, mutantRule, p, "mutation.mutants is required")
		return
	case checkRelPath(m.Mutants) != nil:
		r.add(Invalid, mutantRule, p, "mutation.mutants: %v; give a path relative to %s/", checkRelPath(m.Mutants), r.ProtectedRoot)
		return
	}
	full := r.ProtectedRoot + "/" + m.Mutants
	if full == r.ConfigPath || full == r.ProtectedRoot+"/"+c.Manifest || r.listed[full] {
		r.add(Invalid, mutantRule, p, "mutation.mutants names %s, which is already the configuration, the manifest or a specification; give the mutants a file of their own", full)
		return
	}
	r.MutantsPath = full
	data, ok, err := src.ReadFile(full)
	switch {
	case err != nil:
		r.add(Invalid, mutantRule, full, "cannot read the mutants file: %v", err)
		return
	case !ok:
		r.add(Invalid, mutantRule, full, "the mutants file named in %s isn't there; create it, or correct the path", p)
		return
	}
	r.Hashes[full] = sha(data)
	var mutants []model.Mutant
	if err := strictyaml.DecodeRoot(data, "mutants", &mutants); err != nil {
		r.addYAML(mutantRule, full, err, "")
		return
	}
	if doc, err := strictyaml.Parse(data); err == nil && len(doc.Content) > 0 && doc.Content[0].Kind != yaml.SequenceNode {
		r.add(Invalid, mutantRule, full, "the mutants file must be a list of mutants")
		return
	}
	r.checkMutants(full, mutants)
	r.Mutants = mutants
}

type mutantFindings struct {
	order []string
	who   map[string][]mutantRef
}

type mutantRef struct{ where, short string }

func (f *mutantFindings) add(who mutantRef, format string, args ...any) {
	text := fmt.Sprintf(format, args...)
	if f.who == nil {
		f.who = map[string][]mutantRef{}
	}
	if _, ok := f.who[text]; !ok {
		f.order = append(f.order, text)
	}
	f.who[text] = append(f.who[text], who)
}

func (f *mutantFindings) report(r *Report, rule, p string) {
	for _, text := range f.order {
		who := f.who[text]
		if len(who) == 1 {
			r.add(Invalid, rule, p, "%s: %s", who[0].where, text)
			continue
		}
		names := make([]string, len(who))
		for i, w := range who {
			names[i] = w.short
		}
		r.add(Invalid, rule, p, "%s (%d mutants: %s)", text, len(who), strings.Join(names, ", "))
	}
}

func (r *Report) checkMutants(p string, mutants []model.Mutant) {
	if len(mutants) == 0 {
		r.add(Invalid, mutantRule, p, "the mutants file lists no mutants; list at least one")
	}
	scenarios := map[string]*model.Scenario{}
	for _, f := range r.Specs {
		for i := range f.Spec.Scenarios {
			sc := &f.Spec.Scenarios[i]
			scenarios[sc.ID] = sc
		}
	}
	var g mutantFindings
	defer g.report(r, mutantRule, p)
	seen := map[string]int{}
	folded := map[string]int{}
	for i, mu := range mutants {
		at := fmt.Sprintf("mutants[%d]", i)
		who := mutantRef{at, at}
		lower := strings.ToLower(mu.ID)
		switch {
		case !model.ID.MatchString(mu.ID):
			who = mutantRef{fmt.Sprintf("%s (id %q)", at, mu.ID), fmt.Sprintf("%s %q", at, mu.ID)}
			g.add(who, "the id must be 1 to 128 letters, digits, '.', '_' and '-', starting with a letter or digit, as a scenario's id is")
		case lower == model.BaselineID:
			who = mutantRef{fmt.Sprintf("%s (id %s)", at, mu.ID), fmt.Sprintf("%s %s", at, mu.ID)}
			g.add(who, "the id is the name of the unchanged copy, which PROCTOR_MUTANT and the report call %s; give the mutant another id", model.BaselineID)
		case seen[mu.ID] > 0:
			g.add(who, "id %s is also used by mutants[%d]; give one of them another id", mu.ID, seen[mu.ID]-1)
		case folded[lower] > 0:
			other := mutants[folded[lower]-1].ID
			g.add(who, "id %s differs from mutants[%d]'s %s only in letter case; give one of them another id, since a case-insensitive file system, which holds each copy's logs, and a script that lower-cases PROCTOR_MUTANT take them for one", mu.ID, folded[lower]-1, other)
		default:
			seen[mu.ID] = i + 1
			folded[lower] = i + 1
			who = mutantRef{"mutant " + mu.ID, mu.ID}
		}
		r.checkPlanted(&g, who, mu.Title, mu.Edits)
		if mu.Harmless && mu.KilledBy != nil {
			g.add(who, harmlessOrKilled)
			continue
		}
		if mu.KilledBy != nil && len(mu.KilledBy) == 0 {
			g.add(who, "killed_by lists no scenarios; leave it out if any scenario may kill the mutant")
		}
		r.checkKillers(&g, who, mu.KilledBy, scenarios)
	}
}

func (r *Report) checkKillers(g *mutantFindings, who mutantRef, killers []model.Killer, scenarios map[string]*model.Scenario) {
	for i, k := range killers {
		if slices.Index(killers, k) < i {
			g.add(who, "killed_by names %s twice; name it once", k)
			continue
		}
		if j := slices.IndexFunc(killers, func(other model.Killer) bool { return other != k && other.Covers(k) }); j >= 0 {
			g.add(who, "killed_by names %s beside %s, which covers it, so that any failure there counts; keep one of them", k, killers[j])
			continue
		}
		sc := scenarios[k.Scenario]
		if sc == nil {
			if !r.Incomplete() {
				g.add(who, "killed_by names %q, which isn't a scenario or table case of the listed specifications; correct the id, or remove it", k.Scenario)
			}
			continue
		}
		if k.Step == "" || r.Incomplete() {
			continue
		}
		at := slices.IndexFunc(sc.Steps, func(st model.Step) bool { return st.ID == k.Step })
		if at < 0 {
			ids := make([]string, len(sc.Steps))
			for i, st := range sc.Steps {
				ids[i] = st.ID
			}
			g.add(who, "killed_by names step %q, which isn't one of %s's steps (%s); correct it, or name the scenario alone", k.Step, k.Scenario, strings.Join(ids, ", "))
			continue
		}
		st := sc.Steps[at]
		var checks []string
		for _, c := range st.Expect.Checks() {
			checks = append(checks, c.String())
		}
		switch {
		case k.Check == "":
		case st.Never != nil:
			g.add(who, "killed_by names check %q of %s step %s, a never step, whose checks fail only all together; name the step without a check", k.Check, k.Scenario, k.Step)
		case !slices.Contains(checks, k.Check):
			g.add(who, "killed_by names check %q, which isn't one of %s step %s's checks (%s); correct it, or name the step without a check", k.Check, k.Scenario, k.Step, strings.Join(checks, ", "))
		}
	}
}

func (r *Report) checkPlanted(g *mutantFindings, who mutantRef, title string, edits []model.Edit) {
	if strings.TrimSpace(title) == "" {
		g.add(who, "title is required")
	}
	if len(edits) == 0 {
		g.add(who, "edits lists no edits; give at least one")
	}
	for j, e := range edits {
		ew := fmt.Sprintf("edits[%d]", j)
		switch err := checkRelPath(e.File); {
		case err != nil:
			g.add(who, "%s: file: %v; give a path relative to the repository root", ew, err)
		case strings.HasPrefix(e.File, r.ProtectedRoot+"/"):
			g.add(who, "%s: %s is under %s/, which holds the specifications, Proctor's configuration and the environment scripts; a mutant edits the application, never those", ew, e.File, r.ProtectedRoot)
		case Protected(e.File, r.ProtectedRoot, nil):
			g.add(who, "%s: %s is protected whatever protected_paths says; a mutant edits the application, never the workflows under .github/, CODEOWNERS, .gitattributes, .gitmodules or .lfsconfig", ew, e.File)
		}
		switch {
		case e.Find == "":
			g.add(who, "%s: find is empty; give the text to change", ew)
		case e.Find == e.Replace:
			g.add(who, "%s: replace is the same as find, so the edit changes nothing; give the changed text", ew)
		}
		if e.Count != nil && *e.Count < 1 {
			g.add(who, "%s: count must be 1 or more, got %d", ew, *e.Count)
		}
		if e.Line != nil {
			switch {
			case *e.Line < 1:
				g.add(who, "%s: line must be 1 or more, got %d", ew, *e.Line)
			case e.Times() != 1:
				g.add(who, "%s: line picks one match, so count must be 1 or left out, got %d", ew, e.Times())
			}
		}
	}
}

type editedFiles struct {
	*Report
	src     Source
	state   func(p string) (FileState, error)
	lines   bool
	checked map[string]error
}

func (r *Report) ListsMutants() bool {
	return r.Config != nil && r.Config.Mutation != nil || slices.ContainsFunc(r.Proofs, func(p model.Proof) bool { return len(p.Mutants) > 0 })
}

func (r *Report) CheckMutantFiles(src Source, state func(p string) (FileState, error), lines bool) {
	files := editedFiles{Report: r, src: src, state: state, lines: lines, checked: map[string]error{}}
	var g mutantFindings
	for _, mu := range r.Mutants {
		files.check(&g, mutantRef{"mutant " + mu.ID, mu.ID}, mu.Edits)
	}
	g.report(r, mutantRule, r.MutantsPath)
	for _, p := range r.Proofs {
		var g mutantFindings
		for _, mu := range p.Mutants {
			files.check(&g, mutantRef{fmt.Sprintf("proof %s mutant %s", p.ID, mu.ID), mu.ID}, mu.Edits)
		}
		g.report(r, proofRule, p.File)
	}
}

func (f *editedFiles) usable(p string) error {
	if err, known := f.checked[p]; known {
		return err
	}
	st, err := f.state(p)
	switch {
	case err != nil:
		err = fmt.Errorf("%s: %w", p, err)
	case !st.Listed:
		err = fmt.Errorf("%s isn't tracked by Git, nor an untracked file Git doesn't ignore, so it isn't in the copy a mutant is built from; add it to Git, or stop ignoring it", p)
	case !st.Regular:
		err = fmt.Errorf("%s is a %s; a mutant edits only regular files, so name the file itself", p, st.Kind)
	}
	f.checked[p] = err
	return err
}

func (f *editedFiles) check(g *mutantFindings, who mutantRef, edits []model.Edit) {
	byFile := map[string][]int{}
	var order []string
	told := map[string]bool{}
	for j, e := range edits {
		if checkRelPath(e.File) != nil || Protected(e.File, f.ProtectedRoot, nil) {
			continue
		}
		if err := f.usable(e.File); err != nil {
			if !told[e.File] {
				told[e.File] = true
				g.add(who, "%v", err)
			}
			continue
		}
		if !f.lines || e.Find == "" || e.Times() < 1 || e.Line != nil && *e.Line < 1 {
			continue
		}
		if byFile[e.File] == nil {
			order = append(order, e.File)
		}
		byFile[e.File] = append(byFile[e.File], j)
	}
	for _, name := range order {
		data, ok, err := f.src.ReadFile(name)
		if err != nil || !ok {
			g.add(who, "cannot read %s to check its edits; make it a readable file", name)
			continue
		}
		var es []model.Edit
		for _, j := range byFile[name] {
			es = append(es, edits[j])
		}
		if _, err := model.ApplyEdits(string(data), es, byFile[name]); err != nil {
			g.add(who, "%s: %v", name, err)
		}
	}
}

func WorkTreeState(root string, listed map[string]bool) func(p string) (FileState, error) {
	real, rootErr := filepath.EvalSymlinks(root)
	return func(p string) (FileState, error) {
		if rootErr != nil {
			return FileState{}, rootErr
		}
		if !listed[p] {
			return FileState{}, nil
		}
		st := FileState{Listed: true}
		full := filepath.Join(real, filepath.FromSlash(p))
		fi, err := os.Lstat(full)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			st.Kind = kindDeleted
			return st, nil
		case err != nil:
			return st, err
		}
		st.Kind = describeKind(fi.Mode())
		if !fi.Mode().IsRegular() {
			return st, nil
		}
		resolved, err := filepath.EvalSymlinks(full)
		if err != nil {
			return st, err
		}
		if resolved != full {
			st.Kind = kindUnderLink
			return st, nil
		}
		st.Regular, st.Exec = true, fi.Mode().Perm()&0o111 != 0
		return st, nil
	}
}

func (s *CommitSource) FileState(p string) (FileState, error) {
	return treeState(s.tree, p), nil
}

func treeState(tree map[string]gitrepo.Entry, p string) FileState {
	e, ok := tree[p]
	if !ok {
		return FileState{}
	}
	return FileState{Listed: true, Regular: e.Regular(), Exec: e.Mode == "100755", Kind: kindOf(e)}
}

func dedupeStrings(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
