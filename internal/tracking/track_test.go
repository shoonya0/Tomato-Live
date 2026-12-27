package tracking_test

import (
	"encoding/json"
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shoonya0/tomatolive/internal/auth"
	"github.com/shoonya0/tomatolive/internal/httpx"
	"github.com/shoonya0/tomatolive/internal/orders"
	"github.com/shoonya0/tomatolive/internal/riders"
	"github.com/shoonya0/tomatolive/internal/testutil"
	"github.com/shoonya0/tomatolive/internal/tracking"
	"github.com/stretchr/testify/require"
)

const secret = "s"

type env struct {
	srv  *httptest.Server
	pool *pgxpool.Pool
	pub  *tracking.Publisher
	loc  *riders.Locations
}

func newEnv(t *testing.T) *env {
	gin.SetMode(gin.TestMode)
	pool := testutil.NewDB(t)
	rdb, prefix := testutil.NewRedis(t)
	loc := riders.NewLocations(rdb, prefix)
	pub := tracking.NewPublisher(rdb, prefix)
	r := gin.New()
	r.Use(httpx.RequestID(), httpx.ErrorHandler())
	tracking.Register(r.Group("/api", auth.Authenticate(secret, true)), pool, loc, rdb, prefix, 50*time.Millisecond)
	tracking.RegisterToken(r.Group("/api", auth.Authenticate(secret, false)), pool, secret)
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	return &env{srv, pool, pub, loc}
}

func tok(t *testing.T, id, role string) string {
	s, err := auth.Issue(secret, id, role, time.Hour)
	require.NoError(t, err)
	return s
}

// open starts a stream and returns a channel of "event: data" lines.
func (e *env) open(t *testing.T, orderID, token string, viaQuery bool) (*http.Response, <-chan string) {
	url := e.srv.URL + "/api/orders/" + orderID + "/track"
	req, _ := http.NewRequest("GET", url, nil)
	if viaQuery {
		req.URL.RawQuery = "token=" + token
	} else {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	resp, err := http.DefaultClient.Do(req.WithContext(ctx))
	require.NoError(t, err)
	t.Cleanup(func() { resp.Body.Close() })
	out := make(chan string, 64)
	go func() {
		defer close(out)
		sc := bufio.NewScanner(resp.Body)
		ev := ""
		for sc.Scan() {
			l := sc.Text()
			switch {
			case strings.HasPrefix(l, "event: "):
				ev = strings.TrimPrefix(l, "event: ")
			case strings.HasPrefix(l, ": ping"):
				out <- "heartbeat "
			case strings.HasPrefix(l, "data: "):
				out <- ev + " " + strings.TrimPrefix(l, "data: ")
			}
		}
	}()
	return resp, out
}

func next(t *testing.T, ch <-chan string, prefix string) string {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case l, ok := <-ch:
			require.True(t, ok, "stream closed waiting for %s", prefix)
			if strings.HasPrefix(l, prefix) {
				return l
			}
		case <-deadline:
			t.Fatalf("timeout waiting for %q", prefix)
		}
	}
}

func TestTrackRequiresAuthAndOwnership(t *testing.T) {
	e := newEnv(t)
	testutil.SeedOrder(t, e.pool, "o1", "READY", true, "")
	testutil.SeedUser(t, e.pool, "other", "customer")

	resp, err := http.Get(e.srv.URL + "/api/orders/o1/track")
	require.NoError(t, err)
	require.Equal(t, 401, resp.StatusCode)

	resp, _ = e.open(t, "o1", tok(t, "other", "customer"), false)
	require.Equal(t, 404, resp.StatusCode, "another customer must not learn the order exists")

	resp, _ = e.open(t, "missing", tok(t, "cust-o1", "customer"), false)
	require.Equal(t, 404, resp.StatusCode)
}

func TestTrackClosesWhenTokenExpires(t *testing.T) {
	e := newEnv(t)
	testutil.SeedOrder(t, e.pool, "o1", "READY", true, "")
	short, err := auth.Issue(secret, "cust-o1", "customer", 2*time.Second)
	require.NoError(t, err)
	_, ch := e.open(t, "o1", short, false)
	next(t, ch, "snapshot ")
	deadline := time.After(5 * time.Second)
	for {
		select {
		case _, ok := <-ch:
			if !ok {
				return // closed at the token's exp
			}
		case <-deadline:
			t.Fatal("stream outlived its token")
		}
	}
}

func TestTrackCapsStreamsPerUser(t *testing.T) {
	e := newEnv(t)
	testutil.SeedOrder(t, e.pool, "o1", "READY", true, "")
	token := tok(t, "cust-o1", "customer")
	var first *http.Response
	for i := 0; i < tracking.MaxStreamsPerUser; i++ {
		resp, ch := e.open(t, "o1", token, false)
		require.Equal(t, 200, resp.StatusCode)
		next(t, ch, "snapshot ")
		if i == 0 {
			first = resp
		}
	}
	resp, _ := e.open(t, "o1", token, false)
	require.Equal(t, 429, resp.StatusCode)

	require.NoError(t, first.Body.Close()) // freeing one slot lets the next stream in
	require.Eventually(t, func() bool {
		r, _ := e.open(t, "o1", token, false)
		return r.StatusCode == 200
	}, 3*time.Second, 100*time.Millisecond)
}

func (e *env) streamToken(t *testing.T, orderID, bearer string) (int, string) {
	req, _ := http.NewRequest("POST", e.srv.URL+"/api/orders/"+orderID+"/track-token", nil)
	req.Header.Set("Authorization", "Bearer "+bearer)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	var out struct {
		Token     string `json:"token"`
		ExpiresIn int    `json:"expires_in"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	if resp.StatusCode == 200 {
		require.Equal(t, 60, out.ExpiresIn)
	}
	return resp.StatusCode, out.Token
}

func TestStreamTokenOpensTheStreamViaQuery(t *testing.T) {
	e := newEnv(t)
	testutil.SeedOrder(t, e.pool, "o1", "READY", true, "")
	testutil.SeedOrder(t, e.pool, "o2", "READY", true, "")
	testutil.SeedUser(t, e.pool, "other", "customer")

	code, _ := e.streamToken(t, "o1", tok(t, "other", "customer"))
	require.Equal(t, 404, code, "must not mint a token for someone else's order")
	code, _ = e.streamToken(t, "o1", "")
	require.Equal(t, 401, code)

	code, st := e.streamToken(t, "o1", tok(t, "cust-o1", "customer"))
	require.Equal(t, 200, code)
	resp, ch := e.open(t, "o1", st, true)
	require.Equal(t, 200, resp.StatusCode)
	next(t, ch, "snapshot ")

	resp, _ = e.open(t, "o2", st, true)
	require.Equal(t, 401, resp.StatusCode, "token is scoped to one order")
}

func TestTrackSnapshotThenLiveEvents(t *testing.T) {
	e := newEnv(t)
	testutil.SeedRider(t, e.pool, "r1", 2)
	testutil.SeedOrder(t, e.pool, "o1", "ACCEPTED", true, "r1")
	ctx := context.Background()
	_, err := e.loc.Update(ctx, "r1", 35.0, 139.0, time.Now())
	require.NoError(t, err)

	resp, ch := e.open(t, "o1", tok(t, "cust-o1", "customer"), true) // EventSource style
	require.Equal(t, 200, resp.StatusCode)
	require.Equal(t, "text/event-stream", resp.Header.Get("Content-Type"))
	require.Equal(t, "no", resp.Header.Get("X-Accel-Buffering"))

	snap := next(t, ch, "snapshot ")
	require.Contains(t, snap, `"status":"ACCEPTED"`)
	require.Contains(t, snap, `"eta_seconds"`)

	// the rider moves: a location event with a fresh ETA
	e.pub.RiderMoved(ctx, "r1", 35.005, 139.0)
	loc := next(t, ch, "location ")
	require.Contains(t, loc, `"lat":35.005`)
	require.Contains(t, loc, `"eta_seconds"`)

	// status change: re-read from Postgres, then pushed
	_, err = e.pool.Exec(ctx, `UPDATE orders SET status='PICKED_UP' WHERE id='o1'`)
	require.NoError(t, err)
	e.pub.OrderChanged(ctx, "o1")
	require.Contains(t, next(t, ch, "status "), `"status":"PICKED_UP"`)

	// terminal status ends the stream
	_, err = e.pool.Exec(ctx, `UPDATE orders SET status='DELIVERED' WHERE id='o1'`)
	require.NoError(t, err)
	e.pub.OrderChanged(ctx, "o1")
	require.Contains(t, next(t, ch, "status "), `"status":"DELIVERED"`)
	select {
	case _, ok := <-ch:
		require.False(t, ok, "stream should close after DELIVERED")
	case <-time.After(2 * time.Second):
		t.Fatal("stream did not close")
	}
}

func TestTrackPicksUpRiderAssignedLater(t *testing.T) {
	e := newEnv(t)
	testutil.SeedRider(t, e.pool, "r1", 2)
	testutil.SeedOrder(t, e.pool, "o1", "READY", true, "")
	ctx := context.Background()
	_, ch := e.open(t, "o1", tok(t, "cust-o1", "customer"), false)
	require.Contains(t, next(t, ch, "snapshot "), `"rider_id":null`)

	_, err := e.pool.Exec(ctx, `UPDATE orders SET rider_id='r1' WHERE id='o1'`)
	require.NoError(t, err)
	e.pub.OrderChanged(ctx, "o1")
	require.Contains(t, next(t, ch, "status "), `"rider_id":"r1"`)

	e.pub.RiderMoved(ctx, "r1", 35.001, 139.0)
	next(t, ch, "location ")
}

func TestTrackHeartbeat(t *testing.T) {
	e := newEnv(t)
	testutil.SeedOrder(t, e.pool, "o1", "READY", true, "")
	_, ch := e.open(t, "o1", tok(t, "cust-o1", "customer"), false)
	next(t, ch, "heartbeat")
}

// End to end: real service calls (not hand-made publishes) reach the stream.
func TestServicesAnnounceToTheStream(t *testing.T) {
	e := newEnv(t)
	testutil.SeedRider(t, e.pool, "r1", 2)
	testutil.SeedOrder(t, e.pool, "o1", "READY", true, "r1")
	_, ch := e.open(t, "o1", tok(t, "cust-o1", "customer"), false)
	next(t, ch, "snapshot ")

	osvc := orders.NewService(e.pool)
	osvc.Notify = e.pub
	_, err := osvc.Transition(context.Background(), "o1", "PICKED_UP", orders.Actor{ID: "r1", Role: "rider"})
	require.NoError(t, err)
	require.Contains(t, next(t, ch, "status "), `"status":"PICKED_UP"`)

	rsvc := riders.NewService(e.pool, e.loc)
	rsvc.Notify = e.pub
	require.NoError(t, rsvc.Ping(context.Background(), "r1", 35.004, 139.0, time.Now()))
	require.Contains(t, next(t, ch, "location "), `"lat":35.004`)
}

func TestTrackStopsFollowingOldRiderAndClosesWhenAccessLost(t *testing.T) {
	e := newEnv(t)
	testutil.SeedRider(t, e.pool, "rA", 2)
	testutil.SeedRider(t, e.pool, "rB", 2)
	testutil.SeedOrder(t, e.pool, "o1", "ACCEPTED", true, "rA")
	ctx := context.Background()
	_, ch := e.open(t, "o1", tok(t, "cust-o1", "customer"), false)
	next(t, ch, "snapshot ")

	_, err := e.pool.Exec(ctx, `UPDATE orders SET rider_id='rB' WHERE id='o1'`)
	require.NoError(t, err)
	e.pub.OrderChanged(ctx, "o1")
	next(t, ch, "status ")
	e.pub.RiderMoved(ctx, "rA", 1, 1) // old rider: must not reach the customer
	e.pub.RiderMoved(ctx, "rB", 35.002, 139.0)
	require.Contains(t, next(t, ch, "location "), `"lat":35.002`)

	// a rider who lost the order loses the stream on the next status
	_, ch2 := e.open(t, "o1", tok(t, "rB", "rider"), false)
	next(t, ch2, "snapshot ")
	_, err = e.pool.Exec(ctx, `UPDATE orders SET rider_id='rA' WHERE id='o1'`)
	require.NoError(t, err)
	e.pub.OrderChanged(ctx, "o1")
	select {
	case l, ok := <-ch2:
		require.False(t, ok, "stream should close, got %q", l)
	case <-time.After(2 * time.Second):
		t.Fatal("stream stayed open for a rider who lost the order")
	}
}
