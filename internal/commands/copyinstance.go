package commands

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"time"

	"proctor/internal/integrity"
	"proctor/internal/lifecycle"
	"proctor/internal/model"
	"proctor/internal/runner"
	"proctor/internal/workcopy"
)

type copyTimes struct {
	up, down, ready, start time.Duration
	inImages               bool
	reuse                  int
}

type copyInstance struct {
	inst        model.Instance
	shared      string
	prepare     string
	prepareLock string
	env         workcopy.Env
	opt         runner.Options
	slots       *lifecycle.Slots
}

func openCopyInstance(ctx context.Context, log *runLog, rep *integrity.Report, repoDir, prefix string, t copyTimes, numbers int, stderr io.Writer) (*copyInstance, int, string) {
	place, what, err := openEnvPlace(ctx, rep.Config.InstancePrefix(), repoDir)
	if err != nil {
		return nil, pathErrorCode(err), what + err.Error()
	}
	if t.reuse > 0 {
		return keptCopyInstance(ctx, log, place.base, place.shared, prefix, rep, repoDir, t, stderr)
	}
	need := "this copy of the working tree needs a free instance number"
	if numbers > 1 {
		need = fmt.Sprintf("this copy of the working tree and the reference's need %d free instance numbers", numbers)
	}
	slots, code, msg := takeCopySlots(ctx, log, place, rep, need, numbers, stderr)
	if slots == nil {
		return nil, code, msg
	}
	if err := place.startRun(slots); err != nil {
		slots.Release()
		return nil, pathErrorCode(err), "the run's folder: " + err.Error()
	}
	return numberedCopyInstance(ctx, log, place, slots, slots.Indexes[0], prefix, rep, repoDir, t, stderr)
}

func takeCopySlots(ctx context.Context, log *runLog, place envPlace, rep *integrity.Report, need string, numbers int, stderr io.Writer) (*lifecycle.Slots, int, string) {
	return takeSlots(ctx, place.base, slotRequest{who: log.who, need: need, config: rep.ConfigPath, limit: rep.Config.Environment.MaxInstances(), waits: true, count: exactly(numbers)}, stderr)
}

func openReference(ctx context.Context, log *runLog, beside *copyInstance, rep *integrity.Report, repoDir, prefix string, t copyTimes, stderr io.Writer) (*copyInstance, int, string) {
	place, what, err := openEnvPlace(ctx, rep.Config.InstancePrefix(), repoDir)
	if err != nil {
		return nil, pathErrorCode(err), what + err.Error()
	}
	place.run = beside.env.RunDir
	slots, number := beside.slots, 0
	if t.reuse > 0 {
		var code int
		var msg string
		if slots, code, msg = takeCopySlots(ctx, log, place, rep, "the reference's copy of the working tree needs a free instance number", 1, stderr); slots == nil {
			return nil, code, msg
		}
		number = slots.Indexes[0]
	} else {
		number = slots.Indexes[1]
	}
	return numberedCopyInstance(ctx, log, place, slots, number, prefix, rep, repoDir, t, stderr)
}

func numberedCopyInstance(ctx context.Context, log *runLog, place envPlace, slots *lifecycle.Slots, number int, prefix string, rep *integrity.Report, repoDir string, t copyTimes, stderr io.Writer) (*copyInstance, int, string) {
	envPrepare, envUp, envDown := rep.EnvironmentScripts()
	base, shared := place.base, place.shared
	inst := model.NewInstance(rep.Config.InstancePrefix(), number)
	home := slotHome(base, inst.Index)
	inst.Dir = filepath.Join(home, "state")
	kept, recovered := "", ""
	if leftUp(home) {
		kept = filepath.Join(base, model.InstanceNumber(inst.Index)+"."+recoverLog)
		vars := lifecycle.ScriptEnv(append(instanceVars(inst, shared), lifecycle.EnvFileVar+"="+filepath.Join(home, "env"), lifecycle.CheckoutVar+"="+repoDir)...)
		r := runLogged(context.WithoutCancel(ctx), nil, filepath.Join(repoDir, filepath.FromSlash(envDown)), repoDir, kept, downLimit(t.down), vars)
		recovered = fmt.Sprintf("instance %d's last run never ran its down script, so it ran first: %s", inst.Index, scriptLine(&r))
	}
	if err := homeFolder(home, inst.Dir, kept); err != nil {
		slots.Release()
		if recovered != "" {
			return nil, pathErrorCode(err), fmt.Sprintf("instance folder: %v; %s, and its log is %s", err, recovered, lifecycle.ShownPath(kept))
		}
		return nil, pathErrorCode(err), "instance folder: " + err.Error()
	}
	if recovered != "" {
		fmt.Fprintf(stderr, "%s: %s; see %s\n", log.who, recovered, lifecycle.ShownPath(filepath.Join(home, recoverLog)))
	}
	ci := newCopyInstance(log, inst, shared, prefix, slots, rep, repoDir, t)
	ci.env.Up, ci.env.Down, ci.env.LogDir, ci.env.Marker, ci.env.Checkout = envUp, envDown, home, filepath.Join(home, upMarker), repoDir
	ci.env.RunDir = place.run
	if envPrepare != "" {
		ci.env.Wait = waitingForPrepare(log.who, stderr)
		ci.prepare, ci.prepareLock = filepath.Join(repoDir, filepath.FromSlash(envPrepare)), filepath.Join(base, prepareLock)
	}
	return ci, exitOK, ""
}

func newCopyInstance(log *runLog, inst model.Instance, shared, prefix string, slots *lifecycle.Slots, rep *integrity.Report, repoDir string, t copyTimes) *copyInstance {
	ci := &copyInstance{inst: inst, shared: shared, slots: slots,
		env: workcopy.Env{Prefix: prefix, InstanceDir: inst.Dir, Env: instanceVars(inst, shared), UpLimit: upLimit(t.up), DownLimit: downLimit(t.down)},
		opt: runner.Options{ReadyTimeout: t.ready, StartTimeout: t.start, InImages: t.inImages, Homes: runner.NewDriverHomes(true), RepoDir: repoDir,
			ProtectedRoot: rep.ProtectedRoot, Scrub: log.runScrub()},
	}
	ci.opt.Instance = &ci.inst
	return ci
}

func keptCopyInstance(ctx context.Context, log *runLog, base, shared, prefix string, rep *integrity.Report, repoDir string, t copyTimes, notices io.Writer) (*copyInstance, int, string) {
	slots, code, why := takeKept(ctx, base, t.reuse, notices)
	if why != "" {
		return nil, code, why
	}
	home := slotHome(base, t.reuse)
	inst := model.NewInstance(rep.Config.InstancePrefix(), t.reuse)
	inst.Dir = filepath.Join(home, "state")
	ci := newCopyInstance(log, inst, shared, prefix, slots, rep, repoDir, t)
	ci.env.LogDir, ci.env.KeptEnv, ci.env.RunDir = home, filepath.Join(home, "env"), runFolder(base, t.reuse)
	return ci, exitOK, ""
}

func instanceVars(inst model.Instance, shared string) []string {
	return []string{"PROCTOR_INSTANCE=" + strconv.Itoa(inst.Index), "PROCTOR_INSTANCES=1", "PROCTOR_INSTANCE_NAME=" + inst.Name, "PROCTOR_INSTANCE_DIR=" + inst.Dir,
		lifecycle.SharedDirVar + "=" + shared}
}

func (ci *copyInstance) release() { ci.slots.Release() }

func (ci *copyInstance) run(ctx context.Context, rep *integrity.Report, specs []runner.SpecFile, copyDir string, written map[string]string, subset, derived bool) (*runner.Outcome, error) {
	b, err := readBinding(ci.inst.Text(model.InstanceBinding))
	if err != nil {
		return nil, &runner.SetupError{ExitCode: exitInvalid, Msgs: []string{err.Error()}}
	}
	opt := ci.opt
	opt.Env = &runner.BindingEnv{Written: written}
	opt.Checkout = copyDir
	opt.Subset, opt.Derived, opt.Whole = subset, derived, specFiles(rep)
	opt.Queue, opt.Placed = shareOut(rep, specs, rep.Config.Environment, rep.ConfigPath, 1).queue(1)
	rn, err := runner.New(ctx, rep.Config, specs, b, opt)
	if err != nil {
		return nil, err
	}
	defer rn.Close()
	part := runner.Part{Instance: ci.inst, Outcome: rn.Run(ctx)}
	stoppedPart(&part, rn)
	judging := runner.Judging{RunID: part.Outcome.RunID, Queue: opt.Queue, Want: specs, Placed: opt.Placed, Order: manifestOrder(rep), Scrub: opt.Scrub}
	return judging.Combine([]*runner.Runner{rn}, []runner.Part{part}), nil
}
