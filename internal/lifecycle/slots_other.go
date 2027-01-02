//go:build !unix

package lifecycle

import (
	"context"
	"os"
	"time"
)

type Slots struct {
	Indexes []int
	Waited  time.Duration
	Yielded bool
}

func AcquireSlots(ctx context.Context, dir string, most, least, limit int, keptUp func(int) bool, turn *Turn) (*Slots, error) {
	return nil, Supported()
}

func AcquireMore(ctx context.Context, dir string, limit int, keptUp func(int) bool, turn *Turn) (*Slots, error) {
	return nil, Supported()
}

func AcquireSlot(ctx context.Context, dir string, i int) (*Slots, bool, error) {
	return nil, false, Supported()
}

func SlotHeld(ctx context.Context, dir string, i int) (bool, error) {
	return false, Supported()
}

func (s *Slots) Release() {}

func Lock(ctx context.Context, path string, waiting func()) (func(), error) {
	return nil, Supported()
}

func HoldShared(path string) error {
	return Supported()
}

func TryLock(path string) (func(), bool, error) {
	return nil, false, Supported()
}

func CreateHeld(path string) (*os.File, error) {
	return nil, Supported()
}

func RemoveUnheld(path string) (removed bool, err error) {
	return false, Supported()
}
