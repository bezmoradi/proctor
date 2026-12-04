package commands

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"proctor/internal/gitrepo"
	"proctor/internal/integrity"
	"proctor/internal/model"
	"proctor/internal/mutate"
	"proctor/internal/runner"
)

type validateOptions struct {
	common
	commit       string
	binding      string
	envFile      string
	inImages     bool
	startTimeout time.Duration
}

func newValidateCmd(stdout, stderr io.Writer) *cobra.Command {
	var o validateOptions
	cmd := &cobra.Command{
		Use:   "validate",
		Short: "Check the configuration, manifest and specifications, with each driver's own checks, without contacting the application",
		Example: `  proctor validate
  proctor validate --binding proctor/environments/local.yaml
  proctor validate --commit HEAD~1 --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return exitWith(validate(o, stdout, stderr))
		},
	}
	addCommon(cmd, &o.common)
	cmd.Flags().StringVar(&o.commit, "commit", "", "read files from this commit instead of the working tree")
	cmd.Flags().StringVar(&o.binding, "binding", "", "also start the drivers with this binding, as run does before it sends anything, without contacting the application; ready checks and proofs, such as a read-only database role's (DB-04), run only at run")
	cmd.Flags().StringVar(&o.envFile, "env-file", "", "with --binding: a file of NAME=value lines where every variable the binding names is looked up before Proctor's own environment, as run --env-file reads it")
	addDriverFlags(cmd, &o.inImages, &o.startTimeout)
	return cmd
}

func validate(o validateOptions, stdout, stderr io.Writer) int {
	c, commit := o.common, o.commit
	if commit != "" && o.binding != "" {
		fmt.Fprintln(stderr, "proctor validate: --binding starts the drivers on the working tree, as a local run would, so it doesn't go with --commit")
		return exitInvalid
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
	switch {
	case cs != nil:
		r.CheckUnlisted(cs.RegularPaths(), nil)
	case inGit:
		r.CheckUnlisted(workTreeFiles(repoDir))
	default:
		r.CheckUnlisted(folderFiles(repoDir, r.ProtectedRoot))
	}
	if inGit {
		r.CheckDriverFolders(repo.Dir())
		if cs != nil {
			r.CheckAttributes(repo, cs.OID(), cs.RegularPaths())
		} else if files, err := workTreeFiles(repoDir); err == nil {
			r.CheckAttributes(repo, "", files)
		}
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
		if o.binding != "" {
			lookup, err := envFileLookup(o.envFile)
			if err != nil {
				bound = &runner.SetupError{ExitCode: exitInvalid, Msgs: []string{err.Error()}}
			} else {
				b, bound = validateBinding(r, o.binding, lookup)
				opt.Checkout, opt.ProtectedRoot, opt.LookupEnv = repoDir, r.ProtectedRoot, lookup
			}
		}
		if b != nil || o.binding == "" {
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

func workTreeFiles(dir string) ([]string, error) {
	listed, err := mutate.ListFiles(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, p := range listed {
		if fi, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(p))); err == nil && fi.Mode().IsRegular() {
			out = append(out, p)
		}
	}
	return out, nil
}

func folderFiles(dir, root string) ([]string, error) {
	if root == "" {
		return nil, nil
	}
	var out []string
	err := filepath.WalkDir(filepath.Join(dir, filepath.FromSlash(root)), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			rel, err := filepath.Rel(dir, p)
			if err != nil {
				return err
			}
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return out, err
}
