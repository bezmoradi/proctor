package commands

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/github"
	"proctor/internal/gitrepo"
	"proctor/internal/integrity"
	"proctor/internal/model"
	"proctor/internal/parallel"
	"proctor/internal/protdiff"
	"proctor/internal/runner"
	"proctor/internal/strictyaml"
	"proctor/internal/toolpath"
)

type authOptions struct {
	c                         common
	nearest                   bool
	commit, base, prHead      string
	commitFlag                string
	report, received, repoDir string
	reportTo                  *reportTarget
	driverFolders             map[string]string
	baseDrivers               *baseDrivers
	withheld                  map[string]string
	readyTimeout              time.Duration
	startTimeout              time.Duration
	progress                  func(runner.Progress)
	progressOut               io.Writer
	progressOff               bool
	farOut                    io.Writer
	rehearse                  bool
	approved                  string
	event, brief              bool
	envVars                   []string
	instances                 int
	upTimeout, downTimeout    time.Duration
	scrub                     *runner.SharedScrub
}

const (
	authoritativeMode = "authoritative"
	rehearsalMode     = "rehearsal"
	rehearsalLabel    = "rehearsal, non-authoritative"
	rehearsalReason   = "a rehearsal runs the authoritative checks on this machine without the GitHub-only ones listed in skipped, so the result is not evidence for a commit and no verdict may accept it"
	skippedIdentity   = "MODE-03: the job's OIDC identity, and with it MODE-04, whether the workflow that ran differs from the base branch's"
	skippedCodeowners = "INT-11: GitHub's check of CODEOWNERS at the base"
)

func modeLabel(mode string) string {
	if mode == rehearsalMode {
		return rehearsalLabel
	}
	return mode
}

var digestPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

const protectedPathKey = "protected_paths:"

const (
	fromBaseNote  = "the tested commit changes this repository driver, but this run used the base commit's folder, command, image and operations; the change takes effect once merged"
	notInBaseNote = "the base commit has no repository driver of this name, so it wasn't started and every scenario that uses it is NOT_RUN (" + runner.ReasonDriverNotInBase + "); it takes effect once merged"
)

type authReport struct {
	Result           string                  `json:"result"`
	ExitCode         int                     `json:"exit_code"`
	Mode             string                  `json:"mode"`
	Aborted          bool                    `json:"aborted,omitempty"`
	Reason           string                  `json:"reason,omitempty"`
	ApprovalNeeded   string                  `json:"approval_needed,omitempty"`
	Trust            authTrust               `json:"trust"`
	Provenance       authProvenance          `json:"provenance"`
	ProtectedChanges *protdiff.Result        `json:"protected_changes"`
	Violations       []string                `json:"violations"`
	Errors           []string                `json:"errors"`
	RequiresProctor  string                  `json:"requires_proctor,omitempty"`
	Drivers          []runner.DriverInfo     `json:"drivers"`
	Target           string                  `json:"target,omitempty"`
	Readiness        string                  `json:"readiness,omitempty"`
	DirtyStart       []runner.StepResult     `json:"dirty_at_start,omitempty"`
	Fixtures         []runner.FixtureRun     `json:"fixtures,omitempty"`
	LogSecrets       *runner.LogSecrets      `json:"app_log_secrets,omitempty"`
	Unseen           []runner.Unseen         `json:"excludes_never_seen,omitempty"`
	IdentityCheck    *runner.IdentityCheck   `json:"identity_check,omitempty"`
	Summary          *runner.Summary         `json:"summary,omitempty"`
	Scenarios        []runner.ScenarioResult `json:"scenarios"`
	Tables           []runner.TableResult    `json:"tables,omitempty"`
	Received         string                  `json:"received,omitempty"`
	Instances        *instancesDoc           `json:"instances,omitempty"`

	runViolationsFrom int
	failures          map[string]bool
	approvals         int
}

func (ar *authReport) awaitApproval(head string) {
	ar.ApprovalNeeded = head
	ar.approvals++
}

func (ar *authReport) failure(msg string) {
	if ar.failures == nil {
		ar.failures = map[string]bool{}
	}
	ar.failures[msg] = true
	ar.Errors = append(ar.Errors, msg)
}

func (ar *authReport) errorLabel(e string) string {
	if ar.failures[e] {
		return "ERROR    "
	}
	return errorLabel(ar.ExitCode)
}

type authTrust struct {
	Reason           string   `json:"reason,omitempty"`
	Skipped          []string `json:"skipped,omitempty"`
	WorkflowIdentity any      `json:"workflow_identity"`
	Environment      string   `json:"environment,omitempty"`

	WorkflowChanged            any      `json:"workflow_changed"`
	CodeownersErrors           []string `json:"codeowners_errors"`
	UnownedProtectedPaths      []string `json:"unowned_protected_paths"`
	UnownedProtectedChanges    []string `json:"unowned_protected_changes"`
	RepositoryDriversFromBase  []string `json:"repository_drivers_from_base"`
	RepositoryDriversNotInBase []string `json:"repository_drivers_not_in_base"`
	CLICommands                string   `json:"cli_commands"`
	CLIFilesChanged            []string `json:"cli_files_changed"`
	ApprovedHead               *string  `json:"approved_head"`

	SuppressionsAdded []protdiff.Suppression `json:"suppressions_added"`
}

type authProvenance struct {
	Config         string                         `json:"config,omitempty"`
	Repository     string                         `json:"repository"`
	TestedCommit   string                         `json:"tested_commit"`
	Parents        []string                       `json:"parents"`
	PRHead         string                         `json:"pr_head,omitempty"`
	Base           string                         `json:"base"`
	Image          *model.BindingImage            `json:"image"`
	Images         map[string]*model.BindingImage `json:"images,omitempty"`
	Programs       map[string]*programSubject     `json:"programs,omitempty"`
	SHA256         map[string]string              `json:"sha256"`
	ProctorVersion string                         `json:"proctor_version"`
	Environment    string                         `json:"environment"`
	CIRunID        string                         `json:"ci_run_id,omitempty"`
	CIRunAttempt   string                         `json:"ci_run_attempt,omitempty"`
	RunID          string                         `json:"run_id,omitempty"`
	StartedAt      string                         `json:"started_at"`
	EndedAt        string                         `json:"ended_at"`
	Inputs         *runInputs                     `json:"inputs,omitempty"`
	Platform       platform                       `json:"platform"`
}

func runAuthoritative(ctx context.Context, o authOptions, stdout, stderr io.Writer) int {
	mode := authoritativeMode
	if o.rehearse {
		mode = rehearsalMode
	}
	if o.report == "" {
		msg := "--report is required with --authoritative (MODE-05)"
		if o.rehearse {
			msg = "--report is required with --authoritative, a rehearsal included (MODE-05)"
		}
		fmt.Fprintln(stderr, "proctor run: "+msg)
		return refusalReport("proctor run", "", mode, o.c.json, exitInvalid, msg, stdout, stderr)
	}
	fenceTools(o.c.repo)
	if _, err := toolpath.Look("git"); err != nil {
		if _, ok := errors.AsType[*toolpath.FencedError](err); ok {
			fmt.Fprintf(stderr, "proctor run: %s\n", safe(err.Error()))
			return refusalReport("proctor run", o.reportTo.path, mode, o.c.json, exitInvalid, err.Error(), stdout, stderr)
		}
	}
	repo, err := gitrepo.Open(ctx, o.c.repo)
	if err != nil {
		fmt.Fprintf(stderr, "proctor run: %s\n", safe(openRefusal(err)))
		return refusalReport("proctor run", o.reportTo.path, mode, o.c.json, openCode(err), openRefusal(err), stdout, stderr)
	}
	defer closeRepo(repo, "proctor run", stderr)
	o.repoDir = repo.Dir()
	ar := newAuthReport(mode)
	ar.Provenance.Config, ar.Provenance.Inputs = o.c.config, authoritativeInputs(o)
	violate := func(rule, format string, args ...any) {
		ar.Violations = append(ar.Violations, rule+": "+fmt.Sprintf(format, args...))
	}
	for _, m := range toolpath.Restrict(toolpath.Fence{Dir: repo.Dir(), Why: checkoutFence, Tree: true}) {
		violate(toolpath.Rule, "%s", m)
	}
	invalid := func(format string, args ...any) { ar.Errors = append(ar.Errors, fmt.Sprintf(format, args...)) }
	var event *ghEvent
	if o.event {
		ev, err := readGitHubEvent()
		if err != nil {
			invalid("%v", err)
		}
		event = ev
	}

	ar.Trust.Environment = envFromBase

	tested, err := repo.ResolveCommit(o.commit)
	if err != nil {
		violate(commitRule(err), "tested commit: %v", err)
	}
	ar.Provenance.TestedCommit = tested
	if tested != "" {
		if parents, err := repo.Parents(tested); err != nil {
			violate("INT-08", "reading the tested commit's parents: %v; check that this clone has the whole commit, and fetch it if not", err)
		} else {
			ar.Provenance.Parents = parents
		}
	}
	base, prHead := "", ""
	switch {
	case o.event && event == nil:
	case event != nil && tested != "":
		if base, prHead, err = event.commits(repo, tested, o.commitFlag); err != nil {
			var ee *eventError
			if errors.As(err, &ee) && (ee.rule == "INT-08" || ee.rule == "INT-09") {
				violate(ee.rule, "%s", ee.msg)
			} else {
				invalid("%v", err)
			}
		}
	case event != nil:
	case o.base != "" && o.prHead != "":
		invalid("give --pr-head (the tested commit is GitHub's test merge) or --base (the head is tested directly), not both")
	case o.prHead != "" && tested != "":
		if prHead, err = repo.ResolveCommit(o.prHead); err != nil {
			violate(commitRule(err), "pull request head: %v", err)
		} else if base, err = protdiff.BaseForTestMerge(repo, tested, prHead); err != nil {
			violate(commitRule(err), "%v", err)
		}
	case o.base != "" && tested != "":
		if base, err = repo.ResolveCommit(o.base); err != nil {
			violate(commitRule(err), "base: %v", err)
		} else if err = protdiff.CheckMergeBase(repo, base, tested); err != nil {
			violate(commitRule(err), "%v", err)
		}
	case o.base == "" && o.prHead == "":
		invalid("INT-09: --pr-head or --base is required in authoritative mode, so protected changes are found against the right base")
	}
	ar.Provenance.Base, ar.Provenance.PRHead = base, prHead
	approved := ""
	if o.approved != "" {
		if approved, err = repo.ResolveCommit(o.approved); err != nil {
			violate("INT-23", "--approved-head: %v", err)
		} else {
			ar.Trust.ApprovedHead = &approved
		}
	}
	head := prHead
	if head == "" {
		head = tested
	}
	if approved != "" && head != "" && approved != head {
		ar.awaitApproval(head)
		violate("INT-23", "--approved-head %s isn't the head this run tests, %s; give the head whose changes the trusted job found approved by a code owner", approved, head)
	}
	envCommit, origin := base, originBase
	if approved != "" && approved == head {
		envCommit, origin = tested, originApproved
		ar.Trust.Environment = envFromApproved
	}

	if o.nearest {
		if msg := nearestDiffers(repo, o.c.repo, o.c.config, namedCommit{"the base commit", base}, namedCommit{"the tested commit", tested}); msg != "" {
			invalid("%s", msg)
		}
	}
	var rep *integrity.Report
	if tested != "" {
		rep = integrity.CheckCommit(repo, tested, o.c.config)
		if msg := commitReportRefusal(o.reportTo, repo.Dir(), rep); msg != "" {
			fmt.Fprintln(stderr, "proctor run: "+safe(msg))
			return refusalReport("proctor run", "", mode, o.c.json, exitInvalid, msg, stdout, stderr)
		}
		for _, f := range rep.Findings {
			msg := f.Rule + ": " + strings.TrimPrefix(f.Path+": ", ": ") + f.Message
			if f.Kind == integrity.Violation {
				ar.Violations = append(ar.Violations, msg)
			} else {
				ar.Errors = append(ar.Errors, msg)
			}
		}
		if msg := rep.ProofsRefusal(); msg != "" {
			invalid("%s", msg)
		}
		ar.Provenance.SHA256 = map[string]string{}
		maps.Copy(ar.Provenance.SHA256, rep.Hashes)
		for k, v := range rep.ProtectedPathHashes {
			ar.Provenance.SHA256[protectedPathKey+k] = v
		}
	}

	if rep != nil && rep.Config != nil {
		ar.Provenance.Inputs.configured(rep.Config)
		o.withheld, o.baseDrivers = driversFromBase(repo, base, tested, rep, ar, o.c.config, violate)
		o.withheld = withOSHeld(o.withheld, rep)
	}

	var be *copiedEnv
	if base != "" {
		be = loadEnv(repo, envCommit, origin, o.c.config, violate, invalid, func() { ar.awaitApproval(head) })
	}
	if ar.Provenance.Environment == "" {
		ar.Provenance.Environment = "unnamed"
	}

	if base != "" && tested != "" && integrity.ConfigPathProblem(o.c.config) == "" {
		var missing *protdiff.MissingConfigError
		if ch, err := protdiff.ComputeCheckedHead(repo, base, tested, o.c.config); errors.As(err, &missing) {
			violate("INT-01", "%s", missing.Error())
		} else if err != nil {
			violate("INT-08", "%v; check that this clone has both commits, and fetch them if not", err)
		} else {
			ar.ProtectedChanges = ch
		}
	}
	if rep != nil && rep.Config != nil {
		gateCLI(repo, base, tested, head, approved, rep, ar, violate)
	}
	gateSuppressions(ar, head, approved, violate)

	client := github.Client(10 * time.Second)

	ident, err := (*github.Identity)(nil), github.ErrNoToken
	if ctx.Err() == nil && !o.rehearse {
		ident, err = github.FetchIdentity(ctx, client)
	}
	switch {
	case o.rehearse:
	case err != nil && ctx.Err() != nil:
	case errors.Is(err, github.ErrNoToken):
		violate("MODE-03", "the job offers no OIDC token, so the workflow that ran can't be verified; grant the job permissions: id-token: write (a pull request from a fork gets no token, so it can't give an authoritative result)")
	case err != nil:
		violate("MODE-03", "the job offers an OIDC token, but it can't be verified: %v; run in a GitHub Actions job with permissions: id-token: write", err)
	default:
		ar.Trust.WorkflowIdentity = ident
		if ar.Provenance.Repository == "" {
			ar.Provenance.Repository = ident.Repository
		} else if !strings.EqualFold(ar.Provenance.Repository, ident.Repository) {
			violate("MODE-03", "GITHUB_REPOSITORY is %s, but the OIDC token is for %s; run in a job of the repository it tests, and leave GITHUB_REPOSITORY as GitHub sets it", ar.Provenance.Repository, ident.Repository)
		}
		if tested != "" && ident.SHA != tested {
			violate("MODE-03", "the workflow ran for commit %s, but the tested commit is %s; test the commit the workflow ran for, GITHUB_SHA", ident.SHA, tested)
		}
		if event != nil && ident.EventName != event.name {
			violate("MODE-03", "the OIDC token is for a %s event, but GITHUB_EVENT_NAME, which --github-event read, is %s; leave GITHUB_EVENT_NAME as GitHub sets it", ident.EventName, event.name)
		}
		if ar.Provenance.CIRunID == "" {
			ar.Provenance.CIRunID, ar.Provenance.CIRunAttempt = ident.RunID, ident.RunAttempt
		} else if ar.Provenance.CIRunID != ident.RunID || ar.Provenance.CIRunAttempt != ident.RunAttempt {
			violate("MODE-03", "GITHUB_RUN_ID and GITHUB_RUN_ATTEMPT don't match the OIDC token; leave them as GitHub sets them")
		}
		if base != "" {
			if changed, err := workflowChanged(repo, ident, base); err != nil {
				violate("MODE-04", "the workflow that ran can't be compared with the base's: %v", err)
			} else {
				ar.Trust.WorkflowChanged = changed
			}
		}
	}

	token := os.Getenv("GITHUB_TOKEN")
	api := os.Getenv(githubAPIVar)
	if api == "" {
		api = "https://api.github.com"
	}
	switch {
	case base == "":
	case ctx.Err() != nil:
	case o.rehearse:
	case ar.Provenance.Repository == "" || token == "":
		violate("INT-11", "can't ask GitHub to check CODEOWNERS: GITHUB_REPOSITORY and GITHUB_TOKEN must be set (the job needs contents: read)")
	default:
		errs, err := github.CodeownersErrors(ctx, client, api, ar.Provenance.Repository, token, base)
		switch {
		case err == nil || ctx.Err() != nil:
		case errors.Is(err, github.ErrNotFound):
			violate("INT-11", "%s", codeownersNotFound(repo, base, ar.Provenance.Repository))
		default:
			violate("INT-11", "checking CODEOWNERS with GitHub: %v; check that the job reaches GitHub's API with a GITHUB_TOKEN that has contents: read, and run again", err)
		}
		for _, e := range errs {
			s := fmt.Sprintf("%s line %d: %s", e.Path, e.Line, e.Kind)
			ar.Trust.CodeownersErrors = append(ar.Trust.CodeownersErrors, s)
			violate("INT-11", "GitHub reports a CODEOWNERS error: %s; fix that line on the base branch, since the check reads CODEOWNERS from there", s)
		}
	}
	if base != "" && rep != nil && rep.Config != nil {
		ar.Trust.UnownedProtectedPaths = unowned(repo, base, tested, rep, violate)
	}
	if base != "" && ar.ProtectedChanges != nil {
		root := "proctor"
		if rep != nil && rep.ProtectedRoot != "" {
			root = rep.ProtectedRoot
		}
		ar.Trust.UnownedProtectedChanges = ownerlessChanges(repo, base, root, ar.ProtectedChanges, violate)
	}
	stopped := len(ar.Violations)+len(ar.Errors) > 0
	if stopped && ctx.Err() == nil && rep != nil && rep.Config != nil {
		v, e := runner.Precheck(rep.Config, runner.Options{Authoritative: true, Env: &runner.BindingEnv{}, RepoDir: repo.Dir(), Checkout: repo.Dir(), ProtectedRoot: rep.ProtectedRoot, Withheld: o.withheld})
		ar.Violations = append(ar.Violations, v...)
		ar.Errors = append(ar.Errors, e...)
	}
	code := exitOK
	switch {
	case len(ar.Violations) > 0:
		code = exitIntegrity
	case len(ar.Errors) > 0:
		code = exitInvalid
	}
	var out *runner.Outcome
	switch {
	case code != exitOK || ctx.Err() != nil:
	case be != nil:
		code, out = authEnvRun(ctx, o, ar, rep, be, repo, violate, invalid)
	default:
		ar.failure("the run has no environment to start: the base commit's environment scripts weren't read; this is a bug in Proctor, so report it with the run's report")
		code = exitError
	}
	code = ar.complete(rep, out, code, ctx.Err() != nil)

	data, err := json.MarshalIndent(ar, "", "  ")
	switch {
	case err != nil:
	case o.reportTo.path == "":
		err = fmt.Errorf("%s: %s", o.report, o.reportTo.withheld)
		o.reportTo.withheld = ""
	default:
		err = writePrivate(o.reportTo.path, append(data, '\n'))
	}
	if err != nil {
		msg := "writing the report: " + err.Error()
		fmt.Fprintf(stderr, "proctor run: %s\n", safe(msg))
		if code == exitOK {
			code = exitError
		}
		ar.ExitCode, ar.Result, ar.Reason = code, resultName(code), ""
		ar.failure(msg)
		if out != nil {
			out.ExitCode, out.Result = code, ar.Result
		}
		if data, err = json.MarshalIndent(ar, "", "  "); err != nil {
			fmt.Fprintf(stderr, "proctor run: writing the JSON output: %s\n", safe(err.Error()))
			return runner.WorseExit(code, exitError)
		}
	}
	noteUnproven(stderr, o.reportTo.path, code, false, ar.Drivers)
	if path := os.Getenv("GITHUB_STEP_SUMMARY"); path != "" && !o.rehearse {
		var summary bytes.Buffer
		writeSummary(&summary, ar, rep, o.c.config)
		if err := appendTo(path, summary.Bytes()); err != nil {
			fmt.Fprintf(stderr, "proctor run: not writing the job summary: %s\n", safe(err.Error()))
		}
	}
	if o.c.json {
		if _, err := stdout.Write(append(data, '\n')); err != nil {
			return runner.WorseExit(code, exitError)
		}
		return code
	}
	if o.brief {
		writeRunBrief(stdout, data, code)
		return code
	}
	writeAuthoritative(stdout, ar, rep, out)
	return code
}

type baseDrivers struct {
	repo   *gitrepo.Repo
	commit string
	root   string
	files  []gitrepo.Entry
	names  []string
}

func (bd *baseDrivers) folders(dir string, sizes map[string]int64, ar *authReport) (map[string]string, bool) {
	out := map[string]string{}
	ok := true
	for _, name := range bd.names {
		folder := model.DriverFolder(bd.root, name)
		var total int64
		for p, n := range sizes {
			if strings.HasPrefix(p, folder+"/") {
				total += n
			}
		}
		if total > integrity.MaxDriverFolder {
			ar.Violations = append(ar.Violations, fmt.Sprintf("INT-21: driver %q: %s at the base commit holds more than 256 MiB, the most Proctor runs from a driver's folder; on the base branch, remove what the driver doesn't need to run, such as build output and caches", name, folder))
			ok = false
		}
		out[name] = filepath.Join(dir, filepath.FromSlash(folder))
	}
	return out, ok
}

func driversFromBase(repo *gitrepo.Repo, base, tested string, rep *integrity.Report, ar *authReport, config string, violate func(rule, format string, args ...any)) (map[string]string, *baseDrivers) {
	cfg := rep.Config
	var names []string
	for _, name := range slices.Sorted(maps.Keys(cfg.Drivers)) {
		if cfg.Drivers[name].Repository() {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil, nil
	}
	var baseCfg *model.Config
	var baseTree, tree map[string]gitrepo.Entry
	if base != "" {
		cs, err := integrity.NewCommitSource(repo, base)
		if err == nil {
			baseCfg = integrity.LoadConfig(cs, config).Config
			baseTree, err = repo.Tree(base)
		}
		if err == nil {
			tree, err = repo.Tree(tested)
		}
		if err != nil {
			violate("INT-08", "reading the repository drivers of the base commit: %v; check that this clone has both commits, and fetch them if not", err)
			baseCfg = nil
		}
	}
	eff := *cfg
	eff.Drivers = maps.Clone(cfg.Drivers)
	withheld := map[string]string{}
	bd := &baseDrivers{repo: repo, commit: base, root: rep.ProtectedRoot}
	for _, name := range names {
		d := cfg.Drivers[name]
		var was model.DriverConfig
		if baseCfg != nil {
			was = baseCfg.Drivers[name]
		}
		if !was.Repository() {
			delete(eff.Drivers, name)
			withheld[name] = runner.ReasonDriverNotInBase
			ar.Trust.RepositoryDriversNotInBase = append(ar.Trust.RepositoryDriversNotInBase, name)
			continue
		}
		folder := model.DriverFolder(rep.ProtectedRoot, name)
		for _, msg := range integrity.DriverTreeProblems(baseTree, folder, "the base commit") {
			violate("INT-21", "%s: driver %q: %s", config, name, msg)
		}
		if !slices.Equal(was.Command, d.Command) || was.Image != d.Image || !maps.Equal(was.Operations, d.Operations) || folderChanged(baseTree, tree, folder+"/") {
			ar.Trust.RepositoryDriversFromBase = append(ar.Trust.RepositoryDriversFromBase, name)
		}
		d.Command, d.Image, d.Operations = was.Command, was.Image, was.Operations
		eff.Drivers[name] = d
		if was.Command == nil {
			continue
		}
		bd.names = append(bd.names, name)
		for _, p := range slices.Sorted(maps.Keys(baseTree)) {
			if e := baseTree[p]; strings.HasPrefix(p, folder+"/") && e.Regular() {
				bd.files = append(bd.files, e)
			}
		}
	}
	rep.Config = &eff
	return withheld, bd
}

func folderChanged(base, head map[string]gitrepo.Entry, prefix string) bool {
	for p, e := range head {
		if was, ok := base[p]; strings.HasPrefix(p, prefix) && (!ok || was.OID != e.OID || was.Mode != e.Mode) {
			return true
		}
	}
	for p := range base {
		if _, ok := head[p]; strings.HasPrefix(p, prefix) && !ok {
			return true
		}
	}
	return false
}

func (ar *authReport) complete(rep *integrity.Report, out *runner.Outcome, code int, aborted bool) int {
	if rep != nil && rep.Config != nil && rep.Config.Requires != nil {
		ar.RequiresProctor = rep.RequiresProctor
	}
	ar.Aborted = aborted
	if aborted && code == exitOK {
		code = exitError
	}
	ar.ExitCode, ar.Result = code, resultName(code)
	if out == nil {
		reason := ""
		switch {
		case code == exitInvalid:
			reason = runner.ReasonConfigurationError
		case code == exitError && aborted:
			reason = runner.ReasonAborted
		}
		var specs []runner.SpecFile
		if rep != nil {
			specs = specFiles(rep)
		}
		stopped := runner.NotStarted(specs, reason, nil)
		ar.Scenarios, ar.Tables, ar.Summary = stopped.Scenarios, stopped.Tables, &stopped.Summary
	}
	ar.Summary.IntegrityViolations = append([]string{}, ar.Violations...)
	if ar.ProtectedChanges != nil {
		n := ar.ProtectedChanges.Count()
		ar.Summary.ProtectedChanges = &n
	}
	ar.Provenance.EndedAt = time.Now().UTC().Format(time.RFC3339Nano)
	return code
}

func (ar *authReport) saveUnfinished(path string, stderr io.Writer, rep *integrity.Report, out *runner.Outcome, code int, aborted bool) {
	if path == "" {
		return
	}
	saved := *ar
	saved.complete(rep, out, code, aborted)
	saved.ExitCode, saved.Result = exitError, resultName(exitError)
	saved.Reason, saved.Errors = runner.ReasonUnfinished, append(slices.Clone(ar.Errors), unfinishedNote)
	writeUnfinished(path, func(w io.Writer) { writeJSON(w, stderr, "proctor run", &saved, saved.ExitCode) })
}

func newAuthReport(mode string) *authReport {
	ar := &authReport{Mode: mode, Violations: []string{}, Errors: []string{}, Drivers: []runner.DriverInfo{}, Scenarios: []runner.ScenarioResult{}}
	ar.Trust = authTrust{WorkflowIdentity: "unverified", WorkflowChanged: "unknown", CodeownersErrors: []string{}, UnownedProtectedPaths: []string{},
		RepositoryDriversFromBase: []string{}, RepositoryDriversNotInBase: []string{}, CLICommands: cliNotYet, CLIFilesChanged: []string{}}
	ar.Provenance = authProvenance{ProctorVersion: Version, Platform: thisPlatform(), Parents: []string{}, StartedAt: time.Now().UTC().Format(time.RFC3339Nano),
		CIRunID: os.Getenv("GITHUB_RUN_ID"), CIRunAttempt: os.Getenv("GITHUB_RUN_ATTEMPT"), Repository: os.Getenv("GITHUB_REPOSITORY")}
	if mode == rehearsalMode {
		ar.Trust.Reason, ar.Trust.Skipped = rehearsalReason, []string{skippedIdentity, skippedCodeowners}
		ar.Trust.WorkflowIdentity, ar.Trust.WorkflowChanged = "skipped", "skipped"
	}
	return ar
}

func authRun(ctx context.Context, o authOptions, ar *authReport, rep *integrity.Report, runs []authInstance, share sharing) (int, *runner.Outcome) {
	queue, placed := share.queue(len(runs))
	if bd := o.baseDrivers; bd != nil && len(bd.names) > 0 && o.driverFolders == nil {
		dir, err := os.MkdirTemp("", "proctor-base-drivers-")
		if err != nil {
			ar.failure("taking the repository drivers from the base commit: " + err.Error())
			return exitError, nil
		}
		defer func() { sayIfLeft(o.progressOut, "proctor run", dir, os.RemoveAll(dir)) }()
		sizes, err := exportEntries(bd.repo, bd.files, dir)
		if err != nil {
			ar.failure("taking the repository drivers from the base commit: " + err.Error())
			return exitError, nil
		}
		folders, ok := bd.folders(dir, sizes, ar)
		if !ok {
			return exitIntegrity, nil
		}
		o.driverFolders = folders
	}
	commit := ""
	if o.baseDrivers != nil {
		commit = o.baseDrivers.commit
	}
	homes := runner.NewDriverHomes(false)
	defer homes.Close()
	opt := runner.Options{ReadyTimeout: o.readyTimeout, StartTimeout: o.startTimeout, Env: runs[0].env, Authoritative: true, Homes: homes, Progress: o.progress, RepoDir: o.repoDir, DriverFolders: o.driverFolders, DriverCommit: commit, Withheld: o.withheld,
		Checkout: o.repoDir, ProtectedRoot: rep.ProtectedRoot, Instance: &runs[0].life.in, Scrub: o.scrub}
	refused := func(se *runner.SetupError) int {
		if se.ExitCode == exitIntegrity {
			ar.Violations = append(ar.Violations, se.Msgs...)
		} else {
			for _, m := range se.Msgs {
				if se.ExitCode <= exitError {
					ar.failure(m)
				} else {
					ar.Errors = append(ar.Errors, m)
				}
			}
		}
		if se.ExitCode < exitError {
			return exitError
		}
		return se.ExitCode
	}
	watch := watchCheckout(o.baseDrivers, rep.Config, ar.Provenance.TestedCommit)
	mark := len(rep.Findings)
	info, drivers, se := describeSteps(ctx, rep, runs[0].b, opt)
	if se != nil {
		return refused(se), nil
	}
	if ar.Provenance.SHA256 == nil {
		ar.Provenance.SHA256 = map[string]string{}
	}
	maps.Copy(ar.Provenance.SHA256, rep.Hashes)
	watch.mark(drivers)
	ar.Drivers = drivers
	for _, f := range rep.Findings[mark:] {
		msg := f.Rule + ": " + strings.TrimPrefix(f.Path+": ", ": ") + f.Message
		if f.Kind == integrity.Violation {
			ar.Violations = append(ar.Violations, msg)
		} else {
			ar.Errors = append(ar.Errors, msg)
		}
	}
	switch {
	case len(ar.Violations) > 0:
		return exitIntegrity, nil
	case len(ar.Errors) > 0:
		return exitInvalid, nil
	}
	opt.Described, opt.Whole = info, specFiles(rep)
	opt.RunID = runner.NewRunID()
	opt.Queue = queue
	opt.Placed, opt.Instances = placed, len(runs)
	rns := make([]*runner.Runner, len(runs))
	defer func() {
		for _, rn := range rns {
			if rn != nil {
				rn.Close()
			}
		}
	}()
	progressMu := &sync.Mutex{}
	stops := make([]func(), len(runs))
	defer func() {
		for _, stop := range stops {
			if stop != nil {
				stop()
			}
		}
	}()
	far := newTally()
	stops = append(stops, far.tell(o.farOut))
	refusals := make([]error, len(runs))
	var starting sync.WaitGroup
	var startCaught parallel.FirstPanic
	for k, r := range runs {
		iopt := opt
		iopt.Instance = &r.life.in
		iopt.Env = r.env
		if k > 0 {
			iopt.Described = nil
		}
		if len(runs) > 1 {
			iopt.Progress, stops[k] = newInstanceProgress(o.progressOut, o.progressOff, fmt.Sprintf("[instance %d] ", r.life.in.Index), progressMu)
		}
		iopt.Progress = far.following(r.life.in.Index, iopt.Progress)
		starting.Go(func() {
			defer startCaught.Catch()
			rns[k], refusals[k] = runner.New(ctx, rep.Config, queue.Files(), r.b, iopt)
		})
	}
	starting.Wait()
	startCaught.Raise()
	for _, err := range refusals {
		if err != nil {
			return refused(asSetupError(err)), nil
		}
	}
	rd, err := prepareReceived(ctx, o.received, o.repoDir, rep, opt.RunID)
	if err != nil {
		return refused(&runner.SetupError{ExitCode: pathErrorCode(err), Msgs: []string{"received transcripts: " + err.Error()}}), nil
	}
	if rd != nil {
		shared := &sharedReceived{dir: rd, sums: map[string][32]byte{}}
		for k, rn := range rns {
			rn.SetReceived(shared.writer(runs[k].life.in))
		}
	}
	parts := make([]runner.Part, len(runs))
	var wg sync.WaitGroup
	var caught parallel.FirstPanic
	for k, rn := range rns {
		wg.Go(func() {
			defer caught.Catch()
			parts[k] = runner.Part{Instance: runs[k].life.in, Outcome: rn.Run(ctx)}
			runs[k].life.run.Specifications = ranIDs(rep, rn.Ran())
			stoppedPart(&parts[k], rn)
		})
	}
	wg.Wait()
	caught.Raise()
	out := runner.Judging{RunID: opt.RunID, Queue: queue, Want: specFiles(rep), Placed: opt.Placed, Order: manifestOrder(rep), Scrub: opt.Scrub}.Combine(rns, parts)
	if rd != nil {
		if err := rd.finish(out, rep, ar.Mode, rep.Commit); err != nil {
			ar.failure("writing the received transcripts' manifest: " + err.Error())
			if out.ExitCode == exitOK {
				out.ExitCode = exitError
			}
		}
		ar.Received = out.Received
	}
	ar.runViolationsFrom = len(ar.Violations)
	ar.Violations = append(ar.Violations, out.Violations...)
	ar.Target, ar.Readiness, ar.Scenarios, ar.Tables, ar.Summary = out.Target, out.Readiness, out.Scenarios, out.Tables, &out.Summary
	ar.IdentityCheck, ar.DirtyStart, ar.LogSecrets, ar.Fixtures, ar.Unseen = out.Identity, out.DirtyStart, out.LogSecrets, out.Fixtures, out.Unseen
	ar.Provenance.RunID = out.RunID
	if out.Drivers != nil {
		ar.Drivers = runner.WithCheck(out.Drivers, drivers)
	}
	watch.look()
	watch.mark(ar.Drivers)
	return out.ExitCode, out
}

func authBinding(ar *authReport, repoDir string, rep *integrity.Report, path string, private []privatePlace, violate func(rule, format string, args ...any), invalid func(format string, args ...any)) (*model.Binding, string) {
	b := &model.Binding{}
	data, err := readBindingFile(path)
	if err != nil {
		invalid("%v", err)
		return b, ""
	}
	if err := strictyaml.Decode(data, b); err != nil {
		invalid("binding %s: %v", path, err)
		return b, ""
	}
	ar.Provenance.Environment = b.Environment
	if b.Environment == "" {
		ar.Provenance.Environment = "unnamed"
	}
	ar.Provenance.Image = b.Image
	ar.Provenance.Images = b.Images
	var jobs map[string]string
	if rep != nil {
		jobs = composeJobServices(rep.Config)
	}
	ar.Provenance.Programs = checkSubjects(b, jobs, violate)
	for _, m := range toolpath.Restrict(programFences(b)...) {
		violate(toolpath.Rule, "%s", m)
	}
	if rep != nil {
		checkCLIWrappers(repoDir, rep.Config, b, invalid)
		requireCLIWrapper(rep.Config, b, invalid)
		checkWrapperMounts(rep.Config, b, private, invalid)
		checkComposeFiles(repoDir, rep.Config, b, invalid)
	}
	return b, hexSum(data)
}

const checkoutFence = "inside the repository checkout"

func fenceTools(repoArg string) {
	var fences []toolpath.Fence
	if dir, err := physicalFolder(repoArg); err == nil {
		fences = append(fences, toolpath.Fence{Dir: dir, Why: checkoutFence, Tree: true})
		for d := dir; ; d = filepath.Dir(d) {
			if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
				fences = append(fences, toolpath.Fence{Dir: d, Why: checkoutFence, Tree: true})
				break
			}
			if filepath.Dir(d) == d {
				break
			}
		}
	}
	toolpath.Restrict(fences...)
}

func physicalFolder(dir string) (string, error) {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	return filepath.Abs(real)
}

func programFences(b *model.Binding) []toolpath.Fence {
	var out []toolpath.Fence
	for _, name := range slices.Sorted(maps.Keys(b.Programs)) {
		if pr := b.Programs[name]; pr != nil && filepath.IsAbs(pr.Path) {
			out = append(out, toolpath.Fence{Dir: filepath.Dir(filepath.Clean(pr.Path)), Why: "the folder of the binding's program " + name})
		}
	}
	return out
}

func bindingOutside(repoDir, path string, invalid func(format string, args ...any)) {
	if inside, err := within(repoDir, path); err != nil {
		invalid("binding: %v", err)
	} else if inside {
		invalid("MODE-01: the binding %s is inside the repository checkout; in authoritative mode it must come from outside it", path)
	}
}

func within(dir, path string) (bool, error) {
	d, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return false, err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return false, err
	}
	p, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return false, err
	}
	rel, err := filepath.Rel(d, p)
	if err != nil {
		return false, err
	}
	return rel == "." || !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && rel != "..", nil
}

type workflowFile struct{ repository, path, sha string }

func parseWorkflow(ref, sha string) (workflowFile, error) {
	before, _, ok := strings.Cut(ref, "@refs/")
	if !ok {
		before, _, ok = strings.CutLast(ref, "@")
	}
	if !ok {
		return workflowFile{}, fmt.Errorf("workflow ref %q has no @", ref)
	}
	parts := strings.SplitN(before, "/", 3)
	if len(parts) != 3 {
		return workflowFile{}, fmt.Errorf("workflow ref %q isn't owner/repo/path@ref", ref)
	}
	return workflowFile{repository: parts[0] + "/" + parts[1], path: parts[2], sha: sha}, nil
}

func workflowChanged(repo *gitrepo.Repo, id *github.Identity, base string) (any, error) {
	calling, err := parseWorkflow(id.WorkflowRef, id.WorkflowSHA)
	if err != nil {
		return nil, err
	}
	job, err := parseWorkflow(id.JobWorkflowRef, id.JobWorkflowSHA)
	if err != nil {
		return nil, err
	}
	baseTree, err := repo.Tree(base)
	if err != nil {
		return nil, err
	}
	elsewhere := false
	for _, f := range []workflowFile{calling, job} {
		if !strings.EqualFold(f.repository, id.Repository) {
			elsewhere = true
			continue
		}
		commit, err := repo.ResolveCommit(f.sha)
		if err != nil {
			return nil, fmt.Errorf("the workflow's commit: %v", err)
		}
		tree, err := repo.Tree(commit)
		if err != nil {
			return nil, err
		}
		ran, ok := tree[f.path]
		if !ok {
			return nil, fmt.Errorf("the workflow file %s isn't in commit %s", f.path, commit)
		}
		if was, ok := baseTree[f.path]; !ok || was.OID != ran.OID || was.Mode != ran.Mode {
			return true, nil
		}
	}
	if elsewhere {
		return "not_applicable", nil
	}
	return false, nil
}

func unowned(repo *gitrepo.Repo, base, tested string, rep *integrity.Report, violate func(rule, format string, args ...any)) []string {
	codeowners, _, err := baseCodeowners(repo, base)
	if err != nil {
		violate("INT-25", "%v", err)
		return []string{}
	}
	tree, err := repo.Tree(tested)
	if err != nil {
		violate("INT-08", "reading the tested commit's files: %v; check that this clone has the commit, and fetch it if not", err)
		return []string{}
	}
	var paths []string
	for p := range tree {
		if integrity.Protected(p, rep.ProtectedRoot, rep.Config.ProtectedPaths) {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	return codeowners.Unowned(paths, rep.Config.ProtectedOwners)
}

func changedPaths(ch *protdiff.Result) []string {
	var paths []string
	for _, f := range ch.Files {
		paths = append(paths, f.Path)
		if f.From != "" {
			paths = append(paths, f.From)
		}
	}
	sort.Strings(paths)
	return slices.Compact(paths)
}

func ownerlessChanges(repo *gitrepo.Repo, base, root string, ch *protdiff.Result, violate func(rule, format string, args ...any)) []string {
	paths := changedPaths(ch)
	codeowners, file, err := baseCodeowners(repo, base)
	if err != nil {
		violate("INT-25", "%v", err)
		return []string{}
	}
	out := codeowners.Ownerless(paths)
	if len(out) == 0 {
		return out
	}
	where := "no rule in the base commit's " + file + " gives an owner to"
	if file == "" {
		where = "the base commit has no CODEOWNERS file, so nothing gives an owner to"
	}
	violate("INT-25", "the change modifies, adds or removes %s, and %s %s, so GitHub merges such a change without a code owner's review; on the base branch first, add a CODEOWNERS rule with an owner that covers each protected file, such as /%s/, /.github/ and a line for each protected_paths entry, and run again", plural.Count(len(out), "protected file"), where, strings.Join(firstN(out, 10), ", "), root)
	return out
}

const summaryAddedLimit = 200

func changeLines(res *protdiff.Result) [][2]string {
	var out [][2]string
	for _, s := range res.Scenarios {
		out = append(out, [2]string{"SCENARIO", scenarioLine(s)})
	}
	for _, e := range res.Expectations {
		out = append(out, [2]string{"CHANGED", expectationLine(e)})
	}
	for _, m := range res.Moves {
		out = append(out, [2]string{"MOVED", moveLine(m)})
	}
	if len(out) > summaryAddedLimit {
		rest := len(out) - summaryAddedLimit
		out = append(out[:summaryAddedLimit], [2]string{"MORE", fmt.Sprintf("%d more; see protected_changes.scenarios, expectation_changes and assertion_moves in the report", rest)})
	}
	return out
}

func approvalNeeded(head string) string {
	return fmt.Sprintf("no scenario failed, since none ran: a code owner must approve head %s, and the job then runs again with --approved-head %s", head, head)
}

func outcomeHead(ar *authReport, out *runner.Outcome) string {
	switch {
	case ar.ApprovalNeeded != "":
		others := ""
		if n := len(ar.Violations) + len(ar.Errors) - ar.approvals; n > 0 {
			others = fmt.Sprintf("; %s below would stop it too, so fix that first", plural.Count(n, "other finding"))
		}
		return "APPROVAL NEEDED: " + approvalNeeded(ar.ApprovalNeeded) + others
	case ar.ExitCode == exitOK:
		return ""
	case out == nil || out.Summary.Failed+out.Summary.Errors == 0 && out.Summary.Passed == 0:
		return "NOTHING RAN: no scenario failed, since none ran; what stopped the run is below"
	case ar.Reason == runner.ReasonDownFailed:
		return "EVERY SCENARIO PASSED: only the environment's down script failed, and why is below"
	case out.Summary.Failed > 0:
		return fmt.Sprintf("SCENARIOS FAILED: %d of %s, listed below with the claim each failed first", out.Summary.Failed, plural.Count(out.Summary.Scenarios, "scenario"))
	}
	return "NO SCENARIO FAILED: something else kept the run from passing, and it is below"
}

func writeAuthoritative(w io.Writer, ar *authReport, rep *integrity.Report, out *runner.Outcome) {
	if head := outcomeHead(ar, out); head != "" {
		fmt.Fprintf(w, "%s\n\n", head)
	}
	fmt.Fprintf(w, "PROCTOR RUN  (%s)\n\n", modeLabel(ar.Mode))
	p := ar.Provenance
	switch {
	case p.Repository == "" && ar.Mode == rehearsalMode:
		fmt.Fprintf(w, "Repository:      skipped (rehearsal)\n")
	default:
		fmt.Fprintf(w, "Repository:      %s\n", safe(orDash(p.Repository)))
	}
	fmt.Fprintf(w, "Tested commit:   %s\n", safe(orDash(p.TestedCommit)))
	fmt.Fprintf(w, "Base:            %s\n", safe(orDash(p.Base)))
	if p.PRHead != "" {
		fmt.Fprintf(w, "Pull request:    %s\n", safe(p.PRHead))
	}
	if id, ok := ar.Trust.WorkflowIdentity.(*github.Identity); ok {
		fmt.Fprintf(w, "Workflow:        %s (verified)\n", safe(id.JobWorkflowRef))
	} else if ar.Mode == rehearsalMode {
		fmt.Fprintf(w, "Workflow:        skipped (rehearsal)\n")
	} else {
		fmt.Fprintf(w, "Workflow:        unverified\n")
	}
	fmt.Fprintf(w, "Workflow change: %v\n", ar.Trust.WorkflowChanged)
	if note := envNote(ar.Trust.Environment); note != "" && ar.Instances != nil {
		fmt.Fprintf(w, "Environment:     %s\n", note)
	}
	if ar.Instances != nil {
		writeInstanceLines(w, ar.Instances)
	}
	writeDrivers(w, ar.Drivers)
	for _, n := range ar.Trust.RepositoryDriversFromBase {
		fmt.Fprintf(w, "FROM BASE          driver %s: %s\n", safe(n), fromBaseNote)
	}
	for _, n := range ar.Trust.RepositoryDriversNotInBase {
		fmt.Fprintf(w, "NOT IN BASE        driver %s: %s\n", safe(n), notInBaseNote)
	}
	for _, l := range gateLines(ar) {
		fmt.Fprintf(w, "%-18s %s\n", l[0], safe(l[1]))
	}
	if ar.ProtectedChanges != nil && rep != nil {
		for _, wk := range ar.ProtectedChanges.Weakenings {
			line := fmt.Sprintf("WEAKENING          %s %s: %s", safe(wk.Kind), safe(weakeningPlace(wk, rep.ConfigPath)), safe(wk.Detail))
			if wk.AssertionsLost > 0 {
				line += " (" + plural.Count(wk.AssertionsLost, "assertion") + " lost)"
			}
			fmt.Fprintln(w, line)
			for _, ch := range wk.Changes {
				fmt.Fprintln(w, "                   "+safe(ch))
			}
		}
		for _, a := range ar.ProtectedChanges.Additions {
			fmt.Fprintf(w, "ADDITION           %s %s: %s\n", safe(a.Kind), safe(weakeningPlace(a, rep.ConfigPath)), safe(a.Detail))
		}
		for _, f := range ar.ProtectedChanges.Files {
			fmt.Fprintf(w, "APPROVAL REQUIRED  %s %s\n", safe(f.Change), safe(f.Path))
		}
		for _, l := range changeLines(ar.ProtectedChanges) {
			fmt.Fprintf(w, "%-18s %s\n", l[0], safe(l[1]))
		}
		for _, in := range ar.ProtectedChanges.Information {
			fmt.Fprintf(w, "NOTE               %s %s: %s\n", safe(in.Kind), safe(in.Place()), safe(in.Detail))
		}
	}
	if n := len(ar.Trust.UnownedProtectedPaths); n > 0 && rep != nil && rep.Config != nil && len(rep.Config.ProtectedOwners) == 0 {
		fmt.Fprintf(w, "UNOWNED            %s: %s sets no protected_owners, so none was checked against CODEOWNERS; set it to the owners who must review protected files (reported only, OD-16; the report's trust.unowned_protected_paths lists them)\n", plural.Count(n, "protected file"), safe(rep.ConfigPath))
	} else {
		for _, u := range ar.Trust.UnownedProtectedPaths {
			fmt.Fprintf(w, "UNOWNED            %s (no owner from protected_owners: give it a CODEOWNERS rule that names one; reported only, OD-16)\n", safe(u))
		}
	}
	if ar.Mode == rehearsalMode {
		for _, sk := range ar.Trust.Skipped {
			fmt.Fprintf(w, "SKIPPED            %s (rehearsal)\n", safe(sk))
		}
	}
	before := ar.Violations
	if out != nil {
		before = before[:ar.runViolationsFrom]
	}
	for _, v := range before {
		fmt.Fprintf(w, "INTEGRITY %s\n", safe(v))
	}
	for _, e := range ar.Errors {
		fmt.Fprintf(w, "%s %s\n", ar.errorLabel(e), safe(e))
	}
	if rep != nil {
		writeRequiresBlock(w, rep)
	}
	if out == nil {
		if ar.Aborted {
			fmt.Fprintln(w, abortedNote)
		}
		fmt.Fprintf(w, "\nNo scenario was run.\nRESULT: %s (exit %d, %s)\n", strings.ToUpper(ar.Result), ar.ExitCode, modeLabel(ar.Mode))
		return
	}
	fmt.Fprintln(w)
	writeRun(w, rep, out, modeLabel(ar.Mode))
}

func errorLabel(code int) string {
	if code == exitError {
		return "ERROR    "
	}
	return "INVALID  "
}

func writeSummary(w io.Writer, ar *authReport, rep *integrity.Report, config string) {
	fmt.Fprintf(w, "## Proctor: %s (exit %d)\n\n", strings.ToUpper(ar.Result), ar.ExitCode)
	if ar.Aborted {
		fmt.Fprintln(w, "**The run was interrupted** (SIGINT, SIGTERM, SIGHUP or SIGPIPE): no scenario started after it, so this result is incomplete.")
		fmt.Fprintln(w)
	}
	if ar.Reason == runner.ReasonDownFailed {
		fmt.Fprintln(w, "**Every scenario passed.** Only the environment's down script failed.")
		fmt.Fprintln(w)
	}
	if ar.ApprovalNeeded != "" {
		fmt.Fprintf(w, "**Approval needed:** %s.\n\n", md(approvalNeeded(ar.ApprovalNeeded)))
	}
	p := ar.Provenance
	fmt.Fprintf(w, "Tested commit %s, base %s", code(orDash(p.TestedCommit)), code(orDash(p.Base)))
	if p.PRHead != "" {
		fmt.Fprintf(w, ", pull request head %s", code(p.PRHead))
	}
	fmt.Fprintln(w, ".")
	fmt.Fprintln(w)
	if note := envNote(ar.Trust.Environment); note != "" && ar.Instances != nil {
		fmt.Fprintf(w, "Environment: %s.\n\n", md(note))
	}
	if ar.Instances != nil {
		for _, r := range ar.Instances.Runs {
			if r.Problem != "" {
				fmt.Fprintf(w, "- instance %d: %s\n\n", r.Index, md(r.Problem))
			}
		}
	}
	if len(ar.Drivers) > 0 {
		fmt.Fprintln(w, "| Driver | Program | Version | Origin | Proofs |\n|---|---|---|---|---|")
		for _, d := range ar.Drivers {
			var proofs []string
			for _, p := range d.Proofs {
				proofs = append(proofs, p.Name+": "+p.Status)
			}
			fmt.Fprintf(w, "| %s | %s | %s | %s | %s |\n", md(d.Name), code(programOf(d)), md(orDash(d.Version)), md(d.Origin), md(orDash(strings.Join(proofs, ", "))))
		}
		fmt.Fprintln(w)
	}
	for _, n := range ar.Trust.RepositoryDriversFromBase {
		fmt.Fprintf(w, "- driver %s: %s\n", code(n), md(fromBaseNote))
	}
	for _, n := range ar.Trust.RepositoryDriversNotInBase {
		fmt.Fprintf(w, "- driver %s: %s\n", code(n), md(notInBaseNote))
	}
	gates := gateLines(ar)
	for _, l := range gates {
		fmt.Fprintf(w, "- %s: %s\n", strings.ToLower(l[0]), md(l[1]))
	}
	if len(ar.Trust.RepositoryDriversFromBase)+len(ar.Trust.RepositoryDriversNotInBase)+len(gates) > 0 {
		fmt.Fprintln(w)
	}
	if ar.Trust.WorkflowChanged == true {
		fmt.Fprintln(w, "**This result is not authoritative until the workflow change is approved.** The workflow that ran differs from the base branch's.")
		fmt.Fprintln(w)
	}
	if _, ok := ar.Trust.WorkflowIdentity.(*github.Identity); !ok {
		fmt.Fprintln(w, "Workflow identity: unverified (the job didn't grant `id-token: write`).")
		fmt.Fprintln(w)
	}
	if ar.ProtectedChanges != nil && len(ar.ProtectedChanges.Files)+len(ar.ProtectedChanges.Weakenings) > 0 {
		switch {
		case len(ar.ProtectedChanges.Files) > 0:
			fmt.Fprintln(w, "### Protected changes: approval required")
		case len(ar.ProtectedChanges.Suppressions()) > 0:
			fmt.Fprintln(w, "### Suppressions in application code: approval required")
		default:
			fmt.Fprintln(w, "### Weakenings outside the protected files: read each one")
		}
		fmt.Fprintln(w)
		for _, wk := range ar.ProtectedChanges.Weakenings {
			fmt.Fprintf(w, "- weakening in %s: %s\n", md(weakeningPlace(wk, config)), md(wk.Detail))
			for _, ch := range wk.Changes {
				fmt.Fprintf(w, "  - %s\n", md(ch))
			}
		}
		for _, a := range ar.ProtectedChanges.Additions {
			fmt.Fprintf(w, "- addition in %s: %s\n", md(weakeningPlace(a, config)), md(a.Detail))
		}
		for _, f := range ar.ProtectedChanges.Files {
			fmt.Fprintf(w, "- %s %s\n", md(f.Change), code(f.Path))
		}
		for _, d := range ar.ProtectedChanges.Drivers {
			fmt.Fprintf(w, "- %s %s: %s\n", md(d.Kind), code(d.Driver), md(d.Detail))
		}
		fmt.Fprintln(w)
		if lines := changeLines(ar.ProtectedChanges); len(lines) > 0 {
			fmt.Fprintln(w, "### Changed scenarios, actions and expectations: read each one")
			fmt.Fprintln(w)
			for _, l := range lines {
				fmt.Fprintf(w, "- %s %s\n", strings.ToLower(l[0]), md(l[1]))
			}
			fmt.Fprintln(w)
		}
		if added := ar.ProtectedChanges.Added; len(added) > 0 {
			fmt.Fprintln(w, "### Added steps: read what each one asserts")
			fmt.Fprintln(w)
			for i, a := range added {
				if i == summaryAddedLimit {
					fmt.Fprintf(w, "- and %d more; see `protected_changes.added_steps` in the report\n", len(added)-i)
					break
				}
				fmt.Fprintf(w, "- %s\n", md(addedLine(a)))
			}
			fmt.Fprintln(w)
		}
	}
	if ar.ProtectedChanges != nil && len(ar.ProtectedChanges.Information) > 0 {
		fmt.Fprintln(w, "### Information: not weakenings")
		fmt.Fprintln(w)
		for _, in := range ar.ProtectedChanges.Information {
			fmt.Fprintf(w, "- %s %s: %s\n", md(in.Kind), code(in.Place()), md(in.Detail))
		}
		fmt.Fprintln(w)
	}
	for _, v := range ar.Violations {
		fmt.Fprintf(w, "- integrity violation: %s\n", md(v))
	}
	for _, e := range ar.Errors {
		fmt.Fprintf(w, "- %s: %s\n", strings.ToLower(strings.TrimSpace(ar.errorLabel(e))), md(e))
	}
	if rep != nil {
		var b strings.Builder
		writeRequiresBlock(&b, rep)
		if text := strings.TrimSpace(b.String()); text != "" {
			fence := strings.Repeat("`", max(3, longestRun(text, '`')+1))
			fmt.Fprintf(w, "\n%s\n%s\n%s\n\n", fence, text, fence)
		}
	}
	if ic := ar.IdentityCheck; ic != nil && (ic.Result == runner.Fail || ic.Result == runner.Error) {
		for _, e := range ic.Identities {
			if e.Result == runner.Fail || e.Result == runner.Error {
				fmt.Fprintf(w, "- identity check %s: %s: %s\n", md(string(e.Result)), code(e.Identity), md(e.Message))
			}
		}
	}
	if ar.Summary != nil {
		for _, text := range passesWithHelpText(ar.Summary.PassesWithHelp) {
			fmt.Fprintf(w, "\n%s (information only).\n", md(text))
		}
	}
	if len(ar.Scenarios) > 0 {
		fmt.Fprintln(w, "\n| Scenario | Result |\n|---|---|")
		for _, s := range ar.Scenarios {
			fmt.Fprintf(w, "| %s | %s |\n", md(s.ID), md(string(s.Result)))
		}
	}
}

func longestRun(s string, c rune) int {
	most, n := 0, 0
	for _, r := range s {
		if r != c {
			n = 0
			continue
		}
		n++
		most = max(most, n)
	}
	return most
}

var imageName = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,62}$`)

type programSubject struct {
	Path          string `json:"path"`
	BuiltSHA256   string `json:"built_sha256"`
	RunningSHA256 string `json:"running_sha256,omitempty"`
}

var hexDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)

func checkSubjects(b *model.Binding, jobs map[string]string, violate func(rule, format string, args ...any)) map[string]*programSubject {
	for _, svc := range slices.Sorted(maps.Keys(jobs)) {
		if im := b.Images[svc]; im == nil || im.BuiltDigest == "" {
			violate("REP-11", "the compose driver %s runs jobs of the service %s, so the binding must pin its image as images.%s.built_digest, the image ID the build job built; the driver then runs only that image", jobs[svc], svc, svc)
		}
	}
	if b.Image == nil && len(b.Images) == 0 && len(b.Programs) == 0 {
		if len(jobs) == 0 {
			violate("REP-11", "the binding names nothing the run tests: give image.built_digest and image.running_digest, images.<service>.built_digest and running_digest for each image the environment runs, or programs.<name>.path and built_sha256 for each program built from the tested commit that the cli commands run")
		}
		return nil
	}
	checkImages(b, jobs, violate)
	return checkPrograms(b.Programs, violate)
}

func checkPrograms(programs map[string]*model.BindingProgram, violate func(rule, format string, args ...any)) map[string]*programSubject {
	if len(programs) == 0 {
		return nil
	}
	out := map[string]*programSubject{}
	for _, name := range slices.Sorted(maps.Keys(programs)) {
		key, pr := "programs."+name, programs[name]
		switch {
		case !imageName.MatchString(name):
			violate("REP-11", "programs: %q isn't a program name (lower-case letters, digits, '.', '_' and '-', at most 63)", name)
			continue
		case pr == nil || pr.Path == "" || pr.BuiltSHA256 == "":
			violate("REP-11", "the binding must give %s.path and %s.built_sha256", key, key)
			continue
		case !filepath.IsAbs(pr.Path):
			violate("REP-11", "%s.path %s must be an absolute path", key, pr.Path)
			continue
		case !hexDigest.MatchString(pr.BuiltSHA256):
			violate("REP-11", "%s.built_sha256 must be 64 lowercase hex digits, as sha256sum prints them", key)
			continue
		}
		sub := &programSubject{Path: pr.Path, BuiltSHA256: pr.BuiltSHA256}
		out[name] = sub
		sum, err := fileSHA256(pr.Path)
		if err != nil {
			violate("REP-11", "%s: can't read the program %s: %v; give the path of the program the build job built", key, pr.Path, err)
			continue
		}
		sub.RunningSHA256 = sum
		if sum != pr.BuiltSHA256 {
			violate("REP-11", "%s: the program at %s has sha256 %s, not the built program's %s; point path at the program the build job built, and give its SHA-256 as built_sha256", key, pr.Path, sum, pr.BuiltSHA256)
		}
	}
	return out
}

func checkCLIWrappers(dir string, cfg *model.Config, b *model.Binding, invalid func(format string, args ...any)) {
	if cfg == nil {
		return
	}
	for _, name := range slices.Sorted(maps.Keys(cfg.Drivers)) {
		d := cfg.Drivers[name]
		if d.Repository() || (d.Official != "cli" && d.Official != "desktop") {
			continue
		}
		list, _ := b.Drivers[name]["wrapper"].([]any)
		if len(list) == 0 {
			continue
		}
		p, _ := list[0].(string)
		if !filepath.IsAbs(p) {
			continue
		}
		if inside, err := within(dir, p); err == nil && inside {
			what := "how its commands run"
			if d.Official == "desktop" {
				what = "how the driver reaches the desktop"
			}
			invalid("MODE-01: the binding's drivers.%s.wrapper %s is inside the repository checkout; in authoritative mode it must come from outside it, as the binding does, so the tested commit can't change %s", name, p, what)
		}
	}
}

func fileSHA256(p string) (string, error) {
	fi, err := os.Lstat(p)
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() {
		return "", fmt.Errorf("it is a %s, not a regular file", describeMode(fi.Mode()))
	}
	f, err := os.OpenFile(p, os.O_RDONLY|noFollow|nonBlock, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !os.SameFile(fi, st) {
		return "", errors.New("it changed while being opened")
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func codeownersNotFound(repo *gitrepo.Repo, base, repository string) string {
	held := ""
	tree, err := repo.Tree(base)
	for _, p := range integrity.CodeownersPaths {
		if e, ok := tree[p]; ok && e.Regular() {
			held = p
			break
		}
	}
	switch {
	case err == nil && held == "":
		return fmt.Sprintf("the base commit %s has no CODEOWNERS file (.github/CODEOWNERS, CODEOWNERS or docs/CODEOWNERS), and GitHub's CODEOWNERS check answered HTTP 404, so no code owner's review guards the protected files; this check reads CODEOWNERS from the base, so the pull request that adds it can't pass: merge CODEOWNERS into the target branch first, in a pull request of its own, then run this one again", base)
	case err == nil:
		return fmt.Sprintf("GitHub's CODEOWNERS check answered HTTP 404 for %s at the base commit %s, which holds %s, so GitHub can't see that repository or that commit: give the job permissions: contents: read, and check that GITHUB_REPOSITORY names the repository the commit was pushed to", repository, base, held)
	default:
		return fmt.Sprintf("GitHub's CODEOWNERS check answered HTTP 404 for %s at the base commit %s: the base has no CODEOWNERS file, GITHUB_TOKEN can't read the repository (the job needs contents: read), or GitHub doesn't have that commit. Without CODEOWNERS on the base, merge it into the target branch first, in a pull request of its own, since this check reads it from the base", repository, base)
	}
}

func checkImages(b *model.Binding, jobs map[string]string, violate func(rule, format string, args ...any)) {
	check := func(key string, im *model.BindingImage) {
		switch {
		case im != nil && im.RunBy != "" && im.BuiltDigest == "":
		case im != nil && im.RunBy != "" && !digestPattern.MatchString(im.BuiltDigest):
			violate("REP-11", "%s.built_digest must be sha256: followed by 64 lowercase hex digits", key)
		case im != nil && im.RunBy != "" && im.RunningDigest != "" && im.RunningDigest != im.BuiltDigest:
			violate("REP-11", "%s: the running container was started from %s, not from the built image %s; start it from the built image", key, im.RunningDigest, im.BuiltDigest)
		case im != nil && im.RunBy != "":
		case im == nil || im.BuiltDigest == "" || im.RunningDigest == "":
			violate("REP-11", "the binding must give %s.built_digest and %s.running_digest", key, key)
		case !digestPattern.MatchString(im.BuiltDigest) || !digestPattern.MatchString(im.RunningDigest):
			violate("REP-11", "%s digests must be sha256: followed by 64 lowercase hex digits", key)
		case im.BuiltDigest != im.RunningDigest && key == "image":
			violate("REP-11", "the running application was started from %s, not from the built image %s; start it from the built image", im.RunningDigest, im.BuiltDigest)
		case im.BuiltDigest != im.RunningDigest:
			violate("REP-11", "%s: the running container was started from %s, not from the built image %s; start it from the built image", key, im.RunningDigest, im.BuiltDigest)
		}
	}
	if b.Image != nil {
		check("image", b.Image)
	}
	names := make([]string, 0, len(b.Images))
	for name := range b.Images {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if !imageName.MatchString(name) {
			violate("REP-11", "images: %q isn't a service name (lower-case letters, digits, '.', '_' and '-', at most 63)", name)
			continue
		}
		if driver, ok := jobs[name]; ok && b.Images[name] != nil {
			b.Images[name].RunBy = driver
		}
		check("images."+name, b.Images[name])
	}
}
