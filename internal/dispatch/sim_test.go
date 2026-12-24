package dispatch_test

import (
	"context"
	"fmt"
	"math/rand"
	"sync"
	"testing"
	"time"

	"github.com/shoonya0/tomatolive/internal/dispatch"
	"github.com/shoonya0/tomatolive/internal/invariants"
	"github.com/shoonya0/tomatolive/internal/offers"
	"github.com/shoonya0/tomatolive/internal/orders"
	"github.com/stretchr/testify/require"
)

// End to end: 3 dispatchers, 40 riders (capacity 2) polling and accepting concurrently,
// 120 READY orders, a third of offers ignored until they expire. Every order must end
// DELIVERED with exactly one rider and the SQL invariants must hold.
func TestSimulationNoDoubleAssignment(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	e := newEnv(t)
	e.off = offers.NewService(e.pool, 1) // 1 s offers so ignored ones recycle quickly
	osvc := orders.NewService(e.pool)
	const riderN, orderN = 40, 120
	for i := 0; i < riderN; i++ {
		e.rider(t, fmt.Sprintf("r%02d", i), 2, 0.0005*float64(i+1))
	}
	for i := 0; i < orderN; i++ {
		e.ready(t, fmt.Sprintf("o%03d", i))
	}
	runCtx, stop := context.WithTimeout(ctx, 60*time.Second)
	defer stop()
	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			dispatch.New(e.pool, e.loc, e.off, dispatch.Options{}).Run(runCtx, func(err error) { t.Error(err) })
		}()
	}
	for i := 0; i < riderN; i++ {
		id := fmt.Sprintf("r%02d", i)
		wg.Add(1)
		go func() {
			defer wg.Done()
			rng := rand.New(rand.NewSource(int64(len(id)) + time.Now().UnixNano()))
			me := orders.Actor{ID: id, Role: "rider"}
			for runCtx.Err() == nil {
				list, err := e.off.ListPending(runCtx, id)
				if err != nil {
					return
				}
				for _, o := range list {
					if rng.Intn(3) == 0 {
						continue // ignore: let it expire
					}
					if _, err := e.off.Accept(runCtx, id, o.OfferID); err != nil {
						continue
					}
					_, _ = osvc.Transition(runCtx, o.OrderID, "PICKED_UP", me)
					_, _ = osvc.Transition(runCtx, o.OrderID, "DELIVERED", me)
				}
				time.Sleep(50 * time.Millisecond)
			}
		}()
	}
	require.Eventually(t, func() bool {
		var n int
		_ = e.pool.QueryRow(ctx, `SELECT count(*) FROM orders WHERE status='DELIVERED'`).Scan(&n)
		return n == orderN
	}, 55*time.Second, 500*time.Millisecond)
	stop()
	wg.Wait()
	require.NoError(t, invariants.Check(ctx, e.pool))
	var multi int
	require.NoError(t, e.pool.QueryRow(ctx, `SELECT count(*) FROM (SELECT order_id FROM offers
		WHERE status IN ('ACCEPTED','COMPLETED') GROUP BY order_id HAVING count(*)<>1) x`).Scan(&multi))
	require.Zero(t, multi)
}
