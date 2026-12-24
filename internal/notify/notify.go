// Package notify is the small seam that lets services announce changes (after commit)
// without importing the tracking package.
package notify

import "context"

// Notifier receives best-effort change announcements. Implementations must not block
// for long and must never fail a request; Postgres stays the source of truth.
type Notifier interface {
	OrderChanged(ctx context.Context, orderID string)
	RiderMoved(ctx context.Context, riderID string, lat, lng float64)
}

// Nop is the default when tracking is not wired.
type Nop struct{}

func (Nop) OrderChanged(context.Context, string)                 {}
func (Nop) RiderMoved(context.Context, string, float64, float64) {}
