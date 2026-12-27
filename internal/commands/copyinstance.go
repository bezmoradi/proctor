package commands

import (
	"context"
	"errors"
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

func openCopyInstance(ctx context.Context, who string, rep *integrity.Report, repoDir, prefix string, t copyTimes, stderr io.Writer) (*copyInstance, error) {
	envPrepare, envUp, envDown := rep.EnvironmentScripts()
	base, err := instancesFolder(rep.Config.InstancePrefix(), repoDir)
	if err != nil {
		return nil, fmt.Errorf("instance folders: %w", err)
	}
	here, err := checkoutFolder(ctx, base, repoDir)
	if err != nil {
		return nil, fmt.Errorf("instance folders: %w", err)
	}
	shared := filepath.Join(here, sharedDir)
	if err := privateFolder(shared); err != nil {
		return nil, fmt.Errorf("the shared folder: %w", err)
	}
	if t.reuse > 0 {
		return keptCopyInstance(ctx, base, shared, prefix, rep, repoDir, t, stderr)
	}
	slots, _, msg := takeSlots(ctx, base, 1, rep.Config.Environment.MaxInstances(), rep.ConfigPath, "this copy of the working tree needs a free instance number", stderr)
	if slots == nil {
		return nil, errors.New(msg)
	}
	inst := model.NewInstance(rep.Config.InstancePrefix(), slots.Indexes[0])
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
			return nil, fmt.Errorf("instance folder: %w; %s, and its log is %s", err, recovered, lifecycle.ShownPath(kept))
		}
		return nil, fmt.Errorf("instance folder: %w", err)
	}
	if recovered != "" {
		fmt.Fprintf(stderr, "%s: %s; see %s\n", who, recovered, lifecycle.ShownPath(filepath.Join(home, recoverLog)))
	}
	ci := newCopyInstance(inst, shared, prefix, slots, rep, repoDir, t)
	ci.env.Up, ci.env.Down, ci.env.LogDir, ci.env.Marker, ci.env.Checkout = envUp, envDown, home, filepath.Join(home, upMarker), repoDir
	if envPrepare != "" {
		ci.env.Waiting = waitingForPrepare(who, stderr)
		ci.prepare, ci.prepareLock = filepath.Join(repoDir, filepath.FromSlash(envPrepare)), filepath.Join(base, "prepare.lock")
	}
	return ci, nil
}

func newCopyInstance(inst model.Instance, shared, prefix string, slots *lifecycle.Slots, rep *integrity.Report, repoDir string, t copyTimes) *copyInstance {
	ci := &copyInstance{inst: inst, shared: shared, slots: slots,
		env: workcopy.Env{Prefix: prefix, InstanceDir: inst.Dir, Env: instanceVars(inst, shared), UpLimit: upLimit(t.up), DownLimit: downLimit(t.down)},
		opt: runner.Options{ReadyTimeout: t.ready, StartTimeout: t.start, InImages: t.inImages, Homes: runner.NewDriverHomes(true), RepoDir: repoDir,
			ProtectedRoot: rep.ProtectedRoot, Scrub: runner.NewSharedScrub()},
	}
	ci.opt.Instance = &ci.inst
	return ci
}

func keptCopyInstance(ctx context.Context, base, shared, prefix string, rep *integrity.Report, repoDir string, t copyTimes, notices io.Writer) (*copyInstance, error) {
	slots, _, why := takeKept(ctx, base, t.reuse, notices)
	if why != "" {
		return nil, errors.New(why)
	}
	home := slotHome(base, t.reuse)
	inst := model.NewInstance(rep.Config.InstancePrefix(), t.reuse)
	inst.Dir = filepath.Join(home, "state")
	ci := newCopyInstance(inst, shared, prefix, slots, rep, repoDir, t)
	ci.env.LogDir, ci.env.KeptEnv = home, filepath.Join(home, "env")
	return ci, nil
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
	iq := newInstanceQueue(rep, specs, 1)
	opt.Queue, opt.Placed = iq.queue, iq.placed
	rn, err := runner.New(ctx, rep.Config, specs, b, opt)
	if err != nil {
		return nil, err
	}
	defer rn.Close()
	part := runner.Part{Instance: ci.inst, Outcome: rn.Run(ctx)}
	rn.Settle(part.Outcome)
	stoppedPart(&part, rn)
	runner.AddLeftOver(iq.queue, []runner.Part{part})
	return runner.Combine(part.Outcome.RunID, []runner.Part{part}, specs, iq.placed, manifestOrder(rep)), nil
}
