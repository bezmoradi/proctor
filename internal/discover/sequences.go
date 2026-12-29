package discover

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/expr"
	"proctor/internal/model"
	"proctor/internal/runner"
)

const handlePrefix = "handle "

type seqOp struct {
	id    string
	step  model.Step
	saves []string
	uses  []string
}

type seqEntry struct {
	cfg         model.Sequence
	ref         scenarioRef
	ops         map[string]*seqOp
	setup       []string
	cleanupUses []string
	rep         *Sequence
	seen        map[string]bool
	cols        map[string]*column
	targets     map[string][]func(*gen) value
	listed      [][]string
}

type seqFail struct {
	en      *seqEntry
	seed    int64
	id      string
	ops     []string
	catch   SequenceCatch
	catches []SequenceCatch
	skipped []string
	run     stateRun
}

type seqFound struct {
	seqFail
	at int
}

type seqSearch struct {
	first, all *sightings[seqFail]
	found      []*seqFound
	nexts      map[int64]int
}

func newSeqSearch() *seqSearch {
	simpler := func(a, b seqFail) bool { return a.catch.Step < b.catch.Step }
	keyOf := func(f seqFail) string { return f.catch.key() }
	said := func(f seqFail) string { return f.catch.Assertion.Message }
	return &seqSearch{first: &sightings[seqFail]{simpler: simpler, keyOf: keyOf, said: said}, all: &sightings[seqFail]{simpler: simpler, keyOf: keyOf, said: said}, nexts: map[int64]int{}}
}

func (ss *seqSearch) rekey() {
	ss.first.rekey()
	ss.all.rekey()
}

func (ss *seqSearch) note(got seqFail, from string) {
	if len(got.catches) == 0 {
		return
	}
	ops, catches := got.ops, got.catches
	for i, c := range catches {
		got.catch, got.ops = c, ops
		if from != "" {
			got.ops, got.catches = ops[:c.Step], append([]SequenceCatch{c}, otherCatches(catches, c, c.Step)...)
		}
		if i == 0 && from == "" {
			ss.first.add(got.en.cfg.ID, c.key(), got.id, from, got)
		}
		if c.ownFailure() {
			ss.all.add(got.en.cfg.ID, c.key(), got.id, from, got)
		}
	}
}

func amongCatches(catches []SequenceCatch, c SequenceCatch) (SequenceCatch, bool) {
	i := slices.IndexFunc(catches, func(d SequenceCatch) bool { return d.ownFailure() && d.key() == c.key() })
	if i < 0 {
		return SequenceCatch{}, false
	}
	return catches[i], true
}

func noNewCatch(catches, original []SequenceCatch) bool {
	return !slices.ContainsFunc(catches, func(c SequenceCatch) bool {
		_, before := amongCatches(original, c)
		return c.ownFailure() && !before
	})
}

func otherCatches(catches []SequenceCatch, shown SequenceCatch, steps int) []SequenceCatch {
	var out []SequenceCatch
	for _, c := range catches {
		if c.key() != shown.key() && (c.Kind == CatchInvariant || c.Step <= steps) {
			out = append(out, c)
		}
	}
	return out
}

func stepNeeds(c *model.Config, st model.Step) (saves, uses []string, err error) {
	data, err := yaml.Marshal(struct {
		With        any            `yaml:"with,omitempty"`
		Expect      *model.Expect  `yaml:"expect,omitempty"`
		ExpectOneOf []model.Expect `yaml:"expect_one_of,omitempty"`
	}{st.With, st.Expect, st.ExpectOneOf})
	if err != nil {
		return nil, nil, fmt.Errorf("step %s can't be read back: %v", st.ID, err)
	}
	var tree any
	if err := yaml.Unmarshal(data, &tree); err != nil {
		return nil, nil, fmt.Errorf("step %s can't be read back: %v", st.ID, err)
	}
	for _, n := range expr.NamesIn(tree) {
		if expr.VarName(n) && !slices.Contains(uses, n) {
			uses = append(uses, n)
		}
	}
	for _, on := range c.HandlesOf(&st) {
		if need := handlePrefix + on.Name; !slices.Contains(uses, need) {
			uses = append(uses, need)
		}
	}
	for name := range st.Save {
		saves = append(saves, name)
	}
	slices.Sort(saves)
	if st.As != "" {
		saves = append(saves, handlePrefix+st.As)
	}
	return saves, uses, nil
}

func (e *engine) seqEntry(cfg model.Sequence) (*seqEntry, string) {
	ref, ok := e.scenarios[cfg.From]
	en := &seqEntry{cfg: cfg, ref: ref, ops: map[string]*seqOp{}, seen: map[string]bool{}, cols: map[string]*column{}, targets: map[string][]func(*gen) value{},
		rep: &Sequence{ID: cfg.ID, From: cfg.From, Seeds: []SeedCounts{}}}
	for name, dom := range cfg.Domains {
		en.cols[name] = &column{name: name, dom: dom}
	}
	for i := range cfg.MustSee {
		text, err := flow(&cfg.MustSee[i].If)
		if err != nil {
			return en, err.Error()
		}
		en.rep.MustSee = append(en.rep.MustSee, MustSee{On: cfg.MustSee[i].On, If: text, Status: ImplicationUnexercised})
	}
	en.rep.Model = unsearchedModel(cfg)
	switch {
	case !ok:
		return en, "no listed specification has a scenario " + cfg.From
	case ref.sc.Case != nil:
		en.rep.Specification = ref.path
		return en, cfg.From + " is a case of table " + ref.sc.Case.Table + "; a sequence is made of a scenario's own steps"
	}
	en.rep.Specification = ref.path
	for _, st := range ref.sc.Setup {
		saves, _, err := stepNeeds(e.base.Config, st)
		if err != nil {
			return en, err.Error()
		}
		en.setup = append(en.setup, saves...)
	}
	for _, st := range ref.sc.Cleanup {
		_, uses, err := stepNeeds(e.base.Config, st)
		if err != nil {
			return en, err.Error()
		}
		en.cleanupUses = append(en.cleanupUses, uses...)
	}
	for _, st := range ref.sc.Steps {
		saves, uses, err := stepNeeds(e.base.Config, st)
		if err != nil {
			return en, err.Error()
		}
		en.ops[st.ID] = &seqOp{id: st.ID, step: st, saves: saves, uses: uses}
	}
	return en, ""
}

func (en *seqEntry) fits(op *seqOp, have []string) bool {
	for _, u := range op.uses {
		if !slices.Contains(have, u) {
			return false
		}
	}
	for _, s := range op.saves {
		if slices.Contains(have, s) {
			return false
		}
	}
	return true
}

func (en *seqEntry) check(ops []string) string {
	have := slices.Clone(en.setup)
	for i, tok := range ops {
		id := opOf(tok)
		op := en.ops[id]
		if op == nil {
			return fmt.Sprintf("step %d, %s, isn't a step of %s", i+1, id, en.cfg.From)
		}
		if !en.fits(op, have) {
			return fmt.Sprintf("step %d, %s, uses a value or handle no step before it gives, or saves one a step before it saved", i+1, id)
		}
		have = append(have, op.saves...)
	}
	for _, u := range en.cleanupUses {
		if !slices.Contains(have, u) {
			return "its cleanup uses " + needName(u) + ", which none of its steps gives"
		}
	}
	return ""
}

func needName(n string) string {
	if h, ok := strings.CutPrefix(n, handlePrefix); ok {
		return "handle " + h
	}
	return "${" + n + "}"
}

func (en *seqEntry) generate(g *gen, longest bool) ([]string, string) {
	if g.intn(2) == 0 {
		if ops, bad := en.generateFrom(g, en.leaveOut(g), longest); bad == "" {
			return ops, ""
		}
	}
	return en.generateFrom(g, en.cfg.Operations, longest)
}

func (en *seqEntry) leaveOut(g *gen) []string {
	left := en.cfg.Operations
	for _, id := range slices.Backward(en.cfg.Operations) {
		rest := slices.DeleteFunc(slices.Clone(left), func(op string) bool { return op == id })
		if g.intn(2) == 0 && en.enough(rest) {
			left = rest
		}
	}
	return left
}

func (en *seqEntry) enough(ids []string) bool {
	given, needed := slices.Clone(en.setup), slices.Clone(en.cleanupUses)
	roles := map[string]bool{}
	for _, id := range ids {
		roles[en.role(id)] = true
		if op := en.ops[id]; op != nil {
			given, needed = append(given, op.saves...), append(needed, op.uses...)
		}
	}
	if en.cfg.Model != nil && !((roles[roleWrite] || roles[roleMove]) && roles[roleRead]) {
		return false
	}
	return len(ids) > 0 && !slices.ContainsFunc(needed, func(n string) bool { return !slices.Contains(given, n) })
}

func (en *seqEntry) generateFrom(g *gen, operations []string, longest bool) ([]string, string) {
	l := en.cfg.Length
	want := l.Max
	if !longest || g.intn(4) == 0 {
		want = int(g.between(int64(l.Min), int64(l.Max)))
	}
	have := slices.Clone(en.setup)
	drawn := map[string][]value{}
	var ops []string
	for len(ops) < want {
		var cands []*seqOp
		for _, id := range operations {
			if op := en.ops[id]; op != nil && en.fits(op, have) {
				cands = append(cands, op)
			}
		}
		if len(cands) == 0 {
			break
		}
		op := cands[g.intn(len(cands))]
		tok, err := en.token(en.draw(g, op.id, drawn))
		if err != nil {
			return ops, err.Error()
		}
		ops = append(ops, tok)
		have = append(have, op.saves...)
	}
	if len(ops) < l.Min {
		return ops, fmt.Sprintf("after %s no operation can follow: each uses a value or handle no step before it gives, or saves one a step before it saved", nameOps(ops))
	}
	return ops, en.check(ops)
}

func nameOps(ops []string) string {
	if len(ops) == 0 {
		return "the template's setup"
	}
	return strings.Join(ops, ", ")
}

func (en *seqEntry) compose(id string, ops []string) (model.Scenario, error) {
	sc := *en.ref.sc
	sc.ID = id
	sc.Name = en.cfg.ID + " from " + en.cfg.From + ": " + strings.Join(ops, ", ")
	sc.Transcript, sc.ApprovedLog = yaml.Node{}, yaml.Node{}
	sc.Approval, sc.LogApproval = nil, nil
	steps, err := en.steps(ops)
	if err != nil {
		return sc, err
	}
	sc.Steps = make([]model.Step, len(ops))
	state := map[string]any{}
	for i, sid := range composedIDs(ops) {
		sc.Steps[i] = en.ops[steps[i].op].step
		sc.Steps[i].ID = sid
		sc.Steps[i].Implications = en.sought(steps[i].op)
		if err := en.bind(&sc.Steps[i], steps[i], state); err != nil {
			return sc, err
		}
	}
	return sc, nil
}

func composedIDs(ops []string) []string {
	n := map[string]int{}
	out := make([]string, len(ops))
	for i, tok := range ops {
		op := opOf(tok)
		n[op]++
		out[i] = op
		if n[op] > 1 {
			out[i] = fmt.Sprintf("%s.%d", op, n[op])
		}
	}
	return out
}

func mustSeeID(i int) string { return fmt.Sprintf("must_see[%d]", i) }

func (en *seqEntry) sought(op string) []model.Implication {
	var out []model.Implication
	for i, ms := range en.cfg.MustSee {
		if ms.On == op {
			out = append(out, model.Implication{ID: mustSeeID(i), On: ms.On, If: ms.If})
		}
	}
	return out
}

func (en *seqEntry) see(implied []runner.Implied) {
	for i := range en.rep.MustSee {
		ms := &en.rep.MustSee[i]
		for _, got := range implied {
			switch {
			case got.ID != mustSeeID(i):
				continue
			case got.Problem != "":
				noteProblem(&ms.Problems, got.Problem)
			case got.Applies:
				ms.Applied++
				ms.Status = ImplicationExercised
			}
			ms.Facts++
		}
	}
}

type seqRun struct {
	id  string
	ops []string
}

func (e *engine) runSequence(ctx context.Context, en *seqEntry, id string, ops []string, prefixes bool) (stateRun, []SequenceCatch) {
	first := len(ops)
	if prefixes && len(e.base.Config.Invariants) > 0 {
		first = 1
	}
	var last stateRun
	for k := first; k <= len(ops); k++ {
		sc, err := en.compose(id, ops[:k])
		if err != nil {
			return stateRun{status: runDiscarded, refused: true, reason: err.Error()}, nil
		}
		r, cs := en.judged(e.runScenario(ctx, en.ref, sc, true), ops[:k])
		e.logSequence(en, id, ops[:k], r)
		if r.status != runHeld {
			return r, cs
		}
		last = r
	}
	return last, nil
}

func (e *engine) runSequenceBatch(ctx context.Context, en *seqEntry, batch []seqRun) ([]stateRun, [][]SequenceCatch) {
	rs, cs := make([]stateRun, len(batch)), make([][]SequenceCatch, len(batch))
	if len(e.base.Config.Invariants) > 0 {
		for i, b := range batch {
			rs[i], cs[i] = e.runSequence(ctx, en, b.id, b.ops, true)
		}
		return rs, cs
	}
	var scs []model.Scenario
	var at []int
	for i, b := range batch {
		sc, err := en.compose(b.id, b.ops)
		if err != nil {
			rs[i] = stateRun{status: runDiscarded, refused: true, reason: err.Error()}
			continue
		}
		scs, at = append(scs, sc), append(at, i)
	}
	if len(scs) == 0 {
		return rs, cs
	}
	for j, r := range e.runScenarios(ctx, en.ref, scs, true) {
		i := at[j]
		rs[i], cs[i] = en.judged(r, batch[i].ops)
		e.logSequence(en, batch[i].id, batch[i].ops, rs[i])
	}
	return rs, cs
}

func (e *engine) logSequence(en *seqEntry, id string, ops []string, r stateRun) {
	e.logJudged(r.status == runHeld, r.status, r.reason, r.fails, "case", id, "sequence", en.cfg.ID, "steps", ops)
}

func (en *seqEntry) judged(r stateRun, ops []string) (stateRun, []SequenceCatch) {
	if r.status == runDiscarded || r.status == runNotRun {
		return r, nil
	}
	var err error
	if r.moves, err = en.trace(ops); err != nil {
		return stateRun{status: runDiscarded, reason: err.Error()}, nil
	}
	if r.status == runHeld {
		return r, nil
	}
	values, err := en.argumentTexts(ops)
	if err != nil {
		return stateRun{status: runDiscarded, reason: "its arguments can't be read back: " + err.Error()}, nil
	}
	ids := composedIDs(ops)
	var out []SequenceCatch
	var unseen []Failure
	for _, f := range r.fails {
		if f.Kind == KindExpectedLog {
			unseen = append(unseen, f)
			continue
		}
		c := SequenceCatch{Kind: CatchInvariant, Step: len(ops), Operation: opOf(ops[len(ops)-1]), Invariant: f.Invariant, Assertion: f.Assertion, fromSkippedCleanup: f.fromSkippedCleanup}
		switch {
		case f.OnLog():
			c.Kind, c.Assertion = CatchLog, f.steady(values)
		case f.Invariant == "":
			pos := slices.Index(ids, f.Step)
			if pos < 0 {
				return stateRun{status: runDiscarded, reason: "step " + f.Step + " failed, but it isn't one of the sequence's steps"}, nil
			}
			c.Kind, c.Step, c.Operation = CatchStep, pos+1, opOf(ops[pos])
			if t := r.moves[pos]; t.to != "" {
				c.State, c.Move = t.state, t.to
			}
		}
		if !slices.ContainsFunc(out, func(d SequenceCatch) bool { return d.key() == c.key() }) {
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		return stateRun{status: runDiscarded, reason: "the application's log failed: " + messages(unseen)}, nil
	}
	return r, out
}

func (e *engine) sequences(ctx context.Context) {
	c := e.p.Campaign
	if len(c.Sequences) == 0 {
		return
	}
	var entries []*seqEntry
	for _, cfg := range c.Sequences {
		en, why := e.seqEntry(cfg)
		if why == "" {
			r := e.runScenario(ctx, en.ref, *en.ref.sc, false)
			switch r.status {
			case runHeld:
			case runFailed:
				why = "its template " + cfg.From + " didn't pass on its own: " + r.failedText()
			case runCaught:
				why = "its template " + cfg.From + " leaves state behind on its own (" + r.leftText() + "), so its cleanup doesn't return the state its steps change"
			case runNotRun:
				why = r.reason
			default:
				why = "its template " + cfg.From + " didn't pass on its own: " + r.reason
			}
		}
		en.rep.Status = SequenceRan
		if why != "" {
			en.rep.Status, en.rep.Reason = SequenceNotRun, why
		}
		e.note("sequences %s: template %s: %s", cfg.ID, cfg.From, en.rep.Status)
		entries = append(entries, en)
	}
	total := *c.Budget.Cases
	ss := newSeqSearch()
	for ei, en := range entries {
		if en.rep.Status == SequenceNotRun {
			continue
		}
		if en.rep.Sampled = en.list(share(total, len(entries), ei) * len(c.Seeds)); en.listed != nil {
			en.rep.Possible = len(en.listed)
		}
	}
	for si, seed := range c.Seeds {
		for ei, en := range entries {
			switch {
			case en.rep.Status == SequenceNotRun:
			case en.listed != nil && si == 0:
				e.runDrawn(ctx, ss, en, noSeed, &en.rep.Counts, len(en.listed), func(i int) ([]string, string) { return en.listed[i], "" })
				en.rep.settle(en.rep.Counts)
			case en.listed == nil:
				sc := SeedCounts{Seed: seed}
				g := newGen(seed, "sequence "+en.cfg.ID)
				en.targets = map[string][]func(*gen) value{}
				e.runDrawn(ctx, ss, en, seed, &sc.Counts, share(total, len(entries), ei), func(int) ([]string, string) {
					ops, bad := en.generate(g, true)
					if en.seen[seqKey(ops)] {
						ops, bad = en.generate(g, false)
					}
					return ops, bad
				})
				en.rep.Seeds = append(en.rep.Seeds, sc)
			}
		}
	}
	e.findSequences(ctx, ss)
	for _, en := range entries {
		for _, sc := range en.rep.Seeds {
			en.rep.add(sc.Counts)
		}
		e.out.Sequences = append(e.out.Sequences, *en.rep)
	}
}

func (e *engine) runDrawn(ctx context.Context, ss *seqSearch, en *seqEntry, seed int64, sc *Counts, n int, give func(i int) ([]string, string)) {
	sc.Requested = n
	from := seedLabel(seed)
	var batch []seqRun
	var drawnDiscarded, drawnNotRun int
	flush := func() {
		began := time.Now()
		rs, cs := e.runSequenceBatch(ctx, en, batch)
		passed, failed, discarded, unjudged, notRun := 0, 0, drawnDiscarded, 0, drawnNotRun
		cut := e.cutOff(len(batch), func(i int) (bool, bool) {
			r := rs[i]
			return len(cs[i]) == 0 && r.status == runNotRun, len(cs[i]) == 0 && r.status != runHeld && !r.refused
		})
		for i, b := range batch {
			r := rs[i]
			switch {
			case i == cut:
				notRun++
				if en.rep.Reason == "" {
					en.rep.Reason = e.haltReason(ctx)
				}
			case len(cs[i]) > 0:
				failed++
				en.see(r.implied)
				en.search(r.moves, cs[i])
				ss.note(seqFail{en: en, seed: seed, id: b.id, ops: b.ops, catches: cs[i], skipped: r.skipped}, "")
			case r.status == runHeld:
				passed++
				en.see(r.implied)
				en.search(r.moves, cs[i])
			case r.status == runNotRun:
				notRun++
				if en.rep.Reason == "" {
					en.rep.Reason = r.reason
				}
			case r.refused:
				discarded++
				en.rep.Discards = append(en.rep.Discards, Discard{Case: b.id, Reason: r.reason})
			default:
				unjudged++
				en.rep.UnjudgedCases = append(en.rep.UnjudgedCases, Unjudged{Case: b.id, Reason: r.reason, Steps: b.ops})
			}
		}
		sc.Passed += passed
		sc.Failed += failed
		sc.Executed += passed + failed
		sc.Discarded += discarded
		sc.Unjudged += unjudged
		sc.NotRun += notRun
		e.note("%s sequence %s: %s: %d passed, %d failed, %d discarded%s, %d not run (%.1fs)", from, en.cfg.ID, plural.Count(passed+failed+discarded+unjudged+notRun, "sequence"), passed, failed, discarded, progressUnjudged(unjudged), notRun, time.Since(began).Seconds())
		batch, drawnDiscarded, drawnNotRun = nil, 0, 0
	}
	for made := range n {
		if why := e.haltReason(ctx); why != "" {
			drawnNotRun += n - made
			if en.rep.Reason == "" {
				en.rep.Reason = why
			}
			break
		}
		ops, bad := give(made)
		key := seqKey(ops)
		ss.nexts[seed]++
		id := caseID(sequencePrefix, seed, ss.nexts[seed])
		sc.Generated++
		if en.seen[key] {
			sc.Duplicate++
			continue
		}
		en.seen[key] = true
		if bad != "" {
			drawnDiscarded++
			en.rep.Discards = append(en.rep.Discards, Discard{Case: id, Reason: bad})
			continue
		}
		batch = append(batch, seqRun{id: id, ops: ops})
		if len(batch) == batchSize {
			flush()
		}
	}
	if len(batch) > 0 || drawnDiscarded > 0 || drawnNotRun > 0 {
		flush()
	}
}

func (e *engine) findSequences(ctx context.Context, ss *seqSearch) {
	ss.rekey()
	e.settleSequences(ctx, ss)
	for _, s := range ss.first.list {
		e.addSequence(ss, s)
	}
	for i := 0; ; i++ {
		if i == len(ss.found) {
			s := ss.all.uncovered(func(in, key string) bool { return e.sequenceCovered(ss, in, key) })
			if s == nil {
				return
			}
			e.addSequence(ss, s)
		}
		e.shrinkSequence(ctx, ss, ss.found[i])
	}
}

func (e *engine) settleSequences(ctx context.Context, ss *seqSearch) {
	tried := map[string]bool{}
	for *e.p.Campaign.Budget.Shrink > 0 && e.haltReason(ctx) == "" {
		i := slices.IndexFunc(ss.first.list, func(s *sighting[seqFail]) bool {
			return !tried[s.best.id] && slices.ContainsFunc(ss.first.list, func(o *sighting[seqFail]) bool {
				_, shared := e.shapes.common(s.best.catch.Assertion, o.best.catch.Assertion)
				return o != s && o.in == s.in && shared > 0
			})
		})
		if i < 0 {
			return
		}
		b := ss.first.list[i].best
		tried[b.id] = true
		_, cs := e.runSequence(ctx, b.en, b.id, b.ops, false)
		ss.learn(e, b.catches, cs)
	}
}

func (ss *seqSearch) learn(e *engine, before, after []SequenceCatch) {
	e.shapes.learn(catchAssertions(before), catchAssertions(after))
	ss.rekey()
}

func (e *engine) sequenceCovered(ss *seqSearch, in, key string) bool {
	return slices.ContainsFunc(ss.found, func(fd *seqFound) bool {
		if fd.en.cfg.ID != in {
			return false
		}
		listed := func(c SequenceCatch) bool { return c.ownFailure() && c.key() == key }
		return fd.catch.key() == key || slices.ContainsFunc(e.out.SequenceCounterexamples[fd.at].Others, listed)
	})
}

func (e *engine) addSequence(ss *seqSearch, s *sighting[seqFail]) {
	b := s.best
	if s.from != "" || slices.ContainsFunc(ss.found, func(fd *seqFound) bool { return fd.id == b.id }) {
		ss.nexts[b.seed]++
		b.id = caseID(sequencePrefix, b.seed, ss.nexts[b.seed])
	}
	e.out.SequenceCounterexamples = append(e.out.SequenceCounterexamples, SequenceCounterexample{Sequence: b.en.cfg.ID, From: b.en.cfg.From, Specification: b.en.ref.path,
		Seed: b.seed, Case: b.id, Catch: b.catch, Original: slices.Clone(b.ops), Shrunk: slices.Clone(b.ops[:b.catch.Step]),
		Also: ss.all.also(s.in, s.key, b.id), FoundShrinking: s.from, Others: otherCatches(b.catches, b.catch, b.catch.Step), SkippedCleanup: b.skipped})
	ss.found = append(ss.found, &seqFound{seqFail: b, at: len(e.out.SequenceCounterexamples) - 1})
	if s.from != "" {
		e.note("shrinking sequence %s %s found another failure: %s", b.en.cfg.ID, s.from, b.id)
	}
}

func (e *engine) shrinkSequence(ctx context.Context, ss *seqSearch, fd *seqFound) {
	ce := e.out.SequenceCounterexamples[fd.at]
	kept := map[string]seqFail{seqKey(ce.Shrunk): fd.seqFail}
	run := func(ops []string) (seqFail, *SequenceCatch) {
		r, cs := e.runSequence(ctx, fd.en, ce.Case, ops, false)
		got := seqFail{en: fd.en, seed: fd.seed, ops: ops, catches: cs, skipped: r.skipped, run: r}
		noted := got
		if before, again := kept[seqKey(ops)]; again {
			ss.learn(e, before.catches, cs)
			if _, same := amongCatches(cs, ce.Catch); !same && ce.FoundShrinking != "" {
				noted.catches = slices.DeleteFunc(slices.Clone(cs), func(c SequenceCatch) bool { return ce.Catch.Assertion.sameLevel(c.Assertion) })
			}
		}
		ss.note(noted, ce.Case)
		c, same := amongCatches(cs, ce.Catch)
		if !same {
			return got, nil
		}
		return got, &c
	}
	keep := func(ops []string) ([]string, bool) {
		got, same := run(ops)
		if same == nil || !noNewCatch(got.catches, fd.catches) {
			return nil, false
		}
		ops = slices.Clone(ops[:same.Step])
		kept[seqKey(ops)] = got
		return ops, true
	}
	cur, s := e.shrinkSteps(ctx, fd.en, ce, run, keep)
	got := kept[seqKey(cur)]
	at := &e.out.SequenceCounterexamples[fd.at]
	at.Shrunk, at.Shrink = cur, s
	at.Others, at.SkippedCleanup = otherCatches(got.catches, ce.Catch, len(cur)), got.skipped
	if now, ok := amongCatches(got.catches, ce.Catch); ok && now.Assertion.Message != ce.Catch.Assertion.Message {
		at.Catch, at.OriginalSaid = now, ce.Catch.Assertion.Message
	}
	e.note("shrank sequence %s %s: %s after %s", ce.Sequence, ce.Case, s.Result, plural.Count(s.Attempts, "run"))
}

func seqKey(ops []string) string { return strings.Join(ops, "\x00") }

func (f seqFail) unlike() string {
	if len(f.catches) > 0 || f.run.status == runHeld {
		return ShrinkFlaky
	}
	return ShrinkUnconfirmed
}

func seqOutcome(got seqFail) string {
	cs := got.catches
	switch {
	case len(cs) > 0:
	case got.run.status == runHeld:
		return "passed"
	default:
		return "didn't run to a result: " + got.run.reason
	}
	said := make([]string, len(cs))
	for i, c := range cs {
		said[i] = c.Assertion.Message
	}
	return "failed another way: " + strings.Join(said, "; and ")
}

type seqRerun func(ops []string) (got seqFail, same *SequenceCatch)

type seqTry func(ops []string) (shrunk []string, keep bool)

func (e *engine) shrinkSteps(ctx context.Context, en *seqEntry, ce SequenceCounterexample, run seqRerun, keep seqTry) ([]string, Shrink) {
	budget := *e.p.Campaign.Budget.Shrink
	cur := slices.Clone(ce.Shrunk)
	tried := map[string]bool{seqKey(cur): true}
	s := Shrink{Result: ShrinkMinimal}
	if ce.Catch.Kind == CatchInvariant {
		s.Result, s.Reason = ShrinkStopped, "the catch left state behind, so no later run can be judged; it is the shortest prefix of the sequence that fails"
		return cur, s
	}
	confirm := budget > 0
	if confirm && e.haltReason(ctx) == "" {
		s.Attempts++
		if got, same := run(cur); same == nil && e.haltReason(ctx) == "" {
			s.Result, s.Reason = got.unlike(), "run again before shrinking, its steps "+seqOutcome(got)+", so they weren't shrunk"
			return cur, s
		}
	}
	loop := budget
	if confirm {
		loop = max(0, budget-model.ShrinkConfirmRuns)
	}
	e.shrinkLoop(ctx, en, &cur, &s, tried, loop, keep)
	for range model.ShrinkConfirmRuns {
		if !confirm || slices.Equal(cur, ce.Shrunk) || s.Result != ShrinkMinimal && s.Result != ShrinkBudgetSpent || e.haltReason(ctx) != "" {
			break
		}
		s.Attempts++
		if got, same := run(cur); same == nil && e.haltReason(ctx) == "" {
			s.Result, s.Reason = got.unlike(), "run again after shrinking, the shrunk steps "+seqOutcome(got)+", so the steps up to the catch, which failed twice, are kept"
			cur = slices.Clone(ce.Shrunk)
		}
	}
	return cur, s
}

func (e *engine) shrinkLoop(ctx context.Context, en *seqEntry, curp *[]string, sp *Shrink, tried map[string]bool, budget int, keepTry seqTry) {
	cur, s := *curp, sp
	defer func() { *curp = cur }()
	try := func(cand []string) (keep, stop bool) {
		key := seqKey(cand)
		if len(cand) == 0 || tried[key] || en.check(cand) != "" {
			return false, false
		}
		tried[key] = true
		switch {
		case s.Attempts >= budget:
			s.Result = ShrinkBudgetSpent
			return false, true
		case e.haltReason(ctx) != "":
			s.Result, s.Reason = ShrinkStopped, e.haltReason(ctx)
			return false, true
		}
		s.Attempts++
		if shrunk, ok := keepTry(cand); ok {
			cur = shrunk
			return true, false
		}
		return false, e.dirty != ""
	}
	for {
		improved := false
		for i := 0; i < len(cur); i++ {
			keep, stop := try(slices.Delete(slices.Clone(cur), i, i+1))
			if stop {
				if e.dirty != "" && s.Result == ShrinkMinimal {
					s.Result, s.Reason = ShrinkStopped, e.dirty
				}
				return
			}
			if keep {
				improved = true
				i--
			}
		}
		for size := len(cur) / 2; size >= 2; size /= 2 {
			for i := 0; i+size <= len(cur); i += size {
				keep, stop := try(slices.Delete(slices.Clone(cur), i, i+size))
				if stop {
					if e.dirty != "" && s.Result == ShrinkMinimal {
						s.Result, s.Reason = ShrinkStopped, e.dirty
					}
					return
				}
				if keep {
					improved = true
				}
			}
		}
		if !improved {
			kept, stop, err := e.shrinkArguments(en, cur, try)
			if err != nil {
				s.Result, s.Reason = ShrinkStopped, "its arguments couldn't be shrunk: "+err.Error()
				return
			}
			if stop {
				if e.dirty != "" && s.Result == ShrinkMinimal {
					s.Result, s.Reason = ShrinkStopped, e.dirty
				}
				return
			}
			if !kept {
				return
			}
		}
	}
}

func (e *engine) shrinkArguments(en *seqEntry, cur []string, try func([]string) (bool, bool)) (kept, stop bool, err error) {
	if kept, stop, err = en.shrinkShared(cur, try); kept || stop || err != nil {
		return kept, stop, err
	}
	for i, tok := range cur {
		st, err := en.parse(tok)
		if err != nil {
			return false, false, fmt.Errorf("step %d: %w", i+1, err)
		}
		for _, name := range en.argNames(st.op) {
			next := en.cols[name].candidates(st.args[name])
			for k := 0; ; k++ {
				v, ok := next(k)
				if !ok {
					break
				}
				ns := seqStep{op: st.op, args: maps.Clone(st.args)}
				ns.args[name] = v
				t, err := en.token(ns)
				if err != nil {
					return false, false, err
				}
				cand := slices.Clone(cur)
				cand[i] = t
				keep, halt := try(cand)
				if halt {
					return false, true, nil
				}
				if keep {
					return true, false, nil
				}
			}
		}
	}
	return en.shrinkTrades(cur, try)
}

func (en *seqEntry) shrinkTrades(cur []string, try func([]string) (bool, bool)) (kept, stop bool, err error) {
	steps, err := en.steps(cur)
	if err != nil {
		return false, false, err
	}
	type slot struct {
		step int
		name string
	}
	var ints []slot
	for i, st := range steps {
		for _, name := range en.argNames(st.op) {
			if en.cols[name].dom.Int != nil {
				ints = append(ints, slot{i, name})
			}
		}
	}
	far := func(sl slot) value {
		d := en.cols[sl.name].dom.Int
		if steps[sl.step].args[sl.name].num < nearestZero(*d.Min, *d.Max) {
			return value{num: *d.Min}
		}
		return value{num: *d.Max}
	}
	for i := range steps {
		shorter := slices.Delete(slices.Clone(cur), i, i+1)
		left := slices.Delete(slices.Clone(steps), i, i+1)
		for _, other := range ints {
			if other.step <= i {
				continue
			}
			cand, err := en.replaced(shorter, left, []int{other.step - 1}, other.name, far(other))
			if err != nil {
				return false, false, err
			}
			keep, halt := try(cand)
			if halt {
				return false, true, nil
			}
			if keep {
				return true, false, nil
			}
		}
	}
	for a, simpler := range ints {
		for _, other := range ints[a+1:] {
			next := en.cols[simpler.name].candidates(steps[simpler.step].args[simpler.name])
			for k := 0; ; k++ {
				v, ok := next(k)
				if !ok {
					break
				}
				cand, err := en.replaced(cur, steps, []int{simpler.step}, simpler.name, v)
				if err != nil {
					return false, false, err
				}
				moved := slices.Clone(steps)
				moved[simpler.step] = seqStep{op: steps[simpler.step].op, args: maps.Clone(steps[simpler.step].args)}
				moved[simpler.step].args[simpler.name] = v
				if cand, err = en.replaced(cand, moved, []int{other.step}, other.name, far(other)); err != nil {
					return false, false, err
				}
				keep, halt := try(cand)
				if halt {
					return false, true, nil
				}
				if keep {
					return true, false, nil
				}
			}
		}
	}
	return false, false, nil
}

func (en *seqEntry) shrinkShared(cur []string, try func([]string) (bool, bool)) (kept, stop bool, err error) {
	steps, err := en.steps(cur)
	if err != nil {
		return false, false, err
	}
	type slot struct {
		step int
		name string
	}
	at := map[string][]slot{}
	var order []string
	for i, st := range steps {
		for _, name := range en.argNames(st.op) {
			cell, err := en.cols[name].cell(st.args[name], "", false)
			if err != nil {
				return false, false, fmt.Errorf("step %d argument %s: %w", i+1, name, err)
			}
			text, err := flow(cell)
			if err != nil {
				return false, false, fmt.Errorf("step %d argument %s: %w", i+1, name, err)
			}
			if at[text] == nil {
				order = append(order, text)
			}
			at[text] = append(at[text], slot{i, name})
		}
	}
	for _, text := range order {
		where := at[text]
		if len(where) < 2 {
			continue
		}
		nexts := make([]func(int) (value, bool), len(where))
		for w, sl := range where {
			nexts[w] = en.cols[sl.name].candidates(steps[sl.step].args[sl.name])
		}
		for k := 0; ; k++ {
			moved := slices.Clone(steps)
			changed := false
			for w, sl := range where {
				v, ok := nexts[w](k)
				if !ok {
					continue
				}
				changed = true
				args := maps.Clone(moved[sl.step].args)
				args[sl.name] = v
				moved[sl.step] = seqStep{op: moved[sl.step].op, args: args}
			}
			if !changed {
				break
			}
			cand, err := en.tokens(moved)
			if err != nil {
				return false, false, err
			}
			keep, halt := try(cand)
			if halt {
				return false, true, nil
			}
			if keep {
				return true, false, nil
			}
		}
	}
	return false, false, nil
}

func (en *seqEntry) tokens(steps []seqStep) ([]string, error) {
	out := make([]string, len(steps))
	for i, st := range steps {
		t, err := en.token(st)
		if err != nil {
			return nil, err
		}
		out[i] = t
	}
	return out, nil
}

func (en *seqEntry) replaced(cur []string, steps []seqStep, where []int, name string, v value) ([]string, error) {
	out := slices.Clone(cur)
	for _, i := range where {
		ns := seqStep{op: steps[i].op, args: maps.Clone(steps[i].args)}
		ns.args[name] = v
		t, err := en.token(ns)
		if err != nil {
			return nil, err
		}
		out[i] = t
	}
	return out, nil
}
