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
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol/duration"
	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/integrity"
	"proctor/internal/lifecycle"
	"proctor/internal/model"
	"proctor/internal/runlog"
)

const (
	keptFile     = "kept.json"
	keptRule     = "ENV-06"
	maxKeptBytes = 64 << 10
	slotPoll     = 250 * time.Millisecond
	waitShown    = 100 * time.Millisecond
	prepareLock  = "prepare.lock"
	runDirEnd    = ".run"
	slotsProblem = "instance slots: "
)

type envPlace struct {
	base, here, shared, run string
}

func openEnvPlace(ctx context.Context, prefix, repoDir string) (envPlace, string, error) {
	var p envPlace
	var err error
	if p.base, err = instancesFolder(ctx, prefix, repoDir); err != nil {
		return p, "instance folders: ", err
	}
	if p.here, err = checkoutFolder(ctx, p.base, repoDir); err != nil {
		return p, "instance folders: ", err
	}
	p.shared = filepath.Join(p.here, sharedDir)
	if err = privateFolder(p.shared); err != nil {
		return p, "the shared folder: ", err
	}
	return p, "", nil
}

func (p *envPlace) startRun(slots *lifecycle.Slots) error {
	p.run = runFolder(p.base, slots.Indexes[0])
	return freshFolder(p.run)
}

func runFolder(base string, number int) string {
	return filepath.Join(base, model.InstanceNumber(number)+runDirEnd)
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
		binding: model.InstanceBinding, prefix: rep.Config.InstancePrefix(), env: lifecycle.ScriptEnv}
}

func waitingForPrepare(who string, stderr io.Writer) lifecycle.Notice {
	return lifecycle.Notice{
		Waiting: func() {
			fmt.Fprintf(stderr, "%s: waiting for another run of this project to end its prepare script, since only one runs prepare at a time\n", who)
		},
		Over: func(waited time.Duration) { sayWaitOver(who, stderr, waited) },
	}
}

func sayWaitOver(who string, stderr io.Writer, waited time.Duration) {
	fmt.Fprintf(stderr, "%s: the wait is over, after %s\n", who, duration.Format(waited.Round(waitShown)))
}

func (p envPlace) prepare(ctx context.Context, s envScripts, count int, timeout time.Duration, hidden []string, notice lifecycle.Notice) (run *scriptRun, waited time.Duration, problem string) {
	if s.prepare == "" {
		return nil, 0, ""
	}
	began := time.Now()
	release, err := lifecycle.LockInTurn(ctx, filepath.Join(p.base, prepareLock), notice)
	waited = time.Since(began)
	if err != nil {
		return nil, waited, "the prepare script couldn't take its lock: " + err.Error()
	}
	defer release()
	sr := runScript(ctx, nil, s.prepare, s.workDir, filepath.Join(p.here, "prepare.log"), upLimit(timeout),
		s.env("PROCTOR_INSTANCES="+strconv.Itoa(count), lifecycle.SharedDirVar+"="+p.shared, lifecycle.RunDirVar+"="+p.run, lifecycle.CheckoutVar+"="+s.checkout))
	if why := sr.failure("prepare", hidden); why != "" {
		return sr, waited, why + "; see " + sr.Log
	}
	return sr, waited, ""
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
	home := slotHome(p.base, slot)
	in := model.NewInstance(s.prefix, slot)
	in.Dir = filepath.Join(home, "state")
	envFile := filepath.Join(home, "env")
	vars := s.env("PROCTOR_INSTANCE="+strconv.Itoa(slot), "PROCTOR_INSTANCES="+strconv.Itoa(count), "PROCTOR_INSTANCE_NAME="+in.Name,
		"PROCTOR_INSTANCE_DIR="+in.Dir, lifecycle.EnvFileVar+"="+envFile, lifecycle.SharedDirVar+"="+p.shared,
		lifecycle.CheckoutVar+"="+s.checkout)
	run.Index, run.Name, run.Dir, run.Logs = in.Index, in.Name, lifecycle.ShownPath(in.Dir), lifecycle.ShownPath(home)
	return &instanceLife{p: p, s: s, in: in, home: home, envFile: envFile, vars: vars, run: run}
}

func (l *instanceLife) recoverDown(ctx context.Context, timeout time.Duration, hidden []string) error {
	kept := filepath.Join(l.p.base, model.InstanceNumber(l.in.Index)+"."+recoverLog)
	l.run.Recovered = runScript(context.WithoutCancel(ctx), nil, l.s.down, l.s.workDir, kept, downLimit(timeout), l.vars)
	hide := append(lifecycle.EnvFileSecrets(l.envFile), hidden...)
	if err := homeFolder(l.home, l.in.Dir, kept); err != nil {
		return fmt.Errorf("%w; the down script it ran first logged to %s", err, lifecycle.ShownPath(kept))
	}
	l.run.Recovered.Log = lifecycle.ShownPath(filepath.Join(l.home, recoverLog))
	l.run.Recovered.failure("down", hide)
	return nil
}

func (l *instanceLife) startUp(ctx context.Context, timeout time.Duration, hidden []string) (int, string) {
	if err := os.WriteFile(l.envFile, nil, 0o600); err != nil {
		return exitError, "cannot create PROCTOR_ENV_FILE: " + err.Error()
	}
	if err := os.WriteFile(filepath.Join(l.home, upMarker), []byte(l.s.checkout+"\n"), 0o600); err != nil {
		return exitError, withLeft(fmt.Errorf("cannot mark the instance as started: %w", err), l.dropEnvFile()).Error()
	}
	group, err := lifecycle.HoldGroup()
	if err != nil {
		return exitError, withLeft(err, l.dropEnvFile()).Error()
	}
	l.group = group
	l.run.Up = runScript(ctx, group, l.s.up, l.s.workDir, filepath.Join(l.home, "up.log"), upLimit(timeout), slices.Concat(l.vars, []string{lifecycle.RunDirVar + "=" + l.p.run}))
	if why := l.run.Up.failure("up", append(lifecycle.EnvFileSecrets(l.envFile), hidden...)); why != "" {
		return exitError, why + "; see " + l.run.Up.Log
	}
	return exitOK, ""
}

func (l *instanceLife) stopDown(ctx context.Context, timeout time.Duration, hidden []string) (problem string) {
	defer func() {
		if err := l.dropEnvFile(); err != nil {
			problem = strings.TrimPrefix(problem+"; "+err.Error(), "; ")
		}
	}()
	l.run.Down = runScript(context.WithoutCancel(ctx), l.group, l.s.down, l.s.workDir, filepath.Join(l.home, "down.log"), downLimit(timeout), l.vars)
	left, err := l.group.Stop()
	l.run.LeftRunning = left
	if err != nil {
		l.run.LeftRunning = append(l.run.LeftRunning, err.Error())
	}
	if why := l.run.Down.failure("down", append(lifecycle.EnvFileSecrets(l.envFile), hidden...)); why != "" {
		return why + "; it may have left containers, processes or files behind; see " + l.run.Down.Log
	}
	marker := filepath.Join(l.home, upMarker)
	if err := os.Remove(marker); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "down passed, but the record that the instance is up couldn't be removed (" + err.Error() + "), so the next run on this instance runs down again first; remove " + marker
	}
	return ""
}

func (l *instanceLife) dropEnvFile() error {
	if err := os.Remove(l.envFile); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("PROCTOR_ENV_FILE, which can hold secrets, couldn't be removed (%w); remove %s", err, l.envFile)
	}
	return nil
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
		_, err := os.Lstat(filepath.Join(slotHome(base, i), keptFile))
		return !errors.Is(err, fs.ErrNotExist)
	}
}

func dropKept(home string) error {
	record := filepath.Join(home, keptFile)
	if err := os.Remove(record); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("the record that the instance is kept up couldn't be removed (%w), so later runs still pass it over; remove %s", err, record)
	}
	return nil
}

func upLimit(d time.Duration) lifecycle.Limit {
	return lifecycle.Limit{Time: d, Flag: "--up-timeout"}
}

func downLimit(d time.Duration) lifecycle.Limit {
	return lifecycle.Limit{Time: d, Flag: "--down-timeout"}
}

func instanceFlagRefusal(flag string, n int) string {
	if n < 1 || n > model.MaxSlots {
		return fmt.Sprintf("--%s must be from 1 to %d, the instance numbers a project's runs share (%s)", flag, model.MaxSlots, keptRule)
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

func slotHome(base string, slot int) string {
	return filepath.Join(base, model.InstanceNumber(slot))
}

func acquireSlot(ctx context.Context, base string, n int, notices io.Writer) (*lifecycle.Slots, bool, error) {
	pruneCheckouts(ctx, base, notices)
	return lifecycle.AcquireSlot(ctx, base, n)
}

func notKept(n int) string {
	return fmt.Sprintf("instance %d isn't kept up: start it with proctor env up --instance %d; proctor env status lists the instances that are up (%s)", n, n, keptRule)
}

func takeKept(ctx context.Context, base string, n int, notices io.Writer) (*lifecycle.Slots, int, string) {
	slots, busy, err := acquireSlot(ctx, base, n, notices)
	switch {
	case err != nil:
		return nil, exitError, slotsProblem + err.Error()
	case busy:
		return nil, exitError, fmt.Sprintf("instance %d is in use by another run of this project; wait for it to finish", n)
	}
	if !keptAt(base)(n) {
		slots.Release()
		return nil, exitInvalid, notKept(n)
	}
	return slots, exitOK, ""
}

type slotRequest struct {
	who, need, config string
	count             func() (most, least int)
	limit             int
	waits             bool
}

func takeSlots(ctx context.Context, base string, r slotRequest, notices io.Writer) (slots *lifecycle.Slots, code int, problem string) {
	pruneCheckouts(ctx, base, notices)
	var turn *lifecycle.Turn
	if r.waits {
		var err error
		if turn, err = lifecycle.TakeTurn(ctx, filepath.Join(base, lifecycle.NumbersTurn)); err != nil {
			return nil, exitError, slotsProblem + err.Error()
		}
		defer func() {
			if err := turn.Leave(); err != nil && slots != nil {
				slots.Release()
				slots, code, problem = nil, exitError, slotsProblem+err.Error()
			}
		}()
	}
	began, waited := time.Now(), false
	for {
		most, least := r.count()
		slots, err := lifecycle.AcquireSlots(ctx, base, most, least, r.limit, keptAt(base), turn)
		var short *lifecycle.Shortage
		switch {
		case errors.As(err, &short):
		case err != nil:
			return nil, exitError, slotsProblem + err.Error()
		default:
			if waited {
				slots.Waited = time.Since(began)
				runlog.From(ctx).Info("instance numbers taken after a wait", "instances", slots.Indexes, "waited_ms", slots.Waited.Milliseconds())
				sayWaitOver(r.who, notices, slots.Waited)
			}
			return slots, exitOK, ""
		}
		if !r.waits || short.Limit-len(short.Kept) < least {
			return nil, exitInvalid, capRefusal(short, r.config, r.need)
		}
		if !waited {
			waited = true
			runlog.From(ctx).Info("waiting for instance numbers", "held_by_runs", short.Busy, "kept_up", short.Kept, "ahead", short.Ahead)
			why := []string{}
			if held := holders(short); len(held) > 0 {
				why = append(why, andList(held))
			}
			if short.Ahead > 0 {
				why = append(why, fmt.Sprintf("%s %s waited longer", plural.Count(short.Ahead, "other run"), plural.Word(short.Ahead, "has", "have")))
			}
			fmt.Fprintf(notices, "%s: waiting: %s, and %s: %s\n", r.who, r.need, freeNumbers(short), safe(strings.Join(why, "; ")))
		}
		select {
		case <-ctx.Done():
			return nil, exitError, "the wait for a free instance number was interrupted"
		case <-time.After(slotPoll):
		}
	}
}

func exactly(n int) func() (most, least int) {
	return func() (int, int) { return n, n }
}

func capRefusal(s *lifecycle.Shortage, config, need string) string {
	return instanceLimitRefusal(need+", and "+freeNumbers(s), config, s.Limit, ", and "+andList(holders(s)), "free a number")
}

func holders(s *lifecycle.Shortage) []string {
	var held []string
	switch len(s.Kept) {
	case 0:
	case 1:
		n := s.Kept[0]
		held = append(held, fmt.Sprintf("instance %d is kept up (proctor run --reuse-instance %d runs against it, and proctor env down --instance %d stops it)", n, n, n))
	default:
		held = append(held, numbered(s.Kept)+" kept up (proctor run --reuse-instance N runs against one, and proctor env down --instance N stops it)")
	}
	if len(s.Busy) > 0 {
		held = append(held, numbered(s.Busy)+" held by another run of this project on this machine until it ends")
	}
	return held
}

func freeNumbers(s *lifecycle.Shortage) string {
	free := 0
	if n := s.Limit - len(s.Kept) - len(s.Busy); n > 0 {
		free = n
	}
	if free == 0 {
		return fmt.Sprintf("none of 1 to %d is free", s.Limit)
	}
	return fmt.Sprintf("only %d of 1 to %d %s free", free, s.Limit, plural.Word(free, "is", "are"))
}

func numbered(ns []int) string {
	parts := make([]string, len(ns))
	for i, n := range ns {
		parts[i] = strconv.Itoa(n)
	}
	if len(ns) == 1 {
		return "instance " + parts[0] + " is"
	}
	return "instances " + andList(parts) + " are"
}
