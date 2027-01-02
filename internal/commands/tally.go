package commands

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bezmoradi/proctor/protocol/duration"
	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/model"
	"proctor/internal/runner"
)

const (
	farFirst = 20 * time.Second
	farMost  = 5 * time.Minute
)

type tally struct {
	mu      sync.Mutex
	began   time.Time
	total   int
	results map[string]runner.Result
	running map[int]underway
}

type underway struct {
	Instance int     `json:"instance"`
	Scenario string  `json:"scenario"`
	ForS     float64 `json:"for_s"`
	since    time.Time
}

func newTally() *tally {
	return &tally{began: time.Now(), results: map[string]runner.Result{}, running: map[int]underway{}}
}

func (t *tally) following(instance int, next func(runner.Progress)) func(runner.Progress) {
	return func(ev runner.Progress) {
		t.update(instance, ev)
		if next != nil {
			next(ev)
		}
	}
}

func onceReady(queue *runner.Queue, next func(runner.Progress)) func(runner.Progress) {
	return func(ev runner.Progress) {
		if ev.Done && ev.Result == runner.NotRun && ev.Reason == runner.ReasonEnvironmentNotReady {
			queue.TakeBackStart()
			return
		}
		next(ev)
	}
}

func (t *tally) update(instance int, ev runner.Progress) {
	t.mu.Lock()
	defer t.mu.Unlock()
	name := progressName(ev)
	t.total = ev.Total
	if !ev.Done {
		t.running[instance] = underway{Instance: instance, Scenario: name, since: time.Now()}
		return
	}
	if t.running[instance].Scenario == name {
		delete(t.running, instance)
	}
	if name != model.FixturesPhase && name != runner.RefreshProgress {
		t.results[fmt.Sprintf("%d\x00%s", instance, name)] = ev.Result
	}
}

func (t *tally) counts() (done, failed, errors int) {
	for _, r := range t.results {
		switch r {
		case runner.Fail:
			failed++
		case runner.Error:
			errors++
		}
	}
	return len(t.results), failed, errors
}

func (t *tally) done() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.results)
}

func (t *tally) fields() []any {
	t.mu.Lock()
	defer t.mu.Unlock()
	done, failed, errors := t.counts()
	running := []underway{}
	for _, u := range t.running {
		u.ForS = time.Since(u.since).Round(time.Second).Seconds()
		running = append(running, u)
	}
	slices.SortFunc(running, func(a, b underway) int { return a.Instance - b.Instance })
	return []any{"done", done, "of", t.total, "failed", failed, "errors", errors, "running", running}
}

func (t *tally) line() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	after := ", after " + duration.Format(time.Since(t.began).Round(time.Second))
	if t.total == 0 {
		return "no scenario has started yet" + after
	}
	done, failed, errors := t.counts()
	parts := []string{fmt.Sprintf("%d of %s done", done, plural.Count(t.total, "scenario"))}
	if failed > 0 {
		parts = append(parts, fmt.Sprintf("%d failed", failed))
	}
	if errors > 0 {
		parts = append(parts, plural.Count(errors, "error"))
	}
	return strings.Join(parts, ", ") + after
}

func (t *tally) tell(w io.Writer) (stop func()) {
	if w == nil {
		return func() {}
	}
	ended := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		next := farFirst
		for {
			select {
			case <-ended:
				return
			case <-time.After(next):
				fmt.Fprintf(w, "proctor run: %s\n", t.line())
				next = min(2*next, farMost)
			}
		}
	})
	return func() { close(ended); wg.Wait() }
}
