package tracking

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
	"github.com/shoonya0/tomatolive/internal/auth"
	"github.com/shoonya0/tomatolive/internal/httpx"
	"github.com/shoonya0/tomatolive/internal/orders"
	"github.com/shoonya0/tomatolive/internal/riders"
)

type snapshot struct {
	OrderID    string  `json:"order_id"`
	Status     string  `json:"status"`
	RiderID    *string `json:"rider_id"`
	Rider      *Point  `json:"rider,omitempty"`
	ETASeconds *int    `json:"eta_seconds,omitempty"`
}

type view struct {
	order      orders.Order
	rest, drop Point
}

// MaxStreamsPerUser caps concurrent tracking streams per user: each holds a goroutine
// and a Redis pub/sub connection. The count is per API process.
const MaxStreamsPerUser = 10

type watcher struct {
	pool   *pgxpool.Pool
	loc    *riders.Locations
	rdb    *redis.Client
	prefix string

	mu      sync.Mutex
	streams map[string]int
}

// acquire takes a stream slot for the user; the caller must release it.
func (w *watcher) acquire(user string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.streams[user] >= MaxStreamsPerUser {
		return false
	}
	w.streams[user]++
	return true
}

func (w *watcher) release(user string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.streams[user]--; w.streams[user] <= 0 {
		delete(w.streams, user)
	}
}

// Register mounts GET /orders/:id/track. rg must authenticate (and may allow ?token=,
// since EventSource cannot set headers). Only the order's own parties may watch.
func Register(rg *gin.RouterGroup, pool *pgxpool.Pool, loc *riders.Locations, rdb *redis.Client, prefix string, heartbeat time.Duration) {
	w := &watcher{pool: pool, loc: loc, rdb: rdb, prefix: prefix, streams: map[string]int{}}
	rg.GET("/orders/:id/track", func(c *gin.Context) { w.serve(c, heartbeat) })
}

// RegisterToken mounts POST /orders/:id/track-token on a header-authenticated group. It
// returns a 60 s token good only for that order's stream, to put in the ?token= URL
// instead of the session JWT.
func RegisterToken(rg *gin.RouterGroup, pool *pgxpool.Pool, secret string) {
	w := &watcher{pool: pool}
	rg.POST("/orders/:id/track-token", func(c *gin.Context) {
		p := auth.From(c)
		v, err := w.load(c.Request.Context(), c.Param("id"))
		if err == nil && !orders.CanView(&v.order, orders.Actor{ID: p.ID, Role: p.Role}) {
			err = httpx.NotFound("order not found")
		}
		if err != nil {
			httpx.Fail(c, err)
			return
		}
		tok, err := auth.IssueScoped(secret, p.ID, p.Role, auth.TrackScope(v.order.ID), streamTokenTTL, p.Exp)
		if err != nil {
			httpx.Fail(c, err)
			return
		}
		c.JSON(200, gin.H{"token": tok, "expires_in": int(streamTokenTTL.Seconds())})
	})
}

const streamTokenTTL = 60 * time.Second

func (w *watcher) load(ctx context.Context, id string) (*view, error) {
	var v view
	o := &v.order
	err := w.pool.QueryRow(ctx, `SELECT o.id, o.status, o.customer_id, o.restaurant_id, o.rider_id, o.drop_lat, o.drop_lng, r.lat, r.lng
		FROM orders o JOIN restaurants r ON r.id = o.restaurant_id WHERE o.id=$1`, id).
		Scan(&o.ID, &o.Status, &o.CustomerID, &o.RestaurantID, &o.RiderID, &v.drop.Lat, &v.drop.Lng, &v.rest.Lat, &v.rest.Lng)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.NotFound("order not found")
	}
	return &v, err
}

func (v *view) snap(rider *Point) snapshot {
	s := snapshot{OrderID: v.order.ID, Status: v.order.Status, RiderID: v.order.RiderID, Rider: rider}
	if eta, ok := ETASeconds(v.order.Status, rider, v.rest, v.drop); ok {
		s.ETASeconds = &eta
	}
	return s
}

func terminal(status string) bool { return status == "DELIVERED" || status == "CANCELLED" }

func send(wr io.Writer, f func(), event string, v any) {
	b, _ := json.Marshal(v)
	fmt.Fprintf(wr, "event: %s\ndata: %s\n\n", event, b)
	f()
}

func (w *watcher) serve(c *gin.Context, heartbeat time.Duration) {
	ctx := c.Request.Context()
	p := auth.From(c)
	id := c.Param("id")

	actor := orders.Actor{ID: p.ID, Role: p.Role}
	// Authorize before holding a Redis connection for this caller.
	v, err := w.load(ctx, id)
	if err == nil && !orders.CanView(&v.order, actor) {
		err = httpx.NotFound("order not found")
	}
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	if !w.acquire(p.ID) {
		httpx.Fail(c, httpx.TooMany("too many open tracking streams"))
		return
	}
	defer w.release(p.ID)
	// Subscribe, then re-read, so no change falls between the snapshot and the subscription.
	ps := w.rdb.Subscribe(ctx, orderChannel(w.prefix, id))
	defer ps.Close()
	rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	_, err = ps.Receive(rctx) // waits for the subscription to be confirmed
	cancel()
	if err == nil {
		v, err = w.load(ctx, id)
	}
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	h := c.Writer.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	c.Status(200)
	flush := c.Writer.Flush

	var rider *Point
	var watching string // rider whose movements we follow
	follow := func() {
		if v.order.RiderID == nil || *v.order.RiderID == watching {
			return
		}
		if watching != "" {
			_ = ps.Unsubscribe(ctx, riderChannel(w.prefix, watching))
		}
		watching = *v.order.RiderID
		rider = nil
		_ = ps.Subscribe(ctx, riderChannel(w.prefix, watching))
		if pt, ok, _ := w.loc.Last(ctx, watching); ok {
			rider = &Point{pt.Lat, pt.Lng}
		}
	}
	follow()
	send(c.Writer, flush, "snapshot", v.snap(rider))
	if terminal(v.order.Status) {
		return
	}

	tick := time.NewTicker(heartbeat)
	defer tick.Stop()
	expired := time.NewTimer(time.Until(p.Exp)) // the token was only checked at connect
	defer expired.Stop()
	msgs := ps.Channel()
	for {
		select {
		case <-ctx.Done():
			return
		case <-expired.C:
			return
		case <-tick.C:
			fmt.Fprint(c.Writer, ": ping\n\n")
			flush()
		case m, ok := <-msgs:
			if !ok {
				return
			}
			if m.Channel == orderChannel(w.prefix, id) {
				nv, err := w.load(ctx, id)
				if err != nil {
					return
				}
				v = nv
				if !orders.CanView(&v.order, actor) {
					return // access was lost (for example the order moved to another rider)
				}
				follow()
				send(c.Writer, flush, "status", v.snap(rider))
				if terminal(v.order.Status) {
					return
				}
				continue
			}
			if watching == "" || m.Channel != riderChannel(w.prefix, watching) {
				continue // a late message from a rider we no longer follow
			}
			var pt Point
			if json.Unmarshal([]byte(m.Payload), &pt) != nil {
				continue
			}
			rider = &pt
			s := v.snap(rider)
			send(c.Writer, flush, "location", struct {
				Lat        float64 `json:"lat"`
				Lng        float64 `json:"lng"`
				ETASeconds *int    `json:"eta_seconds,omitempty"`
			}{pt.Lat, pt.Lng, s.ETASeconds})
		}
	}
}
