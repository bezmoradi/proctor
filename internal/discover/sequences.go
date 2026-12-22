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
}

type seqFound struct {
	en  *seqEntry
	ops []string
	at  int
}

func stepNeeds(st model.Step) (saves, uses []string, err error) {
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
	names, err := expr.ReferencesIn(tree)
	if err != nil {
		return nil, nil, fmt.Errorf("step %s: %v", st.ID, err)
	}
	for _, n := range names {
		if expr.VarName(n) && !slices.Contains(uses, n) {
			uses = append(uses, n)
		}
	}
	if st.On != "" {
		uses = append(uses, handlePrefix+st.On)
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
	switch {
	case !ok:
		return en, "no listed specification has a scenario " + cfg.From
	case ref.sc.Case != nil:
		en.rep.Specification = ref.path
		return en, cfg.From + " is a case of table " + ref.sc.Case.Table + "; a sequence is made of a scenario's own steps"
	}
	en.rep.Specification = ref.path
	for _, st := range ref.sc.Setup {
		saves, _, err := stepNeeds(st)
		if err != nil {
			return en, err.Error()
		}
		en.setup = append(en.setup, saves...)
	}
	for _, st := range ref.sc.Cleanup {
		_, uses, err := stepNeeds(st)
		if err != nil {
			return en, err.Error()
		}
		en.cleanupUses = append(en.cleanupUses, uses...)
	}
	for _, st := range ref.sc.Steps {
		saves, uses, err := stepNeeds(st)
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
		for _, id := range en.cfg.Operations {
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

type seqRun struct {
	id  string
	ops []string
}

func (e *engine) runSequence(ctx context.Context, en *seqEntry, id string, ops []string, prefixes bool) (stateRun, *SequenceCatch) {
	first := len(ops)
	if prefixes && len(e.base.Config.Invariants) > 0 {
		first = 1
	}
	for k := first; k <= len(ops); k++ {
		sc, err := en.compose(id, ops[:k])
		if err != nil {
			return stateRun{status: runDiscarded, reason: err.Error()}, nil
		}
		r, c := seqJudged(e.runScenario(ctx, en.ref, sc, true), ops[:k])
		if r.status != runHeld || c != nil {
			return r, c
		}
	}
	return stateRun{status: runHeld}, nil
}

func (e *engine) runSequenceBatch(ctx context.Context, en *seqEntry, batch []seqRun) ([]stateRun, []*SequenceCatch) {
	rs, cs := make([]stateRun, len(batch)), make([]*SequenceCatch, len(batch))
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
			rs[i] = stateRun{status: runDiscarded, reason: err.Error()}
			continue
		}
		scs, at = append(scs, sc), append(at, i)
	}
	if len(scs) == 0 {
		return rs, cs
	}
	for j, r := range e.runScenarios(ctx, en.ref, scs, true) {
		i := at[j]
		rs[i], cs[i] = seqJudged(r, batch[i].ops)
	}
	return rs, cs
}

func seqJudged(r stateRun, ops []string) (stateRun, *SequenceCatch) {
	switch r.status {
	case runFailed:
		pos := slices.Index(composedIDs(ops), r.step)
		if pos < 0 {
			return stateRun{status: runDiscarded, reason: "step " + r.step + " failed, but it isn't one of the sequence's steps"}, nil
		}
		return r, &SequenceCatch{Kind: CatchStep, Step: pos + 1, Operation: opOf(ops[pos]), Assertion: r.sig}
	case runCaught:
		c := r.catches[0]
		return r, &SequenceCatch{Kind: CatchInvariant, Step: len(ops), Operation: opOf(ops[len(ops)-1]), Invariant: c.Invariant, Assertion: c.Assertion}
	}
	return r, nil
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
				why = "its template " + cfg.From + " didn't pass on its own: step " + r.step + " failed: " + r.sig.Message
			case runCaught:
				why = "its template " + cfg.From + " leaves state behind on its own (environment invariant " + r.catches[0].Invariant + "), so its cleanup doesn't return the state its steps change"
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
	var found []*seqFound
	nexts := map[int64]int{}
	for _, seed := range c.Seeds {
		next := 0
		for ei, en := range entries {
			n := share(total, len(entries), ei)
			if en.rep.Status == SequenceNotRun {
				continue
			}
			sc := SeedCounts{Seed: seed, Requested: n}
			g := newGen(seed, "sequence "+en.cfg.ID)
			en.targets = map[string][]func(*gen) value{}
			var batch []seqRun
			var drawnDiscarded, drawnNotRun int
			flush := func() {
				began := time.Now()
				rs, cs := e.runSequenceBatch(ctx, en, batch)
				passed, failed, discarded, notRun := 0, 0, drawnDiscarded, drawnNotRun
				for i, b := range batch {
					r, catch := rs[i], cs[i]
					switch {
					case catch != nil:
						failed++
						found = e.seqCaught(found, en, seed, b.id, b.ops, *catch)
					case r.status == runHeld:
						passed++
					case r.status == runNotRun:
						notRun++
						if en.rep.Reason == "" {
							en.rep.Reason = r.reason
						}
					default:
						discarded++
						en.rep.Discards = append(en.rep.Discards, Discard{Case: b.id, Reason: r.reason})
					}
				}
				sc.Passed += passed
				sc.Failed += failed
				sc.Executed += passed + failed
				sc.Discarded += discarded
				sc.NotRun += notRun
				e.note("seed %d sequence %s: %s: %d passed, %d failed, %d discarded, %d not run (%.1fs)", seed, en.cfg.ID, plural.Count(passed+failed+discarded+notRun, "sequence"), passed, failed, discarded, notRun, time.Since(began).Seconds())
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
				ops, bad := en.generate(g, true)
				key := strings.Join(ops, "\x00")
				if en.seen[key] {
					ops, bad = en.generate(g, false)
					key = strings.Join(ops, "\x00")
				}
				next++
				id := fmt.Sprintf("seq-%d-%d", seed, next)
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
			en.rep.Seeds = append(en.rep.Seeds, sc)
		}
		nexts[seed] = next
	}
	for i := 0; i < len(found); i++ {
		found = e.shrinkSequence(ctx, found, i, nexts)
	}
	for _, en := range entries {
		for _, sc := range en.rep.Seeds {
			en.rep.add(sc.Counts)
		}
		e.out.Sequences = append(e.out.Sequences, *en.rep)
	}
}

func (e *engine) seqCaught(list []*seqFound, en *seqEntry, seed int64, id string, ops []string, c SequenceCatch) []*seqFound {
	for _, fd := range list {
		if fd.en == en && e.out.SequenceCounterexamples[fd.at].Catch.same(c) {
			ce := &e.out.SequenceCounterexamples[fd.at]
			if c.Step >= len(ce.Shrunk) {
				ce.Also = append(ce.Also, id)
				return list
			}
			ce.Also = append(ce.Also, ce.Case)
			ce.Seed, ce.Case, ce.Catch, ce.Original, ce.Shrunk = seed, id, c, slices.Clone(ops), slices.Clone(ops[:c.Step])
			fd.ops = ops
			return list
		}
	}
	e.out.SequenceCounterexamples = append(e.out.SequenceCounterexamples, SequenceCounterexample{Sequence: en.cfg.ID, From: en.cfg.From, Specification: en.ref.path,
		Seed: seed, Case: id, Catch: c, Original: slices.Clone(ops), Shrunk: slices.Clone(ops[:c.Step])})
	return append(list, &seqFound{en: en, ops: ops, at: len(e.out.SequenceCounterexamples) - 1})
}

func (e *engine) shrinkSequence(ctx context.Context, list []*seqFound, at int, nexts map[int64]int) []*seqFound {
	fd := list[at]
	ce := e.out.SequenceCounterexamples[fd.at]
	cur, s := e.shrinkSteps(ctx, fd, ce, func(cand []string, c SequenceCatch) {
		list = e.seqFoundShrinking(list, fd, cand, c, nexts)
	})
	at2 := &e.out.SequenceCounterexamples[fd.at]
	at2.Shrunk, at2.Shrink = cur, s
	e.note("shrank sequence %s %s: %s after %s", ce.Sequence, ce.Case, s.Result, plural.Count(s.Attempts, "run"))
	return list
}

func (e *engine) seqFoundShrinking(list []*seqFound, from *seqFound, cand []string, c SequenceCatch, nexts map[int64]int) []*seqFound {
	for _, fd := range list {
		if fd.en == from.en && e.out.SequenceCounterexamples[fd.at].Catch.same(c) {
			return list
		}
	}
	src := e.out.SequenceCounterexamples[from.at]
	nexts[src.Seed]++
	id := fmt.Sprintf("seq-%d-%d", src.Seed, nexts[src.Seed])
	list = e.seqCaught(list, from.en, src.Seed, id, cand, c)
	e.out.SequenceCounterexamples[list[len(list)-1].at].FoundShrinking = src.Case
	e.note("shrinking sequence %s %s found another failure: %s", src.Sequence, src.Case, id)
	return list
}

func seqOutcome(c *SequenceCatch) string {
	if c == nil {
		return "passed or didn't run to a result"
	}
	return "failed another way: " + c.Assertion.Message
}

func (e *engine) shrinkSteps(ctx context.Context, fd *seqFound, ce SequenceCounterexample, other func([]string, SequenceCatch)) ([]string, Shrink) {
	budget := *e.p.Campaign.Budget.Shrink
	cur := slices.Clone(ce.Shrunk)
	tried := map[string]bool{strings.Join(cur, "\x00"): true}
	s := Shrink{Result: ShrinkMinimal}
	if ce.Catch.Kind == CatchInvariant {
		s.Result, s.Reason = ShrinkStopped, "the catch left state behind, so no later run can be judged; it is the shortest prefix of the sequence that fails"
		return cur, s
	}
	again := func(ops []string) *SequenceCatch {
		s.Attempts++
		_, c := e.runSequence(ctx, fd.en, ce.Case, ops, false)
		return c
	}
	confirm := budget > 0
	if confirm && e.haltReason(ctx) == "" {
		if c := again(cur); (c == nil || !c.same(ce.Catch)) && e.haltReason(ctx) == "" {
			s.Result, s.Reason = ShrinkFlaky, "run again before shrinking, its steps "+seqOutcome(c)+", so they weren't shrunk"
			return cur, s
		}
	}
	loop := budget
	if confirm {
		loop = max(0, budget-confirmRuns)
	}
	e.shrinkLoop(ctx, fd, ce, &cur, &s, tried, loop, other)
	for range confirmRuns {
		if !confirm || slices.Equal(cur, ce.Shrunk) || s.Result != ShrinkMinimal && s.Result != ShrinkBudgetSpent || e.haltReason(ctx) != "" {
			break
		}
		if c := again(cur); (c == nil || !c.same(ce.Catch)) && e.haltReason(ctx) == "" {
			s.Result, s.Reason = ShrinkFlaky, "run again after shrinking, the shrunk steps "+seqOutcome(c)+", so the steps up to the catch, which failed twice, are kept"
			cur = slices.Clone(ce.Shrunk)
		}
	}
	return cur, s
}

func (e *engine) shrinkLoop(ctx context.Context, fd *seqFound, ce SequenceCounterexample, curp *[]string, sp *Shrink, tried map[string]bool, budget int, other func([]string, SequenceCatch)) {
	cur, s := *curp, sp
	defer func() { *curp = cur }()
	try := func(cand []string) (keep, stop bool) {
		key := strings.Join(cand, "\x00")
		if len(cand) == 0 || tried[key] || fd.en.check(cand) != "" {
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
		_, c := e.runSequence(ctx, fd.en, ce.Case, cand, false)
		if c != nil && c.same(ce.Catch) {
			cur = slices.Clone(cand[:c.Step])
			return true, false
		}
		if c != nil && c.Kind == CatchStep {
			other(cand[:c.Step], *c)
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
			kept, stop, err := e.shrinkArguments(fd.en, cur, try)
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
