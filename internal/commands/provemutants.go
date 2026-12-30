package commands

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"proctor/internal/integrity"
	"proctor/internal/model"
	"proctor/internal/mutate"
	"proctor/internal/proof"
	"proctor/internal/runlog"
	"proctor/internal/runner"
	"proctor/internal/workcopy"
)

const (
	killedByPanic mutate.Verdict = "killed_by_panic"
	undecided     mutate.Verdict = "unknown"
	mistaken      mutate.Verdict = "invalid"
)

const interrupted = "the run was interrupted"

var mutantVerdicts = []mutate.Verdict{mutate.Killed, killedByPanic, mutate.Survived, mutate.KilledElsewhere, mutate.Harmless, mutate.FalseAlarm, undecided, mistaken, mutate.NotRun}

var shownWhenStopped = []mutate.Verdict{mutate.Killed, mutate.Survived, mutate.KilledElsewhere, mutate.Harmless, mutate.FalseAlarm}

type proofMutant struct {
	ID      string         `json:"id"`
	Title   string         `json:"title"`
	Verdict mutate.Verdict `json:"verdict"`
	Breaks  string         `json:"breaks,omitempty"`
	With    []proofInput   `json:"with,omitempty"`
	Gives   string         `json:"gives,omitempty"`
	Why     string         `json:"why,omitempty"`
}

func withMutants(proofs []model.Proof) []model.Proof {
	var out []model.Proof
	for _, p := range proofs {
		if len(p.Mutants) > 0 {
			out = append(out, p)
		}
	}
	return out
}

type planter struct {
	rep          *integrity.Report
	source, copy string
	solver       proof.Solver
}

func mutateProofs(ctx context.Context, rep *integrity.Report, proofs []model.Proof, repoDir string, files []string, solver proof.Solver, stderr io.Writer, shown func(proofResult)) (doc *proveDoc, err error) {
	source, err := workcopy.Snapshot(repoDir, "proctor-prove-source", files)
	if err != nil {
		return nil, err
	}
	defer func() { err = cleared(doc, err, source, stderr) }()
	made, err := os.MkdirTemp("", "proctor-prove-copy-*")
	if err != nil {
		return nil, err
	}
	defer func() { err = cleared(doc, err, made, stderr) }()
	place, err := filepath.EvalSymlinks(made)
	if err != nil {
		return nil, err
	}
	p := planter{rep: rep, source: source, copy: filepath.Join(place, "tree"), solver: solver}
	err = p.within(proofs, nil, func(reader *proofReader) {
		doc = settleProofs(ctx, proofs, rep.Proofs, reader, solver, proofWorkers(len(proofs), stderr), false, func(proofResult) {})
	})
	if err != nil {
		return nil, err
	}
	doc.Mutants = map[mutate.Verdict]int{}
	for _, v := range mutantVerdicts {
		doc.Mutants[v] = 0
	}
	for i := range doc.Proofs {
		r := &doc.Proofs[i]
		for _, m := range proofs[i].Mutants {
			planted, err := p.plant(ctx, proofs[i], m, r.Verdict)
			if err != nil {
				return nil, err
			}
			r.Mutants = append(r.Mutants, planted)
			doc.Mutants[planted.Verdict]++
			doc.ExitCode = runner.WorseExit(doc.ExitCode, mutantExit(planted.Verdict))
		}
		shown(*r)
	}
	doc.Aborted = ctx.Err() != nil && doc.ExitCode != exitOK
	return doc, nil
}

func cleared(doc *proveDoc, err error, dir string, stderr io.Writer) error {
	left := workcopy.RemoveTree(dir)
	switch {
	case left == nil:
	case doc == nil || err != nil:
		return errors.Join(err, errors.New(unremoved(left)))
	default:
		doc.leaves(left, stderr)
	}
	return err
}

func removeCopy(dir string) error {
	if err := workcopy.RemoveTree(dir); err != nil {
		return errors.New(unremoved(err))
	}
	return nil
}

func (p *planter) within(proofs []model.Proof, edits []model.Edit, do func(*proofReader)) (err error) {
	if err := removeCopy(p.copy); err != nil {
		return err
	}
	if err := os.Mkdir(p.copy, 0o700); err != nil {
		return err
	}
	if err := workcopy.Clone(p.source, p.copy); err != nil {
		return err
	}
	if _, err := mutate.ApplyEdits(p.copy, edits); err != nil {
		return err
	}
	reader, err := newProofReader(p.rep, proofs, p.copy)
	if err != nil {
		return err
	}
	defer func() {
		if left := reader.Close(); left != nil {
			err = errors.Join(err, errors.New(unremoved(left)))
		}
	}()
	do(reader)
	return nil
}

func (p *planter) plant(ctx context.Context, of model.Proof, m model.ProofMutant, unchanged proof.Result) (proofMutant, error) {
	r := proofMutant{ID: m.ID, Title: safe(m.Title), Verdict: mutate.NotRun}
	switch {
	case ctx.Err() != nil:
		r.Why = interrupted
		return r, nil
	case unchanged != proof.Proven:
		r.Why = fmt.Sprintf("the proof is %s without this edit, and only a PROVEN one can show whether it notices", unchanged)
		return r, nil
	}
	ctx = runlog.With(ctx, "proof", of.ID, "function", of.Function, "mutant", m.ID)
	err := p.within([]model.Proof{of}, m.Edits, func(reader *proofReader) {
		s := &settler{reader: reader, solver: p.solver}
		claim := claimOf(of)
		claim.Refuses = nil
		switch {
		case m.Harmless:
			r.settleHarmless(s.alone(ctx, claim))
		case m.KilledBy != nil:
			r.settleNamed(ctx, s, claim, m.KilledBy)
		default:
			r.settle(ctx, s, claim)
		}
	})
	if ctx.Err() != nil && !slices.Contains(shownWhenStopped, r.Verdict) {
		return proofMutant{ID: r.ID, Title: r.Title, Verdict: mutate.NotRun, Why: interrupted}, err
	}
	r.Why = safe(strings.ReplaceAll(r.Why, p.copy+string(filepath.Separator), ""))
	return r, err
}

func (s *settler) alone(ctx context.Context, c proof.Claim) proof.Verdict {
	v := proveLogged(ctx, s.engine(), c)
	if v.Scarce && ctx.Err() == nil {
		runlog.From(ctx).Warn("proof ran short of time or memory, so it is settled again", "why", v.Why)
		v = proveLogged(ctx, s.engine(), c)
	}
	return v
}

func (m *proofMutant) settle(ctx context.Context, s *settler, claim proof.Claim) {
	v := s.alone(ctx, claim)
	if !v.Panics {
		m.judged(v)
		return
	}
	claim.PastPanics = true
	m.panicked(v, s.alone(ctx, claim))
}

func (m *proofMutant) settleNamed(ctx context.Context, s *settler, claim proof.Claim, named []string) {
	every := claim.Ensures
	claim.Ensures = named
	first := s.alone(ctx, claim)
	v := first
	if first.Panics {
		claim.PastPanics = true
		v = s.alone(ctx, claim)
	}
	if v.Result != proof.Proven {
		m.judged(v)
		return
	}
	if !first.Panics {
		claim.Ensures = every
		first = s.alone(ctx, claim)
	}
	rules := "the rules killed_by names hold with this edit: " + `"` + strings.Join(named, `", "`) + `"`
	if first.Result != proof.Broken {
		m.Verdict = mutate.Survived
		m.Why = rules + ". Make them ask for more, or correct killed_by"
		return
	}
	m.Verdict = mutate.KilledElsewhere
	m.shows(first)
	m.Why = rules + ". What breaks is something else, so this counts as survived: make them ask for more, or correct killed_by"
}

func (m *proofMutant) settleHarmless(v proof.Verdict) {
	m.judged(v)
	switch m.Verdict {
	case mutate.Survived:
		m.Verdict, m.Why = mutate.Harmless, ""
	case mutate.Killed:
		m.Verdict = mutate.FalseAlarm
		m.Why = "the edit should be harmless, but the proof breaks: loosen the rule if it asks for more than the function must do, or, if callers would notice the edit, remove harmless"
	}
}

func (m *proofMutant) judged(v proof.Verdict) {
	switch {
	case v.Result == proof.Broken:
		m.Verdict = mutate.Killed
		m.shows(v)
	case v.Result == proof.Proven:
		m.Verdict = mutate.Survived
		m.Why = "the proof is PROVEN with this edit too: make ensures ask for more, or, if the edit changes nothing the function does, remove the mutant"
	case v.Unbuilt:
		m.Verdict = mistaken
		m.Why = v.Why + "; correct the edit"
	default:
		m.Verdict = undecided
		m.Why = v.Why
	}
}

func (m *proofMutant) panicked(v, past proof.Verdict) {
	if past.Result == proof.Broken {
		m.judged(past)
		return
	}
	m.Verdict = killedByPanic
	m.shows(v)
	m.Why = "no input breaks a rule of ensures, and a panic breaks every proof, whatever its rules say"
	if past.Result != proof.Proven {
		m.Why = "a panic breaks every proof, whatever its rules say, and Proctor can't tell whether a rule of ensures breaks too: " + past.Why
	}
}

func (m *proofMutant) shows(v proof.Verdict) {
	m.Breaks, m.With, m.Gives = safe(v.Breaks), proofInputs(v.Input), safe(v.Gives)
}

func mutantExit(v mutate.Verdict) int {
	switch v {
	case mutate.Killed, killedByPanic, mutate.Harmless:
		return exitOK
	case mutate.Survived, mutate.KilledElsewhere, mutate.FalseAlarm:
		return exitFailed
	case mistaken:
		return exitInvalid
	}
	return exitError
}

func writeProofMutant(w io.Writer, m proofMutant) {
	fmt.Fprintf(w, "  %-16s  %s  %s\n", m.Verdict, m.ID, m.Title)
	writeBreak(w, "    ", m.Breaks, m.With, m.Gives)
	if m.Why != "" {
		fmt.Fprintf(w, "    why: %s\n", m.Why)
	}
}
