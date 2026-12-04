package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"proctor/internal/gitrepo"
	"proctor/internal/integrity"
	"proctor/internal/lifecycle"
	"proctor/internal/model"
	"proctor/internal/runner"
	"proctor/internal/strictyaml"
)

type runOptions struct {
	common
	binding, commit, base, prHead, report string
	received, kind, kindSource, earlier   string
	approved                              string
	authoritative, noProgress, rehearse   bool
	brief                                 bool
	inImages                              bool
	startTimeout                          time.Duration
	githubEvent                           bool
	keep, baseEnvironment                 bool
	reuse                                 int
	envVars                               []string
	only                                  []string
	rerunFailed, timings, envFile         string
	screenshots                           string
	instances                             int
	callTimeout, readyTimeout             time.Duration
	upTimeout, downTimeout                time.Duration
	set                                   func(name string) bool
	tree                                  treeState
}

type treeState struct {
	commit string
	dirty  bool
}

func readTreeState(repo *gitrepo.Repo) treeState {
	var t treeState
	t.commit, _ = repo.ResolveCommit("HEAD")
	dirty, err := repo.Dirty()
	t.dirty = dirty || err != nil
	return t
}

func newRunCmd(stdout, stderr io.Writer) *cobra.Command {
	var o runOptions
	cmd := &cobra.Command{
		Use:   "run",
		Short: "Run every listed scenario against a running application",
		Example: `  proctor run --binding proctor/environments/local.yaml
  proctor run --authoritative --binding "$RUNNER_TEMP/binding.yaml" --pr-head "$PR_HEAD" --report "$RUNNER_TEMP/report.json"
  proctor run --authoritative --rehearse --binding /tmp/binding.yaml --base main --report /tmp/report.json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			o.set = cmd.Flags().Changed
			return exitWith(run(o, stdout, stderr))
		},
	}
	addCommon(cmd, &o.common)
	f := cmd.Flags()
	f.StringVarP(&o.binding, "binding", "b", "", "environment binding file (required)")
	f.DurationVar(&o.callTimeout, "call-timeout", 10*time.Second, "time limit for each driver call of a step without its own timeout; at most time_limits.max_call, and when not given, 10s or max_call if that is shorter")
	f.DurationVar(&o.readyTimeout, "ready-timeout", 30*time.Second, "how long to wait for every driver to report its target ready")
	addDriverFlags(cmd, &o.inImages, &o.startTimeout)
	f.BoolVar(&o.authoritative, "authoritative", false, "check a commit for the trusted CI job")
	f.BoolVar(&o.rehearse, "rehearse", false, "with --authoritative: rehearse the authoritative run on this machine, with every check but the GitHub-only ones (the job's OIDC identity and GitHub's CODEOWNERS check); the report's mode is rehearsal, which no verdict accepts, and it is refused when CI or GITHUB_ACTIONS is set")
	f.StringVar(&o.commit, "commit", "HEAD", "with --authoritative: the tested commit")
	f.StringVar(&o.base, "base", "", "with --authoritative: the base commit, when the pull request head is tested directly")
	f.StringVar(&o.prHead, "pr-head", "", "with --authoritative: the pull request head, when the tested commit is GitHub's test merge")
	f.BoolVar(&o.githubEvent, "github-event", false, "with --authoritative: take the base or pull request head, and the change kind from a proctor: label, from this GitHub Actions job's event (GITHUB_EVENT_NAME and GITHUB_EVENT_PATH), as proctor ci base reads them; instead of --base, --pr-head, --change-kind and --change-kind-source")
	f.StringVar(&o.report, "report", "", "where to write the JSON report: required with --authoritative; in local mode it gets the document --json prints, with mode 0600")
	f.BoolVar(&o.noProgress, "no-progress", false, "don't write a line to stderr as each scenario finishes")
	f.BoolVar(&o.brief, "brief", false, "print one line for each scenario that didn't pass, with its first failing or erroring step and that step's first failed assertion, expected and actual, then the RESULT line, and no progress lines; for agents and scripts; not with --json")
	addChangeKind(cmd, &o.kind, &o.kindSource)
	f.StringVar(&o.earlier, "earlier-reports", "", "with --authoritative: folder, outside the repository, holding the JSON reports of this workflow run's earlier attempts; the report and job summary name each earlier attempt that recorded a behavioral FAIL for the same tested commit and input hashes, and each attempt without such a report as unknown, without changing the result; proctor report verdict rejects a report with such a FAIL (REP-10)")
	f.StringVar(&o.approved, "approved-head", "", "with --authoritative: the pull request head (with --pr-head) or the tested commit (with --base) that a code owner approved, which the trusted job checked; only then does a run start cli commands while the tested commit makes protected changes or changes a file a command names (INT-23)")
	f.StringSliceVar(&o.only, "only", nil, "local mode only: run just these scenarios, tables, table cases or specification ids (comma-separated or repeated); the run is reported as partial")
	f.StringVar(&o.rerunFailed, "rerun-failed", "", "local mode only: run just the scenarios and table cases that didn't pass in this saved JSON report; the run is reported as partial")
	f.IntVar(&o.instances, "instances", 1, "local mode only: start this many instances of the environment with proctor.yaml's environment scripts, run the selected specifications split among them at once, and report them as one run; more than 1 needs environment.parallel_safe")
	f.BoolVar(&o.keep, "keep-environment", false, "local mode, with environment: leave each instance whose up script succeeded up after the run instead of running down, for proctor run --instance N to run against again and proctor env down to stop")
	f.IntVar(&o.reuse, "instance", 0, "local mode, with environment: run against instance N, which proctor env up or run --keep-environment left up, without running prepare, up or down")
	f.BoolVar(&o.baseEnvironment, "base-environment", false, "with --authoritative, instead of --binding: start one instance of the environment with the base commit's environment scripts, copied from its Git objects to a folder outside the checkout, run the scenarios against the binding its up script writes, and run its down script")
	f.StringArrayVar(&o.envVars, "environment-var", nil, "with --base-environment: NAME=VALUE, or NAME to pass on Proctor's own value, given to the base commit's environment scripts, which get no other variable of Proctor's environment but PATH, HOME, TMPDIR, USER, LOGNAME, LANG and LC_ALL; repeat it for each variable")
	f.StringVar(&o.timings, "timings", "", "with environment: a saved JSON report whose scenario durations balance the instances' shares, or none to weigh each scenario by its steps; without it, the durations of the earlier runs of this checkout do")
	f.DurationVar(&o.upTimeout, "up-timeout", 45*time.Minute, "with environment: time limit for each run of the prepare and up scripts")
	f.DurationVar(&o.downTimeout, "down-timeout", 10*time.Minute, "with environment: time limit for each run of the down script")
	f.StringVar(&o.envFile, "env-file", "", "with --binding: a file of NAME=value lines, one per line, where every variable the binding names (token_env, header_env, a secret's env, a driver's *_env) is looked up before Proctor's own environment, as for the file an environment's up script writes; with --authoritative it must be outside the checkout (MODE-01)")
	f.StringVar(&o.screenshots, "browser-screenshots", "", "local mode only: folder, outside the repository, where Proctor saves a PNG of the page when a browser step on a page fails or errors, and names it in the step's evidence; a screenshot isn't redacted and shows whatever the page showed ("+screenshotsRule+")")
	f.StringVar(&o.received, "received", "", "folder, outside the repository and new or empty, for the received transcripts and logs of scenarios with transcript: true or approved_log: true (default: a new folder under $TMPDIR/proctor-received/<project>/)")
	return cmd
}

func run(o runOptions, stdout, stderr io.Writer) (code int) {
	ctx, stop := interruptContext()
	defer stop()
	defer func() {
		if v := recover(); v != nil {
			code = internalReport(v, o.report, o.mode(), o.json, stdout, stderr)
		}
	}()
	c, bindingPath := o.common, o.binding
	refuse := func(prefix, msg string) int {
		fmt.Fprintln(stderr, prefix+safe(msg))
		return refusalReport(o.report, o.mode(), o.json, exitInvalid, msg, stdout, stderr)
	}
	if o.report != "" {
		if err := checkReportPath(o.report); err != nil {
			o.report = ""
			return refuse("proctor run: ", "--report "+err.Error())
		}
	}
	if o.callTimeout <= 0 || o.readyTimeout <= 0 || o.startTimeout <= 0 {
		return refuse("proctor run: ", "--call-timeout, --ready-timeout and --start-timeout must be positive")
	}
	if o.authoritative && o.inImages {
		return refuse("proctor run: ", "--drivers-in-images is for local runs: an authoritative run always starts each repository driver in the image the base commit pins")
	}
	if !o.set("call-timeout") {
		o.callTimeout = 0
	}
	if o.brief && c.json {
		return refuse("proctor run: ", "--brief and --json are two output forms; give one")
	}
	o.noProgress = o.noProgress || o.brief
	progress, endProgress := newProgress(stderr, o.noProgress)
	defer endProgress()
	if o.set("browser-screenshots") && o.authoritative {
		return refuse("proctor run: ", "--browser-screenshots is for local runs: a screenshot shows whatever the page showed, including values the run typed and secrets, and can't be redacted the way a report's text is, so an authoritative run and its rehearsal never take one ("+screenshotsRule+")")
	}
	if o.authoritative && (o.set("only") || o.set("rerun-failed")) {
		return refuse("proctor run: ", "--only and --rerun-failed are for local runs; an authoritative run always runs every listed scenario")
	}
	if o.rehearse && o.authoritative {
		for _, name := range []string{"CI", "GITHUB_ACTIONS"} {
			if _, set := os.LookupEnv(name); set {
				return refuse("proctor run: ", name+" is set: --rehearse is for a machine outside CI, and its result is never authoritative; a CI job runs proctor run --authoritative without it")
			}
		}
	}
	if o.authoritative && o.set("instances") {
		return refuse("proctor run: ", "--instances is for local runs: an authoritative run checks one environment, which the trusted workflow starts, and never runs the tested commit's environment scripts ("+instancesRule+")")
	}
	for _, name := range []string{"keep-environment", "instance"} {
		if o.set(name) && (o.authoritative || bindingPath != "") {
			return refuse("proctor run: ", "--"+name+" is for local runs that use proctor.yaml's environment scripts, not with --authoritative or --binding ("+keptRule+")")
		}
	}
	if o.set("instance") {
		for _, name := range []string{"instances", "keep-environment", "up-timeout", "down-timeout"} {
			if o.set(name) {
				return refuse("proctor run: ", "--instance and --"+name+" don't go together: --instance runs against an instance that is already up, without starting or stopping it ("+keptRule+")")
			}
		}
		if msg := instanceFlagRefusal(o.reuse); msg != "" {
			return refuse("proctor run: ", msg)
		}
	}
	if o.upTimeout <= 0 || o.downTimeout <= 0 {
		return refuse("proctor run: ", "--up-timeout and --down-timeout must be positive")
	}
	if o.authoritative && o.githubEvent {
		for _, name := range []string{"base", "pr-head", "change-kind", "change-kind-source"} {
			if o.set(name) {
				return refuse("proctor run: ", "MODE-07: --github-event takes the commits and the change kind from the event; don't give --"+name+" with it")
			}
		}
	}
	if o.authoritative {
		switch {
		case o.baseEnvironment && bindingPath != "":
			return refuse("proctor run: ", "--base-environment and --binding don't go together: give --binding for an environment the workflow starts, or --base-environment for Proctor to start the base commit's ("+baseEnvRule+")")
		case !o.baseEnvironment:
			for _, name := range []string{"environment-var", "up-timeout", "down-timeout"} {
				if o.set(name) {
					return refuse("proctor run: ", "--"+name+" goes with --base-environment ("+baseEnvRule+")")
				}
			}
		case o.set("env-file"):
			return refuse("proctor run: ", "--env-file goes with --binding: with --base-environment, the base commit's up script writes the file Proctor names in PROCTOR_ENV_FILE ("+baseEnvRule+")")
		}
		given, err := environmentVars(o.envVars)
		if err != nil {
			return refuse("proctor run: ", err.Error())
		}
		return runAuthoritative(ctx, authOptions{c: c, binding: bindingPath, commit: o.commit, base: o.base, prHead: o.prHead, report: o.report,
			received: o.received, callTimeout: o.callTimeout, readyTimeout: o.readyTimeout, progress: progress,
			kind: o.kind, kindSource: o.kindSource, kindGiven: o.set("change-kind"), kindSourceGiven: o.set("change-kind-source"),
			earlier: o.earlier, earlierGiven: o.set("earlier-reports"), startTimeout: o.startTimeout, envFile: o.envFile, rehearse: o.rehearse,
			approved: o.approved, approvedGiven: o.set("approved-head"), brief: o.brief, event: o.githubEvent, baseEnvironment: o.baseEnvironment, envVars: given, upTimeout: o.upTimeout, downTimeout: o.downTimeout}, stdout, stderr)
	}
	for _, name := range []string{"commit", "base", "pr-head", "change-kind", "change-kind-source", "earlier-reports", "rehearse", "approved-head", "github-event", "base-environment", "environment-var"} {
		if o.set(name) {
			return refuse("proctor run: ", "--"+name+" is only for --authoritative")
		}
	}
	if bindingPath != "" && o.set("instances") {
		return refuse("proctor run: ", "--instances and --binding don't go together: with --instances, each instance's up script writes its own binding; without it, --binding names the environment you started ("+instancesRule+")")
	}
	if o.set("env-file") && bindingPath == "" {
		return refuse("proctor run: ", "--env-file goes with --binding: with environment scripts, each instance's up script writes the file Proctor names in PROCTOR_ENV_FILE")
	}
	for _, name := range []string{"timings", "up-timeout", "down-timeout"} {
		if o.set(name) && bindingPath != "" {
			return refuse("proctor run: ", "--"+name+" is for runs that start the environment with proctor.yaml's environment scripts, not with --binding")
		}
	}
	repo, err := gitrepo.Open(c.repo)
	if err != nil {
		return refuse("proctor: ", err.Error())
	}
	o.tree = readTreeState(repo)
	if o.set("browser-screenshots") {
		dir, err := screenshotsFolder(o.screenshots, repo.Dir())
		if err != nil {
			return refuse("proctor run: ", err.Error())
		}
		o.screenshots = dir
	}
	emit := func(render func(w io.Writer, asJSON bool) int) int {
		if o.brief {
			return emitBrief(o.report, stdout, stderr, render)
		}
		return emitLocal(o.report, c.json, stdout, stderr, render)
	}
	rep := integrity.Load(integrity.WorkTreeSource{Root: repo.Dir()}, c.config)
	rep.CheckUnlisted(workTreeFiles(repo.Dir()))
	rep.CheckDriverFolders(repo.Dir())
	if code := rep.ExitCode(); code != exitOK {
		dc := &driverCheck{stopped: stoppedOutcome(rep, code, false, nil)}
		return emit(func(w io.Writer, asJSON bool) int { return write(w, asJSON, "RUN", rep, dc, code, resultName(code)) })
	}
	if rep.Config.Environment == nil && (o.set("keep-environment") || o.set("instance")) {
		return refuse("proctor run: ", "--keep-environment and --instance need environment: { up, down } in "+rep.ConfigPath+" ("+keptRule+")")
	}
	if bindingPath == "" && (rep.Config.Environment != nil || o.set("instances")) {
		if msg := instancesRefusal(rep, o); msg != "" {
			return refuse("proctor run: ", msg)
		}
		opt := runner.Options{CallTimeout: o.callTimeout, ReadyTimeout: o.readyTimeout, StartTimeout: o.startTimeout, InImages: o.inImages, Homes: runner.NewDriverHomes(true), LookupEnv: os.LookupEnv, RepoDir: repo.Dir(),
			Checkout: repo.Dir(), ProtectedRoot: rep.ProtectedRoot, Screenshots: o.screenshots}
		return runInstances(ctx, o, rep, repo.Dir(), opt, o.noProgress, stderr, emit)
	}
	if bindingPath == "" {
		return refuse("proctor run: ", "--binding is required in local mode: the file that says where the application runs, such as proctor/environments/local.yaml from proctor init, or the one your environment's start script writes; or give proctor.yaml an environment, so proctor run starts it with your scripts")
	}
	if o.set("instances") {
		return refuse("proctor run: ", "--instances needs environment: { up, down } in "+rep.ConfigPath+", so Proctor can start and stop each instance itself ("+instancesRule+")")
	}

	b, err := readBinding(bindingPath)
	if err != nil {
		se := &runner.SetupError{ExitCode: exitInvalid, Msgs: []string{err.Error()}}
		return emit(func(w io.Writer, asJSON bool) int { return setupFailed(w, asJSON, rep, se, ctx.Err() != nil) })
	}
	lookup, err := envFileLookup(o.envFile)
	if err != nil {
		se := &runner.SetupError{ExitCode: exitInvalid, Msgs: []string{err.Error()}}
		return emit(func(w io.Writer, asJSON bool) int { return setupFailed(w, asJSON, rep, se, ctx.Err() != nil) })
	}
	if ctx.Err() != nil {
		se := &runner.SetupError{ExitCode: exitError, Msgs: []string{"the run was interrupted before any scenario started"}}
		return emit(func(w io.Writer, asJSON bool) int { return setupFailed(w, asJSON, rep, se, true) })
	}
	opt := runner.Options{CallTimeout: o.callTimeout, ReadyTimeout: o.readyTimeout, StartTimeout: o.startTimeout, InImages: o.inImages, Homes: runner.NewDriverHomes(true), LookupEnv: lookup, Progress: progress, RepoDir: repo.Dir(),
		Checkout: repo.Dir(), ProtectedRoot: rep.ProtectedRoot, Screenshots: o.screenshots}
	info, drivers, se := describeSteps(ctx, rep, b, opt)
	if se != nil {
		return emit(func(w io.Writer, asJSON bool) int { return setupFailed(w, asJSON, rep, se, ctx.Err() != nil) })
	}
	if code := rep.ExitCode(); code != exitOK {
		dc := &driverCheck{drivers: drivers, stopped: stoppedOutcome(rep, code, false, nil)}
		return emit(func(w io.Writer, asJSON bool) int { return write(w, asJSON, "RUN", rep, dc, code, resultName(code)) })
	}
	opt.Described = info
	opt.RunID = runner.NewRunID()
	files, sel, err := selectScenarios(rep, o.only, o.rerunFailed)
	if err != nil {
		se := &runner.SetupError{ExitCode: exitInvalid, Msgs: []string{err.Error()}}
		return emit(func(w io.Writer, asJSON bool) int { return setupFailed(w, asJSON, rep, se, ctx.Err() != nil) })
	}
	opt.Subset = sel != nil
	rn, err := runner.New(rep.Config, files, b, opt)
	if err != nil {
		se := asSetupError(err)
		return emit(func(w io.Writer, asJSON bool) int { return setupFailed(w, asJSON, rep, se, ctx.Err() != nil) })
	}
	defer rn.Close()
	rd, err := prepareReceived(o.received, repo.Dir(), rep, opt.RunID)
	if err != nil {
		se := &runner.SetupError{ExitCode: pathErrorCode(err), Msgs: []string{"received transcripts: " + err.Error()}}
		return emit(func(w io.Writer, asJSON bool) int { return setupFailed(w, asJSON, rep, se, ctx.Err() != nil) })
	}
	if rd != nil {
		rn.SetReceived(rd.write)
	}
	out := rn.Run(ctx)
	runner.KeepSlowestStart(out.Drivers, drivers)
	if sel != nil {
		out.Selection = sel
		if out.ExitCode == exitOK {
			out.Result = partialResult
		}
	}
	if rd != nil {
		if err := rd.finish(out, rep, "local", ""); err != nil {
			fmt.Fprintf(stderr, "proctor: writing the received transcripts' manifest: %s\n", safe(err.Error()))
			if out.ExitCode == exitOK {
				out.ExitCode, out.Result = exitError, resultName(exitError)
			}
		}
	}
	return emit(func(w io.Writer, asJSON bool) int { return writeLocalRun(w, asJSON, rep, out, o.tree) })
}

const screenshotsRule = "MODE-08"

func screenshotsFolder(flag, repoDir string) (string, error) {
	const what = "--browser-screenshots"
	if strings.TrimSpace(flag) == "" {
		return "", fmt.Errorf("%s needs a folder outside the repository (%s)", what, screenshotsRule)
	}
	root, err := repoRoot(repoDir)
	if err != nil {
		return "", err
	}
	abs, err := filepath.Abs(flag)
	if err != nil {
		return "", err
	}
	abs = filepath.Clean(abs)
	parent := filepath.Dir(abs)
	pfi, err := os.Stat(parent)
	if err != nil || !pfi.IsDir() {
		return "", fmt.Errorf("%s %s: its folder %s doesn't exist; create it first (%s)", what, flag, parent, screenshotsRule)
	}
	realParent, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return "", err
	}
	target := filepath.Join(realParent, filepath.Base(abs))
	if insideRepo(parent, target, root) {
		return "", fmt.Errorf("%s %s is inside the repository (%s); screenshots aren't redacted, so they are written outside it, where they can't be committed by mistake: give a folder outside it (%s)", what, target, root, screenshotsRule)
	}
	if err := os.Mkdir(target, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", fmt.Errorf("%s %s: %v", what, target, err)
	}
	fi, err := os.Lstat(target)
	switch {
	case err != nil:
		return "", fmt.Errorf("%s %s: %v", what, target, err)
	case fi.Mode()&fs.ModeSymlink != 0:
		return "", fmt.Errorf("%s %s is a symbolic link; give a real folder (%s)", what, target, screenshotsRule)
	case !fi.IsDir():
		return "", fmt.Errorf("%s %s isn't a folder; give a folder (%s)", what, target, screenshotsRule)
	case !ownedByMe(fi):
		return "", fmt.Errorf("%s %s belongs to another user; give a folder of your own (%s)", what, target, screenshotsRule)
	case fi.Mode().Perm()&0o077 != 0:
		return "", fmt.Errorf("%s %s can be read or written by other users (mode %s); screenshots aren't redacted, so give a folder only you can use, such as one made with mkdir -m 700 (%s)", what, target, fi.Mode().Perm(), screenshotsRule)
	}
	return target, nil
}

func writeLocalRun(w io.Writer, asJSON bool, rep *integrity.Report, out *runner.Outcome, tree treeState) int {
	if asJSON {
		return writeLocalRunDoc(w, rep, out, tree, nil)
	}
	writeRun(w, rep, out, localMode)
	return out.ExitCode
}

func writeLocalRunDoc(w io.Writer, rep *integrity.Report, out *runner.Outcome, tree treeState, extra map[string]any) int {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	prov := map[string]any{
		"proctor_version": Version,
		"config":          rep.ConfigPath,
		"sha256":          rep.Hashes,
		"worktree_dirty":  tree.dirty,
	}
	if tree.commit != "" {
		prov["commit"] = tree.commit
	}
	doc := map[string]any{
		"result":         out.Result,
		"exit_code":      out.ExitCode,
		"mode":           "local",
		"trust":          localTrust,
		"provenance":     prov,
		"run_id":         out.RunID,
		"target":         out.Target,
		"readiness":      out.Readiness,
		"violations":     out.Violations,
		"identity_check": out.Identity,
		"drivers":        out.Drivers,
		"summary":        out.Summary,
		"scenarios":      out.Scenarios,
		"tables":         out.Tables,
		"received":       out.Received,
	}
	if out.Selection != nil {
		doc["selection"] = out.Selection
	}
	if len(out.DirtyStart) > 0 {
		doc["dirty_at_start"] = out.DirtyStart
	}
	if len(out.Fixtures) > 0 {
		doc["fixtures"] = out.Fixtures
	}
	if out.LogSecrets != nil {
		doc["app_log_secrets"] = out.LogSecrets
	}
	if out.Aborted {
		doc["aborted"] = true
	}
	maps.Copy(doc, extra)
	_ = enc.Encode(doc)
	return out.ExitCode
}

func emitLocal(report string, asJSON bool, stdout, stderr io.Writer, render func(w io.Writer, asJSON bool) int) int {
	code := render(stdout, asJSON)
	if report == "" {
		return code
	}
	var buf bytes.Buffer
	render(&buf, true)
	if err := writePrivate(report, buf.Bytes()); err != nil {
		fmt.Fprintf(stderr, "proctor: writing the report: %s\n", safe(err.Error()))
		if code == exitOK {
			return exitError
		}
	}
	return code
}

func interruptContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

func (o runOptions) mode() string {
	switch {
	case o.authoritative && o.rehearse:
		return rehearsalMode
	case o.authoritative:
		return authoritativeMode
	}
	return ""
}

func reportInternal(v any, report string, authoritative, asJSON bool, stdout, stderr io.Writer) int {
	mode := ""
	if authoritative {
		mode = authoritativeMode
	}
	return internalReport(v, report, mode, asJSON, stdout, stderr)
}

func internalReport(v any, report, authMode string, asJSON bool, stdout, stderr io.Writer) int {
	msg := safe("Proctor failed internally (a panic, recovered): " + fmt.Sprint(v))
	fmt.Fprintln(stderr, "proctor: "+msg)
	var doc any = map[string]any{"result": resultName(exitError), "exit_code": exitError, "mode": "local", "reason": runner.ReasonInternal, "errors": []string{msg}}
	if authMode != "" {
		ar := newAuthReport(authMode)
		ar.Errors = append(ar.Errors, msg)
		ar.ExitCode, ar.Result, ar.Reason = exitError, resultName(exitError), runner.ReasonInternal
		ar.Provenance.EndedAt = time.Now().UTC().Format(time.RFC3339Nano)
		doc = ar
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		fmt.Fprintf(stderr, "proctor: writing the report: %s\n", safe(err.Error()))
		return exitError
	}
	data = append(data, '\n')
	if asJSON {
		_, _ = stdout.Write(data)
	}
	if report != "" {
		if err := writePrivate(report, data); err != nil {
			fmt.Fprintf(stderr, "proctor: writing the report: %s\n", safe(err.Error()))
		}
	}
	return exitError
}

func reportRefusal(report string, authoritative, asJSON bool, code int, msg string, stdout, stderr io.Writer) int {
	mode := ""
	if authoritative {
		mode = authoritativeMode
	}
	return refusalReport(report, mode, asJSON, code, msg, stdout, stderr)
}

func refusalReport(report, authMode string, asJSON bool, code int, msg string, stdout, stderr io.Writer) int {
	if report == "" && !asJSON {
		return code
	}
	local := map[string]any{"result": resultName(code), "exit_code": code, "mode": "local", "errors": []string{msg}}
	addStopped(local, runner.NotStarted(nil, "", nil))
	var doc any = local
	if authMode != "" {
		ar := newAuthReport(authMode)
		ar.Errors = append(ar.Errors, msg)
		ar.ExitCode, ar.Result = code, resultName(code)
		ar.Summary = &runner.NotStarted(nil, "", nil).Summary
		ar.Provenance.EndedAt = ar.Provenance.StartedAt
		doc = ar
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		fmt.Fprintf(stderr, "proctor: writing the report: %s\n", safe(err.Error()))
		return code
	}
	data = append(data, '\n')
	if asJSON {
		_, _ = stdout.Write(data)
	}
	if report == "" {
		return code
	}
	if err := writePrivate(report, data); err != nil {
		fmt.Fprintf(stderr, "proctor: writing the report: %s\n", safe(err.Error()))
	}
	return code
}

func checkReportPath(path string) error {
	if err := refuseNonRegular(path); err != nil {
		return err
	}
	dir := filepath.Dir(path)
	fi, err := os.Stat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("%s: its folder %s doesn't exist; create it first", path, dir)
	case err != nil:
		return err
	case !fi.IsDir():
		return fmt.Errorf("%s: %s isn't a folder", path, dir)
	}
	f, err := os.CreateTemp(dir, ".proctor-*")
	if err != nil {
		return fmt.Errorf("%s: its folder %s can't be written: %w", path, dir, err)
	}
	f.Close()
	return os.Remove(f.Name())
}

func readBinding(p string) (*model.Binding, error) {
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, fmt.Errorf("binding: %v", err)
	}
	var b model.Binding
	if err := strictyaml.Decode(data, &b); err != nil {
		return nil, fmt.Errorf("binding %s: %v", p, err)
	}
	return &b, nil
}

func specFiles(rep *integrity.Report) []runner.SpecFile {
	out := make([]runner.SpecFile, 0, len(rep.Specs))
	for _, s := range rep.Specs {
		out = append(out, runner.SpecFile{Path: s.Path, Spec: s.Spec})
	}
	return out
}

func describeSteps(ctx context.Context, rep *integrity.Report, b *model.Binding, opt runner.Options) (map[model.StepRef]model.StepInfo, []runner.DriverInfo, *runner.SetupError) {
	held := holdRepositoryDrivers(rep, &opt)
	d, drivers, err := runner.Describe(ctx, rep.Config, specFiles(rep), b, opt)
	if err != nil {
		return nil, nil, withHeld(asSetupError(err), held, rep)
	}
	rep.ApplyStepInfo(d.Steps, d.Entries)
	if drivers == nil {
		drivers = []runner.DriverInfo{}
	}
	if len(held) > 0 {
		return nil, drivers, withHeld(nil, held, rep)
	}
	return d.Steps, drivers, nil
}

func holdRepositoryDrivers(rep *integrity.Report, opt *runner.Options) []string {
	if rep.Config == nil || !rep.DriverPathFindings() {
		return nil
	}
	hold := map[string]string{}
	for name, dc := range rep.Config.Drivers {
		if dc.Repository() {
			hold[name] = runner.ReasonTrustViolation
		}
	}
	if len(hold) == 0 {
		return nil
	}
	rep.Config = runner.WithoutDrivers(rep.Config, hold)
	withheld := map[string]string{}
	for name, reason := range opt.Withheld {
		withheld[name] = reason
	}
	for name, reason := range hold {
		withheld[name] = reason
	}
	opt.Withheld = withheld
	return slices.Sorted(maps.Keys(hold))
}

func withHeld(se *runner.SetupError, held []string, rep *integrity.Report) *runner.SetupError {
	if len(held) == 0 {
		return se
	}
	out := &runner.SetupError{ExitCode: rep.ExitCode()}
	for _, name := range held {
		out.Msgs = append(out.Msgs, fmt.Sprintf("driver %s wasn't started, because the configuration's INT-12 or INT-21 findings stand, so the checks built on its descriptions of steps were skipped, such as whether a read on it checks the state an earlier act changed (EXE-07); fix them first", name))
	}
	if se != nil {
		out.ExitCode = max(out.ExitCode, se.ExitCode)
		out.Msgs = append(out.Msgs, se.Msgs...)
	}
	return out
}

func asSetupError(err error) *runner.SetupError {
	var se *runner.SetupError
	if errors.As(err, &se) {
		return se
	}
	return &runner.SetupError{ExitCode: exitError, Msgs: []string{err.Error()}}
}

func setupFailed(stdout io.Writer, asJSON bool, rep *integrity.Report, se *runner.SetupError, aborted bool) int {
	code := se.ExitCode
	if code < exitError {
		code = exitError
	}
	if asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		doc := map[string]any{"result": resultName(code), "exit_code": code, "mode": "local", "errors": se.Msgs}
		if aborted {
			doc["aborted"] = true
		}
		var violations []string
		if code == exitIntegrity {
			violations = se.Msgs
		}
		addStopped(doc, stoppedOutcome(rep, code, aborted, violations))
		_ = enc.Encode(doc)
		return code
	}
	fmt.Fprintf(stdout, "PROCTOR RUN  (local, non-authoritative)\n\nConfiguration:   %s\n\n", safe(rep.ConfigPath))
	for _, m := range se.Msgs {
		fmt.Fprintf(stdout, "%s %s\n", setupLabel(code), safe(m))
	}
	if aborted {
		fmt.Fprintln(stdout, abortedNote)
	}
	fmt.Fprintf(stdout, "\nNothing was sent to the application.\nRESULT: %s (exit %d, %s)\n", strings.ToUpper(resultName(code)), code, localMode)
	return code
}

func stoppedOutcome(rep *integrity.Report, code int, aborted bool, violations []string) *runner.Outcome {
	var specs []runner.SpecFile
	if rep != nil {
		specs = specFiles(rep)
		for _, f := range rep.Findings {
			if f.Kind == integrity.Violation {
				violations = append(violations, f.Rule+": "+strings.TrimPrefix(f.Path+": ", ": ")+f.Message)
			}
		}
	}
	reason := ""
	switch {
	case code == exitInvalid:
		reason = runner.ReasonConfigurationError
	case code == exitError && aborted:
		reason = runner.ReasonAborted
	}
	return runner.NotStarted(specs, reason, violations)
}

const partialResult = "partial"

func selectScenarios(rep *integrity.Report, only []string, rerun string) ([]runner.SpecFile, *runner.Selection, error) {
	all := specFiles(rep)
	if len(only) == 0 && rerun == "" {
		return all, nil, nil
	}
	want := map[string]bool{}
	var order []string
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id != "" && !want[id] {
			want[id] = true
			order = append(order, id)
		}
	}
	for _, id := range only {
		add(id)
	}
	if rerun != "" {
		prev, err := readReport(rerun)
		if err != nil {
			return nil, nil, fmt.Errorf("--rerun-failed: %v", err)
		}
		n := 0
		for _, sc := range prev.Scenarios {
			if sc.Result != runner.Pass {
				add(sc.ID)
				n++
			}
		}
		if n == 0 && len(only) == 0 {
			return nil, nil, fmt.Errorf("--rerun-failed: every scenario in %s passed, so there is nothing to run again", rerun)
		}
	}
	if len(order) == 0 {
		return nil, nil, fmt.Errorf("--only names no scenario")
	}
	matched := map[string]bool{}
	sel := &runner.Selection{Only: only, RerunFailed: rerun}
	var out []runner.SpecFile
	for _, f := range all {
		sel.Total += len(f.Spec.Scenarios)
		specID := rep.SpecIDs[f.Path]
		cp := *f.Spec
		cp.Scenarios = nil
		for _, sc := range f.Spec.Scenarios {
			keys := []string{sc.ID, specID}
			if sc.Case != nil {
				keys = append(keys, sc.Case.Table, sc.Case.Label())
			}
			picked := false
			for _, k := range keys {
				if want[k] {
					matched[k] = true
					picked = true
				}
			}
			if picked {
				cp.Scenarios = append(cp.Scenarios, sc)
			}
		}
		sel.Selected += len(cp.Scenarios)
		out = append(out, runner.SpecFile{Path: f.Path, Spec: &cp})
	}
	var unknown []string
	for _, id := range order {
		if !matched[id] {
			unknown = append(unknown, id)
		}
	}
	if len(unknown) > 0 {
		return nil, nil, fmt.Errorf("no scenario, table, table case or specification is named %s", strings.Join(unknown, ", "))
	}
	return out, sel, nil
}

func envFileLookup(path string) (func(string) (string, bool), error) {
	if path == "" {
		return os.LookupEnv, nil
	}
	vars, err := lifecycle.ReadEnvFile(path)
	if err != nil {
		return nil, fmt.Errorf("--env-file %s: %v", path, err)
	}
	return func(name string) (string, bool) {
		if v, ok := vars[name]; ok {
			return v, true
		}
		return os.LookupEnv(name)
	}, nil
}

func addDriverFlags(cmd *cobra.Command, inImages *bool, start *time.Duration) {
	f := cmd.Flags()
	f.BoolVar(inImages, "drivers-in-images", false, "local mode: run each repository driver's command in its image, with its folder mounted read-only, as an authoritative run does, instead of on this machine")
	f.DurationVar(start, "start-timeout", runner.DefaultStartTimeout, "how long a driver may take to answer hello each time it starts, such as while a compiled driver builds")
}
