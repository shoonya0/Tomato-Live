package tracking_test

import (
	"bufio"
	"context"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shoonya0/tomatolive/internal/auth"
	"github.com/shoonya0/tomatolive/internal/money"
	"github.com/shoonya0/tomatolive/internal/offers"
	"github.com/shoonya0/tomatolive/internal/orders"
	"github.com/shoonya0/tomatolive/internal/payments"
	"github.com/shoonya0/tomatolive/internal/testutil"
	"github.com/shoonya0/tomatolive/internal/tracking"
	"github.com/stretchr/testify/require"
)

// recorder is a notify.Notifier that remembers which orders were announced.
type recorder struct {
	mu     sync.Mutex
	orders []string
}

func (r *recorder) OrderChanged(_ context.Context, id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.orders = append(r.orders, id)
}
func (r *recorder) RiderMoved(context.Context, string, float64, float64) {}

func (r *recorder) got() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.orders...)
}

func TestETAIsZeroAtDestination(t *testing.T) {
	rest, drop := tracking.Point{Lat: 35.0, Lng: 139.0}, tracking.Point{Lat: 35.02, Lng: 139.0}
	eta, ok := tracking.ETASeconds("PICKED_UP", &drop, rest, drop)
	require.True(t, ok)
	require.Equal(t, 0, eta)

	// at the restaurant before pickup only the delivery leg is left
	before, _ := tracking.ETASeconds("READY", &rest, rest, drop)
	after, _ := tracking.ETASeconds("PICKED_UP", &rest, rest, drop)
	require.Equal(t, after, before)
}

// A transition whose tx rolls back after its UPDATE must not announce anything.
func TestRolledBackTransitionDoesNotPublish(t *testing.T) {
	pool := testutil.NewDB(t)
	testutil.SeedRider(t, pool, "r1", 2)
	testutil.SeedOrder(t, pool, "o1", "READY", true, "r1")
	rec := &recorder{}
	svc := orders.NewService(pool)
	svc.Notify = rec
	rider := orders.Actor{ID: "r1", Role: "rider"}
	ctx := context.Background()

	// break the event insert that follows the status UPDATE in the same tx
	_, err := pool.Exec(ctx, `ALTER TABLE order_events RENAME TO order_events_gone`)
	require.NoError(t, err)
	_, err = svc.Transition(ctx, "o1", "PICKED_UP", rider)
	require.Error(t, err)
	var status string
	require.NoError(t, pool.QueryRow(ctx, `SELECT status FROM orders WHERE id='o1'`).Scan(&status))
	require.Equal(t, "READY", status, "the UPDATE was rolled back")

	_, err = svc.Transition(ctx, "o1", "DELIVERED", rider) // illegal: nothing is written
	require.Error(t, err)
	require.Empty(t, rec.got())

	_, err = pool.Exec(ctx, `ALTER TABLE order_events_gone RENAME TO order_events`)
	require.NoError(t, err)
	_, err = svc.Transition(ctx, "o1", "PICKED_UP", rider)
	require.NoError(t, err)
	require.Equal(t, []string{"o1"}, rec.got())
}

func TestAcceptPublishesOnlyWhenItAssigns(t *testing.T) {
	pool := testutil.NewDB(t)
	testutil.SeedRider(t, pool, "r1", 2)
	testutil.SeedReadyOrder(t, pool, "o1")
	testutil.SeedReadyOrder(t, pool, "o2")
	rec := &recorder{}
	svc := offers.NewService(pool, 30)
	svc.Notify = rec
	ctx := context.Background()

	late, err := svc.Offer(ctx, "o2", "r1")
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE offers SET expires_at = now() - interval '1 second' WHERE id=$1`, late)
	require.NoError(t, err)
	_, err = svc.Accept(ctx, "r1", late)
	require.Error(t, err, "late accept loses")
	require.Empty(t, rec.got())

	id, err := svc.Offer(ctx, "o1", "r1")
	require.NoError(t, err)
	_, err = svc.Accept(ctx, "r1", id)
	require.NoError(t, err)
	require.Equal(t, []string{"o1"}, rec.got())
}

func TestPaymentPublishesOnlyWhenApplied(t *testing.T) {
	pool := testutil.NewDB(t)
	testutil.SeedOrder(t, pool, "o1", "PLACED", false, "")
	rec := &recorder{}
	svc := payments.NewService(pool)
	svc.Notify = rec
	ctx := context.Background()

	_, err := svc.Apply(ctx, "evt-bad", "o1", money.Amount(999)) // amount mismatch
	require.Error(t, err)
	require.Empty(t, rec.got())

	applied, err := svc.Apply(ctx, "evt1", "o1", money.Amount(1000))
	require.NoError(t, err)
	require.True(t, applied)
	applied, err = svc.Apply(ctx, "evt1", "o1", money.Amount(1000)) // duplicate delivery
	require.NoError(t, err)
	require.False(t, applied)
	require.Equal(t, []string{"o1"}, rec.got())
}

// Many parallel opens by one user: exactly MaxStreamsPerUser get a stream.
func TestParallelStreamsRespectCap(t *testing.T) {
	e := newEnv(t)
	testutil.SeedOrder(t, e.pool, "o1", "READY", true, "")
	token := tok(t, "cust-o1", "customer")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	const n = 2 * tracking.MaxStreamsPerUser
	codes := make([]int, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			req, _ := http.NewRequestWithContext(ctx, "GET", e.srv.URL+"/api/orders/o1/track", nil)
			req.Header.Set("Authorization", "Bearer "+token)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				errs[i] = err
				return
			}
			codes[i] = resp.StatusCode // body stays open: the stream holds its slot
		}(i)
	}
	wg.Wait()
	ok, limited := 0, 0
	for i := range codes {
		require.NoError(t, errs[i])
		switch codes[i] {
		case 200:
			ok++
		case 429:
			limited++
		}
	}
	require.Equal(t, tracking.MaxStreamsPerUser, ok)
	require.Equal(t, n-tracking.MaxStreamsPerUser, limited)
}

// A stream opened with a 60 s scoped token still ends when the session behind it ends.
func TestScopedStreamEndsAtSessionExpiry(t *testing.T) {
	e := newEnv(t)
	testutil.SeedOrder(t, e.pool, "o1", "READY", true, "")
	session, err := auth.Issue(secret, "cust-o1", "customer", 2*time.Second)
	require.NoError(t, err)
	code, st := e.streamToken(t, "o1", session)
	require.Equal(t, 200, code)
	_, ch := e.open(t, "o1", st, true)
	next(t, ch, "snapshot ")
	deadline := time.After(5 * time.Second)
	for {
		select {
		case _, ok := <-ch:
			if !ok {
				return
			}
		case <-deadline:
			t.Fatal("stream outlived the session")
		}
	}
}

// Closed streams give back their goroutines (handler, pub/sub reader, connection).
func TestClosedStreamsLeakNoGoroutines(t *testing.T) {
	e := newEnv(t)
	testutil.SeedOrder(t, e.pool, "o1", "READY", true, "")
	token := tok(t, "cust-o1", "customer")
	client := &http.Client{Transport: &http.Transport{}}

	openAll := func(k int) []context.CancelFunc {
		var cancels []context.CancelFunc
		for range k {
			ctx, cancel := context.WithCancel(context.Background())
			req, _ := http.NewRequestWithContext(ctx, "GET", e.srv.URL+"/api/orders/o1/track", nil)
			req.Header.Set("Authorization", "Bearer "+token)
			resp, err := client.Do(req)
			require.NoError(t, err)
			require.Equal(t, 200, resp.StatusCode)
			sc := bufio.NewScanner(resp.Body)
			for sc.Scan() && !strings.HasPrefix(sc.Text(), "data: ") {
			}
			require.NoError(t, sc.Err())
			cancels = append(cancels, func() { cancel(); resp.Body.Close() })
		}
		return cancels
	}
	closeAll := func(cs []context.CancelFunc) {
		for _, c := range cs {
			c()
		}
		client.CloseIdleConnections()
	}

	closeAll(openAll(1)) // warm up pools and lazy goroutines
	time.Sleep(200 * time.Millisecond)
	base := runtime.NumGoroutine()

	cs := openAll(tracking.MaxStreamsPerUser)
	require.Greater(t, runtime.NumGoroutine(), base+tracking.MaxStreamsPerUser)
	closeAll(cs)
	require.Eventually(t, func() bool { return runtime.NumGoroutine() <= base+2 },
		5*time.Second, 50*time.Millisecond, "goroutines: base %d", base)
}
