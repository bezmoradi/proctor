package commands

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/bezmoradi/proctor/protocol/duration"
	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/gitrepo"
	"proctor/internal/integrity"
	"proctor/internal/model"
	"proctor/internal/mutate"
	"proctor/internal/runner"
	"proctor/internal/workcopy"
)

type mutateOptions struct {
	common
	report                               string
	mutants, only                        []string
	keepGoing, authoritative, noProgress bool
	killedByOnly                         bool
	upTimeout, downTimeout               time.Duration
	readyTimeout                         time.Duration
	startTimeout                         time.Duration
	inImages                             bool
	badFlags                             string
	log                                  logChoice
	reportTo                             reportTarget
}

func newMutateCmd(stdout, stderr io.Writer) *cobra.Command {
	var o mutateOptions
	cmd := &cobra.Command{
		Use:   "mutate",
		Short: "Run each declared mutant and check that the specifications fail it",
		Long: `Builds and runs each declared mutant of the application from a copy of the working tree, and
checks that the specifications fail it.`,
		Example: `  proctor mutate
  proctor mutate --mutants M-01,M-02 --report /tmp/mutate.json
  proctor mutate --mutants M-03 --only USR-001 --only USR-002
  proctor mutate --killed-by-only`,
		Args:        noArgs,
		Annotations: map[string]string{refusesFlagValuesItself: "mutate"},
		RunE: func(cmd *cobra.Command, args []string) error {
			o.badFlags = badFlagValues(cmd)
			return exitWith(mutateRun(o, stdout, stderr))
		},
	}
	addCommon(cmd, &o.common)
	f := cmd.Flags()
	f.StringSliceVar(&o.mutants, "mutants", nil, "run only these mutants, by id (comma-separated or repeated); the baseline always runs")
	f.StringSliceVar(&o.only, "only", nil, "run every copy against just these scenarios, tables, table cases or specification ids, as run --only takes them (comma-separated or repeated); every selected mutant's killed_by must be among them")
	f.StringVar(&o.report, "report", "", "where to write the JSON report, with mode 0600")
	f.BoolVar(&o.keepGoing, "keep-going", false, "go on to the next mutant after an up script fails (never after a down script fails or an up script times out)")
	f.DurationVar(&o.upTimeout, "up-timeout", defaultUpTimeout, "time limit for each run of the prepare and up scripts")
	f.DurationVar(&o.downTimeout, "down-timeout", defaultDownTimeout, "time limit for each run of the down script")
	f.DurationVar(&o.readyTimeout, "ready-timeout", runner.DefaultReadyTimeout, "how long to wait for every driver to report its target ready")
	addDriverFlags(cmd, &o.inImages, &o.startTimeout)
	addLogFlag(cmd, &o.log)
	f.BoolVar(&o.killedByOnly, "killed-by-only", false, "run each mutant that has killed_by against only those scenarios, so a scenario that kills a mutant it doesn't name goes unseen")
	f.BoolVar(&o.noProgress, "no-progress", false, "don't write a line to stderr as each copy finishes")
	f.BoolVar(&o.authoritative, "authoritative", false, "refused: proctor mutate runs in local mode only")
	_ = f.MarkHidden("authoritative")
	return cmd
}

func mutateRun(o mutateOptions, stdout, stderr io.Writer) (code int) {
	ctx, stop := interruptContext()
	defer stop()
	log := newRunLog("mutate", o.log, stderr)
	defer func() { log.end(code) }()
	defer func() {
		if v := recover(); v != nil {
			log.panicked(v)
			code = reportInternal("proctor mutate", v, o.reportTo.path, false, o.json, stdout, stderr)
		}
	}()
	defer func() { o.reportTo.noteWithheld("proctor mutate", stderr) }()
	stopped := func(code int, msg string) int {
		log.refused(msg)
		fmt.Fprintln(stderr, "proctor mutate: "+safe(msg))
		return refusalReport("proctor mutate", o.reportTo.path, "", o.json, code, msg, stdout, stderr)
	}
	refuse := func(msg string) int { return stopped(exitInvalid, msg) }
	var err error
	if o.reportTo, err = screenReport(ctx, "proctor mutate", o.report, o.repo, o.config, true, stderr); err != nil {
		return stopped(openCode(err), err.Error())
	}
	if o.authoritative {
		return refuse("--authoritative isn't available: mutate runs in local mode only, and an authoritative run doesn't run mutants (OD-15)")
	}
	if name := ciVariable(); name != "" {
		return refuse(name + " is set: proctor mutate runs in local mode only, never in CI, since its scripts build and start the application from a copy of the working tree")
	}
	if o.badFlags != "" {
		return refuse(o.badFlags)
	}
	if msg := o.log.problem(); msg != "" {
		return refuse(msg)
	}
	chosen, picked := idList(o.mutants), idList(o.only)
	repo, err := gitrepo.Open(ctx, o.repo)
	if err != nil {
		return stopped(openCode(err), openRefusal(err))
	}
	defer closeRepo(repo, "proctor mutate", stderr)
	emit := func(render func(w io.Writer, asJSON bool) int) int {
		return emitLocal("proctor mutate", o.reportTo.path, o.json, stdout, stderr, render)
	}
	src := integrity.WorkTreeSource{Root: repo.Dir()}
	rep := integrity.Load(src, o.config)
	rep.CheckWorkTree(repo)
	rep.CheckDriverFolders(repo.Dir())
	if rep.Config != nil && rep.Config.Mutation == nil {
		return refuse(o.config + " has no mutation key, so there are no mutants to run; add one that names the mutants file, as the mutation testing guide shows; see MUT-01")
	}
	files, err := repo.WorkingPaths()
	if hung := repo.Hung(); hung != nil {
		return stopped(exitError, hung.Error())
	}
	if err != nil {
		return refuse(err.Error())
	}
	if rep.Config != nil {
		checkMutation(rep, repo, src, false)
	}
	dc := &driverCheck{}
	if rep.Config != nil {
		if rep.ExitCode() == exitOK {
			ctx = log.start(ctx, repo.Dir(), rep.ConfigPath)
		}
		_, dc.drivers, dc.setup = describeSteps(ctx, rep, nil, runner.Options{RepoDir: repo.Dir(), ProtectedRoot: rep.ProtectedRoot, StartTimeout: o.startTimeout, InImages: o.inImages, Homes: runner.NewDriverHomes(true)})
	}
	code = rep.ExitCode()
	if dc.setup != nil && dc.setup.ExitCode > code {
		code = dc.setup.ExitCode
	}
	if code != exitOK {
		if dc.setup != nil {
			log.refused(dc.setup.Msgs...)
		}
		return emit(func(w io.Writer, asJSON bool) int {
			return write(w, stderr, asJSON, "MUTATE", rep, dc, code, resultName(code))
		})
	}
	mutants, specs, err := selectMutation(rep, chosen, picked)
	if err != nil {
		return refuse(err.Error())
	}
	baseline, baselineIDs, unnamed := specs, []string(nil), ""
	if o.killedByOnly {
		baselineIDs, unnamed = killedByUnion(mutants)
		if baselineIDs != nil {
			baseline = onlyScenarios(specs, baselineIDs)
		}
	}
	ci, taken, why := openCopyInstance(ctx, log, rep, repo.Dir(), "proctor-mutant", copyTimes{up: o.upTimeout, down: o.downTimeout, ready: o.readyTimeout, start: o.startTimeout, inImages: o.inImages}, 1, stderr)
	if ci == nil {
		return stopped(taken, why)
	}
	defer ci.release()
	plan := mutate.Plan{
		RepoDir: repo.Dir(), Files: files, Mutants: mutants, SharedDir: ci.shared, Copy: ci.env,
		Prepare: ci.prepare, PrepareLock: ci.prepareLock, KeepGoing: o.keepGoing, Describe: foundText,
		Scenarios: func(ctx context.Context, copyDir string, written map[string]string, mu *model.Mutant) (*runner.Outcome, error) {
			run, subset := specs, len(picked) > 0
			switch {
			case o.killedByOnly && mu != nil && len(mu.KilledBy) > 0:
				run, subset = onlyScenarios(specs, model.KillerScenarios(mu.KilledBy)), true
			case mu == nil && baselineIDs != nil:
				run, subset = baseline, true
			}
			return ci.run(ctx, rep, run, copyDir, written, subset, false)
		},
	}
	if !o.noProgress {
		mp := &mutateProgress{w: stderr}
		defer mp.close()
		plan.Progress = mp.event
	}
	began := time.Now().UTC()
	out, err := mutate.Run(ctx, plan)
	ended := time.Now().UTC()
	if err != nil {
		if _, ok := errors.AsType[*workcopy.TreeError](err); ok {
			return refuse(err.Error())
		}
		return stopped(exitError, err.Error())
	}
	fillMutateTails(out, ci.opt.Scrub)
	out.Clean(ci.opt.Scrub.Clean)
	aborted := ctx.Err() != nil
	if aborted && out.ExitCode == exitOK {
		out.ExitCode = exitError
	}
	doc := mutateDoc{
		Result: resultName(out.ExitCode), ExitCode: out.ExitCode, Mode: "local", Command: "mutate", Aborted: aborted,
		Trust: map[string]any{"authoritative": false, "reason": "local mode reads the working tree; the result is not evidence for a commit"},
		Provenance: mutateProvenance{ProctorVersion: Version, Repository: repo.Dir(), Config: rep.ConfigPath, Mutants: rep.MutantsPath, SHA256: rep.Hashes,
			StartedAt: began.Format(time.RFC3339Nano), EndedAt: ended.Format(time.RFC3339Nano), DurationMS: ended.Sub(began).Milliseconds()},
		Selected: mutateSelection{Mutants: mutantIDs(mutants), Scenarios: picked, KilledByOnly: o.killedByOnly, BaselineScenarios: baselineIDs, unnamed: unnamed},
		Outcome:  out,
	}
	return emit(func(w io.Writer, asJSON bool) int { return writeMutate(w, stderr, asJSON, doc) })
}

type mutateDoc struct {
	Result     string           `json:"result"`
	ExitCode   int              `json:"exit_code"`
	Mode       string           `json:"mode"`
	Command    string           `json:"command"`
	Aborted    bool             `json:"aborted,omitempty"`
	Trust      map[string]any   `json:"trust"`
	Provenance mutateProvenance `json:"provenance"`
	Selected   mutateSelection  `json:"selected"`
	*mutate.Outcome
}

type mutateProvenance struct {
	ProctorVersion string            `json:"proctor_version"`
	Repository     string            `json:"repository,omitempty"`
	Config         string            `json:"config"`
	Mutants        string            `json:"mutants"`
	SHA256         map[string]string `json:"sha256"`
	StartedAt      string            `json:"started_at"`
	EndedAt        string            `json:"ended_at"`
	DurationMS     int64             `json:"duration_ms"`
}

type mutateSelection struct {
	Mutants           []string `json:"mutants"`
	Scenarios         []string `json:"scenarios,omitempty"`
	KilledByOnly      bool     `json:"killed_by_only,omitempty"`
	BaselineScenarios []string `json:"baseline_scenarios,omitempty"`

	unnamed string
}

func writeMutate(w, stderr io.Writer, asJSON bool, doc mutateDoc) int {
	if asJSON {
		return writeJSON(w, stderr, "proctor mutate", doc, doc.ExitCode)
	}
	fmt.Fprintf(w, "PROCTOR MUTATE  (local, non-authoritative)\n\nConfiguration:   %s\nMutants:         %s (%d selected)\n",
		safe(doc.Provenance.Config), safe(doc.Provenance.Mutants), len(doc.Selected.Mutants))
	if len(doc.Selected.Scenarios) > 0 {
		fmt.Fprintf(w, "Scenarios:       %s\n", safe(strings.Join(doc.Selected.Scenarios, ", ")))
	}
	if doc.Selected.KilledByOnly {
		fmt.Fprintln(w, "Selection:       --killed-by-only: each mutant with killed_by ran only those scenarios")
	}
	if doc.Prepare != nil {
		fmt.Fprintf(w, "Prepare:         %s\n", scriptLine(&doc.Prepare.Script))
		writeScriptTails(w, "                 ", doc.Prepare)
	}
	if doc.Logs != "" {
		fmt.Fprintf(w, "Logs:            %s\n", safe(doc.Logs))
	}
	fmt.Fprintf(w, "Baseline:        %s\n", safe(resultLine(doc.Baseline)+baselineScope(doc.Selected)+scriptLogs(doc.Baseline)))
	writeScriptTails(w, "                 ", doc.Baseline.Up, doc.Baseline.Down)
	for _, f := range doc.Baseline.Failures {
		fmt.Fprintf(w, "                 %s\n", safe(failureLine(f)))
	}
	if e := doc.Baseline.FirstError; e != nil && doc.Baseline.Verdict == mutate.Errored {
		fmt.Fprintf(w, "                 %s\n", safe("first error: "+e.Line()))
	}
	fmt.Fprintln(w)
	for _, r := range doc.Mutants {
		fmt.Fprintf(w, "  %-12s %-16s %s\n", safe(r.ID), r.Verdict, safe(mutantLine(r)))
		if f, ok := killer(r); ok {
			fmt.Fprintf(w, "  %-12s %-16s %s\n", "", "", safe("by "+failureLine(f)))
		}
		if r.FirstError != nil && r.Verdict == mutate.Errored {
			fmt.Fprintf(w, "  %-12s %-16s %s\n", "", "", safe("first error: "+r.FirstError.Line()))
		}
		if r.Verdict != mutate.NotRun {
			writeScriptTails(w, strings.Repeat(" ", 32), r.Up, r.Down)
		}
	}
	if doc.Stopped != "" {
		fmt.Fprintf(w, "\nStopped: %s\n", safe(doc.Stopped))
	}
	if doc.Aborted {
		fmt.Fprintln(w, "\nABORTED  the run was interrupted (SIGINT or SIGTERM); no mutant started after it")
	}
	for _, l := range doc.Leftovers {
		fmt.Fprintf(w, "Not removed: %s\n", safe(l))
	}
	c := doc.Counts
	harmless := ""
	if slices.ContainsFunc(doc.Mutants, func(r mutate.Result) bool { return r.Harmless }) {
		harmless = fmt.Sprintf("   harmless %d   false_alarm %d", c[mutate.Harmless], c[mutate.FalseAlarm])
	}
	fmt.Fprintf(w, "\nMutants: %d   killed %d   survived %d   killed_elsewhere %d   error %d   not_run %d%s   (%s)\n",
		len(doc.Mutants), c[mutate.Killed], c[mutate.Survived], c[mutate.KilledElsewhere], c[mutate.Errored], c[mutate.NotRun], harmless,
		campaignTime(doc.Provenance.DurationMS))
	fmt.Fprintf(w, "RESULT: %s (exit %d, local, non-authoritative)\n", strings.ToUpper(doc.Result), doc.ExitCode)
	return doc.ExitCode
}

func campaignTime(ms int64) string {
	d := time.Duration(ms) * time.Millisecond
	if d >= time.Second {
		d = d.Round(time.Second)
	}
	return duration.Format(d)
}

func resultLine(r mutate.Result) string {
	s := string(r.Verdict)
	if r.Summary != nil {
		s += fmt.Sprintf(" (%s: passed %d, failed %d, errors %d, not run %d)", plural.Count(r.Summary.Scenarios, "scenario"), r.Summary.Passed, r.Summary.Failed, r.Summary.Errors, r.Summary.NotRun)
	}
	if r.Message != "" {
		s += "; " + r.Message
	}
	return s
}

func mutantLine(r mutate.Result) string {
	s := r.Title
	if len(r.Failed) > 0 {
		s += "  (failed: " + strings.Join(r.Failed, ", ") + ")"
	}
	if r.Message != "" && r.Verdict != mutate.NotRun {
		s += "  " + r.Message + scriptLogs(r)
	}
	return s
}

func fillMutateTails(out *mutate.Outcome, scrub *runner.SharedScrub) {
	hidden := runner.SensitiveValues(os.Environ())
	fillScriptTails([]*runner.SharedScrub{scrub}, hidden, out.Prepare)
	results := []*mutate.Result{&out.Baseline}
	for i := range out.Mutants {
		results = append(results, &out.Mutants[i])
	}
	for _, r := range results {
		fillScriptTails([]*runner.SharedScrub{scrub}, append(append([]string{}, hidden...), r.Hidden()...), r.Up, r.Down)
	}
}

func fillScriptTails(scrubs []*runner.SharedScrub, hide []string, scripts ...*workcopy.Script) {
	for _, sc := range scripts {
		if sc == nil || sc.OK() || sc.Log == "" {
			continue
		}
		lines := logTail(sc.Log)
		for i, line := range lines {
			for _, scrub := range scrubs {
				line = scrub.CleanAlso(line, hide)
			}
			lines[i] = cutLine(line)
		}
		sc.LogTail = lines
	}
}

func writeScriptTails(w io.Writer, indent string, scripts ...*workcopy.Script) {
	for _, sc := range scripts {
		if sc != nil && !sc.OK() && sc.Log != "" {
			writeTail(w, indent, sc.Log, sc.LogTail)
		}
	}
}

func scriptLogs(r mutate.Result) string {
	var logs []string
	for _, sc := range []*workcopy.Script{r.Up, r.Down} {
		if sc != nil && !sc.OK() && sc.Log != "" {
			logs = append(logs, sc.Log)
		}
	}
	if len(logs) == 0 {
		return ""
	}
	return "; see " + strings.Join(logs, " and ")
}

func killer(r mutate.Result) (mutate.Failure, bool) {
	if r.Verdict != mutate.Killed && r.Verdict != mutate.KilledElsewhere && r.Verdict != mutate.FalseAlarm || len(r.Failures) == 0 {
		return mutate.Failure{}, false
	}
	for _, f := range r.Failures {
		if slices.ContainsFunc(r.KilledBy, func(k model.Killer) bool { return k.Scenario == f.Scenario }) {
			return f, true
		}
	}
	return r.Failures[0], true
}

func failureLine(f mutate.Failure) string {
	s := f.Scenario
	switch {
	case f.Step != "" && f.Case != "":
		s += " case " + f.Case + " step " + f.Step
	case f.Step != "":
		s += " step " + f.Step
	}
	switch {
	case f.Assertion != nil:
		s += ": " + strings.TrimSpace(f.Assertion.Kind+" "+f.Assertion.Target)
		if f.Assertion.Claim != nil {
			s += fmt.Sprintf(" claim[%d]", *f.Assertion.Claim)
		}
		s += ": " + f.Assertion.Message
	case f.Message != "":
		s += ": " + f.Message
	case f.Reason != "":
		s += ": " + f.Reason
	}
	return s
}

func baselineScope(sel mutateSelection) string {
	switch {
	case !sel.KilledByOnly || (sel.BaselineScenarios == nil && sel.unnamed == ""):
		return ""
	case sel.BaselineScenarios != nil:
		return "; --killed-by-only: only the scenarios the mutants' killed_by name (" + strings.Join(sel.BaselineScenarios, ", ") + ")"
	}
	return "; every selected scenario, since mutant " + sel.unnamed + " has no killed_by, so it runs them all"
}

func killedByUnion(mutants []model.Mutant) ([]string, string) {
	var ids []string
	seen := map[string]bool{}
	for _, m := range mutants {
		if len(m.KilledBy) == 0 {
			return nil, m.ID
		}
		for _, id := range model.KillerScenarios(m.KilledBy) {
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	return ids, ""
}

func onlyScenarios(specs []runner.SpecFile, ids []string) []runner.SpecFile {
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	return runner.OnlyScenarios(specs, want)
}

type mutateProgress struct {
	w    io.Writer
	mu   sync.Mutex
	stop chan struct{}
}

func (p *mutateProgress) event(ev mutate.Event) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.halt()
	name := fmt.Sprintf("[%d/%d] %s", ev.Index, ev.Total, ev.Label)
	if ev.Index == 0 {
		name = ev.Label
	}
	if !ev.Done {
		stop := make(chan struct{})
		p.stop = stop
		go p.watch(name, time.Now(), stop)
		return
	}
	r := ev.Result
	line := fmt.Sprintf("proctor mutate: %-20s %-16s %5.1fs", safe(name), r.Verdict, float64(r.DurationMS)/1000)
	switch {
	case len(r.Failed) > 0:
		line += "  failed: " + safe(strings.Join(r.Failed, ", "))
	case r.Summary != nil && r.Verdict == mutate.Passed:
		line += fmt.Sprintf("  %s passed", plural.Count(r.Summary.Passed, "scenario"))
	}
	message, firstError := r.Unquoted()
	if message != "" {
		line += "  " + safe(message+scriptLogs(*r))
	}
	if firstError != "" {
		line += "; first error: " + safe(firstError)
	}
	fmt.Fprintln(p.w, line)
}

func (p *mutateProgress) watch(name string, began time.Time, stop chan struct{}) {
	t := time.NewTicker(progressEvery)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
		}
		p.mu.Lock()
		select {
		case <-stop:
		default:
			fmt.Fprintf(p.w, "proctor mutate: %-20s %-16s %3ds\n", safe(name), "running", int(time.Since(began).Round(time.Second)/time.Second))
		}
		p.mu.Unlock()
	}
}

func (p *mutateProgress) halt() {
	if p.stop != nil {
		close(p.stop)
		p.stop = nil
	}
}

func (p *mutateProgress) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.halt()
}

func idList(raw []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, part := range raw {
		if id := strings.TrimSpace(part); !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func selectMutation(rep *integrity.Report, chosen, picked []string) ([]model.Mutant, []runner.SpecFile, error) {
	mutants := rep.Mutants
	if len(chosen) > 0 {
		known := map[string]bool{}
		for _, m := range rep.Mutants {
			known[m.ID] = true
		}
		want := map[string]bool{}
		for _, id := range chosen {
			if !known[id] {
				return nil, nil, fmt.Errorf("--mutants names %q, which isn't a mutant in %s%s", id, rep.MutantsPath, scenarioHint(rep, id))
			}
			want[id] = true
		}
		mutants = nil
		for _, m := range rep.Mutants {
			if want[m.ID] {
				mutants = append(mutants, m)
			}
		}
	}
	specs := specFiles(rep)
	if len(picked) == 0 {
		return mutants, specs, nil
	}
	selected, _, err := selectScenarios(rep, picked, "")
	if err != nil {
		return nil, nil, fmt.Errorf("--only: %v", err)
	}
	want := map[string]bool{}
	var out []runner.SpecFile
	for _, f := range selected {
		for _, sc := range f.Spec.Scenarios {
			want[sc.ID] = true
		}
		if len(f.Spec.Scenarios) > 0 {
			out = append(out, f)
		}
	}
	for _, m := range mutants {
		for _, id := range model.KillerScenarios(m.KilledBy) {
			if !want[id] {
				return nil, nil, fmt.Errorf("mutant %s has killed_by %s, which --only leaves out; select it too, or leave the mutant out with --mutants", m.ID, id)
			}
		}
	}
	return mutants, out, nil
}

func scenarioHint(rep *integrity.Report, id string) string {
	if _, _, err := selectScenarios(rep, []string{id}, ""); err == nil {
		return "; it names a scenario, table or specification: --mutants picks mutants, and --only picks the scenarios they run against, as run --only does"
	}
	if s := didYouMean(otherCase([]string{id}, mutantIDs(rep.Mutants))); s != "" {
		return "; " + s
	}
	return ""
}

func mutantIDs(ms []model.Mutant) []string {
	out := make([]string, 0, len(ms))
	for _, m := range ms {
		out = append(out, m.ID)
	}
	return out
}
