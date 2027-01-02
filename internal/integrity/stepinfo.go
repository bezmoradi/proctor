package integrity

import (
	"context"
	"fmt"
	"iter"
	"maps"
	"reflect"
	"regexp"
	"regexp/syntax"
	"slices"
	"strings"

	"github.com/bezmoradi/proctor/protocol/refs"
	"proctor/internal/expr"
	"proctor/internal/model"
)

const (
	kindAct     = "act"
	kindObserve = "observe"
	kindCompute = "compute"
)

type described struct {
	at       stepAt
	expects  *expectation
	info     model.StepInfo
	known    bool
	fired    map[string]bool
	notFired map[string]string
	runScope bool
	order    int
	opener   *model.Step
	openedAt int
	started  bool
	unsure   bool
	changes  []described
}

func (d described) eachChange() []described {
	if len(d.changes) == 0 {
		return []described{d}
	}
	return d.changes
}

func eachChange(in model.StepInfo) []model.StepInfo {
	if len(in.Changes) == 0 {
		return []model.StepInfo{in}
	}
	out := make([]model.StepInfo, len(in.Changes))
	for i, ch := range in.Changes {
		out[i] = in
		out[i].Changes = nil
		out[i].Destructive, out[i].FixedTarget, out[i].Targets, out[i].ExactTargets = ch.Destructive, ch.FixedTarget, ch.Targets, ch.ExactTargets
	}
	return out
}

func (d described) acts() bool { return d.known && d.info.Kind == kindAct }

func (d described) computes() bool { return d.known && d.info.Kind == kindCompute }

func (d described) fixedTarget() bool {
	return d.info.FixedTarget || len(d.info.ExactTargets) > 0 && !d.runScope
}

func (d described) observes() bool {
	return d.known && d.info.Kind == kindObserve && d.at.step.Expect.Count() > 0
}

func (r *Report) ApplyStepInfo(ctx context.Context, info map[model.StepRef]model.StepInfo, entries map[string][]model.PolicyEntry) error {
	c := r.Config
	if c == nil {
		return nil
	}
	r.noteFiles(info)
	checked := map[model.StepRef]bool{}
	used := map[string]map[string]bool{}
	relUsed := map[relationKey]bool{}
	var seen reportedTargets
	for _, sf := range r.Specs {
		tables := map[string][]described{}
		rowDs := map[string][][]described{}
		teardowns := map[string]tableTeardown{}
		labels := map[string]string{}
		var order []string
		shared := sharedRefs(sf.Spec)
		for i := range sf.Spec.Scenarios {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			markDirectUses(sf.Path, &sf.Spec.Scenarios[i], info, c, used)
			if shared[i] {
				continue
			}
			sc := &sf.Spec.Scenarios[i]
			ds := r.describe(sf.Path, sc, info, c)
			for _, d := range ds {
				driver, _, _ := model.SplitDo(d.at.step.Do)
				seen.note(c.PolicyGroup(driver), d)
			}
			markShowsUses(ds, c, used, true)
			where := scenarioWhere(sc)
			r.checkStateChecks(sf.Path, where, ds, c, relUsed)
			r.checkRepeatedPuts(sf.Path, ds, c, sc.Case != nil)
			markCheckedSetup(ds, c, checked)
			if sc.Case == nil {
				r.checkRunScoped(sf.Path, where, ds, c, false, nil, relUsed)
				continue
			}
			t := sc.Case.Key
			first := false
			if _, ok := tables[t]; !ok {
				order = append(order, t)
				labels[t] = sc.Case.Label()
				first = true
			}
			var td []described
			for _, d := range ds {
				switch {
				case d.at.teardown:
					td = append(td, d)
				case first || !d.at.setup:
					tables[t] = append(tables[t], d)
				}
			}
			rowDs[t] = append(rowDs[t], ds)
			if _, known := teardowns[sc.Case.GroupKey]; len(td) > 0 && (!known || !sf.LeftOut[sc.ID]) {
				teardowns[sc.Case.GroupKey] = tableTeardown{table: t, ds: td}
			}
		}
		for _, g := range slices.Sorted(maps.Keys(teardowns)) {
			td := teardowns[g]
			tables[td.table] = append(tables[td.table], td.ds...)
		}
		for _, t := range order {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			r.checkCleanupUndoesSetup(ctx, sf.Path, "table "+labels[t], sf.Spec, rowDs[t], c)
			mark := len(r.Findings)
			r.checkRunScoped(sf.Path, "table "+labels[t], tables[t], c, true, sf.LeftOut, relUsed)
			markShowsUses(tables[t], c, used, false)
			seen := map[Finding]bool{}
			kept := r.Findings[:mark]
			for _, f := range r.Findings[mark:] {
				if !seen[f] {
					seen[f] = true
					kept = append(kept, f)
				}
			}
			r.Findings = kept
		}
	}
	r.applyInvariantInfo(c, info, used)
	r.applyFixtureInfo(c, info, used)
	r.checkFactFeatures(c, info)
	if r.Subset || r.Incomplete() {
		return ctx.Err()
	}
	r.checkSetupExercised(checked)
	r.checkFixturesExercised(c, info)
	r.checkEntriesUsed(entries, used, c)
	r.checkRelationsUsed(c, seen, relUsed)
	return ctx.Err()
}

func (r *Report) noteFiles(info map[model.StepRef]model.StepInfo) {
	if r.Hashes == nil {
		return
	}
	for _, in := range info {
		for _, f := range in.Files {
			r.Hashes[f.Path] = f.SHA256
		}
	}
}

func (r *Report) ApplyNotAsked(files map[model.StepRef]model.StepInfo) {
	r.noteFiles(files)
	for _, sf := range r.NotAsked {
		for i := range sf.Spec.Scenarios {
			for _, at := range stepsOf(sf.Path, &sf.Spec.Scenarios[i]) {
				if at.quiet {
					continue
				}
				for _, pr := range files[at.ref].Problems {
					r.addShared(Invalid, pr.Rule, sf.Path, fmt.Sprintf("%s (%s): %s", at.label, at.step.ID, pr.Path), pr.Message)
				}
			}
		}
	}
}

type tableTeardown struct {
	table string
	ds    []described
}

func (r *Report) checkCleanupUndoesSetup(ctx context.Context, p, where string, spec *model.Spec, rows [][]described, c *model.Config) {
	if len(rows) == 0 || len(rows[0]) == 0 {
		return
	}
	group := rows[0][0].at.ref.Scenario
	n := 0
	for i := range spec.Scenarios {
		if sc := &spec.Scenarios[i]; sc.ID == group && sc.Case != nil {
			group = sc.Case.GroupKey
			break
		}
	}
	for i := range spec.Scenarios {
		if sc := &spec.Scenarios[i]; sc.Case != nil && sc.Case.GroupKey == group {
			n++
		}
	}
	if n < 2 {
		return
	}
	first := rows[0]
	setupSaved := map[string]string{}
	rowSaved := map[string]bool{}
	for _, d := range first {
		for name := range d.at.step.Save {
			if d.at.setup {
				setupSaved[name] = d.at.step.ID
			} else {
				rowSaved[name] = true
			}
		}
	}
	type undoing struct {
		at int
		d  described
	}
	var undos []undoing
	for i, step := range first {
		if !step.at.cleanup || step.at.teardown || !step.acts() {
			continue
		}
		for _, d := range step.eachChange() {
			if d.info.Destructive && len(d.info.ExactTargets) > 0 && !targetsRunScoped(d.info.ExactTargets, rowSaved) {
				undos = append(undos, undoing{i, d})
			}
		}
	}
	for _, u := range undos {
		i, d := u.at, u.d
		sameTargets := func(o described) bool { return reflect.DeepEqual(o.info.ExactTargets, d.info.ExactTargets) }
		if slices.ContainsFunc(rows[1:], func(other []described) bool {
			return i >= len(other) || other[i].at.ref.Phase != d.at.ref.Phase || other[i].at.ref.Index != d.at.ref.Index || !slices.ContainsFunc(other[i].eachChange(), sameTargets)
		}) {
			continue
		}
		driver, _, _ := model.SplitDo(d.at.step.Do)
		why := ""
		for _, s := range first {
			if ctx.Err() != nil {
				return
			}
			sDriver, _, _ := model.SplitDo(s.at.step.Do)
			if s.at.setup && s.acts() && c.PolicyGroup(sDriver) == c.PolicyGroup(driver) && (shareTarget(d.info.ExactTargets, s.info.ExactTargets) || shareTarget(d.info.ExactTargets, s.info.Targets)) {
				why = fmt.Sprintf("setup step %s acts on it too", s.at.step.ID)
				break
			}
		}
		if why == "" {
			for _, t := range d.info.ExactTargets {
				names, _ := refs.Names(t)
				for _, name := range names {
					if by, ok := setupSaved[name]; ok && why == "" {
						why = fmt.Sprintf("it is built from ${%s}, which setup step %s saves", name, by)
					}
				}
			}
		}
		if why == "" {
			continue
		}
		r.add(Invalid, "TBL-09", p, "%s cleanup[%d] (%s): runs after every row and acts destructively on %s, the same target in each row, and %s; a table's setup runs once, before its first row, so the first row's cleanup would undo what the later rows rely on. Undo the setup in teardown, which runs once, after the table's last row; or, if the step undoes only what each row made, build its target from ${row.<column>} or a value the row saves",
			where, d.at.ref.Index, d.at.step.ID, writtenTargets(d), why)
	}
}

func shareTarget(a, b []string) bool {
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	named := make(map[string]bool, len(b))
	for _, t := range b {
		named[t] = true
	}
	return slices.ContainsFunc(a, func(t string) bool { return named[t] })
}

func use(used map[string]map[string]bool, group, key string) {
	if used[group] == nil {
		used[group] = map[string]bool{}
	}
	used[group][key] = true
}

func markDirectUses(p string, sc *model.Scenario, info map[model.StepRef]model.StepInfo, c *model.Config, used map[string]map[string]bool) {
	for _, at := range stepsOf(p, sc) {
		driver, _, _ := model.SplitDo(at.step.Do)
		for _, k := range info[at.ref].Uses {
			use(used, c.PolicyGroup(driver), k)
		}
	}
}

func markShowsUses(ds []described, c *model.Config, used map[string]map[string]bool, later bool) {
	for i, act := range ds {
		if !act.acts() {
			continue
		}
		for _, change := range act.eachChange() {
			markShowsUsesOf(ds, i, change, c, used, later)
		}
	}
}

func markShowsUsesOf(ds []described, i int, act described, c *model.Config, used map[string]map[string]bool, later bool) {
	actDriver, _, _ := model.SplitDo(act.at.step.Do)
	guarded := act.info.Destructive && act.fixedTarget()
	checked := later && (!act.at.setup || !act.info.Destructive)
	for j, read := range ds {
		switch {
		case j == i, j > i && (!checked || read.at.setup || read.at.cleanup), j < i && !guarded:
			continue
		}
		readDriver, _, _ := model.SplitDo(read.at.step.Do)
		if !read.observes() || refusedVariant(read.at.step, c) || !read.info.StateCheck || c.PolicyGroup(readDriver) != c.PolicyGroup(actDriver) {
			continue
		}
		for _, a := range act.info.Targets {
			if k, ok := read.info.ShowsEntries[a]; ok {
				use(used, c.PolicyGroup(readDriver), k)
			}
		}
	}
}

func (r *Report) checkEntriesUsed(entries map[string][]model.PolicyEntry, used map[string]map[string]bool, c *model.Config) {
	reported := map[string]map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(entries)) {
		group := c.PolicyGroup(name)
		for _, e := range entries[name] {
			if used[group][e.Key] || reported[group][e.Key] {
				continue
			}
			if reported[group] == nil {
				reported[group] = map[string]bool{}
			}
			reported[group][e.Key] = true
			r.add(Invalid, e.Rule, r.ConfigPath, "drivers.%s.policy: %s: no step of the listed specifications uses this entry, which needs %s; an entry nothing uses declares nothing today and would silently apply to a step added later, so remove it, or add the step it was written for. "+wholeSuite, group, e.Key, e.Use)
		}
	}
}

const wholeSuite = "This check judges the whole suite, every listed specification, even under mutate --only: while the suite grows, remove what no scenario uses yet, or add the scenario that uses it"

func markCheckedSetup(ds []described, c *model.Config, checked map[model.StepRef]bool) {
	for i, d := range ds {
		if d.at.setup && d.computes() {
			checked[d.at.ref] = true
			continue
		}
		if !d.at.setup || !d.acts() {
			continue
		}
		if !slices.ContainsFunc(d.eachChange(), func(ch described) bool { return ch.info.Destructive || !readLater(ch, ds[i+1:], c) }) {
			checked[d.at.ref] = true
		}
	}
}

func readLater(act described, rest []described, c *model.Config) bool {
	driver, _, _ := model.SplitDo(act.at.step.Do)
	return slices.ContainsFunc(rest, func(later described) bool {
		laterDriver, _, _ := model.SplitDo(later.at.step.Do)
		if later.at.setup || later.at.cleanup || c.PolicyGroup(laterDriver) != c.PolicyGroup(driver) {
			return false
		}
		counts, _, _ := stateCheckFor(act, later, c)
		return counts
	})
}

func withPath(p string) bool {
	p = strings.TrimPrefix(p, "$.")
	return p == "with" || strings.HasPrefix(p, "with.") || strings.HasPrefix(p, "with[")
}

func waived(at stepAt, rule string) bool {
	w, has := at.step.Waive[rule]
	return has && waivable[rule] && strings.TrimSpace(w.Reason) != "" && w.Covers(at.ref.Scenario)
}

func (r *Report) describe(p string, sc *model.Scenario, info map[model.StepRef]model.StepInfo, c *model.Config) []described {
	return r.describeSteps(p, sc, stepsOf(p, sc), info, c)
}

func (r *Report) describeSteps(p string, sc *model.Scenario, ats []stepAt, info map[model.StepRef]model.StepInfo, c *model.Config) []described {
	out := make([]described, len(ats))
	saved := map[string]bool{}
	type handle struct {
		driver  string
		targets []string
		order   int
		step    *model.Step
		started bool
	}
	opened := map[string]handle{}
	for k, at := range ats {
		d := described{at: at, expects: &expectation{ex: at.step.Expect}, fired: map[string]bool{}, notFired: map[string]string{}, order: k, openedAt: -1}
		d.unsure = r.unread[at.step]
		r.quietly(at.quiet || r.unread[at.step], func() {
			st := at.step
			where := fmt.Sprintf("%s (%s)", at.label, st.ID)
			driver, _, doOK := model.SplitDo(st.Do)
			in, found := info[at.ref]
			if !found {
				if _, configured := c.Drivers[driver]; doOK && configured {
					r.add(Invalid, "EXE-01", p, "%s: driver %q gave no description of this step; a driver must describe every step it validates, so fix the driver or report it to its author", where, driver)
				}
				return
			}
			for _, pr := range in.Problems {
				rule := strings.TrimSpace(pr.Rule)
				if rule == "" {
					rule = "EXE-01"
				}
				if rule == "EXE-01" && withPath(pr.Path) {
					d.unsure = true
				}
				if rule == "AUTH-06" && acceptedVariant(st, c) {
					continue
				}
				if at.cleanup && (rule == "AUTH-06" && st.Variant != "" || rule == "FIX-03" && in.Kind == kindObserve) {
					continue
				}
				d.fired[rule] = true
				if waived(at, rule) {
					continue
				}
				subject := where
				if pr.Path != "" {
					subject += ": " + pr.Path
				}
				r.addShared(Invalid, rule, p, subject, pr.Message)
			}
			switch in.Kind {
			case kindAct, kindObserve, kindCompute:
				d.info, d.known = in, true
				if h, ok := opened[st.On]; ok && in.UsesHandle && h.driver == driver {
					if len(in.Targets) == 0 {
						d.info.Targets = append([]string(nil), h.targets...)
					}
					d.opener, d.openedAt, d.started = h.step, h.order, h.started
				}
				if in.OpensHandle && st.As != "" {
					opened[st.As] = handle{driver: driver, targets: append([]string(nil), in.Targets...), order: k, step: st, started: in.StartsSource}
				}
				if in.Kind == kindAct && len(in.Shows) > 0 {
					rule := "EXE-01"
					if c.Drivers[driver].Repository() {
						rule = "INT-21"
					}
					r.add(Invalid, rule, p, "%s: driver %s answered shows (%s) for %s, which acts; shows is for a read, naming the targets of acts on its driver that the read shows too, so an act's shows would count for nothing: report those targets in the shows of the read that shows them, or leave shows out", where, driver, strings.Join(in.Shows, ", "), st.Do)
				}
				d.runScope = targetsRunScoped(in.ExactTargets, saved)
				if len(in.Changes) > 0 {
					whole := d
					for _, one := range eachChange(in) {
						ch := whole
						ch.info, ch.runScope = one, targetsRunScoped(one.ExactTargets, saved)
						d.changes = append(d.changes, ch)
					}
				}
				r.checkHandleUse(p, where, st, in)
			case "":
				if len(in.Problems) == 0 {
					r.add(Invalid, "EXE-01", p, "%s: driver %q gave no kind for this step; a step must act, observe or compute, so fix the driver or report it to its author", where, driver)
				}
			default:
				r.add(Invalid, "EXE-01", p, "%s: driver %q described this step as %q; a step must act, observe or compute, so fix the driver or report it to its author", where, driver, in.Kind)
			}
			r.checkDriverTimeout(p, where, st, in, c)
			seenRef := map[string]bool{}
			r.repeating = st.Repeat != nil
			for _, name := range in.Refs {
				if seenRef[name] {
					continue
				}
				seenRef[name] = true
				r.checkRef(p, where+": with", name, saved, c, sc, true)
			}
			r.repeating = false
			if !d.known {
				return
			}
			if in.Kind == kindObserve && st.Retry != nil {
				r.add(Invalid, retryRule, p, "%s: retry is for a cleanup step that acts; a step that observes waits with eventually", where)
			}
			if in.Kind == kindCompute {
				r.checkCompute(p, where, st, at)
				return
			}
			if st.ExpectCount() == 0 {
				if in.Kind == kindAct {
					r.add(Invalid, "EXE-03", p, "%s: this step acts, so it must state at least one expectation", where)
				} else {
					r.add(Invalid, "EXE-03", p, "%s: every step must state at least one expectation", where)
				}
			}
			if in.Kind == kindAct && hasTime(st) && (!at.cleanup || st.Eventually != nil) {
				r.add(Invalid, "TIME-11", p, "%s: eventually, consistently and never are only for steps that observe; this step acts, so remove it and wait with eventually on a later step that reads the result", where)
			}
			if in.Kind == kindObserve && at.cleanup && !hasTime(st) {
				r.add(Invalid, "EXE-14", p, "%s: this step observes without eventually; in cleanup a step acts, or observes with eventually to wait until an act took effect (such as a stop before a delete), since an observation's other expectations are checks of the scenario, which belong in steps, where a mismatch fails it", where)
			}
			if at.cleanup && st.HasUnlessPassed() && in.Kind == kindAct && CleanupNeedsGuard(sc, at.ref.Phase, at.ref.Index, in, true) {
				r.add(Invalid, "EXE-14", p, "%s: this step acts destructively on a fixed target, so it's sent only when every earlier step passed (cleanup_unguarded), and unless_passed skips it exactly then, so it could never be sent; target ${run.id} or a value saved earlier in the scenario instead", where)
			}
		})
		for name := range at.step.Save {
			saved[name] = true
		}
		out[k] = d
	}
	return out
}

func (r *Report) checkCompute(p, where string, st *model.Step, at stepAt) {
	if st.Repeat != nil {
		r.add(Invalid, repeatRule, p, "%s: repeat can't be used on a step that computes; it reads no system, so every repetition would give the same value; remove repeat", where)
	}
	if hasTime(st) {
		r.add(Invalid, "TIME-11", p, "%s: eventually, consistently and never are only for steps that observe; this step computes a value from its arguments and the clock, which reads no system, so there is nothing to wait for; remove it", where)
	}
	if at.cleanup {
		r.add(Invalid, "EXE-14", p, "%s: this step computes a value, which only a later step can use, and cleanup can't save one; compute it in steps or setup and save it there", where)
	}
}

func targetsRunScoped(targets []string, saved map[string]bool) bool {
	for _, t := range targets {
		names, _ := refs.Names(t)
		for _, n := range names {
			if expr.RunScoped(n) || expr.VarName(n) && saved[n] {
				return true
			}
		}
	}
	return false
}

func (r *Report) checkHandleUse(p, where string, st *model.Step, in model.StepInfo) {
	switch {
	case st.As != "" && !in.OpensHandle:
		r.add(Invalid, "HND-05", p, "%s: as %q: operation %s doesn't open a handle, so the step can't name one; remove as", where, st.As, st.Do)
	case st.As == "" && in.OpensHandle && !in.HandleOptional:
		r.add(Invalid, "HND-05", p, "%s: operation %s opens a handle; name it with as, so later steps can use it with on", where, st.Do)
	}
	switch {
	case st.On != "" && !in.UsesHandle:
		r.add(Invalid, "HND-06", p, "%s: on %q: operation %s doesn't use a handle, so the step can't name one; remove on", where, st.On, st.Do)
	case st.On == "" && in.UsesHandle && !in.HandleOptional:
		r.add(Invalid, "HND-06", p, "%s: operation %s works on a handle; name the handle with on, as opened by an earlier step's as", where, st.Do)
	}
}

func acceptedVariant(st *model.Step, c *model.Config) bool {
	return st.Variant != "" && slices.Contains(c.Identities[st.Identity].AcceptedVariants, st.Variant)
}

func refusedVariant(st *model.Step, c *model.Config) bool {
	return st.Variant != "" && !slices.Contains(c.Identities[st.Identity].AcceptedVariants, st.Variant)
}

func stateCheckFor(act, later described, c *model.Config) (bool, string, []relationKey) {
	st := later.at.step
	switch {
	case !later.observes():
		return false, "", nil
	case refusedVariant(st, c):
		return false, fmt.Sprintf("step %s uses the refused credential variant %q", st.ID, st.Variant), nil
	case !later.info.StateCheck:
		return false, fmt.Sprintf("step %s expects an outcome its driver doesn't count as reading state (for http, a status that describes the request or a refusal, such as 400, 401, 403, 405, 415, 422, 429 or 5xx)", st.ID), nil
	case later.info.Accumulates && later.opener != nil && later.openedAt > act.order && !later.started:
		return false, fmt.Sprintf("step %s reads what has arrived on handle %s, which step %s opened after step %s, so it can't see what arrived before; open the handle before the act", st.ID, st.On, later.opener.ID, act.at.step.ID), nil
	}
	actDriver, _, _ := model.SplitDo(act.at.step.Do)
	laterDriver, _, _ := model.SplitDo(st.Do)
	if c.PolicyGroup(actDriver) != c.PolicyGroup(laterDriver) {
		other := fmt.Sprintf("step %s is on driver %s, which isn't driver %s and doesn't share its policy (policy_from)", st.ID, laterDriver, actDriver)
		switch {
		case len(act.info.Targets) == 0:
			return false, fmt.Sprintf("%s, and driver %s reports no target for step %s, so no relation in proctor.yaml can make a read on another driver count for it", other, actDriver, act.at.step.ID), nil
		case len(later.info.Targets) == 0:
			return false, fmt.Sprintf("%s, and it reports no target, so no relation in proctor.yaml can make it count", other), nil
		}
		if uses := relationsFor(act, later, c); len(uses) > 0 {
			return true, "", uses
		}
		return false, fmt.Sprintf("%s; it reads %s, and counts only through a relation in proctor.yaml saying that the act changes what it reads, such as relations: [%s] (declare it only if the code shows it)", other, writtenTargets(later), suggestedRelation(act, later, c)), nil
	}
	switch {
	case len(act.info.Targets) == 0 && len(later.info.Targets) == 0:
		return true, "", nil
	case len(act.info.Targets) == 0:
		return false, fmt.Sprintf("driver %s reports no target for step %s to compare with step %s's %s", actDriver, act.at.step.ID, st.ID, writtenTargets(later)), nil
	case len(later.info.Targets) == 0:
		return false, fmt.Sprintf("step %s reports no target to compare with %s", st.ID, writtenTargets(act)), nil
	}
	if shareTarget(act.info.Targets, later.info.Shows) || nestedTargets(act.info.Targets, later.info.Targets) {
		return true, "", nil
	}
	return false, fmt.Sprintf("step %s reads %s, which isn't %s%s", st.ID, writtenTargets(later), writtenTargets(act), pathKin(act, "it")), nil
}

func pathKin(d described, read string) string {
	for _, t := range d.info.Targets {
		if !strings.HasPrefix(t, "/") {
			return ""
		}
	}
	return fmt.Sprintf(", a path above or below it, or a path its driver's policy says %s shows (shows)", read)
}

func nestedTargets(a, b []string) bool {
	paths, above := make(map[string]bool, len(b)), map[string]bool{}
	for _, t := range b {
		paths[strings.TrimSuffix(t, "/")] = true
		for folder := range foldersOf(t) {
			above[folder] = true
		}
	}
	return shareTarget(a, b) || slices.ContainsFunc(a, func(t string) bool {
		if above[strings.TrimSuffix(t, "/")] {
			return true
		}
		for folder := range foldersOf(t) {
			if paths[folder] {
				return true
			}
		}
		return false
	})
}

func foldersOf(target string) iter.Seq[string] {
	return func(yield func(string) bool) {
		for i := 1; i < len(target); i++ {
			if target[i] == '/' && !yield(target[:i]) {
				return
			}
		}
	}
}

func (r *Report) checkStateChecks(p, where string, ds []described, c *model.Config, relUsed map[relationKey]bool) {
	for i, d := range ds {
		if d.at.setup || d.at.cleanup || !d.known {
			continue
		}
		st := d.at.step
		if !d.acts() {
			d.notFired[StateCheckRule] = "the step doesn't act, so it needs no state check"
			continue
		}
		if d.unsure {
			d.fired[StateCheckRule] = true
			continue
		}
		if d.info.NoStateChange {
			driver, _, _ := model.SplitDo(st.Do)
			d.notFired[StateCheckRule] = fmt.Sprintf("driver %s says %s changes no state, so the step needs no state check", driver, st.Do)
			continue
		}
		for _, ch := range d.eachChange() {
			r.checkStateCheckOf(p, where, ds, i, ch, c, relUsed)
		}
	}
}

func (r *Report) checkStateCheckOf(p, where string, ds []described, i int, d described, c *model.Config, relUsed map[relationKey]bool) {
	st := d.at.step
	checker := ""
	var rejected []string
	undescribed := false
	for j := i + 1; j < len(ds); j++ {
		later := ds[j]
		if later.at.setup || later.at.cleanup {
			continue
		}
		if !later.known {
			undescribed = true
			continue
		}
		counts, why, uses := stateCheckFor(d, later, c)
		for _, u := range uses {
			relUsed[u] = true
		}
		if counts && checker == "" && !tiedToAct(ds, i, d, j) {
			counts, why = false, untiedRead(d, later)
		}
		switch {
		case counts && checker == "":
			checker = later.at.step.ID
		case !counts && checker == "" && why != "":
			rejected = append(rejected, why)
		}
	}
	switch {
	case checker != "":
		d.notFired[StateCheckRule] = fmt.Sprintf("later step %s already checks the state it changed", checker)
		return
	case undescribed:
		d.fired[StateCheckRule] = true
		return
	}
	d.fired[StateCheckRule] = true
	if waived(d.at, StateCheckRule) {
		return
	}
	reads := ""
	if len(d.info.Targets) > 0 {
		reads = fmt.Sprintf(", on the same driver or one sharing its policy (policy_from), that reads %s%s, or on another driver, that reads a target a relation in proctor.yaml says this act shows (relations)", writtenTargets(d), pathKin(d, "the read"))
	}
	if d.at.row {
		r.add(Invalid, StateCheckRule, p, "%s acts, but its row is one step, built from the table's do, so no later step can check the state it changed: give the table steps, with a later step in each row that observes it (see Rows of several steps in the specifications guide)%s%s. Only when no driver can read that state, waive EXE-07 with the reason, which weakens the check",
			stepIn(where, st.ID, d.at.row), reads, notCounted(rejected))
		return
	}
	r.add(Invalid, StateCheckRule, p, "%s acts, but no later step of the scenario checks the state it changed: add a later step that observes it%s%s%s",
		stepIn(where, st.ID, d.at.row), reads, notCounted(rejected), stateCheckNote)
	f := &r.Findings[len(r.Findings)-1]
	f.refused = strings.Join(rejected, "\x00")
	f.subject = stepIn(where, st.ID, d.at.row)
	f.detail = fmt.Sprintf("a step acts, but no later step of its scenario checks the state it changed: add a later step that observes it%s", reads)
}

func guardFor(act, earlier described, accepted bool, c *model.Config) (bool, string, []relationKey) {
	st := earlier.at.step
	actDriver, _, _ := model.SplitDo(act.at.step.Do)
	earlierDriver, _, _ := model.SplitDo(st.Do)
	sameGroup := c.PolicyGroup(actDriver) == c.PolicyGroup(earlierDriver)
	switch {
	case earlier.acts():
		related := sameGroup && slices.ContainsFunc(earlier.eachChange(), func(ch described) bool {
			return ch.info.Destructive && shareTarget(act.info.ExactTargets, ch.info.ExactTargets)
		})
		if related && !accepted && waived(earlier.at, "EXE-09") {
			name := st.ID
			if earlier.at.ref.Scenario != act.at.ref.Scenario {
				name = fmt.Sprintf("%s (row %s)", st.ID, earlier.at.ref.Scenario)
			}
			return false, fmt.Sprintf("step %s acts on the same target, but EXE-09 accepted it only through its waiver, and a waived act guards nothing (guard this step, or waive EXE-09 here too, with its own reason, which weakens the check)", name), nil
		}
		return accepted && related, "", nil
	case !earlier.observes():
		return false, "", nil
	case refusedVariant(st, c):
		return false, fmt.Sprintf("step %s uses the refused credential variant %q", st.ID, st.Variant), nil
	case !earlier.info.StateCheck:
		return false, fmt.Sprintf("step %s expects an outcome its driver doesn't count as reading state (for http, a status that describes the request or a refusal, such as 400, 401, 403, 405, 415, 422, 429 or 5xx)", st.ID), nil
	case !sameGroup:
		return guardAcross(act, earlier, c)
	case len(act.info.Targets) == 0:
		return false, fmt.Sprintf("driver %s reports no target for step %s to compare with", actDriver, act.at.step.ID), nil
	case len(earlier.info.Targets) == 0:
		return false, fmt.Sprintf("step %s reports no target to compare with %s", st.ID, writtenTargets(act)), nil
	}
	if shareTarget(act.info.Targets, earlier.info.Shows) {
		return true, "", nil
	}
	switch {
	case len(act.info.ExactTargets) == 0:
		return false, "", nil
	case len(earlier.info.ExactTargets) == 0:
		return false, fmt.Sprintf("step %s reads %s, but driver %s reports no exact_targets for it, so it doesn't show that it reads %s as written", st.ID, writtenTargets(earlier), earlierDriver, writtenTargets(act)), nil
	}
	if nestedTargets(act.info.ExactTargets, earlier.info.ExactTargets) {
		return true, "", nil
	}
	return false, fmt.Sprintf("step %s reads %s, which isn't %s as written, a path above or below it, or a path its driver's policy says it shows (shows)", st.ID, writtenTargets(earlier), writtenTargets(act)), nil
}

func guardAcross(act, earlier described, c *model.Config) (bool, string, []relationKey) {
	st := earlier.at.step
	actDriver, _, _ := model.SplitDo(act.at.step.Do)
	earlierDriver, _, _ := model.SplitDo(st.Do)
	other := fmt.Sprintf("step %s is on driver %s, which isn't driver %s and doesn't share its policy (policy_from)", st.ID, earlierDriver, actDriver)
	switch {
	case len(act.info.ExactTargets) == 0:
		return false, other, nil
	case len(earlier.info.Targets) == 0:
		return false, fmt.Sprintf("%s, and it reports no target, so no relation in proctor.yaml can make it a guard", other), nil
	}
	if uses := guardRelations(act, earlier, c); len(uses) > 0 {
		return true, "", uses
	}
	rel := model.Relation{Act: model.RelationEnd{Driver: c.PolicyGroup(actDriver), Target: brief(guardTargets(act)[0], briefTarget)}}
	suggested := rel.Entry(model.RelationEnd{Driver: c.PolicyGroup(earlierDriver), Target: earlier.info.Targets[0]})
	return false, fmt.Sprintf("%s; it reads %s, and guards only through a relation in proctor.yaml whose act names the target this step acts on as written, %s, and whose shows names what the read reports, such as relations: [%s] (declare it only if both reach the same thing)", other, writtenTargets(earlier), listed(guardTargets(act)), suggested), nil
}

func guardTargets(act described) []string {
	out := make([]string, 0, len(act.info.ExactTargets))
	for _, t := range act.info.ExactTargets {
		out = append(out, refs.Template(t, "{}"))
	}
	return out
}

func guardRelations(act, earlier described, c *model.Config) []relationKey {
	actDriver, _, _ := model.SplitDo(act.at.step.Do)
	earlierDriver, _, _ := model.SplitDo(earlier.at.step.Do)
	actGroup, earlierGroup := c.PolicyGroup(actDriver), c.PolicyGroup(earlierDriver)
	exact := guardTargets(act)
	var out []relationKey
	for i, rel := range c.Relations {
		if c.PolicyGroup(rel.Act.Driver) != actGroup || !anyTarget(exact, refs.Literal(rel.Act.Target), false) {
			continue
		}
		for j, sh := range rel.Shows {
			if c.PolicyGroup(sh.Driver) == earlierGroup && anyTarget(earlier.info.Targets, refs.Literal(sh.Target), false) {
				out = append(out, relationKey{i, j})
			}
		}
	}
	return out
}

func writtenTargets(d described) string {
	if len(d.info.ExactTargets) == 0 {
		return listed(d.info.Targets)
	}
	return listed(d.info.ExactTargets)
}

const (
	briefTarget  = 160
	targetsShown = 10
)

func listed(targets []string) string {
	shown := make([]string, 0, targetsShown)
	for _, t := range targets[:min(len(targets), targetsShown)] {
		shown = append(shown, brief(t, briefTarget))
	}
	out := strings.Join(shown, ", ")
	if more := len(targets) - len(shown); more > 0 {
		out += fmt.Sprintf(" and %d more", more)
	}
	return out
}

func brief(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := 0
	for i := range s {
		if i > n {
			break
		}
		cut = i
	}
	return s[:cut] + "..."
}

type writtenWaiver struct {
	phase string
	index int
	rule  string
}

func (r *Report) checkRunScoped(p, where string, ds []described, c *model.Config, table bool, leftOut map[string]bool, relUsed map[relationKey]bool) {
	runs := func(d described) bool { return d.at.setup || !leftOut[d.at.ref.Scenario] }
	accepted := make([]bool, len(ds))
	rows := map[string]bool{}
	for _, d := range ds {
		if table && !d.at.setup {
			rows[d.at.ref.Scenario] = true
		}
	}
	checkedRows := map[writtenWaiver]bool{}
	notFiring := map[writtenWaiver][]string{}
	var plain []writtenWaiver
	for i, d := range ds {
		if !d.known {
			continue
		}
		st := d.at.step
		name := stepIn(where, st.ID, false)
		switch {
		case table && d.at.row:
			name = fmt.Sprintf("%s case %s", where, d.at.ref.Scenario)
		case table && d.at.ref.Phase == phaseSteps:
			name = fmt.Sprintf("%s case %s step %s", where, d.at.ref.Scenario, st.ID)
		case table && !d.at.setup && !d.at.teardown:
			name = fmt.Sprintf("%s (row %s)", name, d.at.ref.Scenario)
		}
		fired := map[string]bool{}
		for rule := range d.fired {
			fired[rule] = true
		}
		var msgs []string
		if d.acts() {
			for _, v := range dataLeaves(st.With, d.info.Data) {
				if v == "" || len(d.info.Data) == 0 && namesFile(d.info.Files, st.With, v) || refersToRunScoped(v) || refersToSaved(v) {
					continue
				}
				for _, later := range ds[i+1:] {
					if later.computes() || !later.expects.asserts(v, false) || readsRunScoped(later) {
						continue
					}
					fired["FIX-05"] = true
					if observedBefore(ds, i, later, v) {
						continue
					}
					inputs := stepWord(later.at) + "'s inputs"
					if later.opener != nil {
						inputs += fmt.Sprintf(" (with those of step %s, which opened its handle)", later.opener.ID)
					}
					expects := "expects it"
					if sites := later.expects.sitesOf(v); len(sites) > 0 && !slices.ContainsFunc(sites, func(s site) bool { return s.holds(v) }) {
						expects = "expects only part of it (" + sites[0].fragment() + ")"
					}
					msgs = append(msgs, fmt.Sprintf("%s sends %q and %s %s, but neither the value nor %s hold ${run.id}, a ${uuid.<label>} or a saved value, so data from an earlier run could match (use ${run.id} or a ${uuid.<label>} in the value, in %s, such as the name of what it reads, or in what %s expects beside the value: another key of the same claim, a filter on its path, or an equal on a field beside it in the object that holds it, not in an object nested inside that one; or, before %s, add a step that does the same %s with the same inputs as %s and expects each path where %s expects it to hold something else: equal with another literal, absent, none, or an empty list; or waive FIX-05 on %s, which sends the value, with the reason it can't vary, which weakens the check)", name, v, stepWord(later.at), expects, inputs, inputs, stepWord(later.at), stepWord(d.at), later.at.step.Do, stepWord(later.at), stepWord(later.at), stepWord(d.at)))
				}
			}
		}
		type unguarded struct {
			change  described
			reasons []string
		}
		var bare []unguarded
		var guards [][]model.StepRef
		for _, ch := range d.eachChange() {
			if !ch.acts() || !ch.info.Destructive || !ch.fixedTarget() {
				continue
			}
			guardless := true
			var guardRefs []model.StepRef
			var idle, reasons []string
			direct := false
			for j, earlier := range ds[:i] {
				counts, why, uses := guardFor(ch, earlier, accepted[j], c)
				for _, u := range uses {
					relUsed[u] = true
				}
				if counts {
					guardless = false
					direct = direct || len(uses) == 0
					if runs(d) && !runs(earlier) {
						idle = append(idle, fmt.Sprintf("%s of row %s", stepWord(earlier.at), earlier.at.ref.Scenario))
						continue
					}
					guardRefs = append(guardRefs, earlier.at.ref)
					if direct && !d.at.cleanup {
						break
					}
					continue
				}
				if why != "" {
					reasons = append(reasons, why)
				}
			}
			if !guardless && !direct && !slices.Contains(r.guardUses, name) {
				r.guardUses = append(r.guardUses, name)
			}
			if len(guardRefs) == 0 && len(idle) > 0 {
				r.add(Invalid, "EXE-09", p, "%s acts destructively on a fixed target (%s %s) that only %s guards, and that row doesn't run before it here, because it isn't selected or split: scenarios runs it apart; select the row too, or the whole table", name, st.Do, writtenTargets(ch), strings.Join(idle, " or "))
			}
			if d.at.cleanup && runs(d) && len(guardRefs) > 0 {
				guards = append(guards, guardRefs)
			}
			if guardless {
				fired["EXE-09"] = true
				bare = append(bare, unguarded{ch, reasons})
			}
			accepted[i] = len(bare) == 0
		}
		if len(guards) > 0 {
			if r.CleanupGuards == nil {
				r.CleanupGuards = map[model.StepRef][][]model.StepRef{}
			}
			r.CleanupGuards[d.at.ref] = guards
		}
		for _, rule := range slices.Sorted(maps.Keys(st.Waive)) {
			if rule == StateCheckRule && (d.at.setup || d.at.cleanup) {
				continue
			}
			w := writtenWaiver{phase: d.at.ref.Phase, index: d.at.ref.Index, rule: rule}
			if table && !d.at.setup && !d.at.teardown && !st.Waive[rule].Listed && !fired[rule] && waivable[rule] && strings.TrimSpace(st.Waive[rule].Reason) != "" {
				if _, seen := notFiring[w]; !seen {
					plain = append(plain, w)
				}
				notFiring[w] = append(notFiring[w], d.at.ref.Scenario)
				continue
			}
			r.checkWaiverUse(p, where, name, d, rule, fired[rule], table, rows, checkedRows)
		}
		if !waived(d.at, "FIX-05") {
			for _, m := range msgs {
				r.add(Invalid, "FIX-05", p, "%s", m)
			}
		}
		if waived(d.at, "EXE-09") {
			continue
		}
		for _, u := range bare {
			notCounted, ch, reasons := "", u.change, u.reasons
			if len(ch.info.ExactTargets) == 0 {
				driver, _, _ := model.SplitDo(st.Do)
				reasons = append([]string{fmt.Sprintf("driver %s reports no exact_targets for this step, so no read can show that it reads the same target as written, and only one whose shows names the target guards it (a driver reports the targets as written, references kept, in exact_targets)", driver)}, reasons...)
			}
			if len(reasons) > 0 {
				notCounted = "; not counted: " + strings.Join(reasons, "; ")
			}
			r.add(Invalid, "EXE-09", p, "%s acts destructively on a fixed target (%s %s), which the scenario didn't create and may hold data that isn't the test's: the target refers to neither ${run.id}, a ${uuid.<label>} nor a value saved earlier in the scenario, and an identity value, a secret or a literal is the same in every scenario and run. Check it first with an earlier step that reads it, with at least one expectation and an outcome its driver counts as reading state (for example that it doesn't exist): on the same driver, or one sharing its policy (policy_from), the same target as written, a path above or below it, or a read whose policy entry shows it (shows); on another driver, a read of a target that a relation in proctor.yaml shows for this target as written (relations); or act on it only after an earlier destructive step on the same target that EXE-09 accepted without a waiver; or use a target with a saved value, ${run.id} or a ${uuid.<label>}; or waive EXE-09 with the reason it's safe, which weakens the check%s",
				name, st.Do, writtenTargets(ch), notCounted)
		}
	}
	for _, w := range plain {
		r.add(Invalid, w.rule, p, "%s: waives %s for every row, but the rule doesn't apply to the step in %d of the table's %d rows (%s); name the rows it covers instead, as { rows: [<case ids>], reason: <text> }, or remove the waiver", tableStep(where, ds, w), w.rule, len(notFiring[w]), len(rows), someRows(notFiring[w]))
	}
}

const rowsShown = 10

func someRows(rows []string) string {
	if len(rows) <= rowsShown {
		return strings.Join(rows, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(rows[:rowsShown], ", "), len(rows)-rowsShown)
}

func stepWord(at stepAt) string {
	if at.row {
		return "case " + at.ref.Scenario
	}
	return "step " + at.step.ID
}

func tableStep(where string, ds []described, w writtenWaiver) string {
	for _, d := range ds {
		if d.at.ref.Phase == w.phase && d.at.ref.Index == w.index {
			return stepIn(where, d.at.step.ID, d.at.row)
		}
	}
	return stepIn(where, "", false)
}

func (r *Report) checkWaiverUse(p, where, name string, d described, rule string, fired, table bool, rows map[string]bool, checkedRows map[writtenWaiver]bool) {
	st := d.at.step
	w := st.Waive[rule]
	if !waivable[rule] || strings.TrimSpace(w.Reason) == "" || w.Listed && (!table || d.at.setup || d.at.teardown) {
		return
	}
	row := d.at.ref.Scenario
	key := writtenWaiver{phase: d.at.ref.Phase, index: d.at.ref.Index, rule: rule}
	if w.Listed && !checkedRows[key] {
		checkedRows[key] = true
		for _, named := range w.Rows {
			if !rows[named] {
				r.add(Invalid, rule, p, "%s: the %s waiver names row %q, which the table doesn't have; name a case id of the table", stepIn(where, st.ID, d.at.row), rule, named)
			}
		}
	}
	switch {
	case !w.Listed && !fired:
		r.add(Invalid, rule, p, "%s: waives %s, but the rule doesn't apply to this step%s; remove the waiver", name, rule, notApplying(d, rule))
	case w.Listed && w.Covers(row) && !fired:
		r.add(Invalid, rule, p, "%s: the %s waiver names row %s, but the rule doesn't apply to the step in that row%s; remove it from rows", name, rule, row, notApplying(d, rule))
	case w.Listed && !w.Covers(row) && fired:
		r.add(Invalid, rule, p, "%s: %s applies to the step in this row, but the waiver's rows don't name it, so it isn't waived here; add the row to rows if the reason holds for it, or change the row", name, rule)
	}
}

func notApplying(d described, rule string) string {
	if why := d.notFired[rule]; why != "" {
		return ": " + why
	}
	return ""
}

func dataLeaves(with any, data []string) []string {
	if len(data) == 0 {
		return stringLeaves(with)
	}
	var out []string
	for _, p := range data {
		path, err := expr.ParsePattern(p)
		if err != nil {
			return stringLeaves(with)
		}
		path.Each(with, func(_ string, v any) { out = append(out, stringLeaves(v)...) })
	}
	return out
}

func namesFile(files map[string]model.FileRef, with any, v string) bool {
	for at := range files {
		path, err := expr.ParsePath(at)
		if err != nil {
			continue
		}
		if s, ok := path.Select(with); ok && s == v {
			return true
		}
	}
	return false
}

func readsRunScoped(d described) bool {
	return hasRunRef(d.at.step.With) || d.opener != nil && hasRunRef(d.opener.With)
}

func runRef(v string) bool {
	return refersToRunScoped(v) || refersToSaved(v)
}

func hasRunRef(v any) bool {
	switch t := v.(type) {
	case string:
		return runRef(t)
	case map[string]any:
		for k, x := range t {
			if runRef(k) || hasRunRef(x) {
				return true
			}
		}
	case []any:
		if slices.ContainsFunc(t, hasRunRef) {
			return true
		}
	}
	return false
}

func canonicalPath(p string) string {
	if q, err := expr.ParseQuery(p); err == nil {
		return q.String()
	}
	return p
}

type runScope []string

func scopeOf(ex *model.Expect) runScope {
	var out runScope
	for _, p := range expectPaths(ex) {
		q, err := expr.ParseQuery(p)
		if err != nil {
			continue
		}
		segs := q.Segments()
		for i, seg := range segs {
			if seg.Filter == nil {
				continue
			}
			for _, c := range seg.Filter.Conds {
				if c.Text && runRef(c.Value.(string)) {
					out = append(out, expr.FromSegments(segs[:i+1]).String())
					break
				}
			}
		}
	}
	for _, p := range slices.Sorted(maps.Keys(ex.Equal)) {
		out.addRecords(canonicalPath(p), ex.Equal[p])
	}
	return out
}

func (sc *runScope) addRecords(p string, x any) {
	switch t := x.(type) {
	case string:
		if !runRef(t) {
			return
		}
		q, err := expr.ParseQuery(p)
		if err != nil {
			return
		}
		segs := q.Segments()
		if n := len(segs); n > 1 && !segs[n-1].IsIndex && segs[n-1].Filter == nil {
			*sc = append(*sc, expr.FromSegments(segs[:n-1]).String())
		}
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(t)) {
			sc.addRecords(expr.Child(p, k), t[k])
		}
	case []any:
		for i, e := range t {
			sc.addRecords(fmt.Sprintf("%s[%d]", p, i), e)
		}
	}
}

func (sc runScope) covers(p string) bool {
	p = canonicalPath(p)
	for _, r := range sc {
		if pathWithin(p, r) {
			return true
		}
	}
	return false
}

func refersToRunScoped(v string) bool {
	names, _ := refs.Names(v)
	return slices.ContainsFunc(names, expr.RunScoped)
}

func refersToSaved(v string) bool {
	names, _ := refs.Names(v)
	return slices.ContainsFunc(names, expr.VarName)
}

func pinningPattern(x any) (*regexp.Regexp, *syntax.Regexp, bool) {
	s, isText := x.(string)
	if !isText || refs.Has(s) {
		return nil, nil, false
	}
	re, err := model.MatchPattern(s)
	if err != nil {
		return nil, nil, false
	}
	parsed, err := syntax.Parse(re.String(), syntax.Perl)
	return re, parsed, err == nil
}

func literalIn(re *syntax.Regexp, v string) bool {
	return someLiteral(re, func(lit string) bool { return strings.Contains(v, lit) }, func(lit string) bool { return strings.Contains(strings.ToLower(v), strings.ToLower(lit)) })
}

func literalHolds(re *syntax.Regexp, v string) bool {
	return someLiteral(re, func(lit string) bool { return strings.Contains(lit, v) }, func(lit string) bool { return strings.Contains(strings.ToLower(lit), strings.ToLower(v)) })
}

func someLiteral(re *syntax.Regexp, exact, folded func(string) bool) bool {
	switch re.Op {
	case syntax.OpLiteral:
		if re.Flags&syntax.FoldCase != 0 {
			return folded(string(re.Rune))
		}
		return exact(string(re.Rune))
	case syntax.OpCapture, syntax.OpPlus:
		return someLiteral(re.Sub[0], exact, folded)
	case syntax.OpRepeat:
		return re.Min > 0 && someLiteral(re.Sub[0], exact, folded)
	case syntax.OpConcat, syntax.OpAlternate:
		for _, sub := range re.Sub {
			if someLiteral(sub, exact, folded) {
				return true
			}
		}
	}
	return false
}

func (s site) holds(v string) bool {
	switch s.kind {
	case siteText:
		return s.text == v
	case sitePattern:
		return literalHolds(s.parsed, v)
	}
	return true
}

func (s site) fragment() string {
	if s.kind == siteText {
		return fmt.Sprintf("contains %q on %s", s.text, s.path)
	}
	return fmt.Sprintf("matches %q on %s", s.text, s.path)
}

type site struct {
	kind    string
	path    string
	text    string
	claim   map[string]any
	pattern *regexp.Regexp
	parsed  *syntax.Regexp
}

const (
	siteValue   = "value"
	siteMember  = "member"
	siteText    = "text"
	siteClaim   = "claim"
	sitePattern = "pattern"
)

type fixedSite struct {
	site
	values []string
	denied bool
}

func (f fixedSite) takes(v string) bool {
	switch f.kind {
	case siteText:
		return strings.Contains(v, f.text)
	case sitePattern:
		return f.pattern.MatchString(v) && literalIn(f.parsed, v)
	}
	return slices.Contains(f.values, v)
}

type expectation struct {
	ex       *model.Expect
	prepared bool
	fixed    []fixedSite
	unplaced []string
}

func (e *expectation) asserts(v string, negative bool) bool {
	e.prepare()
	return slices.ContainsFunc(e.fixed, func(f fixedSite) bool { return (negative || !f.denied) && f.takes(v) }) || !e.placed(v)
}

func (e *expectation) assertsWhole(v string) bool {
	e.prepare()
	return !e.placed(v) || slices.ContainsFunc(e.fixed, func(f fixedSite) bool { return f.takes(v) && f.holds(v) })
}

func (e *expectation) placed(v string) bool {
	e.prepare()
	return !slices.Contains(e.unplaced, v)
}

func (e *expectation) sitesOf(v string) []site {
	e.prepare()
	var out []site
	for _, f := range e.fixed {
		if !f.denied && f.takes(v) {
			out = append(out, f.site)
		}
	}
	return out
}

func (e *expectation) prepare() {
	if e.prepared {
		return
	}
	e.prepared = true
	ex := e.ex
	if ex == nil {
		return
	}
	sc := scopeOf(ex)
	for _, p := range slices.Sorted(maps.Keys(ex.Equal)) {
		e.addValues(canonicalPath(p), ex.Equal[p], sc)
	}
	for _, p := range slices.Sorted(maps.Keys(ex.Unordered)) {
		if at := canonicalPath(p); !sc.covers(at) {
			e.fixed = append(e.fixed, fixedSite{kind: siteMember, path: at, values: stringLeaves(ex.Unordered[p])})
		}
	}
	claim := func(at string, c map[string]any, denied bool) {
		if !hasRunRef(c) {
			e.fixed = append(e.fixed, fixedSite{kind: siteClaim, path: at, claim: c, values: stringLeaves(c), denied: denied})
		}
	}
	claims := func(m map[string]model.Claims[map[string]any], denied bool) {
		for _, p := range slices.Sorted(maps.Keys(m)) {
			at := canonicalPath(p)
			if sc.covers(at) {
				continue
			}
			for _, c := range m[p].All() {
				claim(at, c, denied)
			}
		}
	}
	claims(ex.Any, false)
	claims(ex.None, true)
	for _, p := range slices.Sorted(maps.Keys(ex.Counts)) {
		at := canonicalPath(p)
		if sc.covers(at) {
			continue
		}
		for _, cm := range ex.Counts[p].All() {
			claim(at, cm.Where, false)
		}
	}
	for _, p := range slices.Sorted(maps.Keys(ex.Contains)) {
		at := canonicalPath(p)
		if sc.covers(at) {
			continue
		}
		texts, _, _, _ := model.ContainsTexts(ex.Contains[p])
		for _, t := range texts {
			if t != "" {
				e.fixed = append(e.fixed, fixedSite{kind: siteText, path: at, text: t})
			}
		}
	}
	for _, p := range slices.Sorted(maps.Keys(ex.Matches)) {
		at := canonicalPath(p)
		if sc.covers(at) {
			continue
		}
		if re, parsed, ok := pinningPattern(ex.Matches[p]); ok {
			src, _ := ex.Matches[p].(string)
			e.fixed = append(e.fixed, fixedSite{kind: sitePattern, path: at, pattern: re, parsed: parsed, text: src})
		}
	}
}

func (e *expectation) addValues(p string, x any, sc runScope) {
	if sc.covers(p) {
		return
	}
	switch t := x.(type) {
	case string:
		e.fixed = append(e.fixed, fixedSite{kind: siteValue, path: p, values: []string{t}})
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(t)) {
			sub := expr.Child(p, k)
			if parsed, err := expr.ParseQuery(sub); err != nil || parsed.String() != sub {
				e.unplaced = append(e.unplaced, stringLeaves(t[k])...)
				continue
			}
			e.addValues(sub, t[k], sc)
		}
	case []any:
		for i, el := range t {
			e.addValues(fmt.Sprintf("%s[%d]", p, i), el, sc)
		}
	}
}

func observedBefore(ds []described, act int, later described, v string) bool {
	if refs.Has(v) || later.at.ref.Scenario != ds[act].at.ref.Scenario {
		return false
	}
	sites := later.expects.sitesOf(v)
	if !later.expects.placed(v) || len(sites) == 0 {
		return false
	}
	for _, s := range sites {
		proven := false
		for _, earlier := range ds[:act] {
			if earlier.at.ref.Scenario != ds[act].at.ref.Scenario || !sameRequest(earlier.at.step, later.at.step) || !earlier.observes() || earlier.at.step.Never != nil {
				continue
			}
			if s.ruledOutBy(earlier.at.step.Expect, v) {
				proven = true
				break
			}
		}
		if !proven {
			return false
		}
	}
	return true
}

func sameRequest(a, b *model.Step) bool {
	return a.Do == b.Do && a.On == b.On && reflect.DeepEqual(a.With, b.With)
}

func (s site) ruledOutBy(ex *model.Expect, v string) bool {
	for _, a := range ex.Absent {
		if pathWithin(s.path, canonicalPath(a)) {
			return true
		}
	}
	for _, l := range emptyLists(ex) {
		if s.path == l || throughElement(s.path, l) {
			return true
		}
	}
	for _, a := range slices.Sorted(maps.Keys(ex.Equal)) {
		ca := canonicalPath(a)
		if !pathWithin(s.path, ca) {
			continue
		}
		rel, err := expr.ParseQuery("$" + strings.TrimPrefix(s.path, ca))
		if err != nil || refs.Has(rel.String()) {
			continue
		}
		got, found := rel.Select(ex.Equal[a])
		if found && hasRef(got) {
			continue
		}
		if !found || s.differs(got, v) {
			return true
		}
	}
	if s.kind != siteClaim {
		return false
	}
	for _, n := range slices.Sorted(maps.Keys(ex.None)) {
		if canonicalPath(n) != s.path {
			continue
		}
		for _, c := range ex.None[n].All() {
			if claimWithin(c, s.claim) {
				return true
			}
		}
	}
	for _, n := range slices.Sorted(maps.Keys(ex.Counts)) {
		if canonicalPath(n) != s.path {
			continue
		}
		for _, cm := range ex.Counts[n].All() {
			if cm.Where != nil && zero(cm.Is) && claimWithin(cm.Where, s.claim) {
				return true
			}
		}
	}
	return false
}

func (s site) differs(got any, v string) bool {
	switch s.kind {
	case siteValue:
		t, isText := got.(string)
		return !isText || t != v
	case siteText:
		t, isText := got.(string)
		return !isText || !strings.Contains(t, s.text)
	case sitePattern:
		t, isText := got.(string)
		return !isText || !s.pattern.MatchString(t)
	case siteMember:
		list, isList := got.([]any)
		if !isList {
			return true
		}
		for _, e := range list {
			if slices.Contains(stringLeaves(e), v) {
				return false
			}
		}
		return true
	case siteClaim:
		list, isList := got.([]any)
		if !isList {
			return true
		}
		fixed := map[string]any{}
		for k, x := range s.claim {
			if !hasRef(x) {
				fixed[k] = x
			}
		}
		for _, e := range list {
			if matchesClaim(fixed, e) {
				return false
			}
		}
		return true
	}
	return false
}

func matchesClaim(claim map[string]any, el any) bool {
	for k, want := range claim {
		p, err := expr.ParseRelativeQuery(k)
		if err != nil || refs.Has(k) {
			return true
		}
		got, ok := p.Select(el)
		if !ok || !expr.Equal(want, got) {
			return false
		}
	}
	return true
}

func pathWithin(p, root string) bool {
	return p == root || strings.HasPrefix(p, root+".") || strings.HasPrefix(p, root+"[")
}

func hasRef(v any) bool {
	switch t := v.(type) {
	case string:
		return refs.Has(t)
	case map[string]any:
		for k, x := range t {
			if refs.Has(k) || hasRef(x) {
				return true
			}
		}
	case []any:
		if slices.ContainsFunc(t, hasRef) {
			return true
		}
	}
	return false
}

func zero(v any) bool {
	n, isInt := v.(int)
	return isInt && n == 0
}
