package ports

import "context"

type AvatarSource interface {
	URL(ctx context.Context, userID string) (string, error)
}
