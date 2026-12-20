//go:build unix

package lifecycle

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

type Slots struct {
	Indexes []int
	files   []*os.File
}

func AcquireSlots(dir string, n, limit int, taken func(int) bool) (*Slots, error) {
	s := &Slots{}
	short := &Shortage{Asked: n, Limit: limit}
	for i := 1; i <= limit && len(s.Indexes) < n; i++ {
		f, busy, err := lockSlot(dir, i)
		if err != nil {
			s.Release()
			return nil, err
		}
		switch {
		case busy:
			short.Busy = append(short.Busy, i)
		case taken != nil && taken(i):
			f.Close()
			short.Kept = append(short.Kept, i)
		default:
			s.Indexes = append(s.Indexes, i)
			s.files = append(s.files, f)
		}
	}
	if len(s.Indexes) < n {
		s.Release()
		return nil, short
	}
	return s, nil
}

func AcquireSlot(dir string, i int) (*Slots, bool, error) {
	f, busy, err := lockSlot(dir, i)
	if err != nil || busy {
		return nil, busy, err
	}
	return &Slots{Indexes: []int{i}, files: []*os.File{f}}, false, nil
}

func lockSlot(dir string, i int) (*os.File, bool, error) {
	f, err := os.OpenFile(filepath.Join(dir, "slot-"+strconv.Itoa(i)+".lock"), os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, false, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, true, nil
		}
		return nil, false, err
	}
	return f, false, nil
}

func (s *Slots) Release() {
	for _, f := range s.files {
		f.Close()
	}
	s.files = nil
}

func Lock(ctx context.Context, path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { f.Close() }, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			f.Close()
			return nil, err
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}
