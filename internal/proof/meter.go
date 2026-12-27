package proof

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"time"
)

const (
	solverLimit = 4_000_000_000
	ownLimit    = 20 * time.Minute
)

var (
	errSolverLimit = fmt.Errorf("%d billion units of Z3's work, which are the same on every machine", solverLimit/1_000_000_000)
	errOwnLimit    = fmt.Errorf("%d minutes of its own calculations", int(ownLimit.Minutes()))
)

type meter struct {
	solver Solver
	runner Runner
	stop   context.CancelCauseFunc
	work   int64
	left   time.Duration
	since  time.Time
	clock  *time.Timer
}

func (e *Engine) startMeter(ctx context.Context) context.Context {
	limited, stop := context.WithCancelCause(ctx)
	e.meter = &meter{solver: e.solver, runner: e.runner, stop: stop, left: ownLimit, since: time.Now()}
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
	if m.work += work; m.work >= solverLimit {
		m.stop(errSolverLimit)
	}
}

func (m *meter) Find(ctx context.Context, q Question) Answer {
	defer m.pause()()
	a := m.solver.Find(ctx, q)
	m.count(a.Work)
	return a
}

func (m *meter) Evaluate(ctx context.Context, t Table) ([][]*big.Int, error) {
	defer m.pause()()
	rows, work, err := m.solver.Evaluate(ctx, t)
	m.count(work)
	return rows, err
}

func (m *meter) Run(ctx context.Context, function string, cases []Case) ([]Outcome, error) {
	defer m.pause()()
	return m.runner.Run(ctx, function, cases)
}

func (m *meter) read(ctx context.Context, from Reader, function string) (Function, error) {
	defer m.pause()()
	return from.Function(ctx, function)
}

func (e *Engine) unfinished(limited context.Context) error {
	limit := context.Cause(limited)
	if errors.Is(limit, errSolverLimit) || errors.Is(limit, errOwnLimit) {
		return fmt.Errorf("Proctor stops a proof after %w, and this one was still %s; let requires allow fewer inputs, or split the function", limit, e.doing)
	}
	return fmt.Errorf("%w while it was %s", errInterrupted, e.doing)
}
