package commands

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"proctor/internal/gitrepo"
	"proctor/internal/integrity"
	"proctor/internal/lifecycle"
	"proctor/internal/model"
	"proctor/internal/runner"
)

const (
	baseEnvRule    = "ENV-07"
	envFromBase    = "base"
	envFromBinding = "binding"
	baseEnvNote    = "started by the base commit's environment scripts, copied from its Git objects to a folder outside the checkout; the tested commit's own scripts didn't run"
)

func environmentVars(list []string) ([]string, error) {
	seen := map[string]bool{}
	var out []string
	for _, item := range list {
		name, value, given := strings.Cut(item, "=")
		switch {
		case !lifecycle.ValidEnvName(name):
			return nil, fmt.Errorf("--environment-var %q: give NAME=VALUE or NAME, the name letters, digits and _, not starting with a digit (%s)", item, baseEnvRule)
		case proctorSets(name):
			return nil, fmt.Errorf("--environment-var %s: Proctor sets %s for the scripts itself, so remove this --environment-var (%s)", name, name, baseEnvRule)
		case seen[name]:
			return nil, fmt.Errorf("--environment-var %s is given twice; give it once (%s)", name, baseEnvRule)
		case strings.ContainsAny(value, "\x00"):
			return nil, fmt.Errorf("--environment-var %s: the value holds a NUL byte; remove it (%s)", name, baseEnvRule)
		}
		if !given {
			v, ok := os.LookupEnv(name)
			if !ok {
				return nil, fmt.Errorf("--environment-var %s passes on Proctor's own %s, which isn't set; set it in the job's environment, or give NAME=VALUE (%s)", name, name, baseEnvRule)
			}
			value = v
		}
		seen[name] = true
		out = append(out, name+"="+value)
	}
	return out, nil
}

func proctorSets(name string) bool {
	switch name {
	case lifecycle.EnvFileVar, lifecycle.SharedDirVar, lifecycle.CheckoutVar:
		return true
	}
	return strings.HasPrefix(name, "PROCTOR_INSTANCE") || strings.HasPrefix(name, "PROCTOR_MUTANT")
}

func sensitiveGiven(vars []string) []string {
	var out []string
	for _, kv := range vars {
		if name, v, _ := strings.Cut(kv, "="); runner.SensitiveName(name) {
			out = append(out, v)
		}
	}
	return out
}

type baseEnv struct {
	commit string
	cfg    *model.Config
	root   string
	files  []gitrepo.Entry
}

func loadBaseEnv(repo *gitrepo.Repo, base, config string, violate func(rule, format string, args ...any), invalid func(format string, args ...any)) *baseEnv {
	cs, err := integrity.NewCommitSource(repo, base)
	if err != nil {
		violate("INT-08", "reading the environment of the base commit: %v; check that this clone has the base commit, and fetch it if not", err)
		return nil
	}
	lr := integrity.LoadConfig(cs, config)
	if lr.Config == nil {
		invalid("%s: --base-environment starts the environment of the base commit %s, whose %s can't be read; give --binding with an environment the workflow starts instead", baseEnvRule, base, config)
		return nil
	}
	if lr.Config.Environment == nil {
		invalid("%s: --base-environment starts the environment of the base commit %s, but its %s has no environment: { up, down }; merge the environment first, or give --binding with an environment the workflow starts instead", baseEnvRule, base, config)
		return nil
	}
	bad := false
	for _, f := range lr.Findings {
		if f.Rule == "ENV-01" {
			invalid("%s: the base commit's environment: %s; fix it on the base branch first, or give --binding with an environment the workflow starts instead", baseEnvRule, strings.TrimPrefix(f.Path+": ", ": ")+f.Message)
			bad = true
		}
	}
	tree, err := repo.Tree(base)
	if err != nil {
		violate("INT-08", "reading the environment of the base commit: %v; check that this clone has the base commit, and fetch it if not", err)
		return nil
	}
	be := &baseEnv{commit: base, cfg: lr.Config, root: lr.ProtectedRoot}
	for _, p := range sortedNames(tree) {
		if !baseEnvPath(p, be.root, lr.Config.ProtectedPaths) {
			continue
		}
		e := tree[p]
		if !e.Regular() {
			violate("INT-13", "%s at the base commit is a symbolic link, a submodule or another entry that isn't a regular file (Git mode %s); --base-environment takes the environment only from the base commit's regular files, so commit the file itself on the base branch", p, e.Mode)
			bad = true
			continue
		}
		be.files = append(be.files, e)
	}
	if bad {
		return nil
	}
	return be
}

func baseEnvPath(p, root string, extra []string) bool {
	if strings.HasPrefix(p, root+"/") {
		return true
	}
	for _, e := range extra {
		if p == e || strings.HasSuffix(e, "/") && strings.HasPrefix(p, e) {
			return true
		}
	}
	return false
}

func exportEntries(repo *gitrepo.Repo, files []gitrepo.Entry, dir string) (map[string]int64, error) {
	sizes := map[string]int64{}
	for _, e := range files {
		data, err := repo.Blob(e.OID)
		if err != nil {
			return nil, fmt.Errorf("%s: %v", e.Path, err)
		}
		sizes[e.Path] = int64(len(data))
		dest := filepath.Join(dir, filepath.FromSlash(e.Path))
		if rel, err := filepath.Rel(dir, dest); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || path.Clean(e.Path) != e.Path {
			return nil, fmt.Errorf("%s isn't a clean path inside the repository", e.Path)
		}
		if err := exportFolders(dir, path.Dir(e.Path)); err != nil {
			return nil, err
		}
		mode := os.FileMode(0o644)
		if e.Mode == "100755" {
			mode = 0o755
		}
		f, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL|noFollow, mode)
		if err != nil {
			return nil, err
		}
		_, werr := f.Write(data)
		if err := errors.Join(werr, f.Close(), os.Chmod(dest, mode)); err != nil {
			return nil, err
		}
	}
	return sizes, nil
}

func exportFolders(dir, rel string) error {
	if rel == "." {
		return nil
	}
	cur := dir
	for _, part := range strings.Split(rel, "/") {
		cur = filepath.Join(cur, part)
		switch err := os.Mkdir(cur, 0o755); {
		case err == nil:
			if err := os.Chmod(cur, 0o755); err != nil {
				return err
			}
		case !errors.Is(err, fs.ErrExist):
			return err
		}
	}
	return nil
}

func authEnvRun(ctx context.Context, o authOptions, ar *authReport, rep *integrity.Report, be *baseEnv, repo *gitrepo.Repo,
	violate func(rule, format string, args ...any), invalid func(format string, args ...any)) (code int, out *runner.Outcome) {
	stopped := func(c int, msg string) (int, *runner.Outcome) {
		ar.Errors = append(ar.Errors, msg)
		return c, nil
	}
	if err := lifecycle.Supported(); err != nil {
		return stopped(exitInvalid, err.Error())
	}
	place, what, err := openEnvPlace(be.cfg.InstancePrefix(), o.repoDir)
	if err != nil {
		return stopped(pathErrorCode(err), what+err.Error())
	}
	dir, err := os.MkdirTemp(place.here, "base-")
	if err != nil {
		return stopped(exitError, "taking the environment from the base commit: "+err.Error())
	}
	defer os.RemoveAll(dir)
	sizes, err := exportEntries(repo, be.files, dir)
	if err != nil {
		return stopped(exitError, "taking the environment from the base commit: "+err.Error())
	}
	if bd := o.baseDrivers; bd != nil && len(bd.names) > 0 {
		folders, ok := bd.folders(dir, sizes, ar)
		if !ok {
			return exitIntegrity, nil
		}
		o.driverFolders = folders
	}
	abs := func(p string) string {
		if p == "" {
			return ""
		}
		return filepath.Join(dir, filepath.FromSlash(be.root+"/"+p))
	}
	e := be.cfg.Environment
	s := envScripts{prepare: abs(e.Prepare), up: abs(e.Up), down: abs(e.Down), workDir: dir, checkout: o.repoDir, binding: e.BindingTemplate(), prefix: be.cfg.InstancePrefix(),
		env: func(set ...string) []string { return lifecycle.MinimalScriptEnv(o.envVars, set...) }}
	slots, err := lifecycle.AcquireSlots(place.base, 1, maxSlots, keptAt(place.base))
	if err != nil {
		return stopped(exitError, "instance slots: "+err.Error())
	}
	defer slots.Release()
	doc := &instancesDoc{Runs: make([]instanceRun, 1)}
	ar.Instances = doc
	l := place.life(s, slots.Indexes[0], 1, &doc.Runs[0])
	for _, f := range specFiles(rep) {
		l.run.Specifications = append(l.run.Specifications, rep.SpecIDs[f.Path])
	}
	hidden := append(sensitiveEnv(), sensitiveGiven(o.envVars)...)
	scrub := runner.NewSharedScrub()
	defer doc.finish(scrub)
	notStarted := func(c int, why string) (int, *runner.Outcome) {
		if l.run.Problem == "" {
			l.run.Problem = why
		}
		ns := runner.InstanceNotStarted(specFiles(rep), l.in)
		ns.ExitCode, ns.Result, ns.RunID = c, resultName(c), runner.NewRunID()
		ar.Scenarios, ar.Tables, ar.Summary = ns.Scenarios, ns.Tables, &ns.Summary
		ar.Provenance.RunID = ns.RunID
		ns.Target = notStartedTarget
		return c, ns
	}
	if leftUp(l.home) {
		if err := l.recoverDown(ctx, o.downTimeout, hidden); err != nil {
			return stopped(pathErrorCode(err), "instance folder: "+err.Error())
		}
	} else if err := homeFolder(l.home, l.in.Dir, ""); err != nil {
		return stopped(pathErrorCode(err), "instance folder: "+err.Error())
	}
	doc.Prepare, doc.PrepareProblem = place.prepare(ctx, s, 1, o.upTimeout, hidden)
	if doc.PrepareProblem != "" {
		l.run.Problem = "not started, because the prepare script failed"
		return notStarted(exitError, doc.PrepareProblem)
	}
	c, why := l.startUp(ctx, o.upTimeout, hidden)
	if l.run.Up != nil {
		defer func() {
			if why := l.stopDown(ctx, o.downTimeout, hidden); why != "" {
				l.run.Problem = strings.TrimPrefix(l.run.Problem+"; "+why, "; ")
				code = runner.WorseExit(code, exitError)
				if out != nil {
					out.ExitCode, out.Result = code, resultName(code)
				}
			}
		}()
	}
	if why != "" {
		return notStarted(c, why)
	}
	written, err := lifecycle.ReadEnvFile(l.envFile)
	if err != nil {
		return notStarted(exitError, "PROCTOR_ENV_FILE, as the up script left it: "+err.Error())
	}
	violations, errs := len(ar.Violations), len(ar.Errors)
	bindingOutside(o.repoDir, l.in.Text(s.binding), invalid)
	b := authBinding(ar, o.repoDir, rep, l.in.Text(s.binding), violate, invalid)
	switch {
	case len(ar.Violations) > violations:
		return exitIntegrity, nil
	case len(ar.Errors) > errs:
		return exitInvalid, nil
	}
	l.run.Target, l.run.bound = b.Environment, true
	o.lookup = func(name string) (string, bool) {
		if v, ok := written[name]; ok {
			return v, true
		}
		return os.LookupEnv(name)
	}
	o.instance, o.scrub = &l.in, scrub
	return authRun(ctx, o, ar, rep, b)
}
