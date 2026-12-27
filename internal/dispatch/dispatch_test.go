package dispatch_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shoonya0/tomatolive/internal/dispatch"
	"github.com/shoonya0/tomatolive/internal/invariants"
	"github.com/shoonya0/tomatolive/internal/offers"
	"github.com/shoonya0/tomatolive/internal/riders"
	"github.com/shoonya0/tomatolive/internal/testutil"
	"github.com/stretchr/testify/require"
)

var ctx = context.Background()

type env struct {
	pool *pgxpool.Pool
	loc  *riders.Locations
	off  *offers.Service
	d    *dispatch.Dispatcher
}

func newEnv(t *testing.T) *env {
	pool := testutil.NewDB(t)
	rdb, prefix := testutil.NewRedis(t)
	loc := riders.NewLocations(rdb, prefix)
	off := offers.NewService(pool, 30)
	return &env{pool, loc, off, dispatch.New(pool, loc, off, dispatch.Options{})}
}

// rider seeds a rider at a given latitude offset (0.001 deg ~ 111 m) from the restaurant (35.0, 139.0).
func (e *env) rider(t *testing.T, id string, capacity int, dLat float64) {
	testutil.SeedRider(t, e.pool, id, capacity)
	_, err := e.loc.Update(ctx, id, 35.0+dLat, 139.0, time.Now())
	require.NoError(t, err)
}

func (e *env) ready(t *testing.T, id string) {
	testutil.SeedReadyOrder(t, e.pool, id)
	_, err := e.pool.Exec(ctx, `INSERT INTO dispatch_jobs(order_id) VALUES ($1)`, id)
	require.NoError(t, err)
}

func (e *env) offerTo(t *testing.T, orderID string) []string {
	rows, err := e.pool.Query(ctx, `SELECT rider_id FROM offers WHERE order_id=$1 AND status='PENDING'`, orderID)
	require.NoError(t, err)
	defer rows.Close()
	var out []string
	for rows.Next() {
		var r string
		require.NoError(t, rows.Scan(&r))
		out = append(out, r)
	}
	return out
}

func (e *env) jobState(t *testing.T, orderID string) string {
	var s string
	require.NoError(t, e.pool.QueryRow(ctx, `SELECT state FROM dispatch_jobs WHERE order_id=$1 ORDER BY id DESC LIMIT 1`, orderID).Scan(&s))
	return s
}

func TestNearestRiderGetsTheOffer(t *testing.T) {
	e := newEnv(t)
	e.rider(t, "far", 2, 0.02)
	e.rider(t, "near", 2, 0.001)
	e.rider(t, "mid", 2, 0.01)
	e.ready(t, "o1")
	n, err := e.d.RunOnce(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.Equal(t, []string{"near"}, e.offerTo(t, "o1"))
	require.Equal(t, "DONE", e.jobState(t, "o1"))
	require.NoError(t, invariants.Check(ctx, e.pool))
}

func TestRiderAtCapacityIsSkipped(t *testing.T) {
	e := newEnv(t)
	e.rider(t, "full", 1, 0.001)
	e.rider(t, "free", 1, 0.01)
	e.ready(t, "o0")
	e.ready(t, "o1")
	_, err := e.off.Offer(ctx, "o0", "full")
	require.NoError(t, err)
	_, err = e.d.RunOnce(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{"free"}, e.offerTo(t, "o1"))
}

func TestNoRiderKeepsJobQueuedWithBackoffAndRecordsEvent(t *testing.T) {
	e := newEnv(t)
	e.ready(t, "o1")
	_, err := e.d.RunOnce(ctx)
	require.NoError(t, err)
	require.Equal(t, "QUEUED", e.jobState(t, "o1"))
	var future bool
	require.NoError(t, e.pool.QueryRow(ctx, `SELECT run_at > now() + interval '1 second' FROM dispatch_jobs WHERE order_id='o1'`).Scan(&future))
	require.True(t, future)
	var n int
	require.NoError(t, e.pool.QueryRow(ctx, `SELECT count(*) FROM order_events WHERE order_id='o1' AND type='no_rider_available'`).Scan(&n))
	require.Equal(t, 1, n)
	// not due yet: the next tick does nothing
	got, err := e.d.RunOnce(ctx)
	require.NoError(t, err)
	require.Equal(t, 0, got)
}

func TestExpiredOfferMovesToNextRiderAndSkipsDecliner(t *testing.T) {
	e := newEnv(t)
	e.rider(t, "a", 2, 0.001)
	e.rider(t, "b", 2, 0.01)
	e.ready(t, "o1")
	_, _ = e.d.RunOnce(ctx)
	require.Equal(t, []string{"a"}, e.offerTo(t, "o1"))
	_, _ = e.pool.Exec(ctx, `UPDATE offers SET expires_at = now() - interval '1 second'`)
	require.NoError(t, e.d.Sweep(ctx))
	_, err := e.d.RunOnce(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{"b"}, e.offerTo(t, "o1")) // a is nearer but already timed out
	require.NoError(t, invariants.Check(ctx, e.pool))
}

func TestDeclinerIsReofferedWhenTheOnlyCandidate(t *testing.T) {
	e := newEnv(t)
	e.rider(t, "a", 2, 0.001)
	e.ready(t, "o1")
	_, _ = e.d.RunOnce(ctx)
	_, _ = e.pool.Exec(ctx, `UPDATE offers SET expires_at = now() - interval '1 second'`)
	require.NoError(t, e.d.Sweep(ctx))
	_, err := e.d.RunOnce(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{"a"}, e.offerTo(t, "o1"))
}

func TestCancelledOrderJobIsDroppedWithoutOffer(t *testing.T) {
	e := newEnv(t)
	e.rider(t, "a", 2, 0.001)
	e.ready(t, "o1")
	_, _ = e.pool.Exec(ctx, `UPDATE orders SET status='CANCELLED'`)
	_, err := e.d.RunOnce(ctx)
	require.NoError(t, err)
	require.Empty(t, e.offerTo(t, "o1"))
	require.Equal(t, "DONE", e.jobState(t, "o1"))
}

func TestSweepRequeuesOrphanedReadyOrder(t *testing.T) {
	e := newEnv(t)
	e.rider(t, "a", 2, 0.001)
	testutil.SeedReadyOrder(t, e.pool, "o1") // READY but its job was lost
	require.NoError(t, e.d.Sweep(ctx))
	require.NoError(t, e.d.Sweep(ctx)) // idempotent
	var n int
	require.NoError(t, e.pool.QueryRow(ctx, `SELECT count(*) FROM dispatch_jobs WHERE order_id='o1' AND state='QUEUED'`).Scan(&n))
	require.Equal(t, 1, n)
	_, _ = e.d.RunOnce(ctx)
	require.Equal(t, []string{"a"}, e.offerTo(t, "o1"))
}

func TestCrashedWorkerLeaseIsRecovered(t *testing.T) {
	e := newEnv(t)
	e.rider(t, "a", 2, 0.001)
	e.ready(t, "o1")
	// A worker claimed the job and died: run_at sits in the future under the lease.
	_, _ = e.pool.Exec(ctx, `UPDATE dispatch_jobs SET run_at = now() + interval '10 seconds'`)
	n, _ := e.d.RunOnce(ctx)
	require.Equal(t, 0, n)
	_, _ = e.pool.Exec(ctx, `UPDATE dispatch_jobs SET run_at = now() - interval '1 second'`)
	_, err := e.d.RunOnce(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{"a"}, e.offerTo(t, "o1"))
}

// Several dispatchers draining the same queue: every order gets exactly one offer.
func TestParallelDispatchersNeverDoubleOffer(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 30; i++ {
		e.rider(t, fmt.Sprintf("r%02d", i), 2, 0.001*float64(i+1))
	}
	for i := 0; i < 40; i++ {
		e.ready(t, fmt.Sprintf("o%02d", i))
	}
	var wg sync.WaitGroup
	for w := 0; w < 6; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			d := dispatch.New(e.pool, e.loc, e.off, dispatch.Options{})
			for i := 0; i < 6; i++ {
				_, err := d.RunOnce(ctx)
				require.NoError(t, err)
			}
		}()
	}
	wg.Wait()
	var offered int
	require.NoError(t, e.pool.QueryRow(ctx, `SELECT count(DISTINCT order_id) FROM offers WHERE status='PENDING'`).Scan(&offered))
	require.Equal(t, 40, offered)
	require.NoError(t, invariants.Check(ctx, e.pool))
}

// More full riders nearby than the candidate window: a free rider further out still gets it.
func TestFreeRiderBeyondFullNearOnesIsFound(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 60; i++ {
		e.rider(t, fmt.Sprintf("r%02d", i), 1, 0.0005*float64(i+1))
	}
	_, err := e.pool.Exec(ctx, `UPDATE riders SET reserved=1 WHERE id < 'r58'`) // 58 nearest are full
	require.NoError(t, err)
	e.ready(t, "o1")
	_, err = e.d.RunOnce(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{"r58"}, e.offerTo(t, "o1"))
}

func TestGhostRiderInRedisIsSkipped(t *testing.T) {
	e := newEnv(t)
	_, err := e.loc.Update(ctx, "ghost", 35.0001, 139.0, time.Now()) // no riders row
	require.NoError(t, err)
	e.rider(t, "real", 2, 0.01)
	e.ready(t, "o1")
	_, err = e.d.RunOnce(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{"real"}, e.offerTo(t, "o1"))
}

// Riders who all let it expire are retried least-recently-offered first, so a nearer
// unresponsive rider cannot capture the order.
func TestPriorRidersRotate(t *testing.T) {
	e := newEnv(t)
	e.rider(t, "a", 2, 0.001)
	e.rider(t, "b", 2, 0.01)
	e.ready(t, "o1")
	var got []string
	for i := 0; i < 4; i++ {
		_, err := e.d.RunOnce(ctx)
		require.NoError(t, err)
		got = append(got, e.offerTo(t, "o1")...)
		_, _ = e.pool.Exec(ctx, `UPDATE offers SET expires_at = now() - interval '1 second' WHERE status='PENDING'`)
		require.NoError(t, e.d.Sweep(ctx))
	}
	require.Equal(t, []string{"a", "b", "a", "b"}, got)
}

func TestPoisonJobIsNotRequeuedUntilItsHoldEnds(t *testing.T) {
	e := newEnv(t)
	testutil.SeedReadyOrder(t, e.pool, "o1")
	_, err := e.pool.Exec(ctx, `INSERT INTO dispatch_jobs(order_id, state, run_at) VALUES ('o1','POISON', now() + interval '60 seconds')`)
	require.NoError(t, err)
	require.NoError(t, e.d.Sweep(ctx))
	var n int
	require.NoError(t, e.pool.QueryRow(ctx, `SELECT count(*) FROM dispatch_jobs WHERE state='QUEUED'`).Scan(&n))
	require.Equal(t, 0, n)
	_, _ = e.pool.Exec(ctx, `UPDATE dispatch_jobs SET run_at = now() - interval '1 second'`)
	require.NoError(t, e.d.Sweep(ctx))
	require.NoError(t, e.pool.QueryRow(ctx, `SELECT count(*) FROM dispatch_jobs WHERE state='QUEUED'`).Scan(&n))
	require.Equal(t, 1, n)
}

func TestRejectedOfferMovesToNextRider(t *testing.T) {
	e := newEnv(t)
	e.rider(t, "a", 2, 0.001)
	e.rider(t, "b", 2, 0.01)
	e.ready(t, "o1")
	_, _ = e.d.RunOnce(ctx)
	require.Equal(t, []string{"a"}, e.offerTo(t, "o1"))
	var id string
	require.NoError(t, e.pool.QueryRow(ctx, `SELECT id FROM offers WHERE order_id='o1'`).Scan(&id))
	_, err := e.off.Reject(ctx, "a", id)
	require.NoError(t, err)
	require.NoError(t, e.d.Sweep(ctx))
	_, err = e.d.RunOnce(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{"b"}, e.offerTo(t, "o1")) // a is nearer but declined
	require.NoError(t, invariants.Check(ctx, e.pool))
}
