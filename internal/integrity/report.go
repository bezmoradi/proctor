package integrity

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"proctor/internal/model"
)

type Kind int

const (
	Invalid   Kind = 3
	Violation Kind = 4
)

func (k Kind) String() string {
	switch k {
	case Violation:
		return "integrity_violation"
	}
	return "invalid"
}

type Finding struct {
	Kind    Kind   `json:"kind"`
	Rule    string `json:"rule"`
	Path    string `json:"path,omitempty"`
	Message string `json:"message"`
	subject string
	detail  string
	refused string
}

func (f Finding) Shared() (subject, detail string) {
	return f.subject, f.detail
}

func (f Finding) WithoutNote() (message, note string) {
	if m, ok := strings.CutSuffix(f.Message, incompleteNote); ok {
		return m, "Until" + strings.TrimPrefix(incompleteNote, "; until") + "."
	}
	if m, ok := strings.CutSuffix(f.Message, stateCheckNote); ok {
		return m, StateCheckRule + ": the" + strings.TrimPrefix(stateCheckNote, ". The") + "."
	}
	return f.Message, ""
}

func (f Finding) NotCounted() []string {
	if f.refused == "" {
		return nil
	}
	return strings.Split(f.refused, "\x00")
}

const notCountedText = "; not counted: "

const stateCheckNote = ". The read counts with at least one expectation, an accepted credential and an outcome its driver counts as reading state (for http a 2xx, 3xx, 404, 409, 410, 412 or 423 status), when it is tied to this act: its inputs or expectations use ${run.id}, a ${uuid.<label>}, a saved value, the whole of a value this act sends or an identity value in its target, it reads what has arrived on a handle opened at or before this act, or an earlier step makes the same read before this act and expects something else. Only when no driver can read that state, waive EXE-07 with the reason, which weakens the check"

func (f Finding) Head() (message, note string) {
	message, note = f.WithoutNote()
	return strings.TrimSuffix(message, notCounted(f.NotCounted())), note
}

func notCounted(why []string) string {
	if len(why) == 0 {
		return ""
	}
	return notCountedText + strings.Join(why, "; ")
}

type Warning struct {
	Rule    string `json:"rule"`
	Path    string `json:"path,omitempty"`
	Message string `json:"message"`
	key     string
	where   string
}

type SpecFile struct {
	Path    string
	Spec    *model.Spec
	LeftOut map[string]bool
}

func (s SpecFile) MarshalJSON() ([]byte, error) {
	return json.Marshal(s.Path)
}

type Report struct {
	Commit        string            `json:"commit,omitempty"`
	ConfigPath    string            `json:"config"`
	ProtectedRoot string            `json:"protected_root"`
	OtherSeries   bool              `json:"-"`
	Specs         []SpecFile        `json:"specifications"`
	ScenarioIDs   []string          `json:"scenario_ids"`
	Unlisted      []string          `json:"unlisted"`
	Hashes        map[string]string `json:"sha256"`
	Findings      []Finding         `json:"findings"`
	Warnings      []Warning         `json:"warnings,omitempty"`

	LowestRelease   string `json:"lowest_release,omitempty"`
	RequiresProctor string `json:"requires_proctor,omitempty"`

	Config      *model.Config   `json:"-"`
	Manifest    *model.Manifest `json:"-"`
	Mutants     []model.Mutant  `json:"-"`
	MutantsPath string          `json:"mutants,omitempty"`
	Proofs      []model.Proof   `json:"-"`

	DimensionsPath string            `json:"dimensions,omitempty"`
	Dimensions     *model.Dimensions `json:"-"`

	DiscoveryPath string           `json:"discovery,omitempty"`
	Discovery     *model.Discovery `json:"-"`

	SpecIDs map[string]string `json:"-"`

	ProtectedPathHashes map[string]string `json:"-"`

	Subset bool `json:"-"`

	NotAsked []SpecFile `json:"-"`

	CleanupGuards map[model.StepRef][][]model.StepRef `json:"-"`

	listed          map[string]bool
	featuresUsed    map[string]string
	minimum         *Release
	guardUses       []string
	fileUses        map[string]string
	limits          limits
	incomplete      map[string]bool
	unread          map[*model.Step]bool
	savedIn         map[string]map[string]string
	manifestPartial bool
	noEnvironment   bool
	repeating       bool
	fixtures        bool
}

func (r Report) MarshalJSON() ([]byte, error) {
	type fields Report
	f := fields(r)
	if f.Specs == nil {
		f.Specs = []SpecFile{}
	}
	if f.ScenarioIDs == nil {
		f.ScenarioIDs = []string{}
	}
	if f.Unlisted == nil {
		f.Unlisted = []string{}
	}
	if f.Findings == nil {
		f.Findings = []Finding{}
	}
	return json.Marshal(f)
}

func (r *Report) ExitCode() int {
	code := 0
	for _, f := range r.Findings {
		if int(f.Kind) > code {
			code = int(f.Kind)
		}
	}
	return code
}

func (r *Report) Has(k Kind) bool {
	for _, f := range r.Findings {
		if f.Kind == k {
			return true
		}
	}
	return false
}

func (r *Report) AddInvalid(rule, p, msg string) {
	r.add(Invalid, rule, p, "%s", msg)
}

func (r *Report) addShared(k Kind, rule, p, subject, detail string) {
	r.Findings = append(r.Findings, Finding{Kind: k, Rule: rule, Path: p, Message: subject + ": " + detail, subject: subject, detail: detail})
}

func (r *Report) add(k Kind, rule, p, format string, args ...any) {
	r.Findings = append(r.Findings, Finding{Kind: k, Rule: rule, Path: p, Message: fmt.Sprintf(format, args...)})
}

func (r *Report) part() *Report {
	part := *r
	part.Findings, part.Warnings, part.ScenarioIDs = nil, nil, nil
	part.savedIn = map[string]map[string]string{}
	return &part
}

func (r *Report) join(part *Report) {
	r.Findings = append(r.Findings, part.Findings...)
	r.Warnings = append(r.Warnings, part.Warnings...)
	r.ScenarioIDs = append(r.ScenarioIDs, part.ScenarioIDs...)
	maps.Copy(r.savedIn, part.savedIn)
}

func (r *Report) quietly(quiet bool, f func()) {
	mark, warned := len(r.Findings), len(r.Warnings)
	f()
	if quiet {
		r.Findings, r.Warnings = r.Findings[:mark], r.Warnings[:warned]
	}
}

const incompleteNote = "; until every listed specification is read whole, the checks that need the whole set are skipped: policy entries, relations and coverage sets nothing uses, setup no verification step exercises (FIX-08), approved files no scenario owns, a mutant's killed_by naming a scenario, step or check no listed specification holds, and the scenarios, tables, invariants and mutants the discovery file names"

func (r *Report) setIncomplete(p string) string {
	if r.incomplete == nil {
		r.incomplete = map[string]bool{}
	}
	note := ""
	if len(r.incomplete) == 0 {
		note = incompleteNote
	}
	r.incomplete[p] = true
	return note
}

func (r *Report) Incomplete() bool {
	return len(r.incomplete) > 0
}

func (r *Report) unreadFirst(mark int) {
	var first, rest []Finding
	for _, f := range r.Findings[mark:] {
		if r.incomplete[f.Path] && (f.Rule == "INT-15" || f.Rule == "INT-01" || f.Rule == "INT-07") {
			first = append(first, f)
		} else {
			rest = append(rest, f)
		}
	}
	r.Findings = append(append(r.Findings[:mark], first...), rest...)
}

func (r *Report) Narrow(keep func(p string, sc *model.Scenario) bool) int {
	r.Specs = slices.Clone(r.Specs)
	r.NotAsked = nil
	kept, stay, left := 0, map[string]bool{}, map[string]bool{}
	for i := range r.Specs {
		spec, rest := *r.Specs[i].Spec, *r.Specs[i].Spec
		spec.Scenarios, rest.Scenarios = nil, nil
		for j := range r.Specs[i].Spec.Scenarios {
			sc := &r.Specs[i].Spec.Scenarios[j]
			where := left
			if keep(r.Specs[i].Path, sc) {
				where = stay
				spec.Scenarios = append(spec.Scenarios, *sc)
				kept++
			} else {
				rest.Scenarios = append(rest.Scenarios, *sc)
			}
			where[scenarioWhere(sc)] = true
			for _, st := range stepsOf(r.Specs[i].Path, sc) {
				where[st.label] = true
			}
		}
		r.Specs[i].Spec = &spec
		if len(rest.Scenarios) > 0 {
			r.NotAsked = append(r.NotAsked, SpecFile{Path: r.Specs[i].Path, Spec: &rest})
		}
	}
	r.Warnings = slices.DeleteFunc(r.Warnings, func(w Warning) bool {
		at := func(list map[string]bool) bool {
			for i, c := range w.where {
				if c == ' ' && list[w.where[:i]] {
					return true
				}
			}
			return list[w.where]
		}
		return at(left) && !at(stay)
	})
	r.Subset = true
	return kept
}
