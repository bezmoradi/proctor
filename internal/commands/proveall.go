package commands

import (
	"context"
	"fmt"
	"io"
	"runtime"
	"sync"
	"sync/atomic"

	"proctor/internal/lifecycle"
	"proctor/internal/model"
	"proctor/internal/proof"
	"proctor/internal/runner"
)

const (
	gigabyte          = 1 << 30
	memoryLeftOver    = gigabyte
	memoryOfOneWorker = gigabyte + gigabyte/4
)

func roomFor(each int64) (fit int, available int64, err error) {
	available, err = lifecycle.AvailableMemory()
	return int(max(available-memoryLeftOver, 0) / each), available, err
}

func proofWorkers(proofs int, stderr io.Writer) int {
	fit, _, err := roomFor(memoryOfOneWorker)
	if err != nil {
		fmt.Fprintf(stderr, "%s: it settles one proof at a time, since it can't tell how much memory is available: %s\n", proveCommand, safe(err.Error()))
		return 1
	}
	return max(1, min(proofs, runtime.GOMAXPROCS(0), fit))
}

type settler struct {
	another  bool
	proofs   []model.Proof
	reader   *proofReader
	solver   proof.Solver
	next     atomic.Int64
	together sync.RWMutex
	settled  []chan settled
}

type settled struct {
	result   proofResult
	panicked any
}

func settleProofs(ctx context.Context, proofs []model.Proof, reader *proofReader, solver proof.Solver, workers int, another bool, shown func(proofResult)) *proveDoc {
	doc := &proveDoc{ExitCode: exitOK, Mode: "local", Command: "prove", Trust: localTrust, Counts: map[proof.Result]int{}}
	for _, r := range proofResults {
		doc.Counts[r] = 0
	}
	s := &settler{proofs: proofs, reader: reader, solver: solver, another: another, settled: make([]chan settled, len(proofs))}
	for i := range s.settled {
		s.settled[i] = make(chan settled, 1)
	}
	working, stop := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer wg.Wait()
	defer stop()
	for range workers {
		wg.Go(func() { s.work(working) })
	}
	ended := make(chan struct{})
	go func() { wg.Wait(); close(ended) }()
	for i := range proofs {
		r := s.take(ctx, i, ended)
		shown(r)
		doc.Proofs = append(doc.Proofs, r)
		doc.Counts[r.Verdict]++
		doc.ExitCode = runner.WorseExit(doc.ExitCode, proofExit(r.Verdict))
	}
	doc.Aborted = ctx.Err() != nil && doc.ExitCode != exitOK
	return doc
}

func (s *settler) work(ctx context.Context) {
	engine := s.engine()
	for ctx.Err() == nil {
		i := int(s.next.Add(1)) - 1
		if i >= len(s.proofs) {
			return
		}
		s.settled[i] <- s.settle(ctx, &engine, s.proofs[i])
	}
}

func (s *settler) claim(p model.Proof) proof.Claim {
	c := claimOf(p)
	c.Another = s.another
	return c
}

func (s *settler) engine() *proof.Engine { return proof.NewEngine(s.reader, s.solver, s.reader) }

func (s *settler) settle(ctx context.Context, engine **proof.Engine, p model.Proof) (out settled) {
	defer func() {
		if v := recover(); v != nil {
			out.panicked = v
		}
	}()
	v := s.beside(ctx, *engine, p)
	if v.Scarce && ctx.Err() == nil {
		s.together.Lock()
		defer s.together.Unlock()
		*engine = s.engine()
		v = (*engine).Prove(ctx, s.claim(p))
	}
	return settled{result: s.result(p, v)}
}

func (s *settler) beside(ctx context.Context, engine *proof.Engine, p model.Proof) proof.Verdict {
	s.together.RLock()
	defer s.together.RUnlock()
	return engine.Prove(ctx, s.claim(p))
}

func (s *settler) take(ctx context.Context, i int, ended <-chan struct{}) proofResult {
	if ctx.Err() == nil {
		select {
		case o := <-s.settled[i]:
			return o.unlessPanicked()
		case <-ended:
		}
		select {
		case o := <-s.settled[i]:
			return o.unlessPanicked()
		default:
		}
	}
	<-ended
	return s.result(s.proofs[i], s.engine().Prove(ctx, s.claim(s.proofs[i])))
}

func (o settled) unlessPanicked() proofResult {
	if o.panicked != nil {
		panic(o.panicked)
	}
	return o.result
}

func (s *settler) result(p model.Proof, v proof.Verdict) proofResult {
	r := newProofResult(p, v)
	if r.Verdict == proof.Proven || r.Verdict == proof.Broken {
		r.Assumes = safe(s.reader.assumes(p.Function))
	}
	return r
}
