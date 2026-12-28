package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	shownLines = 20
	mostTrace  = 200 * megabyte
)

func profile(ctx context.Context, args []string) (int, error) {
	keep := ""
	args, err := parse("profile", args, func(f *flag.FlagSet) { f.StringVar(&keep, "keep", keep, "") })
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
		if results, err = absolute(keep); err != nil {
			return 0, err
		}
	}
	if err := os.MkdirAll(results, 0o755); err != nil {
		return 0, err
	}
	c, err := newCopy(ctx, "profile", args[0], tmp, filepath.Join(tmp, "data"), project.programs[:1])
	if err != nil {
		return 0, err
	}
	code, err := c.finish(ctx, exitClean, c.profile(ctx, results, args[0], args[1:]))
	if err == nil && keep != "" {
		fmt.Printf("\n%s holds the files: go tool pprof -http=: FILE, and go tool trace FILE\n", results)
	}
	return code, err
}

func (c *copied) profile(ctx context.Context, results, commit string, work []string) error {
	if err := c.begin(ctx); err != nil {
		return err
	}
	if _, _, err := c.counted(ctx, work); err != nil {
		return err
	}
	e, reports, err := c.during(ctx, "profile", work)
	if err != nil {
		return err
	}
	if err := c.didWork(e, reports); err != nil {
		return err
	}
	counts, err := countsOf(reports)
	if err != nil {
		return err
	}
	fmt.Printf("%s at %s: %s, %.2f s, %.2f s of processor time with what it starts, %.0f MB at most in one process, %.0f MB in %.0f thousand allocations, %.0f memory cleanups with %.1f%% of the processor; %s\n",
		strings.Join(work, " "), commit, e, e.wall.Seconds(), e.processor.Seconds(), e.peak/megabyte, counts["bytes"]/megabyte, counts["allocations"]/1000, counts["cleanups"], cleanupShare(counts), load(ctx))
	if err := errors.Join(
		merged(ctx, results, "cpu.pprof", filesOf(reports, "cpu"), nil),
		merged(ctx, results, "allocations.pprof", filesOf(reports, "allocations"), filesOf(reports, "before")),
	); err != nil {
		return err
	}
	e, reports, err = c.during(ctx, "trace", work)
	if err != nil {
		return err
	}
	if err := c.didWork(e, reports); err != nil {
		return err
	}
	c.sayKilled()
	traces, size, err := keepTraces(results, filesOf(reports, "trace"))
	if err != nil {
		return err
	}
	views := []struct{ title, file, sample, trace string }{
		{"processor time", "cpu.pprof", "cpu", ""},
		{"allocated bytes", "allocations.pprof", "alloc_space", ""},
		{"number of allocations", "allocations.pprof", "alloc_objects", ""},
		{"waiting for another goroutine, all goroutines added up", "waiting.pprof", "delay", "sync"},
		{"waiting for a free processor, all goroutines added up", "queued.pprof", "delay", "sched"},
	}
	for _, v := range views {
		if v.trace != "" && size > mostTrace {
			fmt.Printf("\n== %s: not read, since the trace has %d MB; give it less work\n", v.title, size/megabyte)
			continue
		}
		if v.trace != "" {
			var parts []string
			for _, path := range traces {
				part := path + "." + v.trace
				if err := fromTrace(ctx, v.trace, path, part); err != nil {
					return err
				}
				parts = append(parts, part)
			}
			if err := merged(ctx, results, v.file, parts, nil); err != nil {
				return err
			}
			for _, part := range parts {
				if err := os.Remove(part); err != nil {
					return err
				}
			}
		}
		for _, order := range []struct{ title, flag string }{{"in the function itself", "-flat"}, {"with what it calls", "-cum"}} {
			top, err := output(ctx, results, "go", "tool", "pprof", "-top", order.flag, fmt.Sprintf("-nodecount=%d", shownLines), "-sample_index="+v.sample, v.file)
			if err != nil {
				return err
			}
			fmt.Printf("\n== %s, %s\n%s\n", v.title, order.title, strings.ReplaceAll(top, "main."+originalMain, "main.main"))
		}
	}
	return nil
}

func cleanupShare(counts map[string]float64) float64 {
	if counts["available_time"] == 0 {
		return 0
	}
	return 100 * counts["cleanup_time"] / counts["available_time"]
}

func filesOf(reports []report, kind string) []string {
	var files []string
	for _, one := range reports {
		if path, ok := one.files[kind]; ok {
			files = append(files, path)
		}
	}
	return files
}

func merged(ctx context.Context, dir, into string, files, before []string) error {
	args := []string{"tool", "pprof", "-proto", "-output=" + into}
	for _, path := range before {
		args = append(args, "-base="+path)
	}
	_, err := output(ctx, dir, "go", append(args, files...)...)
	return err
}

func keepTraces(dir string, files []string) (traces []string, size int64, err error) {
	for n, path := range files {
		kept := filepath.Join(dir, "trace-"+strconv.Itoa(n+1))
		if err := copyProgram(path, kept); err != nil {
			return nil, 0, err
		}
		info, err := os.Stat(kept)
		if err != nil {
			return nil, 0, err
		}
		traces, size = append(traces, kept), size+info.Size()
	}
	return traces, size, nil
}

func fromTrace(ctx context.Context, view, path, into string) error {
	convert := program{args: []string{"go", "tool", "trace", "-pprof=" + view, path}, dir: filepath.Dir(path), out: into, err: into + ".err"}
	e, err := convert.run(ctx)
	if err != nil {
		return fmt.Errorf("go tool trace -pprof=%s: %w", view, err)
	}
	said, err := os.ReadFile(convert.err)
	if err == nil && failed(e) {
		err = fmt.Errorf("go tool trace -pprof=%s: %s\n%s", view, e, tail(said))
	}
	return errors.Join(err, os.Remove(convert.err))
}
