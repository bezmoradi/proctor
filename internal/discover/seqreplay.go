package discover

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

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
	for i, op := range ops {
		if !slices.Contains(en.cfg.Operations, op) {
			why = fmt.Sprintf("step %d, %s, isn't one of sequence entry %s's operations", i+1, op, en.cfg.ID)
			break
		}
	}
	if why == "" {
		why = en.check(ops)
	}
	if why != "" {
		out.Status, out.Reason = ReplayDiscarded, why
		return out
	}
	r, c := e.runSequence(ctx, en, ce.Case, ops, true)
	switch {
	case c != nil && c.same(ce.Catch):
		out.Status, out.Catch = Reproduces, c
	case c != nil:
		out.Status, out.Catch, out.Reason = DoesNotReproduce, c, "another assertion failed"
	case r.status == runHeld:
		out.Status = DoesNotReproduce
	default:
		out.Status, out.Reason = ReplayDiscarded, r.reason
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
		src := byID[ce.Shrunk[i]]
		if src == nil {
			return nil, fmt.Errorf("scenario %s has no step %s", ce.From, ce.Shrunk[i])
		}
		st := copyNode(src)
		setField(st, "id", id)
		out.Content = append(out.Content, st)
	}
	return encodeYAML(promotedScenarios{Specification: ce.Specification, Scenarios: []yaml.Node{*sc}})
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
	r := e.runScenario(ctx, ref, *ref.sc, true)
	pr.Rerun = DoesNotReproduce
	switch r.status {
	case runFailed:
		pos := slices.Index(composedIDs(ce.Shrunk), r.step)
		if pos >= 0 && (SequenceCatch{Kind: CatchStep, Operation: ce.Shrunk[pos], Assertion: r.sig}).same(ce.Catch) {
			pr.Rerun = Reproduces
		} else {
			pr.Reason = "another assertion failed: step " + r.step + ": " + r.sig.Message
		}
	case runCaught:
		c := r.catches[0]
		if (SequenceCatch{Kind: CatchInvariant, Invariant: c.Invariant, Assertion: c.Assertion}).same(ce.Catch) {
			pr.Rerun = Reproduces
		} else {
			pr.Reason = "another environment invariant failed: " + c.Invariant
		}
	case runHeld:
	default:
		pr.Rerun, pr.Reason = ReplayDiscarded, r.reason
	}
}
