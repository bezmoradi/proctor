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
	"syscall"
	"time"
)

const usage = `usage: go run ./scripts/measure TOOL [FLAGS] ...

  compare [-rounds N] [-suite DIR] OLD NEW COMMAND...
          run proctor COMMAND in turn with the builds of two commits: time, processor time, memory, allocations
  profile [-suite DIR] [-keep DIR] COMMIT COMMAND...
          where proctor COMMAND spends its processor time, its allocations and its waiting
  coverage -keep DIR [-- RUN-FLAGS...]
          run the self-check, or the part proctor run's flags choose, and list the functions nothing reached
  fuzz    [-kind KIND] [-seed N] [-count N | -for TIME] [-lanes N] -keep DIR
          give the program broken input, of each kind project.go names
  repeat  [-times N | -for TIME] [-lanes N] [-limit TIME] [-record] -keep DIR COMMAND...
          run a command many times, and keep everything the runs that fail or take far longer left

docs/development.md describes each one.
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
	"fuzz":     fuzz,
	"repeat":   repeat,
}

type details struct {
	broken   *breaking
	recorded string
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
	go cancelWhenOrphaned(ctx, cancel)
	code, err := tools[args[0]](ctx, args[1:])
	if errors.Is(err, errUsage) || errors.Is(err, flag.ErrHelp) {
		fmt.Fprint(os.Stderr, usage)
		return exitCantRun
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "measure %s: %v\n", args[0], err)
		return exitCantRun
	}
	return code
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
