package commands

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/lifecycle"
	"proctor/internal/runlog"
	"proctor/internal/runner"
)

const (
	growEvery    = 5 * time.Second
	growWorth    = 10 * time.Second
	startsItSave = 3
)

type testing struct {
	mu      sync.Mutex
	queue   *runner.Queue
	now     int
	entered []bool
	took    []bool
	ended   chan struct{}
}

func newTesting(used, room int, queue *runner.Queue) *testing {
	t := &testing{queue: queue, now: used, entered: make([]bool, room), took: make([]bool, room), ended: make(chan struct{})}
	for k := range used {
		t.entered[k], t.took[k] = true, true
	}
	return t
}

func (t *testing) enter(k int) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.now == 0 || t.queue.Left() == 0 {
		return false
	}
	t.now++
	t.entered[k], t.took[k] = true, true
	t.queue.AddInstance()
	return true
}

func (t *testing) drop(k int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.took[k] = false
	t.queue.DropInstance()
}

func (t *testing) leave(k int) (last bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.entered[k] {
		return false
	}
	t.now--
	if t.now > 0 {
		return false
	}
	close(t.ended)
	return true
}

type extraInstance struct {
	slots   *lifecycle.Slots
	joined  bool
	settled chan struct{}
}

func (e *extraInstance) join() {
	if e != nil {
		e.joined = true
		close(e.settled)
	}
}

func (e *extraInstance) end() {
	if e == nil {
		return
	}
	e.slots.Release()
	if !e.joined {
		close(e.settled)
	}
}

func (e *extraInstance) whileNeeded(ctx context.Context, queue *runner.Queue) (context.Context, func()) {
	if e == nil {
		return ctx, func() {}
	}
	ctx, cancel := context.WithCancel(ctx)
	go func() {
		select {
		case <-queue.Emptied():
			cancel()
		case <-ctx.Done():
		}
	}()
	return ctx, cancel
}

type growth struct {
	base       string
	share      sharing
	queue      *runner.Queue
	testing    *testing
	far        *tally
	says       io.Writer
	brief      bool
	room, used int
	code       *codeMark

	mu       sync.Mutex
	first    time.Time
	starting time.Duration
}

func (g *growth) ready(took time.Duration) {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.first.IsZero() {
		g.first = time.Now()
	}
	g.starting = max(g.starting, took)
}

func (g *growth) worthIt() bool {
	g.mu.Lock()
	first, starting := g.first, g.starting
	g.mu.Unlock()
	done, left := g.far.done(), g.queue.Left()
	if first.IsZero() || done == 0 {
		return false
	}
	ahead := time.Since(first) * time.Duration(left) / time.Duration(done)
	return ahead > max(growWorth, startsItSave*starting)
}

func (g *growth) fits() (bool, error) {
	fit, _, err := roomFor(memoryOfOneInstance)
	if err != nil {
		return false, fmt.Errorf("the available memory: %w", err)
	}
	load, err := lifecycle.LoadAverage()
	if err != nil {
		return false, fmt.Errorf("the computer's load: %w", err)
	}
	return fit > 0 && load < float64(runtime.GOMAXPROCS(0)), nil
}

func (g *growth) watch(ctx context.Context, add func(slots *lifecycle.Slots) *extraInstance) {
	log := runlog.From(ctx)
	stop := func(err error) {
		log.Warn("the run keeps its number of instances", "problem", err.Error())
		fmt.Fprintf(g.says, "proctor run: it keeps the %s it has, since whether there is room for more can't be told: %s\n", plural.Count(g.used, "instance"), safe(err.Error()))
	}
	var turn *lifecycle.Turn
	leave := func() error {
		if turn == nil {
			return nil
		}
		left := turn
		turn = nil
		return left.Leave()
	}
	defer func() {
		if err := leave(); err != nil {
			stop(err)
		}
	}()
	for g.used < g.room {
		select {
		case <-ctx.Done():
			return
		case <-g.queue.Emptied():
			return
		case <-g.testing.ended:
			return
		case <-time.After(growEvery):
		}
		fits, err := g.fits()
		if err == nil && (!fits || !g.worthIt()) {
			err = leave()
			if err == nil {
				continue
			}
		}
		if err == nil && turn == nil {
			turn, err = lifecycle.TakeTurn(ctx, filepath.Join(g.base, lifecycle.MoreTurn))
			log.Info("the run wants another instance", "instances", g.used)
		}
		var slots *lifecycle.Slots
		if err == nil {
			slots, err = lifecycle.AcquireMore(ctx, g.base, g.share.allowed, keptAt(g.base), turn)
		}
		if err == nil && slots == nil {
			continue
		}
		if err == nil {
			if err = leave(); err != nil {
				slots.Release()
			}
		}
		if err != nil {
			if ctx.Err() == nil {
				stop(err)
			}
			return
		}
		if why := g.code.changed(); why != "" {
			slots.Release()
			log.Info("the run keeps its number of instances", "why", why)
			fmt.Fprintf(g.says, "proctor run: it keeps the %s it has, since %s\n", plural.Count(g.used, "instance"), safe(why))
			return
		}
		number := slots.Indexes[0]
		log.Info("another instance starts", "instance", number, "done", g.far.done(), "left", g.queue.Left())
		if !g.brief {
			fmt.Fprintf(g.says, "proctor run: instance %d starts too, since there is room for it: %s\n", number, g.far.line())
		}
		extra := add(slots)
		<-extra.settled
		if !extra.joined {
			return
		}
	}
}
