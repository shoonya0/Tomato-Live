package orders_test

import (
	"context"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shoonya0/tomatolive/internal/invariants"
	"github.com/shoonya0/tomatolive/internal/offers"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/shoonya0/tomatolive/internal/httpx"
	"github.com/shoonya0/tomatolive/internal/orders"
	"github.com/shoonya0/tomatolive/internal/testutil"
	"github.com/stretchr/testify/require"
)

var ctx = context.Background()

func codeOf(t *testing.T, err error) string {
	t.Helper()
	var ae *httpx.APIError
	require.ErrorAs(t, err, &ae)
	return ae.Code
}

func setup(t *testing.T) (*orders.Service, func(string) int) {
	pool := testutil.NewDB(t)
	testutil.SeedUser(t, pool, "c1", "customer")
	testutil.SeedRestaurant(t, pool, "r1", false)
	count := func(q string) int {
		var n int
		require.NoError(t, pool.QueryRow(ctx, q).Scan(&n))
		return n
	}
	return orders.NewService(pool), count
}

func TestCreateParallelSameKeyMakesOneOrder(t *testing.T) {
	svc, count := setup(t)
	in := orders.CreateInput{RestaurantID: "r1", Total: 2550}
	var wg sync.WaitGroup
	ids := sync.Map{}
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			o, status, err := svc.Create(ctx, "c1", "key-1", "hash-a", in)
			require.NoError(t, err)
			require.Equal(t, 201, status)
			ids.Store(o.ID, true)
		}()
	}
	wg.Wait()
	n := 0
	ids.Range(func(_, _ any) bool { n++; return true })
	require.Equal(t, 1, n)
	require.Equal(t, 1, count(`SELECT count(*) FROM orders`))
}

// A replay answers from the stored key without running the create path: it does not even
// look at the restaurant, so a request that would fail validation still returns the original.
func TestCreateReplayReadsStoredKeyOnly(t *testing.T) {
	svc, count := setup(t)
	first, _, err := svc.Create(ctx, "c1", "k", "h", orders.CreateInput{RestaurantID: "r1", Total: 100})
	require.NoError(t, err)

	again, status, err := svc.Create(ctx, "c1", "k", "h", orders.CreateInput{RestaurantID: "no-such-restaurant", Total: 100})
	require.NoError(t, err)
	require.Equal(t, 201, status)
	require.Equal(t, first.ID, again.ID)
	require.Equal(t, 1, count(`SELECT count(*) FROM orders`))
}

func TestCreateSameKeyDifferentBodyIs422(t *testing.T) {
	svc, _ := setup(t)
	_, _, err := svc.Create(ctx, "c1", "k", "hash-a", orders.CreateInput{RestaurantID: "r1", Total: 100})
	require.NoError(t, err)
	_, _, err = svc.Create(ctx, "c1", "k", "hash-b", orders.CreateInput{RestaurantID: "r1", Total: 200})
	require.Equal(t, "IDEMPOTENCY_MISMATCH", codeOf(t, err))
}

func TestCreateUnknownRestaurant(t *testing.T) {
	svc, _ := setup(t)
	_, _, err := svc.Create(ctx, "c1", "k", "h", orders.CreateInput{RestaurantID: "nope", Total: 100})
	require.Equal(t, "UNKNOWN_RESTAURANT", codeOf(t, err))
}

func TestCreateForUnknownUserIs401(t *testing.T) {
	svc, _ := setup(t)
	_, _, err := svc.Create(ctx, "ghost-customer", "k", "h", orders.CreateInput{RestaurantID: "r1", Total: 100})
	require.Equal(t, "UNAUTHORIZED", codeOf(t, err))
}

func TestAcceptUnpaidIsPaymentRequired(t *testing.T) {
	svc, _ := setup(t)
	o, _, err := svc.Create(ctx, "c1", "k", "h", orders.CreateInput{RestaurantID: "r1", Total: 100})
	require.NoError(t, err)
	_, err = svc.Transition(ctx, o.ID, "ACCEPTED", orders.Actor{ID: "r1", Role: "restaurant"})
	require.Equal(t, "PAYMENT_REQUIRED", codeOf(t, err))
}

func TestIllegalAndUnauthorizedTransitions(t *testing.T) {
	pool := testutil.NewDB(t)
	svc := orders.NewService(pool)
	testutil.SeedOrder(t, pool, "o1", "PLACED", true, "")
	rest := orders.Actor{ID: "rest-o1", Role: "restaurant"}

	_, err := svc.Transition(ctx, "o1", "READY", rest) // skips ACCEPTED
	require.Equal(t, "ILLEGAL_TRANSITION", codeOf(t, err))
	_, err = svc.Transition(ctx, "o1", "ACCEPTED", orders.Actor{ID: "rest-other", Role: "restaurant"})
	require.Equal(t, "NOT_FOUND", codeOf(t, err)) // do not reveal other parties' orders
	_, err = svc.Transition(ctx, "o1", "TELEPORTED", rest)
	require.Equal(t, "VALIDATION_ERROR", codeOf(t, err))
	_, err = svc.Transition(ctx, "missing", "ACCEPTED", rest)
	require.Equal(t, "NOT_FOUND", codeOf(t, err))

	o, err := svc.Transition(ctx, "o1", "ACCEPTED", rest)
	require.NoError(t, err)
	require.Equal(t, "ACCEPTED", o.Status)
}

func TestReadyQueuesDispatchJobAtomically(t *testing.T) {
	pool := testutil.NewDB(t)
	svc := orders.NewService(pool)
	testutil.SeedOrder(t, pool, "o1", "ACCEPTED", true, "")
	_, err := svc.Transition(ctx, "o1", "READY", orders.Actor{ID: "rest-o1", Role: "restaurant"})
	require.NoError(t, err)
	var n int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM dispatch_jobs WHERE order_id='o1' AND state='QUEUED'`).Scan(&n))
	require.Equal(t, 1, n)
}

func TestConcurrentSameTransitionOneWins(t *testing.T) {
	pool := testutil.NewDB(t)
	svc := orders.NewService(pool)
	testutil.SeedOrder(t, pool, "o1", "PLACED", true, "")
	var ok, illegal atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := svc.Transition(ctx, "o1", "ACCEPTED", orders.Actor{ID: "rest-o1", Role: "restaurant"})
			switch {
			case err == nil:
				ok.Add(1)
			case codeOf(t, err) == "ILLEGAL_TRANSITION":
				illegal.Add(1)
			}
		}()
	}
	wg.Wait()
	require.EqualValues(t, 1, ok.Load())
	require.EqualValues(t, 29, illegal.Load())
}

func TestRiderMustBeAssignedToPickUp(t *testing.T) {
	pool := testutil.NewDB(t)
	svc := orders.NewService(pool)
	testutil.SeedRider(t, pool, "rid1", 2)
	testutil.SeedRider(t, pool, "rid2", 2)
	testutil.SeedOrder(t, pool, "o1", "READY", true, "rid1")
	_, err := svc.Transition(ctx, "o1", "PICKED_UP", orders.Actor{ID: "rid2", Role: "rider"})
	require.Equal(t, "NOT_FOUND", codeOf(t, err))
	o, err := svc.Transition(ctx, "o1", "PICKED_UP", orders.Actor{ID: "rid1", Role: "rider"})
	require.NoError(t, err)
	require.Equal(t, "PICKED_UP", o.Status)
}

func TestCustomerCancelOnlyOwnAndOnlyBeforeAccept(t *testing.T) {
	pool := testutil.NewDB(t)
	svc := orders.NewService(pool)
	testutil.SeedOrder(t, pool, "o1", "PLACED", false, "")
	_, err := svc.Transition(ctx, "o1", "CANCELLED", orders.Actor{ID: "someone", Role: "customer"})
	require.Equal(t, "NOT_FOUND", codeOf(t, err))
	o, err := svc.Transition(ctx, "o1", "CANCELLED", orders.Actor{ID: "cust-o1", Role: "customer"})
	require.NoError(t, err)
	require.Equal(t, "CANCELLED", o.Status)

	testutil.SeedOrder(t, pool, "o2", "ACCEPTED", true, "")
	_, err = svc.Transition(ctx, "o2", "CANCELLED", orders.Actor{ID: "cust-o2", Role: "customer"})
	require.Equal(t, "ILLEGAL_TRANSITION", codeOf(t, err))
}

func orderSetup(t *testing.T, status string) (*orders.Service, *pgxpool.Pool) {
	pool := testutil.NewDB(t)
	testutil.SeedRider(t, pool, "rd1", 2)
	testutil.SeedOrder(t, pool, "o1", status, true, "")
	return orders.NewService(pool), pool
}

func TestCancelFromReadyCancelsJobAndOffer(t *testing.T) {
	svc, pool := orderSetup(t, "ACCEPTED")
	_, err := svc.Transition(ctx, "o1", "READY", orders.Actor{ID: "rest-o1", Role: "restaurant"})
	require.NoError(t, err)
	off := offers.NewService(pool, 30)
	_, err = off.Offer(ctx, "o1", "rd1")
	require.NoError(t, err)
	_, err = svc.Transition(ctx, "o1", "CANCELLED", orders.Actor{ID: "rest-o1", Role: "restaurant"})
	require.NoError(t, err)
	var reserved, queued int
	require.NoError(t, pool.QueryRow(ctx, `SELECT reserved FROM riders WHERE id='rd1'`).Scan(&reserved))
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM dispatch_jobs WHERE state='QUEUED'`).Scan(&queued))
	require.Equal(t, 0, reserved)
	require.Equal(t, 0, queued)
	require.NoError(t, invariants.Check(ctx, pool))
}

func TestDeliveredReleasesRiderSlot(t *testing.T) {
	svc, pool := orderSetup(t, "READY")
	off := offers.NewService(pool, 30)
	id, err := off.Offer(ctx, "o1", "rd1")
	require.NoError(t, err)
	_, err = off.Accept(ctx, "rd1", id)
	require.NoError(t, err)
	rider := orders.Actor{ID: "rd1", Role: "rider"}
	_, err = svc.Transition(ctx, "o1", "PICKED_UP", rider)
	require.NoError(t, err)
	var reserved int
	require.NoError(t, pool.QueryRow(ctx, `SELECT reserved FROM riders WHERE id='rd1'`).Scan(&reserved))
	require.Equal(t, 1, reserved) // still carrying it
	_, err = svc.Transition(ctx, "o1", "DELIVERED", rider)
	require.NoError(t, err)
	require.NoError(t, pool.QueryRow(ctx, `SELECT reserved FROM riders WHERE id='rd1'`).Scan(&reserved))
	require.Equal(t, 0, reserved)
	require.NoError(t, invariants.Check(ctx, pool))
}

func TestRiderCannotPickUpOthersOrder(t *testing.T) {
	svc, _ := orderSetup(t, "READY")
	_, err := svc.Transition(ctx, "o1", "PICKED_UP", orders.Actor{ID: "rd1", Role: "rider"})
	require.Equal(t, "NOT_FOUND", codeOf(t, err))
}

func TestPickUpRequiresAssignedRider(t *testing.T) {
	svc, _ := orderSetup(t, "READY")
	_, err := svc.Transition(ctx, "o1", "PICKED_UP", orders.Actor{ID: "adm", Role: "admin"})
	require.Equal(t, "NO_RIDER_ASSIGNED", codeOf(t, err))
}
