package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	answerLimit  = 30 * time.Second
	betweenLooks = 20 * time.Millisecond
	idle         = "idle"
	counting     = "counts"
)

type report struct {
	program, id string
	files       map[string]string
}

type started struct {
	PID     int    `json:"pid"`
	Command string `json:"command"`
	Host    string `json:"host"`
	Number  int    `json:"number"`
	Race    bool   `json:"race"`
	Cover   bool   `json:"cover"`
}

type tally struct {
	program                string
	started, ended, killed int
	crashes                []string
}

func (c *copied) nextAsk(what string) error {
	c.number++
	folder := filepath.Join(c.data, "asks")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(folder, fmt.Sprintf("%09d %s", c.number, what)), nil, 0o644)
}

func (c *copied) ask(ctx context.Context, what string) error {
	if err := c.nextAsk(what); err != nil {
		return err
	}
	for began := time.Now(); ; pause(ctx, betweenLooks) {
		if err := ctx.Err(); err != nil {
			return err
		}
		waiting, err := c.unanswered()
		if err != nil || len(waiting) == 0 {
			return err
		}
		if time.Since(began) > answerLimit {
			for _, id := range waiting {
				c.gone[id] = c.number
			}
			return nil
		}
	}
}

func (c *copied) unanswered() ([]string, error) {
	host, err := os.Hostname()
	if err != nil {
		return nil, err
	}
	var waiting []string
	for _, program := range c.programs {
		paths, err := c.found(program, "started")
		if err != nil {
			return nil, err
		}
		for _, path := range paths {
			id := strings.TrimSuffix(path, ".started")
			if _, gone := c.gone[id]; gone {
				continue
			}
			var s started
			if err := readJSON(path, &s); err != nil {
				return nil, err
			}
			if s.Number >= c.number || exists(id+".ended") || exists(id+"."+strconv.Itoa(c.number)+".answered") {
				continue
			}
			if s.Host == host && errors.Is(syscall.Kill(s.PID, 0), syscall.ESRCH) && !exists(id+".ended") {
				c.gone[id] = c.number
				continue
			}
			waiting = append(waiting, id)
		}
	}
	return waiting, nil
}

func (c *copied) stayingUp() ([]int, error) {
	if c.instance == "" {
		return nil, nil
	}
	host, err := os.Hostname()
	if err != nil {
		return nil, err
	}
	var pids []int
	for _, program := range c.programs {
		paths, err := c.found(program, "started")
		if err != nil {
			return nil, err
		}
		for _, path := range paths {
			var s started
			if err := readJSON(path, &s); err != nil {
				return nil, err
			}
			if s.Host == host && !exists(strings.TrimSuffix(path, ".started")+".ended") {
				pids = append(pids, s.PID)
			}
		}
	}
	return pids, nil
}

func (c *copied) passOverEarlier() error {
	asks, err := os.ReadDir(filepath.Join(c.data, "asks"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if len(asks) == 0 {
		return nil
	}
	if _, err := fmt.Sscanf(asks[len(asks)-1].Name(), "%d", &c.number); err != nil {
		return err
	}
	c.number++
	earlier, err := c.unanswered()
	for _, id := range earlier {
		c.gone[id] = 0
	}
	return err
}

func (c *copied) found(program, kind string) ([]string, error) {
	return filepath.Glob(filepath.Join(c.data, program, "[0-9]*."+kind))
}

func (c *copied) during(ctx context.Context, what string, args []string) (ended, []report, error) {
	return c.measuring(ctx, what, func() (ended, error) { return project.workOrRun(ctx, c, args) })
}

func (c *copied) measuring(ctx context.Context, what string, work func() (ended, error)) (ended, []report, error) {
	if err := c.ask(ctx, what); err != nil {
		return ended{}, nil, err
	}
	number := c.number
	e, err := work()
	if err != nil {
		return e, nil, err
	}
	if err := c.ask(ctx, idle); err != nil {
		return e, nil, err
	}
	reports, err := c.reportsOf(number)
	return e, reports, err
}

func (c *copied) begin(ctx context.Context) error {
	if c.tool == leakTool {
		if err := c.nextAsk(leaking); err != nil {
			return err
		}
	}
	fmt.Fprintf(os.Stderr, "building and starting %s\n", c.source)
	c.begun = true
	err := project.startOrUp(ctx, c)
	c.up = err == nil
	return err
}

func (c *copied) finish(ctx context.Context, code int, err error) (int, error) {
	if !c.begun {
		return code, err
	}
	stopErr := stopSuite(context.WithoutCancel(ctx), c)
	all, examined := c.examine()
	if printCrashes(all) {
		if problem := errors.Join(err, stopErr); problem != nil {
			fmt.Fprintf(os.Stderr, "measure: %v\n", problem)
		}
		return exitFindings, nil
	}
	switch {
	case ctx.Err() != nil || err != nil && project.start != nil:
		examined = nil
	case !c.up && examined != nil:
		examined = fmt.Errorf("if nothing above says why: %w", examined)
	}
	return code, errors.Join(err, stopErr, examined)
}

func (c *copied) counted(ctx context.Context, args []string) (ended, map[string]float64, error) {
	e, reports, err := c.during(ctx, counting, args)
	if err != nil {
		return e, nil, err
	}
	if err := c.didWork(e, reports); err != nil {
		return e, nil, err
	}
	counts, err := c.countsOf(&e, reports)
	return e, counts, errors.Join(err, c.forget(reports))
}

func (c *copied) didWork(e ended, reports []report) error {
	why := ""
	switch {
	case failed(e) && !e.found:
		why = "isn't one to measure, since it wasn't done or a scenario didn't pass"
	case len(reports) == 0:
		why = "was done, but no program built to be measured reported from it"
	default:
		return nil
	}
	said, err := c.saidLast()
	return errors.Join(fmt.Errorf("the work %s: it took %s and ended with %s\n%s", why, e.wall.Round(time.Millisecond), e, said), err)
}

func (c *copied) saidLast() (string, error) {
	out, outErr := os.ReadFile(c.said + ".out")
	said, errErr := os.ReadFile(c.said + ".err")
	return tail(out) + tail(said), errors.Join(outErr, errErr)
}

func (c *copied) sayKilled() {
	if len(c.gone) > 0 {
		fmt.Printf("Without a last report, so not in the figures: %d processes of %s, which were killed, became another program or called os.Exit outside their main package.\n", len(c.gone), strings.Join(c.programs, " and "))
	}
}

func (c *copied) reportsOf(number int) ([]report, error) {
	var reports []report
	for _, program := range c.programs {
		paths, err := c.found(program, strconv.Itoa(number)+".*")
		if err != nil {
			return nil, err
		}
		of := map[string]report{}
		for _, path := range paths {
			id, kind, _ := strings.Cut(filepath.Base(path), "."+strconv.Itoa(number)+".")
			if kind == "answered" {
				continue
			}
			if _, ok := of[id]; !ok {
				of[id] = report{program, id, map[string]string{}}
			}
			of[id].files[kind] = path
		}
		for _, one := range of {
			reports = append(reports, one)
		}
	}
	slices.SortFunc(reports, func(a, b report) int { return strings.Compare(a.program+a.id, b.program+b.id) })
	return reports, nil
}

func (c *copied) forget(reports []report) error {
	for _, one := range reports {
		for _, path := range one.files {
			if err := os.Remove(path); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c *copied) countsOf(e *ended, reports []report) (map[string]float64, error) {
	sum := map[string]float64{}
	for _, one := range reports {
		counts := map[string]float64{}
		if err := readJSON(one.files[counting], &counts); err != nil {
			return nil, err
		}
		for name, value := range counts {
			if name == "peak" {
				sum[name] = max(sum[name], value)
			} else {
				sum[name] += value
			}
		}
	}
	if c.instance != "" {
		e.processor, e.peak = time.Duration(sum["processor"]*float64(time.Second)), sum["peak"]
	}
	return sum, nil
}

func (c *copied) examine() ([]tally, error) {
	var all []tally
	any := false
	for _, program := range c.programs {
		t := tally{program: program}
		failures, err := c.found(program, "failed")
		if err != nil {
			return nil, err
		}
		if len(failures) > 0 {
			text, err := os.ReadFile(failures[0])
			return nil, errors.Join(err, errors.New(string(text)))
		}
		paths, err := c.found(program, "started")
		if err != nil {
			return nil, err
		}
		for _, path := range paths {
			any = true
			id := strings.TrimSuffix(path, ".started")
			var s started
			if err := readJSON(path, &s); err != nil {
				return nil, err
			}
			if missing := c.missing(s); missing != "" {
				return nil, fmt.Errorf("%s was built without %s, so nothing was measured; what builds it must pass on GOFLAGS, adding to it, not replacing it", program, missing)
			}
			t.started++
			if exists(id + ".ended") {
				t.ended++
			} else {
				t.killed++
			}
			if last := c.gone[id]; last > 0 && (exists(id+"."+strconv.Itoa(last)+".answered") || exists(id+".ended")) {
				return nil, fmt.Errorf("%s took longer than %s to report, so its figures are incomplete; try again on a quieter machine", program, answerLimit)
			}
			crash, err := os.ReadFile(id + ".crash")
			if err != nil {
				return nil, err
			}
			if len(crash) > 0 {
				t.crashes = append(t.crashes, string(crash))
			}
		}
		all = append(all, t)
	}
	if !any {
		return nil, fmt.Errorf("none of the programs built to be measured was started (%s); what starts them must use the ones it builds in the folder it runs in, and a container must also mount $MEASURE_DIR at the same path", strings.Join(c.programs, ", "))
	}
	return all, nil
}

func (c *copied) missing(s started) string {
	switch {
	case c.tool == coverTool && !s.Cover:
		return "-cover"
	case c.tool == raceTool && !s.Race:
		return "-race"
	}
	return ""
}

func printTallies(all []tally) {
	fmt.Printf("\n%-28s %8s %8s %s\n", "program", "started", "ended", "without a last report")
	var never []string
	for _, t := range all {
		if t.started == 0 {
			never = append(never, t.program)
			continue
		}
		fmt.Printf("%-28s %8d %8d %d\n", t.program, t.started, t.ended, t.killed)
	}
	if len(never) > 0 {
		fmt.Printf("Never started, so nothing is known about them: %s\n", strings.Join(never, ", "))
	}
}

func printCrashes(all []tally) bool {
	crashed := false
	for _, t := range all {
		for _, text := range t.crashes {
			crashed = true
			fmt.Printf("\n%s crashed:\n%s\n", t.program, tail([]byte(text)))
		}
	}
	return crashed
}

func readJSON(path string, into any) error {
	text, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(text, into); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return !errors.Is(err, fs.ErrNotExist)
}

func tail(text []byte) string {
	const most = 2000
	return string(text[max(0, len(text)-most):])
}
