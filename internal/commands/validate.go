package commands

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"time"

	"github.com/spf13/cobra"

	"proctor/internal/gitrepo"
	"proctor/internal/integrity"
	"proctor/internal/lifecycle"
	"proctor/internal/model"
	"proctor/internal/mutate"
	"proctor/internal/runner"
)

type validateOptions struct {
	common
	commit       string
	binding      string
	envFile      string
	instance     int
	inImages     bool
	startTimeout time.Duration
	set          func(name string) bool
}

func newValidateCmd(stdout, stderr io.Writer) *cobra.Command {
	var o validateOptions
	cmd := &cobra.Command{
		Use:   "validate",
		Short: "Check the configuration, manifest and specifications, with each driver's own checks, without contacting the application",
		Example: `  proctor validate
  proctor validate --binding proctor/environments/local.yaml
  proctor validate --instance 1
  proctor validate --commit HEAD~1 --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			o.set = cmd.Flags().Changed
			return exitWith(validate(o, stdout, stderr))
		},
	}
	addCommon(cmd, &o.common)
	cmd.Flags().StringVar(&o.commit, "commit", "", "read files from this commit instead of the working tree")
	cmd.Flags().StringVar(&o.binding, "binding", "", "also start the drivers with this binding, as run does before it sends anything, without contacting the application; ready checks and proofs, such as a read-only database role's (DB-04), run only at run")
	cmd.Flags().StringVar(&o.envFile, "env-file", "", "with --binding: a file of NAME=value lines where every variable the binding names is looked up before Proctor's own environment, as run --env-file reads it")
	cmd.Flags().IntVar(&o.instance, "instance", 0, "with environment: start the drivers with the binding and PROCTOR_ENV_FILE of instance N, which proctor env up left up, and that instance's ${instance.*} values, as run --instance does before it sends anything, without contacting the application")
	addDriverFlags(cmd, &o.inImages, &o.startTimeout)
	return cmd
}

func validate(o validateOptions, stdout, stderr io.Writer) int {
	c, commit := o.common, o.commit
	if commit != "" && o.binding != "" {
		fmt.Fprintln(stderr, "proctor validate: --binding starts the drivers on the working tree, as a local run would, so it doesn't go with --commit")
		return exitInvalid
	}
	if o.set("instance") {
		if commit != "" || o.binding != "" || o.envFile != "" {
			fmt.Fprintf(stderr, "proctor validate: --instance starts the drivers with the binding and PROCTOR_ENV_FILE that instance's up script wrote, on the working tree, so it doesn't go with --commit, --binding or --env-file (%s)\n", keptRule)
			return exitInvalid
		}
		if msg := instanceFlagRefusal(o.instance); msg != "" {
			fmt.Fprintln(stderr, "proctor validate: "+msg)
			return exitInvalid
		}
	}
	if o.envFile != "" && o.binding == "" {
		fmt.Fprintln(stderr, "proctor validate: --env-file goes with --binding: it gives the variables the binding names, and without --binding no driver is started with them")
		return exitInvalid
	}
	repoDir, inGit := "", true
	repo, err := gitrepo.Open(c.repo)
	if err != nil {
		var plain *gitrepo.NotRepositoryError
		if commit != "" || !errors.As(err, &plain) {
			fmt.Fprintf(stderr, "proctor: %s\n", safe(err.Error()))
			return exitInvalid
		}
		repoDir, inGit = plain.Dir, false
	} else {
		repoDir = repo.Dir()
	}
	var src integrity.Source = integrity.WorkTreeSource{Root: repoDir}
	var cs *integrity.CommitSource
	if commit != "" {
		cs, err = integrity.NewCommitSource(repo, commit)
		if err != nil {
			fmt.Fprintf(stderr, "proctor: %s\n", safe(err.Error()))
			return exitInvalid
		}
		src = cs
	}
	r := integrity.Load(src, c.config)
	if cs != nil {
		r.Commit = cs.OID()
	}
	if o.binding != "" {
		if n, ok := instanceBinding(o.binding, r); ok {
			fmt.Fprintln(stderr, "proctor validate: "+safe(instanceBindingRefusal("validate", o.binding, n)))
			return exitInvalid
		}
	}
	switch {
	case cs != nil:
		r.CheckCommitTree(repo, cs)
	case inGit:
		r.CheckWorkTree(repo)
	default:
		r.CheckFolder(repoDir)
	}
	if inGit {
		r.CheckDriverFolders(repo.Dir())
	}
	if r.Config != nil && r.Config.Mutation != nil {
		if inGit {
			checkMutation(r, repoDir, src, true)
		} else {
			r.CheckMutantFiles(repoDir, src, untrackable, true)
		}
	}
	if len(r.CLIProgramPaths()) > 0 {
		r.CheckCLIPrograms(programState(r, repoDir, cs, inGit))
	}
	dc := &driverCheck{outsideGit: !inGit}
	if r.Config != nil {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		opt := runner.Options{RepoDir: repoDir, ProtectedRoot: r.ProtectedRoot, InImages: o.inImages, Homes: runner.NewDriverHomes(true), StartTimeout: o.startTimeout}
		var b *model.Binding
		var bound *runner.SetupError
		switch {
		case o.set("instance"):
			var in *model.Instance
			var lookup func(string) (string, bool)
			in, lookup, bound = keptInstance(r, repoDir, o.instance)
			if bound == nil {
				b, bound = validateBinding(r, in.Text(r.Config.Environment.BindingTemplate()), lookup)
				opt.Checkout, opt.LookupEnv, opt.Instance = repoDir, lookup, in
			}
		case o.binding != "":
			lookup, err := envFileLookup(o.envFile)
			if err != nil {
				bound = &runner.SetupError{ExitCode: exitInvalid, Msgs: []string{err.Error()}}
			} else {
				b, bound = validateBinding(r, o.binding, lookup)
				opt.Checkout, opt.ProtectedRoot, opt.LookupEnv = repoDir, r.ProtectedRoot, lookup
			}
		}
		if b != nil || (o.binding == "" && !o.set("instance")) {
			_, dc.drivers, dc.setup = describeSteps(ctx, r, b, opt)
		}
		dc.setup = joinSetup(bound, dc.setup)
	}
	code := r.ExitCode()
	if dc.setup != nil && dc.setup.ExitCode > code {
		code = dc.setup.ExitCode
	}
	if features, missing := r.MissingRequires(); missing && code == exitOK {
		dc.requiresNote = true
		r.RequiresFeatures = features
	}
	return write(stdout, c.json, "VALIDATE", r, dc, code, resultName(code))
}

func validateBinding(r *integrity.Report, p string, lookup func(string) (string, bool)) (*model.Binding, *runner.SetupError) {
	b, err := readBinding(p)
	if err != nil {
		return nil, &runner.SetupError{ExitCode: exitInvalid, Msgs: []string{err.Error()}}
	}
	return b, runner.CheckCredentials(r.Config, b, lookup)
}

func joinSetup(a, b *runner.SetupError) *runner.SetupError {
	switch {
	case a == nil:
		return b
	case b == nil:
		return a
	}
	return &runner.SetupError{ExitCode: max(a.ExitCode, b.ExitCode), Msgs: append(append([]string(nil), a.Msgs...), b.Msgs...)}
}

func programState(r *integrity.Report, repoDir string, cs *integrity.CommitSource, inGit bool) func(string) (integrity.FileState, error) {
	if cs != nil {
		return cs.FileState
	}
	listed := map[string]bool{}
	if !inGit {
		for _, p := range r.CLIProgramPaths() {
			listed[p] = true
		}
		return integrity.WorkTreeState(repoDir, listed)
	}
	files, err := mutate.ListFiles(repoDir)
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

func checkMutation(r *integrity.Report, repoDir string, src integrity.Source, lines bool) {
	if cs, ok := src.(*integrity.CommitSource); ok {
		r.CheckMutantFiles(repoDir, src, cs.FileState, lines)
		return
	}
	files, err := mutate.ListFiles(repoDir)
	if err != nil {
		r.CheckMutantFiles(repoDir, src, func(string) (integrity.FileState, error) { return integrity.FileState{}, err }, lines)
		return
	}
	listed := map[string]bool{}
	for _, f := range files {
		listed[f] = true
	}
	r.CheckMutantFiles(repoDir, src, integrity.WorkTreeState(repoDir, listed), lines)
}

func keptInstance(r *integrity.Report, repoDir string, n int) (*model.Instance, func(string) (string, bool), *runner.SetupError) {
	refuse := func(code int, msg string) (*model.Instance, func(string) (string, bool), *runner.SetupError) {
		return nil, nil, &runner.SetupError{ExitCode: code, Msgs: []string{msg}}
	}
	if r.Config.Environment == nil {
		return refuse(exitInvalid, "--instance needs environment: { up, down } in "+r.ConfigPath+" ("+keptRule+")")
	}
	if err := lifecycle.Supported(); err != nil {
		return refuse(exitInvalid, err.Error())
	}
	place, what, err := openEnvPlace(r.Config.InstancePrefix(), repoDir)
	if err != nil {
		return refuse(pathErrorCode(err), what+err.Error())
	}
	if !keptAt(place.base)(n) {
		return refuse(exitInvalid, fmt.Sprintf("instance %d isn't kept up: start it with proctor env up --instance %d; proctor env status lists the instances that are up (%s)", n, n, keptRule))
	}
	l := place.life(localScripts(r, repoDir), n, 1, &instanceRun{})
	written, err := lifecycle.ReadEnvFile(l.envFile)
	if err != nil {
		return refuse(exitError, fmt.Sprintf("PROCTOR_ENV_FILE of instance %d, as its up script left it: %v", n, err))
	}
	in := l.in
	return &in, func(name string) (string, bool) {
		if v, ok := written[name]; ok {
			return v, true
		}
		return os.LookupEnv(name)
	}, nil
}
