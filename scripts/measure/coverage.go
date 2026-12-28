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

const (
	ownModule    = "proctor/"
	publicModule = "github.com/bezmoradi/proctor/"
)

func coverage(ctx context.Context, args []string) (int, error) {
	keep := ""
	args, err := parse("coverage", args, func(f *flag.FlagSet) { f.StringVar(&keep, "keep", keep, "") })
	if err != nil {
		return 0, err
	}
	if keep == "" {
		return 0, errUsage
	}
	if keep, err = filepath.Abs(keep); err != nil {
		return 0, err
	}
	root, err := repository(ctx)
	if err != nil {
		return 0, err
	}
	data, covered, plain := filepath.Join(keep, "data"), filepath.Join(keep, "covered"), filepath.Join(keep, "plain")
	if err := os.MkdirAll(data, 0o755); err != nil {
		return 0, err
	}
	if err := changedSince(ctx); err != nil {
		return 0, err
	}
	if err := buildOnce(ctx, root, keep, plain, covered, data); err != nil {
		return 0, err
	}
	runs, err := filepath.Glob(filepath.Join(keep, "run-*.out"))
	if err != nil {
		return 0, err
	}
	name := filepath.Join(keep, fmt.Sprintf("run-%03d", len(runs)+1))
	self := program{
		args: append([]string{filepath.Join(plain, "proctor"), "run", "--no-progress", "--report", name + ".json"}, args...),
		dir:  root, env: programsFirst(covered), out: name + ".out", err: name + ".err",
	}
	e, err := self.run(ctx)
	if err != nil {
		return 0, err
	}
	said, err := os.ReadFile(self.out)
	if err != nil {
		return 0, err
	}
	fmt.Printf("%sThe run took %.0f s and ended with %s; %s holds all it wrote.\n\n", tail(said), e.wall.Seconds(), e, name+".*")
	if err := reportCoverage(ctx, root, data); err != nil {
		return 0, err
	}
	if e.code != 0 || e.signal != 0 {
		return exitFindings, nil
	}
	return exitClean, nil
}

func buildOnce(ctx context.Context, root, keep, plain, covered, data string) error {
	commit, err := output(ctx, root, "git", "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	finished := filepath.Join(keep, "commit")
	built, err := os.ReadFile(finished)
	if err == nil && string(built) == commit {
		return nil
	}
	if err == nil {
		return fmt.Errorf("%s holds the coverage of %s, not of %s; give -keep a new folder", keep, built, commit)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	tmp, remove, err := temporary()
	if err != nil {
		return err
	}
	defer remove()
	if err := buildCopy(ctx, root, plain, ""); err != nil {
		return err
	}
	if _, err := output(ctx, root, "sh", "scripts/place-z3.sh", plain); err != nil {
		return err
	}
	if err := coveredBuild(ctx, filepath.Join(tmp, "src"), covered, data); err != nil {
		return err
	}
	if err := copyProgram(filepath.Join(plain, solverName), filepath.Join(covered, solverName)); err != nil {
		return err
	}
	return os.WriteFile(finished, []byte(commit), 0o644)
}

func reportCoverage(ctx context.Context, root, data string) error {
	programs, err := os.ReadDir(data)
	if err != nil {
		return err
	}
	var folders []string
	fmt.Printf("%-28s %8s %8s %s\n", "program", "started", "ended", "killed, or replaced by another program")
	for _, p := range programs {
		folder := filepath.Join(data, p.Name())
		counts := map[string]int{}
		for _, kind := range []string{"started/", "exits/covcounters.", "exits/covmeta.", "snapshots/covcounters."} {
			found, err := filepath.Glob(folder + "/" + kind + "*")
			if err != nil {
				return err
			}
			counts[kind] = len(found)
		}
		if counts["exits/covmeta."] > 1 {
			return fmt.Errorf("%s holds what %d different builds of %s wrote; give -keep a new folder", data, counts["exits/covmeta."], p.Name())
		}
		if counts["exits/covmeta."] == 0 {
			return fmt.Errorf("%s started and wrote no coverage in %s", p.Name(), folder)
		}
		lost := counts["started/"] - counts["exits/covcounters."]
		fmt.Printf("%-28s %8d %8d %d\n", p.Name(), counts["started/"], counts["exits/covcounters."], lost)
		folders = append(folders, filepath.Join(folder, "exits"))
		if counts["snapshots/covcounters."] > 0 {
			folders = append(folders, filepath.Join(folder, "snapshots"))
		}
	}
	if err := namePassedOver(filepath.Join(filepath.Dir(data), "covered"), data); err != nil {
		return err
	}
	if len(folders) == 0 {
		return errors.New("no program of this build was started, so nothing was covered")
	}
	fmt.Printf("A program that was killed counts up to its last snapshot, at most a quarter of a second before its end: a function it reached after that is listed below although it ran.\n\n")
	text, err := output(ctx, root, "go", "tool", "covdata", "func", "-i="+strings.Join(folders, ","))
	if err != nil {
		return err
	}
	return printUnreached(text)
}

func namePassedOver(covered, data string) error {
	built, err := filepath.Glob(filepath.Join(covered, "proctor*"))
	if err != nil {
		return err
	}
	var never []string
	for _, path := range built {
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		_, notStarted := os.Stat(filepath.Join(data, filepath.Base(path)))
		if !info.IsDir() && filepath.Base(path) != solverName && errors.Is(notStarted, fs.ErrNotExist) {
			never = append(never, filepath.Base(path))
		}
	}
	if len(never) > 0 {
		fmt.Printf("Never started, so none of their own functions are counted or listed below: %s\n", strings.Join(never, ", "))
	}
	return nil
}

func printUnreached(text string) error {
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
		file := strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(fields[0], publicModule), ownModule), ":")
		folder := filepath.Dir(file)
		functions[folder]++
		if fields[2] == "0.0%" {
			unreached[folder] = append(unreached[folder], file+" "+fields[1])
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
	fmt.Printf("\nNothing reached %d of %d functions.\n", missing, all)
	return nil
}
