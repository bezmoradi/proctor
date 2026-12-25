package main

import (
	"errors"
	"os"
	"sync"
	"time"
)

type outputEnd struct {
	f        *os.File
	draining bool
	left     int
	once     sync.Once
	settled  chan struct{}
}

func newOutputEnd(f *os.File) *outputEnd {
	return &outputEnd{f: f, settled: make(chan struct{})}
}

func (o *outputEnd) Read(b []byte) (int, error) {
	for {
		if o.draining {
			if n := o.pending(b); n > 0 {
				return n, nil
			}
			o.draining = false
			o.settle()
		}
		n, err := o.f.Read(b)
		if n == 0 && errors.Is(err, os.ErrDeadlineExceeded) {
			_ = o.f.SetReadDeadline(time.Time{})
			o.draining, o.left = true, streamLimit
			continue
		}
		if err != nil {
			o.settle()
		}
		return n, err
	}
}

func (o *outputEnd) pending(b []byte) int {
	if o.left == 0 {
		return 0
	}
	n := readNow(o.f, b[:min(len(b), o.left)])
	o.left -= n
	return n
}

func (o *outputEnd) settle() {
	o.once.Do(func() { close(o.settled) })
}

func settle(ends ...*outputEnd) {
	for _, o := range ends {
		if err := o.f.SetReadDeadline(time.Now()); errors.Is(err, os.ErrNoDeadline) {
			time.AfterFunc(drainGrace, o.settle)
		}
	}
	for _, o := range ends {
		<-o.settled
	}
}
