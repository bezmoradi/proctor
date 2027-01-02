package commands

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/discover"
	"proctor/internal/expr"
	"proctor/internal/gitrepo"
	"proctor/internal/integrity"
	"proctor/internal/lifecycle"
	"proctor/internal/model"
	"proctor/internal/runner"
	"proctor/internal/workcopy"
)

type discoverOptions struct {
	common
	report, replay, promote   string
	authoritative, noProgress bool
	upTimeout, downTimeout    time.Duration
	readyTimeout              time.Duration
	startTimeout              time.Duration
	inImages                  bool
	reuse                     int
	badFlags                  string
	log                       logChoice
	reportTo                  reportTarget
}

const maxDiscoverReport = 64 << 20

func newDiscoverCmd(stdout, stderr io.Writer) *cobra.Command {
	var o discoverOptions
	cmd := &cobra.Command{
		Use:   "discover",
		Short: "Search the application for counterexamples the specifications miss",
		Long: `Runs the discovery campaign's catalogue checks, checkpoints, implications, sequences, generated
table cases, faults, changed expectations and comparison with a reference against the
application from a copy of the working tree, and reports each counterexample.`,
		Example: `  proctor discover
  proctor discover --report /tmp/discover.json
  proctor discover --reuse-instance 1
  proctor discover --replay /tmp/discover.json --promote /tmp/found`,
		Args:        noArgs,
		Annotations: map[string]string{refusesFlagValuesItself: "discover"},
		RunE: func(cmd *cobra.Command, args []string) error {
			o.badFlags = cmp.Or(badFlagValues(cmd), reuseRefusal(cmd, o.reuse))
			return exitWith(discoverRun(o, stdout, stderr))
		},
	}
	addCommon(cmd, &o.common)
	f := cmd.Flags()
	f.StringVar(&o.report, "report", "", "where to write the JSON report, with mode 0600")
	f.StringVar(&o.replay, "replay", "", "run again the counterexamples a report of proctor discover holds, row for row, instead of generating cases")
	f.StringVar(&o.promote, "promote", "", "write each counterexample's shrunk row or faulted scenario as YAML to this folder, outside the repository and new or empty, and run it again from there")
	f.DurationVar(&o.upTimeout, "up-timeout", defaultUpTimeout, "time limit for the prepare and up scripts")
	f.DurationVar(&o.downTimeout, "down-timeout", defaultDownTimeout, "time limit for the down script")
	f.DurationVar(&o.readyTimeout, "ready-timeout", runner.DefaultReadyTimeout, "how long to wait for every driver to report its target ready")
	addDriverFlags(cmd, &o.inImages, &o.startTimeout)
	addLogFlag(cmd, &o.log)
	f.IntVar(&o.reuse, "reuse-instance", 0, "run against instance N, which proctor env up left up, without running prepare, up or down")
	f.BoolVar(&o.noProgress, "no-progress", false, "don't write a line to stderr as each batch of cases finishes")
	f.BoolVar(&o.authoritative, "authoritative", false, "refused: proctor discover runs in local mode only")
	_ = f.MarkHidden("authoritative")
	return cmd
}

func reuseRefusal(cmd *cobra.Command, n int) string {
	if !cmd.Flags().Changed("reuse-instance") {
		return ""
	}
	for _, name := range []string{"up-timeout", "down-timeout"} {
		if cmd.Flags().Changed(name) {
			return "--reuse-instance and --" + name + " don't go together: --reuse-instance runs against an instance that is already up, without starting or stopping it (" + keptRule + ")"
		}
	}
	return instanceFlagRefusal("reuse-instance", n)
}

func discoverRun(o discoverOptions, stdout, stderr io.Writer) (code int) {
	ctx, stop := interruptContext(stdout, stderr)
	defer stop()
	log := newRunLog("discover", o.log, stdout, stderr)
	defer func() { log.end(code) }()
	defer func() {
		if v := recover(); v != nil {
			log.panicked(v)
			code = internalReport("proctor discover", v, o.reportTo.path, "", o.json, stdout, stderr)
		}
	}()
	defer func() { o.reportTo.noteWithheld("proctor discover", stderr) }()
	stopped := func(code int, msg string) int {
		log.refused(msg)
		fmt.Fprintln(stderr, "proctor discover: "+safe(msg))
		return refusalReport("proctor discover", o.reportTo.path, "", o.json, code, msg, stdout, stderr)
	}
	refuse := func(msg string) int { return stopped(exitInvalid, msg) }
	var err error
	if o.reportTo, err = screenReport(ctx, "proctor discover", o.report, o.repo, o.config, true, stderr); err != nil {
		return stopped(openCode(err), err.Error())
	}
	if o.authoritative {
		return refuse("--authoritative isn't available: discover runs in local mode only, and what it finds never changes a verdict (OD-15)")
	}
	if name := ciVariable(); name != "" {
		return refuse(name + " is set: proctor discover runs in local mode only, never in CI, since its scripts build and start the application from a copy of the working tree")
	}
	if o.badFlags != "" {
		return refuse(o.badFlags)
	}
	if msg := o.log.problem(); msg != "" {
		return refuse(msg)
	}
	var replay discover.Saved
	if o.replay != "" {
		var err error
		if replay, err = readDiscoverReport(o.replay); err != nil {
			return refuse("--replay " + err.Error())
		}
	}
	repo, err := gitrepo.Open(ctx, o.repo)
	if err != nil {
		return stopped(openCode(err), openRefusal(err))
	}
	defer closeRepo(repo, "proctor discover", stderr)
	promote := ""
	if o.promote != "" {
		root, err := repoRoot(repo.Dir())
		if err != nil {
			return refuse(err.Error())
		}
		real, inside, err := outsideFolder(ctx, o.promote, root, false, "")
		switch {
		case err != nil:
			return stopped(openCode(err), "--promote "+err.Error())
		case inside:
			return refuse("--promote " + o.promote + " is inside the repository; write the rows outside it, so a code owner reads each one before it goes into a specification")
		}
		if err := privateFolder(real); err != nil {
			return refuse("--promote " + err.Error())
		}
		promote = real
	}
	emit := func(render func(w io.Writer, asJSON bool) int) int {
		return emitLocal("proctor discover", o.reportTo.path, o.json, stdout, stderr, render)
	}
	src := integrity.WorkTreeSource{Root: repo.Dir()}
	rep := integrity.Load(src, o.config)
	rep.CheckWorkTree(repo)
	rep.CheckDriverFolders(repo.Dir())
	if rep.Config != nil && rep.Config.Discovery == "" {
		return refuse(o.config + " has no discovery key, so there is no campaign to run; add one that names the discovery file, as the discovery guide shows")
	}
	files, err := repo.WorkingPaths()
	if hung := repo.Hung(); hung != nil {
		return stopped(exitError, hung.Error())
	}
	if err != nil {
		return refuse(err.Error())
	}
	dc := &driverCheck{}
	if rep.Config != nil {
		if rep.ExitCode() == exitOK {
			ctx = log.start(ctx, repo.Dir(), rep.ConfigPath)
		}
		opt := runner.Options{RepoDir: repo.Dir(), ProtectedRoot: rep.ProtectedRoot, StartTimeout: o.startTimeout, InImages: o.inImages, Homes: runner.NewDriverHomes(true)}
		_, dc.drivers, dc.setup = describeSteps(ctx, rep, nil, opt)
		if dc.setup == nil && o.replay == "" {
			dc.drivers = runner.WithCheck(dc.drivers, checkSamples(ctx, rep, src, nil, opt))
		}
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
			return write(w, stderr, asJSON, "DISCOVER", rep, dc, code, resultName(code))
		})
	}
	writeDriverRestarts(stderr, dc.drivers)
	writeShutdownProblems(stderr, dc.drivers)
	diff := rep.Discovery.Differential
	if len(replay.Differences) > 0 && diff == nil {
		return refuse("--replay " + o.replay + " holds differences from a reference, but " + rep.DiscoveryPath + " has no differential, so there is no reference to start")
	}
	times := copyTimes{up: o.upTimeout, down: o.downTimeout, ready: o.readyTimeout, start: o.startTimeout, inImages: o.inImages, reuse: o.reuse}
	compares, numbers := diff != nil && (o.replay == "" || len(replay.Differences) > 0), 1
	if compares {
		numbers = 2
	}
	ci, taken, why := openCopyInstance(ctx, log, rep, repo.Dir(), "proctor-discover", times, numbers, stderr)
	if ci == nil {
		return stopped(taken, why)
	}
	defer ci.release()
	ci.opt.Scans = runner.NewSharedScans()
	if o.replay == "" {
		ci.opt.Implications = rep.Discovery.Implications
	}
	if len(rep.Discovery.Faults) > 0 || len(replay.Faults) > 0 {
		ci.opt.KeepFacts = true
	}
	plan := discover.Plan{
		RepoDir: repo.Dir(), Files: files, ConfigPath: rep.ConfigPath, SharedDir: ci.shared, Copy: ci.env,
		Prepare: ci.prepare, PrepareLock: ci.prepareLock, Campaign: rep.Discovery, CampaignSum: rep.Hashes[rep.DiscoveryPath], Replay: replay, ReplayFrom: o.replay, Promote: promote,
		Describe: foundText,
		Run: func(ctx context.Context, dir string, env map[string]string, rep *integrity.Report, specs []runner.SpecFile, derived bool) (*runner.Outcome, error) {
			return ci.run(ctx, rep, specs, dir, env, true, derived)
		},
	}
	scrubs := []*runner.SharedScrub{ci.opt.Scrub}
	if compares {
		rc, taken, why := openReference(ctx, log, ci, rep, repo.Dir(), "proctor-discover-reference", times, stderr)
		if rc == nil {
			return stopped(taken, "the reference: "+why)
		}
		defer rc.release()
		rc.opt.Scans = runner.NewSharedScans()
		for _, name := range slices.Sorted(maps.Keys(diff.Reference.EnvironmentVar)) {
			rc.env.Env = append(rc.env.Env, name+"="+diff.Reference.EnvironmentVar[name])
		}
		ci.opt.KeepFacts, rc.opt.KeepFacts = true, true
		scrubs = append(scrubs, rc.opt.Scrub)
		plan.Reference = &discover.Reference{Copy: rc.env, Run: func(ctx context.Context, dir string, env map[string]string, rep *integrity.Report, specs []runner.SpecFile, derived bool) (*runner.Outcome, error) {
			return rc.run(ctx, rep, specs, dir, env, true, derived)
		}}
	}
	clean := func(text string) string {
		for _, sc := range scrubs {
			text = sc.Clean(text)
		}
		return text
	}
	plan.Show = func(v any) string { return clean(expr.ToText(v)) }
	if !o.noProgress {
		plan.Progress = func(line string) { fmt.Fprintln(stderr, "proctor discover: "+safe(line)) }
	}
	began := time.Now().UTC()
	out, err := discover.Run(ctx, plan)
	ended := time.Now().UTC()
	if err != nil {
		if _, ok := errors.AsType[*workcopy.TreeError](err); ok {
			return refuse(err.Error())
		}
		return stopped(exitError, err.Error())
	}
	scripts := []*workcopy.Script{out.Prepare, out.Up, out.Down}
	if out.Differential != nil {
		scripts = append(scripts, out.Differential.Up, out.Differential.Down)
	}
	fillScriptTails(scrubs, append(runner.SensitiveValues(os.Environ()), out.Hidden()...), scripts...)
	out.Clean(clean)
	aborted := ctx.Err() != nil
	if aborted && out.ExitCode == exitOK {
		out.ExitCode = exitError
	}
	hashes := maps.Clone(rep.Hashes)
	maps.Copy(hashes, out.Sources())
	doc := discoverDoc{
		Result: discoverResult(out), ExitCode: out.ExitCode, Mode: "local", Command: "discover", Aborted: aborted,
		Trust: map[string]any{"authoritative": false, "reason": "local mode reads the working tree; what discover finds never changes a verdict"},
		Provenance: discoverProvenance{ProctorVersion: Version, Repository: repo.Dir(), Config: rep.ConfigPath, Discovery: rep.DiscoveryPath, SHA256: hashes,
			StartedAt: began.Format(time.RFC3339Nano), EndedAt: ended.Format(time.RFC3339Nano), DurationMS: ended.Sub(began).Milliseconds()},
		Reused: o.reuse, Replay: o.replay, Promote: promote, Outcome: out,
	}
	return emit(func(w io.Writer, asJSON bool) int { return writeDiscover(w, stderr, asJSON, doc) })
}

func readDiscoverReport(p string) (discover.Saved, error) {
	var none discover.Saved
	f, err := openReport(p)
	if err != nil {
		return none, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxDiscoverReport+1))
	if err != nil {
		return none, fmt.Errorf("%s: %v", p, err)
	}
	if len(data) > maxDiscoverReport {
		return none, fmt.Errorf("%s is over %d MiB, too large for a report of proctor discover", p, maxDiscoverReport>>20)
	}
	var doc struct {
		Command         string                            `json:"command"`
		Replay          string                            `json:"replay"`
		Counterexamples []discover.Counterexample         `json:"counterexamples"`
		Sequences       []discover.SequenceCounterexample `json:"sequence_counterexamples"`
		Faults          *struct {
			Runs []discover.FaultRun `json:"runs"`
		} `json:"faults"`
		Differential *struct {
			Counterexamples []discover.Difference `json:"counterexamples"`
		} `json:"differential"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return none, fmt.Errorf("%s isn't a report of proctor discover: %s", p, jsonProblem(err))
	}
	if doc.Command != "discover" || doc.Counterexamples == nil {
		return none, fmt.Errorf("%s isn't a report of proctor discover: it has no \"command\": \"discover\" with a counterexamples list", p)
	}
	if doc.Replay != "" {
		return none, fmt.Errorf("%s is the report of a replay of %s, which holds the replay's results, not counterexamples to replay; replay %s instead", p, doc.Replay, doc.Replay)
	}
	out := discover.Saved{Counterexamples: doc.Counterexamples, Sequences: doc.Sequences}
	if doc.Faults != nil {
		for _, fr := range doc.Faults.Runs {
			if fr.Verdict == discover.VerdictCounterexample {
				out.Faults = append(out.Faults, fr)
			}
		}
	}
	if doc.Differential != nil {
		out.Differences = doc.Differential.Counterexamples
	}
	if err := out.Check(); err != nil {
		return none, fmt.Errorf("%s: %v", p, err)
	}
	return out, nil
}

type discoverDoc struct {
	Result     string             `json:"result"`
	ExitCode   int                `json:"exit_code"`
	Mode       string             `json:"mode"`
	Command    string             `json:"command"`
	Aborted    bool               `json:"aborted,omitempty"`
	Trust      map[string]any     `json:"trust"`
	Provenance discoverProvenance `json:"provenance"`
	Reused     int                `json:"reused_instance,omitempty"`
	Replay     string             `json:"replay,omitempty"`
	Promote    string             `json:"promote,omitempty"`
	*discover.Outcome
}

type discoverProvenance struct {
	ProctorVersion string            `json:"proctor_version"`
	Repository     string            `json:"repository"`
	Config         string            `json:"config"`
	Discovery      string            `json:"discovery"`
	SHA256         map[string]string `json:"sha256"`
	StartedAt      string            `json:"started_at"`
	EndedAt        string            `json:"ended_at"`
	DurationMS     int64             `json:"duration_ms"`
}

func discoverResult(out *discover.Outcome) string {
	switch {
	case out.ExitCode == exitOK:
		return discover.ResultNothingFound
	case out.ExitCode == exitFailed:
		return discover.ResultCounterexample
	case out.ExitCode >= exitInvalid:
		return resultName(out.ExitCode)
	case out.Stopped != "":
		return discover.ResultError
	}
	return discover.ResultInconclusive
}

func writeDiscover(w, stderr io.Writer, asJSON bool, doc discoverDoc) int {
	if asJSON {
		return writeJSON(w, stderr, "proctor discover", doc, doc.ExitCode)
	}
	out := doc.Outcome
	fmt.Fprintf(w, "PROCTOR DISCOVER  (local, non-authoritative)\n\nConfiguration:   %s\nCampaign:        %s\n", safe(doc.Provenance.Config), safe(doc.Provenance.Discovery))
	if out.Budget != nil {
		seeds := make([]string, len(out.Seeds))
		for i, s := range out.Seeds {
			seeds[i] = strconv.FormatInt(s, 10)
		}
		fmt.Fprintf(w, "Seeds:           %s (budget: %s a seed, wall %s, shrink %s)\n", strings.Join(seeds, ", "), plural.Count(out.Budget.Cases, "case"), safe(out.Budget.Wall), plural.Count(out.Budget.Shrink, "run"))
		fmt.Fprintf(w, "Generator:       campaign sha256 %s\n", out.Generator.Campaign)
	}
	if doc.Reused > 0 {
		fmt.Fprintf(w, "Instance:        %d, kept up by proctor env up, so prepare, up and down didn't run\n", doc.Reused)
	}
	if doc.Replay != "" {
		fmt.Fprintf(w, "Replay:          %s\n", safe(doc.Replay))
	}
	if out.Prepare != nil {
		fmt.Fprintf(w, "Prepare:         %s\n", scriptLine(&out.Prepare.Script))
	}
	if out.Up != nil && !out.Up.OK() || out.Down != nil && !out.Down.OK() {
		if out.Up != nil {
			fmt.Fprintf(w, "Up:              %s\n", scriptLine(&out.Up.Script))
		}
		if out.Down != nil {
			fmt.Fprintf(w, "Down:            %s\n", scriptLine(&out.Down.Script))
		}
	}
	writeScriptTails(w, "                 ", out.Prepare, out.Up, out.Down)
	if out.Logs != "" {
		fmt.Fprintf(w, "Logs:            %s\n", safe(out.Logs))
	}
	for _, f := range out.Families {
		fmt.Fprintf(w, "\n  %s (%s)\n", safe(f.Table), safe(f.Specification))
		writeSearch(w, "case", f.Search, f.Counts, f.Seeds)
		for _, rq := range f.Required {
			writeRequired(w, rq, f.Executed)
		}
		writeWritten(w, f.WrittenFailed)
		writeObserved(w, f.Observed)
		writeTableNotes(w, f)
		writeDiscards(w, f.Discards)
		writeUnjudged(w, f.UnjudgedCases)
	}
	writeCatalogue(w, out.Catalogue)
	writeDiscoverState(w, out)
	writeReplayed(w, out.Replayed)
	for _, ce := range out.Counterexamples {
		fmt.Fprintf(w, "\nCOUNTEREXAMPLE  %s case %s", safe(ce.Table), safe(ce.Case))
		if ce.Seed != 0 {
			fmt.Fprintf(w, " (seed %d)", ce.Seed)
		}
		if ce.Invariant != "" {
			fmt.Fprintf(w, ": it left state behind: invariant %s: %s\n", safe(ce.Invariant), safe(foundLine(ce.Assertion)))
		} else {
			fmt.Fprintf(w, ": %s: %s\n", safe(ce.Assertion.Where()), safe(foundLine(ce.Assertion)))
		}
		writeOriginal(w, ce.Original.Row, ce.OriginalSaid)
		fmt.Fprintf(w, "  shrunk:   %s  (%s after %s", safe(cutLine(ce.Shrunk.Row)), safe(ce.Shrink.Result), plural.Count(ce.Shrink.Attempts, "run"))
		if ce.Shrink.Reason != "" {
			fmt.Fprintf(w, ": %s", safe(ce.Shrink.Reason))
		}
		fmt.Fprintln(w, ")")
		writeAlso(w, "the same assertion also failed in", ce.Assertion.Message, ce.Also)
		writeFoundShrinking(w, ce.FoundShrinking, slices.ContainsFunc(out.Counterexamples, func(o discover.Counterexample) bool {
			return o.Case == ce.FoundShrinking && o.Table == ce.Table && o.Assertion.Step == ce.Assertion.Step && !ce.Assertion.OnLog()
		}))
		writeFailedWith(w, "  ", ce.FailedWith)
	}
	writeDiscoverStateFound(w, out)
	writeFaults(w, out.Faults)
	writeExpectations(w, out.Expectations)
	writeDifferential(w, out.Differential)
	writePromoted(w, out.Promoted)
	if out.Stopped != "" && !(doc.Aborted && out.Stopped == discover.InterruptedStop) {
		fmt.Fprintf(w, "\nStopped: %s\n", safe(out.Stopped))
	}
	if doc.Aborted {
		fmt.Fprintln(w, "\nABORTED  the run was interrupted (SIGINT, SIGTERM, SIGHUP or SIGPIPE)")
	}
	for _, l := range out.LeftRunning {
		fmt.Fprintf(w, "Left running: %s\n", safe(l))
	}
	for _, l := range out.Leftovers {
		fmt.Fprintf(w, "Not removed: %s\n", safe(l))
	}
	for _, r := range out.Inconclusive {
		if r != out.Stopped {
			fmt.Fprintf(w, "INCONCLUSIVE  %s\n", safe(r))
		}
	}
	fmt.Fprintf(w, "\n%s (%s)\n", safe(capital(out.Summary)), campaignTime(doc.Provenance.DurationMS))
	untested := ""
	if eo := out.Expectations; eo != nil && eo.NotMutated > 0 {
		untested = "; no change could test " + plural.Count(eo.NotMutated, "expectation")
	}
	cutShort := ""
	if doc.Aborted && doc.ExitCode == exitFailed {
		cutShort = "; interrupted, so the campaign didn't finish"
	}
	fmt.Fprintf(w, "RESULT: %s (exit %d, local, non-authoritative%s%s)\n", strings.ToUpper(strings.ReplaceAll(doc.Result, "_", " ")), doc.ExitCode, untested, cutShort)
	return doc.ExitCode
}

const maxShownDiscards = 10

func writeDiscards(w io.Writer, discards []discover.Discard) {
	for i, d := range discards {
		if i == maxShownDiscards {
			more := len(discards) - maxShownDiscards
			fmt.Fprintf(w, "    ... %d more %s in the JSON report\n", more, plural.Word(more, "discard", "discards"))
			return
		}
		fmt.Fprintf(w, "    discarded %s: %s\n", safe(d.Case), safe(cutLine(d.Reason)))
	}
}

func writeUnjudged(w io.Writer, list []discover.Unjudged) {
	for i, u := range list {
		if i == maxShownDiscards {
			fmt.Fprintf(w, "    ... %d more unjudged in the JSON report\n", len(list)-maxShownDiscards)
			return
		}
		what := "steps " + strings.Join(u.Steps, ", ")
		if u.Row != nil {
			what = "row " + u.Row.Row
		}
		fmt.Fprintf(w, "    unjudged %s, %s: %s\n", safe(u.Case), safe(cutLine(what)), safe(cutLine(u.Reason)))
	}
}

func foundLine(a discover.Assertion) string {
	return cutLine(a.Label() + ": " + a.Message)
}

const maxShownOthers = 10

func writeOther(w io.Writer, indent, where string, a discover.Assertion) {
	after := ""
	if a.AfterSkippedAct {
		after = "  (after a skipped act)"
	}
	fmt.Fprintf(w, "%salso fails: %s: %s%s\n", indent, safe(where), safe(foundLine(a)), after)
}

func writeMoreOthers(w io.Writer, indent string, total int) {
	if more := total - maxShownOthers; more > 0 {
		fmt.Fprintf(w, "%s... %s in the JSON report\n", indent, plural.Count(more, "more failure"))
	}
}

func writeFailedWith(w io.Writer, indent string, fw discover.FailedWith) {
	for i, f := range fw.Others {
		if i == maxShownOthers {
			break
		}
		where := f.Where()
		if f.Case != "" {
			where = "case " + f.Case + ", " + where
		}
		writeOther(w, indent, where, f.Assertion)
	}
	writeMoreOthers(w, indent, len(fw.Others))
	writeSkippedCleanup(w, indent, fw.SkippedCleanup)
}

func writeSkippedCleanup(w io.Writer, indent string, ids []string) {
	if len(ids) > 0 {
		fmt.Fprintf(w, "%s%s, so what its steps made may remain\n", indent, safe(discover.SkippedCleanupText(ids)))
	}
}

const (
	maxShownPaths   = 10
	shownValueBytes = 48
)

func writeTableNotes(w io.Writer, f discover.Family) {
	if f.Unvaried {
		fmt.Fprintf(w, "    WARNING: %s ran and nothing the table's expect saw ever varied, so they may not have reached what the table is about\n", plural.Count(f.Executed, "generated row"))
	}
	if ran := f.Executed + f.Unjudged; ran > 0 {
		took := time.Duration(f.DurationMS) * time.Millisecond
		fmt.Fprintf(w, "    took %s, %s a case\n", lifecycle.ShownTime(took), lifecycle.ShownTime(took/time.Duration(ran)))
	}
}

func writeObserved(w io.Writer, list []discover.Observed) {
	for i, o := range list {
		if i == maxShownPaths {
			fmt.Fprintf(w, "    ... %s in the JSON report\n", plural.Count(len(list)-maxShownPaths, "more path"))
			return
		}
		fmt.Fprintf(w, "    saw %s\n", safe(observedLine(o)))
	}
}

func observedLine(o discover.Observed) string {
	var parts []string
	for i, text := range o.Shown(shownValueBytes) {
		parts = append(parts, fmt.Sprintf("%s in %s", text, plural.Count(o.Values[i].Rows, "row")))
	}
	if len(o.Values) == 0 && o.Distinct > 0 {
		parts = append(parts, fmt.Sprintf("%d distinct values in %s", o.Distinct, plural.Count(o.Rows, "row")))
	}
	if o.Missing > 0 {
		parts = append(parts, "nothing there in "+plural.Count(o.Missing, "row"))
	}
	return "step " + o.Step + ": " + o.Path + ": " + strings.Join(parts, ", ")
}

func writeRequired(w io.Writer, rq discover.Required, ran int) {
	state := "exercised"
	if !rq.Exercised {
		state = "NOT exercised"
	}
	fmt.Fprintf(w, "    required %s: %s, by %d of the %s that ran (passed %d, failed %d)\n", safe(rq.Class), state, rq.Rows, plural.Count(ran, "row"), rq.Passed, rq.Rows-rq.Passed)
	for i, o := range rq.Observed {
		if i == maxShownPaths {
			fmt.Fprintf(w, "      ... %s in the JSON report\n", plural.Count(len(rq.Observed)-maxShownPaths, "more path"))
			return
		}
		fmt.Fprintf(w, "      there %s\n", safe(observedLine(o)))
	}
}

func writeWritten(w io.Writer, list []discover.WrittenFailure) {
	for i, f := range list {
		if i == maxShownOthers {
			fmt.Fprintf(w, "    ... %s in the JSON report\n", plural.Count(len(list)-maxShownOthers, "more row"))
			return
		}
		where := f.Where()
		if f.Invariant != "" {
			where = "invariant " + f.Invariant
		}
		fmt.Fprintf(w, "    the table's own row %s fails too: %s: %s\n", safe(f.Case), safe(where), safe(foundLine(f.Assertion)))
	}
}

func writeOriginal(w io.Writer, text, said string) {
	fmt.Fprintf(w, "  original: %s\n", safe(cutLine(text)))
	if said != "" {
		fmt.Fprintf(w, "            which failed with: %s\n", safe(cutLine(said)))
	}
}

const maxShownCauses = 5

func writeAlso(w io.Writer, what, shown string, list []discover.Also) {
	var same, causes []string
	cases := map[string][]string{}
	for _, a := range list {
		if a.Message == shown {
			same = append(same, a.Case)
			continue
		}
		if cases[a.Message] == nil {
			causes = append(causes, a.Message)
		}
		cases[a.Message] = append(cases[a.Message], a.Case)
	}
	if len(same) > 0 {
		fmt.Fprintf(w, "  %s: %s\n", what, safe(strings.Join(same, ", ")))
	}
	for i, msg := range causes {
		if i == maxShownCauses {
			fmt.Fprintf(w, "  ... %s with other values in the JSON report\n", plural.Count(len(causes)-maxShownCauses, "more failure"))
			return
		}
		fmt.Fprintf(w, "  and with other values in %s: %s\n", safe(strings.Join(cases[msg], ", ")), safe(cutLine(msg)))
	}
}

func writeFoundShrinking(w io.Writer, from string, sameStep bool) {
	if from == "" {
		return
	}
	maybe := ""
	if sameStep {
		maybe = ", which fails at the same step, so both may be one bug"
	}
	fmt.Fprintf(w, "  found while shrinking %s%s\n", safe(from), maybe)
}

func writeSearch(w io.Writer, unit string, s discover.Search, all discover.Counts, seeds []discover.SeedCounts) {
	if s.Possible > 0 {
		fmt.Fprintf(w, "    every possible %s: %s\n", unit, countsLine(all))
	}
	for _, sc := range seeds {
		fmt.Fprintf(w, "    seed %d: %s\n", sc.Seed, countsLine(sc.Counts))
	}
	fmt.Fprintf(w, "    %s\n", safe(s.Text(unit, all)))
}

func countsLine(c discover.Counts) string {
	return fmt.Sprintf("requested %d, generated %d, duplicate %d, discarded %d%s, ran %d (passed %d, failed %d), not run %d",
		c.Requested, c.Generated, c.Duplicate, c.Discarded, discover.UnjudgedCount(c.Unjudged), c.Executed, c.Passed, c.Failed, c.NotRun)
}

func capital(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func writeFaults(w io.Writer, outcome *discover.FaultsOutcome) {
	if outcome == nil {
		return
	}
	fmt.Fprintf(w, "\n  faults: %d planned: %d ran, %d as expected, %s, %d unexercised, %d discarded, %d not run\n", len(outcome.Runs), outcome.Ran, outcome.AsExpected, plural.Count(outcome.Counterexamples, "counterexample"), outcome.Unexercised, outcome.Discarded, outcome.NotRun)
	for _, c := range outcome.Controls {
		fmt.Fprintf(w, "    %s without a fault: %s", safe(c.Scenario), c.Status)
		if a := c.Assertion; a != nil {
			fmt.Fprintf(w, ": %s: %s", safe(a.Where()), safe(foundLine(*a)))
		}
		if c.Reason != "" {
			fmt.Fprintf(w, ": %s", safe(cutLine(c.Reason)))
		}
		fmt.Fprintln(w)
		writeFailedWith(w, "      ", c.FailedWith)
	}
	for _, fr := range outcome.Runs {
		if fr.Verdict == discover.VerdictCounterexample {
			continue
		}
		fmt.Fprintf(w, "    fault %s on %s (expect %s): %s, %s", safe(fr.Fault), safe(fr.Scenario), fr.Expect, fr.Status, fr.Verdict)
		if fr.Verdict != discover.VerdictAsExpected && fr.Reason != "" {
			fmt.Fprintf(w, ": %s", safe(cutLine(fr.Reason)))
		}
		fmt.Fprintln(w)
	}
	for _, fr := range outcome.Runs {
		if fr.Verdict != discover.VerdictCounterexample {
			continue
		}
		fmt.Fprintf(w, "\nCOUNTEREXAMPLE  fault %s on scenario %s (expect %s): ", safe(fr.Fault), safe(fr.Scenario), fr.Expect)
		if a := fr.Assertion; a != nil && fr.Invariant != "" {
			fmt.Fprintf(w, "it left state behind: invariant %s: %s\n", safe(fr.Invariant), safe(foundLine(*a)))
		} else if a != nil && fr.Expect == model.FaultExpectPass {
			fmt.Fprintf(w, "%s: %s\n", safe(a.Where()), safe(foundLine(*a)))
		} else {
			fmt.Fprintf(w, "%s\n", safe(fr.Reason))
		}
		fmt.Fprintf(w, "  step added first: %s\n", safe(cutLine(fr.Step)))
		writeFailedWith(w, "  ", fr.FailedWith)
	}
}

func writeDifferential(w io.Writer, do *discover.DifferentialOutcome) {
	if do == nil {
		return
	}
	fmt.Fprintf(w, "\n  differential: the reference sets %s; compared at %s\n", safe(strings.Join(do.Reference, ", ")), safe(strings.Join(do.Compare, ", ")))
	if do.Logs != "" {
		fmt.Fprintf(w, "    logs: %s\n", safe(do.Logs))
	}
	if do.Up != nil && !do.Up.OK() {
		fmt.Fprintf(w, "    up: %s\n", scriptLine(&do.Up.Script))
	}
	if do.Down != nil && !do.Down.OK() {
		fmt.Fprintf(w, "    down: %s\n", scriptLine(&do.Down.Script))
	}
	writeScriptTails(w, "      ", do.Up, do.Down)
	for _, t := range do.Tables {
		fmt.Fprintf(w, "    table %s: %s, compared %d, differing %d, discarded %d%s, not run %d\n", safe(t.Table), plural.Count(t.Cases, "case"), t.Compared, t.Differing, t.Discarded, discover.UnjudgedCount(t.Unjudged), t.NotRun)
		writeDiscards(w, t.Discards)
		writeUnjudged(w, t.UnjudgedCases)
	}
	show := func(f discover.FactAt) string {
		if !f.Found {
			return "(nothing there)"
		}
		return f.Value
	}
	for _, d := range do.Counterexamples {
		fmt.Fprintf(w, "\nCOUNTEREXAMPLE  differential %s case %s", safe(d.Table), safe(d.Case))
		if d.Seed != 0 {
			fmt.Fprintf(w, " (seed %d)", d.Seed)
		}
		fmt.Fprintf(w, ": step %s: %s: application %s, reference %s\n", safe(d.Step), safe(d.Path), safe(cutLine(show(d.Application))), safe(cutLine(show(d.Reference))))
		writeOriginal(w, d.Original.Row, d.OriginalSaid)
		fmt.Fprintf(w, "  shrunk:   %s  (%s after %s", safe(cutLine(d.Shrunk.Row)), safe(d.Shrink.Result), plural.Count(d.Shrink.Attempts, "run"))
		if d.Shrink.Reason != "" {
			fmt.Fprintf(w, ": %s", safe(d.Shrink.Reason))
		}
		fmt.Fprintln(w, ")")
		writeAlso(w, "the same step and path also differed in", discover.DifferenceAt{Application: d.Application, Reference: d.Reference}.Message(), d.Also)
		writeFoundShrinking(w, d.FoundShrinking, slices.ContainsFunc(do.Counterexamples, func(o discover.Difference) bool {
			return o.Case == d.FoundShrinking && o.Table == d.Table && o.Step == d.Step
		}))
		for i, o := range d.Others {
			if i == maxShownOthers {
				fmt.Fprintf(w, "  ... %s in the JSON report\n", plural.Count(len(d.Others)-maxShownOthers, "more difference"))
				break
			}
			fmt.Fprintf(w, "  also differs: step %s: %s: application %s, reference %s\n", safe(o.Step), safe(o.Path), safe(cutLine(show(o.Application))), safe(cutLine(show(o.Reference))))
		}
	}
}

func writeReplayed(w io.Writer, list []discover.Replayed) {
	for _, rp := range list {
		fmt.Fprintf(w, "\nREPLAY  %s: %s\n", safe(rp.String()), rp.Status)
		for _, r := range rp.Runs {
			fmt.Fprintf(w, "  %s: %s", discover.InputLabel(rp.Key, r.Input), r.Status)
			switch {
			case r.Catch != nil:
				fmt.Fprintf(w, ": %s: %s", safe(r.Catch.Where()), safe(foundLine(r.Catch.Assertion)))
			case r.Assertion != nil:
				fmt.Fprintf(w, ": %s: %s", safe(r.Assertion.Where()), safe(foundLine(*r.Assertion)))
			case r.Step != "":
				fmt.Fprintf(w, ": step %s: %s", safe(r.Step), safe(r.Path))
			}
			if r.Reason != "" {
				fmt.Fprintf(w, " (%s)", safe(cutLine(r.Reason)))
			}
			fmt.Fprintln(w)
		}
	}
}

func writePromoted(w io.Writer, list []discover.Promoted) {
	for _, p := range list {
		fmt.Fprintf(w, "\nPROMOTED  %s (%s): %s; run again from the file: %s", safe(p.String()), discover.InputLabel(p.Key, p.Input), safe(p.File), p.Rerun)
		if p.Reason != "" {
			fmt.Fprintf(w, " (%s)", safe(cutLine(p.Reason)))
		}
		fmt.Fprintln(w)
		for _, c := range p.Copy {
			fmt.Fprintf(w, "  %s\n", safe(c))
		}
		for _, f := range p.Findings {
			fmt.Fprintf(w, "  proctor validate: %s\n", safe(cutLine(f)))
		}
	}
}
