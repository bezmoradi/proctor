//go:build unix

package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"

	"proctor/internal/runlog"
)

type Slots struct {
	Indexes []int
	Waited  time.Duration
	Yielded bool
	files   []*os.File
}

const slotsLock = "slots.lock"

var errWaitInterrupted = errors.New("another process holds it, and the wait for it was interrupted")

func lockSlots(ctx context.Context, dir string) (func(), error) {
	release, err := Lock(ctx, filepath.Join(dir, slotsLock), nil)
	if err != nil {
		return nil, fmt.Errorf("the lock on the instance numbers: %w", err)
	}
	return release, nil
}

func AcquireSlots(ctx context.Context, dir string, most, least, limit int, keptUp func(int) bool, turn *Turn) (*Slots, error) {
	release, err := lockSlots(ctx, dir)
	if err != nil {
		return nil, err
	}
	defer release()
	s := &Slots{}
	short := &Shortage{Asked: least, Limit: limit}
	if turn != nil {
		if short.Ahead, err = turn.ahead(); err != nil {
			return nil, err
		}
	}
	if short.Ahead > 0 {
		most = limit
	} else if most > least {
		wanting, err := standingTurns(filepath.Join(dir, MoreTurn))
		if err != nil {
			return nil, err
		}
		if len(wanting) > 0 {
			most, s.Yielded = least, true
		}
	}
	for i := 1; i <= limit && len(s.Indexes) < most; i++ {
		f, busy, err := lockSlot(dir, i)
		if err != nil {
			s.Release()
			return nil, err
		}
		switch kept := keptUp(i); {
		case kept:
			short.Kept = append(short.Kept, i)
			if !busy {
				f.Close()
			}
		case busy:
			short.Busy = append(short.Busy, i)
		default:
			s.Indexes = append(s.Indexes, i)
			s.files = append(s.files, f)
		}
	}
	if len(s.Indexes) < least || short.Ahead > 0 {
		s.Release()
		return nil, short
	}
	return s, nil
}

func AcquireMore(ctx context.Context, dir string, limit int, keptUp func(int) bool, turn *Turn) (*Slots, error) {
	release, err := lockSlots(ctx, dir)
	if err != nil {
		return nil, err
	}
	defer release()
	waiting, err := standingTurns(filepath.Join(dir, NumbersTurn))
	if err != nil || len(waiting) > 0 {
		return nil, err
	}
	if ahead, err := turn.ahead(); err != nil || ahead > 0 {
		return nil, err
	}
	for i := 1; i <= limit; i++ {
		f, busy, err := lockSlot(dir, i)
		switch {
		case err != nil:
			return nil, err
		case busy:
		case keptUp(i):
			f.Close()
		default:
			return &Slots{Indexes: []int{i}, files: []*os.File{f}}, nil
		}
	}
	return nil, nil
}

func AcquireSlot(ctx context.Context, dir string, i int) (*Slots, bool, error) {
	release, err := lockSlots(ctx, dir)
	if err != nil {
		return nil, false, err
	}
	defer release()
	f, busy, err := lockSlot(dir, i)
	if err != nil || busy {
		return nil, busy, err
	}
	return &Slots{Indexes: []int{i}, files: []*os.File{f}}, false, nil
}

func SlotHeld(ctx context.Context, dir string, i int) (bool, error) {
	release, err := lockSlots(ctx, dir)
	if err != nil {
		return false, err
	}
	defer release()
	f, busy, err := lockSlot(dir, i)
	if err != nil || busy {
		return busy, err
	}
	f.Close()
	return false, nil
}

func lockSlot(dir string, i int) (*os.File, bool, error) {
	return tryLock(filepath.Join(dir, "slot-"+strconv.Itoa(i)+".lock"))
}

func tryLock(path string) (*os.File, bool, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, false, err
	}
	busy, err := lockOpen(f)
	if err != nil || busy {
		f.Close()
		return nil, busy, err
	}
	return f, false, nil
}

func lockOpen(f *os.File) (busy bool, err error) {
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return true, nil
	}
	return false, err
}

func CreateHeld(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	busy, err := lockOpen(f)
	if err == nil && (busy || !isStill(path, f)) {
		err = errors.New("another process took the new file")
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func isStill(path string, f *os.File) bool {
	named, err := os.Lstat(path)
	if err != nil {
		return false
	}
	opened, err := f.Stat()
	return err == nil && os.SameFile(named, opened)
}

func RemoveUnheld(path string) (removed bool, err error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return false, err
	}
	defer f.Close()
	busy, err := lockOpen(f)
	if err != nil || busy || !isStill(path, f) {
		return false, err
	}
	if err := os.Remove(path); err != nil {
		return false, err
	}
	return true, nil
}

func (s *Slots) Release() {
	for _, f := range s.files {
		f.Close()
	}
	s.files = nil
}

var held struct {
	sync.Mutex
	files map[string]*os.File
}

func HoldShared(path string) error {
	held.Lock()
	defer held.Unlock()
	if held.files[path] != nil {
		return nil
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB); err != nil {
		f.Close()
		return err
	}
	if held.files == nil {
		held.files = map[string]*os.File{}
	}
	held.files[path] = f
	return nil
}

func TryLock(path string) (func(), bool, error) {
	f, busy, err := tryLock(path)
	if err != nil || busy {
		return nil, busy, err
	}
	return func() { f.Close() }, false, nil
}

func Lock(ctx context.Context, path string, waiting func()) (func(), error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	began, waited := time.Now(), false
	for {
		busy, err := lockOpen(f)
		if err != nil {
			f.Close()
			return nil, err
		}
		if !busy {
			if waited {
				runlog.From(ctx).Info("lock taken after a wait", "path", ShownPath(path), "waited_ms", time.Since(began).Milliseconds())
			}
			return func() { f.Close() }, nil
		}
		if !waited {
			waited = true
			runlog.From(ctx).Info("waiting for a lock", "path", ShownPath(path))
		}
		if waiting != nil {
			waiting()
			waiting = nil
		}
		if err := pause(ctx); err != nil {
			f.Close()
			return nil, err
		}
	}
}
