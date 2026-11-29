package commands

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"proctor/internal/integrity"
	"proctor/internal/lifecycle"
	"proctor/internal/model"
	"proctor/internal/runner"
)

const (
	instancesBase = "proctor-instances"
	maxSlots      = 64
	upMarker      = "up.started"
	recoverLog    = "recover.log"
	instancesRule = "ENV-02"
)

type instanceRun struct {
	Index          int               `json:"index"`
	Name           string            `json:"name"`
	Dir            string            `json:"dir"`
	Logs           string            `json:"logs"`
	Specifications []string          `json:"specifications"`
	Target         string            `json:"target,omitempty"`
	Recovered      *lifecycle.Script `json:"recovered_down,omitempty"`
	Up             *lifecycle.Script `json:"up,omitempty"`
	Down           *lifecycle.Script `json:"down,omitempty"`
	LeftRunning    []string          `json:"left_running,omitempty"`
	Problem        string            `json:"problem,omitempty"`
}

type instancesDoc struct {
	Prepare *lifecycle.Script `json:"prepare,omitempty"`
	Runs    []instanceRun     `json:"runs"`
}

func instancesRefusal(rep *integrity.Report, o runOptions) string {
	env := rep.Config.Environment
	n := o.instances
	switch {
	case o.set("instances") && env == nil:
		return "--instances needs environment: { up, down } in " + rep.ConfigPath + ", so Proctor can start and stop each instance itself (" + instancesRule + ")"
	case n < 1:
		return "--instances must be at least 1 (" + instancesRule + ")"
	case n > env.MaxInstances():
		return fmt.Sprintf("--instances %d is more than environment.instances.max (%d) in %s (%s)", n, env.MaxInstances(), rep.ConfigPath, instancesRule)
	case n > 1 && !env.ParallelSafe:
		return fmt.Sprintf("--instances %d: %s doesn't declare environment.parallel_safe: true, so its instances may share state such as a working tree, a database or fixed host ports; run one instance, or make each instance's up script give it its own and declare parallel_safe (%s)", n, rep.ConfigPath, instancesRule)
	}
	if err := lifecycle.Supported(); err != nil {
		return err.Error()
	}
	return ""
}

func planFiles(rep *integrity.Report, files []runner.SpecFile, t timings) []lifecycle.PlanFile {
	entries := map[string]model.ManifestEntry{}
	if rep.Manifest != nil {
		for _, e := range rep.Manifest.Specifications {
			entries[rep.ProtectedRoot+"/"+e.Path] = e
		}
	}
	type guess struct {
		known   bool
		seconds float64
		steps   float64
	}
	guesses := make([][]guess, len(files))
	var knownSeconds, knownSteps float64
	for i, f := range files {
		if f.Spec == nil {
			continue
		}
		rows := map[string]int{}
		for _, sc := range f.Spec.Scenarios {
			if sc.Case != nil {
				rows[sc.Case.Key]++
			}
		}
		for _, sc := range f.Spec.Scenarios {
			g := guess{steps: float64(len(sc.Setup) + len(sc.Steps) + len(sc.Cleanup))}
			table := ""
			if sc.Case != nil {
				table = sc.Case.Label()
				g.steps /= float64(rows[sc.Case.Key])
			}
			g.seconds, g.known = t.of(f.Path, table, sc.ID)
			if g.known {
				knownSeconds += g.seconds
				knownSteps += g.steps
			}
			guesses[i] = append(guesses[i], g)
		}
	}
	perStep := 1.0
	if knownSteps > 0 {
		perStep = knownSeconds / knownSteps
	}
	out := make([]lifecycle.PlanFile, len(files))
	for i, f := range files {
		e := entries[f.Path]
		pf := lifecycle.PlanFile{Path: f.Path, Group: e.Group, Place: e.Place, Scenarios: len(guesses[i])}
		for _, g := range guesses[i] {
			if g.known {
				pf.Weight += g.seconds
			} else {
				pf.Weight += g.steps * perStep
			}
		}
		out[i] = pf
	}
	return out
}

func instancesFolder(project, repoDir string) (string, error) {
	tmp, err := filepath.Abs(os.TempDir())
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(tmp)
	if err != nil {
		return "", err
	}
	base := filepath.Join(real, instancesBase, model.InstanceBase(project))
	root, err := repoRoot(repoDir)
	if err != nil {
		return "", err
	}
	if insideRepo(tmp, base, root) {
		return "", invalidPath("the temporary folder %s is inside the repository (%s); instance folders are kept outside it", base, root)
	}
	for _, p := range []string{filepath.Dir(base), base} {
		if err := privateFolder(p); err != nil {
			return "", err
		}
	}
	return base, nil
}

func freshFolder(p string) error {
	fi, err := os.Lstat(p)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return err
	case fi.Mode()&fs.ModeSymlink != 0 || !fi.IsDir():
		return invalidPath("%s isn't a real folder; remove it, so Proctor can make the instance's folder there", p)
	default:
		if err := os.RemoveAll(p); err != nil {
			return err
		}
	}
	return privateFolder(p)
}

func leftUp(home string) bool {
	fi, err := os.Lstat(home)
	if err != nil || !fi.IsDir() {
		return false
	}
	m, err := os.Lstat(filepath.Join(home, upMarker))
	return err == nil && m.Mode().IsRegular()
}

func homeFolder(home, dir, kept string) error {
	if err := freshFolder(home); err != nil {
		return err
	}
	if kept != "" {
		if err := os.Rename(kept, filepath.Join(home, recoverLog)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return privateFolder(dir)
}

func writePlan(w io.Writer, rep *integrity.Report, files []runner.SpecFile, plan lifecycle.Plan, insts []model.Instance, past timings, floor lifecycle.Floor) {
	name := func(i int) string {
		if id := rep.SpecIDs[files[i].Path]; id != "" {
			return id
		}
		return files[i].Path
	}
	names := func(idx []int) string {
		parts := make([]string, len(idx))
		for k, i := range idx {
			parts[k] = name(i)
		}
		return strings.Join(parts, ", ")
	}
	fmt.Fprintf(w, "proctor run: %d instance(s)\n", len(insts))
	for k, in := range insts {
		n := 0
		for _, i := range plan.Shares[k] {
			n += len(files[i].Spec.Scenarios)
		}
		fmt.Fprintf(w, "  instance %d (%s): %d scenario(s), weight %.1f: %s\n", in.Index, safe(in.Name), n, plan.Weights[k], safe(names(plan.Shares[k])))
	}
	if len(plan.First) > 0 {
		fmt.Fprintf(w, "  first on every instance: %s\n", safe(names(plan.First)))
	}
	if len(plan.Last) > 0 {
		fmt.Fprintf(w, "  last on every instance: %s\n", safe(names(plan.Last)))
	}
	if env := rep.Config.Environment; len(floor.Files) > 0 && env.ParallelSafe && env.MaxInstances() > 1 {
		guess := "durations"
		if past.from == "" {
			guess = "step counts, not durations"
		}
		max := rep.Config.Environment.MaxInstances()
		if floor.Enough > 0 {
			fmt.Fprintf(w, "  floor: the heaviest share, %s, weighs %.1f; by the weights alone (%s), %d instance(s) reach it, and more can't finish sooner\n", safe(names(floor.Files)), floor.Weight, guess, floor.Enough)
		} else {
			fmt.Fprintf(w, "  floor: the heaviest share, %s, weighs %.1f; by the weights alone (%s), environment.instances.max (%d) still leaves %.1f\n", safe(names(floor.Files)), floor.Weight, guess, max, floor.AtMax)
		}
	}
	switch {
	case len(insts) < 2:
	case past.from != "":
		fmt.Fprintf(w, "  weights: scenario durations from %s\n", safe(past.from))
	case past.note != "":
		fmt.Fprintf(w, "  weights: %s\n", safe(past.note))
	default:
		fmt.Fprintf(w, "  weights: %s, as no earlier run on this machine recorded durations; this run records them for the next\n", stepWeights)
	}
}

type sharedReceived struct {
	mu   sync.Mutex
	dir  *receivedDir
	sums map[string][32]byte
}

func (s *sharedReceived) writer(in model.Instance) runner.ReceivedWriter {
	return func(specID, name string, data []byte) (string, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		key := specID + "/" + name
		sum := sha256.Sum256(data)
		if was, ok := s.sums[key]; ok {
			if was != sum {
				return "", fmt.Errorf("instance %d received another %s than an earlier instance did; a file placed on every instance must give the same transcript or log on each", in.Index, name)
			}
			return key, nil
		}
		rel, err := s.dir.write(specID, name, data)
		if err == nil {
			s.sums[key] = sum
		}
		return rel, err
	}
}

func runInstances(ctx context.Context, o runOptions, rep *integrity.Report, repoDir string, opt runner.Options, progressOff bool, stderr io.Writer,
	emit func(func(io.Writer, bool) int) int) int {
	env := rep.Config.Environment
	setup := func(code int, msg string) int {
		se := &runner.SetupError{ExitCode: code, Msgs: []string{msg}}
		return emit(func(w io.Writer, asJSON bool) int { return setupFailed(w, asJSON, rep, se, ctx.Err() != nil) })
	}
	_, drivers, se := describeSteps(ctx, rep, nil, opt)
	if se != nil {
		return emit(func(w io.Writer, asJSON bool) int { return setupFailed(w, asJSON, rep, se, ctx.Err() != nil) })
	}
	if code := rep.ExitCode(); code != exitOK {
		dc := &driverCheck{drivers: drivers, stopped: stoppedOutcome(rep, code, false, nil)}
		return emit(func(w io.Writer, asJSON bool) int { return write(w, asJSON, "RUN", rep, dc, code, resultName(code)) })
	}
	files, sel, err := selectScenarios(rep, o.only, o.rerunFailed)
	if err != nil {
		return setup(exitInvalid, err.Error())
	}
	base, err := instancesFolder(rep.Config.InstancePrefix(), repoDir)
	if err != nil {
		return setup(pathErrorCode(err), "instance folders: "+err.Error())
	}
	past, err := loadTimings(o.timings, base)
	if err != nil {
		return setup(exitInvalid, err.Error())
	}
	weighed := planFiles(rep, files, past)
	plan := lifecycle.MakePlan(weighed, o.instances)
	floor := lifecycle.PlanFloor(weighed, env.MaxInstances())
	slots, err := lifecycle.AcquireSlots(base, len(plan.Shares), maxSlots)
	if err != nil {
		return setup(exitError, "instance slots: "+err.Error())
	}
	defer slots.Release()
	insts := make([]model.Instance, len(plan.Shares))
	homes := make([]string, len(plan.Shares))
	stale := make([]bool, len(plan.Shares))
	for k, slot := range slots.Indexes {
		homes[k] = filepath.Join(base, strconv.Itoa(slot))
		insts[k] = model.NewInstance(rep.Config.InstancePrefix(), slot)
		insts[k].Dir = filepath.Join(homes[k], "state")
		if stale[k] = leftUp(homes[k]); stale[k] {
			continue
		}
		if err := homeFolder(homes[k], insts[k].Dir, ""); err != nil {
			return setup(pathErrorCode(err), "instance folder: "+err.Error())
		}
	}
	writePlan(stderr, rep, files, plan, insts, past, floor)
	opt.RunID = runner.NewRunID()
	opt.Subset = sel != nil || len(insts) > 1
	opt.Described = nil
	opt.Scrub = runner.NewSharedScrub()
	rd, err := prepareReceived(o.received, repoDir, rep, opt.RunID)
	if err != nil {
		return setup(pathErrorCode(err), "received transcripts: "+err.Error())
	}
	var shared *sharedReceived
	if rd != nil {
		shared = &sharedReceived{dir: rd, sums: map[string][32]byte{}}
	}
	prepare, up, down := rep.EnvironmentScripts()
	abs := func(p string) string { return filepath.Join(repoDir, filepath.FromSlash(p)) }
	doc := &instancesDoc{Runs: make([]instanceRun, len(insts))}
	parts := make([]runner.Part, len(insts))
	shares := make([][]runner.SpecFile, len(insts))
	for k := range insts {
		for _, idx := range [][]int{plan.First, plan.Shares[k], plan.Last} {
			for _, i := range idx {
				shares[k] = append(shares[k], files[i])
				doc.Runs[k].Specifications = append(doc.Runs[k].Specifications, rep.SpecIDs[files[i].Path])
			}
		}
	}
	prepared := ""
	if prepare != "" {
		release, err := lifecycle.Lock(ctx, filepath.Join(base, "prepare.lock"))
		if err != nil {
			prepared = "the prepare script couldn't take its lock: " + err.Error()
		} else {
			s := runLogged(ctx, nil, abs(prepare), repoDir, filepath.Join(base, "prepare.log"), o.upTimeout,
				lifecycle.ScriptEnv("PROCTOR_INSTANCES="+strconv.Itoa(len(insts))))
			release()
			doc.Prepare = &s
			if !s.OK() {
				prepared = "the prepare script " + s.Problem() + "; see " + filepath.Join(base, "prepare.log")
			}
		}
	}
	progressMu := &sync.Mutex{}
	var wg sync.WaitGroup
	for k := range insts {
		wg.Add(1)
		go func(k int) {
			defer wg.Done()
			in := insts[k]
			run := &doc.Runs[k]
			home := homes[k]
			run.Index, run.Name, run.Dir, run.Logs = in.Index, in.Name, in.Dir, home
			parts[k] = runner.Part{Instance: in, Specs: shares[k]}
			fail := func(code int, why string) {
				run.Problem = why
				parts[k].Code, parts[k].Problem = code, why
				parts[k].Outcome = runner.InstanceNotStarted(shares[k], in, why)
			}
			if prepared != "" {
				fail(exitError, prepared)
				return
			}
			prefix := ""
			if len(insts) > 1 {
				prefix = fmt.Sprintf("[instance %d] ", in.Index)
			}
			p, stop := newInstanceProgress(stderr, progressOff, prefix, progressMu)
			defer stop()
			envFile := filepath.Join(home, "env")
			vars := lifecycle.ScriptEnv("PROCTOR_INSTANCE="+strconv.Itoa(in.Index), "PROCTOR_INSTANCES="+strconv.Itoa(len(insts)),
				"PROCTOR_INSTANCE_NAME="+in.Name, "PROCTOR_INSTANCE_DIR="+in.Dir, lifecycle.EnvFileVar+"="+envFile)
			if stale[k] {
				kept := filepath.Join(base, strconv.Itoa(slots.Indexes[k])+"."+recoverLog)
				r := runLogged(context.WithoutCancel(ctx), nil, abs(down), repoDir, kept, o.downTimeout, vars)
				run.Recovered = &r
				if err := homeFolder(home, in.Dir, kept); err != nil {
					fail(pathErrorCode(err), "instance folder: "+err.Error())
					return
				}
			}
			if err := os.WriteFile(envFile, nil, 0o600); err != nil {
				fail(exitError, "cannot create PROCTOR_ENV_FILE: "+err.Error())
				return
			}
			defer os.Remove(envFile)
			if err := os.WriteFile(filepath.Join(home, upMarker), nil, 0o600); err != nil {
				fail(exitError, "cannot mark the instance as started: "+err.Error())
				return
			}
			group, err := lifecycle.HoldGroup()
			if err != nil {
				fail(exitError, err.Error())
				return
			}
			upRun := runLogged(ctx, group, abs(up), repoDir, filepath.Join(home, "up.log"), o.upTimeout, vars)
			run.Up = &upRun
			defer func() {
				d := runLogged(context.WithoutCancel(ctx), group, abs(down), repoDir, filepath.Join(home, "down.log"), o.downTimeout, vars)
				run.Down = &d
				left, err := group.Stop()
				run.LeftRunning = left
				if err != nil {
					run.LeftRunning = append(run.LeftRunning, err.Error())
				}
				if d.OK() {
					_ = os.Remove(filepath.Join(home, upMarker))
				} else {
					why := "the down script " + d.Problem() + "; it may have left containers, processes or files behind; see " + filepath.Join(home, "down.log")
					run.Problem = strings.TrimPrefix(run.Problem+"; "+why, "; ")
					parts[k].Code, parts[k].Problem = runner.WorseExit(parts[k].Code, exitError), run.Problem
				}
			}()
			if !upRun.OK() {
				fail(exitError, "the up script "+upRun.Problem()+"; see "+filepath.Join(home, "up.log"))
				return
			}
			written, err := lifecycle.ReadEnvFile(envFile)
			if err != nil {
				fail(exitError, "PROCTOR_ENV_FILE, as the up script left it: "+err.Error())
				return
			}
			b, err := readBinding(in.Text(env.BindingTemplate()))
			if err != nil {
				fail(exitInvalid, err.Error())
				return
			}
			run.Target = b.Environment
			iopt := opt
			iopt.Instance = &in
			iopt.Progress = p
			iopt.LookupEnv = func(name string) (string, bool) {
				if v, ok := written[name]; ok {
					return v, true
				}
				return os.LookupEnv(name)
			}
			rn, err := runner.New(rep.Config, shares[k], b, iopt)
			if err != nil {
				se := asSetupError(err)
				fail(max(se.ExitCode, exitError), strings.Join(se.Msgs, "; "))
				return
			}
			defer rn.Close()
			if shared != nil {
				rn.SetReceived(shared.writer(in))
			}
			parts[k].Outcome = rn.Run(ctx)
		}(k)
	}
	wg.Wait()
	order := map[string]int{}
	for i, f := range specFiles(rep) {
		order[f.Path] = i
	}
	placed := map[string]bool{}
	for _, idx := range [][]int{plan.First, plan.Last} {
		for _, i := range idx {
			placed[files[i].Path] = true
		}
	}
	out := runner.Merge(opt.RunID, parts, files, placed, order)
	present := map[string]bool{}
	for _, f := range specFiles(rep) {
		present[f.Path] = true
	}
	if err := saveTimings(context.WithoutCancel(ctx), base, ranTimings(out.Scenarios), present); err != nil {
		fmt.Fprintf(stderr, "proctor: saving the scenario durations for the next run's plan: %s\n", safe(err.Error()))
	}
	out.ScrubWith(opt.Scrub, rep.Config)
	for k := range doc.Runs {
		doc.Runs[k].Problem = opt.Scrub.Clean(doc.Runs[k].Problem)
	}
	if sel != nil {
		out.Selection = sel
		if out.ExitCode == exitOK {
			out.Result = partialResult
		}
	}
	if rd != nil {
		if err := rd.finish(out, rep, "local", ""); err != nil {
			fmt.Fprintf(stderr, "proctor: writing the received transcripts' manifest: %s\n", safe(err.Error()))
			out.ExitCode = runner.WorseExit(out.ExitCode, exitError)
			out.Result = resultName(out.ExitCode)
		}
	}
	return emit(func(w io.Writer, asJSON bool) int { return writeInstancesRun(w, asJSON, rep, out, doc) })
}

func runLogged(ctx context.Context, g *lifecycle.Group, path, workDir, logPath string, timeout time.Duration, env []string) lifecycle.Script {
	f, err := os.OpenFile(logPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|noFollow, 0o600)
	if err != nil {
		return lifecycle.Script{Path: path, ExitCode: -1, Error: "cannot open its log: " + err.Error()}
	}
	defer f.Close()
	return g.Run(ctx, path, workDir, nil, env, timeout, f)
}

func writeInstancesRun(w io.Writer, asJSON bool, rep *integrity.Report, out *runner.Outcome, doc *instancesDoc) int {
	if asJSON {
		return writeLocalRunDoc(w, rep, out, map[string]any{"instances": doc})
	}
	writeRunWith(w, rep, out, localMode, func(w io.Writer) { writeInstanceLines(w, doc) })
	return out.ExitCode
}

func writeInstanceLines(w io.Writer, doc *instancesDoc) {
	if doc.Prepare != nil {
		fmt.Fprintf(w, "Prepare:         %s\n", scriptLine(doc.Prepare))
	}
	for _, r := range doc.Runs {
		line := fmt.Sprintf("instance %d (%s): %s", r.Index, safe(r.Name), safe(strings.Join(r.Specifications, ", ")))
		if r.Recovered != nil {
			line += "; the last run here never ran down, so down ran first: " + scriptLine(r.Recovered)
		}
		if r.Up != nil {
			line += "; up " + scriptLine(r.Up)
		}
		if r.Down != nil {
			line += ", down " + scriptLine(r.Down)
		}
		if len(r.LeftRunning) > 0 {
			line += "; stopped what up or down left running: " + safe(strings.Join(r.LeftRunning, ", "))
		}
		fmt.Fprintf(w, "Instance:        %s\n", line)
		if r.Problem != "" {
			fmt.Fprintf(w, "ERROR            instance %d: %s\n", r.Index, safe(r.Problem))
		}
	}
}

func scriptLine(s *lifecycle.Script) string {
	if s.OK() {
		return fmt.Sprintf("ok %s", (time.Duration(s.DurationMS) * time.Millisecond).Round(time.Second))
	}
	return safe(s.Problem())
}
