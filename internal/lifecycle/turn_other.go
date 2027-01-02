//go:build !unix

package lifecycle

import "context"

type Turn struct{}

func TakeTurn(ctx context.Context, of string) (*Turn, error) { return nil, Supported() }

func (t *Turn) Leave() error { return Supported() }

func LockInTurn(ctx context.Context, path string, n Notice) (func(), error) {
	return nil, Supported()
}
