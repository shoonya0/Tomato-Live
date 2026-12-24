package tracking

import (
	"context"
	"encoding/json"
	"time"

	"github.com/redis/go-redis/v9"
)

// Publisher announces changes on Redis pub/sub. It is best effort: a lost message only
// delays an update until the next one, because every status event is re-read from Postgres.
type Publisher struct {
	rdb    *redis.Client
	prefix string
}

func NewPublisher(rdb *redis.Client, prefix string) *Publisher { return &Publisher{rdb, prefix} }

func orderChannel(prefix, id string) string { return prefix + "order:" + id }
func riderChannel(prefix, id string) string { return prefix + "rider:" + id + ":moved" }

// OrderChanged tells watchers of an order to re-read it. Call after the commit.
func (p *Publisher) OrderChanged(ctx context.Context, orderID string) {
	ctx, cancel := detach(ctx)
	defer cancel()
	_ = p.rdb.Publish(ctx, orderChannel(p.prefix, orderID), "changed").Err()
}

// detach keeps a client disconnect right after commit from dropping the announcement.
func detach(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
}

// RiderMoved publishes a rider position. One channel per rider, so a ping costs one
// PUBLISH and no SQL; watchers of that rider's order receive it.
func (p *Publisher) RiderMoved(ctx context.Context, riderID string, lat, lng float64) {
	b, _ := json.Marshal(struct {
		Lat float64 `json:"lat"`
		Lng float64 `json:"lng"`
	}{lat, lng})
	ctx, cancel := detach(ctx)
	defer cancel()
	_ = p.rdb.Publish(ctx, riderChannel(p.prefix, riderID), b).Err()
}
