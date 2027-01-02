package commands

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"proctor/internal/lifecycle"
	"proctor/internal/runlog"
	"proctor/internal/runner"
)

const (
	logFlag   = "log"
	logFailed = "failed"
	logAlways = "always"
	logOff    = "off"

	homeFolderName = ".proctor"
	logsFolderName = "logs"
	logTimeFormat  = "20060102T150405.000Z"
	logIDBytes     = 6

	logsKeptBytes = 1 << 30
	loadEvery     = 10 * time.Second
)

var logName = regexp.MustCompile(`^\d{8}T\d{6}\.\d{3}Z-(run|prove|mutate|discover)-[0-9a-f]{12}\.jsonl$`)

type runLog struct {
	who, command string
	keep         string
	stdout       io.Writer
	stderr       io.Writer
	log          *runlog.Log
	scrub        *runner.SharedScrub
	logger       *slog.Logger
	path         string
	began        time.Time
	problem      error
	stopLoad     func()
	tally        atomic.Pointer[tally]
}

type logChoice struct {
	keep string
	flag *pflag.Flag
}

func addLogFlag(cmd *cobra.Command, c *logChoice) {
	cmd.Flags().StringVar(&c.keep, logFlag, logFailed, "keep a log of what this command did in ~/.proctor/logs: failed keeps it only when the command doesn't pass, always keeps it, off writes none; without the flag none is written when CI or GITHUB_ACTIONS is set")
	c.flag = cmd.Flags().Lookup(logFlag)
}

func (c logChoice) problem() string {
	if slices.Contains([]string{logFailed, logAlways, logOff}, c.keep) {
		return ""
	}
	return fmt.Sprintf("--%s takes failed, always or off, got %q", logFlag, c.keep)
}

func newRunLog(command string, c logChoice, stdout, stderr io.Writer) *runLog {
	if !c.flag.Changed && ciVariable() != "" {
		c.keep = logOff
	}
	return &runLog{who: "proctor " + command, command: command, keep: c.keep, stdout: stdout, stderr: stderr}
}

func (r *runLog) start(ctx context.Context, repoDir, config string) context.Context {
	if r.keep == logOff {
		return ctx
	}
	id, file, err := createLog(r.command, repoDir)
	if err != nil {
		r.problem = err
		return ctx
	}
	r.path, r.began = file.Name(), time.Now()
	r.scrub = runner.NewSharedScrub()
	r.log = runlog.New(file, r.scrub.CleanLogged)
	r.scrub.Tell(func(l runner.Learned) { r.log.Hide(slices.Concat(l.Values, l.Pairs, l.Numbers)) })
	r.scrub.LearnTexts(runner.SensitiveValues(os.Environ()))
	r.logger = slog.New(r.log.Handler()).With("run", id)
	ctx = runlog.Into(ctx, r.logger, r.scrub.LearnTexts)
	r.logger.Info("command started", "version", Version, "command", os.Args, "folder", repoDir, "config", config, "pid", os.Getpid(),
		"platform", thisPlatform(), "cores", runtime.NumCPU(), "gomaxprocs", runtime.GOMAXPROCS(0))
	r.watch(ctx)
	return ctx
}

func (r *runLog) watch(ctx context.Context) {
	interrupted, ended := ctx.Done(), make(chan struct{})
	var wg sync.WaitGroup
	r.noteLoad()
	wg.Go(func() {
		tick := time.NewTicker(loadEvery)
		defer tick.Stop()
		for {
			select {
			case <-ended:
				if interrupted != nil && ctx.Err() != nil {
					r.noteInterrupt(ctx)
				}
				return
			case <-interrupted:
				r.noteInterrupt(ctx)
				interrupted = nil
			case <-tick.C:
				r.noteLoad()
			}
		}
	})
	r.stopLoad = func() { close(ended); wg.Wait() }
}

func (r *runLog) noteInterrupt(ctx context.Context) {
	r.logger.Warn("command interrupted", "why", context.Cause(ctx).Error())
}

func (r *runLog) refused(why ...string) {
	if r.logger != nil {
		r.logger.Warn("command can't go on", "why", why)
	}
}

func (r *runLog) panicked(v any) {
	if r.logger != nil {
		r.logger.Error("Proctor failed internally", "panic", fmt.Sprint(v), "stack", string(debug.Stack()))
	}
}

func (r *runLog) noteLoad() {
	log := r.logger.With("goroutines", runtime.NumGoroutine())
	load, loadErr := lifecycle.LoadAverage()
	available, memoryErr := lifecycle.AvailableMemory()
	if err := errors.Join(loadErr, memoryErr); err != nil {
		log = log.With("error", err.Error())
	}
	log.Info("computer", "load", load, "available_mb", available>>20)
	if t := r.tally.Load(); t != nil {
		r.logger.Log(context.Background(), runlog.Kept(slog.LevelInfo), "progress", t.fields()...)
	}
}

func (r *runLog) end(code int) {
	notWritten := unwritten(r.stdout, r.stderr)
	if notWritten {
		code = runner.WorseExit(code, exitError)
	}
	if r.log != nil {
		r.stopLoad()
		r.logger.Log(context.Background(), runlog.Kept(endLevel(code)), "command ended", "exit_code", code, "output_not_written", notWritten, "duration_ms", time.Since(r.began).Milliseconds())
	}
	wanted, kept := r.keep == logAlways || r.keep == logFailed && code != exitOK, false
	if r.log != nil {
		kept, r.problem = r.log.End(wanted)
	}
	switch {
	case !kept && r.problem == nil, r.log == nil && !wanted:
	case !wanted:
		fmt.Fprintf(r.stderr, "%s: the log of this run, %s, couldn't be removed: %s\n", r.who, lifecycle.ShownPath(r.path), safe(r.problem.Error()))
	case !kept:
		fmt.Fprintf(r.stderr, "%s: this run has no log: %s\n", r.who, safe(r.problem.Error()))
	case r.problem != nil:
		fmt.Fprintf(r.stderr, "%s: the log of this run, %s, isn't complete: %s\n", r.who, lifecycle.ShownPath(r.path), safe(r.problem.Error()))
	default:
		fmt.Fprintf(r.stderr, "%s: the log of this run is %s\n", r.who, lifecycle.ShownPath(r.path))
	}
}

func endLevel(code int) slog.Level {
	if code == exitOK {
		return slog.LevelInfo
	}
	return slog.LevelWarn
}

func (r *runLog) runScrub() *runner.SharedScrub {
	sh := runner.NewSharedScrub()
	if r.scrub != nil {
		sh.Tell(r.scrub.Learn)
	}
	return sh
}

func createLog(command, repoDir string) (id string, file *os.File, err error) {
	dir, err := logsFolder(repoDir)
	if err != nil {
		return "", nil, err
	}
	if err := removeOldLogs(dir); err != nil {
		return "", nil, fmt.Errorf("removing old logs from %s: %w", lifecycle.ShownPath(dir), err)
	}
	random := make([]byte, logIDBytes)
	if _, err := rand.Read(random); err != nil {
		return "", nil, err
	}
	id = hex.EncodeToString(random)
	file, err = lifecycle.CreateHeld(filepath.Join(dir, time.Now().UTC().Format(logTimeFormat)+"-"+command+"-"+id+".jsonl"))
	return id, file, err
}

func logsFolder(repoDir string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(home)
	if err != nil {
		return "", fmt.Errorf("the home folder: %w", err)
	}
	if real, err = filepath.Abs(real); err != nil {
		return "", err
	}
	root, err := repoRoot(repoDir)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(real, homeFolderName, logsFolderName)
	if insideRepo(real, dir, root) {
		return "", fmt.Errorf("%s is inside the repository, and a run never changes the checkout", lifecycle.ShownPath(dir))
	}
	for _, p := range []string{filepath.Dir(dir), dir} {
		if err := privateFolder(p); err != nil {
			return "", err
		}
	}
	return dir, nil
}

type oldLog struct {
	path string
	size int64
}

func removeOldLogs(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var logs []oldLog
	total := int64(0)
	for _, e := range entries {
		if !logName.MatchString(e.Name()) || !e.Type().IsRegular() {
			continue
		}
		fi, err := e.Info()
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		logs = append(logs, oldLog{filepath.Join(dir, e.Name()), fi.Size()})
		total += fi.Size()
	}
	slices.SortFunc(logs, func(a, b oldLog) int { return cmp.Compare(a.path, b.path) })
	for _, l := range logs {
		if total <= logsKeptBytes-runlog.MaxBytes {
			break
		}
		removed, err := lifecycle.RemoveUnheld(l.path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if removed || err != nil {
			total -= l.size
		}
	}
	return nil
}
