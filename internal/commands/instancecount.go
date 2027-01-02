package commands

import (
	"fmt"
	"io"
	"runtime"
	"slices"
	"time"

	"github.com/bezmoradi/proctor/protocol/duration"
	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/integrity"
	"proctor/internal/lifecycle"
	"proctor/internal/model"
	"proctor/internal/runner"
)

const (
	memoryOfOneInstance = gigabyte
	coresOfOneInstance  = 2
	worthSharing        = 20 * time.Second
)

type sharing struct {
	units   []runner.SpecFile
	plan    lifecycle.Plan
	held    shareCounts
	allowed int
	capped  bool
	config  string
	repeat  int
}

func shareOut(rep *integrity.Report, files []runner.SpecFile, env *model.Environment, config string, repeat int) sharing {
	units, pieces := splitPieces(rep, files)
	weighed := planFiles(rep, units)
	return sharing{units: units, plan: lifecycle.MakePlan(weighed), held: heldCounts(files, pieces, weighed), allowed: env.MaxInstances(), capped: env.Instances != nil, config: config, repeat: max(repeat, 1)}
}

func (s sharing) parts() int { return max(len(s.plan.Units)*s.repeat, 1) }

func (s sharing) queue(used int) (*runner.Queue, map[string]bool) {
	plan := s.plan
	if used == 1 {
		plan.Units = slices.Clone(plan.Units)
		slices.SortStableFunc(plan.Units, func(a, b []int) int { return a[0] - b[0] })
	}
	queue := planQueue(s.units, plan, used, s.repeat)
	placed := map[string]bool{}
	for _, f := range slices.Concat(queue.First, queue.Last) {
		placed[f.Path] = true
	}
	return queue, placed
}

type instanceCount struct {
	most, least int
	chosen      bool
	why         string
}

func (s sharing) count(asked int) instanceCount {
	if asked == 0 {
		return s.choose()
	}
	n := min(asked, s.parts())
	return instanceCount{most: n, least: n, why: fmt.Sprintf("not the %d asked for: %s", asked, sharedWhy(s.plan, s.held, s.repeat))}
}

func (s sharing) choose() instanceCount {
	c := instanceCount{most: s.allowed, least: 1, chosen: true, why: fmt.Sprintf("the most %s allows (environment.instances.max)", s.config)}
	if !s.capped {
		c.why = fmt.Sprintf("since %s sets no environment.instances.max", s.config)
	}
	if s.allowed == 1 {
		return c
	}
	atMost := func(n int, why string) {
		if n < c.most {
			c.most, c.why = n, why
		}
	}
	atMost(s.parts(), "since "+sharedWhy(s.plan, s.held, s.repeat))
	if c.most == 1 {
		return c
	}
	cores := runtime.GOMAXPROCS(0)
	atMost(coresHold(), fmt.Sprintf("since Proctor may use %s and chooses at most one instance for every %d", plural.Count(cores, "core"), coresOfOneInstance))
	fit, available, err := roomFor(memoryOfOneInstance)
	if err != nil {
		atMost(1, "since Proctor can't tell how much memory is available: "+err.Error())
	} else {
		atMost(max(fit, 1), fmt.Sprintf("since %.1f GB of memory is available, and Proctor counts %d GB for each instance and leaves %d GB free", float64(available)/gigabyte, memoryOfOneInstance/gigabyte, memoryLeftOver/gigabyte))
	}
	return c
}

func coresHold() int { return max(runtime.GOMAXPROCS(0)/coresOfOneInstance, 1) }

func (s sharing) room(c instanceCount, used int) int {
	if !c.chosen {
		return used
	}
	return max(used, min(s.allowed, s.parts(), coresHold()))
}

func (s sharing) request(asked int, count *instanceCount) slotRequest {
	return slotRequest{who: "proctor run", need: "this run needs " + plural.Count(count.least, "free instance number"), config: s.config, limit: s.allowed, waits: count.chosen,
		count: func() (most, least int) {
			*count = s.count(asked)
			return count.most, count.least
		}}
}

func (s sharing) reason(c instanceCount, asked int, slots *lifecycle.Slots) string {
	used := len(slots.Indexes)
	switch {
	case slots.Yielded && used < c.most:
		return "since an earlier run of this project gets the next free instance number"
	case !c.chosen && used == asked:
		return "as asked for"
	case c.chosen && used < c.most:
		return fmt.Sprintf("since no more of the instance numbers 1 to %d are free", s.allowed)
	}
	return c.why
}

func (s sharing) say(w io.Writer, brief bool, c instanceCount, asked int, slots *lifecycle.Slots) {
	repeat, used := "", len(slots.Indexes)
	switch {
	case brief, !c.chosen && used == asked, c.chosen && (s.allowed == 1 || s.parts() == 1):
		return
	case c.chosen:
		repeat = fmt.Sprintf("; --instances %d starts as many again", used)
	}
	fmt.Fprintf(w, "proctor run: %s, %s%s\n", plural.Count(used, "instance"), safe(s.reason(c, asked, slots)), repeat)
}

func (s sharing) sayHowToShare(w io.Writer, brief bool, asked int, out *runner.Outcome) {
	if brief || asked != 0 || s.capped || s.parts() == 1 || out.ExitCode != exitOK {
		return
	}
	var took time.Duration
	for _, sc := range out.Scenarios {
		took += time.Duration(sc.DurationMS * float64(time.Millisecond))
	}
	if took < worthSharing {
		return
	}
	fmt.Fprintf(w, "proctor run: the scenarios took %s on 1 instance, since %s has no environment.instances.max; several instances can share them and end sooner: %s, and Proctor chooses how many this computer can take (docs/guides/parallel-instances.md)\n",
		duration.Format(took.Round(time.Second)), safe(s.config), model.RaiseInstancesMax)
}
