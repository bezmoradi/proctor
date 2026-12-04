package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"proctor/internal/integrity"
	"proctor/internal/lifecycle"
	"proctor/internal/model"
)

const (
	keptFile     = "kept.json"
	keptRule     = "ENV-06"
	maxKeptBytes = 64 << 10
)

type envPlace struct {
	base, here, shared string
}

func openEnvPlace(prefix, repoDir string) (envPlace, string, error) {
	var p envPlace
	var err error
	if p.base, err = instancesFolder(prefix, repoDir); err != nil {
		return p, "instance folders: ", err
	}
	if p.here, err = checkoutFolder(p.base, repoDir); err != nil {
		return p, "instance folders: ", err
	}
	p.shared = filepath.Join(p.here, sharedDir)
	if err = privateFolder(p.shared); err != nil {
		return p, "the shared folder: ", err
	}
	return p, "", nil
}

type envScripts struct {
	prepare, up, down string
	workDir, checkout string
	binding, prefix   string
	env               func(set ...string) []string
}

func localScripts(rep *integrity.Report, repoDir string) envScripts {
	prepare, up, down := rep.EnvironmentScripts()
	abs := func(p string) string {
		if p == "" {
			return ""
		}
		return filepath.Join(repoDir, filepath.FromSlash(p))
	}
	return envScripts{prepare: abs(prepare), up: abs(up), down: abs(down), workDir: repoDir, checkout: repoDir,
		binding: rep.Config.Environment.BindingTemplate(), prefix: rep.Config.InstancePrefix(), env: lifecycle.ScriptEnv}
}

func (p envPlace) prepare(ctx context.Context, s envScripts, count int, timeout time.Duration, hidden []string) (*scriptRun, string) {
	if s.prepare == "" {
		return nil, ""
	}
	release, err := lifecycle.Lock(ctx, filepath.Join(p.base, "prepare.lock"))
	if err != nil {
		return nil, "the prepare script couldn't take its lock: " + err.Error()
	}
	defer release()
	sr := runScript(ctx, nil, s.prepare, s.workDir, filepath.Join(p.here, "prepare.log"), timeout,
		s.env("PROCTOR_INSTANCES="+strconv.Itoa(count), lifecycle.SharedDirVar+"="+p.shared, lifecycle.CheckoutVar+"="+s.checkout))
	if why := sr.failure("prepare", hidden); why != "" {
		return sr, why + "; see " + sr.Log
	}
	return sr, ""
}

type instanceLife struct {
	p             envPlace
	s             envScripts
	in            model.Instance
	home, envFile string
	vars          []string
	group         *lifecycle.Group
	run           *instanceRun
}

func (p envPlace) life(s envScripts, slot, count int, run *instanceRun) *instanceLife {
	home := filepath.Join(p.base, strconv.Itoa(slot))
	in := model.NewInstance(s.prefix, slot)
	in.Dir = filepath.Join(home, "state")
	envFile := filepath.Join(home, "env")
	vars := s.env("PROCTOR_INSTANCE="+strconv.Itoa(slot), "PROCTOR_INSTANCES="+strconv.Itoa(count), "PROCTOR_INSTANCE_NAME="+in.Name,
		"PROCTOR_INSTANCE_DIR="+in.Dir, lifecycle.EnvFileVar+"="+envFile, lifecycle.SharedDirVar+"="+p.shared,
		lifecycle.CheckoutVar+"="+s.checkout)
	run.Index, run.Name, run.Dir, run.Logs = in.Index, in.Name, in.Dir, home
	return &instanceLife{p: p, s: s, in: in, home: home, envFile: envFile, vars: vars, run: run}
}

func (l *instanceLife) recoverDown(ctx context.Context, timeout time.Duration, hidden []string) error {
	kept := filepath.Join(l.p.base, strconv.Itoa(l.in.Index)+"."+recoverLog)
	l.run.Recovered = runScript(context.WithoutCancel(ctx), nil, l.s.down, l.s.workDir, kept, timeout, l.vars)
	hide := append(envFileValues(l.envFile), hidden...)
	if err := homeFolder(l.home, l.in.Dir, kept); err != nil {
		return err
	}
	l.run.Recovered.Log = filepath.Join(l.home, recoverLog)
	l.run.Recovered.failure("down", hide)
	return nil
}

func (l *instanceLife) startUp(ctx context.Context, timeout time.Duration, hidden []string) (int, string) {
	if err := os.WriteFile(l.envFile, nil, 0o600); err != nil {
		return exitError, "cannot create PROCTOR_ENV_FILE: " + err.Error()
	}
	if err := os.WriteFile(filepath.Join(l.home, upMarker), nil, 0o600); err != nil {
		os.Remove(l.envFile)
		return exitError, "cannot mark the instance as started: " + err.Error()
	}
	group, err := lifecycle.HoldGroup()
	if err != nil {
		os.Remove(l.envFile)
		return exitError, err.Error()
	}
	l.group = group
	l.run.Up = runScript(ctx, group, l.s.up, l.s.workDir, filepath.Join(l.home, "up.log"), timeout, l.vars)
	if why := l.run.Up.failure("up", append(envFileValues(l.envFile), hidden...)); why != "" {
		return exitError, why + "; see " + l.run.Up.Log
	}
	return exitOK, ""
}

func (l *instanceLife) stopDown(ctx context.Context, timeout time.Duration, hidden []string) string {
	defer os.Remove(l.envFile)
	l.run.Down = runScript(context.WithoutCancel(ctx), l.group, l.s.down, l.s.workDir, filepath.Join(l.home, "down.log"), timeout, l.vars)
	left, err := l.group.Stop()
	l.run.LeftRunning = left
	if err != nil {
		l.run.LeftRunning = append(l.run.LeftRunning, err.Error())
	}
	if why := l.run.Down.failure("down", append(envFileValues(l.envFile), hidden...)); why != "" {
		return why + "; it may have left containers, processes or files behind; see " + l.run.Down.Log
	}
	_ = os.Remove(filepath.Join(l.home, upMarker))
	return ""
}

type keptRecord struct {
	Checkout string `json:"checkout"`
	Config   string `json:"config"`
	Since    string `json:"since"`
}

func (l *instanceLife) keepUp(config string) error {
	data, err := json.MarshalIndent(keptRecord{Checkout: l.s.checkout, Config: config, Since: time.Now().UTC().Format(time.RFC3339)}, "", "  ")
	if err == nil {
		err = writePrivate(filepath.Join(l.home, keptFile), append(data, '\n'))
	}
	if err != nil {
		return fmt.Errorf("cannot record the instance as kept up: %w", err)
	}
	l.run.left = l.group.Leave()
	l.run.Kept = true
	return nil
}

func readKept(home string) (*keptRecord, error) {
	f, err := os.OpenFile(filepath.Join(home, keptFile), os.O_RDONLY|noFollow, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s isn't a regular file", f.Name())
	}
	data, err := io.ReadAll(io.LimitReader(f, maxKeptBytes))
	if err != nil {
		return nil, err
	}
	var k keptRecord
	if err := json.Unmarshal(data, &k); err != nil {
		return nil, fmt.Errorf("%s: %v", f.Name(), err)
	}
	return &k, nil
}

func keptAt(base string) func(int) bool {
	return func(i int) bool {
		_, err := os.Lstat(filepath.Join(base, strconv.Itoa(i), keptFile))
		return !errors.Is(err, fs.ErrNotExist)
	}
}

func dropKept(home string) {
	_ = os.Remove(filepath.Join(home, keptFile))
}

func instanceFlagRefusal(n int) string {
	if n < 1 || n > maxSlots {
		return fmt.Sprintf("--instance must be from 1 to %d, the instance numbers a project's runs share (%s)", maxSlots, keptRule)
	}
	return ""
}

func configFlag(config string) string {
	if config == defaultConfig {
		return ""
	}
	return " -c " + shellWord(config)
}

func shellWord(s string) string {
	if s != "" && strings.Trim(s, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_-./=:,+@") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func instanceBinding(binding string, rep *integrity.Report) (int, bool) {
	real := realPath(binding)
	tmp, err := filepath.Abs(os.TempDir())
	if err == nil {
		if t, err := filepath.EvalSymlinks(tmp); err == nil {
			tmp = t
		}
	}
	root := filepath.Join(tmp, instancesBase)
	if rel, err := filepath.Rel(root, real); err == nil && filepath.IsLocal(rel) {
		parts := strings.Split(rel, string(filepath.Separator))
		if len(parts) >= 3 {
			if n, err := strconv.Atoi(parts[1]); err == nil && n >= 1 && n <= maxSlots {
				return n, true
			}
		}
	}
	if rep.Config == nil || rep.Config.Environment == nil {
		return 0, false
	}
	prefix := rep.Config.InstancePrefix()
	base := filepath.Join(root, model.InstanceBase(prefix))
	for i := 1; i <= maxSlots; i++ {
		in := model.NewInstance(prefix, i)
		in.Dir = filepath.Join(base, strconv.Itoa(i), "state")
		if realPath(in.Text(rep.Config.Environment.BindingTemplate())) == real {
			return i, true
		}
	}
	return 0, false
}

func instanceBindingRefusal(command, binding string, n int) string {
	return fmt.Sprintf("--binding %s is where the environment's up script writes the binding of instance %d; with --binding, ${instance.index}, ${instance.name} and ${instance.dir} are instance 1's values and a new empty folder, not instance %d's, so a check scoped by them can look at another stack or at nothing and pass without looking: run proctor %s --instance %d instead (%s)", binding, n, n, command, n, keptRule)
}

func realPath(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return filepath.Clean(p)
	}
	if r, err := filepath.EvalSymlinks(abs); err == nil {
		return r
	}
	if d, err := filepath.EvalSymlinks(filepath.Dir(abs)); err == nil {
		return filepath.Join(d, filepath.Base(abs))
	}
	return abs
}
