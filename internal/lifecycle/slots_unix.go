//go:build unix

package lifecycle

import (
	"context"
	"errors"
	"fmt"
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
	kept := 0
	for i := 1; i <= limit && len(s.Indexes) < n; i++ {
		f, busy, err := lockSlot(dir, i)
		if err != nil {
			s.Release()
			return nil, err
		}
		if busy {
			continue
		}
		if taken != nil && taken(i) {
			f.Close()
			kept++
			continue
		}
		s.Indexes = append(s.Indexes, i)
		s.files = append(s.files, f)
	}
	if len(s.Indexes) < n {
		got := len(s.Indexes)
		s.Release()
		why := fmt.Sprintf("other runs of this project hold slots 1 to %d", limit)
		if kept > 0 {
			why = fmt.Sprintf("other runs of this project hold slots 1 to %d, and %d of them are kept up (proctor env status lists them, proctor env down stops them)", limit, kept)
		}
		return nil, fmt.Errorf("only %d of the %d instance slots asked for are free: %s; wait for them, or ask for fewer instances", got, n, why)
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
