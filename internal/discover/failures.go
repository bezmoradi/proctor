package discover

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"proctor/internal/runner"
)

type Failure struct {
	Case      string `json:"case,omitempty"`
	Invariant string `json:"invariant,omitempty"`
	Assertion
	fromSkippedCleanup bool
}

var recordIndex = regexp.MustCompile(`\[[0-9]+\]`)

type Also struct {
	Case    string `json:"case"`
	Message string `json:"message" said:"app"`
}

type FailedWith struct {
	Others         []Failure `json:"other_failures,omitempty"`
	SkippedCleanup []string  `json:"skipped_cleanup,omitempty"`
}

func (a Assertion) Label() string {
	label := strings.TrimSpace(a.Kind + " " + a.Target)
	if a.Claim != nil {
		label += " claim[" + strconv.Itoa(*a.Claim) + "]"
	}
	return label
}

func (a Assertion) identity() string {
	if a.Kind == runner.KindSecretScan {
		a.Target = recordIndex.ReplaceAllString(a.Target, "[*]")
	}
	if a.Kind == KindUnexpectedLog {
		a.Target = a.shapes.identity(a.Target)
	}
	return a.Label()
}

func (a Assertion) key() string {
	return strings.Join([]string{a.Step, a.identity()}, "\x00")
}

func (a Assertion) Where() string {
	if a.OnLog() {
		return a.Step
	}
	return "step " + a.Step
}

func (f Failure) key() string {
	return f.Invariant + "\x00" + f.Assertion.key()
}

func (f Failure) ownFailure() bool {
	return !f.AfterSkippedAct && !f.fromSkippedCleanup
}

func (f Failure) Where() string {
	if f.Invariant != "" {
		return "invariant " + f.Invariant
	}
	return f.Assertion.Where()
}

func (e *engine) failures(sc runner.ScenarioResult, w logWindow) []Failure {
	var out []Failure
	add := func(f Failure) {
		if !slices.ContainsFunc(out, func(g Failure) bool { return g.key() == f.key() }) {
			out = append(out, f)
		}
	}
	failing := func(st runner.StepResult, invariant string, follows bool) {
		if st.Result != runner.Fail {
			return
		}
		for _, a := range st.Assertions {
			if a.Result == runner.Fail {
				f := Failure{Invariant: invariant, Assertion: e.assertion(st.ID, a), fromSkippedCleanup: follows}
				f.AfterSkippedAct = st.AfterSkippedAct
				add(f)
			}
		}
	}
	if sc.Result == runner.Fail {
		for _, st := range sc.Steps {
			if st.Phase == runner.PhaseVerification {
				failing(st, "", false)
			}
		}
	}
	follows := len(out) > 0 && len(skippedCleanup(sc)) > 0
	for _, inv := range sc.LeftStateBehind {
		failing(inv, inv.ID, follows)
	}
	for _, f := range w.ownFailures(sc) {
		add(f)
	}
	return out
}

func skippedCleanup(sc runner.ScenarioResult) []string {
	var out []string
	for _, st := range sc.Steps {
		if st.Reason == runner.ReasonCleanupUnguarded {
			out = append(out, st.ID)
		}
	}
	return out
}

func SkippedCleanupText(ids []string) string {
	if len(ids) == 0 {
		return ""
	}
	what := "cleanup step "
	if len(ids) > 1 {
		what = "cleanup steps "
	}
	return what + strings.Join(ids, ", ") + " didn't run (" + runner.ReasonCleanupUnguarded + ")"
}

func skippedCleanupClause(before string, ids []string) string {
	if len(ids) == 0 {
		return ""
	}
	return before + SkippedCleanupText(ids)
}

func unfinishedCleanup(sc runner.ScenarioResult) (where, why string) {
	if sc.Reason != runner.ReasonCleanupFailed {
		return "", ""
	}
	for _, st := range sc.Steps {
		if (st.Phase == runner.PhaseCleanup || st.Phase == runner.PhaseTeardown) && st.ID == sc.CleanupFailure && st.Result == runner.NotRun {
			return " at " + st.Phase + " step " + st.ID + ", which didn't run (" + st.Reason + ")", st.Message
		}
	}
	return "", ""
}

func besides(fails []Failure, shown Failure, skipped []string) FailedWith {
	out := FailedWith{SkippedCleanup: skipped}
	for _, f := range fails {
		if f.key() != shown.key() {
			out.Others = append(out.Others, f)
		}
	}
	return out
}

func nothingNew(fails, original []Failure) bool {
	return !slices.ContainsFunc(fails, func(f Failure) bool {
		_, before := amongFailures(original, f)
		return f.ownFailure() && !before
	})
}

func amongFailures(fails []Failure, f Failure) (Failure, bool) {
	i := slices.IndexFunc(fails, func(g Failure) bool { return g.ownFailure() && g.key() == f.key() })
	if i < 0 {
		return Failure{}, false
	}
	return fails[i], true
}

func othersText(others []Failure) string {
	names := make([]string, len(others))
	for i, f := range others {
		names[i] = f.Where() + " " + f.Label()
	}
	if len(names) == 0 {
		return ""
	}
	return "; also failed: " + strings.Join(names, ", ")
}

func leftReason(fails []Failure, skipped []string) string {
	return "it left state behind: the environment invariant " + fails[0].Invariant + " didn't hold after it: " + fails[0].Message + othersText(fails[1:]) + skippedCleanupClause("; its ", skipped)
}

type sighting[T any] struct {
	in, key string
	best    T
	from    string
	seen    []Also
}

type sightings[T any] struct {
	list    []*sighting[T]
	simpler func(a, b T) bool
	keyOf   func(T) string
	said    func(T) string
}

func (s *sightings[T]) find(in, key string) *sighting[T] {
	for _, x := range s.list {
		if x.in == in && x.key == key {
			return x
		}
	}
	return nil
}

func (s *sightings[T]) add(in, key, id, from string, got T) {
	x := s.find(in, key)
	switch {
	case x == nil:
		x = &sighting[T]{in: in, key: key, best: got, from: from}
		s.list = append(s.list, x)
	case s.simpler(got, x.best):
		x.best, x.from = got, from
	}
	if from == "" {
		x.seen = append(x.seen, Also{Case: id, Message: s.said(got)})
	}
}

func (s *sightings[T]) rekey() {
	list := s.list
	s.list = nil
	for _, x := range list {
		x.key = s.keyOf(x.best)
		same := s.find(x.in, x.key)
		if same == nil {
			s.list = append(s.list, x)
			continue
		}
		if s.simpler(x.best, same.best) {
			same.best, same.from = x.best, x.from
		}
		same.seen = append(same.seen, x.seen...)
	}
}

func (s *sightings[T]) uncovered(covered func(in, key string) bool) *sighting[T] {
	for _, x := range s.list {
		if !covered(x.in, s.keyOf(x.best)) {
			return x
		}
	}
	return nil
}

func (s *sightings[T]) also(in, key, id string) []Also {
	x := s.find(in, key)
	if x == nil {
		return nil
	}
	var out []Also
	for _, other := range x.seen {
		if other.Case != id {
			out = append(out, other)
		}
	}
	return out
}
