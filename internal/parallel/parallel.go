package parallel

import (
	"runtime"
	"sync"
	"sync/atomic"
)

type FirstPanic struct {
	mu  sync.Mutex
	v   any
	set bool
}

func (f *FirstPanic) Catch() {
	if v := recover(); v != nil {
		f.mu.Lock()
		defer f.mu.Unlock()
		if !f.set {
			f.v, f.set = v, true
		}
	}
}

func (f *FirstPanic) Raise() {
	if f.set {
		panic(f.v)
	}
}

func Each(n int, do func(i int)) {
	workers := min(runtime.GOMAXPROCS(0), n)
	if workers <= 1 {
		for i := range n {
			do(i)
		}
		return
	}
	var (
		next   atomic.Int64
		wg     sync.WaitGroup
		caught FirstPanic
	)
	for range workers {
		wg.Go(func() {
			defer caught.Catch()
			for i := int(next.Add(1)) - 1; i < n; i = int(next.Add(1)) - 1 {
				do(i)
			}
		})
	}
	wg.Wait()
	caught.Raise()
}
