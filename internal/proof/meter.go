package proof

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"time"
)

const (
	billion     = 1_000_000_000
	HungWork    = billion
	solverLimit = 4 * HungWork
	notesLimit  = 1_000_000
	notesShare  = 10
	ownLimit    = 20 * time.Minute
)

var (
	errSolverLimit = fmt.Errorf("%d billion units of Z3's work, where a question that hangs counts as %d billion", solverLimit/billion, HungWork/billion)
	errOwnLimit    = fmt.Errorf("%d minutes of its own calculations", int(ownLimit.Minutes()))
)

type meter struct {
	solver Solver
	runner Runner
	stop   context.CancelCauseFunc
	work   int64
	limit  int64
	asked  int64
	left   time.Duration
	since  time.Time
	clock  *time.Timer
	scarce bool
	noting bool
}

func (e *Engine) startMeter(ctx context.Context) context.Context {
	limited, stop := context.WithCancelCause(ctx)
	e.meter = &meter{solver: e.solver, runner: e.runner, stop: stop, limit: solverLimit, left: ownLimit, since: time.Now()}
	e.meter.clock = time.AfterFunc(ownLimit, func() { stop(errOwnLimit) })
	return limited
}

func (m *meter) end() {
	m.clock.Stop()
	m.stop(nil)
}

func (m *meter) pause() (resume func()) {
	m.clock.Stop()
	m.left -= time.Since(m.since)
	return func() {
		m.since = time.Now()
		m.clock.Reset(max(m.left, 0))
	}
}

func (m *meter) count(work int64) {
	if m.work += work; m.work >= m.limit {
		m.stop(errSolverLimit)
	}
}

func (m *meter) allowNotes(settled int64) {
	m.noting, m.limit = true, m.work+notesLimit+settled/notesShare
}

func (m *meter) Find(ctx context.Context, q Question) Answer {
	if m.noting && !q.Quick {
		return Answer{Undecided: "a note isn't worth a long question"}
	}
	defer m.pause()()
	q.Brief = m.noting
	a := m.solver.Find(ctx, q)
	m.asked += a.Work
	m.count(a.Work)
	m.scarce = m.scarce || a.Scarce
	return a
}

func (m *meter) Evaluate(ctx context.Context, t Table) ([][]*big.Int, error) {
	defer m.pause()()
	rows, work, err := m.solver.Evaluate(ctx, t)
	m.count(work)
	m.watch(err)
	return rows, err
}

func (m *meter) Run(ctx context.Context, function string, cases []Case) ([]Outcome, error) {
	defer m.pause()()
	outcomes, err := m.runner.Run(ctx, function, cases)
	m.watch(err)
	return outcomes, err
}

func (m *meter) read(ctx context.Context, from Reader, function string) (Function, error) {
	defer m.pause()()
	f, err := from.Function(ctx, function)
	m.watch(err)
	return f, err
}

func (m *meter) watch(err error) { m.scarce = m.scarce || IsScarcity(err) }

func (e *Engine) unfinished(limited context.Context) error {
	limit := context.Cause(limited)
	if errors.Is(limit, errSolverLimit) || errors.Is(limit, errOwnLimit) {
		return fmt.Errorf("Proctor stops a proof after %w, and this one was still %s; let requires allow fewer inputs, or split the function", limit, e.doing)
	}
	return fmt.Errorf("%w while it was %s", errInterrupted, e.doing)
}
