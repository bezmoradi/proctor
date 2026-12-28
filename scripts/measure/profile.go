package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const shownLines = 20

func profile(ctx context.Context, args []string) (int, error) {
	suite, keep := "", ""
	args, err := parse("profile", args, func(f *flag.FlagSet) {
		f.StringVar(&suite, "suite", suite, "")
		f.StringVar(&keep, "keep", keep, "")
	})
	if err != nil {
		return 0, err
	}
	if len(args) < 2 {
		return 0, errUsage
	}
	tmp, remove, err := temporary()
	if err != nil {
		return 0, err
	}
	defer remove()
	results := filepath.Join(tmp, "results")
	if keep != "" {
		if results, err = filepath.Abs(keep); err != nil {
			return 0, err
		}
	}
	if err := os.MkdirAll(results, 0o755); err != nil {
		return 0, err
	}
	bin, err := measuredBuild(ctx, args[0], filepath.Join(tmp, "new"))
	if err != nil {
		return 0, err
	}
	dir, err := suiteFolder(ctx, suite, tmp)
	if err != nil {
		return 0, err
	}
	command := args[1:]
	if _, _, err := measuredRun(ctx, bin, results, dir, "counts", command); err != nil {
		return 0, err
	}
	e, counts, err := measuredRun(ctx, bin, results, dir, "profile", command)
	if err != nil {
		return 0, err
	}
	fmt.Printf("proctor %s at %s: %s, %.2f s, %.2f s of processor time with its drivers, %.0f MB at most in one process, %.0f MB in %.0f thousand allocations, %.0f memory cleanups with %.1f%% of the processor; %s\n",
		strings.Join(command, " "), args[0], e, e.wall.Seconds(), e.processor.Seconds(), e.peak/megabyte, counts["bytes"]/megabyte, counts["allocations"]/1000, counts["cleanups"], 100*counts["cleanup_cpu"], load(ctx))
	if _, _, err := measuredRun(ctx, bin, results, dir, "trace", command); err != nil {
		return 0, err
	}
	events, err := os.Stat(filepath.Join(results, "trace"))
	if err != nil {
		return 0, err
	}
	const mostTrace = 200 * megabyte
	views := []struct{ title, file, sample, trace string }{
		{"processor time", "cpu.pprof", "cpu", ""},
		{"allocated bytes", "allocations.pprof", "alloc_space", ""},
		{"number of allocations", "allocations.pprof", "alloc_objects", ""},
		{"waiting for another goroutine, all goroutines added up", "waiting.pprof", "delay", "sync"},
		{"waiting for a free processor, all goroutines added up", "queued.pprof", "delay", "sched"},
	}
	for _, v := range views {
		if v.trace != "" && events.Size() > mostTrace {
			fmt.Printf("\n== %s: not read, since the trace has %d MB; use a smaller suite\n", v.title, events.Size()/megabyte)
			continue
		}
		if v.trace != "" {
			convert := program{args: []string{"go", "tool", "trace", "-pprof=" + v.trace, "trace"}, dir: results,
				out: filepath.Join(results, v.file), err: filepath.Join(tmp, "converted")}
			e, err := convert.run(ctx)
			if err != nil {
				return 0, fmt.Errorf("go tool trace -pprof=%s: %w", v.trace, err)
			}
			if failed(e) {
				said, err := os.ReadFile(convert.err)
				if err != nil {
					return 0, err
				}
				return 0, fmt.Errorf("go tool trace -pprof=%s: %s\n%s", v.trace, e, tail(said))
			}
		}
		for _, order := range []struct{ title, flag string }{{"in the function itself", "-flat"}, {"with what it calls", "-cum"}} {
			top, err := output(ctx, results, "go", "tool", "pprof", "-top", order.flag, fmt.Sprintf("-nodecount=%d", shownLines), "-sample_index="+v.sample, v.file)
			if err != nil {
				return 0, err
			}
			fmt.Printf("\n== %s, %s\n%s\n", v.title, order.title, top)
		}
	}
	if keep != "" {
		fmt.Printf("\n%s holds the files: go tool pprof -http=: FILE, and go tool trace trace\n", results)
	}
	return exitClean, nil
}
