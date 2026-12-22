package commands

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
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
	here, err := checkoutFolder(base, repoDir)
	if err != nil {
		return nil, fmt.Errorf("instance folders: %w", err)
	}
	shared := filepath.Join(here, sharedDir)
	if err := privateFolder(shared); err != nil {
		return nil, fmt.Errorf("the shared folder: %w", err)
	}
	slots, _, msg := takeSlots(base, 1, rep.Config.Environment.MaxInstances(), rep.ConfigPath, "this copy of the working tree needs a free instance number")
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
	ci := &copyInstance{inst: inst, shared: shared, slots: slots,
		env: workcopy.Env{Prefix: prefix, Up: envUp, Down: envDown, LogDir: home, Marker: filepath.Join(home, upMarker), InstanceDir: inst.Dir,
			Env:     instanceVars(inst, shared),
			UpLimit: upLimit(t.up), DownLimit: downLimit(t.down)},
		opt: runner.Options{ReadyTimeout: t.ready, StartTimeout: t.start, InImages: t.inImages, Homes: runner.NewDriverHomes(true), LookupEnv: os.LookupEnv, RepoDir: repoDir,
			ProtectedRoot: rep.ProtectedRoot, Scrub: runner.NewSharedScrub()},
	}
	ci.opt.Instance = &ci.inst
	if envPrepare != "" {
		ci.prepare, ci.prepareLock = filepath.Join(repoDir, filepath.FromSlash(envPrepare)), filepath.Join(base, "prepare.lock")
	}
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
		return nil, err
	}
	opt := ci.opt
	opt.LookupEnv = func(name string) (string, bool) {
		if v, ok := written[name]; ok {
			return v, true
		}
		return os.LookupEnv(name)
	}
	opt.Checkout = copyDir
	opt.Subset, opt.Derived = subset, derived
	iq := newInstanceQueue(rep, specs, 1)
	opt.Queue, opt.Placed = iq.queue, iq.placed
	rn, err := runner.New(rep.Config, specs, b, opt)
	if err != nil {
		return nil, err
	}
	defer rn.Close()
	part := runner.Part{Instance: ci.inst, Outcome: rn.Run(ctx)}
	stoppedPart(&part, rn)
	runner.AddLeftOver(iq.queue, []runner.Part{part})
	return runner.Combine(part.Outcome.RunID, []runner.Part{part}, specs, iq.placed, manifestOrder(rep)), nil
}
