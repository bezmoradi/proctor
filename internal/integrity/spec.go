package integrity

import (
	"encoding/json"
	"fmt"
	"maps"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/bezmoradi/proctor/protocol/duration"
	"github.com/bezmoradi/proctor/protocol/refs"
	"proctor/internal/expr"
	"proctor/internal/model"
)

const (
	phaseSetup    = "setup"
	phaseSteps    = "steps"
	phaseCleanup  = "cleanup"
	phaseTeardown = "teardown"
)

var waivable = map[string]bool{StateCheckRule: true, "FIX-05": true, "HTTP-09": true, "EXE-09": true}

const (
	StateCheckRule  = "EXE-07"
	osRule          = "EXE-18"
	minWaiverReason = 10
)

const defaultEvery = 500 * time.Millisecond

type stepAt struct {
	ref      model.StepRef
	step     *model.Step
	label    string
	setup    bool
	cleanup  bool
	teardown bool
	quiet    bool
	row      bool
}

func rowStep(sc *model.Scenario) bool {
	return sc.Case != nil && !sc.Case.Multi
}

func scenarioWhere(sc *model.Scenario) string {
	if sc.Case != nil {
		return fmt.Sprintf("table %s case %s", sc.Case.Label(), sc.ID)
	}
	return "scenario " + sc.ID
}

func stepIn(where, id string, row bool) string {
	if row {
		return where
	}
	return where + " step " + id
}

func stepsOf(p string, sc *model.Scenario) []stepAt {
	where := scenarioWhere(sc)
	quiet := sc.Case != nil && !sc.Case.First
	out := make([]stepAt, 0, len(sc.Setup)+len(sc.Steps)+len(sc.Cleanup)+len(sc.Teardown))
	for j := range sc.Setup {
		label := fmt.Sprintf("%s setup[%d]", where, j)
		if sc.Case != nil {
			label = fmt.Sprintf("table %s setup[%d]", sc.Case.Group, j)
		}
		out = append(out, stepAt{
			ref:  model.StepRef{Spec: p, Scenario: sc.ID, Phase: phaseSetup, Index: j},
			step: &sc.Setup[j], label: label, setup: true, quiet: quiet,
		})
	}
	for j := range sc.Steps {
		out = append(out, stepAt{
			ref:  model.StepRef{Spec: p, Scenario: sc.ID, Phase: phaseSteps, Index: j},
			step: &sc.Steps[j], label: fmt.Sprintf("%s steps[%d]", where, j), row: rowStep(sc),
		})
	}
	for j := range sc.Cleanup {
		label := fmt.Sprintf("%s cleanup[%d]", where, j)
		if sc.Case != nil && !sc.Case.RowCleanup {
			label = fmt.Sprintf("table %s cleanup[%d]", sc.Case.Label(), j)
		}
		out = append(out, stepAt{
			ref:  model.StepRef{Spec: p, Scenario: sc.ID, Phase: phaseCleanup, Index: j},
			step: &sc.Cleanup[j], label: label, cleanup: true, quiet: sc.Case != nil && !sc.Case.FirstRow && !sc.Case.RowCleanup,
		})
	}
	for j := range sc.Teardown {
		out = append(out, stepAt{
			ref:  model.StepRef{Spec: p, Scenario: sc.ID, Phase: phaseTeardown, Index: j},
			step: &sc.Teardown[j], label: fmt.Sprintf("table %s teardown[%d]", sc.Case.Group, j), cleanup: true, teardown: true, quiet: !sc.Case.Last,
		})
	}
	return out
}

func (r *Report) validateSpec(sf SpecFile, c *model.Config, firstIn map[string]string) {
	p, s := sf.Path, sf.Spec
	if len(s.Scenarios) == 0 && len(s.Tables) == 0 && !r.incomplete[p] {
		r.add(Violation, "INT-04", p, "the specification defines no scenarios; add at least one scenario or table")
	}
	for i := range s.Tables {
		switch id := s.Tables[i].ID; {
		case id == "":
			r.add(Invalid, "INT-02", p, "tables[%d]: id is required; give the table an id, as a scenario has, such as USR-T01, which its cases, reports and --only use", i)
		case !idPattern.MatchString(id):
			r.add(Invalid, "INT-02", p, "tables[%d]: invalid table id %q; a table id, like a scenario id, is a letter or digit followed by up to 127 letters, digits, '.', '_' or '-'", i, id)
		}
	}
	savedIn := map[string]string{}
	for i := range s.Scenarios {
		sc := &s.Scenarios[i]
		for _, list := range [][]model.Step{sc.Setup, sc.Steps, sc.Cleanup} {
			for _, st := range list {
				for name := range st.Save {
					if _, seen := savedIn[name]; !seen {
						savedIn[name] = sc.ID
					}
				}
			}
		}
	}
	r.savedIn[p] = savedIn
	logTables := map[string]bool{}
	logRefTables := map[string]bool{}
	local := map[string]string{}
	for i := range s.Scenarios {
		sc := &s.Scenarios[i]
		laterRow := sc.Case != nil && !sc.Case.FirstRow
		where := fmt.Sprintf("scenarios[%d]", i)
		if sc.Case != nil {
			where = fmt.Sprintf("table %s case", sc.Case.Label())
		}
		firstHere, here := local[sc.ID]
		if !idPattern.MatchString(sc.ID) {
			r.add(Invalid, "INT-02", p, "%s: invalid id %q; an id is a letter or digit, then up to 127 letters, digits, '.', '_' or '-'", where, sc.ID)
		} else if strings.EqualFold(sc.ID, model.FixturesPhase) {
			r.add(Invalid, "INT-02", p, "%s: id %q is the name the fixtures run under, in any letter case, so its ${run.id} and its lines in the report could be the fixtures'; give it another id", where, sc.ID)
		} else if other := firstIn[sc.ID]; here || other != p {
			kind := "scenario"
			if sc.Case != nil {
				kind = "case"
			}
			if here {
				r.add(Invalid, "INT-02", p, "%s: %s id %q is also used by %s in this file; the drivers' descriptions of steps are keyed by file and id, so theirs can't be told apart, and the checks that use them are skipped for every scenario with this id and every table with a case of it until the id is unique", where, kind, sc.ID, firstHere)
			} else {
				r.add(Invalid, "INT-02", p, "%s: %s id %q is also used in %s; give each scenario and case an id of its own", where, kind, sc.ID, other)
			}
		} else {
			r.ScenarioIDs = append(r.ScenarioIDs, sc.ID)
		}
		if !here {
			local[sc.ID] = where
			if sc.Case != nil {
				local[sc.ID] = "table " + sc.Case.Label()
			}
		}
		where = scenarioWhere(sc)
		if strings.TrimSpace(sc.Name) == "" && sc.Case == nil {
			r.add(Invalid, "EXE-01", p, "%s: name is required", where)
		}
		if len(sc.Steps) == 0 {
			r.add(Invalid, "EXE-01", p, "%s: at least one verification step is required", where)
		}
		if sc.OSListed() && !laterRow {
			osWhere := where
			if sc.Case != nil {
				osWhere = "table " + sc.Case.Label()
			}
			if _, err := model.OSValues(&sc.OS); err != nil {
				r.add(Invalid, osRule, p, "%s: %v", osWhere, err)
			}
		}
		if sc.Cleanup != nil && len(sc.Cleanup) == 0 && !laterRow {
			cleanupWhere := where
			if sc.Case != nil {
				cleanupWhere = "table " + sc.Case.Label()
			}
			r.add(Invalid, "EXE-14", p, "%s: cleanup lists no steps; remove it", cleanupWhere)
		}
		switch {
		case sc.Case == nil:
			r.checkExpectLogs(p, where, sc.ExpectLogs, c)
		case !logTables[sc.Case.Key]:
			logTables[sc.Case.Key] = true
			r.checkExpectLogs(p, "table "+sc.Case.Label(), sc.ExpectLogs, c)
		}
		ids := map[string]bool{}
		saved := map[string]bool{}
		hs := handleScope{opened: map[string]string{}, later: map[string]string{}}
		for _, at := range stepsOf(p, sc) {
			if at.step.As != "" {
				if _, seen := hs.later[at.step.As]; !seen {
					hs.later[at.step.As] = at.step.ID
				}
			}
		}
		sent := false
		for _, at := range stepsOf(p, sc) {
			sent = sent || sendsRunID(at.step)
			r.quietly(at.quiet, func() {
				if sent {
					r.checkOwnID(p, at, sc)
				}
				r.validateStep(p, at, sc, c, ids, saved, laterRow && !at.setup && !at.teardown || at.teardown && !sc.Case.Last)
				r.checkHandles(p, at, sc, c, hs)
			})
			for name := range at.step.Save {
				saved[name] = true
			}
		}
		switch {
		case sc.Case == nil:
			r.checkLogRefs(p, where, sc, c, sc.Setup, sc.Steps, sc.Cleanup)
		case !logRefTables[sc.Case.Key]:
			logRefTables[sc.Case.Key] = true
			r.checkLogRefs(p, "table "+sc.Case.Label(), sc, c, sc.Setup)
		}
		if !laterRow {
			r.checkHints(p, sc, c)
		}
		r.checkControlOverlaps(p, sc, c)
		r.checkMinted(p, sc, c)
	}
}

func sharedRefs(s *model.Spec) map[int]bool {
	count := map[string]int{}
	for i := range s.Scenarios {
		count[s.Scenarios[i].ID]++
	}
	tables := map[string]bool{}
	for i := range s.Scenarios {
		if sc := &s.Scenarios[i]; count[sc.ID] > 1 && sc.Case != nil {
			tables[sc.Case.Key] = true
		}
	}
	out := map[int]bool{}
	for i := range s.Scenarios {
		if sc := &s.Scenarios[i]; count[sc.ID] > 1 || sc.Case != nil && tables[sc.Case.Key] {
			out[i] = true
		}
	}
	return out
}

func (r *Report) checkExpectLogs(p, where string, list []model.LogExpectation, c *model.Config) {
	if list == nil {
		return
	}
	if c.AppLogs == nil {
		r.add(Invalid, "EXE-10", p, "%s: expect_logs needs app_logs in proctor.yaml; without it the application's log isn't read, so nothing could be expected", where)
		return
	}
	if len(list) == 0 {
		r.add(Invalid, "EXE-10", p, "%s: expect_logs lists no entries; remove it", where)
		return
	}
	seen := map[string]int{}
	for i, e := range list {
		at := fmt.Sprintf("%s: expect_logs[%d]", where, i)
		if strings.TrimSpace(e.Level) == "" {
			r.add(Invalid, "EXE-10", p, "%s: level is required", at)
		}
		switch {
		case e.Message.Empty():
			r.add(Invalid, "EXE-10", p, "%s: message is required, the exact text of the log line's %s field, or a mapping of keys that field's object holds", at, c.AppLogs.MessageKey())
		case e.Message.Fields != nil && len(e.Message.Fields) == 0:
			r.add(Invalid, "EXE-10", p, "%s: message is an empty mapping; list the keys the log line's %s object must hold, or give its text", at, c.AppLogs.MessageKey())
		case e.Message.Fields != nil && c.AppLogs.FormatName() == model.AppLogFormatLogfmt:
			r.add(Invalid, "EXE-10", p, "%s: message is a mapping, but a logfmt line's %s is text, so no line could match it; give the text", at, c.AppLogs.MessageKey())
		}
		if e.Count != nil && *e.Count < 1 {
			r.add(Invalid, "EXE-10", p, "%s: count must be at least 1, got %d", at, *e.Count)
		}
		if j, dup := seen[e.Key()]; dup {
			r.add(Invalid, "EXE-10", p, "%s: repeats expect_logs[%d] (same level, ignoring case, and message); keep one entry, with count for how many such lines", at, j)
		} else {
			seen[e.Key()] = i
		}
	}
}

func (r *Report) checkLogRefs(p, where string, sc *model.Scenario, c *model.Config, parts ...[]model.Step) {
	saved, secret := map[string]bool{}, map[string]bool{}
	for _, part := range parts {
		for _, st := range part {
			for name, from := range st.Save {
				saved[name] = true
				secret[name] = secret[name] || from.Secret
			}
		}
	}
	for i, e := range sc.ExpectLogs {
		at := fmt.Sprintf("%s: expect_logs[%d] message", where, i)
		names, err := references(e.Message.Value())
		if err != nil {
			r.add(Invalid, "EXE-02", p, "%s: %v", at, err)
			continue
		}
		for _, name := range names {
			switch {
			case sc.Case != nil && strings.HasPrefix(name, "row."):
				r.add(Invalid, "TBL-05", p, "%s: ${%s}: expect_logs is checked once against the whole table's log, not one row's, so it can't use ${row...}", at, name)
			case sc.Case != nil && expr.VarName(name) && !saved[name]:
				r.add(Invalid, "EXE-02", p, "%s: ${%s} isn't saved by the table's setup; expect_logs is checked once for the whole table, so it can use only what the setup saves", at, name)
			case secret[name], expr.IsFixture(name) && c.FixtureSaves()[expr.FixtureName(name)].From.Secret:
				r.add(Invalid, "EXE-10", p, "%s: ${%s} is saved with secret: true, and a log line that holds a secret fails the scenario (secret_in_app_log) whatever expect_logs lists; match the line by text that leaves the secret out", at, name)
			default:
				r.checkRefAt(p, at, name, saved, c, sc, placeOther)
			}
		}
	}
}

func (r *Report) validateStep(p string, at stepAt, sc *model.Scenario, c *model.Config, ids, saved map[string]bool, tableChecked bool) {
	st := at.step
	where := at.label
	if !idPattern.MatchString(st.ID) {
		r.add(Invalid, "INT-02", p, "%s: invalid step id %q; an id is a letter or digit, then up to 127 letters, digits, '.', '_' or '-'", where, st.ID)
	} else if ids[st.ID] {
		r.add(Invalid, "INT-02", p, "%s: duplicate step id %q; give each step an id of its own", where, st.ID)
	}
	ids[st.ID] = true
	where = fmt.Sprintf("%s (%s)", where, st.ID)
	if at.cleanup {
		r.checkCleanupStep(p, where, st)
		r.checkUnlessPassed(p, where, st, sc, at.teardown)
	} else {
		if st.HasUnlessPassed() {
			r.add(Invalid, "EXE-14", p, "%s: unless_passed is only for cleanup steps; it makes a cleanup step run only when the step it names didn't pass", where)
		}
		if st.Retry != nil {
			r.add(Invalid, retryRule, p, "%s: retry is only for cleanup steps; a verification step that meets a busy answer has found what it checks", where)
		}
		if st.ExpectOneOf != nil {
			r.add(Invalid, oneOfRule, p, "%s: expect_one_of is only for cleanup steps; a verification step states the one outcome it checks", where)
		}
	}
	if _, ok := st.Waive[StateCheckRule]; ok && at.setup && !at.cleanup {
		r.add(Invalid, StateCheckRule, p, "%s: the EXE-07 waiver is only for verification steps, since setup steps need no state check; remove it", where)
	}
	switch driver, _, ok := model.SplitDo(st.Do); {
	case strings.TrimSpace(st.Do) == "":
		r.add(Invalid, "EXE-01", p, "%s: do is required (<driver>.<operation>)", where)
	case !ok:
		r.add(Invalid, "EXE-01", p, "%s: do %q must be <driver>.<operation>", where, st.Do)
	default:
		if _, configured := c.Drivers[driver]; !configured {
			r.add(Invalid, "INT-12", p, "%s: do names driver %q, which proctor.yaml doesn't configure; add it under drivers, or name a configured one", where, driver)
		}
	}
	if st.With != nil {
		if err := checkJSONValue(st.With); err != nil {
			r.add(Invalid, "EXE-01", p, "%s: with can't be sent as JSON: %v; quote such a value to send it as text", where, err)
		}
		if at, err := unclosedRef("with", st.With); err != nil {
			r.add(Invalid, "EXE-02", p, "%s: %s: %v", where, at, err)
		}
	}
	r.checkIdentity(p, where, at, c)
	if !at.cleanup || st.Consistently == nil && st.Never == nil {
		r.checkTime(p, where, st, tableChecked)
	}
	if !tableChecked {
		r.checkTimeout(p, where, st, c)
		r.checkWait(p, where, st)
		r.checkRepeat(p, where, at, st)
	}
	var values, negative []any
	r.checkRetryOutcomes(p, where, st)
	for _, o := range outcomes(st) {
		ex := o.ex
		r.checkExpect(p, where+o.at, o.never, o.required, ex)
		other, neg := splitExpectValues(ex)
		values = append(values, other...)
		negative = append(negative, neg...)
		for _, k := range expectKeys(ex) {
			if q, err := expr.ParseQuery(k); err == nil {
				for _, t := range q.FilterTexts() {
					values = append(values, t)
				}
			}
		}
	}
	for _, part := range []struct {
		values []any
		place  refPlace
	}{{values, placeOther}, {negative, placeNegative}} {
		for _, v := range part.values {
			names, err := references(v)
			if err != nil {
				r.add(Invalid, "EXE-02", p, "%s: expect: %v", where, err)
				continue
			}
			r.repeating = st.Repeat != nil
			for _, n := range names {
				r.checkRefAt(p, where+": expect", n, saved, c, sc, part.place)
			}
			r.repeating = false
		}
	}
	r.checkSignatures(p, where, st.With)
	for _, name := range slices.Sorted(maps.Keys(st.Save)) {
		if !expr.VarName(name) {
			r.add(Invalid, "EXE-02", p, "%s: save name %q must be a letter or _ followed by letters, digits or _", where, name)
		} else if saved[name] {
			r.add(Invalid, "EXE-02", p, "%s: %q is already saved by an earlier step; give this value another name", where, name)
		}
		if q, err := expr.ParseQuery(st.Save[name].From); err != nil {
			r.add(Invalid, "EXE-02", p, "%s: save %s: %v", where, name, err)
		} else {
			for _, t := range q.FilterTexts() {
				names, err := refs.Names(t)
				if err != nil {
					r.add(Invalid, "EXE-02", p, "%s: save %s: %v", where, name, err)
					continue
				}
				for _, n := range names {
					r.checkRef(p, where+": save "+name, n, saved, c, sc, false)
				}
			}
		}
		if c := st.Save[name].Capture; c != "" {
			if _, err := model.CapturePattern(c); err != nil {
				r.add(Invalid, "EXE-02", p, "%s: save %s: %v", where, name, err)
			}
		}
	}
	rules := slices.Sorted(maps.Keys(st.Waive))
	if tableChecked {
		rules = nil
	}
	for _, rule := range rules {
		w := st.Waive[rule]
		switch {
		case !waivable[rule]:
			r.add(Invalid, StateCheckRule, p, "%s: waive names %q; only EXE-07, EXE-09, FIX-05 and HTTP-09 can be waived; remove the entry and meet the rule", where, rule)
		case strings.TrimSpace(w.Reason) == "":
			r.add(Invalid, rule, p, "%s: the %s waiver must state a reason: meet the rule and remove the waiver, or, only when the rule truly doesn't matter here, give the reason, which weakens the check", where, rule)
		case utf8.RuneCountInString(strings.TrimSpace(w.Reason)) < minWaiverReason:
			r.add(Invalid, rule, p, "%s: the %s waiver's reason %q is too short; write why the rule doesn't matter here as a sentence of at least %d characters, or meet the rule and remove the waiver", where, rule, strings.TrimSpace(w.Reason), minWaiverReason)
		}
		if !w.Listed {
			continue
		}
		named := map[string]bool{}
		switch {
		case sc.Case == nil || at.setup || at.teardown:
			r.add(Invalid, rule, p, "%s: the %s waiver names rows, which only a table's row steps and cleanup have; write the reason alone", where, rule)
		case len(w.Rows) == 0:
			r.add(Invalid, rule, p, "%s: the %s waiver's rows is empty; name the rows it covers, or write the reason alone if it covers every row", where, rule)
		default:
			for _, row := range w.Rows {
				if named[row] {
					r.add(Invalid, rule, p, "%s: the %s waiver names row %q twice; name it once", where, rule, row)
				}
				named[row] = true
			}
		}
	}
}

type handleScope struct {
	opened map[string]string
	later  map[string]string
}

func (r *Report) checkHandles(p string, at stepAt, sc *model.Scenario, c *model.Config, hs handleScope) {
	st := at.step
	used := c.HandlesOf(st)
	if st.As == "" && len(used) == 0 {
		return
	}
	where := fmt.Sprintf("%s (%s)", at.label, st.ID)
	driver, _, _ := model.SplitDo(st.Do)
	badName := func(where, key, name string) {
		if !model.HandleName.MatchString(name) {
			r.add(Invalid, "HND-01", p, "%s: %s %q isn't a valid handle name (a lower-case letter, then lower-case letters, digits or _)", where, key, name)
		}
	}
	if st.As != "" {
		badName(where, "as", st.As)
	}
	for _, on := range used {
		badName(on.In(where), "on", on.Name)
	}
	if st.As != "" && len(used) > 0 {
		r.add(Invalid, "HND-04", p, "%s: a step can't have both as and on; it either opens a handle or uses one", where)
	}
	switch {
	case at.teardown:
		r.add(Invalid, "HND-08", p, "%s: teardown can't open or use handles; it runs once, after the table's last row, when every row's handles are closed", where)
	case sc.Case != nil && sc.Case.Multi && at.setup:
		r.add(Invalid, "HND-08", p, "%s: a table's setup can't open or use handles; it runs once, before the first row, and each row's handles are its own", where)
	case sc.Case != nil && !sc.Case.Multi:
		r.add(Invalid, "HND-08", p, "%s: a table's setup and cleanup can't open or use handles, because the table's cases can't use them", where)
	}
	for _, on := range used {
		where := on.In(where)
		d, ok := hs.opened[on.Name]
		switch {
		case ok && d != "" && driver != "" && d != driver:
			r.add(Invalid, "HND-07", p, "%s: on %q names a handle of driver %s, but this step's driver is %s; a handle can only be used by the driver that opened it", where, on.Name, d, driver)
		case ok:
		case hs.later[on.Name] != "" && hs.later[on.Name] != st.ID:
			r.add(Invalid, "HND-03", p, "%s: on %q names a handle that is opened only later, by step %s; open it with as in an earlier step", where, on.Name, hs.later[on.Name])
		default:
			r.add(Invalid, "HND-03", p, "%s: on %q doesn't name a handle opened with as by an earlier step of this scenario; open it with as in an earlier step, or correct the name", where, on.Name)
		}
	}
	if st.As != "" {
		if _, dup := hs.opened[st.As]; dup {
			r.add(Invalid, "HND-02", p, "%s: as %q is already used by an earlier step of this scenario; each handle needs its own name", where, st.As)
		} else {
			hs.opened[st.As] = driver
		}
		if hasTime(st) {
			r.add(Invalid, "HND-09", p, "%s: as can't be used with eventually, consistently or never, because every sample would open another handle", where)
		}
	}
}

func (r *Report) checkIdentitiesDeclared(p, where string, st *model.Step, c *model.Config) {
	for _, id := range c.IdentitiesOf(st) {
		if _, declared := c.Identities[id.Name]; !declared {
			r.add(Invalid, "INT-12", p, "%s: identity %q is not declared in proctor.yaml; declare it under identities, or name a declared one", id.In(where), id.Name)
		}
	}
}

func (r *Report) checkIdentity(p, where string, at stepAt, c *model.Config) {
	st := at.step
	r.checkIdentitiesDeclared(p, where, st, c)
	id, declared := c.Identities[st.Identity]
	if st.Variant == "" {
		return
	}
	switch {
	case st.Identity == "":
		r.add(Invalid, "AUTH-06", p, "%s: variant %q needs an identity; give the step the identity whose credential it varies", where, st.Variant)
	case declared && !slices.Contains(id.Variants, st.Variant) && !slices.Contains(id.AcceptedVariants, st.Variant):
		r.add(Invalid, "AUTH-06", p, "%s: identity %q has no credential variant %q; add it under the identity's variants in proctor.yaml, or name one it has", where, st.Identity, st.Variant)
	}
	switch {
	case at.setup:
		r.add(Invalid, "AUTH-06", p, "%s: a credential variant is for negative tests, not setup; send it in the scenario's own steps", where)
	case at.cleanup:
		r.add(Invalid, "AUTH-06", p, "%s: a credential variant is for negative tests, not cleanup; send it in the scenario's own steps", where)
	}
}

func (r *Report) checkUnlessPassed(p, where string, st *model.Step, sc *model.Scenario, teardown bool) {
	if !st.HasUnlessPassed() {
		return
	}
	name := st.UnlessPassedName()
	if strings.TrimSpace(name) == "" {
		r.add(Invalid, "EXE-14", p, "%s: unless_passed must name a step, as text", where)
		return
	}
	if teardown {
		for _, other := range sc.Setup {
			if other.ID == name {
				return
			}
		}
		r.add(Invalid, "EXE-14", p, "%s: unless_passed %q names no setup step of the table; teardown runs once, after the table's last row, so it can depend only on a setup step", where, name)
		return
	}
	for _, list := range [][]model.Step{sc.Setup, sc.Steps} {
		for _, other := range list {
			if other.ID == name {
				return
			}
		}
	}
	for _, part := range []struct {
		phase string
		steps []model.Step
	}{{"cleanup", sc.Cleanup}, {"teardown", sc.Teardown}} {
		for _, other := range part.steps {
			if other.ID == name {
				r.add(Invalid, "EXE-14", p, "%s: unless_passed %q names a %s step; it must name a setup or verification step, whose result is known when cleanup starts", where, name, part.phase)
				return
			}
		}
	}
	switch {
	case sc.Case != nil && sc.Case.Multi:
		r.add(Invalid, "EXE-14", p, "%s: unless_passed %q names no setup step of the table and none of the row's steps; name one of them", where, name)
		return
	case sc.Case != nil:
		r.add(Invalid, "EXE-14", p, "%s: unless_passed %q names no setup step of the table; name one of them, or case for the row's own step", where, name)
		return
	}
	r.add(Invalid, "EXE-14", p, "%s: unless_passed %q names no setup or verification step of the scenario; name one of them by its id", where, name)
}

func (r *Report) checkCleanupStep(p, where string, st *model.Step) {
	if st.Consistently != nil || st.Never != nil {
		r.add(Invalid, "EXE-14", p, "%s: consistently and never can't be used in cleanup; they check that something holds, which belongs in steps, and cleanup only frees what the scenario made (eventually may wait there for that)", where)
	}
	if len(st.Save) > 0 {
		r.add(Invalid, "EXE-14", p, "%s: save can't be used in cleanup; no step runs after cleanup to use the value, so remove save", where)
	}
	if _, ok := st.Waive[StateCheckRule]; ok {
		r.add(Invalid, "EXE-14", p, "%s: the EXE-07 waiver means nothing in cleanup, since cleanup steps need no state check (EXE-07); remove it", where)
	}
	if st.As != "" {
		r.add(Invalid, "EXE-14", p, "%s: as can't be used in cleanup; a handle opened there could never be used, since nothing runs after cleanup, so remove as", where)
	}
	r.checkRetry(p, where, st)
	r.checkOneOf(p, where, st)
}

func CleanupNeedsGuard(sc *model.Scenario, phase string, i int, in model.StepInfo, known bool) bool {
	if !known {
		return true
	}
	if in.Kind != kindAct || !in.Destructive {
		return false
	}
	st := &sc.Cleanup
	if phase == phaseTeardown {
		st = &sc.Teardown
	}
	if waived(stepAt{ref: model.StepRef{Scenario: sc.ID, Phase: phase, Index: i}, step: &(*st)[i]}, "EXE-09") {
		return false
	}
	saved := map[string]bool{}
	for _, st := range append(append([]model.Step{}, sc.Setup...), sc.Steps...) {
		for name := range st.Save {
			saved[name] = true
		}
	}
	return slices.ContainsFunc(eachChange(in), func(ch model.StepInfo) bool {
		return ch.Destructive && described{info: ch, runScope: targetsRunScoped(ch.ExactTargets, saved)}.fixedTarget()
	})
}

func hasTime(st *model.Step) bool {
	return st.Eventually != nil || st.Consistently != nil || st.Never != nil
}

func (r *Report) checkTimeout(p, where string, st *model.Step, c *model.Config) {
	if st.Timeout == "" {
		return
	}
	d, err := model.ParseDuration(st.Timeout)
	switch {
	case err != nil:
		r.add(Invalid, "TIME-13", p, "%s: timeout: %v", where, err)
	case d > r.limits.maxCall:
		note := ""
		if c.TimeLimits == nil || c.TimeLimits.MaxCall == "" {
			note = ", the default when proctor.yaml doesn't set it"
		}
		r.add(Invalid, "TIME-13", p, "%s: timeout is %s, longer than time_limits.max_call (%s%s); raise max_call in proctor.yaml, where review sees it, or shorten the timeout", where, duration.Format(d), duration.Format(r.limits.maxCall), note)
	}
}

func (r *Report) checkDriverTimeout(p, where string, st *model.Step, in model.StepInfo, c *model.Config) {
	if in.Timeout <= 0 {
		return
	}
	if st.Timeout != "" {
		if d, err := model.ParseDuration(st.Timeout); err == nil && d > in.Timeout {
			r.add(Invalid, "TIME-13", p, "%s: timeout is %s, longer than %s (%s), at which the driver stops the call anyway; shorten the step's timeout, or raise that one in proctor.yaml", where, duration.Format(d), in.TimeoutFrom, duration.Format(in.Timeout))
		}
		return
	}
	limit, err := c.TimeLimits.MaxCallLimit()
	if err != nil || in.Timeout <= limit {
		return
	}
	note := ""
	if c.TimeLimits == nil || c.TimeLimits.MaxCall == "" {
		note = ", the default when proctor.yaml doesn't set it"
	}
	r.add(Invalid, "TIME-13", p, "%s: the step sets no timeout, so its deadline is %s (%s), longer than time_limits.max_call (%s%s); raise max_call in proctor.yaml, where review sees it, or shorten that timeout", where, in.TimeoutFrom, duration.Format(in.Timeout), duration.Format(limit), note)
}

func (r *Report) checkTime(p, where string, st *model.Step, laterRow bool) {
	type construct struct{ name, field, window, every string }
	var used []construct
	if st.Eventually != nil {
		used = append(used, construct{"eventually", "within", st.Eventually.Within, st.Eventually.Every})
	}
	if st.Consistently != nil {
		used = append(used, construct{"consistently", "for", st.Consistently.For, st.Consistently.Every})
	}
	if st.Never != nil {
		used = append(used, construct{"never", "for", st.Never.For, st.Never.Every})
	}
	if len(used) == 0 {
		return
	}
	if len(used) > 1 {
		if !laterRow {
			r.add(Invalid, "EXE-01", p, "%s: a step can use only one of eventually, consistently and never", where)
		}
		return
	}
	t := used[0]
	if st.ExpectCount() == 0 {
		r.add(Invalid, "EXE-03", p, "%s: %s needs expect with at least one expectation to sample", where, t.name)
	}
	if t.name != "eventually" && len(st.Save) > 0 {
		r.add(Invalid, "TIME-11", p, "%s: save can't be used with %s; only eventually saves, from its passing sample", where, t.name)
	}
	if laterRow {
		return
	}
	r.checkWindow(p, where, t.name, t.field, t.window, t.every)
}

func (r *Report) checkWindow(p, where, name, field, windowText, everyText string) {
	t := struct{ name, field, window, every string }{name, field, windowText, everyText}
	window, werr := model.ParseDuration(t.window)
	if t.window == "" {
		r.add(Invalid, "TIME-07", p, "%s: %s.%s is required", where, t.name, t.field)
	} else if werr != nil {
		r.add(Invalid, "TIME-07", p, "%s: %s.%s: %v", where, t.name, t.field, werr)
	} else if window > r.limits.maxWindow {
		r.add(Invalid, "TIME-07", p, "%s: %s.%s is %s, longer than time_limits.max_window (%s); shorten it, or raise max_window in proctor.yaml, where review sees it", where, t.name, t.field, duration.Format(window), duration.Format(r.limits.maxWindow))
	}
	every, label := defaultEvery, fmt.Sprintf("%s.every (default %s)", t.name, duration.Format(defaultEvery))
	var eerr error
	if t.every != "" {
		label = t.name + ".every"
		if every, eerr = model.ParseDuration(t.every); eerr != nil {
			r.add(Invalid, "TIME-07", p, "%s: %s: %v", where, label, eerr)
		}
	}
	if eerr != nil {
		return
	}
	if every < minInterval {
		r.add(Invalid, "TIME-07", p, "%s: %s is %s, shorter than %s, the shortest every; give a longer every", where, label, duration.Format(every), duration.Format(minInterval))
	}
	if werr != nil || t.window == "" {
		return
	}
	if every*2 > window {
		r.add(Invalid, "TIME-07", p, "%s: %s is %s, more than half of %s.%s (%s); give a shorter every or a longer window", where, label, duration.Format(every), t.name, t.field, duration.Format(window))
		return
	}
	samples := int64(window/every) + 1
	if window%every != 0 {
		samples++
	}
	if samples > maxSamples {
		r.add(Invalid, "TIME-07", p, "%s: %s.%s %s sampled every %s schedules %d samples, more than %d, the most one check may take; give a longer every or a shorter window",
			where, t.name, t.field, duration.Format(window), duration.Format(every), samples, maxSamples)
	}
}

func (r *Report) checkExpect(p, where, never string, required bool, ex *model.Expect) {
	if ex == nil {
		return
	}
	in := map[string][]string{}
	note := func(matcher, k string) {
		if _, err := expr.ParseQuery(k); err != nil {
			r.add(Invalid, "EXE-03", p, "%s: %s: %v", where, matcher, err)
		}
		in[k] = append(in[k], matcher)
	}
	for _, k := range slices.Sorted(maps.Keys(ex.Equal)) {
		note("equal", k)
		if err := checkJSONValue(ex.Equal[k]); err != nil {
			r.add(Invalid, "EXE-03", p, "%s: equal: expected value for %s isn't a JSON value: %v; quote it to expect text", where, k, err)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(ex.Contains)) {
		note("contains", k)
		texts, multi, quant, ok := model.ContainsTexts(ex.Contains[k])
		switch {
		case !ok:
			r.add(Invalid, "EXE-03", p, "%s: contains: the expected text for %s must be text, a list of texts, or { each: ... } or { some: ... } holding one", where, k)
			continue
		case multi && len(texts) == 0:
			r.add(Invalid, "EXE-03", p, "%s: contains of %s lists no texts; list at least one, or remove it", where, k)
		}
		if qp, err := expr.ParseQuery(k); quant != "" && err == nil && len(qp.Filters()) == 0 {
			r.add(Invalid, "EXE-03", p, "%s: contains of %s: %s judges the elements a filter on the path picks, such as [?@.role=='user'], but the path has no filter; add a filter to the path, or give the text without %s", where, k, quant, quant)
		}
		seen := map[string]bool{}
		for _, t := range texts {
			switch {
			case t == "":
				r.add(Invalid, "EXE-03", p, "%s: contains of %s has an empty text, which every text contains, so it checks nothing; give the text to look for", where, k)
			case seen[t]:
				r.add(Invalid, "EXE-03", p, "%s: contains of %s lists %q twice; list it once", where, k, t)
			case required:
				r.checkProse(p, where, k, t)
			}
			seen[t] = true
		}
	}
	for _, b := range []struct {
		name   string
		bounds map[string]any
	}{{"at_least", ex.AtLeast}, {"at_most", ex.AtMost}} {
		for _, k := range slices.Sorted(maps.Keys(b.bounds)) {
			note(b.name, k)
			r.checkBound(p, where, b.name+" of "+k, b.bounds[k])
		}
	}
	for _, k := range slices.Sorted(maps.Keys(ex.AtLeast)) {
		least, isLeast := boundNumber(ex.AtLeast[k])
		if most, isMost := boundNumber(ex.AtMost[k]); isLeast && isMost && least.Cmp(most) > 0 {
			r.add(Invalid, "EXE-03", p, "%s: at_least of %s is %s, above its at_most %s, so %s; correct one of the bounds", where, k, expr.ToText(ex.AtLeast[k]), expr.ToText(ex.AtMost[k]), never)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(ex.Equal)) {
		want, isNumber := boundNumber(ex.Equal[k])
		if !isNumber {
			continue
		}
		if least, ok := boundNumber(ex.AtLeast[k]); ok && want.Cmp(least) < 0 {
			r.add(Invalid, "EXE-03", p, "%s: equal of %s is %s, below its at_least %s, so %s; correct the value or the bound", where, k, expr.ToText(ex.Equal[k]), expr.ToText(ex.AtLeast[k]), never)
		}
		if most, ok := boundNumber(ex.AtMost[k]); ok && want.Cmp(most) > 0 {
			r.add(Invalid, "EXE-03", p, "%s: equal of %s is %s, above its at_most %s, so %s; correct the value or the bound", where, k, expr.ToText(ex.Equal[k]), expr.ToText(ex.AtMost[k]), never)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(ex.Matches)) {
		note("matches", k)
		pattern, isText := ex.Matches[k].(string)
		if !isText {
			r.add(Invalid, "EXE-12", p, "%s: matches: the pattern for %s must be text", where, k)
			continue
		}
		if _, err := model.MatchPattern(pattern); err != nil {
			r.add(Invalid, "EXE-12", p, "%s: matches %s: %v", where, k, err)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(ex.Excludes)) {
		note("excludes", k)
		texts, multi, ok := model.Exclusions(ex.Excludes[k])
		switch {
		case !ok:
			r.add(Invalid, "EXE-12", p, "%s: excludes: each entry for %s must be text or { pattern: <RE2 pattern> }, alone or in a list", where, k)
			continue
		case multi && len(texts) == 0:
			r.add(Invalid, "EXE-12", p, "%s: excludes of %s lists no texts; list at least one, or remove it", where, k)
		}
		seen := map[model.Exclusion]bool{}
		for _, t := range texts {
			switch {
			case t.Text == "":
				r.add(Invalid, "EXE-12", p, "%s: excludes of %s has an empty text, which every text contains, so %s; give the text that must not appear", where, k, never)
			case seen[t]:
				r.add(Invalid, "EXE-12", p, "%s: excludes of %s lists %q twice; list it once", where, k, t.Text)
			case t.Pattern:
				r.checkExcludedPattern(p, where, k, t.Text)
			}
			seen[t] = true
		}
	}
	for _, k := range slices.Sorted(maps.Keys(ex.Differs)) {
		note("differs", k)
		if err := checkJSONValue(ex.Differs[k]); err != nil {
			r.add(Invalid, "EXE-12", p, "%s: differs: the value for %s isn't a JSON value: %v; quote it to compare text", where, k, err)
		}
	}
	for _, list := range []struct {
		name  string
		paths []string
	}{{"present", ex.Present}, {"absent", ex.Absent}} {
		for _, k := range list.paths {
			if slices.Contains(in[k], list.name) {
				r.add(Invalid, "EXE-03", p, "%s: %s lists %s twice; list it once", where, list.name, k)
			} else if list.name == "present" {
				for _, m := range []string{"equal", "contains", "matches", "excludes", "differs", "at_least", "at_most"} {
					if slices.Contains(in[k], m) {
						r.add(Invalid, "EXE-03", p, "%s: present of %s repeats what %s already requires, since %s fails when the path is missing; drop %s from present", where, k, m, m, k)
						break
					}
				}
			}
			if q, err := expr.ParseQuery(k); err == nil && list.name == "absent" {
				if of, conds, last := q.ElementFilter(); last {
					claim := filterClaim(conds)
					if len(conds) == 1 && conds[0].Operand == model.ElementKey {
						claim = conds[0].Literal
					}
					r.add(Invalid, "EXE-03", p, "%s: absent of %s names the element its filter picks, and would pass whenever no element matches; to say that no element has it, write none: { %q: %s }", where, k, of, claim)
				}
			}
			note(list.name, k)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(ex.Keys)) {
		note("keys", k)
		seen := map[string]bool{}
		for _, name := range ex.Keys[k] {
			if seen[name] {
				r.add(Invalid, "EXE-03", p, "%s: keys of %s lists %q twice; list it once", where, k, name)
			}
			seen[name] = true
		}
	}
	for _, k := range slices.Sorted(maps.Keys(ex.Length)) {
		note("length", k)
		r.checkLength(p, where, never, k, ex.Length[k])
		r.checkLengthOfElement(p, where, never, k, ex.Length[k])
	}
	for _, k := range slices.Sorted(maps.Keys(ex.Unordered)) {
		note("unordered", k)
		if err := checkJSONValue(ex.Unordered[k]); err != nil {
			r.add(Invalid, "EXE-03", p, "%s: unordered: expected values for %s aren't JSON values: %v; quote a value to expect text", where, k, err)
		}
	}
	for _, m := range []struct {
		name string
		vals map[string]model.Claims[map[string]any]
	}{{"any", ex.Any}, {"none", ex.None}} {
		for _, k := range slices.Sorted(maps.Keys(m.vals)) {
			note(m.name, k)
			claims := m.vals[k]
			if claims.Multi && len(claims.List) == 0 {
				r.add(Invalid, "EXE-03", p, "%s: %s of %s lists no claims; give at least one, or remove it", where, m.name, k)
			}
			seen := map[string]int{}
			for i, claim := range claims.All() {
				of := m.name + " of " + k + claimLabel(claims.Multi, i)
				if j, dup := seen[canonicalJSON(claim)]; dup {
					r.add(Invalid, "EXE-03", p, "%s: %s repeats claim[%d]; remove one of them", where, of, j)
				}
				seen[canonicalJSON(claim)] = i
				if len(claim) == 0 {
					r.add(Invalid, "EXE-03", p, "%s: %s is empty, which every element has, so it only says whether the list holds any; name a value to look for, or use length", where, of)
				}
				for _, sub := range slices.Sorted(maps.Keys(claim)) {
					if strings.TrimSpace(sub) == "" {
						r.add(Invalid, "EXE-03", p, "%s: %s has an empty field name; name the field", where, of)
					} else if _, err := expr.ParseRelativeQuery(sub); err != nil {
						r.add(Invalid, "EXE-03", p, "%s: %s: claim key %s: %v", where, of, sub, err)
					}
					if err := checkJSONValue(claim[sub]); err != nil {
						r.add(Invalid, "EXE-03", p, "%s: %s: expected value for %s isn't a JSON value: %v; quote it to expect text", where, of, sub, err)
					}
				}
			}
		}
	}
	for _, k := range slices.Sorted(maps.Keys(ex.None)) {
		anyClaims, ok := ex.Any[k]
		if !ok {
			continue
		}
		for i, n := range ex.None[k].All() {
			for j, a := range anyClaims.All() {
				if claimWithin(n, a) {
					r.add(Invalid, "EXE-03", p, "%s: none of %s%s forbids every element that any of %s%s requires, so %s; correct one of the claims", where, k, claimLabel(ex.None[k].Multi, i), k, claimLabel(anyClaims.Multi, j), never)
				}
			}
		}
	}
	for _, k := range slices.Sorted(maps.Keys(ex.Counts)) {
		note("count", k)
		claims := ex.Counts[k]
		if claims.Multi && len(claims.List) == 0 {
			r.add(Invalid, "EXE-03", p, "%s: count of %s lists no claims; give at least one, or remove it", where, k)
		}
		seen := map[string]int{}
		for i, cm := range claims.All() {
			of := "count of " + k + claimLabel(claims.Multi, i)
			if j, dup := seen[canonicalJSON(cm.Where)]; dup && cm.Where != nil {
				r.add(Invalid, "EXE-03", p, "%s: %s counts the same where as claim[%d]; remove one of them", where, of, j)
			}
			seen[canonicalJSON(cm.Where)] = i
			switch {
			case cm.Where == nil:
				r.add(Invalid, "EXE-03", p, "%s: %s needs where, the fields an element must have to be counted", where, of)
			case len(cm.Where) == 0:
				r.add(Invalid, "EXE-03", p, "%s: %s has an empty where, so it counts every element; use length instead: length: { %s: <n> }", where, of, k)
			case cm.Is == 0:
				r.add(Invalid, "EXE-03", p, "%s: %s has is: 0, so it says no element matches where; use none instead: none: { %s: %s }", where, of, k, canonicalJSON(cm.Where))
			}
			for _, sub := range slices.Sorted(maps.Keys(cm.Where)) {
				if strings.TrimSpace(sub) == "" {
					r.add(Invalid, "EXE-03", p, "%s: %s has an empty field name in where; name the field", where, of)
				} else if _, err := expr.ParseRelativeQuery(sub); err != nil {
					r.add(Invalid, "EXE-03", p, "%s: %s: where key %s: %v", where, of, sub, err)
				}
				if err := checkJSONValue(cm.Where[sub]); err != nil {
					r.add(Invalid, "EXE-03", p, "%s: %s: expected value for %s isn't a JSON value: %v; quote it to expect text", where, of, sub, err)
				}
			}
			r.checkWhole(p, where, of+": is", cm.Is)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(in)) {
		if !slices.Contains(in[k], "absent") {
			continue
		}
		for _, other := range in[k] {
			if other != "absent" {
				r.add(Invalid, "EXE-03", p, "%s: %s is both absent and in %s, so %s; keep one of them", where, k, other, never)
			}
		}
	}
	r.checkEmptyLists(p, where, never, ex, in)
	r.checkPinned(p, where, never, ex)
}

func (r *Report) checkEmptyLists(p, where, never string, ex *model.Expect, in map[string][]string) {
	type emptyList struct{ matcher, path string }
	var lists []emptyList
	for _, k := range slices.Sorted(maps.Keys(ex.Length)) {
		if emptyLength(ex.Length[k]) {
			lists = append(lists, emptyList{"length", k})
		}
	}
	for _, k := range slices.Sorted(maps.Keys(ex.Equal)) {
		if items, isList := ex.Equal[k].([]any); isList && len(items) == 0 {
			lists = append(lists, emptyList{"equal", k})
		}
	}
	for _, l := range lists {
		list := canonicalPath(l.path)
		for _, k := range slices.Sorted(maps.Keys(in)) {
			path := canonicalPath(k)
			for _, m := range in[k] {
				needs := false
				switch {
				case path == list:
					needs = m == "any" || m == "count" && positiveCount(ex.Counts[k])
				case m == "absent":
					parent, ok := parentPath(path)
					if ok && throughElement(parent, list) {
						r.add(Invalid, "EXE-03", p, "%s: %s of %s says the list is empty, and absent of %s fails when %s, the field above it, is missing, as it is in an empty list, so %s; drop absent of %s, since an empty list holds no element to have it", where, l.matcher, l.path, k, parent, never, k)
					}
				default:
					needs = throughElement(path, list)
				}
				if needs {
					r.add(Invalid, "EXE-03", p, "%s: %s of %s needs an element of %s, which %s of %s says is empty, so %s; drop %s of %s if the list must be empty, or the %s if it mustn't", where, m, k, l.path, l.matcher, l.path, never, m, k, l.matcher)
				}
			}
		}
	}
}

func positiveCount(claims model.Claims[model.CountMatch]) bool {
	for _, c := range claims.All() {
		if positive(c.Is) {
			return true
		}
	}
	return false
}

func parentPath(p string) (string, bool) {
	q, err := expr.ParseQuery(p)
	if err != nil {
		return "", false
	}
	segs := q.Segments()
	if len(segs) < 2 {
		return "", false
	}
	return expr.FromSegments(segs[:len(segs)-1]).String(), true
}

func (r *Report) checkWhole(p, where, what string, v any) {
	switch n := v.(type) {
	case int:
		if n < 0 {
			r.add(Invalid, "EXE-03", p, "%s: %s can't be negative", where, what)
		}
	case string:
		if _, whole := refs.Whole(n); !whole {
			r.add(Invalid, "EXE-03", p, "%s: %s must be an integer or one ${name} reference", where, what)
		}
	default:
		r.add(Invalid, "EXE-03", p, "%s: %s must be an integer or one ${name} reference", where, what)
	}
}

func (r *Report) checkLength(p, where, never, k string, v any) {
	bounds, isBounds := v.(map[string]any)
	if !isBounds {
		r.checkWhole(p, where, "length of "+k, v)
		return
	}
	if len(bounds) == 0 {
		r.add(Invalid, "EXE-03", p, "%s: length of %s gives neither %s nor %s; give a whole number, or one or both bounds", where, k, model.LengthAtLeast, model.LengthAtMost)
	}
	for _, b := range slices.Sorted(maps.Keys(bounds)) {
		if b != model.LengthAtLeast && b != model.LengthAtMost {
			r.add(Invalid, "EXE-03", p, "%s: length of %s has an unknown key %s; a length is a whole number, or %s and %s", where, k, b, model.LengthAtLeast, model.LengthAtMost)
			continue
		}
		r.checkWhole(p, where, "length of "+k+" "+b, bounds[b])
	}
	least, hasLeast := bounds[model.LengthAtLeast].(int)
	most, hasMost := bounds[model.LengthAtMost].(int)
	switch {
	case hasLeast && hasMost && least > most:
		r.add(Invalid, "EXE-03", p, "%s: length of %s has %s %d above its %s %d, so %s; correct one of the bounds", where, k, model.LengthAtLeast, least, model.LengthAtMost, most, never)
	case hasLeast && least == 0 && len(bounds) == 1:
		r.add(Invalid, "EXE-03", p, "%s: length of %s has %s 0, which every list meets, so it checks only that the value is a list; give a bound above 0, or add %s", where, k, model.LengthAtLeast, model.LengthAtMost)
	}
}

func filterClaim(conds []expr.ElementCond) string {
	parts := make([]string, len(conds))
	for i, c := range conds {
		parts[i] = fmt.Sprintf("%q: %s", c.Operand, c.Literal)
	}
	return "{ " + strings.Join(parts, ", ") + " }"
}

func elementNotList(q expr.Path) (string, []expr.ElementCond, bool) {
	of, conds, last := q.ElementFilter()
	return of, conds, last && slices.ContainsFunc(conds, func(c expr.ElementCond) bool { return !c.OfList })
}

func (r *Report) checkLengthOfElement(p, where, never, k string, v any) {
	q, err := expr.ParseQuery(k)
	if err != nil {
		return
	}
	of, conds, single := elementNotList(q)
	if !single {
		return
	}
	claim := filterClaim(conds)
	matches := "<n>"
	if n, isWhole := v.(int); isWhole {
		matches = strconv.Itoa(n)
	}
	instead := fmt.Sprintf("to say how many elements match, write count: { %q: { where: %s, is: %s } }", of, claim, matches)
	if emptyLength(v) {
		instead = fmt.Sprintf("to say that no element matches, write none: { %q: %s }", of, claim)
	}
	r.add(Invalid, "EXE-03", p, "%s: length of %s names the one element its filter picks, which isn't a list, so %s; %s", where, k, never, instead)
}

func (r *Report) checkBound(p, where, what string, v any) {
	if s, isText := v.(string); isText {
		if name, whole := refs.Whole(s); whole && expr.VarName(name) {
			return
		}
	} else if _, isNumber := boundNumber(v); isNumber {
		return
	}
	r.add(Invalid, "EXE-03", p, "%s: %s must be a number or one ${name} reference to a saved number, not %s", where, what, describeBound(v))
}

func boundNumber(v any) (*big.Rat, bool) {
	switch v.(type) {
	case int, int64, uint64, float64:
		return expr.Number(v)
	}
	return nil, false
}

func describeBound(v any) string {
	switch x := v.(type) {
	case nil:
		return "nothing"
	case string:
		return fmt.Sprintf("the text %q", x)
	case bool:
		return fmt.Sprintf("%t", x)
	case []any:
		return "a list"
	case map[string]any:
		return "a mapping"
	}
	return expr.ToText(v)
}

func expectKeys(ex *model.Expect) []string {
	if ex == nil {
		return nil
	}
	out := append(append([]string(nil), ex.Present...), ex.Absent...)
	for _, m := range []map[string]any{ex.Equal, ex.Contains, ex.Matches, ex.Excludes, ex.Differs, ex.AtLeast, ex.AtMost, ex.Length} {
		out = append(out, slices.Sorted(maps.Keys(m))...)
	}
	out = append(out, slices.Sorted(maps.Keys(ex.Keys))...)
	out = append(out, slices.Sorted(maps.Keys(ex.Unordered))...)
	out = append(out, slices.Sorted(maps.Keys(ex.Any))...)
	out = append(out, slices.Sorted(maps.Keys(ex.None))...)
	out = append(out, slices.Sorted(maps.Keys(ex.Counts))...)
	return out
}

func splitExpectValues(ex *model.Expect) (out, negative []any) {
	if ex == nil {
		return nil, nil
	}
	for _, k := range slices.Sorted(maps.Keys(ex.Equal)) {
		out = append(out, ex.Equal[k])
	}
	for _, m := range []map[string]any{ex.Matches, ex.AtLeast, ex.AtMost} {
		for _, k := range slices.Sorted(maps.Keys(m)) {
			out = append(out, m[k])
		}
	}
	for _, k := range slices.Sorted(maps.Keys(ex.Length)) {
		out = append(out, ex.Length[k])
	}
	for _, k := range slices.Sorted(maps.Keys(ex.Unordered)) {
		out = append(out, ex.Unordered[k])
	}
	for _, m := range []map[string]model.Claims[map[string]any]{ex.Any, ex.None} {
		for _, k := range slices.Sorted(maps.Keys(m)) {
			for _, claim := range m[k].All() {
				out = append(out, claim)
			}
		}
	}
	for _, k := range slices.Sorted(maps.Keys(ex.Contains)) {
		out = append(out, ex.Contains[k])
	}
	for _, k := range slices.Sorted(maps.Keys(ex.Counts)) {
		for _, cm := range ex.Counts[k].All() {
			out = append(out, cm.Where, cm.Is)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(ex.Excludes)) {
		negative = append(negative, ex.Excludes[k])
	}
	for _, k := range slices.Sorted(maps.Keys(ex.Differs)) {
		negative = append(negative, ex.Differs[k])
	}
	return out, negative
}

func (r *Report) checkExcludedPattern(p, where, k, source string) {
	names, _ := refs.Names(source)
	if slices.ContainsFunc(names, refs.ValidSecret) {
		r.add(Invalid, "AUTH-07", p, "%s: excludes %s: a pattern can't hold ${secret.<name>}; give the secret as a text of its own in the list", where, k)
		return
	}
	if _, err := model.ExcludedPattern(source); err != nil {
		r.add(Invalid, "EXE-12", p, "%s: excludes %s: %v", where, k, err)
	}
}

func claimLabel(multi bool, i int) string {
	if !multi {
		return ""
	}
	return fmt.Sprintf(" claim[%d]", i)
}

func claimWithin(small, large map[string]any) bool {
	for k, v := range small {
		w, ok := large[k]
		if !ok || canonicalJSON(v) != canonicalJSON(w) {
			return false
		}
	}
	return true
}

func canonicalJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}

func references(v any) ([]string, error) {
	var out []string
	var walk func(any) error
	text := func(s string) error {
		names, err := refs.Names(s)
		out = append(out, names...)
		return err
	}
	walk = func(v any) error {
		switch t := v.(type) {
		case string:
			return text(t)
		case map[string]any:
			for _, k := range slices.Sorted(maps.Keys(t)) {
				if err := text(k); err != nil {
					return err
				}
				if err := walk(t[k]); err != nil {
					return err
				}
			}
		case []any:
			for _, x := range t {
				if err := walk(x); err != nil {
					return err
				}
			}
		}
		return nil
	}
	err := walk(v)
	return out, err
}

func unclosedRef(at string, v any) (string, error) {
	switch t := v.(type) {
	case string:
		_, err := refs.Scan(t)
		return at, err
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(t)) {
			if _, err := refs.Scan(k); err != nil {
				return at + " key " + strconv.Quote(k), err
			}
			if where, err := unclosedRef(at+"."+k, t[k]); err != nil {
				return where, err
			}
		}
	case []any:
		for i, x := range t {
			if where, err := unclosedRef(fmt.Sprintf("%s[%d]", at, i), x); err != nil {
				return where, err
			}
		}
	}
	return at, nil
}

type refPlace int

const (
	placeOther refPlace = iota
	placeWith
	placeNegative
)

func (r *Report) checkRef(p, where, name string, saved map[string]bool, c *model.Config, sc *model.Scenario, inWith bool) {
	place := placeOther
	if inWith {
		place = placeWith
	}
	r.checkRefAt(p, where, name, saved, c, sc, place)
}

func (r *Report) checkRefAt(p, where, name string, saved map[string]bool, c *model.Config, sc *model.Scenario, place refPlace) {
	inWith := place == placeWith
	switch {
	case name == expr.RunID:
	case expr.IsUUID(name):
	case strings.HasPrefix(name, expr.UUIDPrefix):
		r.add(Invalid, "EXE-02", p, "%s: ${%s} isn't a UUID reference; write ${%s<label>}, such as ${%sevent}, where the label starts with a letter or _ and holds only letters, digits and _", where, name, expr.UUIDPrefix, expr.UUIDPrefix)
	case expr.IsInstance(name):
	case expr.IsRepeat(name):
		switch {
		case name != expr.RepeatIndex:
			r.add(Invalid, "EXE-02", p, "%s: ${%s} isn't a repeat reference; a step with repeat can use ${%s}", where, name, expr.RepeatIndex)
		case !r.repeating:
			r.add(Invalid, repeatRule, p, "%s: ${%s} can be used only in the with and expect of a step with repeat, where it is the number of the repetition, from 1", where, name)
		}
	case expr.IsTime(name):
		if _, err := expr.ParseTime(name); err != nil {
			r.add(Invalid, "EXE-02", p, "%s: %v", where, err)
		}
	case expr.IsHMAC(name):
		h, err := expr.ParseHMAC(name)
		switch {
		case err != nil:
			r.add(Invalid, "EXE-02", p, "%s: %v", where, err)
			return
		case !inWith:
			r.add(Invalid, "EXE-02", p, "%s: ${%s} may be used only in with, where it signs what the step sends", where, name)
			return
		case !slices.Contains(c.Secrets, h.Secret):
			r.add(Invalid, "AUTH-07", p, "%s: ${%s}: secret %q is not declared in proctor.yaml; declare it under secrets", where, name, h.Secret)
		}
		for _, part := range h.Parts {
			if part.Ref != "" {
				r.checkRefAt(p, where, part.Ref, saved, c, sc, placeOther)
			}
		}
	case expr.VarName(name) && r.fixtures:
		r.add(Invalid, fixtureRule, p, "%s: ${%s}: a fixture runs before every scenario, so it can't use a value a scenario saves; a fixture step uses what an earlier fixture step saves as ${%s%s}", where, name, expr.FixturePrefix, name)
	case expr.VarName(name):
		switch {
		case saved[name]:
		case name+"." == expr.UUIDPrefix:
			r.add(Invalid, "EXE-02", p, "%s: ${%s} isn't saved by an earlier step of this scenario; for a random UUID, write ${%s<label>}, such as ${%sevent}, which is the same wherever the scenario uses that label", where, name, expr.UUIDPrefix, expr.UUIDPrefix)
		case sc != nil && r.savedIn[p][name] != "" && r.savedIn[p][name] != sc.ID:
			r.add(Invalid, "EXE-02", p, "%s: ${%s} isn't saved by an earlier step of this scenario; scenario %s saves %s, but a saved value doesn't carry from one scenario to another: save it in an earlier step of this one, or in a fixture step, which every scenario reads as ${%s%s}", where, name, r.savedIn[p][name], name, expr.FixturePrefix, name)
		default:
			r.add(Invalid, "EXE-02", p, "%s: ${%s} isn't saved by an earlier step of this scenario; save it in an earlier step, correct the name, or write $${%s} for the text ${%s} itself", where, name, name, name)
		}
	case expr.IsFixture(name):
		r.checkFixtureRef(p, where, name, saved, c)
	case refs.ValidFill(name):
		if !inWith {
			r.add(Invalid, "EXE-02", p, "%s: ${%s} may be used only in with", where, name)
		}
	case refs.ValidSecret(name):
		switch {
		case place == placeOther:
			r.add(Invalid, "AUTH-07", p, "%s: ${%s} may be used only in with, at an argument its driver takes a secret in, as the key of ${hmac...}, and in excludes and differs, which check that a value doesn't hold it or isn't it", where, name)
		case !slices.Contains(c.Secrets, refs.SecretName(name)):
			r.add(Invalid, "AUTH-07", p, "%s: secret %q is not declared in proctor.yaml; declare it under secrets", where, refs.SecretName(name))
		}
	case refs.IsSecret(name):
		r.add(Invalid, "EXE-02", p, "%s: ${%s}: %q isn't a secret's name; write a letter or _ followed by letters, digits or _", where, name, strings.TrimPrefix(name, "secret."))
	case strings.HasPrefix(name, "instance."):
		r.add(Invalid, "EXE-02", p, "%s: ${%s} isn't an instance reference; a step, an expectation or an invariant can use ${%s}, ${%s} and ${%s}", where, name, expr.InstanceName, expr.InstanceIndex, expr.InstanceDir)
	case strings.HasPrefix(name, "row."):
		col := strings.TrimPrefix(name, "row.")
		if sc.Case == nil && r.fixtures {
			r.add(Invalid, fixtureRule, p, "%s: ${%s}: a fixture belongs to no table", where, name)
		} else if sc.Case == nil {
			r.add(Invalid, "TBL-05", p, "%s: ${%s} can be used only in a table", where, name)
		} else if i := slices.Index(sc.Case.Columns, col); i < 1 {
			r.add(Invalid, "TBL-05", p, "%s: ${%s} isn't one of the table's columns; name one of them, or add the column", where, name)
		}
	case expr.FillOutOfRange(name) != nil:
		r.add(Invalid, "EXE-02", p, "%s: %v", where, expr.FillOutOfRange(name))
	default:
		ident, value, ok := identityRef(name)
		if !ok {
			r.add(Invalid, "EXE-02", p, "%s: unsupported reference ${%s}: supported are ${run.id}, ${uuid.<label>}, ${instance.index}, ${instance.name}, ${instance.dir}, ${repeat.index}, ${fill(N)}, ${secret.<name>}, ${time.now}, ${time.today}, ${hmac.sha256(...)}, ${fixture.<name>}, ${<identity>.<value>} and ${name} for values saved by earlier steps", where, name)
			return
		}
		if id, declared := c.Identities[ident]; !declared || reservedNames[ident] {
			r.add(Invalid, "EXE-02", p, "%s: ${%s} names identity %q, which proctor.yaml doesn't declare; declare it under identities, or correct the name", where, name, ident)
		} else if id.Minted {
			r.add(Invalid, mintedRule, p, "%s: ${%s}: identity %q is minted, so the binding gives it no values; save the value you need from the answer of the step that obtains its credential", where, name, ident)
		} else if !expr.VarName(value) {
			r.add(Invalid, "EXE-02", p, "%s: ${%s}: %q isn't a valid identity value name; write a letter or _ followed by letters, digits or _", where, name, value)
		}
	}
}

func identityRef(name string) (ident, value string, ok bool) {
	i := strings.LastIndexByte(name, '.')
	if i <= 0 || i == len(name)-1 {
		return "", "", false
	}
	return name[:i], name[i+1:], true
}

func (r *Report) checkSetupExercised(checked map[model.StepRef]bool) {
	type use struct{ spec, scenario, step, desc string }
	verified := map[string]bool{}
	setup := map[string]use{}
	var order []string
	for _, sf := range r.Specs {
		shared := sharedRefs(sf.Spec)
		for k, sc := range sf.Spec.Scenarios {
			for i := range sc.Steps {
				if key, _, ok := operation(&sc.Steps[i]); ok {
					verified[key] = true
				}
			}
			if shared[k] {
				continue
			}
			for i := range sc.Setup {
				key, desc, ok := operation(&sc.Setup[i])
				if !ok || checked[model.StepRef{Spec: sf.Path, Scenario: sc.ID, Phase: phaseSetup, Index: i}] {
					continue
				}
				if _, seen := setup[key]; !seen {
					owner := "scenario " + sc.ID
					if sc.Case != nil {
						owner = "table " + sc.Case.Group
					}
					setup[key] = use{sf.Path, owner, sc.Setup[i].ID, desc}
					order = append(order, key)
				}
			}
		}
	}
	for _, key := range order {
		if !verified[key] {
			u := setup[key]
			r.add(Invalid, "FIX-08", u.spec, "%s setup step %s uses %s, but no verification step in the set exercises that operation with that outcome, and it isn't a non-destructive act followed in its scenario by a verification step that checks state on the same driver; a defect in it would be reported only as a setup ERROR; add a verification step that runs the same operation with the same outcome",
				u.scenario, u.step, u.desc)
		}
	}
}

var topLevelPath = regexp.MustCompile(`^\$\.[A-Za-z_][A-Za-z0-9_-]*$`)

func operation(st *model.Step) (key, desc string, ok bool) {
	if strings.TrimSpace(st.Do) == "" {
		return "", "", false
	}
	parts := []string{st.Do}
	if m, isMap := st.With.(map[string]any); isMap {
		for _, k := range slices.Sorted(maps.Keys(m)) {
			if v, scalar := scalarText(m[k]); scalar {
				parts = append(parts, k+"="+v)
			}
		}
	}
	var outcome []string
	if st.Expect != nil {
		for _, k := range slices.Sorted(maps.Keys(st.Expect.Equal)) {
			if !topLevelPath.MatchString(k) {
				continue
			}
			if v, scalar := scalarText(st.Expect.Equal[k]); scalar {
				outcome = append(outcome, k+"="+v)
			}
		}
	}
	desc = strings.Join(parts, " ")
	if len(outcome) > 0 {
		desc += " expecting " + strings.Join(outcome, " ")
	}
	return strings.Join(append(parts, outcome...), "\x00"), desc, true
}

func scalarText(v any) (string, bool) {
	switch v.(type) {
	case map[string]any, []any:
		return "", false
	}
	b, err := json.Marshal(v)
	if err != nil {
		return "", false
	}
	return refs.Mask(string(b), "{}"), true
}

func checkJSONValue(v any) error {
	if f, ok := v.(float64); ok && (f != f || f > 1.7976931348623157e308 || f < -1.7976931348623157e308) {
		return fmt.Errorf("%v is not a JSON number", f)
	}
	switch t := v.(type) {
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(t)) {
			if err := checkJSONValue(t[k]); err != nil {
				return err
			}
		}
	case []any:
		for _, x := range t {
			if err := checkJSONValue(x); err != nil {
				return err
			}
		}
	}
	_, err := json.Marshal(v)
	return err
}

func stringLeaves(v any) []string {
	switch t := v.(type) {
	case string:
		return []string{t}
	case map[string]any:
		var out []string
		for _, k := range slices.Sorted(maps.Keys(t)) {
			out = append(out, stringLeaves(t[k])...)
		}
		return out
	case []any:
		var out []string
		for _, x := range t {
			out = append(out, stringLeaves(x)...)
		}
		return out
	}
	return nil
}

const (
	stepNeverPasses = "the step can never pass"
	nothingToCatch  = "the expectations can never all hold, and never then has nothing to catch"
)

type outcome struct {
	ex        *model.Expect
	at, never string
	required  bool
}

func outcomes(st *model.Step) []outcome {
	never := stepNeverPasses
	if st.Never != nil {
		never = nothingToCatch
	}
	out := []outcome{{st.Expect, "", never, st.Never == nil}}
	for i := range st.ExpectOneOf {
		out = append(out, outcome{&st.ExpectOneOf[i], fmt.Sprintf(" expect_one_of[%d]", i), "this expectation can never hold", true})
	}
	if st.Retry != nil {
		out = append(out, outcome{st.Retry.While, " retry.while", "it can never hold and the step never retries", false})
	}
	return out
}

type claimOn struct {
	kind, key string
	want      any
	pattern   *regexp.Regexp
	lo, hi    int
}

func (c claimOn) decide(v any) expr.Verdict {
	if c.kind == "length" {
		return expr.DecideLength(c.lo, c.hi, v)
	}
	if c.kind == "present" {
		return expr.Holds
	}
	if (c.kind == "matches" || c.kind == "excludes") && holdsNumber(v) {
		return expr.Undecided
	}
	return expr.Decide(c.kind, c.want, v, c.pattern)
}

func holdsNumber(v any) bool {
	switch x := v.(type) {
	case []any:
		return slices.ContainsFunc(x, holdsNumber)
	case map[string]any:
		for _, e := range x {
			if holdsNumber(e) {
				return true
			}
		}
		return false
	}
	_, isNumber := expr.Number(v)
	return isNumber
}

func (c claimOn) label() string {
	if c.kind == "length" {
		return fmt.Sprintf("length of %s (%s)", c.key, lengthText(c.lo, c.hi))
	}
	if c.kind == "present" {
		return "present of " + c.key
	}
	return fmt.Sprintf("%s of %s (%s)", c.kind, c.key, shown(c.want))
}

func lengthText(lo, hi int) string {
	switch {
	case lo == hi:
		return strconv.Itoa(lo)
	case hi < 0:
		return model.LengthAtLeast + " " + strconv.Itoa(lo)
	case lo == 0:
		return model.LengthAtMost + " " + strconv.Itoa(hi)
	}
	return fmt.Sprintf("%s %d, %s %d", model.LengthAtLeast, lo, model.LengthAtMost, hi)
}

func claimsOf(ex *model.Expect) (out []claimOn, whole bool) {
	whole = len(ex.Any) == 0 && len(ex.None) == 0 && len(ex.Counts) == 0 && len(ex.Absent) == 0
	add := func(kind, key string, want any) {
		if hasRef(want) {
			whole = false
			return
		}
		out = append(out, claimOn{kind: kind, key: key, want: want})
	}
	for _, k := range slices.Sorted(maps.Keys(ex.Equal)) {
		add("equal", k, ex.Equal[k])
	}
	for _, k := range slices.Sorted(maps.Keys(ex.Differs)) {
		add("differs", k, ex.Differs[k])
	}
	for _, b := range []struct {
		kind   string
		bounds map[string]any
	}{{"at_least", ex.AtLeast}, {"at_most", ex.AtMost}} {
		for _, k := range slices.Sorted(maps.Keys(b.bounds)) {
			add(b.kind, k, b.bounds[k])
		}
	}
	for _, k := range slices.Sorted(maps.Keys(ex.Contains)) {
		texts, _, quant, ok := model.ContainsTexts(ex.Contains[k])
		if !ok || quant != "" {
			whole = false
			continue
		}
		for _, t := range texts {
			add("contains", k, t)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(ex.Excludes)) {
		texts, _, ok := model.Exclusions(ex.Excludes[k])
		if !ok {
			whole = false
			continue
		}
		for _, t := range texts {
			if !t.Pattern || hasRef(t.Text) {
				add("excludes", k, t.Value())
				continue
			}
			re, err := model.CompileExcluded(t.Text, t.Text)
			if err != nil {
				whole = false
				continue
			}
			out = append(out, claimOn{kind: "excludes", key: k, want: t.Value(), pattern: re})
		}
	}
	for _, k := range slices.Sorted(maps.Keys(ex.Matches)) {
		text, isText := ex.Matches[k].(string)
		if !isText || hasRef(text) {
			whole = false
			continue
		}
		re, err := model.CompilePattern(text, text)
		if err != nil {
			whole = false
			continue
		}
		out = append(out, claimOn{kind: "matches", key: k, want: text, pattern: re})
	}
	for _, k := range slices.Sorted(maps.Keys(ex.Keys)) {
		out = append(out, claimOn{kind: "keys", key: k, want: ex.Keys[k]})
	}
	for _, k := range slices.Sorted(maps.Keys(ex.Unordered)) {
		add("unordered", k, ex.Unordered[k])
	}
	for _, k := range slices.Sorted(maps.Keys(ex.Length)) {
		lo, hi, ok := lengthBounds(ex.Length[k])
		if !ok {
			whole = false
			continue
		}
		out = append(out, claimOn{kind: "length", key: k, lo: lo, hi: hi})
	}
	for _, k := range ex.Present {
		out = append(out, claimOn{kind: "present", key: k})
	}
	return out, whole
}

func lengthBounds(v any) (lo, hi int, ok bool) {
	if n, isInt := v.(int); isInt {
		return n, n, n >= 0
	}
	bounds, isMap := v.(map[string]any)
	if !isMap || len(bounds) == 0 {
		return 0, 0, false
	}
	lo, hi = 0, -1
	for k, b := range bounds {
		n, isInt := b.(int)
		if !isInt || n < 0 {
			return 0, 0, false
		}
		switch k {
		case model.LengthAtLeast:
			lo = n
		case model.LengthAtMost:
			hi = n
		default:
			return 0, 0, false
		}
	}
	return lo, hi, true
}

func pinnedValues(ex *model.Expect) map[string]any {
	out := map[string]any{}
	for _, k := range slices.Sorted(maps.Keys(ex.Equal)) {
		v := ex.Equal[k]
		if hasRef(v) {
			continue
		}
		if q, err := expr.ParseQuery(k); err != nil || q.Wildcard() {
			continue
		}
		out[k] = v
	}
	return out
}

func (r *Report) checkPinned(p, where, never string, ex *model.Expect) {
	pinned := pinnedValues(ex)
	claims, _ := claimsOf(ex)
	for _, c := range claims {
		v, ok := pinned[c.key]
		if !ok || c.kind == "equal" || c.kind == "present" {
			continue
		}
		switch c.decide(v) {
		case expr.Fails:
			if _, isNumber := expr.Number(v); isNumber && (c.kind == "at_least" || c.kind == "at_most") {
				continue
			}
			r.add(Invalid, "EXE-03", p, "%s: equal fixes %s to %s, which fails %s, so %s; correct the value or the claim", where, c.key, shown(v), c.label(), never)
		case expr.Holds:
			r.add(Invalid, "EXE-03", p, "%s: %s repeats what equal of %s already requires, since equal fixes it to %s; drop it", where, c.label(), c.key, shown(v))
		}
	}
}

func entails(o, w *model.Expect) bool {
	need, whole := claimsOf(w)
	if !whole || len(need) == 0 {
		return false
	}
	pinned := pinnedValues(o)
	have, _ := claimsOf(o)
	for _, c := range need {
		if !entailed(c, pinned, have) {
			return false
		}
	}
	return true
}

func entailed(c claimOn, pinned map[string]any, have []claimOn) bool {
	if v, ok := pinned[c.key]; ok {
		return c.decide(v) == expr.Holds
	}
	if c.kind != "at_least" && c.kind != "at_most" {
		return false
	}
	bound, ok := expr.Number(c.want)
	if !ok {
		return false
	}
	for _, h := range have {
		if h.key != c.key || h.kind != c.kind {
			continue
		}
		n, ok := expr.Number(h.want)
		if ok && (c.kind == "at_least" && n.Cmp(bound) >= 0 || c.kind == "at_most" && n.Cmp(bound) <= 0) {
			return true
		}
	}
	return false
}

func (r *Report) checkRetryOutcomes(p, where string, st *model.Step) {
	if st.Retry == nil || st.Retry.While == nil {
		return
	}
	if len(st.ExpectOneOf) == 0 {
		if st.Expect != nil && entails(st.Expect, st.Retry.While) {
			r.add(Invalid, "EXE-15", p, "%s: every answer expect accepts also matches retry.while, so %s: Proctor resends the act while its answer matches retry.while, and an answer that still matches it when within ends fails the step; %s", where, stepNeverPasses, retryAdvice)
		}
		return
	}
	var busy []int
	for i := range st.ExpectOneOf {
		if entails(&st.ExpectOneOf[i], st.Retry.While) {
			busy = append(busy, i)
		}
	}
	if len(busy) == len(st.ExpectOneOf) {
		r.add(Invalid, "EXE-15", p, "%s: every answer each expectation in expect_one_of accepts also matches retry.while, so %s: Proctor resends the act while its answer matches retry.while, and an answer that still matches it when within ends fails the step; %s", where, stepNeverPasses, retryAdvice)
		return
	}
	for _, i := range busy {
		r.add(Invalid, "EXE-15", p, "%s expect_one_of[%d]: every answer it accepts also matches retry.while, so it can never hold: an answer that still matches retry.while when within ends fails the step; drop it, or expect an answer the act gives once it gets through", where, i)
	}
}

const retryAdvice = "expect the answer the act gives once it gets through"

const shownRunes = 60

func shown(v any) string {
	text := expr.ToText(v)
	runes := []rune(text)
	if len(runes) <= shownRunes {
		return text
	}
	return fmt.Sprintf("%s… (%d characters)", string(runes[:shownRunes]), len(runes))
}
