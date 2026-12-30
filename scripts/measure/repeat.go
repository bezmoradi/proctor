package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	runFolder      = "{}"
	farTimes       = 2
	farAtLeast     = time.Second
	enoughForFar   = 10
	mostSnapshots  = 120
	defaultRepeats = 100
	forever        = 1 << 40
	ownSignalWait  = time.Second
)

type repeated struct {
	folder string
	ended  ended
}

type repeater struct {
	p      program
	keep   string
	record string

	mu    sync.Mutex
	runs  int
	walls []float64
	open  []repeated
	odd   int
}

func repeat(ctx context.Context, args []string) (int, error) {
	times, during, lanes, limit, recording, keep := 0, time.Duration(0), 1, 10*time.Minute, false, ""
	args, err := parse("repeat", args, func(f *flag.FlagSet) {
		f.Func("times", "", func(text string) error {
			var err error
			if times, err = strconv.Atoi(text); err == nil && times < 1 {
				err = errors.New("it is at least 1")
			}
			return err
		})
		f.DurationVar(&during, "for", during, "")
		f.IntVar(&lanes, "lanes", lanes, "")
		f.DurationVar(&limit, "limit", limit, "")
		f.BoolVar(&recording, "record", recording, "")
		f.StringVar(&keep, "keep", keep, "")
	})
	if err != nil {
		return 0, err
	}
	if keep == "" || len(args) == 0 || lanes < 1 || during < 0 {
		return 0, errUsage
	}
	switch {
	case times > 0 && during > 0:
		return 0, errors.New("-times and -for: give only one of them")
	case during > 0:
		times = forever
	case times == 0:
		times = defaultRepeats
	}
	if recording && project.recorded == "" {
		return 0, errors.New("-record: this project has no program whose calls are kept")
	}
	if keep, err = unusedFolder(keep); err != nil {
		return 0, err
	}
	root, err := repository(ctx)
	if err != nil {
		return 0, err
	}
	if strings.Contains(args[0], "/") && !filepath.IsAbs(args[0]) {
		args[0] = filepath.Join(root, args[0])
	}
	if args[0], err = exec.LookPath(args[0]); err != nil {
		return 0, err
	}
	r := &repeater{p: program{args: args, dir: root, limit: limit, patient: true}, keep: keep}
	if recording {
		if r.record, err = exec.LookPath(project.recorded); err != nil {
			return 0, err
		}
		if filepath.Base(args[0]) == project.recorded {
			args[0] = project.recorded
		}
	}
	if err := os.MkdirAll(keep, 0o750); err != nil {
		return 0, err
	}
	began, loadBefore := time.Now(), load(ctx)
	var (
		wg     sync.WaitGroup
		caught = make(chan error, lanes)
	)
	for range lanes {
		wg.Go(func() {
			for ctx.Err() == nil && (during == 0 || time.Since(began) < during) {
				n := r.next(times)
				if n == 0 {
					return
				}
				if err := r.one(ctx, n); err != nil {
					caught <- err
					return
				}
			}
		})
	}
	wg.Wait()
	close(caught)
	for lost := range caught {
		if !errors.Is(lost, context.Canceled) {
			err = errors.Join(err, lost)
		}
	}
	if len(r.walls) == 0 {
		return 0, errors.Join(err, errors.New("it ended before any run did"))
	}
	code, finishErr := r.finish(ctx, loadBefore)
	return code, errors.Join(err, finishErr)
}

func unusedFolder(path string) (string, error) {
	path, err := absolute(path)
	if err != nil {
		return "", err
	}
	found, err := os.ReadDir(path)
	if errors.Is(err, fs.ErrNotExist) {
		return path, nil
	}
	if err == nil && len(found) > 0 {
		err = fmt.Errorf("-keep %s isn't empty, and what this keeps must not mix with what is there", path)
	}
	return path, err
}

func (r *repeater) next(times int) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.runs == times {
		return 0
	}
	r.runs++
	return r.runs
}

func (r *repeater) far() (time.Duration, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return farFrom(r.walls), len(r.walls) >= enoughForFar
}

func farFrom(walls []float64) time.Duration {
	if len(walls) == 0 {
		return 0
	}
	usual := time.Duration(median(walls) * float64(time.Second))
	return max(farTimes*usual, usual+farAtLeast)
}

func (r *repeater) one(ctx context.Context, n int) error {
	folder := filepath.Join(r.keep, fmt.Sprintf("run-%05d", n))
	scratch := filepath.Join(folder, "tmp")
	if err := os.MkdirAll(scratch, 0o750); err != nil {
		return err
	}
	p := r.p
	p.args = nil
	for _, a := range r.p.args {
		p.args = append(p.args, strings.ReplaceAll(a, runFolder, folder))
	}
	p.out, p.err = filepath.Join(folder, "out"), filepath.Join(folder, "err")
	p.env = []string{"TMPDIR=" + scratch, "PROCTOR_NO_UPDATE_CHECK=1"}
	if r.record != "" {
		first := filepath.Join(folder, "bin")
		if err := placeRecorder(first, r.record); err != nil {
			return err
		}
		p.env = append(p.env, "PATH="+first+string(os.PathListSeparator)+os.Getenv("PATH"))
		if p.args[0] == project.recorded {
			p.args[0] = filepath.Join(first, project.recorded)
		}
	}
	p.watch = func(ctx context.Context, pid int) { r.watch(ctx, pid, filepath.Join(folder, "processes")) }
	e, err := p.run(ctx)
	if err != nil {
		return errors.Join(err, os.RemoveAll(folder))
	}
	far, known := r.far()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.walls = append(r.walls, e.wall.Seconds())
	done := repeated{folder, e}
	if failed(e) || !known || e.wall > far {
		r.open = append(r.open, done)
		return nil
	}
	return os.RemoveAll(folder)
}

func failed(e ended) bool { return e.code != 0 || e.signal != 0 || e.overLimit }

func (r *repeater) watch(ctx context.Context, pid int, path string) {
	began := time.Now()
	for shown := 0; shown < mostSnapshots; {
		pause(ctx, time.Second)
		if ctx.Err() != nil {
			return
		}
		far, known := r.far()
		if !known || time.Since(began) < far {
			continue
		}
		shown++
		var text strings.Builder
		fmt.Fprintf(&text, "after %s: pid, parent, processor time, state, command\n", time.Since(began).Round(time.Millisecond))
		for _, p := range descendants(pid) {
			fmt.Fprintln(&text, "  "+p.line)
		}
		if err := appendTo(path, text.String()); err != nil {
			fmt.Fprintf(os.Stderr, "measure: %v\n", err)
		}
	}
}

func appendTo(path, text string) error {
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = file.WriteString(text)
	return errors.Join(err, file.Close())
}

func (r *repeater) finish(ctx context.Context, loadBefore string) (int, error) {
	far := farFrom(r.walls)
	for _, one := range r.open {
		long := one.ended.wall > far && len(r.walls) >= enoughForFar
		if !failed(one.ended) && !long {
			if err := os.RemoveAll(one.folder); err != nil {
				return 0, err
			}
			continue
		}
		r.odd++
		why := one.ended.String()
		if long {
			why += ", far longer than the others"
		}
		fmt.Printf("%s: %s after %.2f s\n", one.folder, why, one.ended.wall.Seconds())
	}
	fmt.Printf("%d runs, %s s; %d failed or took over %.2f s; %s before, %s after\n", len(r.walls), spread(r.walls), r.odd, far.Seconds(), loadBefore, load(context.WithoutCancel(ctx)))
	if len(r.walls) < enoughForFar {
		fmt.Printf("Fewer than %d runs don't show what is usual, so none was judged by its time.\n", enoughForFar)
	}
	if r.odd > 0 {
		return exitFindings, nil
	}
	return exitClean, nil
}

func placeRecorder(folder, real string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(folder, "calls"), 0o750); err != nil {
		return err
	}
	if err := copyProgram(self, filepath.Join(folder, project.recorded)); err != nil {
		return err
	}
	if real, err = filepath.Abs(real); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(folder, "real"), []byte(real), 0o600)
}

func copyProgram(from, to string) error {
	if err := os.Link(from, to); err == nil {
		return nil
	}
	text, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	return os.WriteFile(to, text, 0o755)
}

func record() error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	real, err := os.ReadFile(filepath.Join(filepath.Dir(self), "real"))
	if err != nil {
		return err
	}
	folder, err := os.MkdirTemp(filepath.Join(filepath.Dir(self), "calls"), time.Now().Format("150405.000-"))
	if err != nil {
		return err
	}
	stdout, outErr := os.Create(filepath.Join(folder, "out"))
	stderr, errErr := os.Create(filepath.Join(folder, "err"))
	where, dirErr := os.Getwd()
	if err := errors.Join(outErr, errErr, dirErr); err != nil {
		return err
	}
	cmd := exec.Command(string(real), os.Args[1:]...)
	cmd.Stdin = os.Stdin
	cmd.Stdout, cmd.Stderr = both{os.Stdout, stdout}, both{os.Stderr, stderr}
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT)
	began := time.Now()
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() {
		for s := range signals {
			if number, ok := s.(syscall.Signal); ok {
				signalOne(cmd.Process.Pid, number)
			}
		}
	}()
	waitErr := cmd.Wait()
	status, err := statusOf(cmd.ProcessState)
	if err != nil {
		return err
	}
	text, err := json.MarshalIndent(map[string]any{
		"args": cmd.Args, "folder": where, "began": began, "seconds": time.Since(began).Seconds(), "ended": cmd.ProcessState.String(),
	}, "", "  ")
	if err != nil {
		return err
	}
	if err := errors.Join(os.WriteFile(filepath.Join(folder, "call.json"), text, 0o600), stdout.Close(), stderr.Close()); err != nil {
		return err
	}
	if _, isExit := errors.AsType[*exec.ExitError](waitErr); waitErr != nil && !isExit {
		return waitErr
	}
	if status.Signaled() {
		signal.Reset(status.Signal())
		signalOne(os.Getpid(), status.Signal())
		time.Sleep(ownSignalWait)
	}
	os.Exit(status.ExitStatus())
	return nil
}

type both struct{ shown, kept *os.File }

func (b both) Write(p []byte) (int, error) {
	if _, err := b.kept.Write(p); err != nil {
		return 0, err
	}
	return b.shown.Write(p)
}
