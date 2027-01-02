package commands

import (
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"proctor/internal/runner"
)

const progressEvery = 15 * time.Second

type progressLog struct {
	w      io.Writer
	mu     *sync.Mutex
	prefix string
	stop   chan struct{}
}

func newProgress(w io.Writer, off bool) (func(runner.Progress), func()) {
	return newInstanceProgress(w, off, "", &sync.Mutex{})
}

func newInstanceProgress(w io.Writer, off bool, prefix string, mu *sync.Mutex) (func(runner.Progress), func()) {
	if off {
		return nil, func() {}
	}
	p := &progressLog{w: w, mu: mu, prefix: prefix}
	return p.update, p.close
}

func (p *progressLog) update(ev runner.Progress) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.halt()
	if ev.Done && ev.Reason != "" {
		fmt.Fprintf(p.w, "%s[%d/%d] %-8s %-10s (%s)\n", p.prefix, ev.Index, ev.Total, ev.Result, safe(progressName(ev)), safe(ev.Reason))
		return
	}
	if ev.Done {
		cleanup := ""
		if ev.Cleanup != "" {
			cleanup = "  cleanup " + string(ev.Cleanup)
		}
		fmt.Fprintf(p.w, "%s[%d/%d] %-8s %-10s %.1fs%s\n", p.prefix, ev.Index, ev.Total, ev.Result, safe(progressName(ev)), ev.Elapsed.Seconds(), cleanup)
		if ev.Scenario != nil {
			fmt.Fprintf(p.w, "%s           cause: %s\n", p.prefix, safe(progressCause(*ev.Scenario)))
		}
		return
	}
	stop := make(chan struct{})
	p.stop = stop
	go p.watch(ev, time.Now(), stop)
}

func progressCause(sc runner.ScenarioResult) string {
	if line := firstFailure(sc); line != "" {
		return line
	}
	where, detail := briefFailure(sc)
	if where = strings.TrimSpace(where); detail == "" {
		return where
	}
	return strings.TrimPrefix(where+": "+shortLine(detail), ": ")
}

func (p *progressLog) watch(ev runner.Progress, began time.Time, stop chan struct{}) {
	t := time.NewTicker(progressEvery)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
		}
		p.mu.Lock()
		select {
		case <-stop:
		default:
			secs := int(time.Since(began).Round(time.Second) / time.Second)
			fmt.Fprintf(p.w, "%s[%d/%d] %-8s %-10s %ds\n", p.prefix, ev.Index, ev.Total, "running", safe(progressName(ev)), secs)
		}
		p.mu.Unlock()
	}
}

func progressName(ev runner.Progress) string {
	name := ev.ID
	if ev.Table != "" {
		name = ev.Table + "/" + ev.ID
	}
	return name + roundNote(ev.Round)
}

func (p *progressLog) halt() {
	if p.stop != nil {
		close(p.stop)
		p.stop = nil
	}
}

func (p *progressLog) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.halt()
}
