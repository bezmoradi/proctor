package protdiff

import (
	"fmt"
	"maps"
	"path"
	"slices"
	"sort"
	"strings"

	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/gitrepo"
	"proctor/internal/model"
	"proctor/internal/strictyaml"
)

func dimensionsPath(c *model.Config, configPath string) string {
	if c == nil || c.Dimensions == "" {
		return ""
	}
	return path.Dir(configPath) + "/" + c.Dimensions
}

type coverageSide struct {
	path    string
	file    model.Dimensions
	decoded bool
	problem string
	oid     string
	tables  map[string]coveredTable
}

type coveredTable struct {
	file, label, set string
}

func readCoverage(repo Source, tree map[string]gitrepo.Entry, c *model.Config, configPath string, listed map[string]bool) (coverageSide, error) {
	s := coverageSide{path: dimensionsPath(c, configPath), tables: map[string]coveredTable{}}
	root := path.Dir(configPath)
	for _, p := range slices.Sorted(maps.Keys(tree)) {
		e := tree[p]
		if p == s.path || !scenarioFile(p, e, root, configPath, mutantsPath(c, configPath), listed) {
			continue
		}
		data, err := repo.Blob(e.OID)
		if err != nil {
			return s, err
		}
		var spec model.Spec
		if strictyaml.Decode(data, &spec) != nil {
			continue
		}
		for i := range spec.Tables {
			t := &spec.Tables[i]
			label, key := t.ID, t.ID
			if _, dup := s.tables[key]; dup || label == "" {
				key = p + "\x00" + key
			}
			if label == "" {
				label = fmt.Sprintf("tables[%d]", i)
				key = p + "\x00" + label
			}
			set, _, err := t.CoverSet()
			if err != nil {
				set = ""
			}
			s.tables[key] = coveredTable{file: p, label: label, set: set}
		}
	}
	if s.path == "" {
		return s, nil
	}
	e, ok := tree[s.path]
	if !ok || !e.Regular() {
		s.problem = notThere
		return s, nil
	}
	s.oid = e.OID
	data, err := repo.Blob(e.OID)
	if err != nil {
		return s, err
	}
	s.problem = decodeProblem(data, "", &s.file)
	s.decoded = s.problem == ""
	return s, nil
}

func dimensionKeys(d model.Dimensions, name string) ([]string, map[string]bool) {
	var order []string
	has := map[string]bool{}
	for i := range d.Dimensions[name] {
		key, err := model.CellKey(&d.Dimensions[name][i])
		if err != nil || has[key] {
			continue
		}
		order = append(order, key)
		has[key] = true
	}
	return order, has
}

func shownValues(keys []string) string {
	const most = 20
	out := make([]string, 0, most)
	for i, k := range keys {
		if i == most {
			return strings.Join(out, ", ") + fmt.Sprintf(" and %d more", len(keys)-most)
		}
		out = append(out, model.ShowCell(k))
	}
	return strings.Join(out, ", ")
}

func exceptionKey(e model.CoverageException) (string, string) {
	cols := make([]string, 0, len(e.Cells))
	for c := range e.Cells {
		cols = append(cols, c)
	}
	sort.Strings(cols)
	keys := make([]string, len(cols))
	for i, c := range cols {
		cell := e.Cells[c]
		k, err := model.CellKey(&cell)
		if err != nil {
			k = "?" + cell.Value
		}
		keys[i] = k
	}
	return model.TupleKey(append(append([]string(nil), cols...), keys...)), model.ShowTuple(cols, keys)
}

func compareCoverage(repo Source, bt, ht map[string]gitrepo.Entry, b, h *model.Config, configPath string, bl, hl map[string]bool) ([]Weakening, error) {
	var out []Weakening
	weaken := func(place, kind, format string, args ...any) {
		out = append(out, Weakening{Coverage: place, Kind: kind, Detail: fmt.Sprintf(format, args...)})
	}
	bs, err := readCoverage(repo, bt, b, configPath, bl)
	if err != nil {
		return nil, err
	}
	hs, err := readCoverage(repo, ht, h, configPath, hl)
	if err != nil {
		return nil, err
	}
	for _, k := range slices.Sorted(maps.Keys(bs.tables)) {
		was := bs.tables[k]
		now, still := hs.tables[k]
		if was.set == "" || !still || now.set == was.set {
			continue
		}
		if now.set == "" {
			weaken("table "+was.label, "coverage_dropped", "the table in %s no longer declares covers: %s; its rows no longer count toward the set's combinations", now.file, was.set)
		} else {
			weaken("table "+was.label, "coverage_dropped", "the table in %s covers %s instead of %s", now.file, now.set, was.set)
		}
	}
	switch {
	case bs.path == "":
		return out, nil
	case hs.path == "":
		weaken("", "coverage_dropped", "dimensions was removed (it named %s); no table's coverage is checked", bs.path)
		return out, nil
	}
	if !bs.decoded || !hs.decoded {
		if bs.oid != hs.oid || bs.path != hs.path {
			out = append(out, Weakening{File: hs.path, Kind: "not_analysed", Detail: "the dimensions file changed, but " + sideProblems("a dimensions file", bs.path, bs.problem, hs.path, hs.problem) + ", so its sets weren't compared; read the file diff"})
		}
		return out, nil
	}
	bd, hd := bs.file, hs.file
	for _, name := range slices.Sorted(maps.Keys(bd.Dimensions)) {
		if _, kept := hd.Dimensions[name]; !kept {
			continue
		}
		order, _ := dimensionKeys(bd, name)
		_, now := dimensionKeys(hd, name)
		var gone []string
		for _, k := range order {
			if !now[k] {
				gone = append(gone, k)
			}
		}
		if len(gone) > 0 {
			weaken("dimension "+name, "dimension_value_removed", "%s no longer in the dimension; a table covering a set that uses it no longer needs a row for %s", shownValues(gone), plural.Word(len(gone), "it", "them"))
		}
	}
	for _, name := range slices.Sorted(maps.Keys(bd.Sets)) {
		was := bd.Sets[name]
		now, kept := hd.Sets[name]
		if !kept {
			weaken("set "+name, "coverage_dropped", "the set was removed; nothing checks any longer that its tables have a row for every combination of %s", columnsText(was.Columns))
			continue
		}
		for _, col := range was.Columns.Names {
			wd := was.Columns.Dimension[col]
			hdim, has := now.Columns.Dimension[col]
			switch {
			case !has:
				weaken("set "+name, "coverage_dropped", "column %s (dimension %s) was removed from the set; its values no longer have to be combined with the other columns", col, wd)
			case hdim != wd:
				order, _ := dimensionKeys(bd, wd)
				_, nowHas := dimensionKeys(hd, hdim)
				var gone []string
				for _, k := range order {
					if !nowHas[k] {
						gone = append(gone, k)
					}
				}
				if len(gone) > 0 {
					weaken("set "+name, "dimension_value_removed", "column %s takes dimension %s instead of %s, which lacks %s; rows for %s are no longer needed", col, hdim, wd, shownValues(gone), plural.Word(len(gone), "it", "them"))
				}
			}
		}
		if wm, hm := was.EffectiveMode(), now.EffectiveMode(); model.CoverageStrength(hm) < model.CoverageStrength(wm) {
			weaken("set "+name, "coverage_mode_weakened", "mode %s instead of %s; %s", hm, wm, modeLoss(wm, hm))
		}
		before := map[string]bool{}
		for _, e := range was.Except {
			k, _ := exceptionKey(e)
			before[k] = true
		}
		for _, e := range now.Except {
			k, shown := exceptionKey(e)
			if !before[k] {
				weaken("set "+name, "coverage_exception_added", "%s is excepted (%q); no row is needed for it any longer", shown, e.Reason)
			}
		}
	}
	return out, nil
}

func modeLoss(was, now string) string {
	need := map[string]string{
		model.CoverEachCombination: "a row for every combination",
		model.CoverPairwise:        "a row for every pair of values from two columns",
		model.CoverEachValue:       "a row for every value of each column",
	}
	if need[now] == "" {
		return "the set's tables are no longer checked as before"
	}
	return fmt.Sprintf("the set's tables now need only %s, not %s", need[now], need[was])
}

func columnsText(c model.SetColumns) string {
	parts := make([]string, len(c.Names))
	for i, n := range c.Names {
		parts[i] = n + " (" + c.Dimension[n] + ")"
	}
	return strings.Join(parts, " × ")
}
