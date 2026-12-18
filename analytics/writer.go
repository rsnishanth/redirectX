package analytics

import "context"

// ClickWriter persists a batch of clicks.
type ClickWriter interface {
	WriteBatch(ctx context.Context, clicks []Click) error
}
