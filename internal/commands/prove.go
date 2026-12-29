package commands

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/gitrepo"
	"proctor/internal/integrity"
	"proctor/internal/model"
	"proctor/internal/mutate"
	"proctor/internal/proof"
	"proctor/internal/runner"
	"proctor/internal/smt"
	"proctor/internal/workcopy"
)

const proveCommand = "proctor prove"

type proveOptions struct {
	common
	mutate   bool
	another  string
	report   string
	reportTo reportTarget
	log      logChoice
}

func newProveCmd(stdout, stderr io.Writer) *cobra.Command {
	var o proveOptions
	cmd := &cobra.Command{
		Use:   "prove",
		Short: "Prove rules about functions for every input, or show an input that breaks one",
		Long: `Reads the proof files the manifest lists under proofs. For each proof it translates the
function into formulas and lets the solver Z3 look for an input that meets requires and breaks a
rule of ensures or makes the function panic. PROVEN means there is none, BROKEN shows one, and
UNKNOWN says why it can't tell.

A function such as internal/billing.Charge is Go. That needs the go command: it builds each
package and runs the compiled function on this machine, with the package's init functions, to
compare it with the formulas before it says PROVEN or BROKEN. A difference is UNKNOWN.

A function such as python:shop/price.py:discount is read and run on this machine by the
repository driver python, which needs a command and the operations translate and run. PROVEN is
then worth as much as the review of that driver.

Exit codes: 0 every proof PROVEN; otherwise 3 with an INVALID one, else 1 with a BROKEN one,
else 2 with an UNKNOWN one.

With --mutate it settles only the proofs that list mutants, wrong versions of the code that the
proof must notice, and settles each again in a copy of the working tree that holds the mutant.
Then it also exits 3 with a mutant that doesn't compile, else 1 with one that survived, else 2
with one it can't tell about.

With --another-result it settles only the proof with that id and, when it is PROVEN, looks for a
result the function doesn't give that its rules accept too, for you to judge. That changes
neither the verdict nor the exit code.

It runs the Z3 program proctor-z3 beside proctor, else the one in this user's cache folder,
which it downloads when it isn't there; either must match the SHA-256 this proctor holds.
See docs/reference/proofs.md.`,
		Example: `  proctor prove
  proctor prove --mutate
  proctor prove --another-result PAY-001
  proctor prove --report /tmp/prove.json`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, stop := proveContext()
			defer stop()
			return exitWith(prove(ctx, o, stdout, stderr))
		},
	}
	addCommon(cmd, &o.common)
	cmd.Flags().BoolVar(&o.mutate, "mutate", false, "plant each mutant the proofs list in a copy of the working tree, and check that its proof notices it")
	cmd.Flags().StringVar(&o.another, "another-result", "", "settle only the proof with this id, and show another result that its rules accept for the same input")
	cmd.Flags().StringVar(&o.report, "report", "", "where to write the JSON report, with mode 0600")
	addLogFlag(cmd, &o.log)
	return cmd
}

func proveContext() (context.Context, context.CancelFunc) {
	ends := []os.Signal{os.Interrupt, syscall.SIGTERM}
	if !signal.Ignored(syscall.SIGHUP) {
		ends = append(ends, syscall.SIGHUP)
	}
	ctx, stop := signal.NotifyContext(context.Background(), ends...)
	readerLeft := make(chan os.Signal, 1)
	signal.Notify(readerLeft, syscall.SIGPIPE)
	return ctx, func() {
		signal.Stop(readerLeft)
		stop()
	}
}

func prove(ctx context.Context, o proveOptions, stdout, stderr io.Writer) (code int) {
	var reader *proofReader
	log := newRunLog("prove", o.log, stdout, stderr)
	defer func() { log.end(code) }()
	defer func() {
		if v := recover(); v != nil {
			log.panicked(v)
			if reader != nil {
				if err := reader.Close(); err != nil {
					fmt.Fprintf(stderr, "%s: %s\n", proveCommand, unremoved(err))
				}
			}
			code = internalReport(proveCommand, v, o.reportTo.path, "", o.json, stdout, stderr)
		}
	}()
	defer func() { o.reportTo.noteWithheld(proveCommand, stderr) }()
	refuse := func(code int, msg string) int {
		log.refused(msg)
		fmt.Fprintf(stderr, "%s: %s\n", proveCommand, safe(msg))
		return refusalReport(proveCommand, o.reportTo.path, "", o.json, code, msg, stdout, stderr)
	}
	var err error
	if o.reportTo, err = screenReport(ctx, proveCommand, o.report, o.repo, o.config, true, stderr); err != nil {
		return refuse(openCode(err), err.Error())
	}
	if msg := o.log.problem(); msg != "" {
		return refuse(exitInvalid, msg)
	}
	if o.mutate && o.another != "" {
		return refuse(exitInvalid, "--another-result asks about one proof, and --mutate settles every proof that lists mutants; give one of the two")
	}
	repo, err := gitrepo.Open(ctx, o.repo)
	if err != nil {
		return refuse(openCode(err), openRefusal(err))
	}
	defer closeRepo(repo, proveCommand, stderr)
	documented := o.json || o.report != ""
	tree := &treeState{}
	if documented {
		tree = readTreeState(repo, proveCommand, reportedDirty, stderr)
	}
	emit := func(render func(w io.Writer, asJSON bool) int) int {
		return emitLocal(proveCommand, o.reportTo.path, o.json, stdout, stderr, render)
	}
	src := integrity.WorkTreeSource{Root: repo.Dir()}
	rep := integrity.LoadWithProofsAlone(src, o.config)
	rep.CheckWorkTree(repo)
	if o.mutate {
		checkMutation(rep, repo, src, true)
	}
	if err := repo.Hung(); err != nil {
		return refuse(exitError, err.Error())
	}
	if code := rep.ExitCode(); code != exitOK {
		return emit(func(w io.Writer, asJSON bool) int {
			return write(w, stderr, asJSON, "PROVE", rep, &driverCheck{}, code, resultName(code))
		})
	}
	if len(rep.Proofs) == 0 {
		return refuse(exitInvalid, fmt.Sprintf("PRF-01: the manifest %s/%s lists no proofs, so there is nothing to prove; write a file such as %s/proofs/billing.yaml and list it, as proofs: [{ id: billing, path: proofs/billing.yaml }]", rep.ProtectedRoot, rep.Config.Manifest, rep.ProtectedRoot))
	}
	mutated := withMutants(rep.Proofs)
	if o.mutate && len(mutated) == 0 {
		return refuse(exitInvalid, "no proof lists mutants, so there is nothing to plant; list some under mutants in a proof, as docs/reference/proofs.md shows, or leave --mutate out")
	}
	proofs := rep.Proofs
	if o.another != "" {
		if proofs = slices.DeleteFunc(slices.Clone(proofs), func(p model.Proof) bool { return p.ID != o.another }); len(proofs) == 0 {
			return refuse(exitInvalid, fmt.Sprintf("--another-result names %q, which isn't the id of a proof in the files the manifest lists", o.another))
		}
	}
	ctx = log.start(ctx, repo.Dir(), rep.ConfigPath)
	z3, err := findZ3(ctx, proveCommand, stderr)
	if err != nil {
		return refuse(exitError, err.Error())
	}
	solver := smt.Z3{Program: z3}
	ctx, unheard := context.WithCancel(ctx)
	defer unheard()
	shown := func(proofResult) {}
	if !documented {
		shown = func(p proofResult) {
			writeProof(stdout, p)
			if unwritten(stdout) {
				unheard()
			}
		}
	}
	var doc *proveDoc
	if o.mutate {
		files, err := repo.WorkingPaths()
		if err != nil {
			return refuse(exitError, err.Error())
		}
		if doc, err = mutateProofs(ctx, rep, mutated, repo.Dir(), files, solver, stderr, shown); err != nil {
			code := exitError
			if _, ok := errors.AsType[*workcopy.TreeError](err); ok {
				code = exitInvalid
			}
			return refuse(code, err.Error())
		}
	} else {
		if reader, err = newProofReader(rep, proofs, repo.Dir()); err != nil {
			return refuse(exitError, err.Error())
		}
		doc = settleProofs(ctx, proofs, reader, solver, proofWorkers(len(proofs), stderr), o.another != "", shown)
		if err := reader.Close(); err != nil {
			doc.leaves(err, stderr)
		}
	}
	doc.Result = resultName(doc.ExitCode)
	if !documented {
		return writeProofTotals(stdout, doc)
	}
	if msg := tree.changed(); msg != "" {
		fmt.Fprintf(stderr, "%s: %s\n", proveCommand, safe(msg))
	}
	doc.Provenance = localProvenance(rep, tree)
	return emit(func(w io.Writer, asJSON bool) int {
		if asJSON {
			return writeJSON(w, stderr, proveCommand, doc, doc.ExitCode)
		}
		for _, p := range doc.Proofs {
			writeProof(w, p)
		}
		return writeProofTotals(w, doc)
	})
}

func unremoved(err error) string { return "removing the temporary files: " + safe(err.Error()) }

type proveDoc struct {
	Result     string                 `json:"result"`
	ExitCode   int                    `json:"exit_code"`
	Mode       string                 `json:"mode"`
	Command    string                 `json:"command"`
	Aborted    bool                   `json:"aborted,omitempty"`
	Errors     []string               `json:"errors,omitempty"`
	Trust      map[string]any         `json:"trust"`
	Provenance map[string]any         `json:"provenance"`
	Counts     map[proof.Result]int   `json:"counts"`
	Mutants    map[mutate.Verdict]int `json:"mutants,omitempty"`
	Proofs     []proofResult          `json:"proofs"`
}

type proofResult struct {
	ID       string         `json:"id"`
	Name     string         `json:"name"`
	Function string         `json:"function"`
	File     string         `json:"file"`
	Verdict  proof.Result   `json:"verdict"`
	Cases    int            `json:"cases,omitempty"`
	Breaks   string         `json:"breaks,omitempty"`
	With     []proofInput   `json:"with,omitempty"`
	Gives    string         `json:"gives,omitempty"`
	Rule     string         `json:"rule,omitempty"`
	Why      string         `json:"why,omitempty"`
	Assumes  string         `json:"assumes,omitempty"`
	Trusts   []string       `json:"trusts,omitempty"`
	Notes    []string       `json:"notes,omitempty"`
	Mutants  []proofMutant  `json:"mutants,omitempty"`
	Another  *anotherResult `json:"another_result,omitempty"`
}

type proofInput struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

var proofResults = []proof.Result{proof.Proven, proof.Broken, proof.Unknown, proof.Invalid}

func claimOf(p model.Proof) proof.Claim {
	c := proof.Claim{Function: p.Function, Requires: p.Requires, Ensures: p.Ensures, Refuses: p.Refuses}
	for _, l := range p.Loops {
		c.Loops = append(c.Loops, proof.LoopRules(l))
	}
	return c
}

func newProofResult(p model.Proof, v proof.Verdict) proofResult {
	r := proofResult{ID: p.ID, Name: safe(p.Name), Function: safe(p.Function), File: safe(p.File), Verdict: v.Result,
		Cases: v.Cases, Breaks: safe(v.Breaks), With: proofInputs(v.Input), Gives: safe(v.Gives), Rule: v.Rule, Why: safe(v.Why)}
	for _, t := range v.Trusts {
		r.Trusts = append(r.Trusts, safe(t))
	}
	for _, n := range v.Notes {
		r.Notes = append(r.Notes, safe(n))
	}
	r.Another = newAnotherResult(v.Another)
	return r
}

func proofInputs(input []proof.Input) []proofInput {
	var out []proofInput
	for _, in := range input {
		out = append(out, proofInput{Name: safe(in.Name), Value: in.Value})
	}
	return out
}

func (d *proveDoc) leaves(err error, stderr io.Writer) {
	msg := unremoved(err)
	fmt.Fprintf(stderr, "%s: %s\n", proveCommand, msg)
	d.Errors = append(d.Errors, msg)
	d.ExitCode = runner.WorseExit(d.ExitCode, exitError)
}

func (t *treeState) changed() string {
	if t.dirty {
		return ""
	}
	commit, differs, err := t.read()
	t.dirty = err != nil || differs != nil || commit != t.commit
	switch {
	case err != nil:
		return fmt.Sprintf("comparing the working tree with its commit after the last proof failed, %s: %v", t.marked, err)
	case commit != t.commit:
		return fmt.Sprintf("another commit was checked out while the proofs were settled, %s: HEAD was %s and is %s", t.marked, commitShown(t.commit), commitShown(commit))
	case differs != nil:
		return fmt.Sprintf("the working tree changed while the proofs were settled, %s: %s", t.marked, differs.What)
	}
	return ""
}

func writeProofTotals(w io.Writer, doc *proveDoc) int {
	totals := proofTotals(doc.Counts, proofResults, "proof")
	if len(doc.Mutants) > 0 {
		totals += "\n" + proofTotals(doc.Mutants, mutantVerdicts, "mutant")
	}
	width := ""
	if slices.ContainsFunc(doc.Proofs, func(p proofResult) bool { return isGo(p.Function) }) {
		width = "int and uint count as 64 bits wide.\n"
	}
	fmt.Fprintf(w, "\n%s\n%sRESULT: %s (exit %d, %s)\n",
		totals, width, strings.ToUpper(doc.Result), doc.ExitCode, localMode)
	return doc.ExitCode
}

func proofTotals[V ~string](counts map[V]int, order []V, what string) string {
	var parts []string
	all := 0
	for _, v := range order {
		if n := counts[v]; n > 0 {
			all += n
			parts = append(parts, fmt.Sprintf("%d %s", n, strings.ToLower(string(v))))
		}
	}
	return plural.Count(all, what) + ": " + strings.Join(parts, ", ")
}

func proofExit(r proof.Result) int {
	switch r {
	case proof.Proven:
		return exitOK
	case proof.Broken:
		return exitFailed
	case proof.Invalid:
		return exitInvalid
	}
	return exitError
}

func writeProof(w io.Writer, p proofResult) {
	fmt.Fprintf(w, "%-8s %s  %s\n", p.Verdict, p.ID, p.Name)
	switch p.Verdict {
	case proof.Proven:
		ran := "running"
		if isGo(p.Function) {
			ran = "compiled"
		}
		fmt.Fprintf(w, "  compared: the formula and the %s function agree in %s\n", ran, plural.Count(p.Cases, "case"))
		if len(p.Trusts) > 0 {
			fmt.Fprintf(w, "  trusts: %s\n", strings.Join(p.Trusts, "; "))
		}
	case proof.Broken:
		writeBreak(w, "  ", p.Breaks, p.With, p.Gives)
	case proof.Unknown:
		fmt.Fprintf(w, "  why: %s\n", p.Why)
	case proof.Invalid:
		fmt.Fprintf(w, "  %s\n", p.Why)
	}
	if p.Assumes != "" {
		fmt.Fprintf(w, "  assumes: %s\n", p.Assumes)
	}
	for _, n := range p.Notes {
		fmt.Fprintf(w, "  note: %s\n", n)
	}
	if p.Another != nil {
		writeAnotherResult(w, *p.Another)
	}
	for _, m := range p.Mutants {
		writeProofMutant(w, m)
	}
}

func listInputs(input []proofInput) string {
	out := make([]string, len(input))
	for i, in := range input {
		out[i] = proof.Input(in).String()
	}
	return strings.Join(out, ", ")
}

func writeBreak(w io.Writer, indent, breaks string, input []proofInput, gives string) {
	if breaks != "" {
		fmt.Fprintf(w, "%sbreaks: %s\n", indent, breaks)
	}
	if len(input) > 0 {
		fmt.Fprintf(w, "%swith: %s\n", indent, listInputs(input))
	}
	if gives != "" {
		fmt.Fprintf(w, "%sgives: %s\n", indent, gives)
	}
}
