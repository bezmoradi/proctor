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
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/gitrepo"
	"proctor/internal/integrity"
	"proctor/internal/lifecycle"
	"proctor/internal/model"
	"proctor/internal/runner"
	"proctor/internal/strictyaml"
)

type runOptions struct {
	common
	commit, base, prHead, report        string
	received                            string
	approved                            string
	authoritative, noProgress, rehearse bool
	brief                               bool
	inImages                            bool
	startTimeout                        time.Duration
	githubEvent                         bool
	reuse                               int
	envVars                             []string
	only                                []string
	repeat                              int
	rerunFailed                         string
	screenshots                         string
	instances                           int
	readyTimeout                        time.Duration
	upTimeout, downTimeout              time.Duration
	set                                 func(name string) bool
	badFlags                            string
	tree                                *treeState
	reportTo                            reportTarget
	log                                 logChoice
	began                               time.Time
}

type treeState struct {
	repo   *gitrepo.Repo
	who    string
	marked string
	commit string
	dirty  bool
}

const (
	reportedDirty = "so the report says provenance.worktree_dirty: true"
	markedDirty   = reportedDirty + ", which proctor report verdict refuses"
)

func readTreeState(repo *gitrepo.Repo, who, marked string, stderr io.Writer) *treeState {
	t := &treeState{repo: repo, who: who, marked: marked}
	commit, differs, err := t.read()
	switch {
	case err != nil:
		fmt.Fprintf(stderr, "%s: comparing the working tree with its commit failed, %s: %s\n", t.who, t.marked, safe(err.Error()))
	case differs != nil && differs.Hidden:
		fmt.Fprintf(stderr, "%s: the working tree differs from its commit in a way git status doesn't show, %s: %s\n", t.who, t.marked, safe(differs.What))
	}
	t.commit, t.dirty = commit, err != nil || differs != nil
	return t
}

func (t *treeState) read() (string, *gitrepo.Difference, error) {
	commit, err := t.repo.ResolveCommit("HEAD")
	if missing, ok := errors.AsType[*gitrepo.MissingCommitError](err); err != nil && (!ok || !missing.NoCommits) {
		return "", nil, err
	}
	differs, err := t.repo.Compare(commit)
	return commit, differs, err
}

func (t *treeState) readAgain() string {
	if t.dirty {
		return ""
	}
	commit, differs, err := t.read()
	switch {
	case err != nil:
		t.dirty = true
		return fmt.Sprintf("comparing the working tree with its commit after the last scenario failed, %s: %s", markedDirty, err)
	case commit != t.commit:
		t.dirty = true
		return fmt.Sprintf("another commit was checked out while the run was going, %s: HEAD was %s and is %s; run again, and change nothing in the working tree until the run ends", markedDirty, commitShown(t.commit), commitShown(commit))
	case differs != nil:
		t.dirty = true
		return fmt.Sprintf("the working tree changed while the run was going, %s: %s. Run again, and change nothing in the working tree until the run ends; if the environment's scripts or the application wrote the file, have a committed .gitignore file ignore it, or write it outside the repository", markedDirty, differs.What)
	}
	return ""
}

func commitShown(commit string) string {
	if commit == "" {
		return "no commit"
	}
	return commit
}

func newRunCmd(stdout, stderr io.Writer) *cobra.Command {
	var o runOptions
	cmd := &cobra.Command{
		Use:   "run",
		Short: "Run every listed scenario against a running application",
		Example: `  proctor run
  proctor run --instances 2
  proctor run --authoritative --instances 2 --pr-head "$PR_HEAD" \
    --report "$RUNNER_TEMP/report.json"
  proctor run --authoritative --rehearse --base main --report /tmp/report.json`,
		Args:        noArgs,
		Annotations: map[string]string{refusesFlagValuesItself: "run"},
		RunE: func(cmd *cobra.Command, args []string) error {
			o.set, o.badFlags = cmd.Flags().Changed, badFlagValues(cmd)
			return exitWith(run(o, stdout, stderr))
		},
	}
	addCommon(cmd, &o.common)
	f := cmd.Flags()
	f.DurationVar(&o.readyTimeout, "ready-timeout", runner.DefaultReadyTimeout, "how long to wait for every driver to report its target ready")
	addDriverFlags(cmd, &o.inImages, &o.startTimeout)
	addLogFlag(cmd, &o.log)
	f.BoolVar(&o.authoritative, "authoritative", false, "check a commit for the trusted CI job")
	f.BoolVar(&o.rehearse, "rehearse", false, "with --authoritative: rehearse the authoritative run on this machine, with every check but the GitHub-only ones (the job's OIDC identity and GitHub's CODEOWNERS check); the report's mode is rehearsal, which no verdict accepts, and it is refused when CI or GITHUB_ACTIONS is set")
	f.StringVar(&o.commit, "commit", "HEAD", "with --authoritative: the tested commit")
	f.StringVar(&o.base, "base", "", "with --authoritative: the base commit, when the pull request head is tested directly")
	f.StringVar(&o.prHead, "pr-head", "", "with --authoritative: the pull request head, when the tested commit is GitHub's test merge")
	f.BoolVar(&o.githubEvent, "github-event", false, "with --authoritative: take the base or pull request head from this GitHub Actions job's event (GITHUB_EVENT_NAME and GITHUB_EVENT_PATH); instead of --base and --pr-head")
	f.StringVar(&o.report, "report", "", "where to write the JSON report: required with --authoritative; in local mode it gets the document --json prints, with mode 0600")
	f.BoolVar(&o.noProgress, "no-progress", false, "don't write a line to stderr as each scenario finishes")
	f.BoolVar(&o.brief, "brief", false, "print one line for each scenario that didn't pass, with its first failing or erroring step and that step's first failed assertion, expected and actual, then the RESULT line, and no progress lines; above RESULT a Time line, only when getting ready took longer than the scenarios and more than 10 seconds; for agents and scripts; not with --json")
	f.StringVar(&o.approved, "approved-head", "", "with --authoritative: the pull request head (with --pr-head) or the tested commit (with --base) that a code owner approved, which the trusted job checked; only then does a run start cli commands while the tested commit makes protected changes or changes a file a command names (INT-23), and the run take the environment from the tested commit")
	f.StringSliceVar(&o.only, onlyFlag, nil, "local mode only: run just these scenarios, tables, table cases, or whole specifications by id or file (comma-separated or repeated); the drivers check only their steps, everything that needs no driver is checked for the whole suite, and the run is reported as partial")
	f.StringVar(&o.rerunFailed, "rerun-failed", "", "local mode only: run just the scenarios and table cases that didn't pass in this saved JSON report; the drivers check only their steps, as with --only, and the run is reported as partial")
	f.IntVar(&o.instances, "instances", 0, "start this many instances of the environment, each taking the next specification from one shared queue, largest first, when it finishes one, and report them as one run; at most environment.instances.max, in an authoritative run the base commit's (default: chosen from that maximum, what the selection has to share out, the free instance numbers, and this computer's cores and available memory; 1 without a maximum)")
	f.IntVar(&o.reuse, "reuse-instance", 0, "local mode: run against instance N, which proctor env up left up, without running prepare, up or down")
	f.StringArrayVar(&o.envVars, "environment-var", nil, "with --authoritative: NAME=VALUE, or NAME to pass on Proctor's own value, given to the environment scripts the run starts, which get no other variable of Proctor's environment but PATH, HOME, TMPDIR, USER, LOGNAME, LANG, LC_ALL and Docker's variables, such as DOCKER_HOST; repeat it for each variable")
	f.DurationVar(&o.upTimeout, "up-timeout", defaultUpTimeout, "time limit for each run of the prepare and up scripts")
	f.DurationVar(&o.downTimeout, "down-timeout", defaultDownTimeout, "time limit for each run of the down script")
	f.IntVar(&o.repeat, "repeat", 0, fmt.Sprintf("local mode only: run the selected scenarios this many times on the same instances, to see whether one fails only sometimes; each counts once, with its worst result, so a round that passes never hides one that failed; from 2 to %d", maxRepeat))
	f.StringVar(&o.screenshots, "browser-screenshots", "", "local mode only: folder, outside the repository, where Proctor saves a PNG of the page when a browser step on a page fails or errors, and names it in the step's evidence; a screenshot isn't redacted and shows whatever the page showed ("+screenshotsRule+")")
	f.StringVar(&o.received, "received", "", "folder, outside the repository and new or empty, for the received transcripts and logs of scenarios with transcript: true or approved_log: true (default: a new folder under $TMPDIR/proctor-received/<project>/)")
	return cmd
}

func run(o runOptions, stdout, stderr io.Writer) (code int) {
	o.began = time.Now()
	ctx, stop := interruptContext(stdout, stderr)
	defer stop()
	log := newRunLog("run", o.log, stdout, stderr)
	defer func() { log.end(code) }()
	defer func() {
		if v := recover(); v != nil {
			log.panicked(v)
			code = internalReport("proctor run", v, o.reportTo.path, o.mode(), o.json, stdout, stderr)
		}
	}()
	defer func() { o.reportTo.noteWithheld("proctor run", stderr) }()
	c := o.common
	stopped := func(code int, msg string) int {
		fmt.Fprintln(stderr, "proctor run: "+safe(msg))
		return refusalReport("proctor run", o.reportTo.path, o.mode(), o.json, code, msg, stdout, stderr)
	}
	refuse := func(msg string) int { return stopped(exitInvalid, msg) }
	var err error
	if o.reportTo, err = screenReport(ctx, "proctor run", o.report, c.repo, c.config, true, stderr); err != nil {
		return stopped(openCode(err), err.Error())
	}
	if o.badFlags != "" {
		return refuse(o.badFlags)
	}
	if msg := o.log.problem(); msg != "" {
		return refuse(msg)
	}
	if o.authoritative && o.log.flag.Changed {
		return refuse("--log is for local runs: an authoritative run and its rehearsal write no log, since the report is their evidence and a log holds whole answers")
	}
	if o.authoritative && o.inImages {
		return refuse("--drivers-in-images is for local runs: an authoritative run always starts each repository driver in the image the base commit pins")
	}
	if o.brief && c.json {
		return refuse("--brief and --json are two output forms; give one")
	}
	var farOut io.Writer
	if o.brief && !o.noProgress {
		farOut = stderr
	}
	o.noProgress = o.noProgress || o.brief
	progress, endProgress := newProgress(stderr, o.noProgress)
	defer endProgress()
	if o.set("browser-screenshots") && o.authoritative {
		return refuse("--browser-screenshots is for local runs: a screenshot shows whatever the page showed, including values the run typed and secrets, and can't be redacted the way a report's text is, so an authoritative run and its rehearsal never take one (" + screenshotsRule + ")")
	}
	if o.authoritative && (o.set(onlyFlag) || o.set("rerun-failed")) {
		return refuse("--only and --rerun-failed are for local runs; an authoritative run always runs every listed scenario")
	}
	if o.rehearse && o.authoritative {
		if name := ciVariable(); name != "" {
			return refuse(name + " is set: --rehearse is for a machine outside CI, and its result is never authoritative; a CI job runs proctor run --authoritative without it")
		}
	}
	if o.set("repeat") {
		switch {
		case o.authoritative:
			return refuse("--repeat is for local runs; an authoritative run always runs every listed scenario once")
		case o.repeat < 2 || o.repeat > maxRepeat:
			return refuse(fmt.Sprintf("--repeat must be from 2 to %d", maxRepeat))
		case o.set("received"):
			return refuse("--repeat and --received don't go together: every round receives a transcript or log of its own, and only one can be approved")
		}
	}
	if o.set("instances") && o.instances < 1 {
		return refuse("--instances must be at least 1 (" + instancesRule + ")")
	}
	if o.set("reuse-instance") {
		if o.authoritative {
			return refuse("--reuse-instance is for local runs, not with --authoritative (" + keptRule + ")")
		}
		for _, name := range []string{"instances", "up-timeout", "down-timeout"} {
			if o.set(name) {
				return refuse("--reuse-instance and --" + name + " don't go together: --reuse-instance runs against an instance that is already up, without starting or stopping it (" + keptRule + ")")
			}
		}
		if msg := instanceFlagRefusal("reuse-instance", o.reuse); msg != "" {
			return refuse(msg)
		}
		o.instances = 1
	}
	if o.authoritative && o.githubEvent {
		for _, name := range []string{"base", "pr-head"} {
			if o.set(name) {
				return refuse("MODE-07: --github-event takes the commits from the event; don't give --" + name + " with it")
			}
		}
	}
	if o.authoritative {
		given, err := environmentVars(o.envVars)
		if err != nil {
			return refuse(err.Error())
		}
		commitFlag := checkedOut
		if o.set("commit") {
			commitFlag = "--commit"
		}
		return runAuthoritative(ctx, authOptions{c: c, nearest: !o.set("config"), commit: o.commit, commitFlag: commitFlag, base: o.base, prHead: o.prHead, report: o.report, reportTo: &o.reportTo,
			received: o.received, readyTimeout: o.readyTimeout, progress: progress, progressOut: stderr, progressOff: o.noProgress, farOut: farOut,
			startTimeout: o.startTimeout, rehearse: o.rehearse, instances: o.instances,
			approved: o.approved, brief: o.brief, event: o.githubEvent, envVars: given, upTimeout: o.upTimeout, downTimeout: o.downTimeout}, stdout, stderr)
	}
	if o.set("environment-var") {
		return refuse("--environment-var is only for --authoritative: a local run passes Proctor's environment on to its environment scripts, so set the variable there, as in NAME=VALUE proctor run, or try the authoritative run's flags as given with proctor run --authoritative --rehearse")
	}
	for _, name := range []string{"commit", "base", "pr-head", "rehearse", "approved-head", "github-event"} {
		if o.set(name) {
			return refuse("--" + name + " is only for --authoritative")
		}
	}
	repo, err := gitrepo.Open(ctx, c.repo)
	if err != nil {
		return stopped(openCode(err), openRefusal(err))
	}
	defer closeRepo(repo, "proctor run", stderr)
	o.tree = readTreeState(repo, "proctor run", markedDirty, stderr)
	if o.set("browser-screenshots") {
		dir, err := screenshotsFolder(ctx, o.screenshots, repo.Dir())
		if err != nil {
			return stopped(openCode(err), err.Error())
		}
		o.screenshots = dir
	}
	emit := func(render func(w io.Writer, asJSON bool) int) int {
		if o.brief {
			return emitBrief("proctor run", o.reportTo.path, stdout, stderr, render)
		}
		return emitLocal("proctor run", o.reportTo.path, c.json, stdout, stderr, render)
	}
	rep := integrity.Load(integrity.WorkTreeSource{Root: repo.Dir()}, c.config)
	rep.CheckWorkTree(repo)
	rep.CheckDriverFolders(repo.Dir())
	if err := repo.Hung(); err != nil {
		return stopped(exitError, err.Error())
	}
	if code := rep.ExitCode(); code != exitOK {
		dc := &driverCheck{stopped: stoppedOutcome(rep, specFiles(rep), code, false, nil)}
		return emit(func(w io.Writer, asJSON bool) int {
			return write(w, stderr, asJSON, "RUN", rep, dc, code, resultName(code))
		})
	}
	if msg := instancesRefusal(rep, o); msg != "" {
		return refuse(msg)
	}
	opt := runner.Options{ReadyTimeout: o.readyTimeout, StartTimeout: o.startTimeout, InImages: o.inImages, Homes: runner.NewDriverHomes(true), Env: &runner.BindingEnv{}, RepoDir: repo.Dir(),
		Checkout: repo.Dir(), ProtectedRoot: rep.ProtectedRoot, Screenshots: o.screenshots}
	return runInstances(log.start(ctx, repo.Dir(), rep.ConfigPath), o, log, rep, repo.Dir(), opt, o.noProgress, farOut, stderr, emit)
}

const screenshotsRule = "MODE-08"

func screenshotsFolder(ctx context.Context, flag, repoDir string) (string, error) {
	const what = "--browser-screenshots"
	root, err := repoRoot(repoDir)
	if err != nil {
		return "", err
	}
	ph, err := resolvePhysical(flag)
	if err != nil {
		return "", fmt.Errorf("%s %s: %v (%s)", what, flag, err, screenshotsRule)
	}
	target, _, err := ph.target(flag)
	if err != nil {
		return "", fmt.Errorf("%s %s: %v (%s)", what, flag, err, screenshotsRule)
	}
	inside, err := screenOutputFolder(ctx, flag, ph, root, false)
	switch {
	case err != nil:
		return "", fmt.Errorf("%s %w (%s)", what, err, screenshotsRule)
	case inside:
		return "", fmt.Errorf("%s %s is inside the repository; screenshots aren't redacted, so they are written outside it, where they can't be committed by mistake: give a folder outside it (%s)", what, flag, screenshotsRule)
	}
	if err := os.Mkdir(target, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", fmt.Errorf("%s %s: %v (%s)", what, flag, pathCause(err), screenshotsRule)
	}
	fi, err := os.Lstat(target)
	switch {
	case err != nil:
		return "", fmt.Errorf("%s %s: %v (%s)", what, flag, pathCause(err), screenshotsRule)
	case fi.Mode()&fs.ModeSymlink != 0:
		return "", fmt.Errorf("%s %s is a symbolic link; give a real folder (%s)", what, flag, screenshotsRule)
	case !fi.IsDir():
		return "", fmt.Errorf("%s %s isn't a folder; give a folder (%s)", what, flag, screenshotsRule)
	case !ownedByMe(fi):
		return "", fmt.Errorf("%s %s belongs to another user; give a folder of your own (%s)", what, flag, screenshotsRule)
	case fi.Mode().Perm()&0o077 != 0:
		return "", fmt.Errorf("%s %s can be read or written by other users (mode %s); screenshots aren't redacted, so give a folder only you can use, such as one made with mkdir -m 700 (%s)", what, flag, fi.Mode().Perm(), screenshotsRule)
	}
	return target, nil
}

func localProvenance(rep *integrity.Report, tree *treeState) map[string]any {
	prov := map[string]any{
		"proctor_version": Version,
		"config":          rep.ConfigPath,
		"sha256":          rep.Hashes,
		"worktree_dirty":  tree.dirty,
		"platform":        thisPlatform(),
	}
	if tree.commit != "" {
		prov["commit"] = tree.commit
	}
	return prov
}

func writeLocalRunDoc(w, stderr io.Writer, rep *integrity.Report, out *runner.Outcome, tree *treeState, inputs *runInputs, instances *instancesDoc) int {
	prov := localProvenance(rep, tree)
	prov["inputs"] = inputs
	doc := map[string]any{
		"result":                out.Result,
		"exit_code":             out.ExitCode,
		"mode":                  "local",
		"trust":                 localTrust,
		"provenance":            prov,
		"run_id":                out.RunID,
		"target":                out.Target,
		"readiness":             out.Readiness,
		"violations":            append([]string{}, out.Violations...),
		"summary":               out.Summary,
		"scenarios":             out.Scenarios,
		"instances":             instances,
		"unsettled_proof_files": len(rep.Manifest.Proofs),
	}
	if out.Drivers != nil {
		doc["drivers"] = out.Drivers
	}
	if out.Identity != nil {
		doc["identity_check"] = out.Identity
	}
	if len(out.Tables) > 0 {
		doc["tables"] = out.Tables
	}
	if out.Received != "" {
		doc["received"] = out.Received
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
	if len(out.Unseen) > 0 {
		doc["excludes_never_seen"] = out.Unseen
	}
	if out.LogSecrets != nil {
		doc["app_log_secrets"] = out.LogSecrets
	}
	if out.Aborted {
		doc["aborted"] = true
	}
	if out.Reason != "" {
		doc["reason"] = out.Reason
	}
	if out.Reason == runner.ReasonUnfinished {
		doc["errors"] = []string{unfinishedNote}
	}
	return writeJSON(w, stderr, "proctor run", doc, out.ExitCode)
}

const (
	unfinishedNote = "this report was written when the last scenario had ended, before the run did: the run was stopped while its down scripts ran, so whether they passed is unknown, and no verdict accepts it; run again"
	downFailedNote = "every scenario that ran passed, and only the down script failed"
)

func writeUnfinished(path string, render func(w io.Writer)) {
	var buf bytes.Buffer
	render(&buf)
	if buf.Len() > 0 {
		_ = writePrivate(path, buf.Bytes())
	}
}

func noteUnproven(stderr io.Writer, report string, code int, partial bool, drivers []runner.DriverInfo) {
	if report == "" || code != exitOK || partial {
		return
	}
	var refs []string
	for _, d := range drivers {
		for _, p := range d.Proofs {
			if ref := d.Name + "/" + p.Name; p.Unproven() && !slices.Contains(refs, ref) {
				refs = append(refs, ref)
			}
		}
	}
	if len(refs) == 0 {
		return
	}
	noun, verb := "proof ", " is"
	if len(refs) > 1 {
		noun, verb = "proofs ", " are"
	}
	fmt.Fprintf(stderr, "proctor run: note: %s unproven, so proctor report verdict accepts this report only with --allow-unproven %s; the report's drivers[].proofs say why\n", safe(noun+strings.Join(refs, ", ")+verb), safe(strings.Join(refs, " --allow-unproven ")))
}

func noteProofs(stderr io.Writer, code, files int) {
	if code != exitOK || files == 0 {
		return
	}
	fmt.Fprintf(stderr, "proctor run: note: the manifest lists %s, and run settles no proof, so this result doesn't say whether the proofs hold; run proctor prove\n", plural.Count(files, "proof file"))
}

func emitLocal(who, report string, asJSON bool, stdout, stderr io.Writer, render func(w io.Writer, asJSON bool) int) int {
	if report == "" {
		return render(stdout, asJSON)
	}
	var buf bytes.Buffer
	code := render(&buf, true)
	if buf.Len() == 0 {
		return runner.WorseExit(render(stdout, asJSON), exitError)
	}
	err := writePrivate(report, buf.Bytes())
	rendered := code
	if err != nil {
		fmt.Fprintf(stderr, "%s: writing the report: %s\n", who, safe(err.Error()))
		if code == exitOK {
			code = exitError
		}
	}
	switch {
	case !asJSON && err != nil:
		var text bytes.Buffer
		render(&text, false)
		writeUnwrittenText(stdout, text.String(), rendered, code, "writing the report: "+err.Error())
	case !asJSON:
		render(stdout, false)
	case err != nil:
		return unwrittenReport(who, buf.Bytes(), code, "writing the report: "+err.Error(), stdout, stderr)
	default:
		if _, err := stdout.Write(buf.Bytes()); err != nil {
			return runner.WorseExit(code, exitError)
		}
	}
	return code
}

func writeUnwrittenText(w io.Writer, text string, rendered, code int, msg string) {
	head, line, tail := text, fmt.Sprintf("RESULT: %s (exit %d, %s)\n", strings.ToUpper(resultName(code)), code, localMode), ""
	if i := strings.LastIndex(text, "RESULT: "); i == 0 || i > 0 && text[i-1] == '\n' {
		head, line = text[:i], text[i:]
		if j := strings.IndexByte(line, '\n'); j >= 0 {
			line, tail = line[:j+1], line[j+1:]
		}
		if code != rendered {
			exit := fmt.Sprintf(" (exit %d", rendered)
			if k := strings.Index(line, exit); k >= 0 {
				line = fmt.Sprintf("RESULT: %s (exit %d", strings.ToUpper(resultName(code)), code) + line[k+len(exit):]
			}
		}
	}
	if !strings.HasSuffix(line, "\n") {
		line += "\n"
	}
	fmt.Fprint(w, head)
	fmt.Fprintf(w, "ERROR    %s\n%s%s", safe(msg), line, tail)
}

func unwrittenReport(who string, data []byte, code int, msg string, stdout, stderr io.Writer) int {
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		fmt.Fprintf(stderr, "%s: reading back the report: %s\n", who, safe(err.Error()))
		return runner.WorseExit(code, exitError)
	}
	if doc["exit_code"] != float64(code) {
		doc["exit_code"], doc["result"] = code, resultName(code)
	}
	errs, _ := doc["errors"].([]any)
	doc["errors"] = append(errs, msg)
	return writeJSON(stdout, stderr, who, doc, code)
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

func internalReport(who string, v any, report, authMode string, asJSON bool, stdout, stderr io.Writer) int {
	msg := internalMessage(v)
	fmt.Fprintln(stderr, who+": "+msg)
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
		fmt.Fprintf(stderr, "%s: writing the report: %s\n", who, safe(err.Error()))
		return exitError
	}
	data = append(data, '\n')
	if asJSON {
		_, _ = stdout.Write(data)
	}
	if report != "" {
		if err := writePrivate(report, data); err != nil {
			fmt.Fprintf(stderr, "%s: writing the report: %s\n", who, safe(err.Error()))
		}
	}
	return exitError
}

func refusalReport(who, report, authMode string, asJSON bool, code int, msg string, stdout, stderr io.Writer) int {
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
		fmt.Fprintf(stderr, "%s: writing the report: %s\n", who, safe(err.Error()))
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
		fmt.Fprintf(stderr, "%s: writing the report: %s\n", who, safe(err.Error()))
	}
	return code
}

func checkReportPath(given string, ph physicalPath) (string, error) {
	target, parent, err := ph.target(given)
	if err != nil {
		return "", fmt.Errorf("%s: %w", given, err)
	}
	if err := refuseNonRegular(given, target); err != nil {
		return "", err
	}
	if err := folderWritable(parent); err != nil {
		return "", fmt.Errorf("%s: its folder %s can't be written: %w", given, shownFolder(given), err)
	}
	return target, nil
}

func readBindingFile(p string) ([]byte, error) {
	data, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("binding: the up script wrote none; it must write the binding to $PROCTOR_INSTANCE_DIR/binding.yaml, here %s (see docs/guides/environments.md)", lifecycle.ShownPath(p))
	}
	if err != nil {
		return nil, fmt.Errorf("binding: %v", err)
	}
	return data, nil
}

func readBinding(p string) (*model.Binding, error) {
	data, err := readBindingFile(p)
	if err != nil {
		return nil, err
	}
	var b model.Binding
	if err := strictyaml.Decode(data, &b); err != nil {
		return nil, fmt.Errorf("binding %s: %v", p, err)
	}
	return &b, nil
}

func specFiles(rep *integrity.Report) []runner.SpecFile { return runnable(rep.Specs) }

func runnable(specs []integrity.SpecFile) []runner.SpecFile {
	out := make([]runner.SpecFile, 0, len(specs))
	for _, s := range specs {
		out = append(out, runner.SpecFile{Path: s.Path, Spec: s.Spec})
	}
	return out
}

func describeSteps(ctx context.Context, rep *integrity.Report, b *model.Binding, opt runner.Options) (map[model.StepRef]model.StepInfo, []runner.DriverInfo, *runner.SetupError) {
	held := holdRepositoryDrivers(rep, &opt)
	opt.NotAsked = runnable(rep.NotAsked)
	d, drivers, err := runner.Describe(ctx, rep.Config, specFiles(rep), b, opt)
	if err != nil {
		return nil, nil, withHeld(asSetupError(err), held, rep)
	}
	if rep.ApplyStepInfo(ctx, d.Steps, d.Entries) != nil {
		return nil, nil, runner.InterruptedChecking()
	}
	rep.ApplyNotAsked(d.NotAsked)
	if drivers == nil {
		drivers = []runner.DriverInfo{}
	}
	if len(held) > 0 {
		return nil, drivers, withHeld(nil, held, rep)
	}
	return d.Steps, drivers, nil
}

func withOSHeld(held map[string]string, rep *integrity.Report) map[string]string {
	skipped := runner.OSHeld(rep.Config, specFiles(rep))
	rep.Config = runner.WithoutDrivers(rep.Config, skipped)
	out := map[string]string{}
	maps.Copy(out, skipped)
	maps.Copy(out, held)
	return out
}

func holdRepositoryDrivers(rep *integrity.Report, opt *runner.Options) []string {
	if rep.Config == nil {
		return nil
	}
	if opt.InImages {
		for _, name := range slices.Sorted(maps.Keys(rep.Config.Drivers)) {
			if dc := rep.Config.Drivers[name]; dc.Repository() && dc.Image == "" {
				rep.AddInvalid("INT-12", rep.ConfigPath, runner.NoImageProblem(name, dc.Command))
			}
		}
	}
	hold := map[string]string{}
	paths := rep.DriverPathFindings()
	for name, dc := range rep.Config.Drivers {
		if dc.Repository() && paths || !dc.Repository() && !slices.Contains(model.OfficialDrivers, dc.Official) {
			hold[name] = runner.ReasonTrustViolation
		}
	}
	if len(hold) == 0 {
		return nil
	}
	rep.Config = runner.WithoutDrivers(rep.Config, hold)
	withheld := map[string]string{}
	maps.Copy(withheld, opt.Withheld)
	maps.Copy(withheld, hold)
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
		out.ExitCode = runner.WorseExit(out.ExitCode, se.ExitCode)
		out.Msgs = append(out.Msgs, se.Msgs...)
	}
	return out
}

func asSetupError(err error) *runner.SetupError {
	if se, ok := errors.AsType[*runner.SetupError](err); ok {
		return se
	}
	return &runner.SetupError{ExitCode: exitError, Msgs: []string{err.Error()}}
}

func setupFailed(stdout, stderr io.Writer, asJSON bool, rep *integrity.Report, files []runner.SpecFile, sel *runner.Selection, se *runner.SetupError, aborted bool) int {
	code := runner.WorseExit(se.ExitCode, exitError)
	if asJSON {
		doc := map[string]any{"result": resultName(code), "exit_code": code, "mode": "local", "errors": se.Msgs}
		if aborted {
			doc["aborted"] = true
		}
		var violations []string
		if code == exitIntegrity {
			violations = se.Msgs
		}
		if sel != nil {
			doc["selection"] = sel
		}
		addStopped(doc, stoppedOutcome(rep, files, code, aborted, violations))
		return writeJSON(stdout, stderr, "proctor run", doc, code)
	}
	fmt.Fprintf(stdout, "PROCTOR RUN  (local, non-authoritative)\n\nConfiguration:   %s\n\n", safe(rep.ConfigPath))
	for _, m := range se.Msgs {
		fmt.Fprintf(stdout, "%s %s\n", setupLabel(code), safe(m))
	}
	if aborted {
		fmt.Fprintln(stdout, abortedNote)
	}
	fmt.Fprintf(stdout, "\nNothing was sent to the application.\nRESULT: %s (exit %d, %s%s)\n", strings.ToUpper(resultName(code)), code, localMode, selectedNote(sel))
	return code
}

func stoppedOutcome(rep *integrity.Report, files []runner.SpecFile, code int, aborted bool, violations []string) *runner.Outcome {
	for _, f := range rep.Findings {
		if f.Kind == integrity.Violation {
			violations = append(violations, f.Rule+": "+strings.TrimPrefix(f.Path+": ", ": ")+f.Message)
		}
	}
	reason := ""
	switch {
	case code == exitInvalid:
		reason = runner.ReasonConfigurationError
	case code == exitError && aborted:
		reason = runner.ReasonAborted
	}
	return runner.NotStarted(files, reason, violations)
}

const partialResult = "partial"

func selectionKeys(sc model.Scenario, p, specID string) []string {
	keys := []string{sc.ID, specID, p}
	if sc.Case != nil {
		keys = append(keys, sc.Case.Table, sc.Case.Label(), sc.Case.Label()+"/"+sc.ID)
	}
	return keys
}

func selectScenarios(rep *integrity.Report, only []string, rerun string) ([]runner.SpecFile, *runner.Selection, error) {
	all := specFiles(rep)
	if len(only) == 0 && rerun == "" {
		return all, nil, nil
	}
	want := map[string]bool{}
	var order []string
	add := func(id string) {
		id = strings.TrimPrefix(strings.TrimSpace(id), "./")
		if id != "" && !want[id] {
			want[id] = true
			order = append(order, id)
		}
	}
	for _, id := range only {
		add(id)
	}
	named := order
	fromReport := map[string]bool{}
	if rerun != "" {
		prev, err := readReport(rerun)
		if err != nil {
			return nil, nil, fmt.Errorf("--rerun-failed: %v", err)
		}
		if len(prev.Scenarios) == 0 && len(only) == 0 {
			return nil, nil, fmt.Errorf("--rerun-failed: %s holds no scenario results, as when its run stopped before the first scenario, so there is nothing to run again; run without --rerun-failed", rerun)
		}
		n := 0
		for _, sc := range prev.Scenarios {
			if sc.Result != runner.Pass {
				if !want[strings.TrimSpace(sc.ID)] {
					fromReport[strings.TrimSpace(sc.ID)] = true
				}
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
	groups := map[string]string{}
	for _, e := range rep.Manifest.Specifications {
		groups[e.ID] = e.Group
	}
	at, groupAt := map[string]int{}, map[string]int{}
	matched := map[string]bool{}
	sel := &runner.Selection{Only: only, RerunFailed: rerun}
	var out []runner.SpecFile
	for _, f := range all {
		sel.Total += len(f.Spec.Scenarios)
		specID := rep.SpecIDs[f.Path]
		cp := *f.Spec
		cp.Scenarios = nil
		for _, sc := range f.Spec.Scenarios {
			picked := false
			for _, k := range selectionKeys(sc, f.Path, specID) {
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
		firstNamed := len(named)
		for _, sc := range cp.Scenarios {
			for _, k := range selectionKeys(sc, f.Path, specID) {
				if i := slices.Index(named, k); i >= 0 {
					firstNamed = min(firstNamed, i)
				}
			}
		}
		if g := groups[specID]; g != "" {
			if i, known := groupAt[g]; known {
				firstNamed = min(firstNamed, i)
			}
			groupAt[g] = firstNamed
		}
		at[f.Path] = firstNamed
	}
	place := func(f runner.SpecFile) int {
		if g := groups[rep.SpecIDs[f.Path]]; g != "" {
			return groupAt[g]
		}
		return at[f.Path]
	}
	slices.SortStableFunc(out, func(a, b runner.SpecFile) int { return place(a) - place(b) })
	var unknown, gone []string
	for _, id := range order {
		switch {
		case matched[id]:
		case fromReport[id]:
			gone = append(gone, id)
		default:
			unknown = append(unknown, id)
		}
	}
	var problems []string
	if len(unknown) > 0 {
		msg := fmt.Sprintf("--only names %s, but no scenario, table, table case or specification has that id or file", strings.Join(unknown, ", "))
		var known []string
		for _, f := range all {
			for _, sc := range f.Spec.Scenarios {
				known = append(known, selectionKeys(sc, f.Path, rep.SpecIDs[f.Path])...)
			}
		}
		if s := nearbyEach(unknown, known); s != "" {
			msg += "; " + s
		}
		problems = append(problems, msg)
	}
	if len(gone) > 0 {
		problems = append(problems, fmt.Sprintf("--rerun-failed %s names %s, which no listed specification holds any longer; run the whole suite, or give --only the ids to run", rerun, strings.Join(gone, ", ")))
	}
	if len(problems) > 0 {
		return nil, nil, errors.New(strings.Join(problems, "; "))
	}
	return out, sel, nil
}

func addDriverFlags(cmd *cobra.Command, inImages *bool, start *time.Duration) {
	f := cmd.Flags()
	f.BoolVar(inImages, "drivers-in-images", false, "local mode: run each repository driver's command in its image, with its folder mounted read-only, as an authoritative run does, instead of on this machine")
	f.DurationVar(start, "start-timeout", runner.DefaultStartTimeout, "how long a driver may take to answer hello each time it starts, such as while a compiled driver builds")
}
