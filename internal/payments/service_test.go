package payments_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shoonya0/tomatolive/internal/httpx"
	"github.com/shoonya0/tomatolive/internal/money"
	"github.com/shoonya0/tomatolive/internal/payments"
	"github.com/shoonya0/tomatolive/internal/testutil"
	"github.com/stretchr/testify/require"
)

func seed(t *testing.T, status string, autoAccept bool) (*pgxpool.Pool, *payments.Service) {
	pool := testutil.NewDB(t)
	testutil.SeedOrder(t, pool, "o1", status, false, "")
	_, err := pool.Exec(context.Background(), `UPDATE restaurants SET auto_accept=$1`, autoAccept)
	require.NoError(t, err)
	return pool, payments.NewService(pool)
}

func state(t *testing.T, pool *pgxpool.Pool) (status string, paid bool, events int) {
	ctx := context.Background()
	require.NoError(t, pool.QueryRow(ctx, `SELECT status, paid FROM orders WHERE id='o1'`).Scan(&status, &paid))
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM payment_events`).Scan(&events))
	return
}

func code(err error) string {
	if e, ok := err.(*httpx.APIError); ok {
		return e.Code
	}
	return ""
}

func TestPaymentMarksPaidManualStaysPlaced(t *testing.T) {
	pool, svc := seed(t, "PLACED", false)
	applied, err := svc.Apply(context.Background(), "evt1", "o1", money.Amount(1000))
	require.NoError(t, err)
	require.True(t, applied)
	s, paid, n := state(t, pool)
	require.Equal(t, "PLACED", s)
	require.True(t, paid)
	require.Equal(t, 1, n)
}

func TestAutoAcceptMovesPlacedToAccepted(t *testing.T) {
	pool, svc := seed(t, "PLACED", true)
	_, err := svc.Apply(context.Background(), "evt1", "o1", money.Amount(1000))
	require.NoError(t, err)
	s, paid, _ := state(t, pool)
	require.Equal(t, "ACCEPTED", s)
	require.True(t, paid)
	var n int
	require.NoError(t, pool.QueryRow(context.Background(), `SELECT count(*) FROM order_events WHERE order_id='o1' AND type='status'`).Scan(&n))
	require.Equal(t, 1, n)
}

func TestCancelledStaysCancelledButPaymentRecorded(t *testing.T) {
	pool, svc := seed(t, "CANCELLED", true)
	_, err := svc.Apply(context.Background(), "evt1", "o1", money.Amount(1000))
	require.NoError(t, err)
	s, paid, n := state(t, pool)
	require.Equal(t, "CANCELLED", s)
	require.True(t, paid)
	require.Equal(t, 1, n)
}

func TestDuplicateEventIsNoOp(t *testing.T) {
	pool, svc := seed(t, "PLACED", true)
	_, err := svc.Apply(context.Background(), "evt1", "o1", money.Amount(1000))
	require.NoError(t, err)
	applied, err := svc.Apply(context.Background(), "evt1", "o1", money.Amount(1000))
	require.NoError(t, err)
	require.False(t, applied)
	_, _, n := state(t, pool)
	require.Equal(t, 1, n)
}

func TestAmountMismatchRejectedAndNotRecorded(t *testing.T) {
	pool, svc := seed(t, "PLACED", true)
	_, err := svc.Apply(context.Background(), "evt1", "o1", money.Amount(999))
	require.Equal(t, "AMOUNT_MISMATCH", code(err))
	s, paid, n := state(t, pool)
	require.Equal(t, "PLACED", s)
	require.False(t, paid)
	require.Equal(t, 0, n)
}

func TestUnknownOrderRejected(t *testing.T) {
	pool, svc := seed(t, "PLACED", false)
	_, err := svc.Apply(context.Background(), "evt1", "nope", money.Amount(1000))
	require.Equal(t, "NOT_FOUND", code(err))
	_, _, n := state(t, pool)
	require.Equal(t, 0, n)
}

func TestParallelSameEventOneEffect(t *testing.T) {
	pool, svc := seed(t, "PLACED", true)
	var applied atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok, err := svc.Apply(context.Background(), "evt1", "o1", money.Amount(1000))
			require.NoError(t, err)
			if ok {
				applied.Add(1)
			}
		}()
	}
	wg.Wait()
	require.EqualValues(t, 1, applied.Load())
	s, _, n := state(t, pool)
	require.Equal(t, "ACCEPTED", s)
	require.Equal(t, 1, n)
}
