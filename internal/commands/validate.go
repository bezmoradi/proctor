package commands

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"runtime"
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
)

type validateOptions struct {
	common
	commit       string
	instance     int
	inImages     bool
	startTimeout time.Duration
	only         []string
	set          func(name string) bool
}

func newValidateCmd(stdout, stderr io.Writer) *cobra.Command {
	var o validateOptions
	cmd := &cobra.Command{
		Use:   "validate",
		Short: "Check the configuration, manifest and specifications without the application",
		Long: `Checks the configuration, manifest and specifications, with each driver's own checks, without
contacting the application.`,
		Example: `  proctor validate
  proctor validate --only USR-001,proctor/specs/orders.yaml
  proctor validate --reuse-instance 1
  proctor validate --commit HEAD~1 --json`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			o.set = cmd.Flags().Changed
			return exitWith(validate(o, stdout, stderr))
		},
	}
	addCommon(cmd, &o.common)
	cmd.Flags().StringVar(&o.commit, "commit", "", "read files from this commit instead of the working tree")
	cmd.Flags().IntVar(&o.instance, "reuse-instance", 0, "start the drivers with the binding and PROCTOR_ENV_FILE of instance N, which proctor env up left up, and that instance's ${instance.*} values, as run --reuse-instance does before it sends anything, without contacting the application")
	cmd.Flags().StringSliceVar(&o.only, onlyFlag, nil, "let the drivers check only the steps of these scenarios, tables, table cases, or whole specifications by id or file, as run --only takes them (comma-separated or repeated); everything that needs no driver is checked for the whole suite, and the result is reported as partial")
	addDriverFlags(cmd, &o.inImages, &o.startTimeout)
	return cmd
}

func validate(o validateOptions, stdout, stderr io.Writer) int {
	c, commit := o.common, o.commit
	refuse := func(msg string) int {
		return refuseCommand(stdout, stderr, "proctor validate", c.json, exitInvalid, msg)
	}
	if o.set("reuse-instance") {
		if commit != "" {
			return refuse("--reuse-instance starts the drivers with the binding and PROCTOR_ENV_FILE that instance's up script wrote, on the working tree, so it doesn't go with --commit (" + keptRule + ")")
		}
		if msg := instanceFlagRefusal("reuse-instance", o.instance); msg != "" {
			return refuse(msg)
		}
	}
	repoDir, inGit := "", true
	interrupted := func(err error) int {
		return refuseCommand(stdout, stderr, "proctor validate", c.json, exitError, interruptError(err).Error())
	}
	ctx, stop := interruptContext(stdout, stderr)
	defer stop()
	repo, err := gitrepo.Open(ctx, c.repo)
	if ctx.Err() != nil {
		return interrupted(err)
	}
	if err != nil {
		var plain *gitrepo.NotRepositoryError
		switch {
		case !errors.As(err, &plain):
			return refuse("-r: " + err.Error())
		case commit != "":
			return refuse("-r: " + err.Error() + "; --commit reads Git, so give -r a folder inside a Git repository, or leave --commit out to read the folder as it is")
		}
		repoDir, inGit = plain.Dir, false
	} else {
		defer closeRepo(repo, "proctor validate", stderr)
		repoDir = repo.Dir()
	}
	var r *integrity.Report
	var src integrity.Source
	var commitErr error
	if err := untilInterrupted(ctx, repo, func() { r, src, commitErr = loadChecked(repo, repoDir, c.config, commit) }); err != nil {
		return interrupted(err)
	}
	if commitErr != nil {
		return refuse("--commit: " + commitErr.Error())
	}
	dc := &driverCheck{outsideGit: !inGit}
	if len(o.only) > 0 && r.Config != nil && r.Manifest != nil {
		sel, err := narrow(r, o.only)
		if err != nil && r.ExitCode() == exitOK {
			return refuse(err.Error())
		}
		if err != nil {
			why := err.Error()
			if r.Incomplete() {
				why += "; a file with a mistake above may hold it"
			}
			r.AddInvalid("", "", why)
		}
		dc.selection = sel
	}
	var steps map[model.StepRef]model.StepInfo
	if r.Config != nil {
		opt := runner.Options{RepoDir: repoDir, ProtectedRoot: r.ProtectedRoot, InImages: o.inImages, Homes: runner.NewDriverHomes(true), StartTimeout: o.startTimeout}
		var b *model.Binding
		var bound *runner.SetupError
		if o.set("reuse-instance") && r.Config.Environment != nil {
			var in *model.Instance
			in, opt.Env, bound = keptInstance(ctx, r, repoDir, o.instance)
			if bound == nil {
				b, bound = validateBinding(r, in.Text(model.InstanceBinding), opt.Env)
				opt.Checkout, opt.Instance = repoDir, in
			}
		}
		if b != nil || !o.set("reuse-instance") {
			steps, dc.drivers, dc.setup = describeSteps(ctx, r, b, opt)
			if dc.setup == nil {
				dc.drivers = runner.WithCheck(dc.drivers, checkSamples(ctx, r, src, b, opt))
			}
		}
		dc.setup = joinSetup(bound, dc.setup)
	}
	code := r.ExitCode()
	if dc.setup != nil && dc.setup.ExitCode > code {
		code = dc.setup.ExitCode
	}
	if n, ok := r.Need(); ok {
		r.LowestRelease = n.Lowest.String()
	}
	if code == exitOK {
		dc.osNote = otherSystemsNote(r)
		var notesErr error
		if err := untilInterrupted(ctx, repo, func() { dc.notes, notesErr = validateNotes(r, steps, repo, inGit, r.Commit) }); err != nil {
			return interrupted(err)
		}
		if notesErr != nil {
			return refuse(notesErr.Error())
		}
	}
	if v, missing := r.MissingRequires(); missing && code == exitOK && dc.selection == nil {
		dc.requiresNote = true
		r.RequiresProctor = v
	}
	result := resultName(code)
	if code == exitOK && dc.selection != nil {
		result = partialResult
	}
	return write(stdout, stderr, c.json, "VALIDATE", r, dc, code, result)
}

func narrow(r *integrity.Report, only []string) (*runner.Selection, error) {
	files, sel, err := selectScenarios(r, only, "")
	if err != nil {
		return nil, err
	}
	type part struct{ path, scenario, table string }
	picked := map[part]bool{}
	for _, f := range files {
		for _, sc := range f.Spec.Scenarios {
			picked[part{path: f.Path, scenario: sc.ID}] = true
			if sc.Case != nil {
				picked[part{path: f.Path, table: sc.Case.GroupKey}] = true
			}
		}
	}
	sel.Selected = r.Narrow(func(p string, sc *model.Scenario) bool {
		return picked[part{path: p, scenario: sc.ID}] || sc.Case != nil && picked[part{path: p, table: sc.Case.GroupKey}]
	})
	return sel, nil
}

func loadChecked(repo *gitrepo.Repo, repoDir, config, commit string) (*integrity.Report, integrity.Source, error) {
	var src integrity.Source = integrity.WorkTreeSource{Root: repoDir}
	var cs *integrity.CommitSource
	if commit != "" {
		var err error
		if cs, err = integrity.NewCommitSource(repo, commit); err != nil {
			return nil, nil, err
		}
		src = cs
	}
	r := integrity.LoadWithProofsAlone(src, config)
	switch {
	case cs != nil:
		r.Commit = cs.OID()
		r.CheckCommitTree(repo, cs)
	case repo != nil:
		r.CheckWorkTree(repo)
	default:
		r.CheckFolder(repoDir)
	}
	if repo != nil {
		r.CheckDriverFolders(repoDir)
	}
	if r.ListsMutants() {
		if repo != nil {
			checkMutation(r, repo, src, true)
		} else {
			r.CheckMutantFiles(src, untrackable, true)
		}
	}
	if len(r.CLIProgramPaths()) > 0 {
		r.CheckCLIPrograms(programState(r, repo, repoDir, cs))
	}
	return r, src, nil
}

func otherSystemsNote(r *integrity.Report) string {
	n, systems := 0, map[string]bool{}
	for _, sf := range r.Specs {
		for i := range sf.Spec.Scenarios {
			sc := &sf.Spec.Scenarios[i]
			if sc.RunsOn(runtime.GOOS) {
				continue
			}
			list, err := model.OSValues(&sc.OS)
			if err != nil {
				continue
			}
			n++
			for _, system := range list {
				systems[system] = true
			}
		}
	}
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("%s %s only on %s (os), and this system is %s, so a run here leaves %s NOT_RUN: a local run can still exit 0, but an authoritative run on %s exits 2. Run it on a system every scenario lists, or keep the scenarios of each system in a suite of their own.",
		plural.Count(n, "scenario"), plural.Word(n, "runs", "run"), strings.Join(slices.Sorted(maps.Keys(systems)), " and "), runtime.GOOS, plural.Word(n, "it", "them"), runtime.GOOS)
}

func validateBinding(r *integrity.Report, p string, env *runner.BindingEnv) (*model.Binding, *runner.SetupError) {
	b, err := readBinding(p)
	if err != nil {
		return nil, &runner.SetupError{ExitCode: exitInvalid, Msgs: []string{err.Error()}}
	}
	return b, runner.CheckCredentials(r.Config, b, env)
}

func joinSetup(a, b *runner.SetupError) *runner.SetupError {
	switch {
	case a == nil:
		return b
	case b == nil:
		return a
	}
	return &runner.SetupError{ExitCode: runner.WorseExit(a.ExitCode, b.ExitCode), Msgs: append(append([]string(nil), a.Msgs...), b.Msgs...)}
}

func programState(r *integrity.Report, repo *gitrepo.Repo, repoDir string, cs *integrity.CommitSource) func(string) (integrity.FileState, error) {
	if cs != nil {
		return cs.FileState
	}
	listed := map[string]bool{}
	if repo == nil {
		for _, p := range r.CLIProgramPaths() {
			listed[p] = true
		}
		return integrity.WorkTreeState(repoDir, listed)
	}
	files, err := repo.WorkingPaths()
	if err != nil {
		return func(string) (integrity.FileState, error) { return integrity.FileState{}, err }
	}
	for _, f := range files {
		listed[f] = true
	}
	return integrity.WorkTreeState(repoDir, listed)
}

var errNoGit = errors.New("not a Git repository, so Proctor can't tell whether Git tracks this file or ignores it; validate the mutation settings in a Git repository")

func untrackable(string) (integrity.FileState, error) {
	return integrity.FileState{}, errNoGit
}

func checkMutation(r *integrity.Report, repo *gitrepo.Repo, src integrity.Source, lines bool) {
	if cs, ok := src.(*integrity.CommitSource); ok {
		r.CheckMutantFiles(src, cs.FileState, lines)
		return
	}
	files, err := repo.WorkingPaths()
	if err != nil {
		r.CheckMutantFiles(src, func(string) (integrity.FileState, error) { return integrity.FileState{}, err }, lines)
		return
	}
	listed := map[string]bool{}
	for _, f := range files {
		listed[f] = true
	}
	r.CheckMutantFiles(src, integrity.WorkTreeState(repo.Dir(), listed), lines)
}

func keptInstance(ctx context.Context, r *integrity.Report, repoDir string, n int) (*model.Instance, *runner.BindingEnv, *runner.SetupError) {
	refuse := func(code int, msg string) (*model.Instance, *runner.BindingEnv, *runner.SetupError) {
		return nil, nil, &runner.SetupError{ExitCode: code, Msgs: []string{msg}}
	}
	if err := lifecycle.Supported(); err != nil {
		return refuse(exitInvalid, err.Error())
	}
	place, what, err := openEnvPlace(ctx, r.Config.InstancePrefix(), repoDir)
	if err != nil {
		return refuse(pathErrorCode(err), what+err.Error())
	}
	if !keptAt(place.base)(n) {
		return refuse(exitInvalid, notKept(n))
	}
	l := place.life(localScripts(r, repoDir), n, 1, &instanceRun{})
	written, err := lifecycle.ReadEnvFile(l.envFile)
	if err != nil {
		return refuse(exitError, fmt.Sprintf("PROCTOR_ENV_FILE of instance %d, as its up script left it: %v", n, err))
	}
	in := l.in
	return &in, &runner.BindingEnv{Written: written}, nil
}
