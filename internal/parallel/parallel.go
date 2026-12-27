package parallel

import "sync"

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
