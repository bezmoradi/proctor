package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"proctor/internal/discover"
	"proctor/internal/gitrepo"
	"proctor/internal/integrity"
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
}

const maxDiscoverReport = 64 << 20

func newDiscoverCmd(stdout, stderr io.Writer) *cobra.Command {
	var o discoverOptions
	cmd := &cobra.Command{
		Use:   "discover",
		Short: "Run the discovery campaign's catalogue checks and generated table cases against the application from a copy of the working tree, and report each counterexample, shrunk, and each requirement nothing checked",
		Example: `  proctor discover
  proctor discover --report /tmp/discover.json
  proctor discover --replay /tmp/discover.json --promote /tmp/found`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return exitWith(discoverRun(o, stdout, stderr))
		},
	}
	addCommon(cmd, &o.common)
	f := cmd.Flags()
	f.StringVar(&o.report, "report", "", "where to write the JSON report, with mode 0600")
	f.StringVar(&o.replay, "replay", "", "run again the counterexamples a report of proctor discover holds, row for row, instead of generating cases")
	f.StringVar(&o.promote, "promote", "", "write each counterexample's shrunk row as YAML to this folder, outside the repository and new or empty, and run it again without the generator")
	f.DurationVar(&o.upTimeout, "up-timeout", 45*time.Minute, "time limit for the prepare and up scripts")
	f.DurationVar(&o.downTimeout, "down-timeout", 10*time.Minute, "time limit for the down script")
	f.DurationVar(&o.readyTimeout, "ready-timeout", 30*time.Second, "how long to wait for every driver to report its target ready")
	addDriverFlags(cmd, &o.inImages, &o.startTimeout)
	f.BoolVar(&o.noProgress, "no-progress", false, "don't write a line to stderr as each batch of cases finishes")
	f.BoolVar(&o.authoritative, "authoritative", false, "refused: proctor discover runs in local mode only")
	_ = f.MarkHidden("authoritative")
	return cmd
}

func discoverRun(o discoverOptions, stdout, stderr io.Writer) (code int) {
	ctx, stop := interruptContext()
	defer stop()
	defer func() {
		if v := recover(); v != nil {
			code = reportInternal(v, o.report, false, o.json, stdout, stderr)
		}
	}()
	refuse := func(msg string) int {
		fmt.Fprintln(stderr, "proctor discover: "+safe(msg))
		return reportRefusal(o.report, false, o.json, exitInvalid, msg, stdout, stderr)
	}
	if o.authoritative {
		return refuse("--authoritative isn't available: discover runs in local mode only, and what it finds never changes a verdict")
	}
	for _, name := range []string{"CI", "GITHUB_ACTIONS"} {
		if _, set := os.LookupEnv(name); set {
			return refuse(name + " is set: proctor discover runs in local mode only, never in CI, since its scripts build and start the application from a copy of the working tree")
		}
	}
	if o.report != "" {
		if err := checkReportPath(o.report); err != nil {
			fmt.Fprintln(stderr, "proctor discover: --report "+safe(err.Error()))
			return exitInvalid
		}
	}
	if o.upTimeout <= 0 || o.downTimeout <= 0 || o.readyTimeout <= 0 {
		return refuse("--up-timeout, --down-timeout and --ready-timeout must be positive")
	}
	var replay []discover.Counterexample
	if o.replay != "" {
		var err error
		if replay, err = readDiscoverReport(o.replay); err != nil {
			return refuse("--replay " + err.Error())
		}
	}
	repo, err := gitrepo.Open(o.repo)
	if err != nil {
		return refuse(err.Error())
	}
	defer closeRepo(repo, stderr)
	promote := ""
	if o.promote != "" {
		root, err := repoRoot(repo.Dir())
		if err != nil {
			return refuse(err.Error())
		}
		real, inside, err := outsideFolder(o.promote, root, false, "")
		switch {
		case err != nil:
			return refuse("--promote " + err.Error())
		case inside:
			return refuse("--promote " + o.promote + " is inside the repository (" + root + "); write the rows outside it, so a code owner reads each one before it goes into a specification")
		}
		if err := privateFolder(real); err != nil {
			return refuse("--promote " + err.Error())
		}
		promote = real
	}
	emit := func(render func(w io.Writer, asJSON bool) int) int {
		return emitLocal(o.report, o.json, stdout, stderr, render)
	}
	src := integrity.WorkTreeSource{Root: repo.Dir()}
	rep := integrity.Load(src, o.config)
	rep.CheckWorkTree(repo)
	rep.CheckDriverFolders(repo.Dir())
	if rep.Config != nil && rep.Config.Discovery == "" {
		return refuse(o.config + " has no discovery key, so there is no campaign to run; add one that names the discovery file, as the discovery guide shows")
	}
	if rep.Config != nil && rep.Config.Environment == nil {
		return refuse("proctor discover needs environment: { up, down } in " + o.config + ", since it brings the application up from a copy of the working tree")
	}
	files, err := workcopy.ListFiles(repo.Dir())
	if err != nil {
		return refuse(err.Error())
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
		return emit(func(w io.Writer, asJSON bool) int {
			return write(w, stderr, asJSON, "DISCOVER", rep, dc, code, resultName(code))
		})
	}
	if keys := unrunKeys(rep); len(keys) > 0 {
		return refuse(rep.DiscoveryPath + " has " + strings.Join(keys, ", ") + ", which this build of proctor discover doesn't run; it runs only cases and catalogue")
	}
	ci, err := openCopyInstance(ctx, rep, repo.Dir(), "proctor-discover", copyTimes{up: o.upTimeout, down: o.downTimeout, ready: o.readyTimeout, start: o.startTimeout, inImages: o.inImages}, stderr)
	if err != nil {
		return refuse(err.Error())
	}
	defer ci.release()
	plan := discover.Plan{
		RepoDir: repo.Dir(), Files: files, ConfigPath: rep.ConfigPath, SharedDir: ci.shared, Copy: ci.env,
		Prepare: ci.prepare, PrepareLock: ci.prepareLock, Campaign: rep.Discovery, Replay: replay, ReplayFrom: o.replay, Promote: promote,
		Describe: assertionText,
		Run: func(ctx context.Context, dir string, env map[string]string, rep *integrity.Report, specs []runner.SpecFile) (*runner.Outcome, error) {
			return ci.run(ctx, rep, specs, dir, env, true)
		},
	}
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
		fmt.Fprintln(stderr, "proctor discover: "+safe(err.Error()))
		return reportRefusal(o.report, false, o.json, exitError, err.Error(), stdout, stderr)
	}
	fillScriptTails(ci.opt.Scrub, append(sensitiveEnv(), out.Hidden()...), out.Prepare, out.Up, out.Down)
	aborted := ctx.Err() != nil
	if aborted && out.ExitCode == exitOK {
		out.ExitCode = exitError
	}
	doc := discoverDoc{
		Result: discoverResult(out), ExitCode: out.ExitCode, Mode: "local", Command: "discover", Aborted: aborted,
		Trust: map[string]any{"authoritative": false, "reason": "local mode reads the working tree; what discover finds never changes a verdict"},
		Provenance: discoverProvenance{ProctorVersion: Version, Repository: repo.Dir(), Config: rep.ConfigPath, Discovery: rep.DiscoveryPath, SHA256: rep.Hashes,
			StartedAt: began.Format(time.RFC3339Nano), EndedAt: ended.Format(time.RFC3339Nano), DurationMS: ended.Sub(began).Milliseconds()},
		Replay: o.replay, Promote: promote, Outcome: out,
	}
	return emit(func(w io.Writer, asJSON bool) int { return writeDiscover(w, stderr, asJSON, doc) })
}

func unrunKeys(rep *integrity.Report) []string {
	d := rep.Discovery
	var keys []string
	for _, k := range []struct {
		name string
		set  bool
	}{{"checkpoints", d.Checkpoints != nil}, {"implications", d.Implications != nil}, {"sequences", d.Sequences != nil},
		{"faults", d.Faults != nil}, {"differential", d.Differential != nil}} {
		if k.set {
			keys = append(keys, k.name)
		}
	}
	return keys
}

func readDiscoverReport(p string) ([]discover.Counterexample, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s isn't a regular file", p)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxDiscoverReport+1))
	if err != nil {
		return nil, fmt.Errorf("%s: %v", p, err)
	}
	if len(data) > maxDiscoverReport {
		return nil, fmt.Errorf("%s is over %d MiB, too large for a report of proctor discover", p, maxDiscoverReport>>20)
	}
	var doc struct {
		Command         string                    `json:"command"`
		Counterexamples []discover.Counterexample `json:"counterexamples"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("%s isn't a report of proctor discover: %v", p, err)
	}
	if doc.Command != "discover" || doc.Counterexamples == nil {
		return nil, fmt.Errorf("%s isn't a report of proctor discover: it has no \"command\": \"discover\" with a counterexamples list", p)
	}
	if len(doc.Counterexamples) == 0 {
		return nil, fmt.Errorf("%s holds no counterexample, so there is nothing to replay", p)
	}
	for i, ce := range doc.Counterexamples {
		if ce.Table == "" || ce.Case == "" || ce.Original.Row == "" || ce.Shrunk.Row == "" || ce.Assertion.Step == "" || ce.Assertion.Kind == "" {
			return nil, fmt.Errorf("%s: counterexamples[%d] lacks its table, case, assertion or rows", p, i)
		}
	}
	return doc.Counterexamples, nil
}

type discoverDoc struct {
	Result     string             `json:"result"`
	ExitCode   int                `json:"exit_code"`
	Mode       string             `json:"mode"`
	Command    string             `json:"command"`
	Aborted    bool               `json:"aborted,omitempty"`
	Trust      map[string]any     `json:"trust"`
	Provenance discoverProvenance `json:"provenance"`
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
	seeds := make([]string, len(out.Seeds))
	for i, s := range out.Seeds {
		seeds[i] = strconv.FormatInt(s, 10)
	}
	if len(out.Seeds) > 0 {
		fmt.Fprintf(w, "Seeds:           %s (budget: %d cases a seed, wall %s, shrink %d runs)\n", strings.Join(seeds, ", "), out.Budget.Cases, safe(out.Budget.Wall), out.Budget.Shrink)
		fmt.Fprintf(w, "Generator:       version %d, campaign sha256 %s\n", out.Generator.Version, out.Generator.Campaign)
	}
	if doc.Replay != "" {
		fmt.Fprintf(w, "Replay:          %s\n", safe(doc.Replay))
	}
	if out.Prepare != nil {
		fmt.Fprintf(w, "Prepare:         %s\n", scriptLine(&out.Prepare.Script))
	}
	if out.Up != nil && !out.Up.OK() || out.Down != nil && !out.Down.OK() {
		for _, sc := range []*workcopy.Script{out.Up, out.Down} {
			if sc != nil {
				fmt.Fprintf(w, "Script:          %s\n", scriptLine(&sc.Script))
			}
		}
	}
	writeScriptTails(w, "                 ", out.Prepare, out.Up, out.Down)
	if out.Logs != "" {
		fmt.Fprintf(w, "Logs:            %s\n", safe(out.Logs))
	}
	for _, f := range out.Families {
		fmt.Fprintf(w, "\n  %s (%s)\n", safe(f.Table), safe(f.Specification))
		for _, sc := range f.Seeds {
			fmt.Fprintf(w, "    seed %d: %s\n", sc.Seed, countsLine(sc.Counts))
		}
		for _, rq := range f.Required {
			state := "exercised"
			if !rq.Exercised {
				state = "NOT exercised"
			}
			fmt.Fprintf(w, "    required %s: %s\n", safe(rq.Class), state)
		}
		for i, d := range f.Discards {
			if i == maxShownDiscards {
				fmt.Fprintf(w, "    ... %d more discards in the JSON report\n", len(f.Discards)-maxShownDiscards)
				break
			}
			fmt.Fprintf(w, "    discarded %s: %s\n", safe(d.Case), safe(cutLine(d.Reason)))
		}
	}
	writeCatalogue(w, out.Catalogue)
	for _, r := range out.Replayed {
		fmt.Fprintf(w, "\n  replay %s %s (%s row): %s", safe(r.Table), safe(r.Case), r.Row, r.Status)
		if r.Reason != "" {
			fmt.Fprintf(w, ": %s", safe(cutLine(r.Reason)))
		}
	}
	if len(out.Replayed) > 0 {
		fmt.Fprintln(w)
	}
	for _, ce := range out.Counterexamples {
		fmt.Fprintf(w, "\nCOUNTEREXAMPLE  %s case %s", safe(ce.Table), safe(ce.Case))
		if ce.Seed != 0 {
			fmt.Fprintf(w, " (seed %d)", ce.Seed)
		}
		fmt.Fprintf(w, ": step %s: %s\n", safe(ce.Assertion.Step), safe(cutLine(strings.TrimSpace(ce.Assertion.Kind+" "+ce.Assertion.Target)+": "+ce.Assertion.Message)))
		fmt.Fprintf(w, "  original: %s\n  shrunk:   %s  (%s after %d runs", safe(cutLine(ce.Original.Row)), safe(cutLine(ce.Shrunk.Row)), ce.Shrink.Result, ce.Shrink.Attempts)
		if ce.Shrink.Reason != "" {
			fmt.Fprintf(w, ": %s", safe(ce.Shrink.Reason))
		}
		fmt.Fprintln(w, ")")
		if len(ce.Also) > 0 {
			fmt.Fprintf(w, "  the same assertion also failed in: %s\n", safe(strings.Join(ce.Also, ", ")))
		}
	}
	for _, p := range out.Promoted {
		fmt.Fprintf(w, "\nPROMOTED  %s case %s: %s; run again without the generator: %s", safe(p.Table), safe(p.Case), safe(p.File), p.Rerun)
		if p.Reason != "" {
			fmt.Fprintf(w, " (%s)", safe(cutLine(p.Reason)))
		}
		fmt.Fprintln(w)
		for _, c := range p.Copy {
			fmt.Fprintf(w, "  %s\n", safe(c))
		}
	}
	if out.Stopped != "" {
		fmt.Fprintf(w, "\nStopped: %s\n", safe(out.Stopped))
	}
	if doc.Aborted {
		fmt.Fprintln(w, "\nABORTED  the run was interrupted (SIGINT or SIGTERM)")
	}
	for _, l := range out.LeftRunning {
		fmt.Fprintf(w, "Left running: %s\n", safe(l))
	}
	for _, l := range out.Leftovers {
		fmt.Fprintf(w, "Not removed: %s\n", safe(l))
	}
	for _, r := range out.Inconclusive {
		fmt.Fprintf(w, "INCONCLUSIVE  %s\n", safe(r))
	}
	fmt.Fprintf(w, "\n%s (%s)\n", safe(capital(out.Summary)), (time.Duration(doc.Provenance.DurationMS) * time.Millisecond).Round(time.Second))
	fmt.Fprintf(w, "RESULT: %s (exit %d, local, non-authoritative)\n", strings.ToUpper(strings.ReplaceAll(doc.Result, "_", " ")), doc.ExitCode)
	return doc.ExitCode
}

const maxShownDiscards = 10

func countsLine(c discover.Counts) string {
	return fmt.Sprintf("requested %d, generated %d, duplicate %d, discarded %d, ran %d (passed %d, failed %d), not run %d",
		c.Requested, c.Generated, c.Duplicate, c.Discarded, c.Executed, c.Passed, c.Failed, c.NotRun)
}

func capital(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
