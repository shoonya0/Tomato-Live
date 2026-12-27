// Package riders holds rider location ingest and presence.
package riders

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

// Locations keeps rider positions in Redis: a GEO set for nearest search, a ZSET of
// last-seen times for presence, and a small hash per rider for the latest position.
// Redis only suggests candidates; Postgres stays the source of truth for assignment.
type Locations struct {
	rdb    *redis.Client
	geo    string
	seen   string
	prefix string
}

func NewLocations(rdb *redis.Client, prefix string) *Locations {
	return &Locations{rdb: rdb, geo: prefix + "riders:geo", seen: prefix + "riders:lastseen", prefix: prefix}
}

type Point struct{ Lat, Lng float64 }

type Candidate struct {
	ID    string
	DistM float64
}

func (l *Locations) posKey(id string) string { return l.prefix + "rider:" + id }

// Now returns the Redis server time, so presence does not depend on which API instance's
// clock handled a ping or a sweep. It falls back to the local clock if Redis cannot answer.
func (l *Locations) Now(ctx context.Context) time.Time {
	if t, err := l.rdb.Time(ctx).Result(); err == nil {
		return t
	}
	return time.Now()
}

// Update records a ping in one pipelined round trip. It reports true when the rider was
// not tracked before (first ping, or first after going offline).
func (l *Locations) Update(ctx context.Context, id string, lat, lng float64, at time.Time) (bool, error) {
	pipe := l.rdb.TxPipeline()
	pipe.GeoAdd(ctx, l.geo, &redis.GeoLocation{Name: id, Latitude: lat, Longitude: lng})
	added := pipe.ZAddArgs(ctx, l.seen, redis.ZAddArgs{GT: true, Members: []redis.Z{{Score: float64(at.UnixMilli()), Member: id}}})
	pipe.HSet(ctx, l.posKey(id), "lat", lat, "lng", lng)
	if _, err := pipe.Exec(ctx); err != nil {
		return false, err
	}
	return added.Val() == 1, nil
}

// Nearest returns up to k riders within radiusM of the point, closest first.
func (l *Locations) Nearest(ctx context.Context, lat, lng, radiusM float64, k int) ([]Candidate, error) {
	res, err := l.rdb.GeoSearchLocation(ctx, l.geo, &redis.GeoSearchLocationQuery{
		GeoSearchQuery: redis.GeoSearchQuery{Longitude: lng, Latitude: lat, Radius: radiusM, RadiusUnit: "m", Sort: "ASC", Count: k},
		WithDist:       true,
	}).Result()
	if err != nil {
		return nil, err
	}
	out := make([]Candidate, len(res))
	for i, r := range res {
		out[i] = Candidate{ID: r.Name, DistM: r.Dist}
	}
	return out, nil
}

// Last returns the latest known position of a rider.
func (l *Locations) Last(ctx context.Context, id string) (Point, bool, error) {
	m, err := l.rdb.HGetAll(ctx, l.posKey(id)).Result()
	if err != nil || len(m) == 0 {
		return Point{}, false, err
	}
	lat, e1 := strconv.ParseFloat(m["lat"], 64)
	lng, e2 := strconv.ParseFloat(m["lng"], 64)
	if err := errors.Join(e1, e2); err != nil {
		return Point{}, false, err
	}
	return Point{lat, lng}, true, nil
}

// claim removes a rider only if its last-seen score is still below the cutoff, atomically,
// so a ping that lands after the stale read keeps the rider alive.
var claim = redis.NewScript(`
local s = redis.call('ZSCORE', KEYS[1], ARGV[1])
if (not s) or tonumber(s) >= tonumber(ARGV[2]) then return 0 end
redis.call('ZREM', KEYS[1], ARGV[1])
redis.call('ZREM', KEYS[2], ARGV[1])
redis.call('DEL', KEYS[3] .. ARGV[1])
return 1`)

// Sweep removes riders silent for longer than maxSilence and returns their ids. The claim
// script is the arbiter: only the caller whose script removed the rider reports it.
func (l *Locations) Sweep(ctx context.Context, maxSilence time.Duration, now time.Time) ([]string, error) {
	cutoff := strconv.FormatInt(now.Add(-maxSilence).UnixMilli(), 10)
	stale, err := l.rdb.ZRangeByScore(ctx, l.seen, &redis.ZRangeBy{Min: "-inf", Max: "(" + cutoff}).Result()
	if err != nil || len(stale) == 0 {
		return nil, err
	}
	var gone []string
	for _, id := range stale {
		n, err := claim.Run(ctx, l.rdb, []string{l.seen, l.geo, l.prefix + "rider:"}, id, cutoff).Int()
		if err != nil {
			return gone, err
		}
		if n == 1 {
			gone = append(gone, id)
		}
	}
	return gone, nil
}

// Remove drops a rider from all location structures.
func (l *Locations) Remove(ctx context.Context, id string) error {
	_, err := l.rdb.Pipelined(ctx, func(p redis.Pipeliner) error {
		p.ZRem(ctx, l.seen, id)
		p.ZRem(ctx, l.geo, id)
		p.Del(ctx, l.posKey(id))
		return nil
	})
	return err
}
