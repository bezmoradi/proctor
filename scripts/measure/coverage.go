package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const coverTool = "coverage"

func coverage(ctx context.Context, args []string) (int, error) {
	keep := ""
	args, err := parse(coverTool, args, func(f *flag.FlagSet) { f.StringVar(&keep, "keep", keep, "") })
	if err != nil {
		return 0, err
	}
	if keep == "" {
		return 0, errUsage
	}
	if keep, err = absolute(keep); err != nil {
		return 0, err
	}
	if err := changedSince(ctx); err != nil {
		return 0, err
	}
	commit, err := output(ctx, ".", "git", "rev-parse", "HEAD")
	if err != nil {
		return 0, err
	}
	if err := privateFolder(keep); err != nil {
		return 0, err
	}
	finished := filepath.Join(keep, "commit")
	built, err := os.ReadFile(finished)
	if err == nil && string(built) != commit {
		return 0, fmt.Errorf("%s holds the coverage of %s, not of %s; give -keep a new folder", keep, built, commit)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return 0, err
	}
	tmp, remove, err := temporary()
	if err != nil {
		return 0, err
	}
	defer remove()
	c, err := newCopy(ctx, coverTool, commit, commit, tmp, filepath.Join(keep, "data"), project.programs)
	if err != nil {
		return 0, err
	}
	runs, err := filepath.Glob(filepath.Join(keep, "run-*.out"))
	if err != nil {
		return 0, err
	}
	modules, err := modulesOf(ctx, c.source)
	if err != nil {
		return 0, err
	}
	c.bin, c.built, c.said = filepath.Join(keep, "programs"), len(built) > 0, filepath.Join(keep, fmt.Sprintf("run-%03d", len(runs)+1))
	c.flags = "-cover -covermode=atomic -coverpkg=" + strings.Join(slices.Sorted(maps.Keys(modules)), "/...,") + "/..."
	e, workErr := c.cover(ctx, args)
	if workErr == nil {
		workErr = os.WriteFile(finished, []byte(commit), 0o600)
	}
	code, err := c.finish(ctx, exitClean, workErr)
	if err != nil {
		return 0, err
	}
	all, err := c.examine()
	if err != nil {
		return 0, err
	}
	if err := c.reportCoverage(ctx, all, modules); err != nil {
		return 0, err
	}
	if failed(e) {
		return 0, fmt.Errorf("the run ended with %s, so what its scenarios would reach when they pass may be missing above", e)
	}
	return code, nil
}

func (c *copied) cover(ctx context.Context, args []string) (ended, error) {
	if err := c.begin(ctx); err != nil {
		return ended{}, err
	}
	e, _, err := c.during(ctx, idle, args)
	if err != nil {
		return e, err
	}
	said, err := os.ReadFile(c.said + ".out")
	fmt.Printf("%sThe run took %.0f s and ended with %s; %s holds all it wrote.\n", tail(said), e.wall.Seconds(), e, c.said+".*")
	return e, err
}

func privateFolder(path string) error {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("other users can reach %s (mode %04o), and the measured programs' folders in it are open to all, so that a container can write there; give -keep a new folder, or one that only you can enter", path, info.Mode().Perm())
	}
	return nil
}

func modulesOf(ctx context.Context, root string) (map[string]string, error) {
	files, err := output(ctx, root, "git", "ls-files", "go.mod", "*/go.mod")
	if err != nil {
		return nil, err
	}
	modules := map[string]string{}
	for line := range strings.Lines(files) {
		file := strings.TrimSpace(line)
		name, err := output(ctx, root, "go", "mod", "edit", "-print", file)
		if err != nil {
			return nil, err
		}
		for line := range strings.Lines(name) {
			if name, ok := strings.CutPrefix(strings.TrimSpace(line), "module "); ok {
				modules[strings.Trim(name, `"`)] = strings.TrimPrefix(filepath.Dir(file)+"/", "./")
			}
		}
	}
	return modules, nil
}

func (c *copied) reportCoverage(ctx context.Context, all []tally, modules map[string]string) error {
	printTallies(all)
	var folders []string
	for _, t := range all {
		for _, name := range []string{"exits", "snapshots"} {
			folder := filepath.Join(c.data, t.program, name)
			counters, err := filepath.Glob(filepath.Join(folder, "covcounters.*"))
			if err != nil {
				return err
			}
			if len(counters) > 0 || t.started > 0 && name == "exits" {
				folders = append(folders, folder)
			}
		}
	}
	fmt.Printf("A program without a last report was killed, became another program or called os.Exit outside its main package. It counts up to a quarter of a second before its end: a function it reached after that is listed below although it ran.\n\n")
	text, err := output(ctx, c.data, "go", "tool", "covdata", "func", "-i="+strings.Join(folders, ","))
	if err != nil {
		return err
	}
	return printUnreached(text, modules)
}

func inRepository(file string, modules map[string]string) string {
	best := ""
	for module := range modules {
		if strings.HasPrefix(file, module+"/") && len(module) > len(best) {
			best = module
		}
	}
	if best == "" {
		return file
	}
	return modules[best] + strings.TrimPrefix(file, best+"/")
}

func printUnreached(text string, modules map[string]string) error {
	unreached := map[string][]string{}
	functions := map[string]int{}
	for line := range strings.Lines(text) {
		fields := strings.Fields(line)
		if len(fields) == 3 && fields[0] == "total" {
			fmt.Printf("Statements reached in all of the programs above: %s\n", fields[2])
			continue
		}
		if len(fields) != 3 {
			return fmt.Errorf("go tool covdata func printed a line that can't be read: %q", line)
		}
		if strings.Contains(fields[0], "/"+agentFile+":") {
			continue
		}
		file := strings.TrimSuffix(inRepository(fields[0], modules), ":")
		folder := filepath.Dir(file)
		functions[folder]++
		if fields[2] == "0.0%" {
			unreached[folder] = append(unreached[folder], file+" "+strings.Replace(fields[1], originalMain, "main", 1))
		}
	}
	missing, all := 0, 0
	for _, folder := range slices.Sorted(maps.Keys(functions)) {
		missing, all = missing+len(unreached[folder]), all+functions[folder]
		if len(unreached[folder]) == 0 {
			continue
		}
		fmt.Printf("\n%s: nothing reached %d of %d functions\n", folder, len(unreached[folder]), functions[folder])
		for _, f := range unreached[folder] {
			fmt.Println("  " + f)
		}
	}
	fmt.Printf("\nFunctions nothing reached: %d of %d.\n", missing, all)
	return nil
}
