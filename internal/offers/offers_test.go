package offers_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shoonya0/tomatolive/internal/httpx"
	"github.com/shoonya0/tomatolive/internal/invariants"
	"github.com/shoonya0/tomatolive/internal/offers"
	"github.com/shoonya0/tomatolive/internal/store/pg"
	"github.com/shoonya0/tomatolive/internal/testutil"
	"github.com/stretchr/testify/require"
)

var ctx = context.Background()

func setup(t *testing.T, riders, orders, capacity int) (*pgxpool.Pool, *offers.Service) {
	pool := testutil.NewDB(t)
	for i := 0; i < riders; i++ {
		testutil.SeedRider(t, pool, fmt.Sprintf("r%d", i), capacity)
	}
	for i := 0; i < orders; i++ {
		testutil.SeedReadyOrder(t, pool, fmt.Sprintf("o%d", i))
	}
	return pool, offers.NewService(pool, 30)
}

func apiCode(err error) string {
	var e *httpx.APIError
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

func mustInvariants(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	require.NoError(t, invariants.Check(ctx, pool))
}

// Q1: many riders racing to be offered one order: exactly one live offer.
func TestParallelOffersOneOrderOneLiveOffer(t *testing.T) {
	pool, svc := setup(t, 50, 1, 2)
	var ok atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := svc.Offer(ctx, "o0", fmt.Sprintf("r%d", i)); err == nil {
				ok.Add(1)
			}
		}(i)
	}
	wg.Wait()
	require.EqualValues(t, 1, ok.Load())
	mustInvariants(t, pool)
}

// Capacity: one rider offered 10 orders in parallel never holds more than capacity.
func TestParallelOffersRespectCapacity(t *testing.T) {
	pool, svc := setup(t, 1, 10, 2)
	var ok atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := svc.Offer(ctx, fmt.Sprintf("o%d", i), "r0"); err == nil {
				ok.Add(1)
			} else {
				require.ErrorIs(t, err, offers.ErrNoCapacity)
			}
		}(i)
	}
	wg.Wait()
	require.EqualValues(t, 2, ok.Load())
	mustInvariants(t, pool)
}

func TestOfferRequiresReadyUnassignedOrder(t *testing.T) {
	pool, svc := setup(t, 1, 0, 2)
	testutil.SeedOrder(t, pool, "placed", "PLACED", true, "")
	_, err := svc.Offer(ctx, "placed", "r0")
	require.ErrorIs(t, err, offers.ErrNotOfferable)
	mustInvariants(t, pool)
}

func TestOfflineRiderGetsNoOffer(t *testing.T) {
	pool, svc := setup(t, 1, 1, 2)
	_, err := pool.Exec(ctx, `UPDATE riders SET online=false`)
	require.NoError(t, err)
	_, err = svc.Offer(ctx, "o0", "r0")
	require.ErrorIs(t, err, offers.ErrNoCapacity)
}

func TestAcceptAssignsOrderAndIsIdempotent(t *testing.T) {
	pool, svc := setup(t, 1, 1, 2)
	id, err := svc.Offer(ctx, "o0", "r0")
	require.NoError(t, err)
	_, err = svc.Accept(ctx, "r0", id)
	require.NoError(t, err)
	_, err = svc.Accept(ctx, "r0", id)
	require.NoError(t, err) // retry by the same rider
	var rider string
	require.NoError(t, pool.QueryRow(ctx, `SELECT rider_id FROM orders WHERE id='o0'`).Scan(&rider))
	require.Equal(t, "r0", rider)
	mustInvariants(t, pool)
}

func TestAcceptByOtherRiderIsNotFound(t *testing.T) {
	_, svc := setup(t, 2, 1, 2)
	id, err := svc.Offer(ctx, "o0", "r0")
	require.NoError(t, err)
	_, err = svc.Accept(ctx, "r1", id)
	require.Equal(t, "NOT_FOUND", apiCode(err))
}

// Q2: accepting after the 30 s window loses, even before the sweeper has run.
func TestLateAcceptIsRejectedByDBClock(t *testing.T) {
	pool, svc := setup(t, 1, 1, 2)
	id, err := svc.Offer(ctx, "o0", "r0")
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE offers SET expires_at = now() - interval '1 second'`)
	require.NoError(t, err)
	_, err = svc.Accept(ctx, "r0", id)
	require.Equal(t, "OFFER_EXPIRED", apiCode(err))
	var rider *string
	require.NoError(t, pool.QueryRow(ctx, `SELECT rider_id FROM orders WHERE id='o0'`).Scan(&rider))
	require.Nil(t, rider)
	mustInvariants(t, pool)
}

func TestAcceptAfterSweeperExpiredIt(t *testing.T) {
	pool, svc := setup(t, 1, 1, 2)
	id, _ := svc.Offer(ctx, "o0", "r0")
	_, _ = pool.Exec(ctx, `UPDATE offers SET expires_at = now() - interval '1 second'`)
	n, err := svc.ExpireDue(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	_, err = svc.Accept(ctx, "r0", id)
	require.Equal(t, "OFFER_EXPIRED", apiCode(err))
	mustInvariants(t, pool)
}

func TestExpiredOfferIsNotListed(t *testing.T) {
	pool, svc := setup(t, 1, 2, 2)
	_, _ = svc.Offer(ctx, "o0", "r0")
	_, _ = svc.Offer(ctx, "o1", "r0")
	_, _ = pool.Exec(ctx, `UPDATE offers SET expires_at = now() - interval '1 second' WHERE order_id='o0'`)
	got, err := svc.ListPending(ctx, "r0")
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, "o1", got[0].OrderID)
}

// Expiry releases the reservation exactly once however many sweepers race.
func TestParallelExpireReleasesOnce(t *testing.T) {
	pool, svc := setup(t, 3, 3, 2)
	for i := 0; i < 3; i++ {
		_, err := svc.Offer(ctx, fmt.Sprintf("o%d", i), fmt.Sprintf("r%d", i))
		require.NoError(t, err)
	}
	_, _ = pool.Exec(ctx, `UPDATE offers SET expires_at = now() - interval '1 second'`)
	var total atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			n, err := svc.ExpireDue(ctx)
			require.NoError(t, err)
			total.Add(int32(n))
		}()
	}
	wg.Wait()
	require.EqualValues(t, 3, total.Load())
	var reserved int
	require.NoError(t, pool.QueryRow(ctx, `SELECT sum(reserved) FROM riders`).Scan(&reserved))
	require.Equal(t, 0, reserved)
	mustInvariants(t, pool)
}

// Accept racing the sweeper and a cancel: whatever wins, invariants hold.
func TestAcceptVsExpireVsCancelRace(t *testing.T) {
	for round := 0; round < 20; round++ {
		pool, svc := setup(t, 1, 1, 2)
		id, err := svc.Offer(ctx, "o0", "r0")
		require.NoError(t, err)
		_, _ = pool.Exec(ctx, `UPDATE offers SET expires_at = now() + interval '30 milliseconds'`)
		var wg sync.WaitGroup
		wg.Add(3)
		go func() { defer wg.Done(); _, _ = svc.Accept(ctx, "r0", id) }()
		go func() { defer wg.Done(); _, _ = svc.ExpireDue(ctx) }()
		go func() {
			defer wg.Done()
			_ = pg.WithTx(ctx, pool, func(tx pg.Tx) error {
				if _, err := tx.Exec(ctx, `UPDATE orders SET status='CANCELLED' WHERE id='o0'`); err != nil {
					return err
				}
				return offers.CancelForOrder(ctx, tx, "o0")
			})
		}()
		wg.Wait()
		mustInvariants(t, pool)
	}
}

func TestCancelReleasesLiveOfferAndAccepted(t *testing.T) {
	pool, svc := setup(t, 2, 2, 2)
	a, _ := svc.Offer(ctx, "o0", "r0")
	_, err := svc.Accept(ctx, "r0", a)
	require.NoError(t, err)
	_, _ = svc.Offer(ctx, "o1", "r1")
	for _, o := range []string{"o0", "o1"} {
		require.NoError(t, pg.WithTx(ctx, pool, func(tx pg.Tx) error { return offers.CancelForOrder(ctx, tx, o) }))
		require.NoError(t, pg.WithTx(ctx, pool, func(tx pg.Tx) error { return offers.CancelForOrder(ctx, tx, o) })) // twice is a no-op
	}
	var reserved int
	require.NoError(t, pool.QueryRow(ctx, `SELECT sum(reserved) FROM riders`).Scan(&reserved))
	require.Equal(t, 0, reserved)
}

func TestCompleteReleasesCapacityOnce(t *testing.T) {
	pool, svc := setup(t, 1, 1, 2)
	a, _ := svc.Offer(ctx, "o0", "r0")
	_, err := svc.Accept(ctx, "r0", a)
	require.NoError(t, err)
	for i := 0; i < 2; i++ {
		require.NoError(t, pg.WithTx(ctx, pool, func(tx pg.Tx) error { return offers.Complete(ctx, tx, "o0") }))
	}
	var reserved int
	require.NoError(t, pool.QueryRow(ctx, `SELECT reserved FROM riders WHERE id='r0'`).Scan(&reserved))
	require.Equal(t, 0, reserved)
}

func TestPriorRidersListsExpiredAndRejected(t *testing.T) {
	pool, svc := setup(t, 2, 1, 2)
	_, _ = svc.Offer(ctx, "o0", "r0")
	_, _ = pool.Exec(ctx, `UPDATE offers SET expires_at = now() - interval '1 second'`)
	_, _ = svc.ExpireDue(ctx)
	got, err := svc.PriorRiders(ctx, "o0")
	require.NoError(t, err)
	require.Equal(t, []string{"r0"}, got)
}

// Accept that began before the deadline but waited on the order lock past it must lose.
func TestAcceptWaitingOnLockPastDeadlineLoses(t *testing.T) {
	pool, svc := setup(t, 1, 1, 2)
	id, _ := svc.Offer(ctx, "o0", "r0")
	tx, err := pool.Begin(ctx)
	require.NoError(t, err)
	_, err = tx.Exec(ctx, `SELECT 1 FROM orders WHERE id='o0' FOR UPDATE`)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE offers SET expires_at = now() + interval '300 milliseconds'`)
	require.NoError(t, err)
	res := make(chan error, 1)
	go func() { _, err := svc.Accept(ctx, "r0", id); res <- err }()
	time.Sleep(700 * time.Millisecond)
	require.NoError(t, tx.Commit(ctx))
	require.Equal(t, "OFFER_EXPIRED", apiCode(<-res))
	mustInvariants(t, pool)
}

func TestGhostRiderIsNoCapacity(t *testing.T) {
	_, svc := setup(t, 0, 1, 2)
	_, err := svc.Offer(ctx, "o0", "nobody")
	require.ErrorIs(t, err, offers.ErrNoCapacity)
}

func reserved(t *testing.T, pool *pgxpool.Pool, rider string) int {
	t.Helper()
	var n int
	require.NoError(t, pool.QueryRow(ctx, `SELECT reserved FROM riders WHERE id=$1`, rider).Scan(&n))
	return n
}

func offerStatus(t *testing.T, pool *pgxpool.Pool, id string) string {
	t.Helper()
	var s string
	require.NoError(t, pool.QueryRow(ctx, `SELECT status FROM offers WHERE id=$1`, id).Scan(&s))
	return s
}

func events(t *testing.T, pool *pgxpool.Pool, typ string) int {
	t.Helper()
	var n int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM order_events WHERE type=$1`, typ).Scan(&n))
	return n
}

// twoLiveOffers gives r0 a live offer on o0 (returned) and a second on o1, so a correct
// release leaves reserved at 1 and a double release shows up as 0.
func twoLiveOffers(t *testing.T) (*pgxpool.Pool, *offers.Service, string) {
	pool, svc := setup(t, 2, 2, 2)
	id, err := svc.Offer(ctx, "o0", "r0")
	require.NoError(t, err)
	_, err = svc.Offer(ctx, "o1", "r0")
	require.NoError(t, err)
	return pool, svc, id
}

func TestRejectReleasesAndSkipsRiderNextTime(t *testing.T) {
	pool, svc, id := twoLiveOffers(t)
	orderID, err := svc.Reject(ctx, "r0", id)
	require.NoError(t, err)
	require.Equal(t, "o0", orderID)
	require.Equal(t, "REJECTED", offerStatus(t, pool, id))
	require.Equal(t, 1, reserved(t, pool, "r0"))
	list, err := svc.ListPending(ctx, "r0")
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, "o1", list[0].OrderID)
	prior, err := svc.PriorRiders(ctx, "o0")
	require.NoError(t, err)
	require.Equal(t, []string{"r0"}, prior)
	_, err = svc.Reject(ctx, "r0", id) // repeat is a no-op success
	require.NoError(t, err)
	require.Equal(t, 1, reserved(t, pool, "r0"))
	require.Equal(t, 1, events(t, pool, "offer_rejected"))
	mustInvariants(t, pool)
}

func TestRejectByOtherRiderIsNotFound(t *testing.T) {
	pool, svc, id := twoLiveOffers(t)
	_, err := svc.Reject(ctx, "r1", id)
	var e *httpx.APIError
	require.ErrorAs(t, err, &e)
	require.Equal(t, 404, e.Status)
	require.Equal(t, "PENDING", offerStatus(t, pool, id))
}

func TestRejectLateIsExpiredAndReleasesNothing(t *testing.T) {
	pool, svc, id := twoLiveOffers(t)
	_, _ = pool.Exec(ctx, `UPDATE offers SET expires_at = now() - interval '1 second' WHERE id=$1`, id)
	_, err := svc.Reject(ctx, "r0", id)
	require.Equal(t, "OFFER_EXPIRED", apiCode(err))
	require.Equal(t, 2, reserved(t, pool, "r0")) // the sweeper releases it, not reject
	n, err := svc.ExpireDue(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.Equal(t, 1, reserved(t, pool, "r0"))
	mustInvariants(t, pool)
}

func TestRejectAfterAcceptIsNotAvailable(t *testing.T) {
	pool, svc, id := twoLiveOffers(t)
	_, err := svc.Accept(ctx, "r0", id)
	require.NoError(t, err)
	_, err = svc.Reject(ctx, "r0", id)
	require.Equal(t, "OFFER_NOT_AVAILABLE", apiCode(err))
	require.Equal(t, "ACCEPTED", offerStatus(t, pool, id))
	require.Equal(t, 2, reserved(t, pool, "r0"))
}

func TestAcceptAfterRejectIsNotAvailable(t *testing.T) {
	pool, svc, id := twoLiveOffers(t)
	_, err := svc.Reject(ctx, "r0", id)
	require.NoError(t, err)
	_, err = svc.Accept(ctx, "r0", id)
	require.Equal(t, "OFFER_NOT_AVAILABLE", apiCode(err))
	var rider *string
	require.NoError(t, pool.QueryRow(ctx, `SELECT rider_id FROM orders WHERE id='o0'`).Scan(&rider))
	require.Nil(t, rider)
	require.Equal(t, 1, reserved(t, pool, "r0"))
}

// Many parallel rejects of one offer: all succeed, the reservation is released once.
func TestParallelRejectReleasesOnce(t *testing.T) {
	pool, svc, id := twoLiveOffers(t)
	errs := make([]error, 20)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Add(1)
		go func(i int) { defer wg.Done(); _, errs[i] = svc.Reject(ctx, "r0", id) }(i)
	}
	wg.Wait()
	for _, err := range errs {
		require.NoError(t, err)
	}
	require.Equal(t, 1, reserved(t, pool, "r0"))
	require.Equal(t, 1, events(t, pool, "offer_rejected"))
	mustInvariants(t, pool)
}

// Reject racing the sweeper at the deadline: exactly one of them releases the reservation.
func TestRejectVsExpireReleasesOnce(t *testing.T) {
	for round := 0; round < 20; round++ {
		pool, svc, id := twoLiveOffers(t)
		_, err := pool.Exec(ctx, `UPDATE offers SET expires_at = now() + interval '5 milliseconds' WHERE id=$1`, id)
		require.NoError(t, err)
		var rejErr error
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); _, rejErr = svc.Reject(ctx, "r0", id) }()
		go func() {
			defer wg.Done()
			deadline := time.Now().Add(2 * time.Second)
			for time.Now().Before(deadline) {
				if _, err := svc.ExpireDue(ctx); err != nil {
					return
				}
				var s string
				if pool.QueryRow(ctx, `SELECT status FROM offers WHERE id=$1`, id).Scan(&s) == nil && s != "PENDING" {
					return
				}
			}
		}()
		wg.Wait()
		final := offerStatus(t, pool, id)
		if rejErr == nil {
			require.Equal(t, "REJECTED", final)
		} else {
			require.Equal(t, "OFFER_EXPIRED", apiCode(rejErr))
			require.Equal(t, "EXPIRED", final)
		}
		require.Equal(t, 1, reserved(t, pool, "r0"))
		require.Equal(t, 1, events(t, pool, "offer_rejected")+events(t, pool, "offer_expired"))
		mustInvariants(t, pool)
	}
}

// Reject racing accept on the same offer: exactly one wins and the state matches it.
func TestRejectVsAcceptOneWinner(t *testing.T) {
	for round := 0; round < 20; round++ {
		pool, svc, id := twoLiveOffers(t)
		var accErr, rejErr error
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); _, accErr = svc.Accept(ctx, "r0", id) }()
		go func() { defer wg.Done(); _, rejErr = svc.Reject(ctx, "r0", id) }()
		wg.Wait()
		require.True(t, (accErr == nil) != (rejErr == nil), "accept=%v reject=%v", accErr, rejErr)
		var rider *string
		require.NoError(t, pool.QueryRow(ctx, `SELECT rider_id FROM orders WHERE id='o0'`).Scan(&rider))
		if accErr == nil {
			require.Equal(t, "OFFER_NOT_AVAILABLE", apiCode(rejErr))
			require.Equal(t, "ACCEPTED", offerStatus(t, pool, id))
			require.NotNil(t, rider)
			require.Equal(t, 2, reserved(t, pool, "r0"))
		} else {
			require.Equal(t, "OFFER_NOT_AVAILABLE", apiCode(accErr))
			require.Equal(t, "REJECTED", offerStatus(t, pool, id))
			require.Nil(t, rider)
			require.Equal(t, 1, reserved(t, pool, "r0"))
		}
		mustInvariants(t, pool)
	}
}
