// Package invariants checks the dispatch guarantees directly in SQL. Tests call it after
// every concurrency scenario; the simulator calls it at the end of a run.
package invariants

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Check returns an error describing the first violated invariant, or nil.
func Check(ctx context.Context, pool *pgxpool.Pool) error {
	checks := []struct{ name, sql string }{
		{"order with more than one live offer", `
			SELECT count(*) FROM (SELECT order_id FROM offers WHERE status IN ('PENDING','ACCEPTED')
			GROUP BY order_id HAVING count(*) > 1) x`},
		{"rider reserved differs from live offers", `
			SELECT count(*) FROM riders r WHERE r.reserved <>
			(SELECT count(*) FROM offers o WHERE o.rider_id=r.id AND o.status IN ('PENDING','ACCEPTED'))`},
		{"rider over capacity", `SELECT count(*) FROM riders WHERE reserved > capacity OR reserved < 0`},
		{"rider carrying more undelivered orders than capacity", `
			SELECT count(*) FROM riders r WHERE
			(SELECT count(*) FROM orders o WHERE o.rider_id=r.id AND o.status IN ('READY','PICKED_UP')) > r.capacity`},
		{"order assigned to a rider other than its accepted offer's", `
			SELECT count(*) FROM orders o JOIN offers f ON f.order_id=o.id AND f.status IN ('ACCEPTED','COMPLETED')
			WHERE o.rider_id IS NOT NULL AND f.rider_id <> o.rider_id`},
		{"order with a rider but no accepted offer", `
			SELECT count(*) FROM orders o WHERE o.rider_id IS NOT NULL AND o.status <> 'CANCELLED' AND NOT EXISTS
			(SELECT 1 FROM offers f WHERE f.order_id=o.id AND f.status IN ('ACCEPTED','COMPLETED'))`},
	}
	for _, c := range checks {
		var n int
		if err := pool.QueryRow(ctx, c.sql).Scan(&n); err != nil {
			return fmt.Errorf("%s: %w", c.name, err)
		}
		if n != 0 {
			return fmt.Errorf("invariant violated: %s (%d rows)", c.name, n)
		}
	}
	return nil
}
