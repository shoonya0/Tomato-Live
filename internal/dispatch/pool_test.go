package dispatch_test

import (
	"testing"

	"github.com/shoonya0/tomatolive/internal/dispatch"
	"github.com/shoonya0/tomatolive/internal/invariants"
	"github.com/stretchr/testify/require"
)

// Surge widens the search: a rider 12 km out is found, calm does not look past 10 km.
func TestSurgeWidensSearchCalmDoesNot(t *testing.T) {
	e := newEnv(t)
	e.rider(t, "far", 3, 0.108) // ~12 km north
	e.ready(t, "calm")
	_, err := e.d.RunOnce(ctx)
	require.NoError(t, err)
	require.Empty(t, e.offerTo(t, "calm"), "calm: nobody within 10 km")
	require.NoError(t, invariants.Check(ctx, e.pool))

	e2 := newEnv(t)
	e2.rider(t, "far", 3, 0.108)
	for _, id := range []string{"s1", "s2", "s3"} { // 3 waiting orders, no supply nearby
		e2.ready(t, id)
	}
	_, err = e2.d.RunOnce(ctx)
	require.NoError(t, err)
	for _, id := range []string{"s1", "s2", "s3"} {
		require.Equal(t, []string{"far"}, e2.offerTo(t, id), id)
	}
	require.NoError(t, invariants.Check(ctx, e2.pool))
}

// During surge a rider already carrying a poolable order gets the next one,
// even though an idle rider is a little nearer. In calm the nearer idle rider wins.
func TestSurgePrefersPoolingHolderCalmPrefersNearest(t *testing.T) {
	setup := func(t *testing.T, waiting int) *env {
		e := newEnv(t)
		e.rider(t, "idle", 2, 0.003) // ~330 m
		e.rider(t, "holder", 2, 0.008)
		e.ready(t, "carried") // same trip as every seeded order, so a perfect pool
		id, err := e.off.Offer(ctx, "carried", "holder")
		require.NoError(t, err)
		_, err = e.off.Accept(ctx, "holder", id)
		require.NoError(t, err)
		_, err = e.pool.Exec(ctx, `UPDATE dispatch_jobs SET state='DONE' WHERE order_id='carried'`)
		require.NoError(t, err)
		for i := 0; i < waiting; i++ {
			e.ready(t, "w"+string(rune('a'+i)))
		}
		e.d = dispatch.New(e.pool, e.loc, e.off, dispatch.Options{Batch: 1, Workers: 1})
		return e
	}
	holderGot := func(e *env) bool {
		var n int
		require.NoError(t, e.pool.QueryRow(ctx,
			`SELECT count(*) FROM offers WHERE rider_id='holder' AND status='PENDING'`).Scan(&n))
		return n > 0
	}

	calm := setup(t, 1)
	_, err := calm.d.RunOnce(ctx)
	require.NoError(t, err)
	require.False(t, holderGot(calm), "calm: nearest idle rider")
	require.NoError(t, invariants.Check(ctx, calm.pool))

	// supply within 2 km = 1 (holder) + 2 (idle) = 3 slots; 6 waiting orders is surge.
	hot := setup(t, 6)
	_, err = hot.d.RunOnce(ctx)
	require.NoError(t, err)
	require.True(t, holderGot(hot), "surge: pool onto the holder")
	require.NoError(t, invariants.Check(ctx, hot.pool))
}
