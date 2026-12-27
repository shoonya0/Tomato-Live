package dispatch_test

import (
	"fmt"
	"sync"
	"testing"

	"github.com/shoonya0/tomatolive/internal/dispatch"
	"github.com/shoonya0/tomatolive/internal/invariants"
	"github.com/shoonya0/tomatolive/internal/offers"
	"github.com/shoonya0/tomatolive/internal/riders"
	"github.com/shoonya0/tomatolive/internal/testutil"
	"github.com/stretchr/testify/require"
)

// brokenRedisEnv is an env whose Redis client is closed, so every candidate lookup fails.
func brokenRedisEnv(t *testing.T, maxErrors int) *env {
	pool := testutil.NewDB(t)
	rdb, prefix := testutil.NewRedis(t)
	require.NoError(t, rdb.Close())
	loc := riders.NewLocations(rdb, prefix)
	off := offers.NewService(pool, 30)
	return &env{pool, loc, off, dispatch.New(pool, loc, off, dispatch.Options{MaxErrors: maxErrors})}
}

type jobRow struct {
	state     string
	attempts  int
	lastError *string
	holdSec   float64 // run_at - now()
}

func (e *env) job(t *testing.T, orderID string) jobRow {
	t.Helper()
	var j jobRow
	require.NoError(t, e.pool.QueryRow(ctx, `SELECT state, attempts, last_error, extract(epoch FROM run_at - now())
		FROM dispatch_jobs WHERE order_id=$1 ORDER BY id DESC LIMIT 1`, orderID).Scan(&j.state, &j.attempts, &j.lastError, &j.holdSec))
	return j
}

// A Redis failure is a real failure: the job stays QUEUED with a backoff and the error
// recorded, no offer is made, and Postgres is left consistent.
func TestRedisErrorRequeuesJobWithBackoff(t *testing.T) {
	e := brokenRedisEnv(t, 10)
	testutil.SeedRider(t, e.pool, "a", 2)
	e.ready(t, "o1")
	n, err := e.d.RunOnce(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	j := e.job(t, "o1")
	require.Equal(t, "QUEUED", j.state)
	require.Equal(t, 1, j.attempts)
	require.NotNil(t, j.lastError)
	require.NotEmpty(t, *j.lastError)
	require.Greater(t, j.holdSec, 0.5) // 1-5 s jittered backoff, not retried on the next tick
	require.Less(t, j.holdSec, 5.5)
	require.Empty(t, e.offerTo(t, "o1"))
	require.NoError(t, invariants.Check(ctx, e.pool))
}

// After MaxErrors failed attempts the job is POISON, held 60 s, and the sweeper does not
// queue a fresh job for the order during the hold.
func TestFailingJobBecomesPoisonAfterMaxErrors(t *testing.T) {
	e := brokenRedisEnv(t, 3)
	e.ready(t, "o1")
	for i := 1; i <= 3; i++ {
		_, err := e.d.RunOnce(ctx)
		require.NoError(t, err)
		j := e.job(t, "o1")
		require.Equal(t, i, j.attempts)
		if i < 3 {
			require.Equal(t, "QUEUED", j.state)
			_, err = e.pool.Exec(ctx, `UPDATE dispatch_jobs SET run_at = now()`) // skip the backoff
			require.NoError(t, err)
		}
	}
	j := e.job(t, "o1")
	require.Equal(t, "POISON", j.state)
	require.Greater(t, j.holdSec, 55.0)
	n, err := e.d.RunOnce(ctx)
	require.NoError(t, err)
	require.Equal(t, 0, n) // POISON is never leased
	require.NoError(t, e.d.Sweep(ctx))
	var queued int
	require.NoError(t, e.pool.QueryRow(ctx, `SELECT count(*) FROM dispatch_jobs WHERE state='QUEUED'`).Scan(&queued))
	require.Equal(t, 0, queued)
}

// Many sweepers at once (several server instances): each orphaned READY order gets exactly
// one queued job and each overdue offer is expired once.
func TestConcurrentSweepsAreIdempotent(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 3; i++ {
		e.rider(t, fmt.Sprintf("r%d", i), 2, 0.001)
		testutil.SeedReadyOrder(t, e.pool, fmt.Sprintf("o%d", i)) // no job: orphaned
	}
	for i := 3; i < 6; i++ {
		testutil.SeedReadyOrder(t, e.pool, fmt.Sprintf("o%d", i))
		_, err := e.off.Offer(ctx, fmt.Sprintf("o%d", i), fmt.Sprintf("r%d", i-3))
		require.NoError(t, err)
	}
	_, err := e.pool.Exec(ctx, `UPDATE offers SET expires_at = now() - interval '1 second'`)
	require.NoError(t, err)
	errs := make([]error, 8)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Add(1)
		go func(i int) { defer wg.Done(); errs[i] = e.d.Sweep(ctx) }(i)
	}
	wg.Wait()
	for _, err := range errs {
		require.NoError(t, err)
	}
	var queued, perOrderMax, expiredEvents, reserved int
	require.NoError(t, e.pool.QueryRow(ctx, `SELECT count(*), COALESCE(max(c),0) FROM
		(SELECT count(*) c FROM dispatch_jobs WHERE state='QUEUED' GROUP BY order_id) x`).Scan(&queued, &perOrderMax))
	require.NoError(t, e.pool.QueryRow(ctx, `SELECT count(*) FROM order_events WHERE type='offer_expired'`).Scan(&expiredEvents))
	require.NoError(t, e.pool.QueryRow(ctx, `SELECT sum(reserved) FROM riders`).Scan(&reserved))
	require.Equal(t, 6, queued) // 3 orphans + 3 whose offer expired
	require.Equal(t, 1, perOrderMax)
	require.Equal(t, 3, expiredEvents)
	require.Equal(t, 0, reserved)
	require.NoError(t, invariants.Check(ctx, e.pool))
}
