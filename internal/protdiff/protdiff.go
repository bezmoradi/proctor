package protdiff

import (
	"encoding/json"
	"fmt"
	"maps"
	"math/big"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/bezmoradi/proctor/protocol/duration"
	"github.com/bezmoradi/proctor/protocol/pattern"
	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/expr"
	"proctor/internal/gitrepo"
	"proctor/internal/integrity"
	"proctor/internal/model"
	"proctor/internal/strictyaml"
)

type FileChange struct {
	Change  string `json:"change"`
	Path    string `json:"path"`
	From    string `json:"from,omitempty"`
	OldMode string `json:"old_mode,omitempty"`
	NewMode string `json:"new_mode,omitempty"`
}

type ScenarioChange struct {
	Change   string `json:"change"`
	ID       string `json:"id"`
	File     string `json:"file"`
	FromFile string `json:"from_file,omitempty"`
	FromID   string `json:"from_id,omitempty"`
	Kept     *int   `json:"assertions_kept,omitempty"`
	NotKept  *int   `json:"assertions_not_kept,omitempty"`
	Modified bool   `json:"modified,omitempty"`
}

type Weakening struct {
	Scenario       string   `json:"scenario,omitempty"`
	Step           string   `json:"step,omitempty"`
	Driver         string   `json:"driver,omitempty"`
	Mutant         string   `json:"mutant,omitempty"`
	Proof          string   `json:"proof,omitempty"`
	Coverage       string   `json:"coverage,omitempty"`
	File           string   `json:"file,omitempty"`
	Route          string   `json:"route,omitempty"`
	Kind           string   `json:"kind"`
	Detail         string   `json:"detail"`
	Changes        []string `json:"changes,omitempty"`
	AssertionsLost int      `json:"assertions_lost"`

	addition bool
}

type DriverChange struct {
	Driver string `json:"driver"`
	Kind   string `json:"kind"`
	Detail string `json:"detail"`
}

type ExpectationChange struct {
	Scenario string `json:"scenario"`
	Step     string `json:"step"`
	What     string `json:"what"`
	From     string `json:"from"`
	To       string `json:"to"`
}

type AssertionMove struct {
	Scenario  string `json:"scenario"`
	FromStep  string `json:"from_step"`
	ToStep    string `json:"to_step"`
	Assertion string `json:"assertion"`
	Value     string `json:"value,omitempty"`
}

type Result struct {
	Base         string              `json:"base"`
	Head         string              `json:"head"`
	Files        []FileChange        `json:"files"`
	Scenarios    []ScenarioChange    `json:"scenarios"`
	Weakenings   []Weakening         `json:"weakenings"`
	Additions    []Weakening         `json:"additions"`
	Drivers      []DriverChange      `json:"driver_changes"`
	Expectations []ExpectationChange `json:"expectation_changes"`
	Moves        []AssertionMove     `json:"assertion_moves"`
	Added        []AddedStep         `json:"added_steps,omitempty"`
	Information  []Information       `json:"information,omitempty"`

	routeFiles   map[string]bool
	suppressions []Suppression
}

func (r Result) MarshalJSON() ([]byte, error) {
	type fields Result
	f := fields(r)
	if f.Files == nil {
		f.Files = []FileChange{}
	}
	if f.Scenarios == nil {
		f.Scenarios = []ScenarioChange{}
	}
	if f.Weakenings == nil {
		f.Weakenings = []Weakening{}
	}
	if f.Additions == nil {
		f.Additions = []Weakening{}
	}
	if f.Drivers == nil {
		f.Drivers = []DriverChange{}
	}
	if f.Expectations == nil {
		f.Expectations = []ExpectationChange{}
	}
	if f.Moves == nil {
		f.Moves = []AssertionMove{}
	}
	return json.Marshal(f)
}

type Suppression struct {
	Path string `json:"path"`
	Line int    `json:"line"`
}

type AddedStep struct {
	Table        string   `json:"table,omitempty"`
	Scenario     string   `json:"scenario,omitempty"`
	Step         string   `json:"step"`
	Phase        string   `json:"phase"`
	Do           string   `json:"do"`
	Identity     string   `json:"identity,omitempty"`
	Variant      string   `json:"variant,omitempty"`
	With         string   `json:"with,omitempty"`
	Timing       string   `json:"timing,omitempty"`
	UnlessPassed string   `json:"unless_passed,omitempty"`
	Expect       []string `json:"expect"`
}

func (r *Result) Count() int { return len(r.Files) }

func (r *Result) Suppressions() []Suppression { return r.suppressions }

func (w Weakening) Place(configPath string) string {
	switch {
	case w.Scenario != "":
		return strings.TrimSpace(w.Scenario + " " + w.Step)
	case w.Driver != "":
		return "driver " + w.Driver
	case w.Proof != "" && w.Mutant != "":
		return proofPlace + " " + w.Proof + " mutant " + w.Mutant
	case w.Mutant != "":
		return "mutant " + w.Mutant
	case w.Proof != "":
		return proofPlace + " " + w.Proof
	case w.Coverage != "":
		return w.Coverage
	case w.File != "" && w.Route != "":
		return w.File + " route " + w.Route
	case w.File != "":
		return w.File
	}
	return configPath
}

func BaseForTestMerge(repo *gitrepo.Repo, merge, prHead string) (string, error) {
	m, err := repo.ResolveCommit(merge)
	if err != nil {
		return "", err
	}
	h, err := repo.ResolveCommit(prHead)
	if err != nil {
		return "", err
	}
	parents, err := repo.Parents(m)
	if err != nil {
		return "", err
	}
	if len(parents) != 2 {
		return "", fmt.Errorf("commit %s has %s; a test merge has exactly 2, so check out GitHub's test merge of the pull request, with fetch-depth: 2", m, plural.Count(len(parents), "parent"))
	}
	if parents[1] != h {
		return "", fmt.Errorf("second parent of %s is %s, not the pull request head %s; give --pr-head the head of the pull request whose test merge is checked out", m, parents[1], h)
	}
	return repo.ResolveCommit(parents[0])
}

func CheckMergeBase(repo *gitrepo.Repo, base, head string) error {
	_, err := MergeBase(repo, base, head)
	return err
}

func MergeBase(repo *gitrepo.Repo, base, head string) (string, error) {
	b, err := repo.ResolveCommit(base)
	if err != nil {
		return "", err
	}
	h, err := repo.ResolveCommit(head)
	if err != nil {
		return "", err
	}
	bases, err := repo.MergeBases(b, h)
	switch {
	case err != nil:
		return "", err
	case len(bases) == 0:
		return "", fmt.Errorf("base %s and head %s have no merge base (unrelated histories, or a shallow clone without their common history), so the base can't be confirmed; check out with fetch-depth: 0, or give a base the head shares history with", b, h)
	case len(bases) > 1:
		return "", fmt.Errorf("base %s and head %s have %d merge bases (%s), so the base for change detection isn't unique; merge the base branch into the head, or test GitHub's test merge with --pr-head", b, h, len(bases), strings.Join(bases, ", "))
	}
	return bases[0], nil
}

type RequiresError struct {
	Findings []integrity.Finding
}

type MissingConfigError struct {
	Path, Base, Head string
}

func (e *MissingConfigError) Error() string {
	head := e.Head
	if head == WorkingTree {
		head = "the working tree"
	}
	where := fmt.Sprintf("is in neither %s nor %s", e.Base, head)
	if e.Base == e.Head {
		where = "isn't in " + e.Base
	}
	return fmt.Sprintf("%s %s, so nothing tells which files are protected; give --config the configuration's path from the repository's root, letter case included, and compare versions that hold it", e.Path, where)
}

func (e *RequiresError) Error() string {
	msgs := make([]string, len(e.Findings))
	for i, f := range e.Findings {
		msgs[i] = f.Rule + ": " + f.Path + ": " + f.Message
	}
	return strings.Join(msgs, "; ")
}

func Compute(repo Source, base, head, configPath string) (*Result, error) {
	return compute(repo, base, head, configPath, true)
}

func ComputeCheckedHead(repo Source, base, head, configPath string) (*Result, error) {
	return compute(repo, base, head, configPath, false)
}

func compute(source Source, base, head, configPath string, checkRequires bool) (*Result, error) {
	repo := &records{Source: source, byOID: map[string]*record{}}
	b, err := repo.ResolveCommit(base)
	if err != nil {
		return nil, err
	}
	h, err := repo.ResolveCommit(head)
	if err != nil {
		return nil, err
	}
	bt, err := repo.Tree(b)
	if err != nil {
		return nil, err
	}
	ht, err := repo.Tree(h)
	if err != nil {
		return nil, err
	}
	root := path.Dir(configPath)
	if root == "." || root == "" {
		return nil, fmt.Errorf("configuration %q must sit inside a protected root folder", configPath)
	}

	_, inBase := bt[configPath]
	_, inHead := ht[configPath]
	if !inBase && !inHead {
		return nil, &MissingConfigError{Path: configPath, Base: b, Head: h}
	}

	if e, ok := ht[configPath]; ok && e.Regular() && checkRequires {
		data, err := repo.Blob(e.OID)
		if err != nil {
			return nil, err
		}
		if fs := headRequires(configPath, data); len(fs) > 0 {
			return nil, &RequiresError{Findings: fs}
		}
	}

	extra := append(protectedPaths(repo, bt, configPath), protectedPaths(repo, ht, configPath)...)

	res := &Result{Base: b, Head: h}
	var removed, added []FileChange
	var protected []string
	for _, p := range union(bt, ht) {
		if !integrity.Protected(p, root, extra) {
			continue
		}
		protected = append(protected, p)
		be, inBase := bt[p]
		he, inHead := ht[p]
		switch {
		case inBase && !inHead:
			removed = append(removed, FileChange{Change: "removed", Path: p, OldMode: be.Mode})
		case !inBase && inHead:
			added = append(added, FileChange{Change: "added", Path: p, NewMode: he.Mode})
		case be.OID != he.OID || be.Mode != he.Mode:
			c := FileChange{Change: "modified", Path: p}
			if be.Mode != he.Mode {
				c.OldMode, c.NewMode = be.Mode, he.Mode
			}
			res.Files = append(res.Files, c)
		}
	}

	used := map[int]bool{}
	for _, rm := range removed {
		moved := false
		for i, ad := range added {
			if !used[i] && bt[rm.Path].OID == ht[ad.Path].OID && bt[rm.Path].Mode == ht[ad.Path].Mode {
				used[i] = true
				moved = true
				res.Files = append(res.Files, FileChange{Change: "moved", Path: ad.Path, From: rm.Path})
				break
			}
		}
		if !moved {
			res.Files = append(res.Files, rm)
		}
	}
	for i, ad := range added {
		if !used[i] {
			res.Files = append(res.Files, ad)
		}
	}
	sort.Slice(res.Files, func(i, j int) bool { return res.Files[i].Path < res.Files[j].Path })

	bc, bFound, bLoose, err := readConfig(repo, bt, configPath)
	if err != nil {
		return nil, err
	}
	hc, hFound, hLoose, err := readConfig(repo, ht, configPath)
	if err != nil {
		return nil, err
	}
	bm, bWhy, err := readManifest(repo, bt, bc, configPath)
	if err != nil {
		return nil, err
	}
	hm, hWhy, err := readManifest(repo, ht, hc, configPath)
	if err != nil {
		return nil, err
	}
	for _, side := range []struct{ name, why string }{{"base's", bWhy}, {"head's", hWhy}} {
		if side.why != "" {
			res.Weakenings = append(res.Weakenings, Weakening{Kind: "not_analysed",
				Detail: "the " + side.name + " " + side.why + ", so which specifications it lists is unknown: every YAML file under " + root + "/ that could be a specification was compared as one, and specification placement wasn't compared; validation refuses it; read the file diff"})
		}
	}
	for _, side := range []struct {
		name  string
		cfg   *model.Config
		loose bool
	}{{"base's", bc, bLoose}, {"head's", hc, hLoose}} {
		if side.loose {
			res.Weakenings = append(res.Weakenings, Weakening{Kind: "not_analysed",
				Detail: "the " + side.name + " " + configPath + " doesn't decode with this build, as one of another release series or with a mistyped key doesn't, so it was compared without the keys this build doesn't know; read the file diff for those"})
		}
		if side.cfg == nil {
			continue
		}
		for _, pr := range side.cfg.CanonicalPaths() {
			res.Weakenings = append(res.Weakenings, Weakening{Kind: "not_analysed",
				Detail: "the " + side.name + " " + configPath + ": " + pr.Message + " (" + pr.Rule + "), so only the first spelling was compared, and a change to the second isn't reported; read the file diff for it"})
		}
	}
	bSpecs := specSide{tree: bt, root: root, configPath: configPath, mutants: mutantsPath(bc, configPath), listed: listedSpecs(bm, root)}
	hSpecs := specSide{tree: ht, root: root, configPath: configPath, mutants: mutantsPath(hc, configPath), listed: listedSpecs(hm, root)}
	repo.readAhead(protected, bSpecs, hSpecs)
	switch {
	case bc != nil && hc != nil:
		ws, ds := compareDrivers(bc, hc, bt, ht, root)
		res.Weakenings = append(res.Weakenings, ws...)
		res.Drivers = append(res.Drivers, ds...)
		res.Weakenings = append(res.Weakenings, compareConfig(bc, hc)...)
		res.Weakenings = append(res.Weakenings, compareMinted(bc, hc)...)
		iw, ic := compareIdentityCheck(bc, hc)
		res.Weakenings = append(res.Weakenings, iw...)
		res.Drivers = append(res.Drivers, ic...)
		mw, err := compareMutation(repo, bt, ht, bc, hc, configPath)
		if err != nil {
			return nil, err
		}
		res.Weakenings = append(res.Weakenings, mw...)
		cw, err := compareCoverage(repo, bSpecs, hSpecs, bc, hc)
		if err != nil {
			return nil, err
		}
		res.Weakenings = append(res.Weakenings, cw...)
		dw, de, err := compareDiscovery(repo, bt, ht, bc, hc, configPath)
		if err != nil {
			return nil, err
		}
		res.Weakenings = append(res.Weakenings, dw...)
		res.Expectations = append(res.Expectations, de...)
		res.Weakenings = append(res.Weakenings, compareScrub(bc, hc)...)
		res.Weakenings = append(res.Weakenings, compareApprovedLogs(bc, hc)...)
		iw2, ie := compareInvariants(bc, hc)
		res.Weakenings = append(res.Weakenings, iw2...)
		res.Expectations = append(res.Expectations, ie...)
		fw, fe := compareFixtures(bc, hc)
		res.Weakenings = append(res.Weakenings, fw...)
		res.Expectations = append(res.Expectations, fe...)
		pw, pe := comparePlacement(bm, hm, bc, hc)
		res.Weakenings = append(res.Weakenings, pw...)
		res.Expectations = append(res.Expectations, pe...)
	case bFound && !hFound:
		res.Weakenings = append(res.Weakenings, Weakening{File: configPath, Kind: "not_analysed",
			Detail: "it was removed, so nothing it configured can run and none of it was compared; read the file diff"})
	case hc != nil && !bFound:
		ws, ds := compareDrivers(&model.Config{}, hc, bt, ht, root)
		res.Weakenings = append(res.Weakenings, ws...)
		res.Drivers = append(res.Drivers, ds...)
		res.Weakenings = append(res.Weakenings, additions(compareRelations(&model.Config{}, hc))...)
		_, ic := compareIdentityCheck(&model.Config{}, hc)
		res.Drivers = append(res.Drivers, ic...)
	case bFound && hFound && (bt[configPath].OID != ht[configPath].OID || bt[configPath].Mode != ht[configPath].Mode):
		res.Weakenings = append(res.Weakenings, Weakening{Kind: "not_analysed",
			Detail: configPath + " changed but one side doesn't decode as a configuration, so its drivers, mutants, coverage, discovery campaign, scrub rules, approved logs, invariants, fixtures, conditions and specification placement weren't compared; read the file diff"})
	}

	proofWs, proofEs, err := compareProofs(repo, configPath, proofSide{name: "base", tree: bt, manifest: bm, found: bFound}, proofSide{name: "head", tree: ht, manifest: hm, found: hFound})
	if err != nil {
		return nil, err
	}
	res.Weakenings = append(res.Weakenings, proofWs...)
	res.Expectations = append(res.Expectations, proofEs...)

	bSet, err := scenarios(repo, bSpecs)
	if err != nil {
		return nil, err
	}
	hSet, err := scenarios(repo, hSpecs)
	if err != nil {
		return nil, err
	}
	bs, hs := bSet.byID, hSet.byID
	for _, d := range []struct {
		side string
		set  scenarioSet
	}{{"base", bSet}, {"head", hSet}} {
		for _, x := range d.set.dups {
			res.Weakenings = append(res.Weakenings, Weakening{Scenario: x.id, Kind: "not_analysed",
				Detail: fmt.Sprintf("the %s holds scenario or case id %s more than once, in %s and %s, so only one of them was compared and a weakening in another may not be listed; validation refuses it (INT-02); read the file diff", d.side, x.id, x.first, x.again)})
		}
		for _, x := range d.set.spellings {
			if be, he := bt[x.file], ht[x.file]; be.OID == he.OID && be.Mode == he.Mode {
				continue
			}
			res.Weakenings = append(res.Weakenings, Weakening{File: x.file, Kind: "not_analysed",
				Detail: fmt.Sprintf("the %s's %s: %s (%s), so only the first spelling was compared, and a change to the second isn't reported; read the file diff for it", d.side, x.file, x.problem.Message, x.problem.Rule)})
		}
	}
	unparsed := map[string]bool{}
	for _, d := range []struct {
		side string
		set  scenarioSet
	}{{"base", bSet}, {"head", hSet}} {
		for _, p := range dedupe(d.set.unparsed) {
			if be, he := bt[p], ht[p]; unparsed[p] || be.OID == he.OID && be.Mode == he.Mode {
				continue
			}
			unparsed[p] = true
			res.Weakenings = append(res.Weakenings, Weakening{File: p, Kind: "not_analysed",
				Detail: fmt.Sprintf("the %s's copy doesn't parse, so its scenarios weren't compared or listed as removed or added; fix it, as validation refuses it, or read its diff", d.side)})
		}
	}
	renames := pairRenames(bs, hs)
	changes, err := compareScenarios(bs, hs, renames)
	if err != nil {
		return nil, err
	}
	var compared []ScenarioChange
	for _, c := range append(changes, compareOrder(renamedOrder(bSet.order, renames), hSet.order)...) {
		if (c.Change == "removed" || c.Change == "added") && unparsed[c.File] {
			continue
		}
		compared = append(compared, c)
	}
	res.Scenarios = compared
	logTables := map[string]bool{}
	transcriptTables := map[string]bool{}
	logOptTables := map[string]bool{}
	seenTables := tablesOf(bs)
	seenWeakening := map[string]bool{}
	seenChange := map[ExpectationChange]bool{}
	for _, c := range res.Scenarios {
		b, h := bs[c.baseID()].typed, hs[c.ID].typed
		if c.compared() {
			res.Weakenings = append(res.Weakenings, transcriptDropped(c, b, h, hs[c.ID].file, transcriptTables)...)
			res.Weakenings = append(res.Weakenings, approvedLogDropped(c, b, h, hs[c.ID].file, logOptTables)...)
		}
		if c.compared() && b != nil && h != nil {
			switch {
			case b.Case != nil && h.Case != nil:
				key := hs[c.ID].file + "\x00" + h.Case.Key
				if !logTables[key] {
					logTables[key] = true
					res.Weakenings = append(res.Weakenings, compareExpectLogs("table "+h.Case.Label(), b.ExpectLogs, h.ExpectLogs, failingLevels(bc), failingLevels(hc))...)
				}
			default:
				res.Weakenings = append(res.Weakenings, compareExpectLogs(c.ID, b.ExpectLogs, h.ExpectLogs, failingLevels(bc), failingLevels(hc))...)
			}
		}
		switch {
		case c.Change == "removed" && b != nil && b.Case != nil:
			res.Weakenings = append(res.Weakenings, Weakening{Scenario: c.ID, Kind: "table_row_removed",
				Detail: "row " + c.ID + " of table " + b.Case.Label() + " and its assertions were removed" + unlistedNote(bs[c.ID].file, ht, hSpecs.listed), AssertionsLost: scenarioAssertions(b)})
		case c.Change == "removed" && b != nil:
			res.Weakenings = append(res.Weakenings, Weakening{Scenario: c.ID, Kind: "scenario_removed",
				Detail: "the scenario and all its assertions were removed" + unlistedNote(bs[c.ID].file, ht, hSpecs.listed), AssertionsLost: scenarioAssertions(b)})
		case c.Change == "removed":
			res.Weakenings = append(res.Weakenings, Weakening{Scenario: c.ID, Kind: "scenario_removed", Detail: "the scenario was removed" + unlistedNote(bs[c.ID].file, ht, hSpecs.listed)})
		case c.Change == "added" && h != nil && h.Case != nil:
			res.Weakenings = append(res.Weakenings, additions(addedRowWaivers(c.ID, h))...)
			res.Added = append(res.Added, addedRowSteps(c.ID, h, seenTables)...)
		case c.Change == "added" && h != nil:
			for _, st := range append(append(append(append([]model.Step(nil), h.Setup...), h.Steps...), h.Cleanup...), h.Teardown...) {
				res.Weakenings = append(res.Weakenings, additions(addedStepWaivers(c.ID, st, "the scenario is added"))...)
			}
			res.Added = append(res.Added, addedSteps(c.ID, h, nil, seenTables)...)
		case c.compared() && b != nil && h != nil:
			w, e, m := compareSteps(c.ID, b, h, bc, hc)
			if b.Name != h.Name {
				owner := c.ID
				if h.Case != nil {
					owner = "table " + h.Case.Label()
				}
				e = append(e, ExpectationChange{Scenario: owner, What: "name", From: strconv.Quote(b.Name), To: strconv.Quote(h.Name)})
			}
			w = append(w, compareCredentialSources(c.ID, b, h, bc, hc)...)
			w = append(w, compareConditions(c.ID, b, h, bc, hc)...)
			ow, oe := compareOS(c.ID, b, h)
			w, e = append(w, ow...), append(e, oe...)
			for _, x := range w {
				if key := canonical(x); !seenWeakening[key] {
					seenWeakening[key] = true
					res.Weakenings = append(res.Weakenings, x)
				}
			}
			for _, x := range e {
				if !seenChange[x] {
					seenChange[x] = true
					res.Expectations = append(res.Expectations, x)
				}
			}
			res.Moves = append(res.Moves, m...)
			res.Added = append(res.Added, addedSteps(c.ID, h, b, seenTables)...)
		case c.compared():
			res.Weakenings = append(res.Weakenings, Weakening{Scenario: c.ID, Kind: "not_analysed",
				Detail: "the scenario changed but one side doesn't decode as a specification; read the file diff"})
		}
	}
	info, err := uncaughtScenarios(repo, ht, hc, configPath, res.Scenarios, hs)
	if err != nil {
		return nil, err
	}
	res.Information = info
	simWs, simEs, routeFiles, err := compareSimRoutes(repo, root, bt, ht, protected, bs, hs, bc, hc)
	if err != nil {
		return nil, err
	}
	res.Weakenings = append(res.Weakenings, simWs...)
	res.routeFiles = routeFiles
	res.Expectations = append(res.Expectations, simEs...)
	files, err := bodyFileChanges(bodyFileSide{repo: repo, tree: bt, cfg: bc, root: root}, bodyFileSide{repo: repo, tree: ht, cfg: hc, root: root}, bs, hs, renames)
	if err != nil {
		return nil, err
	}
	res.Expectations = append(res.Expectations, files...)
	approved, err := approvedChanges(repo, bt, ht, configPath)
	if err != nil {
		return nil, err
	}
	res.Expectations = append(res.Expectations, approved...)
	if err := compareTampering(repo, configPath, protected, bFound, tamperSide{tree: bt, cfg: bc, scenario: bs}, tamperSide{tree: ht, cfg: hc, scenario: hs}, res); err != nil {
		return nil, err
	}
	res.splitAdditions()
	return res, nil
}

type scenarioVersion struct {
	file  string
	text  *scenarioText
	typed *model.Scenario
}

type duplicate struct {
	id, first, again string
}

type spelling struct {
	file    string
	problem model.Problem
}

func listedSpecs(m *model.Manifest, root string) map[string]bool {
	if m == nil {
		return nil
	}
	out := map[string]bool{}
	for _, e := range m.Specifications {
		out[root+"/"+e.Path] = true
	}
	return out
}

func unlistedNote(p string, tree map[string]gitrepo.Entry, listed map[string]bool) string {
	if e, ok := tree[p]; !ok || !e.Regular() || listed == nil || listed[p] {
		return ""
	}
	return ": the manifest no longer lists " + p + ", which still holds it, so it no longer runs; validation refuses a specification the manifest doesn't list (INT-05)"
}

type scenarioSet struct {
	byID      map[string]scenarioVersion
	order     map[string][]string
	unparsed  []string
	dups      []duplicate
	spellings []spelling
}

func scenarios(repo *records, side specSide) (scenarioSet, error) {
	out := map[string]scenarioVersion{}
	order := map[string][]string{}
	var unparsed []string
	var dups []duplicate
	var spellings []spelling
	for _, p := range slices.Sorted(maps.Keys(side.tree)) {
		if !side.holds(p) {
			continue
		}
		rec, err := repo.of(side.tree[p].OID)
		if err != nil {
			return scenarioSet{}, err
		}
		spec := rec.specification()
		if spec.unparsed {
			unparsed = append(unparsed, p)
			continue
		}
		for _, sc := range spec.entries {
			if !sc.named {
				unparsed = append(unparsed, p)
				continue
			}
			if prev, dup := out[sc.id]; dup {
				dups = append(dups, duplicate{id: sc.id, first: prev.file, again: p})
			}
			out[sc.id] = scenarioVersion{file: p, text: sc.text}
			order[p] = append(order[p], sc.id)
		}
		if spec.typed == nil {
			continue
		}
		if spec.badTables {
			unparsed = append(unparsed, p)
		}
		for _, pr := range spec.spellings {
			spellings = append(spellings, spelling{file: p, problem: pr})
		}
		for i := range spec.typed.Scenarios {
			sc := &spec.typed.Scenarios[i]
			if c := sc.Case; c != nil {
				if prev, dup := out[sc.ID]; dup {
					dups = append(dups, duplicate{id: sc.ID, first: prev.file, again: p + " (table " + c.Label() + ")"})
				} else {
					out[sc.ID] = scenarioVersion{file: p, text: &scenarioText{canon: c.Canon}, typed: sc}
					order[p] = append(order[p], sc.ID)
				}
				continue
			}
			if v, ok := out[sc.ID]; ok && v.file == p {
				v.typed = sc
				out[sc.ID] = v
			}
		}
	}
	return scenarioSet{byID: out, order: order, unparsed: unparsed, dups: dups, spellings: spellings}, nil
}

func compareOrder(base, head map[string][]string) []ScenarioChange {
	var out []ScenarioChange
	for _, file := range slices.Sorted(maps.Keys(head)) {
		b, ok := base[file]
		if !ok {
			continue
		}
		bSeq, hSeq := commonOrder(b, head[file]), commonOrder(head[file], b)
		kept := map[string]bool{}
		for _, id := range longestCommon(bSeq, hSeq) {
			kept[id] = true
		}
		for _, id := range hSeq {
			if !kept[id] {
				out = append(out, ScenarioChange{Change: "reordered", ID: id, File: file})
			}
		}
	}
	return out
}

func commonOrder(ids, other []string) []string {
	keep, seen := map[string]bool{}, map[string]bool{}
	for _, id := range other {
		keep[id] = true
	}
	var out []string
	for _, id := range ids {
		if keep[id] && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

type specSide struct {
	tree                      map[string]gitrepo.Entry
	root, configPath, mutants string
	listed                    map[string]bool
}

func (s specSide) holds(p string) bool {
	return scenarioFile(p, s.tree[p], s.root, s.configPath, s.mutants, s.listed)
}

func scenarioFile(p string, e gitrepo.Entry, root, configPath, mutants string, listed map[string]bool) bool {
	if listed != nil {
		return listed[p] && p != configPath && p != mutants && e.Regular()
	}
	return strings.HasPrefix(p, root+"/") && yamlFile(p) &&
		p != configPath && p != mutants && !strings.HasPrefix(p, root+"/environments/") && !strings.HasPrefix(p, approvedRoot(configPath)) && e.Regular()
}

func (c ScenarioChange) baseID() string {
	if c.FromID != "" {
		return c.FromID
	}
	return c.ID
}

func (c ScenarioChange) compared() bool {
	return c.Change == "modified" || c.Change == "renamed" || c.Modified
}

func compareScenarios(base, head map[string]scenarioVersion, renames map[string]renameMatch) ([]ScenarioChange, error) {
	var out []ScenarioChange
	renamed := map[string]bool{}
	for _, m := range renames {
		renamed[m.base] = true
	}
	for _, id := range slices.Sorted(maps.Keys(base)) {
		b := base[id]
		h, ok := head[id]
		if renamed[id] {
			continue
		}
		if !ok {
			out = append(out, ScenarioChange{Change: "removed", ID: id, File: b.file})
			continue
		}
		same, err := b.text.same(h.text)
		if err != nil {
			return nil, err
		}
		switch {
		case b.file != h.file:
			out = append(out, ScenarioChange{Change: "moved", ID: id, File: h.file, FromFile: b.file, Modified: !same})
		case !same:
			out = append(out, ScenarioChange{Change: "modified", ID: id, File: h.file})
		}
	}
	for _, id := range slices.Sorted(maps.Keys(head)) {
		if _, ok := base[id]; ok {
			continue
		}
		if m, ok := renames[id]; ok {
			out = append(out, ScenarioChange{Change: "renamed", ID: id, File: head[id].file, FromID: m.base, Kept: new(m.kept), NotKept: new(m.claims - m.kept)})
			continue
		}
		out = append(out, ScenarioChange{Change: "added", ID: id, File: head[id].file})
	}
	return out, nil
}

func protectedPaths(repo *records, tree map[string]gitrepo.Entry, configPath string) []string {
	e, ok := tree[configPath]
	if !ok || !e.Regular() {
		return nil
	}
	rec, err := repo.of(e.OID)
	if err != nil {
		return nil
	}
	doc, err := rec.document().Node()
	if err != nil {
		return nil
	}
	n := mappingValue(doc, "protected_paths")
	if n == nil {
		return nil
	}
	var paths []string
	if n.Decode(&paths) != nil {
		return nil
	}
	return paths
}

func readConfig(repo *records, tree map[string]gitrepo.Entry, configPath string) (cfg *model.Config, found, loose bool, err error) {
	e, ok := tree[configPath]
	if !ok {
		return nil, false, false, nil
	}
	if !e.Regular() {
		return nil, true, false, nil
	}
	rec, err := repo.of(e.OID)
	if err != nil {
		return nil, true, false, err
	}
	var strict model.Config
	if rec.document().Decode(&strict) == nil {
		return &strict, true, false, nil
	}
	data, err := repo.Blob(e.OID)
	if err != nil {
		return nil, true, false, err
	}
	var lenient model.Config
	if yaml.Unmarshal(data, &lenient) != nil {
		return nil, true, false, nil
	}
	return &lenient, true, true, nil
}

func compareDrivers(b, h *model.Config, bt, ht map[string]gitrepo.Entry, root string) ([]Weakening, []DriverChange) {
	var out []Weakening
	var added []DriverChange
	for _, name := range slices.Sorted(maps.Keys(b.Drivers)) {
		hd, ok := h.Drivers[name]
		if !ok {
			continue
		}
		bd := b.Drivers[name]
		switch {
		case !bd.Repository() && !hd.Repository() && bd.Official != hd.Official:
			out = append(out, Weakening{Driver: name, Kind: "driver_origin_changed",
				Detail: fmt.Sprintf("official %s became official %s; every step that names %s now runs another program",
					orNone(bd.Official), orNone(hd.Official), name)})
		case bd.Repository() != hd.Repository() || bd.Official != hd.Official:
			out = append(out, Weakening{Driver: name, Kind: "driver_origin_changed",
				Detail: fmt.Sprintf("%s became %s; every step that names %s now runs another program", originLabel(bd), originLabel(hd), name)})
		case hd.Repository():
			ws, ds := compareRepository(name, bd, hd, bt, ht, model.DriverFolder(root, name))
			out = append(out, ws...)
			added = append(added, ds...)
		}
		bp, hp := resolvedPolicy(b, name), resolvedPolicy(h, name)
		if bd.PolicyFrom != hd.PolicyFrom {
			group := fmt.Sprintf("its steps no longer share state checks with driver %s's", bd.PolicyFrom)
			if hd.PolicyFrom != "" {
				group = fmt.Sprintf("its steps now share state checks with driver %s's", hd.PolicyFrom)
			}
			out = append(out, policyChanged(name, fmt.Sprintf("policy_from %s became %s, and %s", orNone(bd.PolicyFrom), orNone(hd.PolicyFrom), group), bp, hp))
			continue
		}
		if hd.PolicyFrom != "" {
			continue
		}
		if canonical(bp) == canonical(hp) {
			continue
		}
		nb, nh := bp, hp
		if bound, boundChanges, wasRest, nowRest, ok := simFileBound(name, bd.Official, hd.Official, nb, nh); ok {
			out = append(out, bound...)
			added = append(added, boundChanges...)
			if canonical(wasRest) == canonical(nowRest) {
				continue
			}
			nb, nh = wasRest, nowRest
		}
		if allowed, wasRest, nowRest, ok := simTargetAllowed(name, bd.Official, hd.Official, nb, nh); ok {
			out = append(out, allowed...)
			if canonical(wasRest) == canonical(nowRest) {
				continue
			}
			nb, nh = wasRest, nowRest
		}
		if opened, wasRest, nowRest, ok := networkAllowed(name, bd.Official, hd.Official, nb, nh); ok {
			out = append(out, opened...)
			if canonical(wasRest) == canonical(nowRest) {
				continue
			}
			nb, nh = wasRest, nowRest
		}
		if started, wasRest, nowRest, ok := startAllowed(name, bd.Official, hd.Official, nb, nh); ok {
			out = append(out, started...)
			if canonical(wasRest) == canonical(nowRest) {
				continue
			}
			nb, nh = wasRest, nowRest
		}
		if widened, narrowed, wasRest, nowRest, ok := scopeChanged(name, bd.Official, hd.Official, nb, nh); ok {
			out = append(out, widened...)
			added = append(added, narrowed...)
			if canonical(wasRest) == canonical(nowRest) {
				continue
			}
			nb, nh = wasRest, nowRest
		}
		if longer, wasRest, nowRest, ok := timeoutsLonger(name, bd.Official, hd.Official, nb, nh); ok {
			out = append(out, longer...)
			if canonical(wasRest) == canonical(nowRest) {
				continue
			}
			nb, nh = wasRest, nowRest
		}
		if gained, declared, ok := httpPolicyGained(name, bd.Official, hd.Official, nb, nh); ok {
			out = append(out, gained...)
			added = append(added, declared...)
			continue
		}
		if changed, ok := dockerScopeChanged(name, model.DriverConfig{Official: bd.Official, Policy: bp}, model.DriverConfig{Official: hd.Official, Policy: hp}); ok {
			out = append(out, changed...)
			continue
		}
		if bd.Official == officialCLI && hd.Official == officialCLI {
			out = append(out, cliPolicyChanged(name, nb, nh, hp))
			continue
		}
		out = append(out, policyChanged(name, "", nb, nh))
	}
	for _, name := range slices.Sorted(maps.Keys(h.Drivers)) {
		if _, inBase := b.Drivers[name]; inBase {
			continue
		}
		hd := h.Drivers[name]
		hp := resolvedPolicy(h, name)
		from := ""
		if hd.PolicyFrom != "" {
			from = fmt.Sprintf(" (policy_from %s, so it shares state checks with it)", hd.PolicyFrom)
		}
		origin := "official " + orNone(hd.Official)
		if hd.Repository() {
			origin = fmt.Sprintf("repository driver in %s/ with command %s, image %s, operations %s,", model.DriverFolder(root, name), canonical(hd.Command), orNone(hd.Image), canonical(hd.Operations))
		}
		added = append(added, DriverChange{Driver: name, Kind: "driver_added",
			Detail: fmt.Sprintf("%s with policy %s%s; its steps may touch what this policy allows", origin, canonical(hp), from)})
		out = append(out, addedSimTarget(name, hd, hp)...)
		_, hpRest, _ := stripKey(hp, model.SimTargetKey)
		if gained, declared, ok := httpPolicyGained(name, officialHTTP, hd.Official, nil, hpRest); ok {
			out = append(out, gained...)
			added = append(added, declared...)
		}
	}
	return out, added
}

func originLabel(d model.DriverConfig) string {
	if d.Repository() {
		return "a repository driver"
	}
	return "official " + orNone(d.Official)
}

func compareRepository(name string, b, h model.DriverConfig, bt, ht map[string]gitrepo.Entry, folder string) ([]Weakening, []DriverChange) {
	var out []Weakening
	var changes []DriverChange
	if changed := folderFiles(bt, ht, folder+"/"); len(changed) > 0 {
		out = append(out, Weakening{Driver: name, Kind: "driver_source_changed",
			Detail: fmt.Sprintf("%s/ changed (%s): every step that names %s runs other code once this merges; review the change as you would the application's", folder, strings.Join(changed, ", "), name)})
	}
	if !slices.Equal(b.Command, h.Command) {
		out = append(out, Weakening{Driver: name, Kind: "driver_command_changed",
			Detail: fmt.Sprintf("command %s became %s: every step that names %s runs another command once this merges", canonical(b.Command), canonical(h.Command), name)})
	}
	switch {
	case b.Image != "" && h.Image == "":
		changes = append(changes, DriverChange{Driver: name, Kind: "driver_image_removed",
			Detail: fmt.Sprintf("image %s was removed, so an authoritative run no longer starts %s and every scenario that uses it is NOT_RUN", b.Image, name)})
	case b.Image != h.Image:
		out = append(out, Weakening{Driver: name, Kind: "driver_image_changed",
			Detail: fmt.Sprintf("image %s became %s: every step that names %s runs in another image once this merges; check where the image comes from before approving", orNone(b.Image), h.Image, name)})
	}
	for _, op := range keysOf(b.Operations, h.Operations) {
		was, inBase := b.Operations[op]
		now, inHead := h.Operations[op]
		switch {
		case inBase && inHead && was == "act" && now == "observe":
			out = append(out, Weakening{Driver: name, Kind: "operation_now_observes",
				Detail: fmt.Sprintf("operation %s.%s was act and is now observe: its steps no longer need a state check after them, and the rules for writes no longer apply to them", name, op)})
		case inBase && inHead && was != now && now == "compute":
			out = append(out, Weakening{Driver: name, Kind: "operation_now_computes",
				Detail: fmt.Sprintf("operation %s.%s was %s and is now compute: its steps no longer need an expectation, a state check or a check that setup is exercised, and no rule treats them as reading or writing the application", name, op, was)})
		case inBase && inHead && was != now:
			changes = append(changes, DriverChange{Driver: name, Kind: "operations_changed",
				Detail: fmt.Sprintf("operation %s.%s was %s and is now %s", name, op, was, now)})
		case !inBase:
			changes = append(changes, DriverChange{Driver: name, Kind: "operations_changed",
				Detail: fmt.Sprintf("operation %s.%s was added as %s", name, op, now)})
		case !inHead:
			changes = append(changes, DriverChange{Driver: name, Kind: "operations_changed",
				Detail: fmt.Sprintf("operation %s.%s (%s) was removed", name, op, was)})
		}
	}
	return out, changes
}

func resolvedPolicy(c *model.Config, name string) any {
	if p, err := c.PolicyOf(name); err == nil {
		return p
	}
	return c.Drivers[name].Policy
}

const (
	officialHTTP   = "http"
	officialDocker = "docker"
)

func dockerScopeChanged(name string, b, h model.DriverConfig) ([]Weakening, bool) {
	if b.Official != officialDocker || h.Official != officialDocker {
		return nil, false
	}
	was, ok := dockerScope(b.Policy)
	if !ok {
		return nil, false
	}
	now, ok := dockerScope(h.Policy)
	if !ok {
		return nil, false
	}
	out := []Weakening{}
	for _, e := range now {
		if !slices.Contains(was, e) {
			out = append(out, Weakening{Driver: name, Kind: "docker_scope_widened",
				Detail: fmt.Sprintf("docker scope gained %s: specifications can now read objects carrying it", e)})
		}
	}
	for _, e := range was {
		if !slices.Contains(now, e) {
			out = append(out, Weakening{Driver: name, Kind: "docker_scope_narrowed",
				Detail: fmt.Sprintf("docker scope lost %s: absence checks now pass for objects carrying only it", e)})
		}
	}
	return out, true
}

func dockerScope(policy any) ([]string, bool) {
	pol, isObject := policy.(map[string]any)
	if !isObject || len(pol) != 1 {
		return nil, false
	}
	entries, isList := pol["scope"].([]any)
	if !isList {
		return nil, false
	}
	var out []string
	for _, e := range entries {
		entry, isObject := e.(map[string]any)
		if !isObject || len(entry) != 2 {
			return nil, false
		}
		label, labelIsText := entry["label"].(string)
		value, valueIsText := entry["value"].(string)
		if !labelIsText || !valueIsText {
			return nil, false
		}
		out = append(out, label+"="+value)
	}
	return out, true
}

func httpPolicyGained(name, wasOfficial, nowOfficial string, was, now any) ([]Weakening, []DriverChange, bool) {
	if wasOfficial != officialHTTP || nowOfficial != officialHTTP {
		return nil, nil, false
	}
	wasPol, ok := httpPolicy(was)
	if !ok {
		return nil, nil, false
	}
	nowPol, ok := httpPolicy(now)
	if !ok {
		return nil, nil, false
	}
	out := []Weakening{}
	declared := []DriverChange{}
	for _, d := range nowPol.destructive {
		if !slices.Contains(wasPol.destructive, d) {
			declared = append(declared, DriverChange{Driver: name, Kind: "destructive_declared",
				Detail: fmt.Sprintf("destructive gained %s: EXE-09 now refuses it on a fixed target unless an earlier related read guards it", d)})
		}
	}
	for _, d := range wasPol.destructive {
		if !slices.Contains(nowPol.destructive, d) {
			out = append(out, Weakening{Driver: name, Kind: "destructive_removed",
				Detail: fmt.Sprintf("destructive lost %s: EXE-09 no longer guards it, so it may act on a target the scenario didn't create without a check", d)})
		}
	}
	for _, r := range nowPol.reads {
		if !slices.Contains(wasPol.reads, r) {
			out = append(out, Weakening{Driver: name, Kind: "read_declared",
				Detail: fmt.Sprintf("%s reads gained %s: its responses now count as state checks after a write, and eventually, consistently and never may repeat it", name, r)})
		}
	}
	for _, s := range nowPol.shows {
		if !slices.Contains(wasPol.shows, s) {
			read, act, _ := strings.Cut(s, showsSeparator)
			out = append(out, Weakening{Driver: name, Kind: "state_check_declared",
				Detail: fmt.Sprintf("%s now shows %s: its responses count as the state check after a request to %s, which EXE-07 would otherwise refuse as unrelated", read, act, act)})
		}
	}
	if nowPol.maxBody > wasPol.maxBody {
		out = append(out, Weakening{Driver: name, Kind: "max_body_bytes_higher",
			Detail: fmt.Sprintf("max_body_bytes %d became %d; its steps may now send larger request bodies (HTTP-14)", wasPol.maxBody, nowPol.maxBody)})
	}
	return out, declared, true
}

const defaultHTTPMaxBody = 16 << 20

const showsSeparator = " shows "

type httpPolicyEntries struct {
	reads, shows, destructive []string
	maxBody                   int64
}

func httpPolicy(policy any) (httpPolicyEntries, bool) {
	none := httpPolicyEntries{maxBody: defaultHTTPMaxBody}
	if policy == nil {
		return none, true
	}
	pol, isObject := policy.(map[string]any)
	if !isObject || len(pol) == 0 {
		return none, false
	}
	for k := range pol {
		if k != "reads" && k != "shows" && k != "destructive" && k != "max_body_bytes" {
			return none, false
		}
	}
	maxBody := int64(defaultHTTPMaxBody)
	if raw, has := pol["max_body_bytes"]; has {
		n, ok := wholeNumber(raw)
		if !ok || n < 1 {
			return none, false
		}
		maxBody = n
	}
	var reads, shows, destructive []string
	if raw, has := pol["reads"]; has {
		entries, isList := raw.([]any)
		if !isList {
			return none, false
		}
		for _, e := range entries {
			entry, isObject := e.(map[string]any)
			if !isObject {
				return none, false
			}
			method, methodIsText := entry["method"].(string)
			p, pathIsText := entry["path"].(string)
			_, hasShows := entry["shows"]
			if !methodIsText || !pathIsText || len(entry) != 2 && !(len(entry) == 3 && hasShows) {
				return none, false
			}
			read := method + " " + p
			reads = append(reads, read)
			if hasShows {
				listed, ok := textList(entry["shows"])
				if !ok {
					return none, false
				}
				for _, act := range listed {
					shows = append(shows, read+showsSeparator+act)
				}
			}
		}
	}
	if raw, has := pol["shows"]; has {
		entries, isList := raw.([]any)
		if !isList {
			return none, false
		}
		for _, e := range entries {
			entry, isObject := e.(map[string]any)
			if !isObject || len(entry) != 2 {
				return none, false
			}
			p, pathIsText := entry["path"].(string)
			acts, ok := textList(entry["acts"])
			if !pathIsText || !ok {
				return none, false
			}
			for _, act := range acts {
				shows = append(shows, "GET "+p+showsSeparator+act)
			}
		}
	}
	if raw, has := pol["destructive"]; has {
		entries, isList := raw.([]any)
		if !isList {
			return none, false
		}
		for _, e := range entries {
			entry, isObject := e.(map[string]any)
			if !isObject || len(entry) != 2 {
				return none, false
			}
			method, methodIsText := entry["method"].(string)
			p, pathIsText := entry["path"].(string)
			if !methodIsText || !pathIsText {
				return none, false
			}
			destructive = append(destructive, method+" "+p)
		}
	}
	return httpPolicyEntries{reads: reads, shows: shows, destructive: destructive, maxBody: maxBody}, true
}

func wholeNumber(raw any) (int64, bool) {
	switch n := raw.(type) {
	case int:
		return int64(n), true
	case int64:
		return n, true
	case uint64:
		if n > 1<<62 {
			return 0, false
		}
		return int64(n), true
	}
	return 0, false
}

func lengthRange(v any) (int64, int64, bool) {
	if n, ok := wholeNumber(v); ok {
		return n, n, true
	}
	bounds, isBounds := v.(map[string]any)
	if !isBounds {
		return 0, 0, false
	}
	lo, hi := int64(0), int64(-1)
	for k, raw := range bounds {
		n, ok := wholeNumber(raw)
		switch {
		case !ok:
			return 0, 0, false
		case k == model.LengthAtLeast:
			lo = n
		case k == model.LengthAtMost:
			hi = n
		default:
			return 0, 0, false
		}
	}
	return lo, hi, true
}

func textList(raw any) ([]string, bool) {
	list, isList := raw.([]any)
	if !isList {
		return nil, false
	}
	out := make([]string, 0, len(list))
	for _, e := range list {
		s, isText := e.(string)
		if !isText {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}

func compareConfig(b, h *model.Config) []Weakening {
	var out []Weakening
	weaken := func(kind, format string, args ...any) {
		out = append(out, Weakening{Kind: kind, Detail: fmt.Sprintf(format, args...)})
	}
	for _, name := range slices.Sorted(maps.Keys(h.Identities)) {
		was := b.Identities[name].AcceptedVariants
		for _, v := range h.Identities[name].AcceptedVariants {
			if !slices.Contains(was, v) {
				weaken("variant_accepted", "identity %s: credential variant %s is now accepted, so a step using it no longer has to expect 401 or 403 (AUTH-06)", name, v)
			}
		}
	}
	bl, hl := limitsOf(b.TimeLimits), limitsOf(h.TimeLimits)
	switch {
	case bl.err != "" || hl.err != "":
		if bl.raw != hl.raw {
			weaken("not_analysed", "time_limits %s became %s, but one side doesn't parse; read the file diff", bl.raw, hl.raw)
		}
	default:
		if hl.maxWindow > bl.maxWindow {
			weaken("max_window_longer", "time_limits.max_window %s became %s; time checks may now wait or watch longer", duration.Format(bl.maxWindow), duration.Format(hl.maxWindow))
		}
		if hl.maxCall > bl.maxCall {
			weaken("max_call_longer", "time_limits.max_call %s became %s; the default call timeout and a step's timeout may now let a call wait longer before it errors", duration.Format(bl.maxCall), duration.Format(hl.maxCall))
		}
	}
	var bp, hp []string
	if b.Redaction != nil {
		bp = b.Redaction.JSONPaths
	}
	if h.Redaction != nil {
		hp = h.Redaction.JSONPaths
	}
	headPaths := make([]string, 0, len(hp))
	for _, jp := range hp {
		if c, ok := expr.CanonicalPattern(jp); ok {
			jp = c
		}
		headPaths = append(headPaths, jp)
	}
	for _, jp := range bp {
		c, ok := expr.CanonicalPattern(jp)
		if !ok {
			c = jp
		}
		if !redactionCovered(c, headPaths) {
			weaken("redaction_removed", "redaction.json_paths entry %s was removed; that value is no longer redacted in the evidence", jp)
		}
	}
	headHeaders := h.Redaction.HeaderNames()
	if b.Redaction != nil {
		for _, name := range b.Redaction.Headers {
			if !headHeaders[strings.ToLower(name)] {
				weaken("redaction_removed", "redaction.headers entry %s was removed; that header's value is no longer redacted in the evidence", name)
			}
		}
	}
	out = append(out, compareAppLogs(b.AppLogs, h.AppLogs)...)
	out = append(out, compareRelations(b, h)...)
	return out
}

func redactionCovered(base string, head []string) bool {
	for _, h := range head {
		if base == h || expr.Under(base, h) {
			return true
		}
	}
	return false
}

func identityCheckText(c *model.Config) string {
	ic := c.IdentityCheck
	driver, err := c.IdentityCheckDriver()
	if err != nil || driver == "" {
		driver = orNone(ic.Driver)
	}
	return fmt.Sprintf("{ driver: %s, path: %q, user_id: %s }", driver, ic.Path, ic.UserID)
}

func identityCheckDriver(c *model.Config) string {
	if d, err := c.IdentityCheckDriver(); err == nil {
		return d
	}
	return c.IdentityCheck.Driver
}

func compareIdentityCheck(b, h *model.Config) ([]Weakening, []DriverChange) {
	switch {
	case b.IdentityCheck == nil && h.IdentityCheck == nil:
		return nil, nil
	case h.IdentityCheck == nil:
		return []Weakening{{Driver: identityCheckDriver(b), Kind: "identity_check_removed",
			Detail: fmt.Sprintf("identity_check %s was removed; a run no longer checks, before the first scenario, that each identity's token belongs to the user its binding names, so a scenario meant to keep one user from another's data may test a user against their own (AUTH-04)", identityCheckText(b))}}, nil
	case b.IdentityCheck == nil:
		return nil, []DriverChange{{Driver: identityCheckDriver(h), Kind: "identity_check_added",
			Detail: fmt.Sprintf("identity_check %s: each identity is checked before the first scenario (AUTH-04)", identityCheckText(h))}}
	}
	bt, ht := identityCheckText(b), identityCheckText(h)
	bp, _ := expr.Canonical(b.IdentityCheck.UserID)
	hp, _ := expr.Canonical(h.IdentityCheck.UserID)
	if bt == ht || (identityCheckDriver(b) == identityCheckDriver(h) && b.IdentityCheck.Path == h.IdentityCheck.Path && bp != "" && bp == hp) {
		return nil, nil
	}
	return []Weakening{{Driver: identityCheckDriver(h), Kind: "identity_check_changed",
		Detail: fmt.Sprintf("identity_check %s became %s; judge whether the new endpoint and path still name the user each token belongs to (AUTH-04)", bt, ht)}}, nil
}

func compareRelations(b, h *model.Config) []Weakening {
	was := map[string]bool{}
	for _, rel := range b.Relations {
		for _, sh := range rel.Shows {
			was[rel.Entry(sh)] = true
		}
	}
	var out []Weakening
	reported := map[string]bool{}
	for _, rel := range h.Relations {
		for _, sh := range rel.Shows {
			e := rel.Entry(sh)
			if was[e] || reported[e] {
				continue
			}
			reported[e] = true
			_, actKnown := b.Drivers[rel.Act.Driver]
			_, readKnown := b.Drivers[sh.Driver]
			out = append(out, Weakening{Driver: rel.Act.Driver, Kind: "state_check_declared", addition: !actKnown && !readKnown,
				Detail: fmt.Sprintf("relations gained %s: a read on driver %s of %s now counts as the state check after an act on driver %s on %s, which EXE-07 would otherwise refuse as on another driver, and as the guard before a destructive act on it as written (EXE-09); judge whether the act really changes what that read shows", e, sh.Driver, sh.Target, rel.Act.Driver, rel.Act.Target)})
		}
	}
	return out
}

func compareAppLogs(b, h *model.AppLogs) []Weakening {
	var out []Weakening
	weaken := func(kind, format string, args ...any) {
		out = append(out, Weakening{Kind: kind, Detail: fmt.Sprintf(format, args...)})
	}
	switch {
	case b == nil:
		return nil
	case h == nil:
		weaken("app_logs_removed", "app_logs was removed; errors in the application's log no longer fail a scenario")
		return out
	}
	hl := h.EffectiveLevels()
	for _, l := range b.EffectiveLevels() {
		if !slices.Contains(hl, l) {
			weaken("app_log_level_removed", "app_logs.levels no longer includes %s; lines at that level no longer fail a scenario", l)
		}
	}
	if b.LevelKey() != h.LevelKey() {
		weaken("app_log_field_changed", "app_logs.level_field %s became %s; lines are now judged by another field, and may no longer be seen as errors", b.LevelKey(), h.LevelKey())
	}
	if b.MessageKey() != h.MessageKey() {
		weaken("app_log_field_changed", "app_logs.message_field %s became %s; expect_logs entries are now matched against another field", b.MessageKey(), h.MessageKey())
	}
	if b.FormatName() != h.FormatName() {
		weaken("app_log_field_changed", "app_logs.format %s became %s; lines are now read as another format, and may no longer be seen as errors", b.FormatName(), h.FormatName())
	}
	var shorter []string
	for _, src := range []struct {
		name string
		otel bool
	}{{"app_logs.file", false}, {"app_logs.otel", true}} {
		if was, now := b.FlushWaitFor(src.otel), h.FlushWaitFor(src.otel); now < was {
			shorter = append(shorter, fmt.Sprintf("%s instead of %s with %s", duration.Format(now), duration.Format(was), src.name))
		}
	}
	if len(shorter) > 0 {
		weaken("app_log_flush_shorter", "app_logs.flush_wait %s became %s: a scenario now waits %s in the binding for the application's last log lines, so an error written after that is no longer seen", flushText(b), flushText(h), strings.Join(shorter, ", and "))
	}
	if !b.UnparsedAllowed() && h.UnparsedAllowed() {
		weaken("app_log_unparsed_allowed", "app_logs.unparsed became allow; a line that doesn't read as %s is now skipped instead of making the scenario ERROR, so an error written in another format passes", h.FormatName())
	}
	bn, hn := b.NumberLevels(), h.NumberLevels()
	for _, n := range slices.Sorted(maps.Keys(bn)) {
		was, now := bn[n], hn[n]
		if was == now || !slices.Contains(b.EffectiveLevels(), was) || slices.Contains(hl, now) {
			continue
		}
		if now == "" {
			weaken("app_log_level_removed", "app_logs.level_numbers no longer maps %d to %s; lines at level %d no longer fail a scenario", n, was, n)
		} else {
			weaken("app_log_level_removed", "app_logs.level_numbers maps %d to %s instead of %s; lines at level %d no longer fail a scenario", n, now, was, n)
		}
	}
	return out
}

func flushText(a *model.AppLogs) string {
	if a.FlushWait == "" {
		return "(unset)"
	}
	return a.FlushWait
}

func failingLevels(c *model.Config) []string {
	if c == nil || c.AppLogs == nil {
		return (&model.AppLogs{}).EffectiveLevels()
	}
	return c.AppLogs.EffectiveLevels()
}

func compareExpectLogs(scenario string, b, h []model.LogExpectation, bLevels, hLevels []string) []Weakening {
	var out []Weakening
	weaken := func(kind, format string, args ...any) {
		out = append(out, Weakening{Scenario: scenario, Kind: kind, Detail: fmt.Sprintf(format, args...)})
	}
	head := map[string]model.LogExpectation{}
	for _, e := range h {
		head[e.Key()] = e
	}
	for _, e := range b {
		if slices.Contains(bLevels, strings.ToUpper(e.Level)) {
			continue
		}
		what := fmt.Sprintf("%s %s", strings.ToUpper(e.Level), canonical(e.Message))
		now, kept := head[e.Key()]
		switch {
		case !kept:
			weaken("log_expectation_removed", "expect_logs %s was removed; the scenario no longer checks that the application writes such a line", what)
		case e.Count != nil && now.Count == nil:
			weaken("log_expectation_removed", "expect_logs %s: count %d was removed; any number of such lines, one or more, now passes", what, *e.Count)
		}
	}
	for _, e := range h {
		if !slices.Contains(hLevels, strings.ToUpper(e.Level)) {
			continue
		}
		what := fmt.Sprintf("%s %s", strings.ToUpper(e.Level), canonical(e.Message))
		allowed, was, by := logLimit(b, e)
		_, now, _ := logLimit(h, e)
		switch {
		case !allowed:
			weaken("log_error_allowed", "expect_logs now allows %s%s; such lines no longer fail the scenario", what, countText(e.Count))
		case was == nil:
		case by.Key() == e.Key() && now == nil:
			weaken("log_count_removed", "expect_logs %s: count %d was removed; any number of such lines is now accepted", what, *was)
		case by.Key() == e.Key() && *now > *was:
			weaken("log_count_raised", "expect_logs %s: count %d became %d; more such lines are now accepted", what, *was, *now)
		case headHas(head, by.Key()):
		case now == nil:
			weaken("log_count_removed", "expect_logs %s: any number of such lines is now accepted; before, they also matched %s %s, whose count allowed exactly %d", what, strings.ToUpper(by.Level), canonical(by.Message), *was)
		case *now > *was:
			weaken("log_count_raised", "expect_logs %s: %s are now accepted; before, they also matched %s %s, whose count allowed exactly %d", what, plural.Count(*now, "such line"), strings.ToUpper(by.Level), canonical(by.Message), *was)
		}
	}
	return out
}

func headHas(head map[string]model.LogExpectation, key string) bool {
	_, ok := head[key]
	return ok
}

func logLimit(list []model.LogExpectation, e model.LogExpectation) (bool, *int, model.LogExpectation) {
	allowed := false
	var limit *int
	var by model.LogExpectation
	for _, o := range list {
		if !logCovers(o, e) {
			continue
		}
		if !allowed {
			by = o
		}
		allowed = true
		if o.Count != nil && (limit == nil || *o.Count < *limit || *o.Count == *limit && o.Key() == e.Key()) {
			limit, by = o.Count, o
		}
	}
	return allowed, limit, by
}

func logCovers(o, e model.LogExpectation) bool {
	switch {
	case !strings.EqualFold(o.Level, e.Level):
		return false
	case o.Message.Fields == nil && e.Message.Fields == nil:
		return o.Message.Text == e.Message.Text
	case o.Message.Fields != nil && e.Message.Fields != nil:
		return o.Message.Holds(e.Message.Fields)
	}
	return false
}

func countText(c *int) string {
	if c == nil {
		return " (any number of times)"
	}
	return fmt.Sprintf(" (count %d)", *c)
}

type limits struct {
	maxWindow time.Duration
	maxCall   time.Duration
	raw, err  string
}

func limitsOf(tl *model.TimeLimits) limits {
	l := limits{maxWindow: model.DefaultMaxWindow, maxCall: model.DefaultMaxCall, raw: "(defaults)"}
	if tl == nil {
		return l
	}
	l.raw = fmt.Sprintf("{max_window: %s, max_call: %s}", orNone(tl.MaxWindow), orNone(tl.MaxCall))
	parse := func(s string, into *time.Duration) {
		if s == "" {
			return
		}
		d, err := duration.Parse(s)
		if err != nil || d <= 0 {
			l.err = s
			return
		}
		*into = d
	}
	parse(tl.MaxWindow, &l.maxWindow)
	parse(tl.MaxCall, &l.maxCall)
	return l
}

func headRequires(configPath string, data []byte) []integrity.Finding {
	doc, err := strictyaml.Parse(data)
	if err != nil {
		return []integrity.Finding{integrity.RequiresUnreadable(configPath, "it doesn't parse: "+err.Error())}
	}
	if req := mappingValue(doc, "requires"); req != nil && req.Tag != "!!null" {
		if req.Kind != yaml.MappingNode {
			return []integrity.Finding{integrity.RequiresUnreadable(configPath, "requires must be a mapping that holds proctor")}
		}
		for i := 0; i+1 < len(req.Content); i += 2 {
			if req.Content[i].Value == "proctor" && req.Content[i+1].Kind != yaml.ScalarNode {
				return []integrity.Finding{integrity.RequiresUnreadable(configPath, "requires.proctor must be text, a release series or version in quotes")}
			}
		}
	}
	return integrity.RequiresFindings(configPath, data)
}

func mappingValue(doc *yaml.Node, key string) *yaml.Node {
	if doc == nil || len(doc.Content) == 0 {
		return nil
	}
	m := doc.Content[0]
	if m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func stripPositions(n *yaml.Node) *yaml.Node {
	c := &yaml.Node{Kind: n.Kind, Tag: n.Tag, Value: n.Value}
	for _, child := range n.Content {
		c.Content = append(c.Content, stripPositions(child))
	}
	return c
}

func keysOf(a, b map[string]string) []string {
	seen := map[string]bool{}
	for k := range a {
		seen[k] = true
	}
	for k := range b {
		seen[k] = true
	}
	return slices.Sorted(maps.Keys(seen))
}

func union(a, b map[string]gitrepo.Entry) []string {
	seen := map[string]bool{}
	for k := range a {
		seen[k] = true
	}
	for k := range b {
		seen[k] = true
	}
	return slices.Sorted(maps.Keys(seen))
}

func dedupe(s []string) []string {
	sort.Strings(s)
	var out []string
	for i, v := range s {
		if i == 0 || v != s[i-1] {
			out = append(out, v)
		}
	}
	return out
}

type assertion struct {
	matcher string
	path    string
	value   any
	valued  bool
	claim   int
	multi   bool
}

func (a assertion) label() string { return a.matcher + " " + a.path }

func (a assertion) name(multi bool) string {
	if !multi {
		return a.label()
	}
	return fmt.Sprintf("%s claim[%d]", a.label(), a.claim)
}

func (a assertion) shown() string {
	if !a.valued {
		return "(asserted)"
	}
	return canonical(a.value)
}

func assertionsOf(ex *model.Expect) []assertion {
	if ex == nil {
		return nil
	}
	var out []assertion
	for p, v := range ex.Equal {
		out = append(out, assertion{matcher: "equal", path: p, value: v, valued: true})
	}
	for _, p := range ex.Present {
		out = append(out, assertion{matcher: "present", path: p})
	}
	for _, p := range ex.Absent {
		out = append(out, assertion{matcher: "absent", path: p})
	}
	for p, v := range ex.Keys {
		out = append(out, assertion{matcher: "keys", path: p, value: v, valued: true})
	}
	for p, v := range ex.Length {
		out = append(out, assertion{matcher: "length", path: p, value: v, valued: true})
	}
	for p, v := range ex.Unordered {
		out = append(out, assertion{matcher: "unordered", path: p, value: v, valued: true})
	}
	for _, m := range []struct {
		name   string
		claims map[string]model.Claims[map[string]any]
	}{{"any", ex.Any}, {"none", ex.None}} {
		for p, c := range m.claims {
			for i, v := range c.All() {
				out = append(out, assertion{matcher: m.name, path: p, value: v, valued: true, claim: i, multi: c.Multi})
			}
		}
	}
	for p, v := range ex.Contains {
		out = append(out, assertion{matcher: "contains", path: p, value: v, valued: true})
	}
	for p, v := range ex.Matches {
		out = append(out, assertion{matcher: "matches", path: p, value: v, valued: true})
	}
	for p, v := range ex.Excludes {
		out = append(out, assertion{matcher: "excludes", path: p, value: v, valued: true})
	}
	for p, v := range ex.Differs {
		out = append(out, assertion{matcher: "differs", path: p, value: v, valued: true})
	}
	for p, v := range ex.AtLeast {
		out = append(out, assertion{matcher: "at_least", path: p, value: v, valued: true})
	}
	for p, v := range ex.AtMost {
		out = append(out, assertion{matcher: "at_most", path: p, value: v, valued: true})
	}
	for p, c := range ex.Counts {
		for i, v := range c.All() {
			out = append(out, assertion{matcher: "count", path: p, value: v, valued: true, claim: i, multi: c.Multi})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].label() != out[j].label() {
			return out[i].label() < out[j].label()
		}
		return out[i].claim < out[j].claim
	})
	return out
}

type claimPair struct {
	base, head assertion
	matched    bool
}

var listIndex = regexp.MustCompile(`\[-?[0-9]+\]`)

func oneIndexApart(a, b string) bool {
	ai, bi := listIndex.FindAllStringIndex(a, -1), listIndex.FindAllStringIndex(b, -1)
	if len(ai) != len(bi) || len(ai) == 0 {
		return false
	}
	differ := 0
	pa, pb := 0, 0
	for k := range ai {
		if a[pa:ai[k][0]] != b[pb:bi[k][0]] {
			return false
		}
		if a[ai[k][0]:ai[k][1]] != b[bi[k][0]:bi[k][1]] {
			differ++
		}
		pa, pb = ai[k][1], bi[k][1]
	}
	return differ == 1 && a[pa:] == b[pb:]
}

func indexMoves(base, head []assertion, taken []bool) map[int]int {
	exactB, exactH := make([]bool, len(base)), make([]bool, len(head))
	for i, a := range base {
		for j, h := range head {
			if !exactH[j] && a.label() == h.label() && canonical(a.value) == canonical(h.value) {
				exactB[i], exactH[j] = true, true
				break
			}
		}
	}
	byBase, byHead := map[int][]int{}, map[int][]int{}
	for i, a := range base {
		if exactB[i] || !a.valued || loosenedInPlace(a, head, exactH, taken) {
			continue
		}
		for j, h := range head {
			if exactH[j] || taken[j] || !h.valued || a.matcher != h.matcher || canonical(a.value) != canonical(h.value) || !oneIndexApart(a.path, h.path) {
				continue
			}
			byBase[i] = append(byBase[i], j)
			byHead[j] = append(byHead[j], i)
		}
	}
	out := map[int]int{}
	for i, js := range byBase {
		if len(js) == 1 && len(byHead[js[0]]) == 1 {
			out[i] = js[0]
		}
	}
	return out
}

func loosenedInPlace(a assertion, head []assertion, exact, taken []bool) bool {
	for j, h := range head {
		if exact[j] || taken[j] || h.label() != a.label() {
			continue
		}
		weaker := false
		(&stepDiff{}).compareValues(a, h, "", func(string, ...any) { weaker = true })
		if weaker {
			return true
		}
	}
	return false
}

func pairClaims(base, head []assertion) []claimPair {
	pairs := make([]claimPair, len(base))
	used := make([]bool, len(head))
	for i, b := range base {
		pairs[i].base = b
		for j, h := range head {
			if !used[j] && canonical(b.value) == canonical(h.value) {
				pairs[i].head, pairs[i].matched, used[j] = h, true, true
				break
			}
		}
	}
	j := 0
	for i := range pairs {
		if pairs[i].matched {
			continue
		}
		for j < len(head) && used[j] {
			j++
		}
		if j == len(head) {
			break
		}
		pairs[i].head, pairs[i].matched, used[j] = head[j], true, true
	}
	return pairs
}

func stepAssertions(st model.Step) []string {
	var out []string
	for _, a := range assertionsOf(st.Expect) {
		out = append(out, a.label())
	}
	return out
}

func scenarioAssertions(sc *model.Scenario) int {
	n := 0
	for _, st := range sc.Steps {
		n += len(stepAssertions(st))
	}
	return n
}

type located struct {
	step     model.Step
	setup    bool
	cleanup  bool
	teardown bool
}

func indexSteps(sc *model.Scenario) (map[string]located, []string) {
	m := map[string]located{}
	var order []string
	for _, st := range sc.Setup {
		m[st.ID] = located{step: st, setup: true}
		order = append(order, st.ID)
	}
	for _, st := range sc.Steps {
		m[st.ID] = located{step: st}
		order = append(order, st.ID)
	}
	for _, st := range sc.Cleanup {
		m[st.ID] = located{step: st, cleanup: true}
		order = append(order, st.ID)
	}
	for _, st := range sc.Teardown {
		m[st.ID] = located{step: st, cleanup: true, teardown: true}
		order = append(order, st.ID)
	}
	return m, order
}

type stepDiff struct {
	scenario, step string
	bc, hc         *model.Config
	ws             []Weakening
	es             []ExpectationChange
	movedIn        []bool
}

func (d *stepDiff) weaken(kind string, lost int, format string, args ...any) {
	d.ws = append(d.ws, Weakening{Scenario: d.scenario, Step: d.step, Kind: kind, Detail: fmt.Sprintf(format, args...), AssertionsLost: lost})
}

func (d *stepDiff) change(what, from, to string) {
	if from != to {
		d.es = append(d.es, ExpectationChange{Scenario: d.scenario, Step: d.step, What: what, From: from, To: to})
	}
}

func compareSteps(id string, b, h *model.Scenario, bc, hc *model.Config) ([]Weakening, []ExpectationChange, []AssertionMove) {
	var ws []Weakening
	var es []ExpectationChange
	var ms []AssertionMove
	bm, border := indexSteps(b)
	hm, horder := indexSteps(h)
	used := consumed(bm, hm)
	paired := map[string][]bool{}
	for sid, u := range used {
		paired[sid] = slices.Clone(u)
	}
	type removal struct {
		moves []AssertionMove
		left  []string
	}
	removals := map[string]removal{}
	for _, sid := range border {
		if _, kept := hm[sid]; !kept && !bm[sid].setup && !bm[sid].cleanup {
			moves, left := findMoved(id, sid, bm, border, hm, horder, used)
			removals[sid] = removal{moves, left}
		}
	}
	for _, sid := range border {
		bs := bm[sid]
		hs, ok := hm[sid]
		d := &stepDiff{scenario: id, step: sid, bc: bc, hc: hc}
		if ok {
			d.movedIn = make([]bool, len(used[sid]))
			for i := range used[sid] {
				d.movedIn[i] = used[sid][i] && !paired[sid][i]
			}
		}
		if (bs.teardown || ok && hs.teardown) && h.Case != nil {
			d.scenario = "table " + h.Case.Label()
		}
		lost := 0
		if !bs.setup {
			lost = len(stepAssertions(bs.step))
		}
		switch {
		case !ok && bs.setup:
			d.weaken("setup_step_removed", 0, "a setup step was removed; the scenario's starting state changed")
		case !ok && bs.teardown:
			d.weaken("cleanup_step_removed", lost, "a teardown step was removed; what it undid now stays after the table's last row, where later scenarios may meet it, and its expectations no longer turn a pass into ERROR")
		case !ok && bs.cleanup:
			d.weaken("cleanup_step_removed", lost, "a cleanup step was removed; what it undid now stays after the scenario, where later scenarios may meet it, and its expectations no longer turn a pass into ERROR")
		case !ok:
			moves, left := removals[sid].moves, removals[sid].left
			if len(moves) == 0 {
				d.weaken("step_removed", lost, "a verification step was removed")
				break
			}
			ms = append(ms, moves...)
			d.change("step", "verification step", fmt.Sprintf("removed; %d of %s moved to %s", len(moves), plural.Count(lost, "assertion"), movedTo(moves)))
			for _, hid := range movedTargets(moves) {
				t := &stepDiff{scenario: d.scenario, step: sid + " -> " + hid, bc: bc, hc: hc}
				t.compareTimeout(bs.step.Timeout, hm[hid].step.Timeout)
				t.compareWait(bs.step.Wait, hm[hid].step.Wait)
				t.compareRepeat(bs.step.Repeat, hm[hid].step.Repeat)
				d.ws, d.es = append(d.ws, t.ws...), append(d.es, t.es...)
			}
			if len(left) > 0 {
				d.weaken("assertion_removed", len(left), "the step was removed and no step that makes the same request asserts %s", strings.Join(left, " or "))
			}
		case !bs.setup && !bs.cleanup && hs.setup:
			d.weaken("step_moved_to_setup", lost,
				"a verification step became setup; its expectations no longer count as evidence and a mismatch is ERROR, not FAIL")
		case !bs.setup && !bs.cleanup && hs.cleanup:
			d.weaken("step_moved_to_cleanup", lost,
				"a verification step became cleanup; its expectations no longer count as evidence, a mismatch only turns a pass into ERROR (cleanup_failed) and never fails the scenario, and it now runs after every other step whatever they did")
		case bs.setup && hs.cleanup:
			d.weaken("setup_step_removed", 0, "a setup step became cleanup; the scenario's starting state changed, and the step now runs after the scenario's steps")
		case bs.cleanup && !hs.cleanup:
			d.change("phase", "cleanup", phaseName(hs))
			d.compare(bs.step, hs.step, true)
		default:
			if bs.setup != hs.setup || bs.teardown != hs.teardown {
				d.change("phase", phaseName(bs), phaseName(hs))
			}
			d.compare(bs.step, hs.step, !bs.setup)
			if bs.cleanup {
				d.compareUnlessPassed(bs.step.UnlessPassedName(), hs.step.UnlessPassedName())
				d.compareCleanupOutcomes(bs.step, hs.step)
			}
		}
		sort.SliceStable(d.es, func(i, j int) bool { return d.es[i].What < d.es[j].What })
		ws = append(ws, d.ws...)
		es = append(es, d.es...)
	}
	for _, sid := range horder {
		if _, had := bm[sid]; !had {
			ws = append(ws, addedStepWaivers(id, hm[sid].step, "the step is added")...)
		}
	}
	ws = append(ws, stepsReordered(id, h, bm, border, hm, horder)...)
	for _, side := range []struct {
		name string
		sc   *model.Scenario
	}{{"base", b}, {"head", h}} {
		for _, sid := range duplicateSteps(side.sc) {
			ws = append(ws, Weakening{Scenario: id, Step: sid, Kind: "not_analysed",
				Detail: fmt.Sprintf("the %s holds step id %s more than once in this scenario, so only one of them was compared and a weakening in another may not be listed; validation refuses it (INT-02); read the file diff", side.name, sid)})
		}
	}
	return ws, es, ms
}

func duplicateSteps(sc *model.Scenario) []string {
	seen := map[string]bool{}
	var out []string
	for _, list := range [][]model.Step{sc.Setup, sc.Steps, sc.Cleanup, sc.Teardown} {
		for _, st := range list {
			if seen[st.ID] && !slices.Contains(out, st.ID) {
				out = append(out, st.ID)
			}
			seen[st.ID] = true
		}
	}
	return out
}

func stepsReordered(id string, h *model.Scenario, bm map[string]located, border []string, hm map[string]located, horder []string) []Weakening {
	var out []Weakening
	for _, phase := range []string{"setup", "verification", "cleanup", "teardown"} {
		inPhase := func(order []string, m, other map[string]located) []string {
			var ids []string
			for _, sid := range order {
				o, ok := other[sid]
				if ok && phaseName(m[sid]) == phase && phaseName(o) == phase {
					ids = append(ids, sid)
				}
			}
			return ids
		}
		b, hh := inPhase(border, bm, hm), inPhase(horder, hm, bm)
		bPos, hPos := map[string]int{}, map[string]int{}
		for i, sid := range b {
			bPos[sid] = i
		}
		for i, sid := range hh {
			hPos[sid] = i
		}
		kept := map[string]bool{}
		for _, sid := range longestCommon(b, hh) {
			kept[sid] = true
		}
		for _, sid := range hh {
			if kept[sid] {
				continue
			}
			var before, after []string
			for _, o := range hh {
				if o == sid || bPos[sid] < bPos[o] == (hPos[sid] < hPos[o]) {
					continue
				}
				if hPos[sid] < hPos[o] {
					before = append(before, o)
				} else {
					after = append(after, o)
				}
			}
			var moved []string
			if len(before) > 0 {
				moved = append(moved, "before "+strings.Join(before, ", "))
			}
			if len(after) > 0 {
				moved = append(moved, "after "+strings.Join(after, ", "))
			}
			scenario := id
			if phase == "teardown" && h.Case != nil {
				scenario = "table " + h.Case.Label()
			}
			out = append(out, Weakening{Scenario: scenario, Step: sid, Kind: "step_reordered",
				Detail: fmt.Sprintf("the step now runs %s, where it ran the other way round; what it checks or changes may now meet another state, such as a never check whose window closes before the act it watches", strings.Join(moved, " and "))})
		}
	}
	return out
}

func longestCommon(a, b []string) []string {
	same := 0
	for same < len(a) && same < len(b) && a[same] == b[same] {
		same++
	}
	out := slices.Clone(a[:same])
	a, b = a[same:], b[same:]
	const wordBits = 64
	width := (len(b) + wordBits - 1) / wordBits
	dropFromA := make([]uint64, len(a)*width)
	below, row := make([]int, len(b)+1), make([]int, len(b)+1)
	for i, id := range slices.Backward(a) {
		for j := len(b) - 1; j >= 0; j-- {
			if below[j] >= row[j+1] {
				dropFromA[i*width+j/wordBits] |= 1 << (j % wordBits)
			}
			row[j] = max(below[j], row[j+1])
			if id == b[j] {
				row[j] = below[j+1] + 1
			}
		}
		below, row = row, below
	}
	for i, j := 0, 0; i < len(a) && j < len(b); {
		switch {
		case a[i] == b[j]:
			out = append(out, a[i])
			i, j = i+1, j+1
		case dropFromA[i*width+j/wordBits]>>(j%wordBits)&1 == 1:
			i++
		default:
			j++
		}
	}
	return out
}

func (d *stepDiff) compareUnlessPassed(b, h string) {
	switch {
	case b == h:
	case b == "":
		d.weaken("cleanup_made_conditional", 0, "unless_passed %s added; the cleanup step is no longer sent when that step passes", h)
	case h != "":
		d.weaken("cleanup_condition_changed", 0, "unless_passed changed from %s to %s; the cleanup step is now skipped whenever %s passes", b, h, h)
	default:
		d.change("unless_passed", b, "none")
	}
}

func phaseName(l located) string {
	switch {
	case l.setup:
		return "setup"
	case l.teardown:
		return "teardown"
	case l.cleanup:
		return "cleanup"
	}
	return "verification"
}

func addedStepWaivers(id string, st model.Step, added string) []Weakening {
	var out []Weakening
	for _, rule := range slices.Sorted(maps.Keys(st.Waive)) {
		if w := st.Waive[rule]; w.Covers(id) {
			out = append(out, Weakening{Scenario: id, Step: st.ID, Kind: "rule_waived",
				Detail: fmt.Sprintf("%s with %s waived%s: %s", added, rule, rowNote(w, id), w.Reason)})
		}
	}
	return out
}

func consumed(bm, hm map[string]located) map[string][]bool {
	used := map[string][]bool{}
	for sid, hs := range hm {
		hl := assertionsOf(hs.step.Expect)
		used[sid] = make([]bool, len(hl))
		bs, ok := bm[sid]
		if !ok {
			continue
		}
		groups := map[string][]int{}
		for i, a := range hl {
			groups[a.label()] = append(groups[a.label()], i)
		}
		base := map[string][]assertion{}
		for _, a := range assertionsOf(bs.step.Expect) {
			base[a.label()] = append(base[a.label()], a)
		}
		for label, bl := range base {
			idx := groups[label]
			group := make([]assertion, len(idx))
			for k, i := range idx {
				group[k] = hl[i]
			}
			for _, pr := range pairClaims(bl, group) {
				if !pr.matched {
					continue
				}
				for _, i := range idx {
					if !used[sid][i] && sameAssertion(hl[i], pr.head) && hl[i].claim == pr.head.claim {
						used[sid][i] = true
						break
					}
				}
			}
		}
	}
	return used
}

func findMoved(scenario, sid string, bm map[string]located, border []string, hm map[string]located, horder []string, used map[string][]bool) ([]AssertionMove, []string) {
	r := bm[sid].step
	at := precedingOthers(r, sid, bm, border)
	var candidates []string
	for _, hid := range horder {
		hs := hm[hid]
		if hs.setup || hs.cleanup || !sameRequest(r, hs.step) || !equalStrings(at, precedingOthers(r, hid, hm, horder)) {
			continue
		}
		if r.Never != nil && !sameAssertionSet(assertionsOf(r.Expect), assertionsOf(hs.step.Expect)) {
			continue
		}
		candidates = append(candidates, hid)
	}
	var moves []AssertionMove
	var left []string
	list := assertionsOf(r.Expect)
	for _, a := range list {
		found := false
		for _, hid := range candidates {
			for i, c := range assertionsOf(hm[hid].step.Expect) {
				if used[hid][i] || !sameAssertion(a, c) {
					continue
				}
				used[hid][i] = true
				found = true
				mv := AssertionMove{Scenario: scenario, FromStep: sid, ToStep: hid, Assertion: a.label()}
				if a.multi || c.multi {
					mv.Assertion += " claim"
				}
				if a.valued {
					mv.Value = canonical(a.value)
				}
				moves = append(moves, mv)
				break
			}
			if found {
				break
			}
		}
		if !found {
			left = append(left, a.name(a.multi))
		}
	}
	return moves, left
}

func precedingOthers(r model.Step, sid string, m map[string]located, order []string) []string {
	var out []string
	for _, id := range order {
		if id == sid {
			return out
		}
		if !sameRequest(r, m[id].step) {
			out = append(out, id)
		}
	}
	return out
}

func sameRequest(a, b model.Step) bool {
	return a.Do == b.Do && a.On == b.On && a.As == b.As && a.Identity == b.Identity && a.Variant == b.Variant &&
		canonical(a.With) == canonical(b.With) && timingOf(a).String() == timingOf(b).String()
}

func sameAssertion(a, b assertion) bool {
	return a.matcher == b.matcher && a.path == b.path && a.valued == b.valued && canonical(a.value) == canonical(b.value)
}

func assertionKey(a assertion) string {
	return strings.Join([]string{a.matcher, strconv.FormatBool(a.valued), strconv.Quote(a.path), canonical(a.value)}, " ")
}

func sameAssertionSet(a, b []assertion) bool {
	if len(a) != len(b) {
		return false
	}
	used := make([]bool, len(b))
	for _, x := range a {
		found := false
		for j, y := range b {
			if !used[j] && sameAssertion(x, y) {
				used[j], found = true, true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func movedTargets(moves []AssertionMove) []string {
	var out []string
	for _, m := range moves {
		if !slices.Contains(out, m.ToStep) {
			out = append(out, m.ToStep)
		}
	}
	return out
}

func movedTo(moves []AssertionMove) string {
	return strings.Join(movedTargets(moves), " and ")
}

func (d *stepDiff) compare(b, h model.Step, verify bool) {
	bDriver, _, _ := model.SplitDo(b.Do)
	hDriver, _, _ := model.SplitDo(h.Do)
	switch {
	case b.Do == h.Do:
	case bDriver != hDriver:
		d.weaken("driver_changed", 0, "do %s became %s; another driver now performs the step and reports its facts", orNone(b.Do), orNone(h.Do))
	default:
		d.change("do", b.Do, h.Do)
	}
	copies := compareCopies(b, h, d.bc, d.hc)
	withChanged := !copies.onlyPeople && canonical(b.With) != canonical(h.With)
	withFlagged, onFlagged, saveFlagged := d.compareObservation(b, h, verify, withChanged)
	if !withFlagged && withChanged {
		d.change("changed action", shownWith(b.With), shownWith(h.With))
	}
	d.change("changed action", "as "+orNone(b.As), "as "+orNone(h.As))
	if !onFlagged {
		d.change("changed action", "on "+orNone(b.On), "on "+orNone(h.On))
	}
	d.change(whatIdentity, orNone(b.Identity), orNone(h.Identity))
	for _, s := range copies.senders {
		d.change(whatCopyIdentity+s.whose, orNone(s.was), orNone(s.now))
	}
	for _, gone := range copies.removed {
		d.weaken(stepIdentityChanged, 0, "%s, which acted as %s, was removed, and no other copy acts as %s: the burst no longer shows what happens when that user races; judge whether its expectations still prove what they did", gone.Copy, gone.Name, gone.Name)
	}
	switch {
	case b.Variant != "" && h.Variant == "":
		d.weaken("variant_removed", 0, "credential variant %s is no longer used; the step now acts with the identity's own credential", b.Variant)
	default:
		d.change("variant", orNone(b.Variant), orNone(h.Variant))
	}
	if !saveFlagged {
		d.change("save", canonical(b.Save), canonical(h.Save))
	}
	d.compareTime(b, h)
	d.compareTimeout(b.Timeout, h.Timeout)
	d.compareWait(b.Wait, h.Wait)
	d.compareRepeat(b.Repeat, h.Repeat)
	d.compareAssertions(b.Expect, h.Expect, verify, b.Never != nil && h.Never != nil)
	for _, rule := range slices.Sorted(maps.Keys(h.Waive)) {
		now := h.Waive[rule]
		if !now.Covers(d.scenario) {
			continue
		}
		was, had := b.Waive[rule]
		switch {
		case !had || !was.Covers(d.scenario):
			d.weaken("rule_waived", 0, "%s waived%s: %s", rule, rowNote(now, d.scenario), now.Reason)
		case was.Reason != now.Reason:
			d.weaken("rule_waiver_changed", 0, "the %s waiver's reason changed from %q to %q", rule, was.Reason, now.Reason)
		default:
			d.change("waive "+rule, waiverText(was), waiverText(now))
		}
	}
}

func addedRowWaivers(id string, h *model.Scenario) []Weakening {
	var out []Weakening
	for _, st := range h.Setup {
		out = append(out, addedStepWaivers(id, st, fmt.Sprintf("row %s of table %s is added, and its setup step runs", id, h.Case.Label()))...)
	}
	for _, st := range h.Cleanup {
		out = append(out, addedStepWaivers(id, st, fmt.Sprintf("row %s of table %s is added, and its cleanup step runs", id, h.Case.Label()))...)
	}
	under := "the table's"
	if h.Case.Multi {
		under = "its step's"
	}
	for _, st := range h.Steps {
		for _, rule := range slices.Sorted(maps.Keys(st.Waive)) {
			if w := st.Waive[rule]; w.Covers(id) {
				out = append(out, Weakening{Scenario: id, Step: st.ID, Kind: "rule_waived",
					Detail: fmt.Sprintf("row %s of table %s is added under %s %s waiver: %s", id, h.Case.Label(), under, rule, w.Reason)})
			}
		}
	}
	return out
}

func rowNote(w model.Waiver, row string) string {
	if !w.Listed {
		return ""
	}
	return " in row " + row
}

func waiverText(w model.Waiver) string {
	if !w.Listed {
		return w.Reason
	}
	return fmt.Sprintf("rows %s: %s", strings.Join(w.Rows, ", "), w.Reason)
}

type timing struct {
	construct, field, window, every string
}

func timingOf(st model.Step) *timing {
	switch {
	case st.Eventually != nil:
		return &timing{"eventually", "within", st.Eventually.Within, st.Eventually.Every}
	case st.Consistently != nil:
		return &timing{"consistently", "for", st.Consistently.For, st.Consistently.Every}
	case st.Never != nil:
		return &timing{"never", "for", st.Never.For, st.Never.Every}
	}
	return nil
}

func (t *timing) String() string {
	if t == nil {
		return "(none)"
	}
	every := t.every
	if every == "" {
		every = "500ms (default)"
	}
	return fmt.Sprintf("%s %s %s every %s", t.construct, t.field, t.window, every)
}

func (d *stepDiff) compareTime(b, h model.Step) {
	bt, ht := timingOf(b), timingOf(h)
	switch {
	case bt == nil && ht == nil:
		return
	case bt == nil || ht == nil || bt.construct != ht.construct:
		d.change("time", bt.String(), ht.String())
		if (bt != nil && bt.construct != "eventually") || (bt == nil && ht.construct == "eventually") || (ht != nil && ht.construct == "never") {
			d.weaken("time_check_changed", 0, "%s became %s", bt.String(), ht.String())
		}
		return
	}
	what := bt.construct + "." + bt.field
	bw, berr := duration.Parse(bt.window)
	hw, herr := duration.Parse(ht.window)
	switch {
	case berr != nil || herr != nil:
		d.change(what, bt.window, ht.window)
	case bt.construct == "eventually" && hw > bw:
		d.weaken("wait_longer", 0, "%s %s became %s; the step may now pass later", what, bt.window, ht.window)
	case bt.construct != "eventually" && hw < bw:
		d.weaken("window_shorter", 0, "%s %s became %s; the step now watches for less time", what, bt.window, ht.window)
	case bw != hw:
		d.change(what, bt.window, ht.window)
	}
	be, hev := orDefault(bt.every), orDefault(ht.every)
	what = bt.construct + ".every"
	bd, berr := duration.Parse(be)
	hd, herr := duration.Parse(hev)
	switch {
	case berr != nil || herr != nil:
		d.change(what, be, hev)
	case hd > bd:
		d.weaken("sampling_sparser", 0, "%s %s became %s; the step samples less often", what, be, hev)
	case hd != bd:
		d.change(what, be, hev)
	}
}

func (d *stepDiff) compareTimeout(b, h string) {
	if b == h {
		return
	}
	bd, berr := duration.Parse(b)
	hd, herr := duration.Parse(h)
	switch {
	case b == "":
		d.weaken("step_timeout_longer", 0, "timeout %s added; the step may now wait up to %s for each call, where before it had its driver's timeout for the call, such as a cli command's timeout, or else the default call timeout", h, h)
	case h == "":
		d.weaken("step_timeout_longer", 0, "timeout %s removed; the step now has its driver's timeout for the call, such as a cli command's timeout, or else the default call timeout, either up to time_limits.max_call", b)
	case berr != nil || herr != nil:
		d.weaken("step_timeout_longer", 0, "timeout %s became %s, but one side doesn't parse; read the file diff", b, h)
	case hd > bd:
		d.weaken("step_timeout_longer", 0, "timeout %s became %s; a slower answer may now pass instead of timing out", b, h)
	default:
		d.change("timeout", b, h)
	}
}

func orDefault(every string) string {
	if every == "" {
		return "500ms"
	}
	return every
}

func (d *stepDiff) compareAssertions(b, h *model.Expect, verify, never bool) {
	forbids := verify && never
	head := map[string][]assertion{}
	onPath := map[string][]string{}
	headList := assertionsOf(h)
	taken := make([]bool, len(headList))
	copy(taken, d.movedIn)
	take := func(match func(assertion) bool) {
		for i, x := range headList {
			if !taken[i] && match(x) {
				taken[i] = true
				return
			}
		}
	}
	defer func() {
		for i, x := range headList {
			if taken[i] {
				continue
			}
			name := x.name(len(head[x.label()]) > 1 || x.multi)
			if forbids {
				d.weaken("assertion_weakened", 0, "%s %s was added; %s", name, x.shown(), neverForbidsLess)
				continue
			}
			d.change(name, "(not asserted)", x.shown())
		}
	}()
	for _, a := range headList {
		if _, seen := head[a.label()]; !seen {
			onPath[a.path] = append(onPath[a.path], a.label())
		}
		head[a.label()] = append(head[a.label()], a)
	}
	baseList := assertionsOf(b)
	moved := insertedMoves(baseList, headList, taken)
	still := slices.Clone(taken)
	for _, j := range moved {
		still[j] = true
	}
	for i, j := range indexMoves(baseList, headList, still) {
		if _, already := moved[i]; !already {
			moved[i] = j
		}
	}
	movedHead := map[int]bool{}
	for _, j := range moved {
		movedHead[j] = true
	}
	base := map[string][]assertion{}
	rest := map[string][]assertion{}
	var order []string
	for i, a := range baseList {
		if _, seen := base[a.label()]; !seen {
			order = append(order, a.label())
		}
		base[a.label()] = append(base[a.label()], a)
		if j, ok := moved[i]; ok {
			taken[j] = true
			h := headList[j]
			d.change(a.name(a.multi), a.shown(), h.shown()+" at "+h.path)
			continue
		}
		rest[a.label()] = append(rest[a.label()], a)
	}
	for _, label := range order {
		if len(rest[label]) == 0 {
			continue
		}
		var hs []assertion
		for j, x := range headList {
			if x.label() == label && !movedHead[j] {
				hs = append(hs, x)
			}
		}
		multi := len(base[label]) > 1 || len(head[label]) > 1 || base[label][0].multi || (len(hs) > 0 && hs[0].multi)
		for _, pr := range pairClaims(rest[label], hs) {
			a := pr.base
			name := a.name(multi)
			if pr.matched {
				c := pr.head
				take(func(x assertion) bool { return sameAssertion(x, c) && x.claim == c.claim })
				if forbids {
					d.compareForbidden(a, c, name)
					continue
				}
				d.compareValues(a, c, name, func(format string, args ...any) {
					if verify {
						d.weaken("assertion_weakened", 0, format, args...)
						return
					}
					d.change(name, a.shown(), c.shown())
				})
				continue
			}
			if alt := sameOutputEqual(a, h); alt != "" && verify && !forbids {
				take(func(x assertion) bool { return x.matcher == "equal" && x.path == alt })
				d.change(name, a.shown(), "(replaced by equal "+alt+" "+canonical(h.Equal[alt])+", which fixes the same output)")
				continue
			}
			if cover := coveringEqual(a, h); cover != "" {
				take(func(x assertion) bool { return x.matcher == "equal" && x.path == cover })
				if forbids {
					d.weaken("assertion_weakened", 0, "%s %s became equal %s, which holds in fewer states; %s", name, a.shown(), cover, neverForbidsLess)
					continue
				}
				d.change(name, a.shown(), "(covered by equal "+cover+")")
				continue
			}
			var others []string
			for _, l := range onPath[a.path] {
				if _, already := base[l]; l != label && !already {
					others = append(others, l)
				}
			}
			switch {
			case !verify:
				d.change(name, a.shown(), "(not asserted)")
			case forbids && (len(others) == 0 || len(hs) > 0):
				d.change(name, a.shown(), "(not asserted)")
			case len(others) > 0 && len(hs) == 0:
				for _, l := range others {
					for range head[l] {
						take(func(x assertion) bool { return x.label() == l })
					}
				}
				d.weaken("assertion_weakened", 0, "%s became %s", name, strings.Join(others, " and "))
			default:
				d.weaken("assertion_removed", 1, "%s is no longer asserted%s%s", name, unfixedBy(a, h), gainedOnSameOutput(a, headList))
			}
		}
	}
}

const neverForbidsLess = "a never step fails only when all its expectations hold at once, so it now forbids less"

func (d *stepDiff) compareForbidden(b, h assertion, name string) {
	if canonical(b.value) == canonical(h.value) {
		return
	}
	narrowed := false
	(&stepDiff{}).compareValues(h, b, name, func(string, ...any) { narrowed = true })
	if narrowed {
		d.weaken("assertion_weakened", 0, "%s %s became %s, which holds in fewer states; %s", name, b.shown(), h.shown(), neverForbidsLess)
		return
	}
	d.compareValues(b, h, name, func(string, ...any) { d.change(name, b.shown(), h.shown()) })
}

func httpStatusClass(v any) int64 {
	n, ok := expr.Number(v)
	if !ok || !n.IsInt() || n.Num().Cmp(big.NewInt(100)) < 0 || n.Num().Cmp(big.NewInt(599)) > 0 {
		return 0
	}
	return n.Num().Int64() / 100
}

func (d *stepDiff) compareValues(b, h assertion, name string, weaker func(string, ...any)) {
	if saved := appAnswerRefs(h.value); len(saved) > 0 && len(appAnswerRefs(b.value)) == 0 {
		weaker("%s %s became %s, which takes its value from %s, saved from an earlier answer; the step now checks the application against what it answered before, not against a value the specification fixes", name, b.shown(), h.shown(), savedRefText(saved))
		return
	}
	switch b.matcher {
	case "unordered":
		bv, hv := sortedCanon(b.value.([]any)), sortedCanon(h.value.([]any))
		if strings.Join(bv, "\x00") == strings.Join(hv, "\x00") {
			return
		}
		if lost := missing(bv, hv); len(hv) < len(bv) && len(lost) == len(bv)-len(hv) {
			weaker("%s no longer lists %s", name, strings.Join(lost, ", "))
			return
		}
		d.change(name, "["+strings.Join(bv, ",")+"]", "["+strings.Join(hv, ",")+"]")
	case "keys":
		bk, hk := append([]string(nil), b.value.([]string)...), append([]string(nil), h.value.([]string)...)
		sort.Strings(bk)
		sort.Strings(hk)
		d.change(name, canonical(bk), canonical(hk))
	case "any", "none":
		bm, hm := b.value.(map[string]any), h.value.(map[string]any)
		if canonical(bm) == canonical(hm) {
			return
		}
		small, large := hm, bm
		if b.matcher == "none" {
			small, large = bm, hm
		}
		if subMap(small, large) {
			if b.matcher == "any" {
				weaker("%s now matches an element on fewer fields: %s became %s", name, canonical(bm), canonical(hm))
			} else {
				weaker("%s now forbids only elements that also match more fields: %s became %s", name, canonical(bm), canonical(hm))
			}
			return
		}
		d.change(name, canonical(bm), canonical(hm))
	case "contains":
		bt, _, bq, bok := model.ContainsTexts(b.value)
		ht, _, hq, hok := model.ContainsTexts(h.value)
		if bok && hok && containsQuantRank(hq) > containsQuantRank(bq) {
			weaker("%s now passes when %s: %s became %s", name, containsQuantText(hq), b.shown(), h.shown())
			return
		}
		var lost []string
		for _, t := range bt {
			if !containedBy(t, ht) {
				lost = append(lost, canonical(t))
			}
		}
		switch {
		case !bok || !hok || len(lost) == 0:
			d.change(name, b.shown(), h.shown())
		case len(bt) == 1 && len(ht) == 1 && strings.Contains(bt[0], ht[0]):
			weaker("%s now looks for less of the text: %s became %s", name, b.shown(), h.shown())
		case newTexts(ht, bt) >= len(lost):
			what := "another text"
			if len(lost) > 1 {
				what = "other texts"
			}
			if len(bt) > 1 {
				what += " instead of " + strings.Join(lost, ", ")
			}
			weaker("%s now looks for %s, which counts as weaker since Proctor can't tell whether a new text matches more output: %s became %s", name, what, b.shown(), h.shown())
		default:
			weaker("%s no longer looks for %s: %s became %s", name, strings.Join(lost, ", "), b.shown(), h.shown())
		}
	case "at_least", "at_most":
		bn, bok := expr.Number(b.value)
		hn, hok := expr.Number(h.value)
		switch {
		case b.shown() == h.shown():
		case !bok || !hok:
			weaker("%s %s became %s; Proctor can't compare a bound that refers to a saved value, so any change counts as weaker", name, b.shown(), h.shown())
		case b.matcher == "at_least" && hn.Cmp(bn) < 0:
			weaker("%s %s became %s; a smaller value now passes", name, b.shown(), h.shown())
		case b.matcher == "at_most" && hn.Cmp(bn) > 0:
			weaker("%s %s became %s; a larger value now passes", name, b.shown(), h.shown())
		default:
			d.change(name, b.shown(), h.shown())
		}
	case "length":
		bl, bh, bok := lengthRange(b.value)
		hl, hh, hok := lengthRange(h.value)
		_, bBounds := b.value.(map[string]any)
		_, hBounds := h.value.(map[string]any)
		switch {
		case b.shown() == h.shown():
		case !bBounds && !hBounds:
			d.change(name, b.shown(), h.shown())
		case !bok || !hok:
			weaker("%s %s became %s; Proctor can't compare a length bound that refers to a saved value, so any change counts as weaker", name, b.shown(), h.shown())
		case hl < bl || bh >= 0 && (hh < 0 || hh > bh):
			weaker("%s %s became %s; a list of a length it refused now passes", name, b.shown(), h.shown())
		default:
			d.change(name, b.shown(), h.shown())
		}
	case "matches":
		if b.shown() != h.shown() {
			weaker("%s's pattern %s became %s; Proctor can't tell whether the new pattern accepts more, so any change counts as weaker", name, b.shown(), h.shown())
		}
	case "excludes":
		bt, _, bok := model.Exclusions(b.value)
		ht, _, hok := model.Exclusions(h.value)
		if !bok || !hok {
			if b.shown() != h.shown() {
				weaker("%s %s became %s", name, b.shown(), h.shown())
			}
			return
		}
		var lost []string
		for _, t := range bt {
			if !excludedBy(t, ht) {
				lost = append(lost, canonical(t.Value()))
			}
		}
		switch {
		case len(lost) > 0:
			weaker("%s no longer excludes %s: %s became %s", name, strings.Join(lost, ", "), b.shown(), h.shown())
		case b.shown() != h.shown():
			d.change(name, b.shown(), h.shown())
		}
	case "equal":
		if b.path == "$.status" && httpStatusClass(b.value) >= 4 && httpStatusClass(h.value) == 2 {
			weaker("%s %s became %s; the step expected an error status and now expects success, so an application that lets the request through passes", name, b.shown(), h.shown())
			return
		}
		d.change(name, b.shown(), h.shown())
	case "differs":
		if b.shown() != h.shown() {
			weaker("%s %s became %s; the value it had to differ from is now allowed", name, b.shown(), h.shown())
		}
	default:
		d.change(name, b.shown(), h.shown())
	}
}

func containedBy(text string, now []string) bool {
	for _, t := range now {
		if strings.Contains(t, text) {
			return true
		}
	}
	return false
}

func newTexts(now, before []string) int {
	n := 0
	for _, t := range now {
		if !slices.ContainsFunc(before, func(b string) bool { return b != "" && strings.Contains(t, b) }) {
			n++
		}
	}
	return n
}

func excludedBy(was model.Exclusion, now []model.Exclusion) bool {
	for _, t := range now {
		if t == was || !t.Pattern && !was.Pattern && t.Text != "" && strings.Contains(was.Text, t.Text) {
			return true
		}
	}
	return false
}

func coveringEqual(a assertion, h *model.Expect) string {
	if h == nil {
		return ""
	}
	for _, p := range slices.Sorted(maps.Keys(h.Equal)) {
		rel, ok := under(a.path, p)
		if !ok {
			continue
		}
		rp, err := expr.ParsePath("$" + rel)
		if err != nil {
			continue
		}
		if held, found := rp.Select(h.Equal[p]); impliedBy(a, rel, held, found, h.Equal[p]) {
			return p
		}
	}
	return ""
}

var outputViews = map[string][]string{
	"$.stdout_text": {"$.stdout_json", "$.stdout_jsonl"},
	"$.stderr_text": {"$.stderr_json", "$.stderr_jsonl"},
	"$.body_text":   {"$.body"},
}

func sameOutputEqual(a assertion, h *model.Expect) string {
	if a.matcher != "equal" || h == nil {
		return ""
	}
	for _, alt := range outputViews[a.path] {
		if v, ok := h.Equal[alt]; ok && len(appAnswerRefs(v)) == 0 {
			return alt
		}
	}
	return ""
}

func gainedOnSameOutput(a assertion, headList []assertion) string {
	var gained []string
	for _, alt := range outputViews[a.path] {
		for _, x := range headList {
			if _, ok := under(x.path, alt); ok && !slices.Contains(gained, x.label()) {
				gained = append(gained, x.label())
			}
		}
	}
	if len(gained) == 0 {
		return ""
	}
	return fmt.Sprintf("; the step now asserts %s, on the same output read as JSON, which doesn't fix the whole of it", someOf(gained, 3))
}

func unfixedBy(a assertion, h *model.Expect) string {
	if h == nil {
		return ""
	}
	for _, p := range slices.Sorted(maps.Keys(h.Equal)) {
		if _, ok := under(a.path, p); ok {
			return fmt.Sprintf("; equal %s %s, on a value holding it, doesn't fix it to what it asserted", p, canonical(h.Equal[p]))
		}
	}
	return ""
}

func impliedBy(a assertion, rel string, held any, found bool, whole any) bool {
	literal := func(v any) bool {
		if list, isList := v.([]string); isList {
			v = anyList(list)
		}
		return len(expr.NamesIn(v)) == 0
	}
	switch a.matcher {
	case "equal":
		return found && (canonical(held) == canonical(a.value) || literal(held) && literal(a.value) && expr.Equal(a.value, held))
	case "present":
		return found
	case "absent":
		return rel != "" && !found && literal(whole)
	case "differs":
		return found && literal(held) && literal(a.value) && !expr.Equal(a.value, held)
	case "matches":
		text, isText := held.(string)
		source, isSource := a.value.(string)
		if !found || !isText || !isSource || !literal(held) || !literal(a.value) {
			return false
		}
		re, err := pattern.Whole(source)
		return err == nil && re.MatchString(text)
	case "contains":
		text, isText := held.(string)
		texts, _, quant, ok := model.ContainsTexts(a.value)
		if !found || !isText || !ok || quant != "" {
			return false
		}
		for _, t := range texts {
			if !holdsWhole(text, t) {
				return false
			}
		}
		return true
	case "excludes":
		texts, _, ok := model.Exclusions(a.value)
		if !found || !ok || !literal(held) {
			return false
		}
		for _, t := range texts {
			var re *regexp.Regexp
			if t.Pattern {
				var err error
				if re, err = model.CompileExcluded(t.Text, t.Text); err != nil {
					return false
				}
			}
			if !literal(t.Text) || expr.Decide("excludes", t.Value(), held, re) != expr.Holds {
				return false
			}
		}
		return true
	case "keys":
		obj, isObj := held.(map[string]any)
		want, isKeys := a.value.([]string)
		return found && isObj && isKeys && expr.Decide("keys", want, obj, nil) == expr.Holds
	case "length":
		list, isList := held.([]any)
		lo, hi, ok := lengthRange(a.value)
		return found && isList && ok && int64(len(list)) >= lo && (hi < 0 || int64(len(list)) <= hi)
	case "unordered":
		list, isList := held.([]any)
		want, isWant := a.value.([]any)
		return found && isList && isWant && literal(held) && literal(want) && expr.SameMultiset(want, list)
	case "any":
		list, isList := held.([]any)
		claim, isClaim := a.value.(map[string]any)
		if !found || !isList || !isClaim || !literal(held) || !literal(claim) {
			return false
		}
		for _, e := range list {
			if matched, _ := claimOn(e, claim); matched {
				return true
			}
		}
		return false
	case "none":
		list, isList := held.([]any)
		claim, isClaim := a.value.(map[string]any)
		if !found || !isList || !isClaim || !literal(held) || !literal(claim) {
			return false
		}
		for _, e := range list {
			if matched, judged := claimOn(e, claim); !judged || matched {
				return false
			}
		}
		return true
	case "count":
		list, isList := held.([]any)
		cm, isCount := a.value.(model.CountMatch)
		want, isNumber := expr.Number(cm.Is)
		if !found || !isList || !isCount || !isNumber || !literal(held) || !literal(cm.Where) || !literal(cm.Is) {
			return false
		}
		n := int64(0)
		for _, e := range list {
			if matched, _ := claimOn(e, cm.Where); matched {
				n++
			}
		}
		return want.IsInt() && want.Num().IsInt64() && want.Num().Int64() == n
	case "at_least", "at_most":
		want, wantOK := expr.Number(a.value)
		got, gotOK := expr.Number(held)
		if !found || !wantOK || !gotOK || !literal(a.value) {
			return false
		}
		if a.matcher == "at_least" {
			return got.Cmp(want) >= 0
		}
		return got.Cmp(want) <= 0
	}
	return false
}

var heldRef = regexp.MustCompile(`\$\{[^}]*\}`)

func holdsWhole(text, part string) bool {
	if part == "" {
		return true
	}
	refs := heldRef.FindAllStringIndex(text, -1)
	for from := 0; from <= len(text)-len(part); {
		i := strings.Index(text[from:], part)
		if i < 0 {
			return false
		}
		start, end := from+i, from+i+len(part)
		split := false
		for _, r := range refs {
			if r[0] < end && start < r[1] && (r[0] < start || r[1] > end) {
				split = true
				break
			}
		}
		if !split {
			return true
		}
		from = start + 1
	}
	return false
}

func claimOn(e any, claim map[string]any) (matched, judged bool) {
	if len(claim) == 0 {
		return false, false
	}
	matched = true
	for k, v := range claim {
		got, found := e, true
		if k != model.ElementKey {
			p, err := expr.ParsePath("$." + k)
			if err != nil {
				return false, false
			}
			got, found = p.Select(e)
		}
		if !found {
			return false, false
		}
		if !expr.Equal(v, got) {
			matched = false
		}
	}
	return matched, true
}

func under(q, p string) (string, bool) {
	switch {
	case q == p:
		return "", true
	case strings.HasPrefix(q, p+".") || strings.HasPrefix(q, p+"["):
		return q[len(p):], true
	}
	return "", false
}

func sortedCanon(vs []any) []string {
	out := make([]string, len(vs))
	for i, v := range vs {
		out[i] = canonical(v)
	}
	sort.Strings(out)
	return out
}

func missing(base, head []string) []string {
	left := map[string]int{}
	for _, v := range head {
		left[v]++
	}
	var out []string
	for _, v := range base {
		if left[v] > 0 {
			left[v]--
			continue
		}
		out = append(out, v)
	}
	return out
}

func subMap(small, large map[string]any) bool {
	if len(small) >= len(large) {
		return false
	}
	for k, v := range small {
		w, ok := large[k]
		if !ok || canonical(v) != canonical(w) {
			return false
		}
	}
	return true
}

func canonical(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}

func orNone(s string) string {
	if s == "" {
		return "(none)"
	}
	return s
}

func addedSteps(id string, h, b *model.Scenario, seen map[string]bool) []AddedStep {
	had := map[string]bool{}
	if b != nil {
		bm, _ := indexSteps(b)
		for sid := range bm {
			had[sid] = true
		}
	}
	var out []AddedStep
	for _, part := range []struct {
		phase string
		steps []model.Step
	}{{"setup", h.Setup}, {"verification", h.Steps}, {"cleanup", h.Cleanup}, {"teardown", h.Teardown}} {
		for _, st := range part.steps {
			if had[st.ID] {
				continue
			}
			if h.Case != nil && (part.phase == "setup" || part.phase == "teardown" || part.phase == "cleanup" && !h.Case.RowCleanup) {
				k := h.Case.Key + "\x00" + part.phase + "\x00" + st.ID
				if seen[k] {
					continue
				}
				seen[k] = true
				out = append(out, describeAdded(h, "", part.phase, st))
				continue
			}
			out = append(out, describeAdded(h, id, part.phase, st))
		}
	}
	return out
}

func tablesOf(scenarios map[string]scenarioVersion) map[string]bool {
	tables := map[string]bool{}
	for _, v := range scenarios {
		if v.typed != nil && v.typed.Case != nil {
			tables[v.typed.Case.Key] = true
		}
	}
	return tables
}

func addedRowSteps(id string, h *model.Scenario, seen map[string]bool) []AddedStep {
	var out []AddedStep
	key := h.Case.Key
	tableIsNew := !seen[key]
	seen[key] = true
	if tableIsNew {
		for _, st := range h.Setup {
			out = append(out, describeAdded(h, "", "setup", st))
		}
	}
	for _, st := range h.Steps {
		out = append(out, describeAdded(h, id, "verification", st))
	}
	switch {
	case h.Case.RowCleanup:
		for _, st := range h.Cleanup {
			out = append(out, describeAdded(h, id, "cleanup", st))
		}
	case tableIsNew:
		for _, st := range h.Cleanup {
			out = append(out, describeAdded(h, "", "cleanup", st))
		}
	}
	if tableIsNew {
		for _, st := range h.Teardown {
			out = append(out, describeAdded(h, "", "teardown", st))
		}
	}
	return out
}

func describeAdded(sc *model.Scenario, id, phase string, st model.Step) AddedStep {
	a := AddedStep{Scenario: id, Step: st.ID, Phase: phase, Do: st.Do, Identity: st.Identity, Variant: st.Variant,
		UnlessPassed: st.UnlessPassedName(), Expect: []string{}}
	if sc.Case != nil {
		a.Table = sc.Case.Label()
	}
	if st.With != nil {
		a.With = shownWith(st.With)
	}
	if t := timingOf(st); t != nil {
		a.Timing = t.String()
	}
	if p := pacingText(st); p != "" {
		a.Timing = strings.TrimPrefix(a.Timing+", "+p, ", ")
	}
	for _, x := range assertionsOf(st.Expect) {
		a.Expect = append(a.Expect, x.label()+" "+x.shown())
	}
	sort.Strings(a.Expect)
	return a
}

func invariantText(st model.Step) string {
	var parts []string
	parts = append(parts, "do "+st.Do, "identity "+orNone(st.Identity))
	if st.With != nil {
		parts = append(parts, "with "+shownWith(st.With))
	}
	if t := timingOf(st); t != nil {
		parts = append(parts, t.String())
	}
	if st.Timeout != "" {
		parts = append(parts, "timeout "+st.Timeout)
	}
	var ex []string
	for _, a := range assertionsOf(st.Expect) {
		ex = append(ex, a.label()+" "+a.shown())
	}
	sort.Strings(ex)
	return strings.Join(parts, ", ") + " -> " + strings.Join(ex, "; ")
}

func compareInvariants(b, h *model.Config) ([]Weakening, []ExpectationChange) {
	var ws []Weakening
	var es []ExpectationChange
	head := map[string]model.Step{}
	for _, st := range h.Invariants {
		head[st.ID] = st
	}
	base := map[string]bool{}
	for _, st := range b.Invariants {
		base[st.ID] = true
		hs, ok := head[st.ID]
		switch {
		case !ok:
			ws = append(ws, Weakening{Scenario: "invariants", Step: st.ID, Kind: "invariant_removed",
				Detail: "an environment invariant was removed; state a scenario leaves behind is no longer caught after it, nor blamed on it"})
		case invariantText(st) != invariantText(hs):
			ws = append(ws, Weakening{Scenario: "invariants", Step: st.ID, Kind: "invariant_changed",
				Detail: fmt.Sprintf("an environment invariant changed from %s to %s; judge whether it still catches what it did", invariantText(st), invariantText(hs))})
		}
	}
	for _, st := range h.Invariants {
		if !base[st.ID] {
			es = append(es, ExpectationChange{Scenario: "invariants", Step: st.ID, What: "invariant", From: "(none)", To: invariantText(st)})
		}
	}
	return ws, es
}

func folderFiles(base, head map[string]gitrepo.Entry, prefix string) []string {
	seen := map[string]bool{}
	for p, e := range head {
		if was, ok := base[p]; strings.HasPrefix(p, prefix) && (!ok || was.OID != e.OID || was.Mode != e.Mode) {
			seen[p] = true
		}
	}
	for p := range base {
		if _, ok := head[p]; strings.HasPrefix(p, prefix) && !ok {
			seen[p] = true
		}
	}
	out := slices.Sorted(maps.Keys(seen))
	if len(out) > 10 {
		out = append(out[:10], fmt.Sprintf("and %d more", len(out)-10))
	}
	return out
}

func containsQuantRank(q string) int {
	switch q {
	case model.ContainsEach:
		return 1
	case model.ContainsSome:
		return 2
	}
	return 0
}

func containsQuantText(q string) string {
	if q == model.ContainsSome {
		return "one element its filter picks contains the text"
	}
	return "every element its filter picks contains the text, however many it picks"
}
