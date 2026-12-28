package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	defaultRounds = 8
	noiseChance   = 0.01
)

type figure struct {
	name, unit string
	of         func(ended, map[string]float64) float64
}

const megabyte = 1 << 20

var figures = []figure{
	{"wall time", "s", func(e ended, _ map[string]float64) float64 { return e.wall.Seconds() }},
	{"processor time", "s", func(e ended, _ map[string]float64) float64 { return e.processor.Seconds() }},
	{"peak memory", "MB", func(e ended, _ map[string]float64) float64 { return e.peak / megabyte }},
	{"allocated", "MB", func(_ ended, c map[string]float64) float64 { return c["bytes"] / megabyte }},
	{"allocations", "thousand", func(_ ended, c map[string]float64) float64 { return c["allocations"] / 1000 }},
}

var fewestRounds = func() int {
	rounds := 1
	for {
		low, high := make([]float64, rounds), make([]float64, rounds)
		for i := range rounds {
			low[i], high[i] = float64(i), float64(rounds+i)
		}
		if shown(low, high) {
			return rounds
		}
		rounds++
	}
}()

type side struct {
	name, commit, bin string
	exit              string
	seen              [][]float64
}

func compare(ctx context.Context, args []string) (int, error) {
	rounds, suite := defaultRounds, ""
	args, err := parse("compare", args, func(f *flag.FlagSet) {
		f.IntVar(&rounds, "rounds", rounds, "")
		f.StringVar(&suite, "suite", suite, "")
	})
	if err != nil {
		return 0, err
	}
	if len(args) < 3 {
		return 0, errUsage
	}
	if rounds < fewestRounds {
		return 0, fmt.Errorf("%d rounds can't tell a difference from noise, however large it is; give at least %d", rounds, fewestRounds)
	}
	tmp, remove, err := temporary()
	if err != nil {
		return 0, err
	}
	defer remove()
	sides := []*side{{name: "old", commit: args[0]}, {name: "new", commit: args[1]}}
	for _, s := range sides {
		if s.bin, err = measuredBuild(ctx, s.commit, filepath.Join(tmp, s.name)); err != nil {
			return 0, err
		}
	}
	dir, err := suiteFolder(ctx, suite, tmp)
	if err != nil {
		return 0, err
	}
	command := args[2:]
	fmt.Printf("proctor %s, %d rounds, old %s, new %s; %s\n", strings.Join(command, " "), rounds, args[0], args[1], load(ctx))
	for _, s := range sides {
		if _, err := s.measure(ctx, tmp, dir, command); err != nil {
			return 0, err
		}
	}
	rest := watchOthers()
	for round := range rounds {
		for _, s := range sides {
			seen, err := s.measure(ctx, tmp, dir, command)
			if err != nil {
				return 0, err
			}
			s.seen = append(s.seen, seen)
			rest.look()
		}
		slices.Reverse(sides)
		fmt.Fprintf(os.Stderr, "round %d of %d\n", round+1, rounds)
	}
	slices.SortFunc(sides, func(a, b *side) int { return strings.Compare(b.name, a.name) })
	before, after := sides[0], sides[1]
	fmt.Printf("%-24s %-26s %-26s %8s\n", "median (lowest-highest)", "old", "new", "change")
	for i, f := range figures {
		a, b := column(before.seen, i), column(after.seen, i)
		fmt.Printf("%-24s %-26s %-26s %+7.2f%%  %s\n", f.name+", "+f.unit, spread(a), spread(b), 100*(median(b)/median(a)-1), verdict(a, b))
	}
	fmt.Printf("MORE and LESS: were the two builds alike, chance alone would give any such line in fewer than %.0f of 100 comparisons.\n", 100*noiseChance)
	fmt.Println("Memory is the largest single process; allocations are those of proctor itself, not of its drivers.")
	fmt.Println(rest.report())
	if before.exit != after.exit {
		fmt.Printf("The two builds don't do the same: old %s, new %s. Don't read the figures as a comparison.\n", before.exit, after.exit)
		return exitFindings, nil
	}
	fmt.Printf("Every run ended the same way: %s.\n", before.exit)
	return exitClean, nil
}

func column(rows [][]float64, i int) []float64 {
	values := make([]float64, len(rows))
	for n, row := range rows {
		values[n] = row[i]
	}
	return values
}

func spread(values []float64) string {
	return fmt.Sprintf("%s (%s-%s)", short(median(values)), short(slices.Min(values)), short(slices.Max(values)))
}

func short(value float64) string {
	const digits = 4
	return strconv.FormatFloat(value, 'f', max(0, digits-1-int(math.Floor(math.Log10(max(value, 0.001))))), 64)
}

func shown(a, b []float64) bool {
	return chanceOfNoise(a, b) < noiseChance/float64(len(figures))
}

func verdict(a, b []float64) string {
	switch {
	case !shown(a, b):
		return fmt.Sprintf("no difference shown; these runs would show one of %d%%", smallestShown(a, b))
	case median(b) > median(a):
		return "MORE"
	}
	return "LESS"
}

func smallestShown(a, b []float64) int {
	percent := 1
	for ; percent < 100 && !(shown(a, scaled(a, percent)) && shown(b, scaled(b, percent))); percent++ {
	}
	return percent
}

func scaled(values []float64, percent int) []float64 {
	more := make([]float64, len(values))
	for i, v := range values {
		more[i] = v * (1 + float64(percent)/100)
	}
	return more
}

func (s *side) measure(ctx context.Context, tmp, dir string, command []string) ([]float64, error) {
	e, counts, err := measuredRun(ctx, s.bin, filepath.Join(tmp, s.name), dir, "counts", command)
	if err != nil {
		return nil, err
	}
	if s.exit != "" && s.exit != e.String() {
		return nil, fmt.Errorf("the %s build ended with %s, and before with %s, so its runs can't be compared", s.name, e, s.exit)
	}
	s.exit = e.String()
	values := make([]float64, len(figures))
	for i, f := range figures {
		values[i] = f.of(e, counts)
	}
	return values, nil
}

func measuredRun(ctx context.Context, bin, folder, dir, what string, command []string) (ended, map[string]float64, error) {
	p := program{
		args: append([]string{filepath.Join(bin, "proctor")}, command...),
		dir:  dir,
		env:  append(programsFirst(bin), "PROCTOR_MEASURE_WHAT="+what, "PROCTOR_MEASURE_FOLDER="+folder),
		out:  filepath.Join(folder, "out"),
		err:  filepath.Join(folder, "err"),
	}
	counted := filepath.Join(folder, "counts.json")
	if err := os.RemoveAll(counted); err != nil {
		return ended{}, nil, err
	}
	e, err := p.run(ctx)
	if err != nil || what == "trace" {
		return e, nil, err
	}
	said, err := os.ReadFile(p.err)
	if err != nil {
		return e, nil, err
	}
	text, err := os.ReadFile(counted)
	if err != nil {
		return e, nil, fmt.Errorf("proctor %s ended with %s after %s and wrote no counts: %w\n%s", strings.Join(command, " "), e, e.wall.Round(time.Millisecond), err, tail(said))
	}
	if e.code == 3 || e.signal != 0 {
		return e, nil, fmt.Errorf("proctor %s did no work to measure: %s\n%s", strings.Join(command, " "), e, tail(said))
	}
	counts := map[string]float64{}
	return e, counts, json.Unmarshal(text, &counts)
}

func tail(text []byte) string {
	const most = 2000
	return string(text[max(0, len(text)-most):])
}
