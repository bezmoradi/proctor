package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const usage = `usage: go run -C scripts/measure . TOOL [FLAGS] ...

  compare [-rounds N] OLD NEW WORK...
          do WORK in turn with the builds of two commits: time, processor time, memory, allocations
  profile [-keep DIR] COMMIT WORK...
          where the program spends its processor time, its allocations and its waiting during WORK
  coverage -keep DIR [-- RUN-FLAGS...]
          run the scenarios proctor run's flags choose, or all, and list the functions nothing reached
  race    [-only IDS]
          run scenarios with programs built with Go's race detector; project.go names the ones it runs without -only
  leak    [-only IDS] -keep DIR
          do more and more work, and say what goroutines, open files and memory stay behind
  fuzz    [-kind KIND] [-seed N] [-count N | -for TIME] [-lanes N] -keep DIR
          give the program broken input, of each kind project.go names
  repeat  [-times N | -for TIME] [-lanes N] [-limit TIME] [-record] -keep DIR COMMAND...
          run a command many times in the checkout, and keep everything the runs that fail or take far longer left

DIR is an absolute path. docs/development.md describes each one.
`

const (
	exitClean    = 0
	exitFindings = 1
	exitCantRun  = 2
)

var errUsage = errors.New("usage")

type tool func(ctx context.Context, args []string) (code int, err error)

var tools = map[string]tool{
	"compare":  compare,
	"profile":  profile,
	"coverage": coverage,
	"race":     race,
	"leak":     leak,
	"fuzz":     fuzz,
	"repeat":   repeat,
}

type details struct {
	programs    []string
	start       func(ctx context.Context, c *copied) error
	work        func(ctx context.Context, c *copied, args []string) (ended, error)
	config      string
	race        []string
	leak        []string
	longer      func(ctx context.Context, c *copied, units int, look func() error) (ended, error)
	keeps       map[string][]string
	comeAndGo   []string
	withoutRace []string
	broken      *breaking
	recorded    string
}

func (d details) startOrUp(ctx context.Context, c *copied) error {
	if d.start == nil {
		return startSuite(ctx, c)
	}
	return d.start(ctx, c)
}

func (d details) workOrRun(ctx context.Context, c *copied, args []string) (ended, error) {
	if d.work == nil {
		return suiteWork(ctx, c, args)
	}
	return d.work(ctx, c, args)
}

func standInFor(name string) (func() error, bool) {
	if project.recorded != "" && name == project.recorded {
		return record, true
	}
	if project.broken == nil {
		return nil, false
	}
	standIn, ok := project.broken.standIns[name]
	return standIn, ok
}

func main() {
	if standIn, ok := standInFor(filepath.Base(os.Args[0])); ok {
		if err := standIn(); err != nil {
			fmt.Fprintf(os.Stderr, "measure, as %s: %v\n", os.Args[0], err)
			os.Exit(exitCantRun)
		}
		return
	}
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 || tools[args[0]] == nil {
		fmt.Fprint(os.Stderr, usage)
		return exitCantRun
	}
	signaled, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	ctx, cancel := context.WithCancel(signaled)
	defer cancel()
	quietly := context.AfterFunc(ctx, func() {
		fmt.Fprintln(os.Stderr, "measure: stopping, once what it started has cleaned up; Ctrl+\\ ends the tool at once and leaves the rest running")
	})
	defer quietly()
	go cancelWhenOrphaned(ctx, cancel)
	if err := forgetCallersRepository(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "measure %s: %v\n", args[0], err)
		return exitCantRun
	}
	code, err := tools[args[0]](ctx, args[1:])
	if errors.Is(err, errUsage) || errors.Is(err, flag.ErrHelp) {
		fmt.Fprint(os.Stderr, usage)
		return exitCantRun
	}
	stopped := ctx.Err() != nil
	if err != nil {
		fmt.Fprintf(os.Stderr, "measure %s: %v\n", args[0], err)
	}
	if stopped {
		fmt.Fprintf(os.Stderr, "measure %s: stopped before it was done, so it says nothing about what it hadn't looked at yet\n", args[0])
	}
	if err != nil || stopped && code == exitClean {
		return exitCantRun
	}
	return code
}

func clean(ctx context.Context, says string) int {
	if ctx.Err() == nil {
		fmt.Println(says)
	}
	return exitClean
}

func forgetCallersRepository(ctx context.Context) error {
	names, err := output(ctx, ".", "git", "rev-parse", "--local-env-vars")
	for name := range strings.FieldsSeq(names) {
		err = errors.Join(err, os.Unsetenv(name))
	}
	return err
}

func cancelWhenOrphaned(ctx context.Context, cancel context.CancelFunc) {
	parent := os.Getppid()
	for ctx.Err() == nil {
		if os.Getppid() != parent {
			cancel()
		}
		pause(ctx, time.Second)
	}
}

func pause(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

func parse(name string, args []string, define func(*flag.FlagSet)) ([]string, error) {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	define(flags)
	if err := flags.Parse(args); err != nil {
		return nil, err
	}
	return flags.Args(), nil
}
