package integrity

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/bezmoradi/proctor/protocol/refs"
	"proctor/internal/gitrepo"
	"proctor/internal/model"
	"proctor/internal/strictyaml"
)

type FileState struct {
	Listed  bool
	Regular bool
	Exec    bool
	Kind    string
}

type MutationLifecycle struct {
	Prepare, Up, Down string
	Binding           string
	FromEnvironment   bool
}

func (r *Report) MutationLifecycle() MutationLifecycle {
	if r.Config == nil || r.Config.Mutation == nil {
		return MutationLifecycle{}
	}
	m := r.Config.Mutation
	if m.Up == "" && m.Down == "" && r.Config.Environment != nil {
		prepare, up, down := r.EnvironmentScripts()
		return MutationLifecycle{Prepare: prepare, Up: up, Down: down, Binding: r.Config.Environment.BindingTemplate(), FromEnvironment: true}
	}
	return MutationLifecycle{Up: r.ProtectedRoot + "/" + m.Up, Down: r.ProtectedRoot + "/" + m.Down, Binding: m.BindingTemplate()}
}

func (r *Report) loadMutation(src Source, c *model.Config) {
	m := c.Mutation
	if m == nil {
		return
	}
	p := r.ConfigPath
	paths := true
	fields := []struct{ key, value string }{{"mutants", m.Mutants}}
	switch {
	case m.Up == "" && m.Down == "" && c.Environment == nil:
		r.add(Invalid, "MUT-01", p, "mutation.up and mutation.down are required without environment: give both, or add environment: { up, down } for mutate to run those scripts in each copy")
	case m.Up == "" && m.Down == "":
		if m.Binding != "" {
			r.add(Invalid, "MUT-01", p, "mutation.binding goes with mutation.up and mutation.down; without them mutate runs environment's scripts and reads environment.binding, so remove mutation.binding")
		}
	case m.Up == "" || m.Down == "":
		if c.Environment == nil {
			r.add(Invalid, "MUT-01", p, "mutation.up and mutation.down go together: give both, or neither and add environment: { up, down } for mutate to run those scripts in each copy")
		} else {
			r.add(Invalid, "MUT-01", p, "mutation.up and mutation.down go together: give both, or neither for mutate to run environment's scripts in each copy")
		}
	default:
		fields = append(fields, struct{ key, value string }{"up", m.Up}, struct{ key, value string }{"down", m.Down})
	}
	for _, f := range fields {
		if f.value == "" {
			r.add(Invalid, "MUT-01", p, "mutation.%s is required", f.key)
			paths = false
			continue
		}
		if err := checkRelPath(f.value); err != nil {
			r.add(Invalid, "MUT-01", p, "mutation.%s: %v; give a path relative to %s/", f.key, err, r.ProtectedRoot)
			paths = false
		}
	}
	if m.Up != "" && m.Down != "" {
		tmpl := m.BindingTemplate()
		got := model.Instance{Index: 1, Name: "proctor-1", Dir: sampleInstDir}.Text(tmpl)
		onlyInstance, _ := model.TemplateRefs(tmpl)
		switch {
		case !onlyInstance:
			r.add(Invalid, "MUT-01", p, "mutation.binding %q may hold only ${instance.dir}, ${instance.index} and ${instance.name}", tmpl)
		case !filepath.IsAbs(got):
			r.add(Invalid, "MUT-01", p, "mutation.binding %q must be an absolute path outside the repository, such as %s", tmpl, model.DefaultInstanceBinding)
		case filepath.Clean(got) != got:
			r.add(Invalid, "MUT-01", p, "mutation.binding %q is not in clean form (expected %q); write it that way", tmpl, filepath.Clean(got))
		}
	}
	if !paths {
		return
	}
	for _, s := range []string{m.Up, m.Down} {
		if s == "" {
			continue
		}
		full := r.ProtectedRoot + "/" + s
		data, ok, err := src.ReadFile(full)
		switch {
		case err != nil:
			r.add(Invalid, "MUT-01", full, "cannot read the mutation script: %v; make it a readable file", err)
		case !ok:
			r.add(Invalid, "MUT-01", full, "the mutation script named in %s isn't there; create it, or correct the path", p)
		default:
			r.Hashes[full] = sha(data)
		}
	}
	full := r.ProtectedRoot + "/" + m.Mutants
	if full == r.ConfigPath || full == r.ProtectedRoot+"/"+c.Manifest || r.listed[full] {
		r.add(Invalid, "MUT-01", p, "mutation.mutants names %s, which is already the configuration, the manifest or a specification; give the mutants a file of their own", full)
		return
	}
	r.MutantsPath = full
	data, ok, err := src.ReadFile(full)
	switch {
	case err != nil:
		r.add(Invalid, "MUT-01", full, "cannot read the mutants file: %v; make it a readable file", err)
		return
	case !ok:
		r.add(Invalid, "MUT-01", full, "the mutants file named in %s isn't there; create it, or correct the path", p)
		return
	}
	r.Hashes[full] = sha(data)
	var mutants []model.Mutant
	if err := strictyaml.Decode(data, &mutants); err != nil {
		r.add(Invalid, "MUT-01", full, "%v", err)
		return
	}
	if doc, err := strictyaml.Parse(data); err == nil && len(doc.Content) > 0 && doc.Content[0].Kind != yaml.SequenceNode {
		r.add(Invalid, "MUT-01", full, "the mutants file must be a list of mutants")
		return
	}
	r.checkMutants(full, mutants, c)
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

func (f *mutantFindings) report(r *Report, p string) {
	for _, text := range f.order {
		who := f.who[text]
		if len(who) == 1 {
			r.add(Invalid, "MUT-01", p, "%s: %s", who[0].where, text)
			continue
		}
		names := make([]string, len(who))
		for i, w := range who {
			names[i] = w.short
		}
		r.add(Invalid, "MUT-01", p, "%s (%d mutants: %s)", text, len(who), strings.Join(names, ", "))
	}
}

func (r *Report) checkMutants(p string, mutants []model.Mutant, c *model.Config) {
	if len(mutants) == 0 {
		r.add(Invalid, "MUT-01", p, "the mutants file lists no mutants; list at least one")
	}
	scenarios := map[string]bool{}
	for _, id := range r.ScenarioIDs {
		scenarios[id] = true
	}
	var g mutantFindings
	defer g.report(r, p)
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
		if strings.TrimSpace(mu.Title) == "" {
			g.add(who, "title is required")
		}
		if len(mu.Edits) == 0 {
			g.add(who, "edits lists no edits; give at least one")
		}
		for j, e := range mu.Edits {
			ew := fmt.Sprintf("edits[%d]", j)
			if err := checkRelPath(e.File); err != nil {
				g.add(who, "%s: file: %v; give a path relative to the repository root", ew, err)
			} else if Protected(e.File, r.ProtectedRoot, c.ProtectedPaths) {
				g.add(who, "%s: %s is a protected input; a mutant edits the application, never the specifications or Proctor's configuration", ew, e.File)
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
		if mu.KilledBy != nil && len(mu.KilledBy) == 0 {
			g.add(who, "killed_by lists no scenarios; leave it out if any scenario may kill the mutant")
		}
		named := map[string]bool{}
		for _, id := range mu.KilledBy {
			switch {
			case named[id]:
				g.add(who, "killed_by names %s twice; name it once", id)
			case !scenarios[id]:
				g.add(who, "killed_by names %q, which isn't a scenario or table case of the listed specifications; correct the id, or remove it", id)
			}
			named[id] = true
		}
	}
}

func (r *Report) CheckMutantFiles(repoDir string, src Source, state func(p string) (FileState, error), lines bool) {
	if r.Config == nil || r.Config.Mutation == nil {
		return
	}
	p := r.ConfigPath
	if b := (model.Instance{}).Text(r.Config.Mutation.Binding); !refs.Has(r.Config.Mutation.Binding) && filepath.IsAbs(b) && filepath.Clean(b) == b {
		if inside, err := insideDir(repoDir, b); err != nil {
			r.add(Invalid, "MUT-01", p, "mutation.binding: %v", err)
		} else if inside {
			r.add(Invalid, "MUT-01", p, "mutation.binding %s is inside the repository; the binding must be written outside it", b)
		}
	}
	if m := r.Config.Mutation; r.MutantsPath != "" && m.Up != "" && m.Down != "" {
		ml := r.MutationLifecycle()
		for _, s := range dedupeStrings([]string{ml.Up, ml.Down}) {
			st, err := state(s)
			switch {
			case err != nil:
				r.add(Invalid, "MUT-01", s, "%v", err)
			case !st.Listed:
				r.add(Invalid, "MUT-01", s, "the mutation script isn't tracked by Git, nor an untracked file Git doesn't ignore; add it to Git, or stop ignoring it")
			case !st.Regular:
				r.add(Invalid, "MUT-01", s, "the mutation script is a %s; it must be a regular file", st.Kind)
			case !st.Exec:
				r.add(Invalid, "MUT-01", s, "the mutation script isn't executable; Proctor runs it as a program (chmod +x, and a #! line)")
			}
		}
	}
	usable := map[string]bool{}
	checked := map[string]bool{}
	var g mutantFindings
	defer g.report(r, r.MutantsPath)
	for _, mu := range r.Mutants {
		who := mutantRef{"mutant " + mu.ID, mu.ID}
		byFile := map[string][]int{}
		var order []string
		for j, e := range mu.Edits {
			if checkRelPath(e.File) != nil || Protected(e.File, r.ProtectedRoot, r.Config.ProtectedPaths) {
				continue
			}
			if !checked[e.File] {
				checked[e.File] = true
				st, err := state(e.File)
				switch {
				case err != nil:
					g.add(who, "%s: %v", e.File, err)
				case !st.Listed:
					g.add(who, "%s isn't tracked by Git, nor an untracked file Git doesn't ignore, so it isn't in the copy a mutant is built from; add it to Git, or stop ignoring it", e.File)
				case !st.Regular:
					g.add(who, "%s is a %s; a mutant edits only regular files, so name the file itself", e.File, st.Kind)
				default:
					usable[e.File] = true
				}
			}
			if !lines || e.Find == "" || e.Times() < 1 || e.Line != nil && *e.Line < 1 || !usable[e.File] {
				continue
			}
			if byFile[e.File] == nil {
				order = append(order, e.File)
			}
			byFile[e.File] = append(byFile[e.File], j)
		}
		for _, f := range order {
			data, ok, err := src.ReadFile(f)
			if err != nil || !ok {
				g.add(who, "cannot read %s to check its edits; make it a readable file", f)
				continue
			}
			var es []model.Edit
			for _, j := range byFile[f] {
				es = append(es, mu.Edits[j])
			}
			if _, err := model.ApplyEdits(string(data), es, byFile[f]); err != nil {
				g.add(who, "%s: %v", f, err)
			}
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
			st.Kind = "deleted file"
			return st, nil
		case err != nil:
			return st, err
		}
		st.Kind = fileKind(fi.Mode())
		if !fi.Mode().IsRegular() {
			return st, nil
		}
		resolved, err := filepath.EvalSymlinks(full)
		if err != nil {
			return st, err
		}
		if resolved != full {
			st.Kind = "file under a symbolic link"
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

func fileKind(m fs.FileMode) string {
	switch {
	case m&fs.ModeSymlink != 0:
		return "symlink"
	case m.IsDir():
		return "directory"
	case m.IsRegular():
		return "regular file"
	}
	return "special file"
}

func insideDir(dir, p string) (bool, error) {
	d, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return false, err
	}
	existing, rest := p, ""
	for {
		if _, err := os.Lstat(existing); err == nil {
			break
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			break
		}
		rest = filepath.Join(filepath.Base(existing), rest)
		existing = parent
	}
	resolved, err := filepath.EvalSymlinks(existing)
	if err != nil {
		return false, err
	}
	full := filepath.Join(resolved, rest)
	rel, err := filepath.Rel(d, full)
	if err != nil {
		return false, err
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))), nil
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
