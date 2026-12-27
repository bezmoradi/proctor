package discover

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/model"
)

const (
	KeyCases        = "cases"
	KeySequences    = "sequences"
	KeyFaults       = "faults"
	KeyDifferential = "differential"

	InputOriginal = "original"
	InputShrunk   = "shrunk"
	InputFault    = "fault"
	inputPromoted = "promoted"

	promotedFaultPrefix = "fault-"
	promotedFaultJoin   = "@"
)

var (
	generatedRow      = regexp.MustCompile(`^gen-(all|[1-9][0-9]*)-[1-9][0-9]*$`)
	generatedSequence = regexp.MustCompile(`^seq-(all|[1-9][0-9]*)-[1-9][0-9]*$`)
)

type Subject struct {
	Key      string `json:"key"`
	Table    string `json:"table,omitempty"`
	Sequence string `json:"sequence,omitempty"`
	Fault    string `json:"fault,omitempty"`
	Scenario string `json:"scenario,omitempty"`
	Case     string `json:"case,omitempty"`
}

func (s Subject) String() string {
	switch s.Key {
	case KeySequences:
		return "sequence " + s.Sequence + " case " + s.Case
	case KeyFaults:
		return "fault " + s.Fault + " on scenario " + s.Scenario
	case KeyDifferential:
		return "differential " + s.Table + " case " + s.Case
	}
	return "table " + s.Table + " case " + s.Case
}

func InputLabel(key, input string) string {
	switch {
	case input == InputFault:
		return "with the fault"
	case key == KeySequences:
		return input + " steps"
	}
	return input + " row"
}

type Replayed struct {
	Subject
	Status string      `json:"status"`
	Runs   []ReplayRun `json:"runs"`
	found  capture
}

type ReplayRun struct {
	Input     string         `json:"input"`
	Status    string         `json:"status"`
	Reason    string         `json:"reason,omitempty" said:"app"`
	Assertion *Assertion     `json:"assertion,omitempty"`
	Catch     *SequenceCatch `json:"catch,omitempty"`
	Step      string         `json:"step,omitempty"`
	Path      string         `json:"path,omitempty"`
}

type Promoted struct {
	Subject
	Input    string   `json:"input"`
	File     string   `json:"file"`
	Copy     []string `json:"copy,omitempty"`
	Rerun    string   `json:"rerun"`
	Reason   string   `json:"reason,omitempty" said:"app"`
	Findings []string `json:"findings,omitempty" said:"app"`
}

type capture struct {
	input string
	ce    *Counterexample
	seq   *SequenceCounterexample
	fault *FaultRun
	diff  *Difference
}

type Saved struct {
	Counterexamples []Counterexample
	Sequences       []SequenceCounterexample
	Faults          []FaultRun
	Differences     []Difference
}

func (s Saved) any() bool {
	return len(s.Counterexamples)+len(s.Sequences)+len(s.Faults)+len(s.Differences) > 0
}

func (s Saved) Check() error {
	for i, ce := range s.Counterexamples {
		where := fmt.Sprintf("counterexamples[%d]", i)
		if ce.Table == "" || ce.Case == "" || ce.Original.Row == "" || ce.Shrunk.Row == "" || ce.Assertion.Step == "" || ce.Assertion.Kind == "" {
			return fmt.Errorf("%s lacks its table, case, assertion or rows", where)
		}
		if err := savedIDs(where, ce.Specification, ce.Case, generatedRow, "table", ce.Table); err != nil {
			return err
		}
	}
	for i, ce := range s.Sequences {
		where := fmt.Sprintf("sequence_counterexamples[%d]", i)
		c := ce.Catch
		if ce.Sequence == "" || ce.From == "" || ce.Specification == "" || ce.Case == "" || len(ce.Original) == 0 || len(ce.Shrunk) == 0 ||
			c.Kind != CatchStep && c.Kind != CatchInvariant && c.Kind != CatchLog || c.Kind == CatchStep && c.Operation == "" ||
			c.Kind == CatchInvariant && c.Invariant == "" || c.Assertion.Kind == "" {
			return fmt.Errorf("%s lacks its sequence, template, specification, case, catch or steps", where)
		}
		if err := savedIDs(where, ce.Specification, ce.Case, generatedSequence, "sequence", ce.Sequence, "from", ce.From); err != nil {
			return err
		}
	}
	for i, fr := range s.Faults {
		where := fmt.Sprintf("faults.runs[%d]", i)
		if fr.Fault == "" || fr.Scenario == "" || fr.Step == "" || (fr.Expect != model.FaultExpectPass && fr.Expect != model.FaultExpectFail) ||
			fr.Expect == model.FaultExpectPass && (fr.Assertion == nil || fr.Assertion.Step == "" || fr.Assertion.Kind == "") {
			return fmt.Errorf("%s lacks its fault, scenario, step, expect or assertion", where)
		}
		if err := savedIDs(where, fr.Specification, "", nil, "fault", fr.Fault, "scenario", fr.Scenario); err != nil {
			return err
		}
	}
	for i, d := range s.Differences {
		where := fmt.Sprintf("differential.counterexamples[%d]", i)
		if d.Table == "" || d.Case == "" || d.Step == "" || d.Path == "" || d.Original.Row == "" || d.Shrunk.Row == "" {
			return fmt.Errorf("%s lacks its table, case, step, path or rows", where)
		}
		if err := savedIDs(where, d.Specification, d.Case, generatedRow, "table", d.Table); err != nil {
			return err
		}
	}
	if !s.any() {
		return errors.New("it holds no counterexample of cases, sequences, faults or differential, so there is nothing to replay")
	}
	return nil
}

func savedIDs(where, spec, id string, form *regexp.Regexp, fields ...string) error {
	if spec == "" || path.IsAbs(spec) || path.Clean(spec) != spec || spec == ".." || strings.HasPrefix(spec, "../") || strings.Contains(spec, `\`) {
		return fmt.Errorf("%s: specification %q isn't a clean path inside the repository", where, spec)
	}
	if form != nil && !form.MatchString(id) {
		return fmt.Errorf("%s: case %q isn't a case id discover generates", where, id)
	}
	for i := 0; i+1 < len(fields); i += 2 {
		if !model.ID.MatchString(fields[i+1]) {
			return fmt.Errorf("%s: %s %q isn't an id", where, fields[i], fields[i+1])
		}
	}
	return nil
}

func (rp *Replayed) settle() {
	rp.Status = DoesNotReproduce
	for _, in := range []string{InputShrunk, InputOriginal, InputFault} {
		for _, r := range rp.Runs {
			if r.Input == in && r.Status == Reproduces && rp.Status != Reproduces {
				rp.Status, rp.found.input = Reproduces, in
			}
		}
	}
	if rp.Status != Reproduces && slices.ContainsFunc(rp.Runs, func(r ReplayRun) bool { return r.Status == ReplayDiscarded }) {
		rp.Status = ReplayDiscarded
	}
}

func discardedRuns(why string, inputs ...string) []ReplayRun {
	out := make([]ReplayRun, len(inputs))
	for i, in := range inputs {
		out[i] = ReplayRun{Input: in, Status: ReplayDiscarded, Reason: why}
	}
	return out
}

func (e *engine) replay(ctx context.Context) {
	for _, ce := range e.p.Replay.Counterexamples {
		e.addReplay(e.replayCase(ce))
	}
	for _, ce := range e.p.Replay.Sequences {
		e.addReplay(e.replaySequence(ctx, ce))
	}
	for _, fr := range e.p.Replay.Faults {
		e.addReplay(e.replayFault(fr))
	}
	if e.reference != nil {
		for _, d := range e.p.Replay.Differences {
			e.addReplay(e.replayDifference(ctx, d))
		}
	}
}

func (e *engine) addReplay(rp Replayed) {
	rp.settle()
	e.out.Replayed = append(e.out.Replayed, rp)
	e.note("replayed %s: %s", rp.Subject, rp.Status)
}

func (e *engine) tableSpec(table, spec string) string {
	r, err := e.ref(table)
	if err != nil {
		return err.Error()
	}
	if spec != r.spec {
		return fmt.Sprintf("the report's specification %s doesn't hold table %s; %s does", spec, table, r.spec)
	}
	return ""
}

func (e *engine) fileColumns(table string) map[string]string {
	cols := map[string]string{}
	for _, cf := range e.p.Campaign.Cases {
		if cf.Table != table {
			continue
		}
		for name, d := range cf.Domains {
			if d.File != nil {
				cols[name] = d.File.From
			}
		}
	}
	return cols
}

func filePath(from, id, column string) string {
	return path.Join(path.Dir(from), filePrefix+id+"-"+column+path.Ext(from))
}

func (e *engine) bindRow(table, id string, saved Row) (Row, error) {
	cols := e.fileColumns(table)
	names := slices.Sorted(maps.Keys(cols))
	out := Row{Row: saved.Row}
	bound := map[string]bool{}
	for _, fl := range saved.Files {
		i := slices.IndexFunc(names, func(name string) bool { return filePath(cols[name], id, name) == fl.Path })
		if i < 0 {
			return Row{}, fmt.Errorf("file %q isn't the file discover writes for a file column of table %s", fl.Path, table)
		}
		col := names[i]
		if fl.Column != "" && fl.Column != col {
			return Row{}, fmt.Errorf("file %q is the file of column %s, not of column %q", fl.Path, col, fl.Column)
		}
		if bound[col] {
			return Row{}, fmt.Errorf("it has two files for column %s", col)
		}
		bound[col] = true
		fl.Column = col
		out.Files = append(out.Files, fl)
	}
	for _, name := range names {
		if !bound[name] {
			return Row{}, fmt.Errorf("it has no file for column %s, a file column of table %s", name, table)
		}
	}
	return out, nil
}

func (e *engine) replayCase(ce Counterexample) Replayed {
	rp := Replayed{Key: KeyCases, Table: ce.Table, Case: ce.Case}
	why := e.tableSpec(ce.Table, ce.Specification)
	bound := ce
	var err error
	if why == "" {
		if bound.Original, err = e.bindRow(ce.Table, ce.Case, ce.Original); err == nil {
			bound.Shrunk, err = e.bindRow(ce.Table, ce.Case, ce.Shrunk)
		}
		if err != nil {
			why = err.Error()
		}
	}
	if why != "" {
		rp.Runs = discardedRuns(why, InputOriginal, InputShrunk)
		return rp
	}
	rp.Runs = []ReplayRun{e.replayRow(bound, InputOriginal, bound.Original), e.replayRow(bound, InputShrunk, bound.Shrunk)}
	rp.found.ce = &bound
	return rp
}

func (o *Outcome) finishReplay(p Plan) {
	var parts []string
	repro, discarded, missing := 0, 0, 0
	part := func(key, one, many, original string, asked int) {
		if asked == 0 {
			return
		}
		n, r, d, only := 0, 0, 0, 0
		for _, rp := range o.Replayed {
			if rp.Key != key {
				continue
			}
			n++
			switch rp.Status {
			case Reproduces:
				r++
				if rp.found.input == InputOriginal {
					only++
				}
			case ReplayDiscarded:
				d++
				i := slices.IndexFunc(rp.Runs, func(r ReplayRun) bool { return r.Status == ReplayDiscarded })
				o.Inconclusive = append(o.Inconclusive, rp.String()+", "+InputLabel(rp.Key, rp.Runs[i].Input)+": discarded: "+rp.Runs[i].Reason)
			}
		}
		text := fmt.Sprintf("replayed %d of %d %s from %s: %d %s", n, asked, plural.Word(asked, one, many), p.ReplayFrom, r, plural.Word(r, "reproduces", "reproduce"))
		if only > 0 {
			text += fmt.Sprintf(", %d of them only with the %s, not the shrunk one", only, original)
		}
		if d > 0 {
			text += fmt.Sprintf(", %d discarded", d)
		}
		parts = append(parts, text)
		repro, discarded, missing = repro+r, discarded+d, missing+asked-n
	}
	s := p.Replay
	part(KeyCases, "counterexample of cases", "counterexamples of cases", "original row", len(s.Counterexamples))
	part(KeySequences, "sequence counterexample", "sequence counterexamples", "original steps", len(s.Sequences))
	part(KeyFaults, "fault counterexample", "fault counterexamples", "", len(s.Faults))
	part(KeyDifferential, "difference", "differences", "original row", len(s.Differences))
	o.Summary = strings.Join(parts, "; ")
	if o.dirty != "" {
		o.Inconclusive = append(o.Inconclusive, leftDirty+o.dirty)
	}
	if missing > 0 && o.Stopped == "" {
		o.Inconclusive = append(o.Inconclusive, fmt.Sprintf("%s of the report %s replayed", plural.Count(missing, "counterexample"), werent(missing)))
	}
	if o.Stopped != "" {
		o.Inconclusive = append(o.Inconclusive, o.Stopped)
	}
	switch {
	case repro > 0:
		o.ExitCode = 1
	case discarded > 0 || missing > 0 || o.Stopped != "" || o.dirty != "":
		o.ExitCode = 2
	}
	o.Complete = o.Stopped == "" && discarded == 0 && missing == 0 && o.dirty == ""
}

func (e *engine) promotable() []capture {
	var out []capture
	if e.p.replaying() {
		for _, rp := range e.out.Replayed {
			if rp.Status == Reproduces {
				out = append(out, rp.found)
			}
		}
		return out
	}
	for i := range e.out.Counterexamples {
		out = append(out, capture{input: InputShrunk, ce: &e.out.Counterexamples[i]})
	}
	for i := range e.out.SequenceCounterexamples {
		out = append(out, capture{input: InputShrunk, seq: &e.out.SequenceCounterexamples[i]})
	}
	if outcome := e.out.Faults; outcome != nil {
		for i := range outcome.Runs {
			if outcome.Runs[i].Verdict == VerdictCounterexample {
				out = append(out, capture{input: InputFault, fault: &outcome.Runs[i]})
			}
		}
	}
	if do := e.out.Differential; do != nil && e.reference != nil {
		for i := range do.Counterexamples {
			out = append(out, capture{input: InputShrunk, diff: &do.Counterexamples[i]})
		}
	}
	return out
}

func (e *engine) promote(ctx context.Context) {
	if e.p.Promote == "" {
		return
	}
	for _, c := range e.promotable() {
		var pr Promoted
		switch {
		case c.ce != nil:
			ce := *c.ce
			if c.input == InputOriginal {
				ce.Shrunk = ce.Original
			}
			pr = e.promoteRow(ce, c.input)
		case c.seq != nil:
			ce := *c.seq
			if c.input == InputOriginal {
				ce.Shrunk = ce.Original
			}
			pr = e.promoteSequence(ctx, ce, c.input)
		case c.fault != nil:
			pr = e.promoteFault(*c.fault)
		case c.diff != nil:
			d := *c.diff
			if c.input == InputOriginal {
				d.Shrunk = d.Original
			}
			pr = e.promoteDifference(ctx, d, c.input)
		}
		e.out.Promoted = append(e.out.Promoted, pr)
		e.note("promoted %s to %s; run again from the file: %s", pr.Subject, pr.File, pr.Rerun)
	}
}

func (e *engine) promotePath(name string) (string, error) {
	p := filepath.Join(e.p.Promote, name)
	if name == "" || strings.ContainsAny(name, `/\`) || filepath.Dir(p) != filepath.Clean(e.p.Promote) {
		return "", fmt.Errorf("%q isn't a file name in %s", name, e.p.Promote)
	}
	return p, nil
}

func promotedFaultName(fault, scenario string) string {
	return promotedFaultPrefix + fault + promotedFaultJoin + scenario + ".yaml"
}

func werent(n int) string {
	if n == 1 {
		return "wasn't"
	}
	return "weren't"
}
