//go:build !unix

package lifecycle

import "context"

type Slots struct {
	Indexes []int
}

func AcquireSlots(dir string, n, limit int) (*Slots, error) {
	return nil, Supported()
}

func (s *Slots) Release() {}

func Lock(ctx context.Context, path string) (func(), error) {
	return nil, Supported()
}
