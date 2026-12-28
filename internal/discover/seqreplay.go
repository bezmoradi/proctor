package discover

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"proctor/internal/expr"
	"proctor/internal/model"
)

const maxPromotedFindings = 5

func (e *engine) bindSequence(ce SequenceCounterexample) (*seqEntry, string) {
	i := slices.IndexFunc(e.p.Campaign.Sequences, func(s model.Sequence) bool { return s.ID == ce.Sequence })
	if i < 0 {
		return nil, "the campaign has no sequence entry " + ce.Sequence
	}
	cfg := e.p.Campaign.Sequences[i]
	if cfg.From != ce.From {
		return nil, "sequence entry " + cfg.ID + " is made from " + cfg.From + ", not " + ce.From
	}
	en, why := e.seqEntry(cfg)
	if why != "" {
		return nil, why
	}
	if en.rep.Specification != ce.Specification {
		return nil, "the report's specification " + ce.Specification + " doesn't hold scenario " + ce.From + "; " + en.rep.Specification + " does"
	}
	return en, ""
}

func (e *engine) replaySequence(ctx context.Context, ce SequenceCounterexample) Replayed {
	rp := Replayed{Key: KeySequences, Sequence: ce.Sequence, Case: ce.Case}
	en, why := e.bindSequence(ce)
	if why != "" {
		rp.Runs = discardedRuns(why, InputShrunk, InputOriginal)
		return rp
	}
	rp.Runs = []ReplayRun{e.replaySteps(ctx, en, ce, InputShrunk, ce.Shrunk), e.replaySteps(ctx, en, ce, InputOriginal, ce.Original)}
	rp.found.seq = &ce
	return rp
}

func (e *engine) replaySteps(ctx context.Context, en *seqEntry, ce SequenceCounterexample, input string, ops []string) ReplayRun {
	out := ReplayRun{Input: input}
	why := ""
	for i, tok := range ops {
		if op := opOf(tok); !slices.Contains(en.cfg.Operations, op) {
			why = fmt.Sprintf("step %d, %s, isn't one of sequence entry %s's operations", i+1, op, en.cfg.ID)
			break
		}
	}
	if why == "" {
		why = en.check(ops)
	}
	if why == "" {
		if sc, err := en.compose(ce.Case, ops); err != nil {
			why = err.Error()
		} else {
			why = e.capturedInSequence(sc.Steps, ops, ce.Catch)
		}
	}
	if why != "" {
		out.Status, out.Reason = ReplayDiscarded, why
		return out
	}
	r, cs := e.runSequence(ctx, en, ce.Case, ops, ce.Catch.Kind == CatchInvariant)
	saved := e.savedCatch(ce)
	e.shapes.learn(catchAssertions(saved), catchAssertions(cs))
	same, reproduced := amongCatches(cs, saved[0])
	other := cmp.Or(otherMessage(ce.Catch.Assertion, catchAssertions(cs)), ce.Catch.notJudged(r.unjudged))
	switch {
	case reproduced:
		out.Status, out.Catch = Reproduces, &same
	case other != "":
		out.Status, out.Catch, out.Reason = ReplayDiscarded, &cs[0], other
	case len(cs) > 0:
		out.Status, out.Catch, out.Reason = DoesNotReproduce, &cs[0], "another assertion failed"
	case r.status == runHeld:
		out.Status = DoesNotReproduce
	default:
		out.Status, out.Reason = ReplayDiscarded, r.reason
	}
	return out
}

func (e *engine) capturedInSequence(steps []model.Step, ops []string, c SequenceCatch) string {
	if c.Kind == CatchInvariant || c.Assertion.OnLog() {
		return e.capturedOutside(c.Invariant, c.Assertion)
	}
	why := "the captured sequence has no step " + c.Operation + cantTell
	for i := range steps {
		if opOf(ops[i]) != c.Operation {
			continue
		}
		if why = capturedBy(&steps[i], "step "+c.Operation, c.Assertion); why == "" {
			break
		}
	}
	return why
}

var repeatedStep = regexp.MustCompile(`\.[0-9]+$`)

func (c SequenceCatch) notJudged(unjudged []string) string {
	ops := make([]string, 0, 2*len(unjudged))
	for _, id := range unjudged {
		ops = append(ops, id, repeatedStep.ReplaceAllString(id, ""))
	}
	a := c.Assertion
	a.Step = c.Operation
	return notJudged(c.Invariant, a, ops)
}

func (e *engine) savedCatch(ce SequenceCounterexample) []SequenceCatch {
	out := append([]SequenceCatch{ce.Catch}, ce.Others...)
	for i := range out {
		out[i].Assertion.shapes = &e.shapes
	}
	return out
}

func (e *engine) promoteSequence(ctx context.Context, ce SequenceCounterexample, input string) Promoted {
	pr := Promoted{Key: KeySequences, Sequence: ce.Sequence, Case: ce.Case, Input: input}
	file, err := e.promotePath(ce.Case + ".yaml")
	var data []byte
	if err == nil {
		pr.File = file
		data, err = e.promotedSequence(ce)
	}
	if err == nil {
		err = writeNew(file, data)
	}
	if err != nil {
		pr.Rerun, pr.Reason = ReplayDiscarded, err.Error()
		return pr
	}
	e.rerunPromotedSequence(ctx, ce, &pr)
	return pr
}

type promotedScenarios struct {
	Specification string      `yaml:"specification"`
	Scenarios     []yaml.Node `yaml:"scenarios"`
}

func (e *engine) specDoc(spec string) (*yaml.Node, *yaml.Node, error) {
	data, err := os.ReadFile(filepath.Join(e.dir, filepath.FromSlash(spec)))
	if err != nil {
		return nil, nil, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, nil, err
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, nil, fmt.Errorf("%s isn't a mapping", spec)
	}
	list := field(doc.Content[0], "scenarios")
	if list == nil || list.Kind != yaml.SequenceNode {
		return nil, nil, fmt.Errorf("%s has no scenarios list", spec)
	}
	return &doc, list, nil
}

func setField(n *yaml.Node, key, value string) {
	if v := field(n, key); v != nil {
		v.Kind, v.Tag, v.Value, v.Style, v.Content = yaml.ScalarNode, "!!str", value, 0, nil
		return
	}
	n.Content = append(n.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value})
}

func dropField(n *yaml.Node, key string) {
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			n.Content = slices.Delete(n.Content, i, i+2)
			return
		}
	}
}

func (e *engine) promotedSequence(ce SequenceCounterexample) ([]byte, error) {
	en, why := e.bindSequence(ce)
	if why != "" {
		return nil, errors.New(why)
	}
	bound, err := en.compose(ce.Case, ce.Shrunk)
	if err != nil {
		return nil, err
	}
	_, list, err := e.specDoc(ce.Specification)
	if err != nil {
		return nil, err
	}
	var tpl *yaml.Node
	for _, n := range list.Content {
		if id := field(n, "id"); id != nil && id.Value == ce.From {
			tpl = n
		}
	}
	if tpl == nil {
		return nil, fmt.Errorf("%s has no scenario %s", ce.Specification, ce.From)
	}
	steps := field(tpl, "steps")
	if steps == nil || steps.Kind != yaml.SequenceNode {
		return nil, fmt.Errorf("scenario %s has no steps list", ce.From)
	}
	byID := map[string]*yaml.Node{}
	for _, st := range steps.Content {
		if id := field(st, "id"); id != nil {
			byID[id.Value] = st
		}
	}
	sc := copyNode(tpl)
	setField(sc, "id", ce.Case)
	setField(sc, "name", ce.Sequence+" from "+ce.From+": "+strings.Join(ce.Shrunk, ", "))
	dropField(sc, "transcript")
	dropField(sc, "approved_log")
	out := field(sc, "steps")
	out.Content = nil
	for i, id := range composedIDs(ce.Shrunk) {
		op := opOf(ce.Shrunk[i])
		src := byID[op]
		if src == nil {
			return nil, fmt.Errorf("scenario %s has no step %s", ce.From, op)
		}
		st := copyNode(src)
		setField(st, "id", id)
		if err := en.bindNode(st, op, bound.Steps[i]); err != nil {
			return nil, err
		}
		if bound.Steps[i].Expect != en.ops[op].step.Expect {
			if err := setNode(st, "expect", bound.Steps[i].Expect); err != nil {
				return nil, err
			}
		}
		out.Content = append(out.Content, st)
	}
	return encodeYAML(promotedScenarios{Specification: ce.Specification, Scenarios: []yaml.Node{*sc}})
}

func setNode(n *yaml.Node, key string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("%s can't be written: %w", key, err)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil || len(doc.Content) != 1 {
		return fmt.Errorf("%s can't be written as YAML: %v", key, err)
	}
	val := *doc.Content[0]
	plainStyle(&val)
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			n.Content[i+1] = &val
			return nil
		}
	}
	n.Content = append(n.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, &val)
	return nil
}

func (en *seqEntry) bindNode(st *yaml.Node, op string, bound model.Step) error {
	with := field(st, "with")
	for _, name := range en.argNames(op) {
		p, err := expr.ParsePath(en.cfg.Arguments[op][name])
		if err != nil {
			return err
		}
		v, err := p.ValueAt(bound.With)
		if err != nil {
			return fmt.Errorf("step %s: with %w", bound.ID, err)
		}
		n := with
		for _, sg := range p.Segments() {
			switch {
			case n == nil:
			case sg.IsIndex && n.Kind == yaml.SequenceNode && sg.Index < len(n.Content):
				n = n.Content[sg.Index]
			case !sg.IsIndex:
				n = field(n, sg.Name)
			default:
				n = nil
			}
		}
		if n == nil {
			return fmt.Errorf("step %s: with has no value at %s to replace", bound.ID, p.String())
		}
		var val yaml.Node
		if err := val.Encode(v); err != nil {
			return fmt.Errorf("step %s: %w", bound.ID, err)
		}
		*n = val
	}
	return nil
}

func plainStyle(n *yaml.Node) {
	if n.Kind == yaml.MappingNode || n.Kind == yaml.SequenceNode {
		n.Style = yaml.FlowStyle
	} else if n.Style == yaml.DoubleQuotedStyle && n.Tag == "!!str" {
		n.Style = 0
	}
	for _, c := range n.Content {
		plainStyle(c)
	}
}

func (e *engine) rerunPromotedSequence(ctx context.Context, ce SequenceCounterexample, pr *Promoted) {
	fail := func(reason string) { pr.Rerun, pr.Reason = ReplayDiscarded, reason }
	data, err := os.ReadFile(pr.File)
	if err != nil {
		fail(err.Error())
		return
	}
	var pf promotedScenarios
	if err := yaml.Unmarshal(data, &pf); err != nil {
		fail("the promoted file doesn't parse: " + err.Error())
		return
	}
	if len(pf.Scenarios) != 1 || pf.Specification != ce.Specification {
		fail("the promoted file doesn't hold one scenario of " + ce.Specification)
		return
	}
	doc, list, err := e.specDoc(ce.Specification)
	if err != nil {
		fail(err.Error())
		return
	}
	list.Content = append(list.Content, &pf.Scenarios[0])
	data, err = encodeYAML(doc)
	if err != nil {
		fail(err.Error())
		return
	}
	rep := e.load(map[string][]byte{ce.Specification: data})
	for _, f := range rep.Findings {
		if f.Path == ce.Specification && strings.Contains(f.Message, ce.Case) && len(pr.Findings) < maxPromotedFindings {
			pr.Findings = append(pr.Findings, strings.TrimSpace(f.Rule+" "+f.Message))
		}
	}
	var ref scenarioRef
	for _, sf := range rep.Specs {
		if sf.Path != ce.Specification {
			continue
		}
		for i := range sf.Spec.Scenarios {
			if sf.Spec.Scenarios[i].ID == ce.Case {
				ref = scenarioRef{path: sf.Path, spec: sf.Spec, sc: &sf.Spec.Scenarios[i]}
			}
		}
	}
	if ref.sc == nil {
		fail("proctor validate didn't read the promoted scenario: " + firstFinding(rep))
		return
	}
	en, why := e.bindSequence(ce)
	if why != "" {
		fail(why)
		return
	}
	r, cs := en.judged(e.runScenario(ctx, ref, *ref.sc, true), ce.Shrunk)
	pr.Rerun = DoesNotReproduce
	saved := e.savedCatch(ce)
	e.shapes.learn(catchAssertions(saved), catchAssertions(cs))
	_, reproduced := amongCatches(cs, saved[0])
	other := cmp.Or(otherMessage(ce.Catch.Assertion, catchAssertions(cs)), ce.Catch.notJudged(r.unjudged))
	switch {
	case reproduced:
		pr.Rerun = Reproduces
	case other != "":
		pr.Rerun, pr.Reason = ReplayDiscarded, other
	case r.status == runFailed:
		pr.Reason = "another assertion failed: " + r.fails[0].Where() + ": " + r.fails[0].Message
	case r.status == runCaught:
		pr.Reason = "another environment invariant failed: " + r.fails[0].Invariant
	case r.status != runHeld:
		pr.Rerun, pr.Reason = ReplayDiscarded, r.reason
	}
}
