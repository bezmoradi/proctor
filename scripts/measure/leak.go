package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	leakTool     = "leak"
	leaking      = "leak"
	fewUnits     = 1
	manyUnits    = 3
	pairs        = 8
	quarter      = 2 * pairs / 4
	warmUps      = 4
	leakChance   = 0.01
	shownPlaces  = 5
	steadyRise   = 4
	memoryFigure = "memory"
	leastMemory  = 4096
	calledFrom   = ", called from "
	needNot      = "; when that is as it should be, name it in comeAndGo in project.go)"
)

type leftBehind struct {
	Seconds    float64            `json:"seconds"`
	Goroutines map[string]float64 `json:"goroutines"`
	Stuck      map[string]float64 `json:"stuck"`
	Files      map[string]float64 `json:"files"`
	Memory     map[string]float64 `json:"memory"`
}

type looked struct {
	units int
	left  leftBehind
}

type series struct {
	program, name string
	looks         []looked
}

type grown struct {
	warm  int
	whole int
	all   map[string]*series
	stuck map[string]map[string]float64
}

var leakFigures = []struct {
	name  string
	least float64
	of    func(leftBehind) map[string]float64
}{
	{"goroutines", 0.5, func(l leftBehind) map[string]float64 { return l.Goroutines }},
	{"open files", 0.5, func(l leftBehind) map[string]float64 { return l.Files }},
	{memoryFigure, leastMemory, func(l leftBehind) map[string]float64 { return l.Memory }},
}

func leak(ctx context.Context, args []string) (int, error) {
	only, keep := strings.Join(project.leak, ","), ""
	args, err := parse(leakTool, args, func(f *flag.FlagSet) {
		f.StringVar(&only, "only", only, "")
		f.StringVar(&keep, "keep", keep, "")
	})
	if err != nil {
		return 0, err
	}
	if keep == "" || len(args) > 0 {
		return 0, errUsage
	}
	if only == "" && project.longer == nil {
		return 0, errors.New("this project names no scenarios for it; give -only")
	}
	if only != "" && project.longer != nil {
		return 0, errors.New("-only: this project runs a suite of its own for it")
	}
	if keep, err = unusedFolder(keep); err != nil {
		return 0, err
	}
	if err := changedSince(ctx); err != nil {
		return 0, err
	}
	tmp, remove, err := temporary()
	if err != nil {
		return 0, err
	}
	defer remove()
	c, err := newCopy(ctx, leakTool, "HEAD", "HEAD", tmp, filepath.Join(tmp, "data"), project.programs)
	if err != nil {
		return 0, err
	}
	if err := knownPrograms(c.programs); err != nil {
		return 0, err
	}
	if err := os.MkdirAll(keep, 0o750); err != nil {
		return 0, err
	}
	g, err := c.grow(ctx, keep, []string{"--only", only})
	code, finishErr := c.finish(ctx, exitClean, err)
	if err != nil || finishErr != nil {
		return code, finishErr
	}
	all, err := c.examine()
	if err != nil {
		return 0, err
	}
	c.sayKilled()
	leaks, err := g.judge(ctx, all)
	if code = max(code, leaks); code == exitClean && err != nil {
		return 0, err
	}
	fmt.Printf("%s holds what each look saw.\n", keep)
	return code, nil
}

func amounts(warm int) []int {
	order := slices.Repeat([]int{fewUnits}, warm)
	for n := range pairs {
		if n%2 == 0 {
			order = append(order, fewUnits, manyUnits)
		} else {
			order = append(order, manyUnits, fewUnits)
		}
	}
	return order
}

func (c *copied) grow(ctx context.Context, keep string, run []string) (*grown, error) {
	if err := c.begin(ctx); err != nil {
		return nil, err
	}
	g := &grown{warm: warmUps, all: map[string]*series{}, stuck: map[string]map[string]float64{}}
	if project.longer != nil {
		g.warm = 1
	}
	order := amounts(g.warm)
	g.whole = len(order)
	for n, units := range order {
		e, reports, err := c.measuring(ctx, leaking, func() (ended, error) { return c.unitsOfWork(ctx, units, run) })
		if err != nil {
			return nil, err
		}
		if err := c.didWork(e, reports); err != nil {
			return nil, err
		}
		for _, one := range reports {
			if err := copyProgram(one.files[leaking], filepath.Join(keep, fmt.Sprintf("look-%02d-%d-units-%s-%s.json", n+1, units, one.program, one.id))); err != nil {
				return nil, err
			}
		}
		if err := errors.Join(g.add(c, n, units, reports), c.forget(reports)); err != nil {
			return nil, err
		}
		fmt.Fprintf(os.Stderr, "look %d of %d\n", n+1, len(order))
	}
	return g, nil
}

func (c *copied) unitsOfWork(ctx context.Context, units int, run []string) (ended, error) {
	if project.longer != nil {
		return project.longer(ctx, c, units, func() error { return c.ask(ctx, idle) })
	}
	var whole ended
	for range units {
		e, err := project.workOrRun(ctx, c, run)
		if err != nil || failed(e) {
			return e, err
		}
		whole.wall += e.wall
	}
	return whole, nil
}

func (g *grown) add(c *copied, n, units int, reports []report) error {
	for _, one := range reports {
		var left leftBehind
		if err := readJSON(one.files[leaking], &left); err != nil {
			return err
		}
		g.stuck[one.program+" "+one.id] = left.Stuck
		key, name := one.program+" "+one.id, one.program
		if project.longer != nil {
			var s started
			if err := readJSON(filepath.Join(c.data, one.program, one.id+".started"), &s); err != nil {
				return err
			}
			name = strings.TrimSpace(one.program + " " + s.Command)
			key = name
		}
		if g.all[key] == nil {
			g.all[key] = &series{program: one.program, name: name}
		}
		s := g.all[key]
		if len(s.looks) == n {
			s.looks = append(s.looks, looked{units, left})
		} else if len(s.looks) == n+1 && left.Seconds > s.looks[n].left.Seconds {
			s.looks[n] = looked{units, left}
		}
	}
	return nil
}

func (s *series) leftAfter(units, warm int, amount func(leftBehind) float64) []float64 {
	var values []float64
	for n := warm; n < len(s.looks); n++ {
		if s.looks[n].units != units {
			continue
		}
		value := amount(s.looks[n].left)
		if project.longer == nil {
			value -= amount(s.looks[n-1].left)
		}
		values = append(values, value)
	}
	return values
}

func (s *series) quarters(warm int, amount func(leftBehind) float64) (first, second, last []float64) {
	var levels []float64
	for _, l := range s.looks[warm:] {
		levels = append(levels, amount(l.left))
	}
	return levels[:quarter], levels[quarter : 2*quarter], levels[3*quarter:]
}

func (s *series) rise(warm int, amount func(leftBehind) float64) (whole, lately float64) {
	first, second, last := s.quarters(warm, amount)
	return slices.Min(last) - slices.Max(first), slices.Min(last) - slices.Max(second)
}

func (s *series) keptOnPurpose(place string) string {
	for part := range strings.SplitSeq(place, calledFrom) {
		function, _, _ := strings.Cut(part, " (")
		if slices.Contains(project.keeps[s.program], function) {
			return function
		}
	}
	return ""
}

func (s *series) total(figure string, amounts map[string]float64) float64 {
	sum := 0.0
	for place, amount := range amounts {
		if figure != memoryFigure || s.keptOnPurpose(place) == "" {
			sum += amount
		}
	}
	return sum
}

func (g *grown) judge(ctx context.Context, programs []tally) (int, error) {
	var lasting []*series
	judged, passing := map[string]bool{}, map[string]bool{}
	for _, key := range slices.Sorted(maps.Keys(g.all)) {
		if s := g.all[key]; len(s.looks) == g.whole {
			lasting = append(lasting, s)
			judged[s.program] = true
		} else {
			passing[s.program] = true
		}
	}
	code, unknown := exitClean, []string{}
	if len(lasting) > 0 {
		fmt.Printf("Left behind after %d and after %d units of work, medians of %d looks each; %d more to warm up.\n\n", fewUnits, manyUnits, pairs, g.warm)
		fmt.Printf("%-40s %-12s %14s %14s %16s\n", "program", "", fmt.Sprintf("after %d", fewUnits), fmt.Sprintf("after %d", manyUnits), "chance of noise")
	}
	for _, s := range lasting {
		for _, f := range leakFigures {
			amount := func(l leftBehind) float64 { return s.total(f.name, f.of(l)) }
			few, many := s.leftAfter(fewUnits, g.warm, amount), s.leftAfter(manyUnits, g.warm, amount)
			chance := chanceOfNoise(few, many)
			more := chance < leakChance/float64(len(leakFigures)*len(lasting)) && median(many) > max(0, median(few))
			each := (median(many) - median(few)) / (manyUnits - fewUnits)
			whole, lately := 0.0, 0.0
			if project.longer == nil {
				whole, lately = s.rise(g.warm, amount)
			}
			verdict := ""
			switch {
			case more && each >= f.least:
				verdict = "GROWS"
				code = exitFindings
			case whole >= steadyRise*f.least && lately >= f.least:
				verdict = fmt.Sprintf("GROWS, by %s from the first quarter of the looks to the last", signed(whole))
				code = exitFindings
			case more && (whole > 0 || project.longer != nil):
				verdict = fmt.Sprintf("GROWS, too little to judge: under %s with each unit, as a library's buffers do", signed(f.least))
				unknown = append(unknown, f.name+" of "+s.name+" (it grows, but too little to judge; give each unit more work)")
			}
			fmt.Printf("%-40s %-12s %14s %14s %16.4f  %s\n", s.name, f.name, signed(median(few)), signed(median(many)), chance, verdict)
			if f.name == memoryFigure {
				s.printKept(g.warm)
			}
			if verdict != "" {
				s.printPlaces(g.warm, f.name, f.of)
			}
			if verdict != "" && f.name == memoryFigure {
				fmt.Println("    Data kept on purpose, such as a cache that expires later, looks the same from outside.")
			}
		}
	}
	fmt.Println()
	var stuckOnly, never []string
	for _, t := range programs {
		mayEnd := slices.Contains(project.comeAndGo, t.program)
		switch {
		case judged[t.program]:
			if passing[t.program] {
				fmt.Printf("%s: processes of it that didn't live through all the work weren't judged.\n", t.program)
			}
		case passing[t.program] && mayEnd:
			stuckOnly = append(stuckOnly, t.program)
		case passing[t.program]:
			unknown = append(unknown, t.program+" (no process of it lived through all the work"+needNot)
		case t.started > 0:
			unknown = append(unknown, t.program+" (it was started, and ended without a report)")
		case mayEnd:
			never = append(never, t.program)
		default:
			unknown = append(unknown, t.program+" (nothing this built of it was started"+needNot)
		}
	}
	if len(never) > 0 {
		fmt.Printf("Never started, so nothing is known about them: %s\n", strings.Join(never, ", "))
	}
	if len(unknown) > 0 {
		fmt.Printf("Not judged: %s\n", strings.Join(unknown, ", "))
	}
	stuck := map[string]float64{}
	for key, places := range g.stuck {
		program, _, _ := strings.Cut(key, " ")
		for place, count := range places {
			stuck[program+": "+place] += count
		}
	}
	for _, place := range byAmount(stuck) {
		fmt.Printf("STUCK for good, %.0f goroutines of %s\n", stuck[place], place)
		code = exitFindings
	}
	switch {
	case code == exitFindings:
		return code, nil
	case len(unknown) > 0:
		return 0, errors.New("it can't say that nothing leaks, since it didn't judge all it should")
	}
	var says []string
	if len(judged) > 0 {
		says = append(says, "No leak found in "+strings.Join(slices.Sorted(maps.Keys(judged)), ", ")+".",
			fmt.Sprintf("Memory that grows by under %d bytes with each unit of work can go unseen: the more requests a unit makes, the smaller the leak it shows.", leastMemory))
	}
	if len(stuckOnly) > 0 {
		says = append(says, "No goroutine waits for good in "+strings.Join(stuckOnly, ", ")+", which didn't stay up, so nothing else of it was judged.")
	}
	return clean(ctx, strings.Join(says, "\n")), nil
}

func knownPrograms(programs []string) error {
	for _, name := range slices.Concat(project.comeAndGo, slices.Sorted(maps.Keys(project.keeps))) {
		if !slices.Contains(programs, name) {
			return fmt.Errorf("project.go names %s in comeAndGo or keeps, and no program to measure is called that", name)
		}
	}
	return nil
}

func (s *series) printKept(warm int) {
	kept := func(l leftBehind) float64 {
		return total(l.Memory) - s.total(memoryFigure, l.Memory)
	}
	if by := s.eachUnitAdds(warm, kept); by > 0 {
		fmt.Printf("    %s with each unit isn't counted: %s keep it on purpose\n", signed(by), strings.Join(project.keeps[s.program], ", "))
	}
}

func total(amounts map[string]float64) float64 {
	sum := 0.0
	for _, amount := range amounts {
		sum += amount
	}
	return sum
}

func (s *series) eachUnitAdds(warm int, amount func(leftBehind) float64) float64 {
	if project.longer == nil {
		first, _, last := s.quarters(warm, amount)
		return (mean(last) - mean(first)) / (3 * quarter * (fewUnits + manyUnits) / 2)
	}
	return (mean(s.leftAfter(manyUnits, warm, amount)) - mean(s.leftAfter(fewUnits, warm, amount))) / (manyUnits - fewUnits)
}

func (s *series) printPlaces(warm int, figure string, of func(leftBehind) map[string]float64) {
	places := map[string]bool{}
	for _, l := range s.looks {
		for place := range of(l.left) {
			if figure != memoryFigure || s.keptOnPurpose(place) == "" {
				places[place] = true
			}
		}
	}
	more := map[string]float64{}
	for place := range places {
		amount := func(l leftBehind) float64 { return of(l)[place] }
		if by := s.eachUnitAdds(warm, amount); by > 0 {
			more[place] = by
		}
	}
	for _, place := range byAmount(more)[:min(shownPlaces, len(more))] {
		fmt.Printf("    %s with each unit: %s\n", signed(more[place]), place)
	}
}

func byAmount(amounts map[string]float64) []string {
	return slices.SortedFunc(maps.Keys(amounts), func(a, b string) int {
		return cmp.Or(cmp.Compare(amounts[b], amounts[a]), cmp.Compare(a, b))
	})
}

func mean(values []float64) float64 {
	sum := 0.0
	for _, v := range values {
		sum += v
	}
	return sum / float64(len(values))
}

func signed(amount float64) string {
	return strings.TrimSuffix(fmt.Sprintf("%+.1f", amount), ".0")
}
