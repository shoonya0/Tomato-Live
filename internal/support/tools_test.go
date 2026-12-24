package support_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/shoonya0/tomatolive/internal/httpx"
	"github.com/shoonya0/tomatolive/internal/orders"
	"github.com/shoonya0/tomatolive/internal/riders"
	"github.com/shoonya0/tomatolive/internal/support"
	"github.com/shoonya0/tomatolive/internal/testutil"
	"github.com/stretchr/testify/require"
)

func TestGetOrderIsolation(t *testing.T) {
	pool := testutil.NewDB(t)
	rdb, prefix := testutil.NewRedis(t)
	tl := support.NewTools(pool, orders.NewService(pool), riders.NewLocations(rdb, prefix))
	testutil.SeedOrder(t, pool, "o1", "PLACED", false, "")
	testutil.SeedUser(t, pool, "other", "customer")
	ctx := context.Background()

	_, err := tl.GetOrder(ctx, "o1", orders.Actor{ID: "cust-o1", Role: "customer"})
	require.NoError(t, err)
	_, err = tl.GetOrder(ctx, "o1", orders.Actor{ID: "admin", Role: "admin"})
	require.NoError(t, err)

	_, other := tl.GetOrder(ctx, "o1", orders.Actor{ID: "other", Role: "customer"})
	_, missing := tl.GetOrder(ctx, "nope", orders.Actor{ID: "other", Role: "customer"})
	require.Equal(t, missing, other, "someone else's order must look exactly like a missing one")
	require.Equal(t, 404, other.(*httpx.APIError).Status)
}

func TestWhereWithoutRiderPositionStillAnswers(t *testing.T) {
	pool := testutil.NewDB(t)
	rdb, prefix := testutil.NewRedis(t)
	tl := support.NewTools(pool, orders.NewService(pool), riders.NewLocations(rdb, prefix))
	testutil.SeedRider(t, pool, "r1", 2)
	testutil.SeedOrder(t, pool, "o1", "PICKED_UP", true, "r1")
	v, err := tl.GetOrder(context.Background(), "o1", orders.Actor{ID: "cust-o1", Role: "customer"})
	require.NoError(t, err)

	a, err := tl.Answer(context.Background(), "where", v)
	require.NoError(t, err)
	require.Contains(t, a.Text, "picked up and on its way")
	require.NotContains(t, a.Text, "Estimated")
	require.Equal(t, []string{"get_order"}, a.ToolsUsed)
}

func TestWhyLateNoRiderAndNoLeak(t *testing.T) {
	pool := testutil.NewDB(t)
	rdb, prefix := testutil.NewRedis(t)
	tl := support.NewTools(pool, orders.NewService(pool), riders.NewLocations(rdb, prefix))
	testutil.SeedOrder(t, pool, "o1", "READY", true, "")
	testutil.SeedRider(t, pool, "rider-secret", 2)
	testutil.SeedEvent(t, pool, "o1", "status", `{"from":"ACCEPTED","to":"READY","actor":"restaurant"}`, 300*time.Second)
	testutil.SeedEvent(t, pool, "o1", "offered", `{"rider":"rider-secret","offer":"x"}`, 250*time.Second)
	testutil.SeedEvent(t, pool, "o1", "no_rider_available", `{}`, 100*time.Second)
	v, err := tl.GetOrder(context.Background(), "o1", orders.Actor{ID: "cust-o1", Role: "customer"})
	require.NoError(t, err)

	a, err := tl.Answer(context.Background(), "why_late", v)
	require.NoError(t, err)
	require.True(t, a.Delay.Late)
	require.Equal(t, support.ReasonNoRider, a.Delay.Reason)
	require.Contains(t, a.Text, "no free rider")
	require.False(t, strings.Contains(a.Text, "rider-secret"))
	require.Equal(t, []string{"get_order", "get_order_events"}, a.ToolsUsed)
}

func TestWhyLateOffersExpired(t *testing.T) {
	pool := testutil.NewDB(t)
	rdb, prefix := testutil.NewRedis(t)
	tl := support.NewTools(pool, orders.NewService(pool), riders.NewLocations(rdb, prefix))
	testutil.SeedOrder(t, pool, "o1", "READY", true, "")
	testutil.SeedRider(t, pool, "r1", 2)
	testutil.SeedEvent(t, pool, "o1", "status", `{"to":"READY"}`, 100*time.Second)
	_, err := pool.Exec(context.Background(), `INSERT INTO offers(id, order_id, rider_id, status, expires_at, created_at)
		VALUES ('of1','o1','r1','EXPIRED', now() - interval '70 seconds', now() - interval '100 seconds')`)
	require.NoError(t, err)
	v, _ := tl.GetOrder(context.Background(), "o1", orders.Actor{ID: "cust-o1", Role: "customer"})

	a, err := tl.Answer(context.Background(), "why_late", v)
	require.NoError(t, err)
	require.Equal(t, support.ReasonTimeouts, a.Delay.Reason)
}

func TestCancelAndPaymentAnswers(t *testing.T) {
	pool := testutil.NewDB(t)
	rdb, prefix := testutil.NewRedis(t)
	tl := support.NewTools(pool, orders.NewService(pool), riders.NewLocations(rdb, prefix))
	testutil.SeedOrder(t, pool, "p1", "PLACED", false, "")
	testutil.SeedOrder(t, pool, "a1", "ACCEPTED", true, "")
	ctx := context.Background()
	vp, _ := tl.GetOrder(ctx, "p1", orders.Actor{ID: "cust-p1", Role: "customer"})
	va, _ := tl.GetOrder(ctx, "a1", orders.Actor{ID: "cust-a1", Role: "customer"})

	a, _ := tl.Answer(ctx, "cancel", vp)
	require.Contains(t, a.Text, "can still cancel")
	a, _ = tl.Answer(ctx, "cancel", va)
	require.Contains(t, a.Text, "can no longer cancel")
	a, _ = tl.Answer(ctx, "payment", vp)
	require.Contains(t, a.Text, "not been received")
	a, _ = tl.Answer(ctx, "payment", va)
	require.Contains(t, a.Text, "has been received")
}
