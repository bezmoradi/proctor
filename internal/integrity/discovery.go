package integrity

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/expr"
	"proctor/internal/model"
	"proctor/internal/strictyaml"
)

const (
	dscFile         = "DSC-01"
	dscBudget       = "DSC-02"
	dscCases        = "DSC-03"
	dscChecks       = "DSC-04"
	dscSequences    = "DSC-05"
	dscFaults       = "DSC-06"
	dscDifferential = "DSC-07"
	dscCatalogue    = "DSC-08"
	dscExpectations = "DSC-09"
)

const (
	minDiscoveryWall = time.Second
	maxDiscoveryWall = 24 * time.Hour
)

var discoveryKeyRule = map[string]string{
	"version":      dscFile,
	"seeds":        dscBudget,
	"budget":       dscBudget,
	"cases":        dscCases,
	"checkpoints":  dscChecks,
	"implications": dscChecks,
	"sequences":    dscSequences,
	"faults":       dscFaults,
	"expectations": dscExpectations,
	"differential": dscDifferential,
	"catalogue":    dscCatalogue,
}

var discoveryChecks = []string{"cases", "checkpoints", "implications", "sequences", "faults", "expectations", "differential", "catalogue"}

var discoveryGenerators = []string{"cases", "sequences", "differential"}

var discoveryOpaque = map[string]map[string]bool{
	"implications": {"if": true, "then": true},
	"faults":       {"fail": true, "respond": true},
	"sequences":    {"absent": true, "if": true},
}

var environmentVarName = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)

type discoveryFile struct {
	r         *Report
	src       Source
	p         string
	c         *model.Config
	d         *model.Discovery
	keys      map[string]bool
	resolve   bool
	scenarios map[string]*model.Scenario
	tables    map[string]*model.Table
	invariant map[string]bool
	mutant    map[string]bool
}

func (r *Report) loadDiscovery(src Source, c *model.Config) {
	if c.Discovery == "" {
		return
	}
	if err := checkRelPath(c.Discovery); err != nil {
		r.add(Invalid, dscFile, r.ConfigPath, "discovery: %v; give a path relative to %s/, such as discovery: discovery.yaml", err, r.ProtectedRoot)
		return
	}
	full := r.ProtectedRoot + "/" + c.Discovery
	if full == r.ConfigPath || full == r.ProtectedRoot+"/"+c.Manifest || r.listed[full] ||
		(c.Mutation != nil && c.Mutation.Mutants != "" && full == r.ProtectedRoot+"/"+c.Mutation.Mutants) ||
		(c.Dimensions != "" && full == r.ProtectedRoot+"/"+c.Dimensions) {
		r.add(Invalid, dscFile, r.ConfigPath, "discovery names %s, which is already the configuration, the manifest, a specification, the mutants file or the dimensions file; give the discovery campaign a file of its own", full)
		return
	}
	r.DiscoveryPath = full
	if where := environmentScriptBeside(c, c.Discovery, r.ProtectedRoot); where != "" {
		r.add(Invalid, dscFile, r.ConfigPath, "discovery names %s, which %s; proctor diff compares the files there as part of the environment, so put the discovery campaign in a file outside the environment scripts' folders", full, where)
		return
	}
	data, ok, err := src.ReadFile(full)
	switch {
	case err != nil:
		r.add(Invalid, dscFile, full, "cannot read the discovery file: %v", err)
		return
	case !ok:
		r.add(Invalid, dscFile, full, "the discovery file named in %s isn't there; create it, or correct the path", r.ConfigPath)
		return
	}
	r.Hashes[full] = sha(data)
	var plain yaml.Node
	if err := yaml.Unmarshal(data, &plain); err == nil && len(plain.Content) == 0 {
		r.add(Invalid, dscFile, full, "the discovery file is empty; give version: 1 and what to check, such as cases or catalogue, or remove discovery from %s", r.ConfigPath)
		return
	}
	doc, err := strictyaml.Parse(data)
	if err != nil {
		r.addYAML(dscFile, full, err, "")
		return
	}
	top := doc.Content[0]
	if top.Kind != yaml.MappingNode {
		r.add(Invalid, dscFile, full, "the discovery file must be a mapping with version and what to check, such as cases or catalogue")
		return
	}
	keys := map[string]bool{}
	for i := 0; i+1 < len(top.Content); i += 2 {
		keys[top.Content[i].Value] = true
	}
	if r.discoveryNulls(full, top) {
		return
	}
	var d model.Discovery
	if err := strictyaml.Decode(data, &d); err != nil {
		var list strictyaml.Errors
		if !errors.As(err, &list) {
			list = strictyaml.Errors{{Msg: err.Error()}}
		}
		for _, e := range list {
			r.add(Invalid, discoveryRuleAt(top, e.Line), full, "%v", e)
		}
		return
	}
	r.Discovery = &d
	for _, pr := range d.CanonicalPaths() {
		r.add(Invalid, dscSequences, full, "%s", pr.Message)
	}
	f := &discoveryFile{r: r, src: src, p: full, c: c, d: &d, keys: keys, resolve: !r.Incomplete()}
	f.index()
	f.check()
}

func environmentScriptBeside(c *model.Config, file, root string) string {
	if c.Environment == nil {
		return ""
	}
	for _, s := range []struct{ key, script string }{{"up", c.Environment.Up}, {"down", c.Environment.Down}, {"prepare", c.Environment.Prepare}} {
		switch {
		case s.script == "":
		case path.Clean(s.script) == file:
			return "is the environment." + s.key + " script"
		case path.Dir(path.Clean(s.script)) == path.Dir(file):
			return "sits beside the environment." + s.key + " script " + root + "/" + s.script + " in " + path.Dir(root+"/"+file) + "/"
		}
	}
	return ""
}

func discoveryRuleAt(top *yaml.Node, line int) string {
	rule := dscFile
	if line == 0 {
		return rule
	}
	for i := 0; i+1 < len(top.Content); i += 2 {
		k := top.Content[i]
		if k.Line > line {
			break
		}
		if known, ok := discoveryKeyRule[k.Value]; ok {
			rule = known
		} else {
			rule = dscFile
		}
	}
	return rule
}

func (r *Report) discoveryNulls(p string, top *yaml.Node) bool {
	found := false
	var walk func(n *yaml.Node, rule string, opaque map[string]bool)
	walk = func(n *yaml.Node, rule string, opaque map[string]bool) {
		switch n.Kind {
		case yaml.MappingNode:
			for i := 0; i+1 < len(n.Content); i += 2 {
				k, v := n.Content[i], n.Content[i+1]
				switch {
				case opaque[k.Value]:
				case v.Kind == yaml.ScalarNode && v.ShortTag() == "!!null":
					r.add(Invalid, rule, p, "line %d: %s has no value; give it, or leave the key out", k.Line, k.Value)
					found = true
				default:
					walk(v, rule, opaque)
				}
			}
		case yaml.SequenceNode:
			for _, c := range n.Content {
				walk(c, rule, opaque)
			}
		}
	}
	for i := 0; i+1 < len(top.Content); i += 2 {
		k, v := top.Content[i], top.Content[i+1]
		rule, ok := discoveryKeyRule[k.Value]
		if !ok {
			rule = dscFile
		}
		if v.Kind == yaml.ScalarNode && v.ShortTag() == "!!null" {
			r.add(Invalid, rule, p, "line %d: %s has no value; give it, or leave the key out", k.Line, k.Value)
			found = true
			continue
		}
		walk(v, rule, discoveryOpaque[k.Value])
	}
	return found
}

func (f *discoveryFile) index() {
	f.scenarios = map[string]*model.Scenario{}
	f.tables = map[string]*model.Table{}
	for _, sf := range f.r.Specs {
		for i := range sf.Spec.Scenarios {
			sc := &sf.Spec.Scenarios[i]
			f.scenarios[sc.ID] = sc
		}
		for i := range sf.Spec.Tables {
			t := &sf.Spec.Tables[i]
			if t.ID != "" {
				f.tables[t.ID] = t
			}
		}
	}
	f.invariant = map[string]bool{}
	for _, st := range f.c.Invariants {
		if st.ID != "" {
			f.invariant[st.ID] = true
		}
	}
	f.mutant = map[string]bool{}
	for _, mu := range f.r.Mutants {
		f.mutant[mu.ID] = true
	}
}

func (f *discoveryFile) add(rule, format string, args ...any) {
	f.r.add(Invalid, rule, f.p, format, args...)
}

func (f *discoveryFile) check() {
	d := f.d
	switch {
	case !f.keys["version"]:
		f.add(dscFile, "version is required; write version: %d", model.DiscoveryVersion)
	case d.Version != model.DiscoveryVersion:
		f.add(dscFile, "version must be %d, got %d; write version: %d", model.DiscoveryVersion, d.Version, model.DiscoveryVersion)
	}
	if !slices.ContainsFunc(discoveryChecks, func(k string) bool { return f.keys[k] }) {
		f.add(dscFile, "the discovery file gives nothing to check; give at least one of cases, checkpoints, implications, sequences, faults, expectations, differential and catalogue")
	}
	f.checkSeeds()
	f.checkCases()
	f.checkCheckpoints()
	f.checkImplications()
	f.checkSequences()
	f.checkFaults()
	f.checkExpectations()
	f.checkDifferential()
	f.checkCatalogue()
}

func (f *discoveryFile) emptyList(rule, key string, n int, what string) bool {
	if f.keys[key] && n == 0 {
		f.add(rule, "%s lists no %s; give at least one, or remove the key", key, what)
		return true
	}
	return false
}

func entryWhere(list string, i int, id string) string {
	if id != "" {
		return fmt.Sprintf("%s[%d] (%s)", list, i, id)
	}
	return fmt.Sprintf("%s[%d]", list, i)
}

func (f *discoveryFile) checkEntryID(rule, where, id string, seen map[string]int, list string, i int) {
	switch {
	case id == "":
		f.add(rule, "%s: id is required: a letter or digit followed by up to 127 letters, digits, '.', '_' or '-', unique among %s", where, list)
	case !model.ID.MatchString(id):
		f.add(rule, "%s: invalid id %q; an id, like a scenario id, is a letter or digit followed by up to 127 letters, digits, '.', '_' or '-'", where, id)
	default:
		if first, dup := seen[id]; dup {
			f.add(rule, "%s: id %s is also %s[%d]'s; give each entry an id of its own", where, id, list, first)
			return
		}
		seen[id] = i
	}
}

func (f *discoveryFile) checkSeeds() {
	d := f.d
	var generators []string
	for _, k := range discoveryGenerators {
		if f.keys[k] {
			generators = append(generators, k)
		}
	}
	switch {
	case len(generators) > 0 && !f.keys["seeds"]:
		f.add(dscBudget, "seeds is required with %s: list 1 to %d seeds, such as seeds: [1, 2, 3]", strings.Join(generators, " and "), model.MaxDiscoverySeeds)
	case len(generators) == 0 && f.keys["seeds"]:
		f.add(dscBudget, "seeds is only for cases, sequences and differential, which the file doesn't give; remove seeds")
	}
	switch {
	case len(generators) > 0 && f.keys["seeds"] && !f.keys["budget"]:
		f.add(dscBudget, "budget is required with seeds: give cases, wall and shrink, such as budget: { cases: 200, wall: 20m, shrink: 100 }")
	case len(generators) == 0 && f.keys["budget"]:
		f.add(dscBudget, "budget is only for cases, sequences and differential, which the file doesn't give; remove budget")
	}
	if f.keys["seeds"] && (len(d.Seeds) == 0 || len(d.Seeds) > model.MaxDiscoverySeeds) {
		f.add(dscBudget, "seeds lists %d seeds; list 1 to %d", len(d.Seeds), model.MaxDiscoverySeeds)
	}
	seen := map[int64]int{}
	for i, s := range d.Seeds {
		if s < 1 {
			f.add(dscBudget, "seeds[%d] is %d; a seed is a whole number from 1 to %d", i, s, int64(math.MaxInt64))
			continue
		}
		if first, dup := seen[s]; dup {
			f.add(dscBudget, "seeds lists %d twice (seeds[%d] and seeds[%d]); list each seed once", s, first, i)
			continue
		}
		seen[s] = i
	}
	b := d.Budget
	if b == nil {
		return
	}
	switch {
	case b.Cases == nil:
		f.add(dscBudget, "budget.cases is required: the most generated cases to run for each seed, 1 to %d", model.MaxDiscoveryCases)
	case *b.Cases < 1 || *b.Cases > model.MaxDiscoveryCases:
		f.add(dscBudget, "budget.cases is %d; give 1 to %d", *b.Cases, model.MaxDiscoveryCases)
	}
	if b.Wall == "" {
		f.add(dscBudget, "budget.wall is required: the longest the campaign may take, from 1s to 24h, such as 20m")
	} else if w, err := model.ParseDuration(b.Wall); err != nil {
		f.add(dscBudget, "budget.wall: %v", err)
	} else if w < minDiscoveryWall || w > maxDiscoveryWall {
		f.add(dscBudget, "budget.wall is %s; give 1s to 24h", b.Wall)
	}
	switch {
	case b.Shrink == nil:
		f.add(dscBudget, "budget.shrink is required: the most runs spent shrinking each counterexample, 0 for none or %d to %d", model.MinDiscoveryShrink, model.MaxDiscoveryShrink)
	case *b.Shrink < 0 || *b.Shrink > model.MaxDiscoveryShrink:
		f.add(dscBudget, "budget.shrink is %d; give 0 for none, or %d to %d", *b.Shrink, model.MinDiscoveryShrink, model.MaxDiscoveryShrink)
	case *b.Shrink > 0 && *b.Shrink < model.MinDiscoveryShrink:
		f.add(dscBudget, "budget.shrink is %d, which leaves no run to try a simpler row: %d run the counterexample again, one before shrinking and up to %d after it; give at least %d, such as 100, or 0 for no shrinking", *b.Shrink, model.MinDiscoveryShrink-1, model.ShrinkConfirmRuns, model.MinDiscoveryShrink)
	}
}

func (f *discoveryFile) checkCases() {
	if f.emptyList(dscCases, "cases", len(f.d.Cases), "table") {
		return
	}
	seen := map[string]int{}
	for i, fam := range f.d.Cases {
		where := fmt.Sprintf("cases[%d]", i)
		if fam.Table != "" {
			where = fmt.Sprintf("cases[%d] (table %s)", i, fam.Table)
		}
		var t *model.Table
		switch first, dup := seen[fam.Table]; {
		case fam.Table == "":
			f.add(dscCases, "%s: table is required: the id of a table in a listed specification", where)
		case dup:
			f.add(dscCases, "%s: table %s already has cases[%d]; give each table one entry", where, fam.Table, first)
		default:
			seen[fam.Table] = i
			t = f.table(dscCases, where, "table", fam.Table)
		}
		f.checkDomains(where, fam, t)
		f.checkReach(where, i)
		if fam.MaxDiscard != nil && !(*fam.MaxDiscard >= 0 && *fam.MaxDiscard <= 1) {
			f.add(dscCases, "%s: max_discard is %v; give a number from 0 to 1, the most of the generated cases the checks may refuse", where, *fam.MaxDiscard)
		}
	}
}

func (f *discoveryFile) checkDomains(where string, fam model.CaseFamily, t *model.Table) {
	if len(fam.Domains) == 0 {
		f.add(dscCases, "%s: domains is required: give each of the table's columns but its first, the case id, a domain", where)
	}
	if t != nil && len(t.Columns) > 0 {
		for _, col := range t.Columns[1:] {
			if _, ok := fam.Domains[col]; !ok && len(fam.Domains) > 0 {
				f.add(dscCases, "%s: column %s has no domain; give it one of text, int, enum, file and list", where, col)
			}
		}
		for _, col := range slices.Sorted(maps.Keys(fam.Domains)) {
			switch {
			case col == t.Columns[0]:
				f.add(dscCases, "%s: %s is the case-id column, which discover names itself; remove its domain", where, col)
			case !slices.Contains(t.Columns, col):
				f.add(dscCases, "%s: domains names %s, which isn't a column of table %s (its columns but the case id: %s); remove it, or correct the name", where, col, t.ID, strings.Join(t.Columns[1:], ", "))
			}
		}
	}
	classes := map[string]bool{}
	var order []string
	for _, col := range slices.Sorted(maps.Keys(fam.Domains)) {
		dom := fam.Domains[col]
		dw := where + ": domain " + col
		kinds := dom.Kinds()
		if len(kinds) != 1 {
			if len(kinds) == 0 {
				f.add(dscCases, "%s gives none of text, int, enum, file and list; give one", dw)
			} else {
				f.add(dscCases, "%s gives %s; give exactly one of text, int, enum, file and list", dw, strings.Join(kinds, " and "))
			}
			continue
		}
		switch {
		case dom.Text != nil:
			f.checkText(dscCases, dw, dom.Text)
		case dom.Int != nil:
			f.checkInt(dscCases, dw, dom.Int)
		case dom.Enum != nil:
			f.checkEnum(dscCases, dw, dom.Enum)
		case dom.File != nil:
			f.checkFile(dscCases, dw, dom.File)
		case dom.List != nil:
			f.checkList(dscCases, dw, dom.List)
		}
		if t != nil && (len(t.Columns) == 0 || col == t.Columns[0] || !slices.Contains(t.Columns, col)) {
			continue
		}
		for _, c := range dom.Classes(col) {
			classes[c] = true
			order = append(order, c)
		}
	}
	if fam.Required != nil && len(fam.Required) == 0 {
		f.add(dscCases, "%s: required is an empty list; name the classes that must be generated, or leave the key out", where)
	}
	seen := map[string]int{}
	for i, req := range fam.Required {
		if first, dup := seen[req]; dup {
			f.add(dscCases, "%s: required lists %s twice (required[%d] and required[%d]); list it once", where, req, first, i)
			continue
		}
		seen[req] = i
		if !classes[req] {
			f.add(dscCases, "%s: required[%d] %q isn't a class the domains declare (they declare %s); name one of them, or give the domain that declares it", where, i, req, nameList(order))
		}
	}
}

func (f *discoveryFile) checkReach(where string, at int) {
	b, fam := f.d.Budget, f.d.Cases[at]
	if b == nil || b.Cases == nil || *b.Cases < 1 || len(f.d.Seeds) == 0 {
		return
	}
	each := *b.Cases / len(f.d.Cases)
	if at < *b.Cases%len(f.d.Cases) {
		each++
	}
	got := each * len(f.d.Seeds)
	for i, req := range fam.Required {
		col, class, ok := strings.Cut(req, ".")
		dom, known := fam.Domains[col]
		if !ok || !known || class != "each" || dom.Enum == nil || slices.Index(fam.Required, req) != i {
			continue
		}
		if n := len(dom.Enum.Values); n > got {
			f.add(dscCases, "%s: required[%d] %q counts once each of the %d values has run, but the campaign gives the table only %s: budget.cases is %d for each of %s, split between %s; raise budget.cases to at least %d, list fewer values, or take %s out of required", where, i, req, n, plural.Count(got, "case"), *b.Cases, plural.Count(len(f.d.Seeds), "seed"), plural.Count(len(f.d.Cases), "table"), ((n+len(f.d.Seeds)-1)/len(f.d.Seeds))*len(f.d.Cases), req)
		}
	}
}

func (f *discoveryFile) checkText(rule, dw string, d *model.TextDomain) {
	bounded := true
	for _, b := range []struct {
		name string
		v    *int
	}{{"min", d.Min}, {"max", d.Max}} {
		switch {
		case b.v == nil:
			f.add(rule, "%s: text.%s is required: a length from 0 to %d characters", dw, b.name, model.MaxTextDomainLength)
			bounded = false
		case *b.v < 0 || *b.v > model.MaxTextDomainLength:
			f.add(rule, "%s: text.%s is %d; give a length from 0 to %d characters", dw, b.name, *b.v, model.MaxTextDomainLength)
			bounded = false
		}
	}
	if bounded && *d.Min > *d.Max {
		f.add(rule, "%s: text.min %d is above text.max %d; correct one of them", dw, *d.Min, *d.Max)
	}
	if len(d.Classes) == 0 {
		f.add(rule, "%s: text.classes is required: list one or more of %s", dw, strings.Join(model.TextClasses, ", "))
	}
	seen := map[string]int{}
	for i, c := range d.Classes {
		if first, dup := seen[c]; dup {
			f.add(rule, "%s: text.classes lists %s twice (classes[%d] and classes[%d]); list it once", dw, c, first, i)
			continue
		}
		seen[c] = i
		if !slices.Contains(model.TextClasses, c) {
			f.add(rule, "%s: text.classes[%d] %q isn't a class of text; use %s", dw, i, c, strings.Join(model.TextClasses, ", "))
		}
	}
}

func (f *discoveryFile) checkList(rule, dw string, d *model.ListDomain) {
	bounded := true
	for _, b := range []struct {
		name string
		v    *int
	}{{"min", d.Min}, {"max", d.Max}} {
		switch {
		case b.v == nil:
			f.add(rule, "%s: list.%s is required: a number of items from 0 to %d", dw, b.name, model.MaxListLength)
			bounded = false
		case *b.v < 0 || *b.v > model.MaxListLength:
			f.add(rule, "%s: list.%s is %d; give a number of items from 0 to %d", dw, b.name, *b.v, model.MaxListLength)
			bounded = false
		}
	}
	if bounded && *d.Min > *d.Max {
		f.add(rule, "%s: list.min %d is above list.max %d; correct one of them", dw, *d.Min, *d.Max)
	}
	if d.Of == nil {
		f.add(rule, "%s: list.of is required: the domain of each item, text, int or enum", dw)
		return
	}
	ow := dw + ": list.of"
	switch kinds := d.Of.Kinds(); {
	case len(kinds) != 1:
		f.add(rule, "%s gives %s; give exactly one of text, int and enum", ow, nameList(kinds))
	case d.Of.Text != nil:
		f.checkText(rule, ow, d.Of.Text)
	case d.Of.Int != nil:
		f.checkInt(rule, ow, d.Of.Int)
	case d.Of.Enum != nil:
		f.checkEnum(rule, ow, d.Of.Enum)
	default:
		f.add(rule, "%s is a %s domain, which a list's items can't take; give text, int or enum", ow, kinds[0])
	}
}

func (f *discoveryFile) checkInt(rule, dw string, d *model.IntDomain) {
	if d.Min == nil {
		f.add(rule, "%s: int.min is required: the smallest value to generate", dw)
	}
	if d.Max == nil {
		f.add(rule, "%s: int.max is required: the largest value to generate", dw)
	}
	bounded := d.Min != nil && d.Max != nil
	if bounded && *d.Min > *d.Max {
		f.add(rule, "%s: int.min %d is above int.max %d; correct one of them", dw, *d.Min, *d.Max)
		bounded = false
	}
	if d.Boundaries != nil && len(d.Boundaries) == 0 {
		f.add(rule, "%s: int.boundaries is an empty list; give the values to generate, or leave the key out", dw)
	}
	seen := map[int64]int{}
	for i, b := range d.Boundaries {
		if first, dup := seen[b]; dup {
			f.add(rule, "%s: int.boundaries lists %d twice (boundaries[%d] and boundaries[%d]); list it once", dw, b, first, i)
			continue
		}
		seen[b] = i
		if bounded && (b < *d.Min || b > *d.Max) {
			f.add(rule, "%s: int.boundaries[%d] %d is outside min %d and max %d, so it would never be generated; correct it, or widen the range", dw, i, b, *d.Min, *d.Max)
		}
	}
}

func (f *discoveryFile) checkEnum(rule, dw string, d *model.EnumDomain) {
	if len(d.Values) == 0 || len(d.Values) > model.MaxEnumValues {
		f.add(rule, "%s: enum.values lists %d values; list 1 to %d", dw, len(d.Values), model.MaxEnumValues)
	}
	seen := map[string]int{}
	for i := range d.Values {
		v := &d.Values[i]
		key, err := model.CellKey(v)
		switch {
		case err != nil:
			f.add(rule, "%s: enum.values[%d] (line %d) %v; list single values, as a table's cells hold them", dw, i, v.Line, err)
			continue
		case model.HoldsRowRef(v.Value):
			f.add(rule, "%s: enum.values[%d] %s holds ${row...}, which no cell can hold (TBL-05); write the value itself", dw, i, model.ShowCell(key))
			continue
		}
		if first, dup := seen[key]; dup {
			f.add(rule, "%s: enum.values lists %s twice (values[%d] and values[%d]); list it once", dw, model.ShowCell(key), first, i)
			continue
		}
		seen[key] = i
	}
}

func (f *discoveryFile) checkFile(rule, dw string, d *model.FileDomain) {
	switch {
	case d.Edits == nil:
		f.add(rule, "%s: file.edits is required: the most small edits made to the file for one case, 1 to %d", dw, model.MaxFileEdits)
	case *d.Edits < 1 || *d.Edits > model.MaxFileEdits:
		f.add(rule, "%s: file.edits is %d; give 1 to %d, the most small edits made to the file for one case", dw, *d.Edits, model.MaxFileEdits)
	}
	if d.From == "" {
		f.add(rule, "%s: file.from is required: a YAML file under %s/environments/ that the edits start from", dw, f.r.ProtectedRoot)
		return
	}
	if err := checkRelPath(d.From); err != nil {
		f.add(rule, "%s: file.from: %v; give a path relative to %s/, under environments/", dw, err, f.r.ProtectedRoot)
		return
	}
	if !strings.HasPrefix(d.From, "environments/") {
		f.add(rule, "%s: file.from %s isn't under environments/; give a file under %s/environments/, which no specification reads as its own", dw, d.From, f.r.ProtectedRoot)
		return
	}
	full := f.r.ProtectedRoot + "/" + d.From
	data, ok, err := f.src.ReadFile(full)
	switch {
	case err != nil:
		f.add(rule, "%s: cannot read file.from %s: %v", dw, full, err)
		return
	case !ok:
		f.add(rule, "%s: file.from names %s, which isn't there; create it, or correct the path", dw, full)
		return
	}
	var n yaml.Node
	if err := yaml.Unmarshal(data, &n); err != nil {
		f.add(rule, "%s: file.from %s isn't YAML: %v; the edits start from a YAML file", dw, full, err)
	} else if len(n.Content) == 0 {
		f.add(rule, "%s: file.from %s is empty; give a YAML file with content for the edits to change", dw, full)
	}
}

func (f *discoveryFile) table(rule, where, field, id string) *model.Table {
	if t, ok := f.tables[id]; ok {
		return t
	}
	if !f.resolve {
		return nil
	}
	if _, ok := f.scenarios[id]; ok {
		f.add(rule, "%s: %s %s is a scenario, not a table; name a table's id", where, field, id)
		return nil
	}
	f.add(rule, "%s: %s %s isn't a table in a listed specification; name a table's id", where, field, id)
	return nil
}

func (f *discoveryFile) scenario(rule, where, field, id string) *model.Scenario {
	if sc, ok := f.scenarios[id]; ok {
		return sc
	}
	if !f.resolve {
		return nil
	}
	if _, ok := f.tables[id]; ok {
		f.add(rule, "%s: %s %s is a table, not a scenario; name a scenario, or one of the table's cases by its id", where, field, id)
		return nil
	}
	f.add(rule, "%s: %s %s isn't a scenario in a listed specification; name a scenario's id", where, field, id)
	return nil
}

func (f *discoveryFile) checkCheckpoints() {
	if f.emptyList(dscChecks, "checkpoints", len(f.d.Checkpoints), "scenario") {
		return
	}
	seen := map[string]int{}
	for i, id := range f.d.Checkpoints {
		if first, dup := seen[id]; dup {
			f.add(dscChecks, "checkpoints lists %s twice (checkpoints[%d] and checkpoints[%d]); list it once", id, first, i)
			continue
		}
		seen[id] = i
		f.scenario(dscChecks, fmt.Sprintf("checkpoints[%d]", i), "scenario", id)
	}
}

func (f *discoveryFile) checkImplications() {
	if f.emptyList(dscChecks, "implications", len(f.d.Implications), "implication") {
		return
	}
	ids := map[string]int{}
	for i, im := range f.d.Implications {
		where := entryWhere("implications", i, im.ID)
		f.checkEntryID(dscChecks, where, im.ID, ids, "implications", i)
		if im.On == "" {
			f.add(dscChecks, "%s: on is required: the scenario or table whose steps the implication is checked on", where)
		} else if _, isTable := f.tables[im.On]; !isTable {
			if _, isScenario := f.scenarios[im.On]; !isScenario && f.resolve {
				f.add(dscChecks, "%s: on %s isn't a scenario or a table in a listed specification; name one's id", where, im.On)
			}
		}
		f.checkPathMap(dscChecks, where+": if", &im.If, "such as if: { $.body.status: refunded }")
		switch {
		case im.Then == nil:
			f.add(dscChecks, "%s: then is required: what must hold when if holds, written as a step's expect, such as then: { equal: { $.body.refund_count: 1 } }", where)
		case im.Then.Count() == 0:
			f.add(dscChecks, "%s: then states no claim; give what must hold when if holds, written as a step's expect", where)
		default:
			mark := len(f.r.Findings)
			f.r.checkExpect(f.p, where+": then", "then can never hold", true, im.Then)
			for j := mark; j < len(f.r.Findings); j++ {
				f.r.Findings[j].Rule = dscChecks
			}
			out, negative := splitExpectValues(im.Then)
			f.noReferences(dscChecks, where+": then", append(out, negative...))
		}
	}
}

func (f *discoveryFile) checkPathMap(rule, where string, n *yaml.Node, example string) {
	switch {
	case n.Kind == 0:
		f.add(rule, "%s is required: a mapping of paths to values, %s", where, example)
		return
	case n.Kind != yaml.MappingNode:
		f.add(rule, "%s must be a mapping of paths to values, %s", where, example)
		return
	case len(n.Content) == 0:
		f.add(rule, "%s is empty; give at least one path and its value, %s", where, example)
		return
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		f.checkPath(rule, where, k.Value)
		if v.Kind != yaml.ScalarNode {
			f.add(rule, "%s: the value for %s must be a single value, such as refunded or 1", where, k.Value)
			continue
		}
		f.noReferences(rule, where, v.Value)
	}
}

func (f *discoveryFile) noReferences(rule, where string, v any) {
	names, err := references(v)
	switch {
	case err != nil:
		f.add(rule, "%s: %v", where, err)
	case len(names) > 0:
		f.add(rule, "%s: ${%s} can't be used here: it is checked on each step's fact outside the scenario's saved values and references; write the value itself", where, names[0])
	}
}

func (f *discoveryFile) checkPath(rule, where, p string) {
	if !strings.HasPrefix(p, "$.") {
		f.add(rule, "%s: %q isn't a path into a step's fact; start it with $., such as $.body.status", where, p)
		return
	}
	if _, err := expr.ParseQuery(p); err != nil {
		f.add(rule, "%s: %s: %v", where, p, err)
	}
}

func (f *discoveryFile) checkSequences() {
	if f.emptyList(dscSequences, "sequences", len(f.d.Sequences), "sequence") {
		return
	}
	ids := map[string]int{}
	for i, sq := range f.d.Sequences {
		where := entryWhere("sequences", i, sq.ID)
		f.checkEntryID(dscSequences, where, sq.ID, ids, "sequences", i)
		var sc *model.Scenario
		if sq.From == "" {
			f.add(dscSequences, "%s: from is required: the scenario whose steps the sequences are made of", where)
		} else {
			sc = f.scenario(dscSequences, where, "from", sq.From)
		}
		if sc != nil && len(sc.Cleanup) == 0 {
			f.add(dscSequences, "%s: %s", where, SequenceWithoutCleanup(sq.From))
		}
		if len(sq.Operations) == 0 || len(sq.Operations) > model.MaxSequenceOps {
			f.add(dscSequences, "%s: operations lists %d steps; list 1 to %d of the scenario's step ids", where, len(sq.Operations), model.MaxSequenceOps)
		}
		var steps []string
		if sc != nil {
			for _, st := range sc.Steps {
				steps = append(steps, st.ID)
			}
		}
		seen := map[string]int{}
		for j, op := range sq.Operations {
			if first, dup := seen[op]; dup {
				f.add(dscSequences, "%s: operations lists %s twice (operations[%d] and operations[%d]); list it once", where, op, first, j)
				continue
			}
			seen[op] = j
			if sc != nil && !slices.Contains(steps, op) {
				f.add(dscSequences, "%s: operations[%d] %s isn't a step of scenario %s (its steps: %s); name one of them", where, j, op, sc.ID, nameList(steps))
			}
		}
		switch l := sq.Length; {
		case l == nil:
			f.add(dscSequences, "%s: length is required: the fewest and most steps in a sequence, such as { min: 2, max: 8 }", where)
		case l.Min < 1 || l.Max > model.MaxSequenceLength || l.Min > l.Max:
			f.add(dscSequences, "%s: length is { min: %d, max: %d }; give 1 <= min <= max <= %d", where, l.Min, l.Max, model.MaxSequenceLength)
		}
		f.checkMustSee(where, sq)
		f.checkSequenceArguments(where, sq, sc)
	}
}

func (f *discoveryFile) checkMustSee(where string, sq model.Sequence) {
	if sq.MustSee != nil && len(sq.MustSee) == 0 {
		f.add(dscSequences, "%s: must_see is an empty list; give an outcome its sequences must reach, such as { on: withdraw, if: { $.body.error: too_little } }, or leave the key out", where)
	}
	seen := map[string]int{}
	for i, ms := range sq.MustSee {
		mw := fmt.Sprintf("%s: must_see[%d]", where, i)
		switch {
		case ms.On == "":
			f.add(dscSequences, "%s: on is required: the operation whose fact shows the outcome", mw)
		case !slices.Contains(sq.Operations, ms.On):
			f.add(dscSequences, "%s: on %s isn't one of operations (%s); name one of them", mw, ms.On, nameList(sq.Operations))
		}
		f.checkPathMap(dscSequences, mw+": if", &ms.If, "such as if: { $.body.error: too_little }")
		var cond map[string]any
		if ms.If.Decode(&cond) != nil {
			continue
		}
		key := ms.On + " " + canonicalJSON(cond)
		if first, dup := seen[key]; dup {
			f.add(dscSequences, "%s says the same as must_see[%d]; give it once", mw, first)
			continue
		}
		seen[key] = i
	}
}

func (f *discoveryFile) checkSequenceArguments(where string, sq model.Sequence, sc *model.Scenario) {
	steps := map[string]*model.Step{}
	if sc != nil {
		for i := range sc.Steps {
			steps[sc.Steps[i].ID] = &sc.Steps[i]
		}
	}
	if sq.Arguments != nil && len(sq.Arguments) == 0 {
		f.add(dscSequences, "%s: arguments is an empty mapping; give an operation the paths in its with that take generated values, or leave the key out", where)
	}
	if sq.Domains != nil && len(sq.Domains) == 0 {
		f.add(dscSequences, "%s: domains is an empty mapping; give each argument a domain, or leave the key out", where)
	}
	used := map[string]bool{}
	for _, op := range slices.Sorted(maps.Keys(sq.Arguments)) {
		args := sq.Arguments[op]
		aw := where + ": arguments." + op
		if !slices.Contains(sq.Operations, op) {
			f.add(dscSequences, "%s: %s isn't one of operations (%s); give arguments only to an operation", aw, op, nameList(sq.Operations))
			continue
		}
		if len(args) == 0 {
			f.add(dscSequences, "%s is empty; name each argument and the path in the step's with that takes it, such as { key: $.args[1] }", aw)
		}
		paths := map[string]string{}
		for _, name := range slices.Sorted(maps.Keys(args)) {
			used[name] = true
			if !expr.VarName(name) {
				f.add(dscSequences, "%s: argument %q isn't a name of letters, digits and _; rename it", aw, name)
			} else if _, ok := sq.Domains[name]; !ok {
				f.add(dscSequences, "%s: argument %s has no domain; give it one under domains", aw, name)
			}
			raw := args[name]
			p, err := expr.ParsePath(raw)
			if err != nil || !strings.HasPrefix(raw, "$.") {
				f.add(dscSequences, "%s: argument %s: %q isn't a path into the step's with, such as $.args[1]", aw, name, raw)
				continue
			}
			c := p.String()
			if other, dup := paths[c]; dup {
				f.add(dscSequences, "%s: arguments %s and %s both name %s; give each its own path", aw, other, name, raw)
				continue
			}
			paths[c] = name
			if st := steps[op]; st != nil {
				v, err := p.ValueAt(st.With)
				switch {
				case err != nil:
					f.add(dscSequences, "%s: argument %s: step %s's with has no value at %s, which the generated value would replace (%v); give the step a value there", aw, name, op, raw, err)
				case v == nil:
				default:
					switch v.(type) {
					case string, int, int64, float64, bool:
					default:
						f.add(dscSequences, "%s: argument %s: step %s's with holds a list or mapping at %s; name a single value", aw, name, op, raw)
					}
				}
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(sq.Domains)) {
		dom := sq.Domains[name]
		dw := where + ": domains." + name
		if !used[name] {
			f.add(dscSequences, "%s: no operation's arguments name %s; remove it, or give it to an argument", dw, name)
		}
		kinds := dom.Kinds()
		switch {
		case len(kinds) != 1:
			f.add(dscSequences, "%s gives %s; give exactly one of text, int and enum", dw, nameList(kinds))
		case dom.Text != nil:
			f.checkText(dscSequences, dw, dom.Text)
		case dom.Int != nil:
			f.checkInt(dscSequences, dw, dom.Int)
		case dom.Enum != nil:
			f.checkEnum(dscSequences, dw, dom.Enum)
		default:
			f.add(dscSequences, "%s is a %s domain, which a sequence's argument can't take; give text, int or enum", dw, kinds[0])
		}
	}
	f.checkSequenceModel(where, sq, steps)
}

func (f *discoveryFile) checkSequenceModel(where string, sq model.Sequence, steps map[string]*model.Step) {
	m := sq.Model
	if m == nil {
		return
	}
	mw := where + ": model"
	roles := map[string]string{}
	need := func(role, op string, args ...string) bool {
		if prev, dup := roles[op]; dup {
			f.add(dscSequences, "%s: %s is in both %s and %s; give an operation one role", mw, op, prev, role)
			return false
		}
		roles[op] = role
		if !slices.Contains(sq.Operations, op) {
			f.add(dscSequences, "%s.%s: %s isn't one of operations (%s)", mw, role, op, nameList(sq.Operations))
			return false
		}
		if role != "reads" && f.c.SendsDifferentRequests(steps[op]) {
			f.add(dscSequences, "%s.%s: %s sends different requests at once (its step's copies), and a model gives an operation one effect, so it can't say what they leave behind together; leave the operation out of the model, or let every copy send the same method, path, query and body", mw, role, op)
			return false
		}
		for _, a := range args {
			if _, ok := sq.Arguments[op][a]; !ok {
				f.add(dscSequences, "%s.%s: %s has no argument %s, which the model reads; give it one under arguments.%s", mw, role, op, a, op)
			}
		}
		return true
	}
	if m.HasStates() {
		f.checkSequenceStates(mw, sq, steps, need)
		return
	}
	if len(sq.Arguments) == 0 {
		f.add(dscSequences, "%s needs arguments: a model keeps the value each write gives a key, so its operations need their key and value from arguments", mw)
	}
	if len(m.Writes) == 0 || len(m.Reads) == 0 {
		f.add(dscSequences, "%s needs writes and reads: a model without a read checks nothing, and one without a write has nothing to check", mw)
	}
	for _, op := range m.Writes {
		need("writes", op, model.ModelKey, model.ModelValue)
	}
	for _, op := range m.Deletes {
		need("deletes", op, model.ModelKey)
	}
	for _, op := range slices.Sorted(maps.Keys(m.Reads)) {
		rd := m.Reads[op]
		need("reads", op, model.ModelKey)
		rw := mw + ".reads." + op
		f.checkModelRead(rw, op, rd, steps[op])
		if rd.Absent.Kind == 0 {
			f.add(dscSequences, "%s: absent is required: the value at fact when no write gave the key one, such as null", rw)
		}
	}
}

func (f *discoveryFile) checkModelRead(rw, op string, rd model.ModelRead, st *model.Step) {
	if _, err := expr.ParsePath(rd.Fact); err != nil || !strings.HasPrefix(rd.Fact, "$.") {
		f.add(dscSequences, "%s: fact %q isn't a path into the step's fact, such as $.stdout_json.value; give the path that holds the value read", rw, rd.Fact)
	}
	if st != nil && len(st.ExpectOneOf) > 0 {
		f.add(dscSequences, "%s: step %s uses expect_one_of; a read the model checks needs expect, which the model's claim on fact joins", rw, op)
	}
}

func SequenceWithoutCleanup(from string) string {
	return "its template " + from + " has no cleanup, so a sequence can't return the state it changes: each would start where the one before stopped, and neither a catch nor a replay could be trusted; give the template a cleanup that undoes what its steps do"
}

func (f *discoveryFile) checkFaults() {
	if f.emptyList(dscFaults, "faults", len(f.d.Faults), "fault") {
		return
	}
	ids := map[string]int{}
	for i, ft := range f.d.Faults {
		where := entryWhere("faults", i, ft.ID)
		f.checkEntryID(dscFaults, where, ft.ID, ids, "faults", i)
		if ft.Driver == "" {
			f.add(dscFaults, "%s: driver is required: a driver %s declares with official: fake", where, f.r.ConfigPath)
		} else if dc, ok := f.c.Drivers[ft.Driver]; !ok {
			f.add(dscFaults, "%s: driver %s isn't a driver in %s; name one declared with official: fake", where, ft.Driver, f.r.ConfigPath)
		} else if dc.Official != model.OfficialFake {
			f.add(dscFaults, "%s: driver %s isn't a fake (it is %s); name a driver declared with official: fake, whose sim makes the fault", where, ft.Driver, dc.Label())
		}
		op, args := "fail", &ft.Fail
		if ft.Respond.Kind != 0 {
			op, args = "respond", &ft.Respond
		}
		var with any
		switch {
		case ft.Fail.Kind != 0 && ft.Respond.Kind != 0:
			f.add(dscFaults, "%s: gives both fail and respond; give one, the fake operation that makes the fault", where)
		case ft.Fail.Kind == 0 && ft.Respond.Kind == 0:
			f.add(dscFaults, "%s: needs fail or respond: the arguments of the fake's fail or respond step, such as fail: { route: \"*\", status: 503 }", where)
		case args.Kind != yaml.MappingNode || len(args.Content) == 0:
			f.add(dscFaults, "%s: %s must be a mapping of the fake's %s arguments, such as { route: \"*\", status: 503 }", where, op, op)
		default:
			if err := args.Decode(&with); err != nil {
				f.add(dscFaults, "%s: %s: %v", where, op, err)
			}
		}
		if len(ft.Scenarios) == 0 || len(ft.Scenarios) > model.MaxFaultScenarios {
			f.add(dscFaults, "%s: scenarios lists %d scenarios; list 1 to %d", where, len(ft.Scenarios), model.MaxFaultScenarios)
		}
		seen := map[string]int{}
		for j, id := range ft.Scenarios {
			if first, dup := seen[id]; dup {
				f.add(dscFaults, "%s: scenarios lists %s twice (scenarios[%d] and scenarios[%d]); list it once", where, id, first, j)
				continue
			}
			seen[id] = j
			if sc := f.scenario(dscFaults, fmt.Sprintf("%s: scenarios[%d]", where, j), "scenario", id); sc != nil {
				f.checkFaultOverlap(where, op, ft, with, sc)
			}
		}
		switch ft.Expect {
		case model.FaultExpectPass, model.FaultExpectFail:
		case "":
			f.add(dscFaults, "%s: expect is required: pass, when the scenario must still pass with the fault, or fail, when it must fail as it declares", where)
		default:
			f.add(dscFaults, "%s: expect %q; write pass or fail", where, ft.Expect)
		}
	}
}

func (f *discoveryFile) checkExpectations() {
	if f.emptyList(dscExpectations, "expectations", len(f.d.Expectations), "scenario") {
		return
	}
	seen := map[string]int{}
	for i, id := range f.d.Expectations {
		if first, dup := seen[id]; dup {
			f.add(dscExpectations, "expectations lists %s twice (expectations[%d] and expectations[%d]); list it once", id, first, i)
			continue
		}
		seen[id] = i
		if !f.resolve {
			continue
		}
		sc, isScenario := f.scenarios[id]
		_, isTable := f.tables[id]
		switch {
		case isScenario && sc.Case != nil:
			f.add(dscExpectations, "expectations[%d]: %s is a case of table %s, whose expectations are the table's, shared by every row; name a scenario of its own", i, id, sc.Case.Table)
		case isTable:
			f.add(dscExpectations, "expectations[%d]: %s is a table, whose expectations are shared by every row; name a scenario of its own", i, id)
		case !isScenario:
			f.add(dscExpectations, "expectations[%d]: %s isn't a scenario in a listed specification; name a scenario's id", i, id)
		}
	}
}

func (f *discoveryFile) checkDifferential() {
	df := f.d.Differential
	if df == nil {
		return
	}
	if n := f.c.Environment.MaxInstances(); f.c.Environment != nil && n < 2 {
		f.add(dscDifferential, "differential starts the reference on an instance of its own beside the one discover runs on, but %s; %s to at least 2", model.InstancesAllowed(f.r.ConfigPath, n), model.RaiseInstancesMax)
	}
	if df.Reference == nil || len(df.Reference.EnvironmentVar) == 0 {
		f.add(dscDifferential, "differential.reference.environment_var is required: the environment variables that start the reference instead of the application, such as { APP_IMAGE: ref }")
	} else {
		for _, name := range slices.Sorted(maps.Keys(df.Reference.EnvironmentVar)) {
			switch {
			case !environmentVarName.MatchString(name):
				f.add(dscDifferential, "differential.reference.environment_var: invalid name %q; a name is capital letters, digits and _, not starting with a digit", name)
			case strings.HasPrefix(name, "PROCTOR_"):
				f.add(dscDifferential, "differential.reference.environment_var sets %s; Proctor sets the PROCTOR_ variables of each instance itself, so name a variable of your environment's own, such as APP_IMAGE", name)
			}
		}
	}
	if len(df.Compare) == 0 || len(df.Compare) > model.MaxDifferentialPaths {
		f.add(dscDifferential, "differential.compare lists %d paths; list 1 to %d paths into a step's fact, such as $.body", len(df.Compare), model.MaxDifferentialPaths)
	}
	seen := map[string]int{}
	for i, p := range df.Compare {
		if first, dup := seen[p]; dup {
			f.add(dscDifferential, "differential.compare lists %s twice (compare[%d] and compare[%d]); list it once", p, first, i)
			continue
		}
		seen[p] = i
		f.checkPath(dscDifferential, fmt.Sprintf("differential.compare[%d]", i), p)
	}
	if len(df.Cases) == 0 {
		f.add(dscDifferential, "differential.cases is required: the tables of cases whose generated cases run against both, each with an entry in cases")
	}
	families := map[string]bool{}
	for _, fam := range f.d.Cases {
		families[fam.Table] = true
	}
	seen = map[string]int{}
	for i, id := range df.Cases {
		if first, dup := seen[id]; dup {
			f.add(dscDifferential, "differential.cases lists %s twice (cases[%d] and cases[%d]); list it once", id, first, i)
			continue
		}
		seen[id] = i
		where := fmt.Sprintf("differential.cases[%d]", i)
		if f.table(dscDifferential, where, "table", id) == nil && f.resolve {
			continue
		}
		if !families[id] {
			f.add(dscDifferential, "%s: table %s has no entry in cases, so no case of it is generated; give it one, or remove it", where, id)
		}
	}
}

func (f *discoveryFile) checkCatalogue() {
	if f.emptyList(dscCatalogue, "catalogue", len(f.d.Catalogue), "requirement") {
		return
	}
	ids := map[string]int{}
	for i, e := range f.d.Catalogue {
		where := entryWhere("catalogue", i, e.ID)
		f.checkEntryID(dscCatalogue, where, e.ID, ids, "catalogue", i)
		if strings.TrimSpace(e.Requirement) == "" {
			f.add(dscCatalogue, "%s: requirement is required: the requirement in words, such as a user's name is at most 100 characters", where)
		}
		if len(e.CheckedBy) == 0 {
			f.add(dscCatalogue, "%s: checked_by is required: the scenarios, tables, table cases (<table>/<case>) or invariants that check the requirement; a requirement nothing checks is drift", where)
		}
		seen := map[string]int{}
		for j, ref := range e.CheckedBy {
			if first, dup := seen[ref]; dup {
				f.add(dscCatalogue, "%s: checked_by lists %s twice (checked_by[%d] and checked_by[%d]); list it once", where, ref, first, j)
				continue
			}
			seen[ref] = j
			switch {
			case !f.resolve || f.checks(ref):
			case f.mutant[ref]:
				f.add(dscCatalogue, "%s: checked_by[%d] %s is a mutant, and a mutant isn't a check: it is a defect a check must catch; name the scenarios, tables, table cases (<table>/<case>) or invariants that check the requirement", where, j, ref)
			default:
				f.add(dscCatalogue, "%s: checked_by[%d] %s names no scenario, table, table case (<table>/<case>) or invariant; correct it, or remove it", where, j, ref)
			}
		}
	}
}

func (f *discoveryFile) checks(ref string) bool {
	kind, _ := CatalogueRefs{scenarios: f.scenarios, tables: f.tables, invariants: f.invariant}.Classify(ref)
	return kind != ""
}

func (r *Report) discoveryFeatures(used map[string]string) {
	d := r.Discovery
	if d == nil {
		return
	}
	for _, u := range []struct {
		key  string
		used bool
	}{
		{"cases", d.Cases != nil},
		{"catalogue", d.Catalogue != nil},
		{"checkpoints", d.Checkpoints != nil},
		{"differential", d.Differential != nil},
		{"expectations", d.Expectations != nil},
		{"faults", d.Faults != nil},
		{"implications", d.Implications != nil},
		{"sequences", d.Sequences != nil},
		{"list_domain", slices.ContainsFunc(d.Cases, func(cf model.CaseFamily) bool {
			return slices.ContainsFunc(slices.Collect(maps.Values(cf.Domains)), func(dm model.Domain) bool { return dm.List != nil })
		})},
		{"sequence_arguments", slices.ContainsFunc(d.Sequences, func(sq model.Sequence) bool { return sq.Arguments != nil })},
		{"sequence_must_see", slices.ContainsFunc(d.Sequences, func(sq model.Sequence) bool { return sq.MustSee != nil })},
		{"sequence_model", slices.ContainsFunc(d.Sequences, func(sq model.Sequence) bool { return sq.Model != nil })},
		{"sequence_states", slices.ContainsFunc(d.Sequences, func(sq model.Sequence) bool { return sq.Model.HasStates() })},
	} {
		if _, ok := used["discover."+u.key]; !ok && u.used {
			used["discover."+u.key] = r.DiscoveryPath + " " + u.key
		}
	}
}
