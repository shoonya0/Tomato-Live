package offers_test

import (
	"sync"
	"testing"
	"time"

	"github.com/shoonya0/tomatolive/internal/offers"
	"github.com/shoonya0/tomatolive/internal/store/pg"
	"github.com/stretchr/testify/require"
)

// The order moved on (cancelled without CancelForOrder reaching the offer) while the offer
// was live: accept must cancel the offer, give the slot back and answer OFFER_NOT_AVAILABLE.
func TestAcceptWhenOrderMovedOnCancelsOffer(t *testing.T) {
	pool, svc := setup(t, 1, 1, 2)
	id, err := svc.Offer(ctx, "o0", "r0")
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE orders SET status='CANCELLED' WHERE id='o0'`)
	require.NoError(t, err)
	_, err = svc.Accept(ctx, "r0", id)
	require.Equal(t, "OFFER_NOT_AVAILABLE", apiCode(err))
	var status string
	var reserved int
	var rider *string
	require.NoError(t, pool.QueryRow(ctx, `SELECT status FROM offers WHERE id=$1`, id).Scan(&status))
	require.NoError(t, pool.QueryRow(ctx, `SELECT reserved FROM riders WHERE id='r0'`).Scan(&reserved))
	require.NoError(t, pool.QueryRow(ctx, `SELECT rider_id FROM orders WHERE id='o0'`).Scan(&rider))
	require.Equal(t, "CANCELLED", status)
	require.Equal(t, 0, reserved)
	require.Nil(t, rider)
	mustInvariants(t, pool)
}

func TestAcceptCancelledOfferIsNotAvailable(t *testing.T) {
	pool, svc := setup(t, 1, 1, 2)
	id, err := svc.Offer(ctx, "o0", "r0")
	require.NoError(t, err)
	require.NoError(t, pg.WithTx(ctx, pool, func(tx pg.Tx) error { return offers.CancelForOrder(ctx, tx, "o0") }))
	_, err = svc.Accept(ctx, "r0", id)
	require.Equal(t, "OFFER_NOT_AVAILABLE", apiCode(err))
	mustInvariants(t, pool)
}

// The same rider tapping accept many times at once: every call succeeds, the order is
// assigned once and one slot is held.
func TestParallelAcceptOfOneOfferAssignsOnce(t *testing.T) {
	pool, svc := setup(t, 1, 1, 2)
	id, err := svc.Offer(ctx, "o0", "r0")
	require.NoError(t, err)
	errs := make([]error, 20)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Add(1)
		go func(i int) { defer wg.Done(); _, errs[i] = svc.Accept(ctx, "r0", id) }(i)
	}
	wg.Wait()
	for _, err := range errs {
		require.NoError(t, err)
	}
	var assigned, reserved int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM order_events WHERE type='assigned'`).Scan(&assigned))
	require.NoError(t, pool.QueryRow(ctx, `SELECT reserved FROM riders WHERE id='r0'`).Scan(&reserved))
	require.Equal(t, 1, assigned)
	require.Equal(t, 1, reserved)
	mustInvariants(t, pool)
}

// Accept, the sweeper and a cancel racing at the deadline, with every error checked: the
// order always ends CANCELLED, nothing stays live and the slot is back.
func TestAcceptVsExpireVsCancelRaceChecksErrors(t *testing.T) {
	for round := 0; round < 20; round++ {
		pool, svc := setup(t, 1, 1, 2)
		id, err := svc.Offer(ctx, "o0", "r0")
		require.NoError(t, err)
		_, err = pool.Exec(ctx, `UPDATE offers SET expires_at = now() + interval '5 milliseconds'`)
		require.NoError(t, err)
		var accErr, expErr, cancelErr error
		var wg sync.WaitGroup
		wg.Add(3)
		go func() { defer wg.Done(); _, accErr = svc.Accept(ctx, "r0", id) }()
		go func() { defer wg.Done(); time.Sleep(5 * time.Millisecond); _, expErr = svc.ExpireDue(ctx) }()
		go func() {
			defer wg.Done()
			cancelErr = pg.WithTx(ctx, pool, func(tx pg.Tx) error {
				if _, err := tx.Exec(ctx, `SELECT 1 FROM orders WHERE id='o0' FOR UPDATE`); err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, `UPDATE orders SET status='CANCELLED' WHERE id='o0'`); err != nil {
					return err
				}
				return offers.CancelForOrder(ctx, tx, "o0")
			})
		}()
		wg.Wait()
		require.NoError(t, expErr)
		require.NoError(t, cancelErr)
		if accErr != nil {
			require.Contains(t, []string{"OFFER_EXPIRED", "OFFER_NOT_AVAILABLE"}, apiCode(accErr), accErr)
		}
		var live, reserved int
		require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM offers WHERE status IN ('PENDING','ACCEPTED')`).Scan(&live))
		require.NoError(t, pool.QueryRow(ctx, `SELECT reserved FROM riders WHERE id='r0'`).Scan(&reserved))
		require.Equal(t, 0, live) // the cancel always ends whatever offer is live
		require.Equal(t, 0, reserved)
		mustInvariants(t, pool)
	}
}
