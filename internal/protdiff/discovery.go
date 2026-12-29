package protdiff

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/bezmoradi/proctor/protocol/duration"
	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/gitrepo"
	"proctor/internal/model"
)

const (
	kindDiscoveryRemoved       = "discovery_removed"
	kindDiscoveryBoundNarrowed = "discovery_bound_narrowed"
	kindDiscoveryBudgetLowered = "discovery_budget_lowered"
	kindDiscoverySeedRemoved   = "discovery_seed_removed"
	kindDiscoverySeedReplaced  = "discovery_seed_replaced"
	noValue                    = "(none)"
)

func discoveryPath(c *model.Config, configPath string) string {
	if c == nil || c.Discovery == "" {
		return ""
	}
	return path.Dir(configPath) + "/" + c.Discovery
}

type discoverySide struct {
	path    string
	present bool
	decoded bool
	problem string
	oid     string
	file    model.Discovery
}

func readDiscovery(repo Source, tree map[string]gitrepo.Entry, c *model.Config, configPath string) (discoverySide, error) {
	s := discoverySide{path: discoveryPath(c, configPath)}
	if s.path == "" {
		return s, nil
	}
	e, ok := tree[s.path]
	if !ok || !e.Regular() {
		return s, nil
	}
	s.present, s.oid = true, e.OID
	data, err := repo.Blob(e.OID)
	if err != nil {
		return s, err
	}
	s.problem = decodeProblem(data, "", &s.file)
	s.decoded = s.problem == ""
	return s, nil
}

type discoveryDiff struct {
	file    string
	ws      []Weakening
	changes []ExpectationChange
}

func (d *discoveryDiff) add(kind, entry, format string, args ...any) {
	d.ws = append(d.ws, Weakening{File: d.file, Kind: kind, Detail: entry + ": " + fmt.Sprintf(format, args...)})
}

func (d *discoveryDiff) narrowed(entry, field, was, now, why string) {
	d.add(kindDiscoveryBoundNarrowed, entry, "%s %s became %s; %s", field, was, now, why)
}

func (d *discoveryDiff) dropped(entry, field string, gone []string, one, many string) {
	if len(gone) > 0 {
		d.add(kindDiscoveryBoundNarrowed, entry, "%s no longer lists %s; %s", field, strings.Join(gone, ", "), plural.Word(len(gone), one, many))
	}
}

func compareDiscovery(repo Source, bt, ht map[string]gitrepo.Entry, b, h *model.Config, configPath string) ([]Weakening, []ExpectationChange, error) {
	bs, err := readDiscovery(repo, bt, b, configPath)
	if err != nil {
		return nil, nil, err
	}
	hs, err := readDiscovery(repo, ht, h, configPath)
	if err != nil {
		return nil, nil, err
	}
	d := &discoveryDiff{file: hs.path}
	switch {
	case bs.path == "" || !bs.present:
		return nil, nil, nil
	case hs.path == "":
		d.file = bs.path
		d.add(kindDiscoveryRemoved, "discovery", "the key was removed from %s (it named %s), so proctor discover no longer runs the campaign", configPath, bs.path)
		return d.ws, nil, nil
	case !hs.present:
		d.add(kindDiscoveryRemoved, "discovery", "%s names %s, which is no longer there, so proctor discover has no campaign to run", configPath, hs.path)
		return d.ws, nil, nil
	case !bs.decoded || !hs.decoded:
		if bs.oid != hs.oid || bs.path != hs.path {
			d.ws = append(d.ws, Weakening{File: hs.path, Kind: "not_analysed", Detail: "the discovery file changed, but " + sideProblems("a discovery file", bs.path, bs.problem, hs.path, hs.problem) + ", so its campaign wasn't compared; read the file diff"})
		}
		return d.ws, nil, nil
	}
	bf, hf := &bs.file, &hs.file
	d.seeds(bf.Seeds, hf.Seeds)
	d.budget(bf.Budget, hf.Budget)
	d.shares(bf, hf)
	d.cases(bf.Cases, hf.Cases)
	for _, gone := range missing(bf.Checkpoints, hf.Checkpoints) {
		d.add(kindDiscoveryRemoved, "checkpoint "+gone, "it was removed, so the environment invariants are no longer checked after each of its steps")
	}
	for _, gone := range missing(bf.Expectations, hf.Expectations) {
		d.add(kindDiscoveryRemoved, "expectations "+gone, "it was removed, so the scenario's expectations are no longer checked for whether they check anything")
	}
	d.implications(bf.Implications, hf.Implications)
	d.sequences(bf.Sequences, hf.Sequences)
	d.faults(bf.Faults, hf.Faults)
	d.differential(bf.Differential, hf.Differential)
	d.catalogue(bf.Catalogue, hf.Catalogue)
	return d.ws, d.changes, nil
}

func (d *discoveryDiff) seeds(was, now []int64) {
	var gone []string
	for _, s := range was {
		if !slices.Contains(now, s) {
			gone = append(gone, strconv.FormatInt(s, 10))
		}
	}
	if len(gone) == 0 {
		return
	}
	from, to := int64List(was), int64List(now)
	if len(now) < len(was) {
		d.add(kindDiscoverySeedRemoved, "seeds", "%s became %s; the cases %s gave are no longer generated", from, to, strings.Join(gone, ", "))
		return
	}
	d.changes = append(d.changes, ExpectationChange{Scenario: d.file, Step: "seeds", What: kindDiscoverySeedReplaced, From: from, To: to})
}

func int64List(v []int64) string {
	out := make([]string, len(v))
	for i, s := range v {
		out[i] = strconv.FormatInt(s, 10)
	}
	return "[" + strings.Join(out, ", ") + "]"
}

func (d *discoveryDiff) budget(was, now *model.DiscoveryBudget) {
	if was == nil {
		return
	}
	if now == nil {
		d.add(kindDiscoveryBudgetLowered, "budget", "it was removed (cases %s, wall %s, shrink %s), so nothing is generated", numText(was.Cases), orNone(was.Wall), numText(was.Shrink))
		return
	}
	lowered := func(field, from, to, why string) {
		d.add(kindDiscoveryBudgetLowered, "budget", "%s %s became %s; %s", field, from, to, why)
	}
	if moved(was.Cases, now.Cases, fell) {
		lowered("cases", numText(was.Cases), numText(now.Cases), "fewer generated cases run")
	}
	if wallLowered(was.Wall, now.Wall) {
		lowered("wall", orNone(was.Wall), orNone(now.Wall), "the campaign may stop sooner")
	}
	if moved(was.Shrink, now.Shrink, fell) {
		lowered("shrink", numText(was.Shrink), numText(now.Shrink), "a counterexample is shrunk less")
	}
}

const (
	fell = -1
	rose = 1
)

func moved[T cmp.Ordered](was, now *T, way int) bool {
	switch {
	case was == nil:
		return false
	case now == nil:
		return true
	}
	return cmp.Compare(*now, *was) == way
}

func (d *discoveryDiff) shares(was, now *model.Discovery) {
	if was.Budget == nil || now.Budget == nil || was.Budget.Cases == nil || now.Budget.Cases == nil {
		return
	}
	from, to := *was.Budget.Cases, *now.Budget.Cases
	head := sameEntries(was.Cases, now.Cases, func(e *model.CaseFamily) string { return e.Table })
	for i := range was.Cases {
		if hi := head[i]; hi >= 0 {
			d.share("cases "+was.Cases[i].Table, "cases", "tables", "fewer of the table's cases are generated", from, to, len(was.Cases), len(now.Cases), i, hi)
		}
	}
	head = sameEntries(was.Sequences, now.Sequences, func(e *model.Sequence) string { return e.ID })
	for i := range was.Sequences {
		if hi := head[i]; hi >= 0 {
			d.share("sequence "+was.Sequences[i].ID, "sequences", "sequence entries", "fewer of its sequences are generated", from, to, len(was.Sequences), len(now.Sequences), i, hi)
		}
	}
}

func (d *discoveryDiff) share(entry, what, between, why string, from, to, wasLen, nowLen, wasAt, nowAt int) {
	was, now := budgetShare(from, wasLen, wasAt), budgetShare(to, nowLen, nowAt)
	if now >= was || to < from && now >= budgetShare(to, wasLen, wasAt) {
		return
	}
	d.add(kindDiscoveryBudgetLowered, entry, "%s per seed fell from %d to %d, since budget.cases %d is now split between %d %s; %s", what, was, now, to, nowLen, between, why)
}

func budgetShare(total, n, at int) int {
	s := total / n
	if at < total%n {
		s++
	}
	return s
}

func wallLowered(was, now string) bool {
	if was == now {
		return false
	}
	w, errW := duration.Parse(was)
	n, errN := duration.Parse(now)
	if errW != nil || errN != nil {
		return true
	}
	return n < w
}

func numText[T ~int | ~int64](v *T) string {
	if v == nil {
		return noValue
	}
	return strconv.FormatInt(int64(*v), 10)
}

func sameEntries[T any](was, now []T, key func(*T) string) []int {
	at := map[string][]int{}
	for i := range now {
		k := key(&now[i])
		at[k] = append(at[k], i)
	}
	out := make([]int, len(was))
	for i := range was {
		out[i] = -1
		if k := key(&was[i]); len(at[k]) > 0 {
			out[i], at[k] = at[k][0], at[k][1:]
		}
	}
	return out
}

func (d *discoveryDiff) cases(was, now []model.CaseFamily) {
	head := sameEntries(was, now, func(e *model.CaseFamily) string { return e.Table })
	for i := range was {
		b := &was[i]
		entry := "cases " + b.Table
		hi := head[i]
		if hi < 0 {
			d.add(kindDiscoveryRemoved, entry, "the family was removed, so the table's cases are no longer generated")
			continue
		}
		h := &now[hi]
		for _, col := range slices.Sorted(maps.Keys(b.Domains)) {
			hd, has := h.Domains[col]
			if !has {
				d.add(kindDiscoveryBoundNarrowed, entry, "domains.%s was removed, so the column's values are no longer generated", col)
				continue
			}
			d.domain(entry, "domains."+col, b.Domains[col], hd)
		}
		d.dropped(entry, "required", missing(b.Required, h.Required), "a run no longer has to exercise it", "a run no longer has to exercise them")
		if discard(h.MaxDiscard) > discard(b.MaxDiscard) {
			d.narrowed(entry, "max_discard", discardText(b.MaxDiscard), discardText(h.MaxDiscard), "the checks may refuse more of the generated cases")
		}
	}
}

func discard(v *float64) float64 {
	if v == nil {
		return 1
	}
	return *v
}

func discardText(v *float64) string {
	if v == nil {
		return noValue
	}
	return strconv.FormatFloat(*v, 'g', -1, 64)
}

func (d *discoveryDiff) domain(entry, field string, was, now model.Domain) {
	wk, nk := strings.Join(was.Kinds(), "+"), strings.Join(now.Kinds(), "+")
	if wk != nk {
		d.narrowed(entry, field, orNone(wk), orNone(nk), "the column's values are generated another way, and those generated before may no longer be")
		return
	}
	switch {
	case was.Int != nil:
		w, n := was.Int, now.Int
		if moved(w.Min, n.Min, rose) {
			d.narrowed(entry, field+".int.min", numText(w.Min), numText(n.Min), "smaller values are no longer generated")
		}
		if moved(n.Max, w.Max, rose) || (w.Max != nil && n.Max == nil) {
			d.narrowed(entry, field+".int.max", numText(w.Max), numText(n.Max), "larger values are no longer generated")
		}
		var gone []string
		for _, v := range w.Boundaries {
			if !slices.Contains(n.Boundaries, v) {
				gone = append(gone, strconv.FormatInt(v, 10))
			}
		}
		d.dropped(entry, field+".int.boundaries", gone, "that value is no longer tried", "those values are no longer tried")
	case was.Text != nil:
		w, n := was.Text, now.Text
		if moved(w.Min, n.Min, rose) {
			d.narrowed(entry, field+".text.min", numText(w.Min), numText(n.Min), "shorter text is no longer generated")
		}
		if moved(w.Max, n.Max, fell) {
			d.narrowed(entry, field+".text.max", numText(w.Max), numText(n.Max), "longer text is no longer generated")
		}
		d.dropped(entry, field+".text.classes", missing(w.Classes, n.Classes), "text of that kind is no longer generated", "text of those kinds is no longer generated")
	case was.Enum != nil:
		have := map[string]bool{}
		for i := range now.Enum.Values {
			have[enumKey(&now.Enum.Values[i])] = true
		}
		var gone []string
		for i := range was.Enum.Values {
			if k := enumKey(&was.Enum.Values[i]); !have[k] {
				gone = append(gone, model.ShowCell(k))
			}
		}
		d.dropped(entry, field+".enum.values", gone, "that value is no longer generated", "those values are no longer generated")
	case was.File != nil:
		w, n := was.File, now.File
		if w.From != n.From {
			d.narrowed(entry, field+".file.from", orNone(w.From), orNone(n.From), "the cells start from another file, so the files generated before no longer are")
		}
		if moved(w.Edits, n.Edits, fell) {
			d.narrowed(entry, field+".file.edits", numText(w.Edits), numText(n.Edits), "fewer edits are made to each file")
		}
	case was.List != nil:
		w, n := was.List, now.List
		if moved(w.Min, n.Min, rose) {
			d.narrowed(entry, field+".list.min", numText(w.Min), numText(n.Min), "shorter lists are no longer generated")
		}
		if moved(w.Max, n.Max, fell) {
			d.narrowed(entry, field+".list.max", numText(w.Max), numText(n.Max), "longer lists are no longer generated")
		}
		switch {
		case w.Of == nil:
		case n.Of == nil:
			d.narrowed(entry, field+".list.of", strings.Join(w.Of.Kinds(), "+"), noValue, "the items are no longer generated")
		default:
			d.domain(entry, field+".list.of", *w.Of, *n.Of)
		}
	}
}

func enumKey(n *yaml.Node) string {
	k, err := model.CellKey(n)
	if err != nil {
		return "?" + nodeText(n)
	}
	return k
}

func (d *discoveryDiff) implications(was, now []model.Implication) {
	head := sameEntries(was, now, func(e *model.Implication) string { return e.ID })
	for i := range was {
		b := &was[i]
		entry := "implication " + b.ID
		hi := head[i]
		if hi < 0 {
			d.add(kindDiscoveryRemoved, entry, "it was removed, so its claim is no longer checked on %s", b.On)
			continue
		}
		h := &now[hi]
		const why = "judge whether it still claims what it did"
		if b.On != h.On {
			d.narrowed(entry, "on", b.On, h.On, why)
		}
		if w, n := nodeText(&b.If), nodeText(&h.If); w != n {
			d.narrowed(entry, "if", w, n, why)
		}
		if w, n := orNone(expectText(b.Then)), orNone(expectText(h.Then)); w != n {
			d.narrowed(entry, "then", w, n, why)
		}
	}
}

func nodeText(n *yaml.Node) string {
	if n.Kind == 0 {
		return noValue
	}
	var v any
	if err := n.Decode(&v); err == nil {
		if b, err := json.Marshal(v); err == nil {
			return string(b)
		}
	}
	out, err := yaml.Marshal(stripPositions(n))
	if err != nil {
		return fmt.Sprintf("(unreadable: %v)", err)
	}
	return strings.TrimSpace(string(out))
}

func (d *discoveryDiff) sequences(was, now []model.Sequence) {
	head := sameEntries(was, now, func(e *model.Sequence) string { return e.ID })
	for i := range was {
		b := &was[i]
		entry := "sequence " + b.ID
		hi := head[i]
		if hi < 0 {
			d.add(kindDiscoveryRemoved, entry, "it was removed, so sequences of %s's steps are no longer generated", b.From)
			continue
		}
		h := &now[hi]
		if b.From != h.From {
			d.narrowed(entry, "from", b.From, h.From, "its sequences are made of another scenario's steps, so those generated before no longer are")
		}
		d.dropped(entry, "operations", missing(b.Operations, h.Operations), "sequences no longer use that step", "sequences no longer use those steps")
		switch {
		case b.Length == nil:
		case h.Length == nil:
			d.narrowed(entry, "length", lengthText(b.Length), noValue, "no sequence length is given")
		default:
			if h.Length.Min > b.Length.Min {
				d.narrowed(entry, "length.min", strconv.Itoa(b.Length.Min), strconv.Itoa(h.Length.Min), "shorter sequences are no longer generated")
			}
			if h.Length.Max < b.Length.Max {
				d.narrowed(entry, "length.max", strconv.Itoa(b.Length.Max), strconv.Itoa(h.Length.Max), "longer sequences are no longer generated")
			}
		}
		d.dropped(entry, "must_see", missing(mustSeeTexts(b.MustSee), mustSeeTexts(h.MustSee)), "a run no longer has to reach that outcome", "a run no longer has to reach those outcomes")
		d.sequenceArguments(entry, b, h)
		d.sequenceModel(entry, b.Model, h.Model)
	}
}

func mustSeeTexts(list []model.MustSee) []string {
	out := make([]string, len(list))
	for i := range list {
		out[i] = list[i].On + " " + nodeText(&list[i].If)
	}
	return out
}

func (d *discoveryDiff) sequenceArguments(entry string, b, h *model.Sequence) {
	for _, op := range slices.Sorted(maps.Keys(b.Arguments)) {
		was, now := b.Arguments[op], h.Arguments[op]
		for _, name := range slices.Sorted(maps.Keys(was)) {
			field := "arguments." + op + "." + name
			switch p, ok := now[name]; {
			case !ok:
				d.narrowed(entry, field, was[name], noValue, "the step's value there is no longer generated")
			case p != was[name]:
				d.narrowed(entry, field, was[name], p, "another value of the step is generated, and the one generated before no longer is")
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(b.Domains)) {
		field := "domains." + name
		hd, ok := h.Domains[name]
		if !ok {
			d.narrowed(entry, field, strings.Join(b.Domains[name].Kinds(), "+"), noValue, "the argument's values are no longer generated")
			continue
		}
		d.domain(entry, field, b.Domains[name], hd)
	}
}

func (d *discoveryDiff) sequenceModel(entry string, b, h *model.SequenceModel) {
	if b == nil {
		return
	}
	if h == nil {
		what := "no read is checked against the writes and deletes before it"
		if b.HasStates() {
			what = "no move or read is checked against the state before it"
		}
		d.add(kindDiscoveryBoundNarrowed, entry, "model was removed; %s", what)
		return
	}
	d.dropped(entry, "model.writes", missing(b.Writes, h.Writes), "the model no longer keeps what that step writes", "the model no longer keeps what those steps write")
	d.dropped(entry, "model.deletes", missing(b.Deletes, h.Deletes), "the model no longer removes what that step deletes", "the model no longer removes what those steps delete")
	d.sequenceStates(entry, b, h)
	for _, op := range slices.Sorted(maps.Keys(b.Reads)) {
		was := b.Reads[op]
		now, ok := h.Reads[op]
		field := "model.reads." + op
		switch {
		case !ok:
			d.narrowed(entry, field, "fact "+was.Fact, noValue, "that read is no longer checked against the model")
		case now.Fact != was.Fact:
			d.narrowed(entry, field+".fact", was.Fact, now.Fact, "the read is checked at another path, and the one checked before no longer is")
		case nodeText(&now.Absent) != nodeText(&was.Absent):
			d.narrowed(entry, field+".absent", nodeText(&was.Absent), nodeText(&now.Absent), "a read of a key nothing wrote expects another value")
		}
	}
}

func (d *discoveryDiff) sequenceStates(entry string, b, h *model.SequenceModel) {
	d.dropped(entry, "model.states", missing(b.States, h.States), "no move is tried in that state any more", "no move is tried in those states any more")
	if b.Start != "" && b.Start != h.Start {
		d.narrowed(entry, "model.start", b.Start, orNone(h.Start), "each move is judged from another state")
	}
	for _, op := range slices.Sorted(maps.Keys(b.Moves)) {
		field := "model.moves." + op
		now, ok := h.Moves[op]
		if !ok {
			d.narrowed(entry, field, canonical(b.Moves[op]), noValue, "that move is no longer tried in any state")
			continue
		}
		for _, from := range slices.Sorted(maps.Keys(b.Moves[op])) {
			if to := b.Moves[op][from]; now[from] != to && slices.Contains(h.States, from) {
				d.narrowed(entry, field+"."+from, to, orNone(now[from]), "the move is judged by another outcome in that state")
			}
		}
	}
	if w, n := orNone(expectText(b.Refused)), orNone(expectText(h.Refused)); w != n {
		d.narrowed(entry, "model.refused", w, n, "a move that must be refused is judged by another answer")
	}
}

func lengthText(l *model.SequenceLength) string {
	return fmt.Sprintf("{min: %d, max: %d}", l.Min, l.Max)
}

func (d *discoveryDiff) faults(was, now []model.Fault) {
	head := sameEntries(was, now, func(e *model.Fault) string { return e.ID })
	for i := range was {
		b := &was[i]
		entry := "fault " + b.ID
		hi := head[i]
		if hi < 0 {
			d.add(kindDiscoveryRemoved, entry, "it was removed, so %s no longer %s with the fault", strings.Join(b.Scenarios, ", "), plural.Word(len(b.Scenarios), "runs", "run"))
			continue
		}
		h := &now[hi]
		const why = "judge whether it still makes the fault it did"
		if b.Driver != h.Driver {
			d.narrowed(entry, "driver", orNone(b.Driver), orNone(h.Driver), why)
		}
		if w, n := nodeText(&b.Fail), nodeText(&h.Fail); w != n {
			d.narrowed(entry, "fail", w, n, why)
		}
		if w, n := nodeText(&b.Respond), nodeText(&h.Respond); w != n {
			d.narrowed(entry, "respond", w, n, why)
		}
		if b.Expect != h.Expect {
			d.narrowed(entry, "expect", orNone(b.Expect), orNone(h.Expect), "the scenarios are judged by another outcome under the fault")
		}
		d.dropped(entry, "scenarios", missing(b.Scenarios, h.Scenarios), "it no longer runs with the fault", "they no longer run with the fault")
	}
}

func (d *discoveryDiff) differential(was, now *model.Differential) {
	const entry = "differential"
	switch {
	case was == nil:
		return
	case now == nil:
		d.add(kindDiscoveryRemoved, entry, "it was removed, so generated cases are no longer compared with the reference")
		return
	}
	if w, n := referenceText(was.Reference), referenceText(now.Reference); w != n {
		d.narrowed(entry, "reference.environment_var", w, n, "the reference is started another way, and may no longer differ from the application where it did")
	}
	d.dropped(entry, "compare", missing(was.Compare, now.Compare), "that path is no longer compared", "those paths are no longer compared")
	d.dropped(entry, "cases", missing(was.Cases, now.Cases), "that table's generated cases no longer run against the reference", "those tables' generated cases no longer run against the reference")
}

func referenceText(r *model.DifferentialReference) string {
	if r == nil {
		return noValue
	}
	return canonical(r.EnvironmentVar)
}

func (d *discoveryDiff) catalogue(was, now []model.CatalogueEntry) {
	head := sameEntries(was, now, func(e *model.CatalogueEntry) string { return e.ID })
	for i := range was {
		b := &was[i]
		entry := "catalogue " + b.ID
		hi := head[i]
		if hi < 0 {
			d.add(kindDiscoveryRemoved, entry, "it was removed, so drift in what checks %q is no longer reported", b.Requirement)
			continue
		}
		h := &now[hi]
		if b.Requirement != h.Requirement {
			d.narrowed(entry, "requirement", strconv.Quote(b.Requirement), strconv.Quote(h.Requirement), "judge whether it still asks for what it did")
		}
		d.dropped(entry, "checked_by", missing(b.CheckedBy, h.CheckedBy), "the requirement no longer names it among its checks", "the requirement no longer names them among its checks")
	}
}
