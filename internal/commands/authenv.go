package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"proctor/internal/gitrepo"
	"proctor/internal/integrity"
	"proctor/internal/lifecycle"
	"proctor/internal/model"
	"proctor/internal/parallel"
	"proctor/internal/runner"
)

const (
	baseEnvRule     = "ENV-07"
	envFromBase     = "base"
	envFromApproved = "approved_head"
	baseEnvNote     = "started by the base commit's environment scripts, copied from its Git objects to a folder outside the checkout; the tested commit's own scripts didn't run"
	approvedEnvNote = "started by the tested commit's environment scripts, copied from its Git objects to a folder outside the checkout, since --approved-head names the head this run tests, which a code owner approved"
)

type envOrigin struct {
	from, what, noEnv, fix string
}

var (
	originBase = envOrigin{from: envFromBase, what: "the base commit",
		noEnv: "merge the environment first, or give --approved-head with the head of a pull request that adds it once a code owner approved it",
		fix:   "fix it on the base branch, or give --approved-head with the head of the pull request that fixes it once a code owner approved it"}
	originApproved = envOrigin{from: envFromApproved, what: "the tested commit",
		noEnv: "add it in the pull request",
		fix:   "fix it in the pull request"}
)

func envNote(from string) string {
	switch from {
	case envFromBase:
		return baseEnvNote
	case envFromApproved:
		return approvedEnvNote
	}
	return ""
}

func environmentVars(list []string) ([]string, error) {
	seen := map[string]bool{}
	var out []string
	for i, item := range list {
		name, value, given := strings.Cut(item, "=")
		switch {
		case !lifecycle.ValidEnvName(name):
			return nil, fmt.Errorf("--environment-var number %d of %d: give NAME=VALUE or NAME, the name letters, digits and _, not starting with a digit; it isn't shown, since it can hold a secret (%s)", i+1, len(list), baseEnvRule)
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
				return nil, fmt.Errorf("--environment-var number %d of %d has no =, so it passes on a variable of Proctor's own environment, and none of that name is set; set it in the job's environment, or give NAME=VALUE; it isn't shown, since it can be a secret given without its name (%s)", i+1, len(list), baseEnvRule)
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
	case lifecycle.EnvFileVar, lifecycle.SharedDirVar, lifecycle.RunDirVar, lifecycle.CheckoutVar:
		return true
	}
	return strings.HasPrefix(name, "PROCTOR_INSTANCE") || strings.HasPrefix(name, "PROCTOR_MUTANT")
}

type copiedEnv struct {
	origin envOrigin
	cfg    *model.Config
	root   string
	files  []gitrepo.Entry
}

func loadEnv(repo *gitrepo.Repo, commit string, origin envOrigin, config string, violate func(rule, format string, args ...any), invalid func(format string, args ...any), awaitApproval func()) *copiedEnv {
	unreadable := func(err error) *copiedEnv {
		violate("INT-08", "reading the environment of %s: %v; check that this clone has %s %s, and fetch it if not", origin.what, err, origin.what, commit)
		return nil
	}
	cs, err := integrity.NewCommitSource(repo, commit)
	if err != nil {
		return unreadable(err)
	}
	lr := integrity.LoadConfig(cs, config)
	if lr.Config == nil {
		if origin.from == envFromBase && lr.OtherSeries {
			awaitApproval()
			invalid("%s: an authoritative run starts the environment of %s %s, whose %s is for another release series than this Proctor %s; a pull request that moves the suite to another series gets this, since the base still names the old one; a code owner approves the pull request, and the run gives --approved-head with its head (docs/guides/ci-github.md#when-the-bases-environment-is-broken)", baseEnvRule, origin.what, commit, config, Version)
			return nil
		}
		why := make([]string, 0, len(lr.Findings))
		for _, f := range lr.Findings {
			why = append(why, f.Rule+": "+f.Message)
		}
		reason := ""
		if len(why) > 0 {
			reason = " (" + strings.Join(why, "; ") + ")"
		}
		invalid("%s: an authoritative run starts the environment of %s %s, whose %s can't be read%s; %s", baseEnvRule, origin.what, commit, config, reason, origin.fix)
		return nil
	}
	if lr.Config.Environment == nil {
		invalid("%s: an authoritative run starts the environment of %s %s, but its %s has no environment: { up, down }; %s", baseEnvRule, origin.what, commit, config, origin.noEnv)
		return nil
	}
	bad := false
	for _, f := range lr.Findings {
		if f.Rule == "ENV-01" && origin.from == envFromBase {
			invalid("%s: the environment of %s: %s; %s", baseEnvRule, origin.what, strings.TrimPrefix(f.Path+": ", ": ")+f.Message, origin.fix)
			bad = true
		}
	}
	tree, err := repo.Tree(commit)
	if err != nil {
		return unreadable(err)
	}
	ce := &copiedEnv{origin: origin, cfg: lr.Config, root: lr.ProtectedRoot}
	for _, p := range slices.Sorted(maps.Keys(tree)) {
		if !baseEnvPath(p, ce.root, lr.Config.ProtectedPaths) {
			continue
		}
		e := tree[p]
		if !e.Regular() {
			violate("INT-13", "%s at %s is a symbolic link, a submodule or another entry that isn't a regular file (Git mode %s); an authoritative run takes the environment only from regular files, so commit the file itself", p, origin.what, e.Mode)
			bad = true
			continue
		}
		ce.files = append(ce.files, e)
	}
	if bad {
		return nil
	}
	return ce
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
	for part := range strings.SplitSeq(rel, "/") {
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

type authInstance struct {
	life *instanceLife
	b    *model.Binding
	env  *runner.BindingEnv
}

func authEnvRun(ctx context.Context, o authOptions, ar *authReport, rep *integrity.Report, be *copiedEnv, repo *gitrepo.Repo,
	violate func(rule, format string, args ...any), invalid func(format string, args ...any)) (code int, out *runner.Outcome) {
	stopped := func(c int, msg string) (int, *runner.Outcome) {
		if c == exitError {
			ar.failure(msg)
		} else {
			ar.Errors = append(ar.Errors, msg)
		}
		return c, nil
	}
	if err := lifecycle.Supported(); err != nil {
		return stopped(exitInvalid, err.Error())
	}
	e := be.cfg.Environment
	if o.instances > e.MaxInstances() {
		return stopped(exitInvalid, tooManyInstances(o.instances, be.origin.what+"'s proctor.yaml", e.MaxInstances()))
	}
	place, what, err := openEnvPlace(ctx, be.cfg.InstancePrefix(), o.repoDir)
	if err != nil {
		return stopped(pathErrorCode(err), what+err.Error())
	}
	dir, err := os.MkdirTemp(place.here, "base-")
	if err != nil {
		return stopped(exitError, "taking the environment from "+be.origin.what+": "+err.Error())
	}
	defer func() { sayIfLeft(o.progressOut, "proctor run", dir, os.RemoveAll(dir)) }()
	sizes, err := exportEntries(repo, be.files, dir)
	if err != nil {
		return stopped(exitError, "taking the environment from "+be.origin.what+": "+err.Error())
	}
	if bd := o.baseDrivers; bd != nil && len(bd.names) > 0 && be.origin.from == envFromBase {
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
	s := envScripts{prepare: abs(e.Prepare), up: abs(e.Up), down: abs(e.Down), workDir: dir, checkout: o.repoDir, binding: model.InstanceBinding, prefix: be.cfg.InstancePrefix(),
		env: func(set ...string) []string { return lifecycle.MinimalScriptEnv(o.envVars, set...) }}
	files := specFiles(rep)
	share := shareOut(rep, files, e, be.origin.what+"'s proctor.yaml", 1)
	count := share.count(o.instances)
	slots, code, msg := takeSlots(ctx, place.base, share.request(o.instances, &count), o.progressOut)
	if slots == nil {
		return stopped(code, msg)
	}
	defer slots.Release()
	used := len(slots.Indexes)
	if err := place.startRun(slots); err != nil {
		return stopped(pathErrorCode(err), "the run's folder: "+err.Error())
	}
	share.say(o.progressOut, o.brief, count, o.instances, slots)
	doc := &instancesDoc{Runs: make([]instanceRun, used)}
	ar.Instances = doc
	lives := make([]*instanceLife, used)
	for k, slot := range slots.Indexes {
		lives[k] = place.life(s, slot, used, &doc.Runs[k])
		lives[k].run.Specifications = []string{}
	}
	hidden := runner.SensitiveValues(append(os.Environ(), o.envVars...))
	scrub := runner.NewSharedScrub()
	defer doc.finish(scrub)
	notStarted := func(c int, k int, why string) (int, *runner.Outcome) {
		if lives[k].run.Problem == "" {
			lives[k].run.Problem, lives[k].run.code = why, c
		}
		for _, l := range lives {
			if l.run.Problem == "" {
				l.run.Problem = fmt.Sprintf("not started, because instance %d didn't start", lives[k].in.Index)
			}
		}
		lives[k].run.Specifications = ranIDs(rep, files)
		ns := runner.InstanceNotStarted(files, lives[k].in)
		switch {
		case ctx.Err() != nil:
			ns = runner.Interrupted(files)
		case doc.PrepareProblem != "":
			ns = runner.PrepareFailed(files)
		}
		ns.ExitCode, ns.Result, ns.RunID = c, resultName(c), runner.NewRunID()
		ar.Scenarios, ar.Tables, ar.Summary = ns.Scenarios, ns.Tables, &ns.Summary
		ar.Provenance.RunID = ns.RunID
		ns.Target = notStartedTarget
		return c, ns
	}
	for _, l := range lives {
		if leftUp(l.home) {
			if err := l.recoverDown(ctx, o.downTimeout, hidden); err != nil {
				return stopped(pathErrorCode(err), "instance folder: "+err.Error())
			}
		} else if err := homeFolder(l.home, l.in.Dir, ""); err != nil {
			return stopped(pathErrorCode(err), "instance folder: "+err.Error())
		}
	}
	doc.Prepare, _, doc.PrepareProblem = place.prepare(ctx, s, used, o.upTimeout, hidden, waitingForPrepare("proctor run", o.progressOut))
	if doc.PrepareProblem != "" {
		for _, l := range lives {
			l.run.Problem = doc.notStarted()
		}
		return notStarted(exitError, 0, doc.PrepareProblem)
	}
	codes, whys := make([]int, used), make([]string, used)
	var wg sync.WaitGroup
	var upCaught parallel.FirstPanic
	for k, l := range lives {
		wg.Go(func() {
			defer upCaught.Catch()
			codes[k], whys[k] = l.startUp(ctx, o.upTimeout, hidden)
		})
	}
	wg.Wait()
	defer func() {
		problems := make([]string, used)
		var down sync.WaitGroup
		var downCaught parallel.FirstPanic
		for k, l := range lives {
			if l.run.Up == nil {
				continue
			}
			down.Go(func() {
				defer downCaught.Catch()
				problems[k] = l.stopDown(ctx, o.downTimeout, hidden)
			})
		}
		down.Wait()
		defer downCaught.Raise()
		aborted, failed := ctx.Err() != nil, false
		if aborted {
			code = runner.WorseExit(code, exitError)
		}
		for k, why := range problems {
			if why == "" {
				continue
			}
			failed = true
			lives[k].run.Problem = strings.TrimPrefix(lives[k].run.Problem+"; "+why, "; ")
		}
		if out != nil {
			out.Aborted = out.Aborted || aborted
			out.ExitCode, out.Result = code, resultName(code)
			if failed {
				out.DownFailed()
				ar.Reason = out.Reason
			}
		}
		if failed {
			code = runner.WorseExit(code, exitError)
		}
	}()
	defer func() {
		doc.finish(scrub)
		ar.saveUnfinished(o.reportTo.path, o.progressOut, rep, out, code, ctx.Err() != nil)
	}()
	upCaught.Raise()
	for k, why := range whys {
		if why != "" {
			return notStarted(codes[k], k, why)
		}
	}
	runs := make([]authInstance, used)
	violations, errs := len(ar.Violations), len(ar.Errors)
	var first []byte
	firstEnv := ""
	for k, l := range lives {
		written, err := lifecycle.ReadEnvFile(l.envFile)
		if err != nil {
			return notStarted(exitError, k, "PROCTOR_ENV_FILE, as the up script left it: "+err.Error())
		}
		env := &runner.BindingEnv{Written: written, Given: o.envVars}
		tag := ""
		if used > 1 {
			tag = fmt.Sprintf("instance %d: ", l.in.Index)
		}
		iviolate := func(rule, format string, args ...any) { violate(rule, tag+format, args...) }
		iinvalid := func(format string, args ...any) { invalid(tag+format, args...) }
		bindingOutside(o.repoDir, l.in.Text(s.binding), iinvalid)
		b, sum := authBinding(ar, o.repoDir, rep, l.in.Text(s.binding), privatePlaces(o), iviolate, iinvalid)
		l.run.BindingSHA256 = sum
		l.run.Target, l.run.bound = b.Environment, true
		ar.Provenance.Inputs.BindingVariables = append(ar.Provenance.Inputs.BindingVariables, bindingVariables(l.in.Index, b, env)...)
		if k == 0 {
			firstEnv = ar.Provenance.Environment
		}
		subject, _ := json.Marshal([]any{ar.Provenance.Image, ar.Provenance.Images, ar.Provenance.Programs})
		switch {
		case k == 0:
			first = subject
		case !bytes.Equal(subject, first):
			invalid("instance %d's binding names another image, images or programs than instance %d's; every instance of an authoritative run must run the same build, so its result is one build's (%s)", l.in.Index, lives[0].in.Index, instancesRule)
		}
		runs[k] = authInstance{life: l, b: b, env: env}
	}
	switch {
	case len(ar.Violations) > violations:
		return exitIntegrity, nil
	case len(ar.Errors) > errs:
		return exitInvalid, nil
	}
	ar.Provenance.Environment = firstEnv
	o.scrub = scrub
	code, out = authRun(ctx, o, ar, rep, runs, share)
	if out != nil {
		share.sayHowToShare(o.progressOut, o.brief, o.instances, out)
	}
	return code, out
}
