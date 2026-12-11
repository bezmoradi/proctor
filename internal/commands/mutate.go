package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"proctor/internal/gitrepo"
	"proctor/internal/integrity"
	"proctor/internal/lifecycle"
	"proctor/internal/model"
	"proctor/internal/mutate"
	"proctor/internal/runner"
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
	set                                  func(name string) bool
}

func newMutateCmd(stdout, stderr io.Writer) *cobra.Command {
	var o mutateOptions
	cmd := &cobra.Command{
		Use:   "mutate",
		Short: "Build and run each declared mutant of the application from a copy of the working tree, and check that the specifications fail it",
		Example: `  proctor mutate
  proctor mutate --mutants M-01,M-02 --report /tmp/mutate.json
  proctor mutate --mutants M-03 --only USR-001 --only USR-002
  proctor mutate --killed-by-only`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			o.set = cmd.Flags().Changed
			return exitWith(mutateRun(o, stdout, stderr))
		},
	}
	addCommon(cmd, &o.common)
	f := cmd.Flags()
	f.StringSliceVar(&o.mutants, "mutants", nil, "run only these mutants, by id (comma-separated or repeated); the baseline always runs")
	f.StringSliceVar(&o.only, "only", nil, "run every copy against just these scenarios, tables, table cases or specification ids, as run --only takes them (comma-separated or repeated); every selected mutant's killed_by must be among them")
	f.StringVar(&o.report, "report", "", "where to write the JSON report, with mode 0600")
	f.BoolVar(&o.keepGoing, "keep-going", false, "go on to the next mutant after an up script fails (never after a down script fails or an up script times out)")
	f.DurationVar(&o.upTimeout, "up-timeout", 45*time.Minute, "time limit for each run of the up script")
	f.DurationVar(&o.downTimeout, "down-timeout", 10*time.Minute, "time limit for each run of the down script")
	f.DurationVar(&o.readyTimeout, "ready-timeout", 30*time.Second, "how long to wait for every driver to report its target ready")
	addDriverFlags(cmd, &o.inImages, &o.startTimeout)
	f.BoolVar(&o.killedByOnly, "killed-by-only", false, "run each mutant that has killed_by against only those scenarios, so a scenario that kills a mutant it doesn't name goes unseen (no killed_elsewhere)")
	f.BoolVar(&o.noProgress, "no-progress", false, "don't write a line to stderr as each copy finishes")
	f.BoolVar(&o.authoritative, "authoritative", false, "refused: proctor mutate runs in local mode only")
	_ = f.MarkHidden("authoritative")
	return cmd
}

func mutateRun(o mutateOptions, stdout, stderr io.Writer) (code int) {
	ctx, stop := interruptContext()
	defer stop()
	defer func() {
		if v := recover(); v != nil {
			code = reportInternal(v, o.report, false, o.json, stdout, stderr)
		}
	}()
	refuse := func(msg string) int {
		fmt.Fprintln(stderr, "proctor mutate: "+safe(msg))
		return reportRefusal(o.report, false, false, exitInvalid, msg, stdout, stderr)
	}
	if o.authoritative {
		return refuse("--authoritative isn't available: mutate runs in local mode only, and an authoritative run doesn't run mutants (OD-15)")
	}
	for _, name := range []string{"CI", "GITHUB_ACTIONS"} {
		if _, set := os.LookupEnv(name); set {
			return refuse(name + " is set: proctor mutate runs in local mode only, never in CI, since its scripts build and start the application from a copy of the working tree")
		}
	}
	if o.report != "" {
		if err := checkReportPath(o.report); err != nil {
			fmt.Fprintln(stderr, "proctor mutate: --report "+safe(err.Error()))
			return exitInvalid
		}
	}
	if o.upTimeout <= 0 || o.downTimeout <= 0 || o.readyTimeout <= 0 {
		return refuse("--up-timeout, --down-timeout and --ready-timeout must be positive")
	}
	chosen, err := idList("--mutants", o.mutants)
	if err != nil {
		return refuse(err.Error())
	}
	picked, err := idList("--only", o.only)
	if err != nil {
		return refuse(err.Error())
	}
	repo, err := gitrepo.Open(o.repo)
	if err != nil {
		return refuse(err.Error())
	}
	emit := func(render func(w io.Writer, asJSON bool) int) int {
		return emitLocal(o.report, o.json, stdout, stderr, render)
	}
	src := integrity.WorkTreeSource{Root: repo.Dir()}
	rep := integrity.Load(src, o.config)
	rep.CheckWorkTree(repo)
	rep.CheckDriverFolders(repo.Dir())
	if rep.Config != nil && rep.Config.Mutation == nil {
		return refuse(o.config + " has no mutation key, so there are no mutants to run; add one that names the mutants file, as the mutation testing guide shows; see MUT-01")
	}
	files, err := mutate.ListFiles(repo.Dir())
	if err != nil {
		return refuse(err.Error())
	}
	if rep.Config != nil {
		checkMutation(rep, repo.Dir(), src, false)
	}
	dc := &driverCheck{}
	if rep.Config != nil {
		_, dc.drivers, dc.setup = describeSteps(ctx, rep, nil, runner.Options{RepoDir: repo.Dir(), ProtectedRoot: rep.ProtectedRoot, StartTimeout: o.startTimeout, InImages: o.inImages, Homes: runner.NewDriverHomes(true)})
	}
	code = rep.ExitCode()
	if dc.setup != nil && dc.setup.ExitCode > code {
		code = dc.setup.ExitCode
	}
	if code != exitOK {
		return emit(func(w io.Writer, asJSON bool) int { return write(w, asJSON, "MUTATE", rep, dc, code, resultName(code)) })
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
	envPrepare, envUp, envDown := rep.EnvironmentScripts()
	base, err := instancesFolder(rep.Config.InstancePrefix(), repo.Dir())
	if err != nil {
		return refuse("instance folders: " + err.Error())
	}
	here, err := checkoutFolder(base, repo.Dir())
	if err != nil {
		return refuse("instance folders: " + err.Error())
	}
	shared := filepath.Join(here, sharedDir)
	if err := privateFolder(shared); err != nil {
		return refuse("the shared folder: " + err.Error())
	}
	slots, err := lifecycle.AcquireSlots(base, 1, model.MaxSlots, keptAt(base))
	if err != nil {
		return refuse("instance slots: " + err.Error())
	}
	defer slots.Release()
	inst := model.NewInstance(rep.Config.InstancePrefix(), slots.Indexes[0])
	home := slotHome(base, inst.Index)
	inst.Dir = filepath.Join(home, "state")
	kept := ""
	if leftUp(home) {
		kept = filepath.Join(base, model.InstanceNumber(inst.Index)+"."+recoverLog)
		vars := lifecycle.ScriptEnv("PROCTOR_INSTANCE="+strconv.Itoa(inst.Index), "PROCTOR_INSTANCES=1", "PROCTOR_INSTANCE_NAME="+inst.Name,
			"PROCTOR_INSTANCE_DIR="+inst.Dir, lifecycle.EnvFileVar+"="+filepath.Join(home, "env"), lifecycle.SharedDirVar+"="+shared, lifecycle.CheckoutVar+"="+repo.Dir())
		r := runLogged(context.WithoutCancel(ctx), nil, filepath.Join(repo.Dir(), filepath.FromSlash(envDown)), repo.Dir(), kept, o.downTimeout, vars)
		fmt.Fprintf(stderr, "proctor: instance %d's last run never ran its down script, so it ran first: %s; see %s\n", inst.Index, scriptLine(&r), filepath.Join(home, recoverLog))
	}
	if err := homeFolder(home, inst.Dir, kept); err != nil {
		return refuse("instance folder: " + err.Error())
	}
	opt := runner.Options{ReadyTimeout: o.readyTimeout, StartTimeout: o.startTimeout, InImages: o.inImages, Homes: runner.NewDriverHomes(true), LookupEnv: os.LookupEnv, RepoDir: repo.Dir(),
		ProtectedRoot: rep.ProtectedRoot, Instance: &inst, Scrub: runner.NewSharedScrub()}
	abs := func(p string) string { return filepath.Join(repo.Dir(), filepath.FromSlash(p)) }
	plan := mutate.Plan{
		Env: []string{"PROCTOR_INSTANCE=" + strconv.Itoa(inst.Index), "PROCTOR_INSTANCES=1", "PROCTOR_INSTANCE_NAME=" + inst.Name, "PROCTOR_INSTANCE_DIR=" + inst.Dir,
			lifecycle.SharedDirVar + "=" + shared},
		SharedDir:   shared,
		InstanceDir: inst.Dir,
		RepoDir:     repo.Dir(), Files: files, Mutants: mutants,
		Up: envUp, Down: envDown, LogDir: home, Marker: filepath.Join(home, upMarker),
		UpTimeout: o.upTimeout, DownTimeout: o.downTimeout, KeepGoing: o.keepGoing, Describe: assertionText,
		Scenarios: func(ctx context.Context, copyDir string, written map[string]string, mu *model.Mutant) (*runner.Outcome, error) {
			b, err := readBinding(inst.Text(model.InstanceBinding))
			if err != nil {
				return nil, err
			}
			mutantOpt := opt
			mutantOpt.LookupEnv = func(name string) (string, bool) {
				if v, ok := written[name]; ok {
					return v, true
				}
				return os.LookupEnv(name)
			}
			mutantOpt.Checkout = copyDir
			mutantOpt.Subset = len(picked) > 0
			run := specs
			switch {
			case o.killedByOnly && mu != nil && len(mu.KilledBy) > 0:
				run = onlyScenarios(specs, mu.KilledBy)
				mutantOpt.Subset = true
			case mu == nil && baselineIDs != nil:
				run = baseline
				mutantOpt.Subset = true
			}
			iq := newInstanceQueue(rep, run, 1)
			mutantOpt.Queue, mutantOpt.Placed = iq.queue, iq.placed
			rn, err := runner.New(rep.Config, run, b, mutantOpt)
			if err != nil {
				return nil, err
			}
			defer rn.Close()
			part := runner.Part{Instance: inst, Outcome: rn.Run(ctx)}
			stoppedPart(&part, rn)
			runner.AddLeftOver(iq.queue, []runner.Part{part})
			return runner.Combine(part.Outcome.RunID, []runner.Part{part}, run, iq.placed, manifestOrder(rep)), nil
		},
	}
	if envPrepare != "" {
		plan.Prepare, plan.PrepareLock = abs(envPrepare), filepath.Join(base, "prepare.lock")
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
		if _, ok := errors.AsType[*mutate.TreeError](err); ok {
			return refuse(err.Error())
		}
		fmt.Fprintln(stderr, "proctor mutate: "+safe(err.Error()))
		return reportRefusal(o.report, false, false, exitError, err.Error(), stdout, stderr)
	}
	fillMutateTails(out, opt.Scrub)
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
	return emit(func(w io.Writer, asJSON bool) int { return writeMutate(w, asJSON, doc) })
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

func writeMutate(w io.Writer, asJSON bool, doc mutateDoc) int {
	if asJSON {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		_ = enc.Encode(doc)
		return doc.ExitCode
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
		writeMutateTails(w, doc.Prepare, nil, "                 ")
	}
	if doc.Logs != "" {
		fmt.Fprintf(w, "Logs:            %s\n", safe(doc.Logs))
	}
	fmt.Fprintf(w, "Baseline:        %s\n", safe(resultLine(doc.Baseline)+baselineScope(doc.Selected)+scriptLogs(doc.Baseline)))
	writeMutateTails(w, doc.Baseline.Up, doc.Baseline.Down, "                 ")
	for _, f := range doc.Baseline.Failures {
		fmt.Fprintf(w, "                 %s\n", safe(failureLine(f)))
	}
	if e := doc.Baseline.FirstError; e != nil && doc.Baseline.Verdict == mutate.Errored {
		fmt.Fprintf(w, "                 %s\n", safe("first error: "+errorLine(*e)))
	}
	fmt.Fprintln(w)
	for _, r := range doc.Mutants {
		fmt.Fprintf(w, "  %-12s %-16s %s\n", safe(r.ID), r.Verdict, safe(mutantLine(r)))
		if f, ok := killer(r); ok {
			fmt.Fprintf(w, "  %-12s %-16s %s\n", "", "", safe("by "+failureLine(f)))
		}
		if r.FirstError != nil && r.Verdict == mutate.Errored {
			fmt.Fprintf(w, "  %-12s %-16s %s\n", "", "", safe("first error: "+errorLine(*r.FirstError)))
		}
		if r.Verdict != mutate.NotRun {
			writeMutateTails(w, r.Up, r.Down, strings.Repeat(" ", 32))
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
	fmt.Fprintf(w, "\nMutants: %d   killed %d   survived %d   killed_elsewhere %d   error %d   not_run %d   (%s)\n",
		len(doc.Mutants), c[mutate.Killed], c[mutate.Survived], c[mutate.KilledElsewhere], c[mutate.Errored], c[mutate.NotRun],
		(time.Duration(doc.Provenance.DurationMS) * time.Millisecond).Round(time.Second))
	fmt.Fprintf(w, "RESULT: %s (exit %d, local, non-authoritative)\n", strings.ToUpper(doc.Result), doc.ExitCode)
	return doc.ExitCode
}

func resultLine(r mutate.Result) string {
	s := string(r.Verdict)
	if r.Summary != nil {
		s += fmt.Sprintf(" (%d scenario%s: passed %d, failed %d, errors %d, not run %d)", r.Summary.Scenarios, plural(r.Summary.Scenarios), r.Summary.Passed, r.Summary.Failed, r.Summary.Errors, r.Summary.NotRun)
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
	hidden := sensitiveEnv()
	fill := func(sc *mutate.Script, hide []string) {
		if sc == nil || sc.OK() || sc.Log == "" {
			return
		}
		lines := logTail(sc.Log)
		for i, line := range lines {
			lines[i] = cutLine(scrub.CleanAlso(line, hide))
		}
		sc.LogTail = lines
	}
	fill(out.Prepare, hidden)
	results := []*mutate.Result{&out.Baseline}
	for i := range out.Mutants {
		results = append(results, &out.Mutants[i])
	}
	for _, r := range results {
		hide := append(append([]string{}, hidden...), r.Hidden()...)
		fill(r.Up, hide)
		fill(r.Down, hide)
	}
}

func writeMutateTails(w io.Writer, up, down *mutate.Script, indent string) {
	for _, sc := range []*mutate.Script{up, down} {
		if sc != nil && !sc.OK() && sc.Log != "" {
			writeTail(w, indent, sc.Log, sc.LogTail)
		}
	}
}

func scriptLogs(r mutate.Result) string {
	var logs []string
	for _, sc := range []*mutate.Script{r.Up, r.Down} {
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
	if r.Verdict != mutate.Killed && r.Verdict != mutate.KilledElsewhere || len(r.Failures) == 0 {
		return mutate.Failure{}, false
	}
	for _, f := range r.Failures {
		if slices.Contains(r.KilledBy, f.Scenario) {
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
		for _, id := range m.KilledBy {
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	return ids, ""
}

func errorLine(f mutate.Failure) string {
	s := f.Scenario
	switch {
	case f.Table != "" && f.Step != "":
		s = "table " + f.Table
	case f.Table != "":
		s = "table " + f.Table + " case " + f.Scenario
	}
	if f.Step != "" {
		phase := "step"
		if f.Phase != "" && f.Phase != runner.PhaseVerification {
			phase = f.Phase
		}
		if f.Case != "" {
			s += " case " + f.Case
		}
		s += " " + phase + " " + f.Step
	}
	s += ": " + string(f.Result)
	var why []string
	if f.Reason != "" {
		why = append(why, f.Reason)
	}
	if f.Cause != "" {
		why = append(why, "cause "+f.Cause)
	}
	if len(why) > 0 {
		s += " (" + strings.Join(why, ", ") + ")"
	}
	if f.Message != "" {
		s += ": " + f.Message
	}
	return s
}

func assertionText(a runner.Assertion) string {
	var text strings.Builder
	text.WriteString(describe(a))
	if len(a.Secrets) > 0 {
		text.WriteString("; it holds " + strings.Join(a.Secrets, " and ") + ", shown as [redacted]")
	}
	for _, why := range a.Redacted {
		text.WriteString("; " + why)
	}
	return text.String()
}

func onlyScenarios(specs []runner.SpecFile, ids []string) []runner.SpecFile {
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	var out []runner.SpecFile
	for _, f := range specs {
		cp := *f.Spec
		cp.Scenarios = nil
		for _, sc := range f.Spec.Scenarios {
			if want[sc.ID] {
				cp.Scenarios = append(cp.Scenarios, sc)
			}
		}
		if len(cp.Scenarios) > 0 {
			out = append(out, runner.SpecFile{Path: f.Path, Spec: &cp})
		}
	}
	return out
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
		line += fmt.Sprintf("  %d scenario%s passed", r.Summary.Passed, plural(r.Summary.Passed))
	}
	if r.Message != "" {
		line += "  " + safe(r.Message+scriptLogs(*r))
	}
	if r.FirstError != nil && r.Verdict == mutate.Errored {
		line += "; first error: " + safe(errorLine(*r.FirstError))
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

func idList(flag string, raw []string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, part := range raw {
		id := strings.TrimSpace(part)
		if id == "" {
			return nil, fmt.Errorf("%s has an empty id; give ids separated by commas or repeat the flag", flag)
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out, nil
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
		for _, id := range m.KilledBy {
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
	return ""
}

func mutantIDs(ms []model.Mutant) []string {
	out := make([]string, 0, len(ms))
	for _, m := range ms {
		out = append(out, m.ID)
	}
	return out
}
