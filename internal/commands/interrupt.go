package commands

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"sync"
	"syscall"
)

type output struct {
	w      io.Writer
	counts func(error) bool
	mu     sync.Mutex
	err    error
	failed func(error)
}

func (o *output) Write(p []byte) (int, error) {
	n, err := o.w.Write(p)
	if err != nil && o.counts(err) {
		o.fail(err)
	}
	return n, err
}

func (o *output) fail(err error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.err == nil {
		o.err = err
	}
	if o.failed != nil {
		o.failed(o.err)
	}
}

func (o *output) failure() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.err
}

func (o *output) whenFailed(call func(error)) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.failed = call
	if call != nil && o.err != nil {
		call(o.err)
	}
}

func unwritten(outs ...io.Writer) bool {
	return slices.ContainsFunc(outs, func(w io.Writer) bool {
		o, ok := w.(*output)
		return ok && o.failure() != nil
	})
}

func interruptContext(outs ...io.Writer) (context.Context, context.CancelFunc) {
	ends := []os.Signal{os.Interrupt, syscall.SIGTERM}
	if !signal.Ignored(syscall.SIGHUP) {
		ends = append(ends, syscall.SIGHUP)
	}
	signalled, stop := signal.NotifyContext(context.Background(), ends...)
	brokenPipe := make(chan os.Signal, 1)
	signal.Notify(brokenPipe, syscall.SIGPIPE)
	ctx, cancel := context.WithCancelCause(signalled)
	watch := func(call func(error)) {
		for _, w := range outs {
			if o, ok := w.(*output); ok {
				o.whenFailed(call)
			}
		}
	}
	watch(func(err error) { cancel(fmt.Errorf("the output can't be written: %w", err)) })
	return ctx, func() {
		watch(nil)
		if !unwritten(outs...) {
			signal.Stop(brokenPipe)
		}
		cancel(nil)
		stop()
	}
}
