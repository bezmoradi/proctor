package main

import (
	"context"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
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
	*copied
	name, commit string
	exit         string
	seen         [][]float64
}

func compare(ctx context.Context, args []string) (int, error) {
	rounds := defaultRounds
	args, err := parse("compare", args, func(f *flag.FlagSet) { f.IntVar(&rounds, "rounds", rounds, "") })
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
	code, err := compareSides(ctx, tmp, sides, rounds, args[2:])
	for _, s := range sides {
		if s.copied != nil {
			code, err = s.finish(ctx, code, err)
		}
	}
	return code, err
}

func compareSides(ctx context.Context, tmp string, sides []*side, rounds int, work []string) (int, error) {
	for _, s := range sides {
		folder := filepath.Join(tmp, s.name)
		c, err := newCopy(ctx, "compare", s.commit, sides[1].commit, folder, filepath.Join(folder, "data"), project.programs[:1])
		if err != nil {
			return 0, err
		}
		s.copied = c
		if err := c.begin(ctx); err != nil {
			return 0, err
		}
	}
	fmt.Printf("%s, %d rounds, old %s, new %s; %s\n", strings.Join(work, " "), rounds, sides[0].commit, sides[1].commit, load(ctx))
	for _, s := range sides {
		if _, err := s.measure(ctx, work); err != nil {
			return 0, err
		}
	}
	rest := watchOthers([]*copied{sides[0].copied, sides[1].copied})
	for round := range rounds {
		for _, s := range sides {
			seen, err := s.measure(ctx, work)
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
	fmt.Printf("Memory is the largest single process; allocations are those of %s, not of what it starts.\n", strings.Join(before.programs, " and "))
	if before.instance != "" {
		fmt.Println("So are the processor time and the memory; the wall time is mostly that of Proctor and its drivers.")
	}
	before.sayKilled()
	after.sayKilled()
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
	for ; percent < 100 && (!shown(a, scaled(a, percent)) || !shown(b, scaled(b, percent))); percent++ {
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

func (s *side) measure(ctx context.Context, work []string) ([]float64, error) {
	e, counts, err := s.counted(ctx, work)
	if err != nil {
		return nil, fmt.Errorf("the %s build: %w", s.name, err)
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
