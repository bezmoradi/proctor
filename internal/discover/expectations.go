package discover

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"regexp/syntax"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/expr"
	"proctor/internal/model"
	"proctor/internal/runner"
)

const (
	ExpectationKilled        = "killed"
	ExpectationChecksNothing = "checks_nothing"
	ExpectationNotMutated    = "not_mutated"
	ExpectationInconclusive  = "inconclusive"

	BoundAtMost = "at_most"

	mutantMark = "~"

	opValue   = "value"
	opText    = "text"
	opPattern = "pattern"
	opUp      = "up"
	opDown    = "down"

	notMutatedNever    = "a never step's expect says what must never hold, and a correct application shows the changed value no more than the written one, so a mutant that still passes says nothing"
	notMutatedAbsence  = "it names what must not be there, and a correct application shows the changed value no more than the written one, so a mutant that still passes says nothing"
	notMutatedNoValue  = "it claims only that the path is there or not, with no value to change while keeping the matcher"
	notMutatedRef      = "the value is a ${...} reference, which has no value in the specification to change"
	baselineNotPassed  = "the scenario didn't pass unchanged, so no mutant of it can be judged: "
	neverFails         = "a list never has fewer than 0 elements, so this bound can't fail; raise it, or remove it"
	lengthAtMostZero   = "no length is below 0, so there is no smaller bound to change it to; write length: 0, which says the same and can be tested"
	countLikeBound     = "the changed bound failed only because the value was close to it: every count meets the bound as written, and nothing shows that this value can be negative. If it can't, raise the bound or remove it; if it can, as a balance can, keep it"
	countLikePattern   = "the changed pattern failed only because the number is short: every count meets the pattern as written, and nothing shows that this value can be anything else. Expect the number itself, a bound or a narrower pattern"
	refusesSomeText    = "the pattern has no text to change, and the scenario still passes when it needs one more character, but as written it refuses some text, such as one that is much shorter or longer or holds another character, so this change can't show whether it checks anything"
	mutantPassed       = "the scenario still passed with this expectation changed"
	mutantFailedOther  = "the scenario failed on another assertion than the changed one: "
	mutantNotDecided   = "the run didn't decide the changed assertion: "
	mutantRefusedCheck = "proctor validate refuses the specification with this expectation changed: "
	mutantRefusedRun   = "the run refuses the specification with this expectation changed, so no mutant ran: "
)

type ExpectationsOutcome struct {
	Killed        int                   `json:"killed"`
	ChecksNothing int                   `json:"checks_nothing"`
	NotMutated    int                   `json:"not_mutated"`
	Inconclusive  int                   `json:"inconclusive"`
	Baselines     []ExpectationBaseline `json:"baselines"`
	Results       []Expectation         `json:"results"`
}

type ExpectationBaseline struct {
	Scenario      string     `json:"scenario"`
	Specification string     `json:"specification"`
	Status        string     `json:"status"`
	Assertion     *Assertion `json:"assertion,omitempty"`
	Reason        string     `json:"reason,omitempty" said:"app"`
	FailedWith
}

type Expectation struct {
	Scenario      string     `json:"scenario"`
	Specification string     `json:"specification"`
	Step          string     `json:"step"`
	Matcher       string     `json:"matcher"`
	Path          string     `json:"path"`
	Claim         *int       `json:"claim,omitempty"`
	Bound         string     `json:"bound,omitempty"`
	Original      string     `json:"original,omitempty" said:"app"`
	Mutated       string     `json:"mutated,omitempty" said:"app"`
	Status        string     `json:"status"`
	Reason        string     `json:"reason,omitempty" said:"app"`
	Assertion     *Assertion `json:"assertion,omitempty"`
	Others        []Failure  `json:"other_failures,omitempty"`
}

type claimSite struct {
	step    int
	stepID  string
	matcher string
	path    string
	claim   *int
	bound   string
	shown   *yaml.Node
	node    *yaml.Node
	op      string
	why     string
	nothing string
}

const (
	everyLengthTo = 40
	longestCount  = 2000
)

var counts = countsOfManyLengths()

func countsOfManyLengths() []json.Number {
	list := []json.Number{"0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "10"}
	digits := strings.Repeat("1234567890", longestCount/10+1)
	for n := 2; n <= everyLengthTo; n++ {
		list = append(list, json.Number(digits[:n]))
	}
	return append(list, json.Number(digits[:longestCount]))
}

func (e *engine) runExpectations() {
	ids := e.p.Campaign.Expectations
	if ids == nil {
		return
	}
	eo := &ExpectationsOutcome{Baselines: []ExpectationBaseline{}, Results: []Expectation{}}
	e.out.Expectations = eo
	for _, id := range ids {
		before := len(eo.Results)
		e.expectationsOf(id, eo)
		counts := map[string]int{}
		for _, r := range eo.Results[before:] {
			counts[r.Status]++
		}
		e.note("expectations %s: %d killed, %d checks nothing, %d not mutated, %d inconclusive", id, counts[ExpectationKilled], counts[ExpectationChecksNothing], counts[ExpectationNotMutated], counts[ExpectationInconclusive])
	}
	for _, r := range eo.Results {
		switch r.Status {
		case ExpectationKilled:
			eo.Killed++
		case ExpectationChecksNothing:
			eo.ChecksNothing++
		case ExpectationNotMutated:
			eo.NotMutated++
		default:
			eo.Inconclusive++
		}
	}
}

func (e *engine) expectationsOf(id string, eo *ExpectationsOutcome) {
	ref, ok := e.scenarios[id]
	base := ExpectationBaseline{Scenario: id}
	if !ok {
		base.Status, base.Reason = rowDiscarded, "no listed specification has a scenario "+id
		eo.Baselines = append(eo.Baselines, base)
		return
	}
	base.Specification = ref.path
	if ref.sc.Case != nil {
		base.Status, base.Reason = rowDiscarded, id+" is a case of table "+ref.sc.Case.Table+", whose expectations are the table's"
		eo.Baselines = append(eo.Baselines, base)
		return
	}
	file := filepath.Join(e.dir, filepath.FromSlash(ref.path))
	original, err := os.ReadFile(file)
	if err != nil {
		base.Status, base.Reason = rowDiscarded, "its specification can't be read in the copy: "+err.Error()
		eo.Baselines = append(eo.Baselines, base)
		return
	}
	_, sites, err := claimSites(original, id)
	if err != nil {
		base.Status, base.Reason = rowDiscarded, err.Error()
		eo.Baselines = append(eo.Baselines, base)
		return
	}
	r := e.runScenario(e.wall, ref, *ref.sc, false)
	switch r.status {
	case runHeld:
		base.Status = rowPassed
	case runFailed:
		base.Status, base.Assertion, base.FailedWith = rowFailed, &r.fails[0].Assertion, besides(r.fails, r.fails[0], r.skipped)
	case runCaught:
		base.Status, base.Reason = rowDiscarded, leftReason(r.fails, r.skipped)
	default:
		base.Status, base.Reason = r.status, r.reason
	}
	eo.Baselines = append(eo.Baselines, base)
	for k, s := range sites {
		x, err := e.describeSite(ref, s)
		switch {
		case err != nil:
			x.Status, x.Reason = ExpectationInconclusive, err.Error()
		case base.Status != rowPassed:
			x.Status, x.Reason = ExpectationInconclusive, baselineNotPassed+baselineWhy(base)
		case s.why != "":
			x.Status, x.Reason = ExpectationNotMutated, s.why
		case s.nothing != "":
			x.Status, x.Reason = ExpectationChecksNothing, s.nothing
		default:
			e.mutant(ref, file, original, k, &x)
		}
		eo.Results = append(eo.Results, x)
	}
}

func baselineWhy(b ExpectationBaseline) string {
	if a := b.Assertion; a != nil {
		return failedLine(*a) + othersText(b.Others)
	}
	return b.Status + ": " + b.Reason
}

func (e *engine) describeSite(ref scenarioRef, s claimSite) (Expectation, error) {
	x := Expectation{Scenario: ref.sc.ID, Specification: ref.path, Step: s.stepID, Matcher: s.matcher, Path: s.path, Claim: s.claim, Bound: s.bound}
	if s.shown != nil {
		shown, err := shownValue(s.shown)
		if err != nil {
			return x, fmt.Errorf("its expected value: %w", err)
		}
		x.Original = e.p.Show(shown)
	}
	return x, nil
}

func shownValue(n *yaml.Node) (string, error) {
	c := copyNode(n)
	var quote func(*yaml.Node)
	quote = func(m *yaml.Node) {
		switch m.Kind {
		case yaml.ScalarNode:
			if m.ShortTag() == "!!str" {
				m.Style = yaml.DoubleQuotedStyle
			}
		case yaml.MappingNode:
			for i := 1; i < len(m.Content); i += 2 {
				quote(m.Content[i])
			}
		case yaml.SequenceNode:
			for _, v := range m.Content {
				quote(v)
			}
		}
	}
	quote(c)
	return flow(c)
}

func (e *engine) mutant(ref scenarioRef, file string, original []byte, k int, x *Expectation) {
	doc, sites, err := claimSites(original, ref.sc.ID)
	if err != nil || k >= len(sites) {
		x.Status, x.Reason = ExpectationInconclusive, fmt.Sprintf("the specification no longer gives this expectation: %v", err)
		return
	}
	s := sites[k]
	if s.node == nil {
		x.Status, x.Reason = ExpectationNotMutated, "the specification gives no value here to change"
		return
	}
	written := copyNode(s.node)
	if why := mutate(s); why != "" {
		x.Status, x.Reason = ExpectationNotMutated, why
		return
	}
	mutated, err := shownValue(s.shown)
	if err != nil {
		x.Status, x.Reason = ExpectationInconclusive, "its changed value: "+err.Error()
		return
	}
	x.Mutated = e.p.Show(mutated)
	if why := e.haltReason(e.wall); why != "" {
		x.Status, x.Reason = ExpectationInconclusive, "not run: "+why
		return
	}
	data, err := encodeYAML(doc)
	if err != nil {
		x.Status, x.Reason = ExpectationInconclusive, "the changed specification can't be written: "+err.Error()
		return
	}
	if err := os.WriteFile(file, data, 0o644); err != nil {
		x.Status, x.Reason = ExpectationInconclusive, "the changed specification can't be written into the copy: "+err.Error()
		e.restoreSpec(file, original)
		return
	}
	defer e.restoreSpec(file, original)
	rep := e.load(nil)
	if rep.ExitCode() != 0 {
		x.Status, x.Reason = ExpectationNotMutated, mutantRefusedCheck+firstFinding(rep)
		return
	}
	specs := specAt(rep.Specs, ref.path)
	if len(specs) != 1 {
		x.Status, x.Reason = ExpectationInconclusive, "the changed specification isn't listed in the manifest any more"
		return
	}
	i := slices.IndexFunc(specs[0].Spec.Scenarios, func(sc model.Scenario) bool { return sc.ID == ref.sc.ID })
	if i < 0 {
		x.Status, x.Reason = ExpectationInconclusive, "the changed specification has no scenario "+ref.sc.ID
		return
	}
	spec := *specs[0].Spec
	spec.Scenarios = []model.Scenario{spec.Scenarios[i]}
	out, err := e.runOn(e.wall, side{dir: e.dir, env: e.env, run: e.p.Run}, rep, []runner.SpecFile{{Path: ref.path, Spec: &spec}}, false)
	if err != nil {
		if reason, ok := refusedByDrivers(err); ok {
			x.Status, x.Reason = ExpectationNotMutated, mutantRefusedRun+reason
			return
		}
		x.Status, x.Reason = ExpectationInconclusive, e.cantRun("the scenarios with a changed expectation couldn't run", err)
		return
	}
	e.judgeMutant(out, ref, s, written, x)
}

func (e *engine) restoreSpec(file string, original []byte) {
	if err := os.WriteFile(file, original, 0o644); err != nil && e.stop == "" {
		e.stop = "the specification changed for a mutant couldn't be put back in the copy, so no later run can be trusted: " + err.Error()
	}
}

func (e *engine) judgeMutant(out *runner.Outcome, ref scenarioRef, s claimSite, written *yaml.Node, x *Expectation) {
	r := e.judgeState(out, ref.sc.ID)
	switch r.status {
	case runHeld:
		x.Status, x.Reason = ExpectationChecksNothing, mutantPassed
		if s.op == opPattern && refusesText(written.Value) {
			x.Status, x.Reason = ExpectationNotMutated, refusesSomeText
		}
		return
	case runCaught:
		x.Status, x.Reason = ExpectationInconclusive, leftReason(r.fails, r.skipped)
		return
	case runFailed:
	default:
		x.Status, x.Reason = ExpectationInconclusive, mutantNotDecided+r.status+": "+r.reason
		return
	}
	i := slices.IndexFunc(out.Scenarios, func(sc runner.ScenarioResult) bool { return sc.ID == ref.sc.ID })
	var verification []runner.StepResult
	for _, st := range out.Scenarios[i].Steps {
		if st.Phase == runner.PhaseVerification {
			verification = append(verification, st)
		}
	}
	failed := slices.IndexFunc(verification, func(st runner.StepResult) bool { return st.Result != runner.Pass })
	other := r.fails[0].Assertion
	if len(verification) == len(ref.sc.Steps) && failed == s.step {
		for _, a := range verification[failed].Assertions {
			if a.Result == runner.Fail && a.Kind == s.matcher && a.Target == s.path && sameClaim(a.Claim, s.claim) {
				why, err := everyCountMeets(s.matcher, written, a.Actual)
				switch {
				case err != nil:
					x.Status, x.Reason = ExpectationInconclusive, "its value as written: "+err.Error()
				case why != "":
					x.Status, x.Reason = ExpectationNotMutated, why
				default:
					sig := e.assertion(s.stepID, a)
					x.Status, x.Assertion = ExpectationKilled, &sig
					x.Others = ownFailuresBut(r.fails, sig)
				}
				return
			}
		}
	}
	x.Status, x.Reason, x.Assertion, x.Others = ExpectationInconclusive, mutantFailedOther+failedLine(other), &other, ownFailuresBut(r.fails, other)
}

func ownFailuresBut(fails []Failure, shown Assertion) []Failure {
	return slices.DeleteFunc(slices.Clone(fails), func(f Failure) bool { return !f.ownFailure() || f.key() == Failure{Assertion: shown}.key() })
}

func everyCountMeets(matcher string, written *yaml.Node, observed any) (string, error) {
	why := ""
	switch matcher {
	case "at_least":
		why = countLikeBound
	case "matches":
		why = countLikePattern
	default:
		return "", nil
	}
	n, isNumber := expr.Number(observed)
	switch {
	case isNumber && n.Sign() < 0:
		return "", nil
	case matcher == "matches" && (!isNumber || !n.IsInt()):
		return "", nil
	}
	var want any
	if err := written.Decode(&want); err != nil {
		return "", err
	}
	var pattern *regexp.Regexp
	if text, isText := want.(string); isText {
		var err error
		if pattern, err = model.MatchPattern(text); err != nil {
			return "", err
		}
	}
	for _, count := range counts {
		if expr.Decide(matcher, want, count, pattern) != expr.Holds {
			return "", nil
		}
	}
	return why, nil
}

func failedLine(a Assertion) string {
	return a.Where() + " failed: " + a.Label() + ": " + a.Message
}

func sameClaim(a, b *int) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func claimSites(data []byte, id string) (*yaml.Node, []claimSite, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, nil, fmt.Errorf("its specification doesn't parse: %v", err)
	}
	if len(doc.Content) == 0 {
		return nil, nil, errors.New("its specification is empty")
	}
	var sc *yaml.Node
	if list := field(doc.Content[0], "scenarios"); list != nil {
		for _, n := range list.Content {
			if f := field(n, "id"); f != nil && f.Value == id {
				sc = n
			}
		}
	}
	if sc == nil {
		return nil, nil, errors.New("its specification has no scenario " + id + " in its scenarios list")
	}
	var sites []claimSite
	if steps := field(sc, "steps"); steps != nil {
		for i, st := range steps.Content {
			stepID := ""
			if f := field(st, "id"); f != nil {
				stepID = f.Value
			}
			why := ""
			if field(st, "never") != nil {
				why = notMutatedNever
			}
			if ex := field(st, "expect"); ex != nil {
				sites = append(sites, expectSites(ex, i, stepID, why)...)
			}
		}
	}
	return &doc, sites, nil
}

func expectSites(ex *yaml.Node, step int, stepID string, why string) []claimSite {
	if ex.Kind != yaml.MappingNode {
		return nil
	}
	var out []claimSite
	add := func(s claimSite) {
		s.step, s.stepID = step, stepID
		if why != "" {
			s.why = why
		}
		out = append(out, s)
	}
	for i := 0; i+1 < len(ex.Content); i += 2 {
		matcher, body := ex.Content[i].Value, ex.Content[i+1]
		switch matcher {
		case "present", "absent":
			for _, p := range body.Content {
				add(claimSite{matcher: matcher, path: p.Value, why: notMutatedNoValue})
			}
			continue
		}
		if body.Kind != yaml.MappingNode {
			continue
		}
		for j := 0; j+1 < len(body.Content); j += 2 {
			path, v := body.Content[j].Value, body.Content[j+1]
			base := claimSite{matcher: matcher, path: path, shown: v, node: v}
			switch matcher {
			case "equal", "unordered":
				base.op = opValue
				add(base)
			case "keys":
				base.op = opText
				if v.Kind == yaml.SequenceNode && len(v.Content) > 0 {
					base.node = v.Content[len(v.Content)-1]
				}
				add(base)
			case "matches":
				base.op = opPattern
				add(base)
			case "at_least":
				base.op = opUp
				add(base)
			case "at_most":
				base.op = opDown
				add(base)
			case "length":
				if v.Kind != yaml.MappingNode {
					base.op = opUp
					add(base)
					continue
				}
				for b := 0; b+1 < len(v.Content); b += 2 {
					s := base
					s.bound, s.shown, s.node = v.Content[b].Value, v.Content[b+1], v.Content[b+1]
					s.op = opUp
					zero := isZero(s.node)
					switch {
					case s.bound == BoundAtMost && zero:
						s.why = lengthAtMostZero
					case s.bound == BoundAtMost:
						s.op = opDown
					case zero:
						s.nothing = neverFails
					}
					add(s)
				}
			case "contains":
				for _, s := range listClaims(base, containsTexts(v)) {
					s.op = opText
					add(s)
				}
			case "any":
				for _, s := range listClaims(base, v) {
					s.op = opValue
					add(s)
				}
			case "count":
				for _, s := range listClaims(base, v) {
					s.op = opUp
					s.node = field(s.shown, "is")
					add(s)
				}
			default:
				base.why = notMutatedAbsence
				add(base)
			}
		}
	}
	return out
}

func isZero(n *yaml.Node) bool {
	var v any
	if n.Decode(&v) != nil {
		return false
	}
	number, ok := expr.Number(v)
	return ok && number.Sign() == 0
}

func containsTexts(v *yaml.Node) *yaml.Node {
	if v.Kind == yaml.MappingNode && len(v.Content) == 2 {
		return v.Content[1]
	}
	return v
}

func listClaims(base claimSite, v *yaml.Node) []claimSite {
	if v.Kind != yaml.SequenceNode {
		s := base
		s.shown, s.node = v, v
		return []claimSite{s}
	}
	out := make([]claimSite, len(v.Content))
	for i, c := range v.Content {
		s := base
		s.claim = &i
		s.shown, s.node = c, c
		out[i] = s
	}
	return out
}

func mutate(s claimSite) string {
	n := s.node
	switch s.op {
	case opValue:
		return changeValue(n)
	case opText:
		if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!str" {
			return "the value isn't text"
		}
		setText(n, n.Value+mutantMark)
	case opPattern:
		if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!str" {
			return "the pattern isn't text"
		}
		plain, restore := expr.StandIns(n.Value)
		marked, err := markPattern(plain)
		if err != nil {
			return "the pattern doesn't parse: " + err.Error()
		}
		marked, whole := restore(marked)
		if !whole {
			return "a ${...} reference in the pattern stands where the changed pattern can't keep it, such as in a set of characters"
		}
		setText(n, marked)
	case opUp:
		return shiftNumber(n, 1)
	case opDown:
		return shiftNumber(n, -1)
	}
	return ""
}

func setText(n *yaml.Node, v string) {
	*n = yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v, Style: yaml.DoubleQuotedStyle}
}

func changeValue(n *yaml.Node) string {
	switch n.Kind {
	case yaml.SequenceNode:
		if len(n.Content) == 0 {
			n.Content = append(n.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: mutantMark, Style: yaml.DoubleQuotedStyle})
			return ""
		}
		return changeValue(n.Content[len(n.Content)-1])
	case yaml.MappingNode:
		if len(n.Content) == 0 {
			key := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: mutantMark, Style: yaml.DoubleQuotedStyle}
			val := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: mutantMark, Style: yaml.DoubleQuotedStyle}
			n.Content = append(n.Content, key, val)
			return ""
		}
		return changeValue(n.Content[len(n.Content)-1])
	case yaml.ScalarNode:
	default:
		return "the value is a YAML alias, which has no value of its own to change"
	}
	switch n.ShortTag() {
	case "!!str":
		setText(n, n.Value+mutantMark)
	case "!!bool":
		b, err := strconv.ParseBool(strings.ToLower(n.Value))
		if err != nil {
			return "the value " + n.Value + " isn't a bool YAML reads"
		}
		*n = yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: strconv.FormatBool(!b)}
	case "!!null":
		setText(n, mutantMark)
	case "!!int", "!!float":
		return shiftNumber(n, 1)
	default:
		return "the value has the YAML tag " + n.ShortTag() + ", which isn't a JSON value"
	}
	return ""
}

func shiftNumber(n *yaml.Node, by int64) string {
	if n.Kind != yaml.ScalarNode {
		return "the value isn't a number"
	}
	switch n.ShortTag() {
	case "!!int":
		v, ok := new(big.Int).SetString(strings.ReplaceAll(n.Value, "_", ""), 0)
		if !ok {
			return "the number " + n.Value + " isn't one YAML reads"
		}
		*n = yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: v.Add(v, big.NewInt(by)).String()}
	case "!!float":
		f, err := strconv.ParseFloat(n.Value, 64)
		if err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
			return "the number " + n.Value + " isn't a finite JSON number"
		}
		text := strconv.FormatFloat(f+float64(by), 'g', -1, 64)
		if !strings.ContainsAny(text, ".eE") {
			text += ".0"
		}
		*n = yaml.Node{Kind: yaml.ScalarNode, Tag: "!!float", Value: text}
	case "!!str":
		if strings.Contains(n.Value, "${") {
			return notMutatedRef
		}
		return "the value " + n.Value + " is text, not a number"
	default:
		return "the value isn't a number"
	}
	return ""
}

func (eo *ExpectationsOutcome) result() keyResult {
	if eo == nil {
		return keyResult{}
	}
	k := keyResult{found: eo.ChecksNothing}
	k.summary = fmt.Sprintf("changed the expectations of %s, one at a time: %s killed, %d check nothing, %d not mutated, %d inconclusive", plural.Count(len(eo.Baselines), "scenario"), plural.Count(eo.Killed, "expectation"), eo.ChecksNothing, eo.NotMutated, eo.Inconclusive)
	for _, b := range eo.Baselines {
		if b.Status != rowPassed {
			k.inconclusive = append(k.inconclusive, "expectations of scenario "+b.Scenario+": "+baselineNotPassed+baselineWhy(b))
		}
	}
	for _, b := range eo.Baselines {
		if b.Status == rowPassed && !slices.ContainsFunc(eo.Results, func(x Expectation) bool { return x.Scenario == b.Scenario }) {
			k.inconclusive = append(k.inconclusive, "expectations of scenario "+b.Scenario+": its steps state no expectation to change")
		}
	}
	for _, x := range eo.Results {
		if x.Status == ExpectationInconclusive && !strings.HasPrefix(x.Reason, baselineNotPassed) {
			k.inconclusive = append(k.inconclusive, "expectation of scenario "+x.Scenario+", step "+x.Step+", "+x.Label()+": "+x.Reason)
		}
	}
	return k
}

func (x Expectation) Label() string {
	label := x.Matcher + " " + x.Path
	if x.Claim != nil {
		label += fmt.Sprintf(" claim[%d]", *x.Claim)
	}
	if x.Bound != "" {
		label += " " + x.Bound
	}
	return label
}

const longestRepeat = 1000

func markPattern(p string) (string, error) {
	re, err := syntax.Parse(p, syntax.Perl)
	if err != nil {
		return "", err
	}
	texts := requiredTexts(re, isLiteral)
	if texts == nil {
		texts = requiredTexts(re, isLiteralOrListed)
	}
	if texts == nil {
		return oneCharacterMore(p, re), nil
	}
	for _, text := range texts {
		written := &syntax.Regexp{Op: text.Op, Flags: text.Flags, Rune: slices.Clone(text.Rune)}
		mark := &syntax.Regexp{Op: syntax.OpLiteral, Rune: []rune(mutantMark)}
		*text = syntax.Regexp{Op: syntax.OpConcat, Sub: []*syntax.Regexp{written, mark}}
	}
	return re.String(), nil
}

func refusesText(pattern string) bool {
	plain, _ := expr.StandIns(pattern)
	re, err := syntax.Parse(plain, syntax.Perl)
	if err != nil || requiredTexts(re, isLiteral) != nil || requiredTexts(re, isLiteralOrListed) != nil {
		return false
	}
	compiled, err := model.MatchPattern(plain)
	if err != nil {
		return false
	}
	var printable strings.Builder
	for r := '!'; r <= '~'; r++ {
		printable.WriteRune(r)
	}
	long := strings.Repeat(printable.String(), 1+longestRepeat/printable.Len())
	probes := append([]string{mutantMark, long}, besideListed(re)...)
	return slices.ContainsFunc(probes, func(text string) bool { return !compiled.MatchString(text) })
}

func besideListed(re *syntax.Regexp) []string {
	var out []string
	if re.Op == syntax.OpCharClass {
		for i := 0; i < len(re.Rune); i += 2 {
			for _, r := range []rune{re.Rune[i] - 1, re.Rune[i+1] + 1} {
				if utf8.ValidRune(r) && !unicode.IsSpace(r) {
					out = append(out, string(r))
				}
			}
		}
	}
	for _, sub := range re.Sub {
		out = append(out, besideListed(sub)...)
	}
	return out
}

func isLiteral(re *syntax.Regexp) bool { return re.Op == syntax.OpLiteral }

func isLiteralOrListed(re *syntax.Regexp) bool {
	return isLiteral(re) || re.Op == syntax.OpCharClass && !slices.Contains(re.Rune, unicode.MaxRune)
}

func requiredTexts(re *syntax.Regexp, isText func(*syntax.Regexp) bool) []*syntax.Regexp {
	if isText(re) {
		return []*syntax.Regexp{re}
	}
	switch re.Op {
	case syntax.OpCapture, syntax.OpPlus:
		return requiredTexts(re.Sub[0], isText)
	case syntax.OpRepeat:
		if re.Min > 0 {
			return requiredTexts(re.Sub[0], isText)
		}
	case syntax.OpConcat:
		for _, sub := range slices.Backward(re.Sub) {
			if texts := requiredTexts(sub, isText); texts != nil {
				return texts
			}
		}
	case syntax.OpAlternate:
		var all []*syntax.Regexp
		for _, sub := range re.Sub {
			texts := requiredTexts(sub, isText)
			if texts == nil {
				return nil
			}
			all = append(all, texts...)
		}
		return all
	}
	return nil
}

func listsLineBreak(ranges []rune) bool {
	for i := 0; i+1 < len(ranges); i += 2 {
		if ranges[i] <= '\n' && '\n' <= ranges[i+1] {
			return true
		}
	}
	return false
}

func oneCharacterMore(pattern string, re *syntax.Regexp) string {
	more, anchored := ".", false
	var visit func(*syntax.Regexp)
	visit = func(n *syntax.Regexp) {
		switch n.Op {
		case syntax.OpBeginText, syntax.OpEndText, syntax.OpBeginLine, syntax.OpEndLine:
			n.Op, anchored = syntax.OpEmptyMatch, true
		case syntax.OpAnyChar:
			more = "(?s:.)"
		case syntax.OpCharClass:
			if listsLineBreak(n.Rune) {
				more = "(?s:.)"
			}
		}
		for _, sub := range n.Sub {
			visit(sub)
		}
	}
	visit(re)
	if anchored {
		pattern = re.String()
	}
	return "(?:" + pattern + ")" + more
}
